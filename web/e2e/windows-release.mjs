import assert from "node:assert/strict";
import { execFile, spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { once } from "node:events";
import { mkdtemp, readFile, realpath, rm, writeFile } from "node:fs/promises";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { basename, isAbsolute, join, relative, resolve } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { promisify } from "node:util";
import { chromium } from "playwright";

const [artifact, version, arch, updateTo] = process.argv.slice(2);
const machine = { amd64: 0x8664, arm64: 0xaa64, "386": 0x014c }[arch];
assert.ok(artifact && /^\d+\.\d+\.\d+$/.test(version) && machine, "Укажите папку артефакта, версию и архитектуру ZIP.");
assert.ok(!updateTo || (arch !== "386" && /^\d+\.\d+\.\d+$/.test(updateTo)), "Укажите целевой нативный выпуск.");
assert.equal(process.platform, "win32", "Проверка готового ZIP требует Windows.");
assert.equal(process.arch, arch === "arm64" ? "arm64" : "x64", "Раннер не соответствует архитектуре пакета.");

const execute = promisify(execFile);
const run = (program, args, options = {}) => execute(program, args, { timeout: 30000, windowsHide: true, ...options });
const sha256 = (bytes) => createHash("sha256").update(bytes).digest("hex");
const windowsShell = (script, env) => run("pwsh", ["-NoProfile", "-NonInteractive", "-Command", script], { env });

async function assertMachine(executable) {
  const bytes = await readFile(executable);
  assert.equal(bytes.toString("ascii", 0, 2), "MZ", executable);
  const header = bytes.readUInt32LE(0x3c);
  assert.equal(bytes.readUInt32LE(header), 0x4550, executable);
  assert.equal(bytes.readUInt16LE(header + 4), machine, executable);
}

async function freePort() {
  const probe = createServer().listen(0, "127.0.0.1");
  await once(probe, "listening");
  const { port } = probe.address();
  await new Promise((done) => probe.close(done));
  return port;
}

function launch(program, args, options = {}) {
  const child = spawn(program, args, { ...options, stdio: ["ignore", "pipe", "pipe"] });
  let output = "";
  for (const stream of [child.stdout, child.stderr]) {
    stream.setEncoding("utf8");
    stream.on("data", (text) => { output = (output + text).slice(-16384); });
  }
  const started = once(child, "spawn");
  const stopped = new Promise((done) => child.once("close", done));
  return {
    child, started, stopped, output: () => output,
    async stop() {
      if (!child.pid || child.exitCode !== null || child.signalCode !== null) return;
      try {
        await run("taskkill", ["/F", "/T", "/PID", String(child.pid)], { timeout: 10000 });
      } finally {
        await Promise.race([stopped, delay(5000, undefined, { ref: false }).then(() => { throw new Error("Проверочный процесс не завершился."); })]);
      }
    },
  };
}

async function waitFor(app, description, read) {
  const deadline = Date.now() + 45000;
  while (Date.now() < deadline) {
    assert.equal(app.child.exitCode, null, app.output());
    assert.equal(app.child.signalCode, null, app.output());
    const result = await read();
    if (result) return result;
    await delay(150);
  }
  throw new Error(`${description}\n${app.output()}`);
}

async function readJSON(url) {
  try {
    const response = await fetch(url, { signal: AbortSignal.timeout(1000) });
    if (response.ok) return await response.json();
  } catch {
    // Слушатель и окно запускаются после запуска процесса.
  }
  return null;
}

async function installFromWindow(page, app, profile, install, target) {
  await page.locator("#catalog-sidebar-toggle").click();
  await page.locator('[data-action="navigate"][data-view="settings"]').click();
  await page.locator('[data-action="release-check"]').click();
  assert.equal(await page.locator("#release-installed").textContent(), version);
  await page.locator('#modal-form [type="submit"]').click();

  const update = page.locator(`[data-prepare-release="${target}"]`);
  await update.waitFor({ timeout: 30000 });
  console.log(`Нативное окно Windows нашло выпуск ${target}.`);
  await update.locator('[data-prepare="Prepare"]').click();
  const installButton = update.locator('[data-prepare="Install"]');
  try {
    await installButton.waitFor({ timeout: 180000 });
  } catch (error) {
    throw new Error(await update.locator('[role="status"]').textContent(), { cause: error });
  }
  console.log(`Пакет ${target} проверен и готов к установке.`);
  await installButton.click().catch((error) => {
    // Процесс может закрыть WebView2 до подтверждения нажатия.
    if (!page.isClosed()) throw error;
  });

  const reportPath = join(profile, ".desktop-update-result.json");
  const deadline = Date.now() + 100000;
  let report;
  while (Date.now() < deadline) {
    try {
      report = JSON.parse(await readFile(reportPath, "utf8"));
    } catch (error) {
      if (error.code !== "ENOENT") throw error;
    }
    if (report && !report.pending) break;
    await delay(250);
  }
  assert.ok(report && !report.pending && !report.error, JSON.stringify(report));
  assert.equal(app.child.exitCode, 0, app.output());
  assert.equal(report.version, target);
  assert.equal(await realpath(report.previous), await realpath(install));
  const updated = join(temp, `foliowake-${target}-windows-${arch}`);
  assert.equal(await realpath(report.install), await realpath(updated));
  const recovery = await realpath(report.recovery);
  const recoveryPath = relative(await realpath(temp), recovery);
  assert.ok(recoveryPath && recoveryPath !== ".." && !recoveryPath.startsWith("..\\") && !isAbsolute(recoveryPath));

  console.log(`Установщик подтвердил запуск ${target}.`);
  // Завершаем дочернее окно, принадлежащее только этому временному профилю.
  const { stdout } = await windowsShell(
    "Get-CimInstance Win32_Process -Filter \"Name = 'Foliowake.exe'\" | " +
    "Where-Object { $_.CommandLine -like ('*' + $env:FOLIOWAKE_SMOKE_RUN + '*--foliowake-install-ready*') } | " +
    "ForEach-Object { taskkill /F /T /PID $_.ProcessId; if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE } }",
    { ...process.env, FOLIOWAKE_SMOKE_RUN: basename(temp) },
  );
  if (stdout.trim()) console.log(stdout.trim());
  await assertMachine(join(updated, "Foliowake.exe"));
  const publishedCLI = join(updated, "foliowake-cli.exe");
  await assertMachine(publishedCLI);
  assert.equal((await run(publishedCLI, ["version"])).stdout.trim(), "Foliowake " + target);
  return { updatedCLI: publishedCLI, recovery };
}

const stem = `foliowake-${version}-windows-${arch}`;
const zip = resolve(artifact, stem + ".zip");
const sums = (await readFile(resolve(artifact, "SHA256SUMS"), "utf8")).split(/\r?\n/);
const entries = sums.map((line) => line.match(/^([0-9a-f]{64})\s+\*?(?:\.\/)?(.+)$/))
  .filter((entry) => entry && entry[2] === stem + ".zip");
assert.equal(entries.length, 1, "В манифесте должна быть одна сумма этого ZIP.");
assert.equal(sha256(await readFile(zip)), entries[0][1], "Контрольная сумма ZIP отличается от манифеста.");

const temp = await mkdtemp(join(tmpdir(), "foliowake-win-release-"));
const packageDir = join(temp, stem);
const profile = join(temp, "test profile");
const cli = join(packageDir, "foliowake-cli.exe");
const desktop = join(packageDir, "Foliowake.exe");
const title = "Проверка Windows Foliowake";
const passage = "Текст книги из архива Windows доступен в читалке.";
const book = join(temp, title + ".txt");
const original = Buffer.from(`${title}\n\n${passage}\n`);
let app, browser, failure;
try {
  await windowsShell("Expand-Archive -LiteralPath $env:FOLIOWAKE_SMOKE_ZIP -DestinationPath $env:FOLIOWAKE_SMOKE_DIR -ErrorAction Stop", {
    ...process.env, FOLIOWAKE_SMOKE_ZIP: zip, FOLIOWAKE_SMOKE_DIR: temp,
  });
  await assertMachine(cli);
  assert.equal((await run(cli, ["version"])).stdout.trim(), "Foliowake " + version);
  await writeFile(book, original);
  await run(cli, ["import", "--data", profile, "--id", "windows-smoke", "--path", book]);
  let page;
  const settingsPath = join(profile, "settings.json");
  const preferences = JSON.parse(await readFile(settingsPath, "utf8"));
  preferences.appearance.language = "ru";
  await writeFile(settingsPath, JSON.stringify(preferences));
  if (arch === "386") {
    const launcher = join(packageDir, "Foliowake.cmd");
    await readFile(launcher);
    app = launch("pwsh", ["-NoProfile", "-NonInteractive", "-Command",
      "& $env:FOLIOWAKE_SMOKE_LAUNCHER --data $env:FOLIOWAKE_SMOKE_PROFILE; exit $LASTEXITCODE"], {
      cwd: packageDir,
      env: { ...process.env, FOLIOWAKE_SMOKE_LAUNCHER: launcher, FOLIOWAKE_SMOKE_PROFILE: profile },
    });
    await app.started;
    const origin = await waitFor(app, "Браузерный запуск не сообщил адрес.", () => app.output().match(/http:\/\/127\.0\.0\.1:\d+/)?.[0]);
    browser = await chromium.launch({ channel: "msedge", timeout: 15000 });
    page = await browser.newPage();
    await page.goto(origin);
    const settings = await page.request.get(origin + "/api/v1/settings");
    assert.equal(settings.headers()["x-libreshelf-release-automatic"], "1", "Foliowake.cmd должен запустить режим браузерной сборки.");
  } else {
    await assertMachine(desktop);
    const port = await freePort();
    const endpoint = `http://127.0.0.1:${port}`;
    const updateEnvironment = {
      ...process.env,
      WEBVIEW2_USER_DATA_FOLDER: join(temp, "webview"),
      WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS: `--remote-debugging-address=127.0.0.1 --remote-debugging-port=${port}`,
    };
    app = launch(desktop, ["--data-dir", profile, "--mobile-listen="], { cwd: packageDir, env: updateEnvironment });
    await app.started;
    await waitFor(app, "Нативный WebView2 не открыл тестовый CDP.", () => readJSON(endpoint + "/json/version"));
    browser = await chromium.connectOverCDP(endpoint, { timeout: 15000 });
    page = await waitFor(app, "В нативном WebView2 не появилось окно Foliowake.",
      () => browser.contexts().flatMap((context) => context.pages()).find((tab) => /^http:\/\/127\.0\.0\.1:\d+\//.test(tab.url())));
    await page.waitForFunction(() => typeof window.mygo?.call === "function", undefined, { timeout: 10000 });
    await windowsShell("if ((Get-Process -Id $env:FOLIOWAKE_SMOKE_PID -ErrorAction Stop).MainWindowHandle -eq [IntPtr]::Zero) { throw 'Foliowake did not open a visible Windows window.' }", {
      ...process.env, FOLIOWAKE_SMOKE_PID: String(app.child.pid),
    });
  }
  page.setDefaultTimeout(10000);
  const health = await page.request.get(new URL("/api/v1/health", page.url()).href);
  assert.equal((await health.json()).version, version);
  await page.locator(".catalog-main [data-book]").filter({ has: page.getByText(title, { exact: true }) }).press("Enter");
  await page.frameLocator("#book-frame").getByText(passage, { exact: true }).waitFor();
  const saved = page.waitForResponse((response) => response.request().method() === "POST" && response.url().endsWith("/annotations"));
  await page.getByRole("button", { name: "Поставить закладку", exact: true }).click();
  assert.ok((await saved).ok(), "Читалка не сохранила закладку.");
  const assertBookmark = async (binary, data) => {
    const notes = JSON.parse((await run(binary, ["export-notes", "--data", data])).stdout);
    assert.ok(notes.some((note) => note.kind === "bookmark" && note.book_title === title &&
      note.position?.content_id === "sha256:" + sha256(original)), "Закладка проверочной книги не сохранилась.");
  };
  if (updateTo) {
    const previousBinary = sha256(await readFile(desktop));
    const { updatedCLI, recovery } = await installFromWindow(page, app, profile, packageDir, updateTo);
    assert.equal(sha256(await readFile(desktop)), previousBinary);
    await assertBookmark(updatedCLI, profile);
    await assertBookmark(cli, recovery);
    console.log(`${stem}: ${version} → ${updateTo} из окна WebView2, перезапуск и восстановление закладки подтверждены.`);
  } else {
    await app.stop();
    await assertBookmark(cli, profile);
  }
  assert.deepEqual(await readFile(book), original);
  if (!updateTo) console.log(`${stem}: ${arch === "386" ? "Foliowake.cmd + Edge" : "Foliowake.exe + WebView2"}, чтение и сохранённая закладка проверены.`);
} catch (error) {
  failure = error;
  console.error(error.stack);
  if (app) console.error(app.output());
  if (updateTo) {
    const report = await readFile(join(profile, ".desktop-update-result.json"), "utf8").catch(() => "");
    if (report) console.error(report);
  }
  throw error;
} finally {
  try {
    await app?.stop();
    await browser?.close().catch(() => {});
    if (updateTo) {
      await windowsShell(
        "$root = $env:FOLIOWAKE_SMOKE_ROOT + [IO.Path]::DirectorySeparatorChar; " +
        "Get-CimInstance Win32_Process -Filter \"Name = 'Foliowake.exe'\" | " +
        "Where-Object { $_.ExecutablePath -and $_.ExecutablePath.StartsWith($root, [StringComparison]::OrdinalIgnoreCase) } | " +
        "ForEach-Object { Stop-Process -Id $_.ProcessId -ErrorAction SilentlyContinue }",
        { ...process.env, FOLIOWAKE_SMOKE_ROOT: await realpath(temp) },
      );
    }
    await rm(temp, { recursive: true, force: true, maxRetries: 12, retryDelay: 250 });
  } catch (error) {
    if (!failure) throw error;
    console.error("Очистка тестовой папки завершилась ошибкой:", error);
  }
}
