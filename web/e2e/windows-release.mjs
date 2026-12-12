import assert from "node:assert/strict";
import { execFile, spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { once } from "node:events";
import { mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { promisify } from "node:util";
import { chromium } from "playwright";

const [artifact, version, arch] = process.argv.slice(2);
const machine = { amd64: 0x8664, arm64: 0xaa64, "386": 0x014c }[arch];
assert.ok(artifact && /^\d+\.\d+\.\d+$/.test(version) && machine, "Укажите папку артефакта, версию и архитектуру ZIP.");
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
let app, browser;
try {
  await windowsShell("Expand-Archive -LiteralPath $env:FOLIOWAKE_SMOKE_ZIP -DestinationPath $env:FOLIOWAKE_SMOKE_DIR -ErrorAction Stop", {
    ...process.env, FOLIOWAKE_SMOKE_ZIP: zip, FOLIOWAKE_SMOKE_DIR: temp,
  });
  await assertMachine(cli);
  assert.equal((await run(cli, ["version"])).stdout.trim(), "Foliowake " + version);
  await writeFile(book, original);
  await run(cli, ["import", "--data", profile, "--id", "windows-smoke", "--path", book]);
  let page;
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
    app = launch(desktop, ["--data-dir", profile, "--mobile-listen="], {
      cwd: packageDir,
      env: {
        ...process.env,
        WEBVIEW2_USER_DATA_FOLDER: join(temp, "webview"),
        WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS: `--remote-debugging-address=127.0.0.1 --remote-debugging-port=${port}`,
      },
    });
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
  await app.stop();
  const notes = JSON.parse((await run(cli, ["export-notes", "--data", profile])).stdout);
  assert.ok(notes.some((note) => note.kind === "bookmark" && note.book_title === title &&
    note.position?.content_id === "sha256:" + sha256(original)), "Закладка проверочной книги не сохранилась.");
  assert.deepEqual(await readFile(book), original);
  console.log(`${stem}: ${arch === "386" ? "Foliowake.cmd + Edge" : "Foliowake.exe + WebView2"}, чтение и сохранённая закладка проверены.`);
} catch (error) {
  if (app) console.error(app.output());
  throw error;
} finally {
  try {
    await app?.stop();
  } finally {
    await browser?.close().catch(() => {});
    await rm(temp, { recursive: true, force: true, maxRetries: 8, retryDelay: 250 });
  }
}
