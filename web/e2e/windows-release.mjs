import assert from "node:assert/strict";
import { execFile, execFileSync, spawn } from "node:child_process";
import { createHash, createPublicKey } from "node:crypto";
import { once } from "node:events";
import { mkdtemp, readFile, realpath, rm, writeFile } from "node:fs/promises";
import { createServer as createHTTPServer } from "node:http";
import { request as httpsRequest } from "node:https";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { basename, isAbsolute, join, relative, resolve } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { connect as tlsConnect } from "node:tls";
import { promisify } from "node:util";
import { chromium } from "playwright";

const [artifact, version, arch, updateTo, published] = process.argv.slice(2);
const machine = { amd64: 0x8664, arm64: 0xaa64, "386": 0x014c }[arch];
assert.ok(artifact && /^\d+\.\d+\.\d+$/.test(version) && machine, "Укажите папку артефакта, версию и архитектуру ZIP.");
assert.ok(!updateTo || (arch !== "386" && published && /^\d+\.\d+\.\d+$/.test(updateTo)), "Укажите исходный и целевой нативные выпуски.");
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

async function freePort(home = false) {
  const host = home ? "0.0.0.0" : "127.0.0.1";
  for (let attempt = 0; attempt < 5; attempt++) {
    const probe = createServer().listen(0, host);
    await once(probe, "listening");
    try {
      const { port } = probe.address();
      if (!home) return port;
      const adjacent = createServer().listen(port - 1, host);
      try {
        await once(adjacent, "listening");
        return port;
      } catch (error) {
        if (error.code !== "EADDRINUSE" && error.code !== "EACCES") throw error;
      } finally {
        if (adjacent.listening) await new Promise((done) => adjacent.close(done));
      }
    } finally {
      await new Promise((done) => probe.close(done));
    }
  }
  throw new Error("Не удалось выделить два соседних порта домашнего сервера.");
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
      } catch (error) {
        // Edge can exit a helper while taskkill is traversing the process tree.
        const reasons = error.stderr?.match(/^Reason: .+$/gm);
        if (!reasons?.length || reasons.some((reason) => reason.trim() !== "Reason: There is no running instance of the task.")) {
          throw error;
        }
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

function homeCertificate(port) {
  return new Promise((resolve, reject) => {
    // Первый обмен получает только сертификат. Токены отправляются после проверки ключа.
    const socket = tlsConnect({ host: "127.0.0.1", port, rejectUnauthorized: false });
    socket.setTimeout(1500, () => socket.destroy(new Error("Не отвечает HTTPS домашнего сервера.")));
    socket.once("error", reject);
    socket.once("secureConnect", () => {
      const certificate = socket.getPeerX509Certificate();
      socket.destroy();
      if (certificate) resolve(certificate);
      else reject(new Error("Домашний сервер не вернул сертификат."));
    });
  });
}

function homeRequest(port, certificate, path, { token, method = "GET", body, status = 200 } = {}) {
  return new Promise((resolve, reject) => {
    const payload = body === undefined ? undefined : JSON.stringify(body);
    const headers = { "X-LibreShelf-Client": "android" };
    if (token) headers.Authorization = "Bearer " + token;
    if (payload !== undefined) {
      headers["Content-Type"] = "application/json";
      headers["Content-Length"] = Buffer.byteLength(payload);
    }
    const req = httpsRequest({
      host: "127.0.0.1", port, path: "/api/v1" + path, method, headers,
      ca: certificate.toString(), agent: false, signal: AbortSignal.timeout(6000),
    }, async (res) => {
      try {
        assert.equal(res.statusCode, status, method + " " + path);
        if (status !== 200) {
          res.resume();
          resolve(null);
          return;
        }
        let contents = "";
        for await (const chunk of res.setEncoding("utf8")) contents += chunk;
        resolve(JSON.parse(contents));
      } catch (error) {
        res.destroy();
        reject(error);
      }
    });
    req.once("error", reject);
    req.end(payload);
  });
}

async function homeKey(profile, certificate) {
  const key = createPublicKey(await readFile(join(profile, ".mobile-tls-key"))).export({ type: "spki", format: "der" });
  const presented = certificate.publicKey.export({ type: "spki", format: "der" });
  assert.equal(sha256(presented), sha256(key), "HTTPS не использует ключ тестового профиля.");
  return sha256(key);
}

async function withPublishedHome(profile, address, port, verify) {
  const homeApp = launch(join(published, "Foliowake.exe"), ["--data-dir", profile, "--mobile-listen", address], { cwd: published });
  try {
    await homeApp.started;
    const certificate = await waitFor(homeApp, "Опубликованный Windows не запустил домашний HTTPS.",
      () => homeCertificate(port).catch(() => null));
    return await verify(certificate);
  } finally {
    await homeApp.stop();
  }
}

async function seedHomeProfile(profile, address, port, contentID) {
  return withPublishedHome(profile, address, port, async (certificate) => {
    const fingerprint = await homeKey(profile, certificate);
    const owner = (await readFile(join(profile, ".mobile-access"), "utf8")).trim();
    const home = (path, options) => homeRequest(port, certificate, path, options);
    assert.equal((await home("/health", { token: owner })).version, version);
    assert.equal((await home("/auth/profile", { token: owner })).id, "owner");
    const { invite } = await home("/auth/device-invites", { token: owner, method: "POST" });
    const device = await home("/auth/device-redeem", { method: "POST", body: { invite } });
    assert.ok(device.profile.device && device.token, "Опубликованный выпуск не подключил тестовое устройство.");
    const { items } = await home("/books?limit=2", { token: device.token });
    assert.equal(items.length, 1);
    const bookID = items[0].id;
    const position = { content_id: contentID, chapter: 0, block: 1, offset: 4, fraction: 0.625 };
    const { state } = await home("/books/" + bookID + "/state", {
      token: device.token, method: "PATCH", body: { status: "reading", position },
    });
    assert.equal(state.position.fraction, position.fraction);
    return { address, port, fingerprint, owner, device, bookID, position: state.position };
  });
}

async function assertHomeProfile(profile, home, installedVersion, certificate) {
  certificate ??= await homeCertificate(home.port);
  assert.equal(await homeKey(profile, certificate), home.fingerprint, "Изменился ключ домашнего HTTPS.");
  const request = (path, options) => homeRequest(home.port, certificate, path, options);
  assert.equal((await request("/health", { token: home.owner })).version, installedVersion);
  await request("/auth/profile", { status: 401 });
  assert.equal((await request("/auth/profile", { token: home.owner })).id, "owner");
  const account = await request("/auth/profile", { token: home.device.token });
  assert.equal(account.id, home.device.profile.id);
  assert.equal(account.device, true);
  const book = await request("/books/" + home.bookID, { token: home.device.token });
  assert.equal(book.state.status, "reading");
  assert.deepEqual(book.state.position, home.position);
}

async function installFromWindow(page, app, profile, install, target, home) {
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


  await assertHomeProfile(profile, home, target);
  console.log(`Установщик подтвердил запуск ${target} с прежним домашним подключением.`);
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
  return { updatedCLI: publishedCLI, recovery, installed: updated };
}

async function openPackage(install, profile, mobileAddress = "") {
  let app, browser, page;
  try {
    if (arch === "386") {
      const launcher = join(install, "Foliowake.cmd");
      await readFile(launcher);
      app = launch("pwsh", ["-NoProfile", "-NonInteractive", "-Command",
        "& $env:FOLIOWAKE_SMOKE_LAUNCHER --data $env:FOLIOWAKE_SMOKE_PROFILE; exit $LASTEXITCODE"], {
        cwd: install,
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
      const desktop = join(install, "Foliowake.exe");
      await assertMachine(desktop);
      const port = await freePort();
      const endpoint = `http://127.0.0.1:${port}`;
      const updateEnvironment = {
        ...process.env,
        WEBVIEW2_USER_DATA_FOLDER: join(temp, "webview"),
        WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS: `--remote-debugging-address=127.0.0.1 --remote-debugging-port=${port}`,
      };
      app = launch(desktop, ["--data-dir", profile, "--mobile-listen", mobileAddress], { cwd: install, env: updateEnvironment });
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
    return { app, browser, page };
  } catch (error) {
    if (app) console.error(app.output());
    await browser?.close().catch(() => {});
    await app?.stop().catch((stopError) => console.error("Не удалось остановить окно Windows:", stopError));
    throw error;
  }
}

const opdsTitle = "Книга из Windows OPDS";
const opdsPassage = "Эта строка из тестового каталога доступна после его отключения.";
const opdsQuery = "windowsopdsprobe";
const opdsNoteText = "Заметка из окна Windows к скачанной книге.";
const opdsBook = Buffer.from(opdsTitle + "\n\n" + opdsPassage + "\n");

async function startOPDS() {
  const feed = (title, content) => '<feed xmlns="http://www.w3.org/2005/Atom"><title>' + title + "</title>" + content + "</feed>";
  const paths = new Map([
    ["/opds", ["application/atom+xml", feed("Проверочный OPDS", '<link rel="search" href="/search?q={searchTerms}"/>')]],
    ["/search?q=" + opdsQuery, ["application/atom+xml", feed("Результаты",
      "<entry><id>urn:book:windows-opds</id><title>" + opdsTitle + "</title>" +
      '<link rel="http://opds-spec.org/acquisition/open-access" href="/book.txt" type="text/plain"/></entry>')]],
    ["/book.txt", ["text/plain", opdsBook]],
  ]);
  const visits = [];
  const server = createHTTPServer((req, res) => {
    visits.push(req.url);
    const reply = paths.get(req.url);
    if (!reply) return res.writeHead(404).end();
    res.writeHead(200, { "Content-Type": reply[0] + "; charset=utf-8" }).end(reply[1]);
  }).listen(0, "127.0.0.1");
  await once(server, "listening");
  return {
    url: "http://127.0.0.1:" + server.address().port + "/opds",
    visits,
    async stop() {
      if (server.listening) await new Promise((resolve, reject) => server.close((error) => error ? reject(error) : resolve()));
    },
  };
}

const crashFrame = "libreshelf/reader.Open";
const crashPrivatePath = "PRIVATE-TEST-PATH";
const crashPrivateMessage = "synthetic-opaque-panic-message";

function assertCrashRedaction(text) {
  assert.ok(text.includes(crashFrame), "В диагностике нет разрешённого кадра.");
  assert.ok(![crashPrivatePath, crashPrivateMessage, "github.com/test/dependency.Secret"].some((value) => text.includes(value)),
    "В диагностике остались данные синтетической паники.");
}

async function saveSyntheticCrash(desktop, profile) {
  const fixture = new URL("../../tests/testdata/desktop-synthetic-crash.txt", import.meta.url);
  execFileSync(desktop, ["--foliowake-crash-monitor", profile], {
    input: await readFile(fixture), timeout: 15000, windowsHide: true,
  });
  const report = await readFile(join(profile, ".desktop-crash.json"), "utf8");
  assert.deepEqual(JSON.parse(report).frames, [crashFrame]);
  assertCrashRedaction(report);
}

async function assertCrashPreview(page) {
  await page.getByRole("searchbox", { name: "Название, автор или серия" }).waitFor();
  await page.getByRole("button", { name: "Foliowake · Фильтры и навигация", exact: true }).click();
  await page.getByRole("button", { name: "Сообщить о сбое", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Сообщить о сбое", exact: true });
  const preview = await dialog.getByRole("textbox", { name: "Диагностические данные", exact: true }).inputValue();
  assert.ok(preview.includes("Windows · " + arch), "В диагностике указана неверная платформа.");
  assertCrashRedaction(preview);
  await dialog.getByRole("link", { name: "Открыть черновик на GitHub", exact: true }).waitFor();
  await dialog.locator("footer").getByRole("button", { name: "Закрыть", exact: true }).click();
  assert.equal(await page.locator("#catalog-sidebar-toggle").getAttribute("aria-expanded"), "false");
  console.log("Windows WebView2: предпросмотр отчёта открыт, данные синтетической паники исключены.");
}

async function bookmark(page) {
  const saved = page.waitForResponse((response) => response.request().method() === "POST" && response.url().endsWith("/annotations"));
  await page.getByRole("button", { name: "Поставить закладку", exact: true }).click();
  const response = await saved;
  assert.ok(response.ok(), "Читалка не сохранила закладку.");
  return response.json();
}

async function openCatalogBook(page, title, passage) {
  await page.locator(".catalog-main [data-book]").filter({ has: page.getByText(title, { exact: true }) }).press("Enter");
  await page.frameLocator("#book-frame").getByText(passage, { exact: true }).waitFor();
}

async function downloadOPDSBook(page, opds) {
  await page.goto(new URL("/#library", page.url()).href);
  await page.getByRole("searchbox", { name: "Название, автор или серия" }).fill(opdsQuery);
  const result = page.locator(".library-opds .opds-entry").filter({ has: page.getByRole("heading", { name: opdsTitle, exact: true }) });
  await result.getByRole("button", { name: "Скачать TXT", exact: true }).click();
  const preview = page.getByRole("dialog", { name: "Предпросмотр книги", exact: true });
  await preview.getByRole("button", { name: "Читать", exact: true }).click();
  await page.frameLocator("#book-frame").getByText(opdsPassage, { exact: true }).waitFor();
  const marker = await bookmark(page);
  assert.ok(marker.id && marker.book_id && opds.visits.includes("/search?q=" + opdsQuery) && opds.visits.includes("/book.txt"),
    "Книга и её закладка должны прийти из тестового каталога OPDS.");
  const notesPanel = page.getByRole("button", { name: "Закладки и заметки", exact: true });
  if (await notesPanel.getAttribute("aria-expanded") !== "true") await notesPanel.click();
  const aside = page.locator(".reader-aside");
  await aside.getByRole("button", { name: "Заметки", exact: true }).click();
  await aside.getByRole("button", { name: "Новая заметка", exact: true }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("textbox", { name: "Заметка", exact: true }).fill(opdsNoteText);
  const saved = page.waitForResponse((response) => response.request().method() === "POST" && response.url().endsWith("/annotations"));
  await dialog.getByRole("button", { name: "Сохранить", exact: true }).click();
  const response = await saved;
  assert.ok(response.ok(), "Читалка не сохранила заметку.");
  const note = await response.json();
  assert.ok(note.id && note.book_id === marker.book_id && note.kind === "note" && note.text === opdsNoteText);
  await aside.getByText(opdsNoteText, { exact: true }).waitFor();
  await opds.stop();
  return { marker, note };
}

async function testLocaleMatrix(install, binary, root, source, title, passage) {
  const data = join(root, "locale profile");
  await run(binary, ["import", "--data", data, "--id", "locale-test", "--path", source]);
  const settings = join(data, "settings.json");
  const preferences = JSON.parse(await readFile(settings, "utf8"));
  assert.equal(preferences.appearance.language, "system");
  preferences.default_opds_disabled = true;
  await writeFile(settings, JSON.stringify(preferences));
  const labels = {
    en: { language: "Interface language", search: "Title, author or series", save: "Save settings", saved: "Settings saved" },
    ru: { language: "Язык интерфейса", search: "Название, автор или серия", save: "Сохранить настройки", saved: "Настройки сохранены" },
    kk: { language: "Интерфейс тілі", search: "Атауы, авторы немесе сериясы", save: "Баптауларды сақтау", saved: "Баптаулар сақталды" },
  };
  let expected = "system";
  for (const target of ["kk", "ru", "en", ""]) {
    const { app, browser, page } = await openPackage(install, data);
    try {
      if (expected === "system") {
        const system = await page.evaluate(() => navigator.languages.map(tag => tag.toLowerCase().split(/[-_]/)[0]));
        expected = system.find(language => Object.hasOwn(labels, language)) || "ru";
      }
      const readLanguage = expected;
      await page.goto(new URL("/#library", page.url()).href);
      await page.waitForFunction(value => document.documentElement.lang === value, expected);
      await page.getByRole("searchbox", { name: labels[expected].search, exact: true }).fill(title);
      await openCatalogBook(page, title, passage);
      await page.goto(new URL("/#settings", page.url()).href);
      const selector = page.getByRole("combobox", { name: labels[expected].language, exact: true });
      await selector.waitFor();
      assert.equal(await selector.inputValue(), target === "kk" ? "system" : expected);
      assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth + 1),
        `Settings overflow in ${expected}`);
      if (target) {
        await selector.selectOption(target);
        await page.getByRole("button", { name: labels[expected].save, exact: true }).click();
        await page.getByText(labels[target].saved, { exact: true }).waitFor();
        await page.waitForFunction(value => document.documentElement.lang === value, target);
        expected = target;
      }
      assert.equal(JSON.parse(await readFile(settings, "utf8")).appearance.language, target || expected);
      console.log(`Windows ${arch} locale PASS: ${readLanguage} reading and window layout, ${expected} saved.`);
    } finally {
      await app.stop();
      await browser.close().catch(() => {});
    }
  }
  await run(binary, ["verify", "--data", data]);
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
let app, browser, failure, home, opds;
try {
  await windowsShell("Expand-Archive -LiteralPath $env:FOLIOWAKE_SMOKE_ZIP -DestinationPath $env:FOLIOWAKE_SMOKE_DIR -ErrorAction Stop", {
    ...process.env, FOLIOWAKE_SMOKE_ZIP: zip, FOLIOWAKE_SMOKE_DIR: temp,
  });
  await assertMachine(cli);
  assert.equal((await run(cli, ["version"])).stdout.trim(), "Foliowake " + version);
  const importer = published ? join(published, "foliowake-cli.exe") : cli;
  if (importer !== cli) {
    await assertMachine(importer);
    assert.equal((await run(importer, ["version"])).stdout.trim(), "Foliowake " + version);
  }
  await writeFile(book, original);
  await run(importer, ["import", "--data", profile, "--id", "windows-smoke", "--path", book]);
  if (updateTo) {
    await assertMachine(join(published, "Foliowake.exe"));
    const port = await freePort(true);
    home = await seedHomeProfile(profile, "0.0.0.0:" + (port - 1), port, "sha256:" + sha256(original));
  }
  opds = await startOPDS();
  const settingsPath = join(profile, "settings.json");
  const preferences = JSON.parse(await readFile(settingsPath, "utf8"));
  preferences.appearance.language = "ru";
  preferences.default_opds_disabled = true;
  await writeFile(settingsPath, JSON.stringify(preferences));
  await run(cli, ["import", "--data", profile, "--kind", "opds", "--name", "Проверочный OPDS",
    "--url", opds.url, "--register-only"]);
  if (arch !== "386") await saveSyntheticCrash(desktop, profile);
  let page;
  ({ app, browser, page } = await openPackage(packageDir, profile, home?.address));
  const health = await page.request.get(new URL("/api/v1/health", page.url()).href);
  assert.equal((await health.json()).version, version);
  if (arch !== "386") await assertCrashPreview(page);
  await openCatalogBook(page, title, passage);
  await bookmark(page);
  const opdsAnnotations = await downloadOPDSBook(page, opds);
  console.log(stem + ": тестовая книга скачана из OPDS, закладка и заметка сохранены.");
  const assertOPDSAnnotations = async (binary, data) => {
    const notes = JSON.parse((await run(binary, ["export-notes", "--data", data])).stdout);
    for (const annotation of [opdsAnnotations.marker, opdsAnnotations.note]) {
      const restored = notes.find((note) => note.id === annotation.id);
      assert.ok(restored, "Запись скачанной книги исчезла: " + annotation.kind);
      assert.equal(restored.book_id, annotation.book_id);
      assert.equal(restored.kind, annotation.kind);
      assert.equal(restored.position?.content_id, "sha256:" + sha256(opdsBook));
      assert.deepEqual(restored.position, annotation.position);
      if (annotation.kind === "note") assert.equal(restored.text, opdsNoteText);
    }
  };
  const assertBookmark = async (binary, data) => {
    const notes = JSON.parse((await run(binary, ["export-notes", "--data", data])).stdout);
    assert.ok(notes.some((note) => note.kind === "bookmark" && note.book_title === title &&
      note.position?.content_id === "sha256:" + sha256(original)), "Закладка проверочной книги не сохранилась.");
  };
  let reopenedInstall = packageDir;
  let reopenedCLI = cli;
  if (updateTo) {
    const previousBinary = sha256(await readFile(desktop));
    await assertHomeProfile(profile, home, version);
    const { updatedCLI, recovery, installed } = await installFromWindow(page, app, profile, packageDir, updateTo, home);
    reopenedInstall = installed;
    reopenedCLI = updatedCLI;
    assert.equal(sha256(await readFile(desktop)), previousBinary);
    await assertBookmark(updatedCLI, profile);
    await assertBookmark(importer, recovery);
    await assertOPDSAnnotations(updatedCLI, profile);
    await assertOPDSAnnotations(importer, recovery);
    await withPublishedHome(recovery, home.address, home.port,
      (certificate) => assertHomeProfile(recovery, home, version, certificate));
    console.log(`${stem}: подтверждены закладка, авторизация устройства и прежний ключ HTTPS после обновления и отката.`);
  } else {
    await app.stop();
    await assertBookmark(cli, profile);
  }
  await browser.close().catch(() => {});
  ({ app, browser, page } = await openPackage(reopenedInstall, profile));
  await page.getByRole("searchbox", { name: "Название, автор или серия" }).fill(opdsTitle);
  await openCatalogBook(page, opdsTitle, opdsPassage);
  const notesPanel = page.getByRole("button", { name: "Закладки и заметки", exact: true });
  if (await notesPanel.getAttribute("aria-expanded") !== "true") await notesPanel.click();
  const aside = page.locator(".reader-aside");
  await aside.getByRole("button", { name: "Закладки", exact: true }).click();
  await aside.getByRole("button", { name: "Изменить запись", exact: true }).waitFor();
  await aside.getByRole("button", { name: "Заметки", exact: true }).click();
  await aside.getByText(opdsNoteText, { exact: true }).waitFor();
  await app.stop();
  await assertOPDSAnnotations(reopenedCLI, profile);
  console.log(stem + ": OPDS скачивание, холодный запуск без каталога, прежняя закладка и заметка проверены.");
  assert.deepEqual(await readFile(book), original);
  if (process.env.FOLIOWAKE_TEST_DESKTOP_LOCALES === "1") {
    await browser.close().catch(() => {});
    await testLocaleMatrix(reopenedInstall, reopenedCLI, temp, book, title, passage);
    assert.deepEqual(await readFile(book), original);
  }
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
    await opds?.stop();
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
