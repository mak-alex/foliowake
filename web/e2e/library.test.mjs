import assert from "node:assert/strict";
import { execFile, spawn } from "node:child_process";
import { once } from "node:events";
import { createServer } from "node:http";
import { mkdir, mkdtemp, readFile, rename, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { createInterface } from "node:readline";
import { after, before, test } from "node:test";
import { setTimeout as delay } from "node:timers/promises";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import { chromium } from "playwright";

const binary = process.env.LIBRESHELF_E2E_BINARY
  ? resolve(process.env.LIBRESHELF_E2E_BINARY)
  : fileURLToPath(new URL("../../bin/libreshelf", import.meta.url));
const fixture = "Океан подо льдом";
const runCLI = promisify(execFile);
const coveragePath = process.env.LIBRESHELF_BROWSER_COVERAGE;
const scriptCoverage = new Map();
const defaultOPDS = createServer((_, response) => {
  response.setHeader("Content-Type", "application/atom+xml");
  response.end('<feed xmlns="http://www.w3.org/2005/Atom"><title>Flibusta OPDS</title><link rel="search" type="application/atom+xml" href="/opds?q={searchTerms}"/></feed>');
});
let browser;

before(async () => {
  defaultOPDS.listen(0, "127.0.0.1");
  await once(defaultOPDS, "listening");
  browser = await chromium.launch({
    executablePath: process.env.LIBRESHELF_CHROME_EXECUTABLE,
    // Chromium использует системную локаль при выборе файлов с именами Unicode.
    env: process.platform === "linux" ? { ...process.env, LC_ALL: "C.UTF-8" } : process.env,
  });
});

for (const [locale, labels] of [
  ["en-US", { font: "Font family", storage: "Document cache, MB", network: "Allow external metadata", view: "Catalog view", covers: "Covers", reader: "Typography and navigation", updates: "Updates", dialog: "Foliowake updates", check: "Check for updates", latest: "Latest stable version" }],
  ["kk-KZ", { font: "Қаріп гарнитурасы", storage: "Құжаттар кэші, МБ", network: "Сыртқы метадеректерге рұқсат беру", view: "Каталог көрінісі", covers: "Мұқабалар", reader: "Типографика және навигация", updates: "Жаңартулар", dialog: "Foliowake жаңартулары", check: "Жаңартуларды тексеру", latest: "Соңғы тұрақты нұсқа" }],
]) test(`browser-settings-schema-locale ${locale} Настройки и схема переведены`, { timeout: 25000 }, async (t) => {
  const { page } = await openLibrary(t, { locale });
  const origin = new URL(page.url()).origin;
  await page.goto(origin + "/?preview=settings-schema#settings");
  const search = page.locator("#settings-search");
  await search.waitFor();
  for (const [query, label] of [["reader.font_family", labels.font], ["storage.cache_mb", labels.storage], ["network.allow_remote_metadata", labels.network], ["library.view", labels.view]]) {
    await search.fill(query);
    await page.getByLabel(label, { exact: true }).waitFor();
  }
  const view = page.getByRole("combobox", { name: labels.view });
  assert.equal(await view.locator('option[value="grid"]').textContent(), labels.covers);
  await search.fill("");
  await page.locator('[data-action="settings-group"][data-group="reader"]').click();
  await page.getByText(labels.reader, { exact: true }).waitFor();
  await page.route("**/api/v1/updates/check", (route) => route.fulfill({ json: { current: "0.3.7", latest: "0.4.0", newer: true, release_url: "https://github.com/mak-alex/foliowake/releases/tag/v0.4.0" } }));
  await page.getByRole("button", { name: labels.updates, exact: true }).click();
  const dialog = page.getByRole("dialog", { name: labels.dialog });
  await dialog.waitFor();
  await dialog.getByRole("button", { name: labels.check, exact: true }).click();
  await dialog.getByText(labels.latest, { exact: false }).waitFor();
});

test("browser-release-check Владелец проверяет стабильный выпуск из настроек", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t);
  const origin = new URL(page.url()).origin;
  const releaseURL = "https://github.com/mak-alex/foliowake/releases/tag/v0.4.0";
  const notes = "Плавная прокрутка.\n<em id='release-note-markup'>Новые форматы.</em>";
  let checks = 0;
  await page.route("**/api/v1/updates/check", async (route) => {
    assert.equal(route.request().method(), "POST");
    const current = (await page.request.get(origin + "/api/v1/health").then((response) => response.json())).version;
    if (++checks === 1) return route.fulfill({ status: 502, json: { error: "GitHub недоступен" } });
    return route.fulfill({ json: checks === 2 ? { current, latest: "0.4.0", release_url: releaseURL, notes, newer: true }
      : { current, latest: current, release_url: "https://github.com/mak-alex/foliowake/releases/tag/v" + current, newer: false } });
  });
  await page.goto(origin + "/#settings");
  await page.getByRole("button", { name: "Обновления", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Обновления Foliowake" });
  await dialog.getByText("Текущая версия", { exact: false }).waitFor();
  assert.equal(checks, 0, "Открытие настроек и диалога не запускает проверку");
  const check = dialog.getByRole("button", { name: "Проверить обновления", exact: true });
  await check.click();
  await dialog.getByText("GitHub недоступен", { exact: true }).waitFor();
  assert.equal(await dialog.getByRole("link", { name: "Выпуски на GitHub", exact: true }).getAttribute("href"), "https://github.com/mak-alex/foliowake/releases");
  assert.equal(await check.isEnabled(), true);
  await check.click();
  await dialog.getByText("Доступно обновление", { exact: true }).waitFor();
  await dialog.getByText("Последняя стабильная версия 0.4.0", { exact: true }).waitFor();
  assert.equal(await dialog.getByRole("link", { name: "Открыть выпуск на GitHub" }).getAttribute("href"), releaseURL);
  await dialog.getByText("Synology DSM. Установите пакет SPK через Центр пакетов.", { exact: true }).waitFor();
  assert.ok((await dialog.getByRole("link", { name: "Инструкция по установке и откату" }).getAttribute("href")).includes("docs/INSTALL.md"));
  assert.ok((await dialog.textContent()).includes(notes));
  assert.equal(await dialog.locator("#release-note-markup").count(), 0);
  await check.click();
  await dialog.getByText("Новых обновлений нет", { exact: true }).waitFor();
  assert.equal(await dialog.getByText("Что изменилось", { exact: true }).count(), 0);
  assert.equal(await dialog.getByText("Установка на сервере", { exact: true }).count(), 0);
  await page.keyboard.press("Escape");
  await dialog.waitFor({ state: "detached" });
  await page.route("**/api/v1/settings", async (route) => {
    const response = await route.fetch();
    const headers = { ...response.headers(), "X-LibreShelf-Access": "reader" };
    delete headers["x-libreshelf-release-check"];
    await route.fulfill({ response, headers });
  });
  await page.reload();
  await page.getByRole("button", { name: "Сохранить настройки", exact: true }).waitFor();
  assert.equal(await page.getByRole("button", { name: "Обновления", exact: true }).count(), 0);
  assert.equal(checks, 3);
});

test("browser-shtorm-owner-install Установка серверной модели требует подтверждения и показывает ход, отмену и повтор", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t);
  const origin = new URL(page.url()).origin;
  let state = { state: "missing_python", installed: [], download_bytes: 238897008 }, requests = [];
  await page.route("**/api/v1/narration/install", async (route) => {
    const method = route.request().method();
    if (method === "POST") {
      const data = route.request().postDataJSON();
      requests.push(data);
      state = { ...state, job: { id: String(requests.length), title: "Shtorm Fast Q8", state: "running", phase: "download", processed: 1024, total: 4096, message: "model.q8.gguf" } };
      return route.fulfill({ json: state.job });
    }
    if (method === "DELETE") {
      state = { ...state, job: { ...state.job, state: "cancelled" } };
      return route.fulfill({ json: state.job });
    }
    return route.fulfill({ json: state });
  });
  await page.route("**/api/v1/narration/voices", route => route.fulfill({ json: { voices: state.installed.includes("fast") ? [{id: "shtorm-fast-q8:default", language: "ru", label: "Диктор", model: "Shtorm Fast Q8"}] : [] } }));
  await page.goto(origin + "/#settings");
  await page.getByRole("button", { name: "Серверные голоса", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Серверные голоса" });
  const install = dialog.getByRole("button", { name: "Установить голос" });
  const refresh = dialog.getByRole("button", { name: "Проверить снова" });
  const confirm = dialog.getByRole("checkbox", { name: /Подтверждаю загрузку/ });
  await dialog.getByText(/Требуется Python|требуется Python/).waitFor();
  assert.ok(await install.isDisabled());
  state = { state: "ready", installed: ["slow"], download_bytes: 238897008 };
  await refresh.click();
  await dialog.getByText(/Shtorm Slow Q8 · Установлен/).waitFor();
  await dialog.getByText(/До .*MB · модель и словари/).waitFor();
  assert.equal(await confirm.isChecked(), false);
  await dialog.getByRole("combobox", { name: "Модель" }).selectOption("fast");
  assert.ok(await install.isDisabled());
  await confirm.check();
  await install.click();
  await dialog.getByText(/Загрузка и проверка файлов · model.q8.gguf/).waitFor();
  assert.equal(await dialog.locator("progress").getAttribute("max"), "4096");
  assert.equal(await dialog.locator("progress").getAttribute("value"), "1024");
  await dialog.getByRole("button", { name: "Отменить установку" }).click();
  await dialog.getByText("Установка отменена. Можно повторить.", { exact: true }).waitFor();
  assert.ok(await install.isDisabled());
  await confirm.check();
  await install.click();
  await dialog.getByText(/Загрузка и проверка файлов · model.q8.gguf/).waitFor();
  state = { ...state, job: { ...state.job, state: "failed", phase: "space", processed: 100, total: 238897008, error: "недостаточно свободного места для загрузки модели Shtorm" } };
  await dialog.getByText(/недостаточно свободного места для загрузки модели Shtorm · Нужно .*MB · Свободно/).waitFor();
  await confirm.check();
  await install.click();
  await dialog.getByText(/Загрузка и проверка файлов · model.q8.gguf/).waitFor();
  state = { ...state, installed: ["slow", "fast"], job: { ...state.job, state: "completed" } };
  await dialog.getByText(/Голос установлен и проверен/).waitFor();
  await dialog.getByText(/Shtorm Fast Q8 · Установлен/).waitFor();
  assert.deepEqual(requests, Array.from({ length: 3 }, () => ({ model: "fast", confirm: true })));
  await dialog.getByRole("button", { name: "Готово" }).click();
  await page.route("**/api/v1/settings", async route => {
    const response = await route.fetch(), headers = {...response.headers()};
    delete headers["x-libreshelf-narration-install"];
    await route.fulfill({ response, headers });
  });
  await page.reload();
  await page.getByRole("button", { name: "Сохранить настройки", exact: true }).waitFor();
  assert.equal(await page.getByRole("button", { name: "Серверные голоса", exact: true }).count(), 0);
});

test("browser-startup-locales Начальный экран и повторное подключение EN, RU и KK", { timeout: 30000 }, async (t) => {
  const { page: owner } = await openLibrary(t);
  const origin = new URL(owner.url()).origin;
  const backendError = "Временная ошибка сервера";
  for (const scenario of [
    ["en-US", "en", "Opening your library…", "Loading", "Could not connect to Foliowake", "Retry", "Details"],
    ["ru-RU", "ru", "Открываем вашу библиотеку…", "Загрузка", "Не удалось подключиться к Foliowake", "Повторить", "Подробности"],
    ["kk-KZ", "kk", "Кітапханаңыз ашылып жатыр…", "Жүктелуде", "Foliowake жүйесіне қосылу мүмкін болмады", "Қайталау", "Толығырақ"],
  ]) {
    const [locale, language, opening, loading, failure, retry, details] = scenario;
    const context = await browser.newContext({ locale, viewport: { width: 320, height: 720 } });
    const page = await context.newPage();
    if (language === "kk") await page.addInitScript(() => { Object.hasOwn = undefined; });
    const finish = Promise.withResolvers();
    let first = true;
    try {
      await page.route(origin + "/api/v1/settings", async (route) => {
        if (!first) return route.continue();
        first = false;
        await finish.promise;
        return route.fulfill({ status: 503, json: { error: backendError } });
      });
      await page.goto(origin, { waitUntil: "domcontentloaded" });
      const screen = page.locator("main.boot");
      await screen.getByText(opening, { exact: true }).waitFor({ timeout: 3000 });
      assert.equal(await page.locator("html").getAttribute("lang"), language);
      assert.equal(await screen.getByLabel(loading, { exact: true }).count(), 1);
      finish.resolve();
      await screen.getByRole("heading", { name: failure, exact: true }).waitFor();
      assert.equal(await page.locator("html").getAttribute("lang"), language);
      assert.equal(await screen.getByText(backendError, { exact: true }).isVisible(), false);
      await screen.getByText(details, { exact: true }).click();
      await screen.getByText(backendError, { exact: true }).waitFor();
      assert.ok(await page.evaluate(() => document.documentElement.scrollWidth === document.documentElement.clientWidth));
      await screen.getByRole("button", { name: retry, exact: true }).click();
      await screen.waitFor({ state: "detached" });
      assert.equal(await page.locator("html").getAttribute("lang"), language);
      const search = { en: "Title, author or series", ru: "Название, автор или серия", kk: "Атауы, авторы немесе сериясы" };
      await page.getByRole("searchbox", { name: search[language], exact: true }).waitFor();
    } finally {
      finish.resolve();
      await context.unrouteAll({ behavior: "wait" });
      await context.close();
    }
  }
});

test("browser-startup-language-restart Сохранённый язык доступен при холодном запуске", { timeout: 35000 }, async (t) => {
  const temp = await mkdtemp(join(tmpdir(), "foliowake-startup-"));
  let server;
  const contexts = [];
  t.after(async () => {
    for (const context of contexts) await context.close();
    if (server) await server.stop();
    await rm(temp, { recursive: true, force: true });
  });
  const profile = join(temp, "profile");
  const books = join(temp, "books");
  await mkdir(books);
  const title = "Көкжиектегі жарық";
  await writeFile(join(books, title + ".txt"), "Бүгін аспан ашық.");
  await runCLI(binary, ["import", "--data", profile, "--kind", "files", "--path", books]);
  server = await serve(profile);
  const { origin } = server;
  const options = { locale: "en-US", viewport: { width: 320, height: 720 } };
  const previous = await browser.newContext(options);
  contexts.push(previous);
  const settings = await previous.newPage();
  await settings.goto(origin + "/#settings");
  const selector = settings.getByRole("combobox", { name: "Interface language", exact: true });
  await selector.waitFor();
  assert.equal(await selector.inputValue(), "system");
  assert.deepEqual(await selector.locator("option").allTextContents(), ["System language", "English", "Русский", "Қазақша"]);
  await settings.getByRole("textbox", { name: "Search settings", exact: true }).fill("Қазақша");
  await selector.selectOption("kk");
  await settings.getByRole("button", { name: "Save settings", exact: true }).click();
  await settings.getByText("Баптаулар сақталды", { exact: true }).waitFor();
  assert.equal(await settings.locator("html").getAttribute("lang"), "kk");
  const storageState = await previous.storageState();

  await server.stop();
  server = await serve(profile, { port: new URL(origin).port });
  const restarted = await browser.newContext({ ...options, storageState });
  contexts.push(restarted);
  const page = await restarted.newPage();
  await page.route(origin + "/api/v1/settings", (route) =>
    route.fulfill({ status: 503, json: { error: "Библиотека временно недоступна" } }), { times: 1 });
  await page.goto(origin + "/#settings");
  await page.getByRole("heading", { name: "Foliowake жүйесіне қосылу мүмкін болмады", exact: true }).waitFor();
  assert.equal(await page.locator("html").getAttribute("lang"), "kk");
  await page.getByRole("button", { name: "Қайталау", exact: true }).click();
  const saved = page.getByRole("combobox", { name: "Интерфейс тілі", exact: true });
  await saved.waitFor();
  assert.equal(await saved.inputValue(), "kk");
  await page.getByRole("combobox", { name: "Екпін түсі", exact: true }).waitFor();
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth === document.documentElement.clientWidth));
  assert.equal((await page.request.get(origin + "/api/v1/settings").then((r) => r.json())).appearance.language, "kk");
  await page.getByRole("navigation", { name: "Негізгі бөлімдер", exact: true }).getByRole("button", { name: "Кітапхана", exact: true }).click();
  await page.getByRole("searchbox", { name: "Атауы, авторы немесе сериясы", exact: true }).fill(title);
  await page.getByRole("row", { name: title, exact: true }).waitFor();
  await page.getByText("1 кітап", { exact: true }).waitFor();

  // Новое начало native окна не разделяет localStorage со старым origin.
  const native = await browser.newContext(options);
  contexts.push(native);
  await native.addInitScript(() => { window.foliowakeStartupLanguage = "kk"; });
  const windowPage = await native.newPage();
  await windowPage.route(origin + "/api/v1/settings", (route) =>
    route.fulfill({ status: 503, json: { error: "Библиотека временно недоступна" } }), { times: 1 });
  await windowPage.goto(origin);
  await windowPage.getByRole("button", { name: "Қайталау", exact: true }).waitFor();
  assert.equal(await windowPage.locator("html").getAttribute("lang"), "kk");
});

test("browser-server-upgrade Обновление интерфейса ждёт сохранения открытой книги", { timeout: 45000 }, async (t) => {
  const temp = await mkdtemp(join(tmpdir(), "foliowake-browser-restart-"));
  const profile = join(temp, "profile"), books = join(temp, "books");
  const context = await browser.newContext({ locale: "ru-RU" });
  const page = await context.newPage();
  const saveGate = Promise.withResolvers();
  const phaseWait = { timeout: 8000 };
  let server;
  t.after(async () => {
    saveGate.resolve();
    try {
      await context.close();
      if (server) await server.stop();
    } finally {
      await rm(temp, { recursive: true, force: true });
    }
  });
  await mkdir(books);
  await writeFile(join(books, "Проверка перезапуска.txt"), Array.from({ length: 120 }, (_, i) =>
    `Абзац ${i + 1}. Позиция чтения остаётся на месте при смене версии.`).join("\n\n"));
  await runCLI(binary, ["import", "--data", profile, "--kind", "files", "--path", books]);
  server = await serve(profile);
  const origin = server.origin;
  const healthURL = origin + "/api/v1/health";
  const book = (await page.request.get(origin + "/api/v1/books").then((result) => result.json())).items[0];
  assert.ok(book?.id);
  const config = await page.request.get(origin + "/api/v1/settings").then((result) => result.json());
  config.reader.flow = "scroll";
  assert.ok((await page.request.put(origin + "/api/v1/settings", { headers: { "X-LibreShelf-Client": "web" }, data: config })).ok());
  const initialVersion = (await (await page.request.get(healthURL)).json()).version;
  await page.goto(origin + "/?book=" + book.id);
  await page.bringToFront();
  await page.waitForFunction(() => document.visibilityState === "visible", undefined, phaseWait);
  const chapter = page.frameLocator("#book-frame");
  await chapter.getByText(/Абзац 1\./).first().waitFor(phaseWait);
  await page.evaluate(() => { window.rolloutInitialDocument = true; });
  const refresh = page.getByRole("button", { name: "Обновить интерфейс", exact: true });
  const upgradeBinary = process.env.LIBRESHELF_E2E_UPGRADE_BINARY;
  if (upgradeBinary) {
    const previous = server;
    server = undefined;
    await previous.stop();
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    await page.getByText("Нет связи с приложением.", { exact: false }).waitFor(phaseWait);
    server = await serve(profile, { executable: resolve(upgradeBinary), port: new URL(origin).port });
    assert.equal(server.origin, origin);
    assert.notEqual((await (await page.request.get(healthURL)).json()).version, initialVersion);
    await refresh.waitFor(phaseWait);
  } else {
    await page.route(healthURL, (route) => route.fulfill({ json: { ready: true, version: initialVersion + "-test" } }));
  }
  // Переподключение может самостоятельно проверить версию до серии событий.
  await delay(3100);
  let checks = 0;
  page.on("request", (request) => { if (request.url() === healthURL) checks++; });
  await Promise.all([
    page.waitForResponse((response) => response.url() === healthURL && response.ok(), phaseWait),
    page.evaluate(() => {
      document.dispatchEvent(new Event("visibilitychange"));
      window.dispatchEvent(new Event("focus"));
      window.dispatchEvent(new Event("online"));
    }),
  ]).catch((cause) => { throw new Error("Нет ответа /health на события переподключения", { cause }); });
  await refresh.waitFor(phaseWait);
  assert.equal(checks, 1, "одновременные события должны запускать одну проверку");
  assert.equal(await page.getByRole("dialog").count(), 0);
  assert.equal(await page.evaluate(() => window.rolloutInitialDocument), true, "страница не перезагружается сама");

  await page.getByRole("button", { name: /^Командная палитра/ }).click(phaseWait);
  const dialog = page.getByRole("dialog");
  await dialog.waitFor(phaseWait);
  await refresh.evaluate((button) => button.click(), undefined, phaseWait);
  await page.getByText("Сначала завершите редактирование или закройте диалог.", { exact: true }).waitFor(phaseWait);
  assert.equal(await dialog.count(), 1);
  await page.keyboard.press("Escape");
  await dialog.waitFor({ state: "detached", ...phaseWait });

  const stateURL = origin + "/api/v1/books/" + book.id + "/state";
  const movedPosition = (request) => {
    if (request.url() !== stateURL || request.method() !== "PATCH") return false;
    const position = request.postDataJSON()?.position;
    return position && (position.block > 0 || position.offset > 0);
  };
  await page.route(stateURL, async (route) => {
    if (movedPosition(route.request())) await saveGate.promise;
    await route.continue();
  });
  const [saved] = await Promise.all([
    page.waitForRequest(movedPosition, phaseWait),
    chapter.getByText(/Абзац 65\./).evaluate((paragraph) => paragraph.scrollIntoView({ block: "start" }), undefined, phaseWait),
  ]).catch((cause) => { throw new Error("Нет сохранения новой позиции перед обновлением", { cause }); });
  const position = saved.postDataJSON().position;
  // Обновление повторно сохраняет ту же позицию, пока первый запрос ждёт ответа.
  await refresh.click(phaseWait);
  const storageKey = "libreshelf.pendingPosition." + book.id;
  await page.waitForFunction((key) => Boolean(JSON.parse(localStorage.getItem(key))?.inflight), storageKey, phaseWait);
  assert.equal(await page.evaluate(() => window.rolloutInitialDocument), true, "ожидается подтверждение сохранения");
  const reloaded = page.waitForEvent("framenavigated", { predicate: (frame) => frame === page.mainFrame(), ...phaseWait });
  saveGate.resolve();
  await reloaded.catch((cause) => { throw new Error("Нет перезагрузки после подтверждения сохранения", { cause }); });
  await chapter.getByText(/Абзац 65\./).waitFor(phaseWait);
  assert.equal(await page.evaluate(() => window.rolloutInitialDocument), undefined);
  assert.equal(await refresh.count(), 0);
  const restored = await page.request.get(origin + "/api/v1/books/" + book.id).then((result) => result.json());
  assert.equal(restored.state.position.content_id, position.content_id);
  assert.equal(restored.state.position.block, position.block);
  assert.equal(restored.state.position.offset, position.offset);
  assert.equal(restored.state.position.fraction, position.fraction);
});

test("browser-server-upgrade-native Окно MyGo использует штатный механизм обновления", { timeout: 15000 }, async (t) => {
  const { page } = await openLibrary(t);
  await page.addInitScript(() => { window.mygo = { call: async () => null }; });
  let checks = 0;
  await page.route("**/api/v1/health", (route) => {
    checks++;
    return route.fulfill({ json: { ready: true, version: "88.0.0" } });
  });
  await page.reload();
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).waitFor();
  await page.evaluate(() => {
    document.dispatchEvent(new Event("visibilitychange"));
    window.dispatchEvent(new Event("focus"));
    window.dispatchEvent(new Event("online"));
  });
  await delay(150);
  assert.equal(checks, 0);
  assert.equal(await page.locator("[data-action=refresh-browser-interface]").count(), 0);
});

test("browser-lan-reader-policy Владелец сохраняет выбранные гостевые источники", { timeout: 30000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const origin = new URL(page.url()).origin;
  for (const [id, name] of [["books", "Книги"], ["comics", "Комиксы"]]) {
    const response = await page.request.post(origin + "/api/v1/sources", {
      headers: { "X-LibreShelf-Client": "test" },
      data: { id, name, kind: "files", path: temp, enabled: true },
    });
    assert.ok(response.ok(), await response.text());
  }
  await page.goto(origin + "/#settings");
  const label = "Источники веб-читалки по HTTP";
  const control = page.getByRole("button", { name: label, exact: true });
  const dialog = page.getByRole("dialog", { name: label, exact: true });
  await control.click();
  await dialog.getByRole("checkbox", { name: "Комиксы", exact: true }).uncheck();
  await dialog.getByRole("button", { name: "Сохранить", exact: true }).click();
  await dialog.waitFor({ state: "detached" });
  await page.reload();
  await control.click();
  assert.equal(await dialog.getByRole("checkbox", { name: "Книги", exact: true }).isChecked(), true);
  assert.equal(await dialog.getByRole("checkbox", { name: "Комиксы", exact: true }).isChecked(), false);
});

test("browser-lan-reader Домашний каталог уточняет карточку и открывает читалку без входа", { timeout: 45000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const owner = new URL(page.url()).origin;
  const title = "Книга в домашней сети";
  const fallbackTitle = "00123";
  const annotation = "Аннотация из файла книги";
  const chapter = "Дальний берег";
  const passage = "На горизонте зажёгся маяк.";
  const path = join(temp, `${title}.fb2`);
  await writeFile(path, `<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0"><description><title-info><genre>sf_adventure</genre><book-title>${title}</book-title><annotation><p>${annotation}</p></annotation><lang>ru</lang></title-info></description><body><section><title><p>Первый раздел</p></title><p>Пролог.</p></section><section><title><p>${chapter}</p></title><p>${passage}</p></section></body></FictionBook>`);
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Импортировать файлы", exact: true }).click();
  await (await chooser).setFiles(path);
  const id = await (await findBook(page, title)).getAttribute("data-book");
  const guest = "http://foliowake-dsm.invalid";
  const denied = [], withCredentials = [];
  let guestCoverRequests = 0;
  let detailsReady = false;
  let guestVersion = "10.0.0";
  const reads = /^\/api\/v1\/(?:health|settings(?:\/schema)?|sources|facets|books(?:\/[a-f0-9]{32}(?:\/(?:cover|excerpt))?)?|reader\/[^/]+\/(?:chapters|resources|pages|search)(?:\/.*)?)$/;
  await page.route(guest + "/**", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname;
    const method = request.method();
    if (path.startsWith("/downloads/")) {
      denied.push(`${method} ${path}`);
      return route.fulfill({ status: 403 });
    }
    if (path.startsWith("/api/v1/")) {
      if (request.headers().authorization || request.headers().cookie) withCredentials.push(path);
      const allowed = method === "GET" && reads.test(path) || method === "POST" && path === `/api/v1/books/${id}/open` ||
        method === "DELETE" && /^\/api\/v1\/reader\/[^/]+$/.test(path);
      if (!allowed) {
        denied.push(`${method} ${path}`);
        return route.fulfill({ status: 403, json: { error: "Недоступно в режиме чтения" } });
      }
    }
    const headers = { ...request.headers() };
    delete headers.host;
    delete headers.origin;
    delete headers.referer;
    delete headers.authorization;
    delete headers.cookie;
    if (path === "/api/v1/health") return route.fulfill({ json: { ready: true, version: guestVersion } });
    const response = await route.fetch({ url: owner + path + url.search, headers });
    if (path === "/api/v1/settings") {
      return route.fulfill({ response, headers: { ...response.headers(), "X-LibreShelf-Access": "lan-reader" } });
    }
    if (path === `/api/v1/books/${id}/cover`) {
      detailsReady = ++guestCoverRequests > 1;
      return route.fulfill({ response, headers: { ...response.headers(), "X-LibreShelf-Metadata-State": detailsReady ? "enriched" : "basic" } });
    }
    if (!detailsReady && path === "/api/v1/books") {
      const catalog = await response.json();
      for (const book of catalog.items) {
        if (book.id === id) {
          book.metadata = { title: fallbackTitle, language: "und" };
          book.metadata_state = "basic";
        }
      }
      return route.fulfill({ response, json: catalog });
    }
    return route.fulfill({ response });
  });
  const stored = "A".repeat(43);
  await page.addInitScript(({ guest, stored }) => {
    if (location.origin !== guest) return;
    Object.defineProperty(navigator, "userAgent", { value: navigator.userAgent + " Android" });
    if (!sessionStorage.getItem("libreshelf.token")) sessionStorage.setItem("libreshelf.token", stored);
  }, { guest, stored });
  await page.goto(guest + "/#access=" + "B".repeat(43));
  await page.locator(".book-card").getByText(fallbackTitle, { exact: true }).waitFor();
  await page.locator(".inspector").getByText(annotation, { exact: true }).waitFor();
  assert.ok(guestCoverRequests > 1, "Карточка должна обновиться после фонового извлечения");
  const card = await findBook(page, title);
  assert.equal(await page.evaluate(() => location.hash), "");
  assert.equal(await page.getByRole("dialog").count(), 0);
  assert.deepEqual(await page.locator(".topnav [data-view]").evaluateAll((buttons) => buttons.map((button) => button.dataset.view)), ["library", "reader"]);
  assert.equal(await page.locator("[data-action=import-files],[data-action=favorite],[data-action=rate]").count(), 0);
  await card.click({ button: "right" });
  assert.equal(await page.getByRole("menuitem", { name: "Экспортировать файл", exact: true }).count(), 0);
  await page.keyboard.press("Escape");
  await drawerToggle(page).click();
  await page.getByText("Локальный доступ · чтение", { exact: true }).waitFor();
  assert.equal(await page.locator('.sidebar [data-view="settings"]').count(), 0);
  await page.keyboard.press("Escape");
  await page.locator("#quick-theme").click();
  assert.equal(await page.locator("html").getAttribute("data-theme"), "sepia");
  await card.press("Enter");
  await page.frameLocator("#book-frame").getByText("Пролог.", { exact: true }).waitFor();
  assert.equal(await page.locator("[data-action=reader-bookmark],[data-action=narration-play]").count(), 0);
  await page.getByRole("searchbox", { name: "Поиск в книге", exact: true }).fill("маяк");
  await page.locator("[data-action=reader-result]").first().waitFor();
  await page.locator(".reader-toc").getByRole("button", { name: chapter, exact: true }).click();
  await page.frameLocator("#book-frame").getByText(passage, { exact: true }).waitFor();
  await page.getByText("Позиция сохранена в этом браузере", { exact: true }).waitFor();
  await page.setViewportSize({ width: 390, height: 844 });
  guestVersion = "10.0.1";
  await page.evaluate(() => window.dispatchEvent(new Event("online")));
  await page.getByRole("button", { name: "Обновить интерфейс", exact: true }).click();
  await page.locator(".reader-mobile-toolbar").waitFor();
  await page.frameLocator("#book-frame").getByText(passage, { exact: true }).waitFor();
  assert.equal(await page.locator("html").getAttribute("data-theme"), "sepia");
  assert.deepEqual(withCredentials, [], "Браузер не отправляет прежний токен гостевому серверу");
  assert.deepEqual(denied, [], "Гостевой интерфейс использует только маршруты каталога и читалки");
});

test("browser-opds Навигация, OpenSearch и форматы OPDS доступны из каталога", { timeout: 30000 }, async (t) => {
  const searchable = `<link rel="search" href="/description.xml" type="application/opensearchdescription+xml"/>`;
  const pageFeed = (title, content) => `<feed xmlns="http://www.w3.org/2005/Atom"><title>${title}</title>${content}</feed>`;
  const publication = (id, title) => `<entry><id>book:${id}</id><title>${title}</title><link rel="http://opds-spec.org/acquisition/open-access" type="application/fb2+zip" href="/b/${id}/fb2/opds"/><link rel="http://opds-spec.org/acquisition/open-access" type="application/epub+zip" href="/b/${id}/epub/opds"/></entry>`;
  const catalog = createServer((request, response) => {
    const url = new URL(request.url, "http://127.0.0.1");
    response.setHeader("Content-Type", "application/xml; charset=utf-8");
    switch (url.pathname) {
      case "/opds": return response.end(pageFeed("Тестовый каталог", `${searchable}<entry><title>Новинки</title><content>Книги за неделю</content><link href="/new" type="application/atom+xml"/></entry>`));
      case "/description.xml": return response.end(`<OpenSearchDescription xmlns="http://a9.com/-/spec/opensearch/1.1/"><Url type="application/atom+xml" template="/search?term={searchTerms}"/></OpenSearchDescription>`);
      case "/search": return response.end(pageFeed("Результаты поиска", url.searchParams.get("term") === "Книги + автор" ? `<entry><title>Поиск книг</title><link href="/new" type="application/atom+xml"/></entry>` : ""));
      case "/new": return response.end(pageFeed("Первая страница", `${publication("1", "Книга в Флибусте")}<link rel="next" href="/next"/>`));
      case "/next": return response.end(pageFeed("Вторая страница", publication("2", "Книга на второй странице")));
      default: response.writeHead(404).end();
    }
  });
  catalog.listen(0, "127.0.0.1");
  await once(catalog, "listening");
  t.after(() => new Promise((done) => catalog.close(done)));
  const { page } = await openLibrary(t, { viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });
  const response = await page.request.post(new URL("/api/v1/sources", page.url()).href, {
    headers: { "X-LibreShelf-Client": "test" },
    data: { kind: "opds", name: "Тестовый OPDS", url: `http://127.0.0.1:${catalog.address().port}/opds`, enabled: true },
  });
  assert.ok(response.ok(), await response.text());
  await page.goto(new URL("/#library", page.url()).href);
  // После добавления через API заново загрузим список источников бокового меню.
  await page.reload();
  await drawerToggle(page).tap();
  await page.locator(".sidebar").getByRole("button", { name: "Тестовый OPDS", exact: true }).tap();
  await page.waitForURL(/#opds$/);
  await page.getByRole("button", { name: /Новинки/ }).waitFor();
  assert.equal(await page.getByText("Каталог пуст.", { exact: true }).count(), 0);
  await page.getByRole("searchbox", { name: "Поиск OPDS", exact: true }).fill("Книги + автор");
  await page.getByRole("button", { name: "Найти", exact: true }).click();
  await page.getByRole("button", { name: "Поиск книг", exact: true }).click();
  await page.getByText("Книга в Флибусте", { exact: true }).waitFor();
  await page.getByRole("button", { name: "Скачать FB2", exact: true }).waitFor();
  await page.getByRole("button", { name: "Скачать EPUB", exact: true }).waitFor();
  await page.getByRole("button", { name: "Следующая страница", exact: true }).click();
  await page.getByText("Книга на второй странице", { exact: true }).waitFor();
  await page.getByRole("button", { name: "Назад в каталоге", exact: true }).click();
  await page.getByText("Книга в Флибусте", { exact: true }).waitFor();
});

test("browser-opds-kazakh Сетевой каталог и повтор поиска на казахском", { timeout: 35000 }, async (t) => {
  const name = "Частный тестовый каталог";
  const title = "Книга на второй странице";
  const query = "Синтетический OPDS запрос";
  const pendingSearch = Promise.withResolvers();
  const pendingPage = Promise.withResolvers();
  let searches = 0, pages = 0;
  const feed = (title, body) => `<feed xmlns="http://www.w3.org/2005/Atom"><title>${title}</title>${body}</feed>`;
  const publication = `<entry><id>urn:kk-opds-test</id><title>${title}</title><author><name>Исходный автор</name></author><link rel="http://opds-spec.org/acquisition" href="/book.fb2" type="application/x-fictionbook+xml"/></entry>`;
  const catalog = createServer(async (request, response) => {
    const url = new URL(request.url, "http://127.0.0.1");
    response.setHeader("Content-Type", "application/atom+xml");
    if (url.pathname === "/opds") {
      return response.end(feed(name, '<link rel="search" href="/search?q={searchTerms}" type="application/atom+xml"/><link rel="next" href="/next"/>'));
    }
    if (url.pathname === "/search" && url.searchParams.get("q") === query) {
      if (++searches === 1) {
        await pendingSearch.promise;
        return response.writeHead(503).end();
      }
      return response.end(feed("Ответ внешнего источника", publication));
    }
    if (url.pathname === "/next") {
      if (++pages === 1) {
        await pendingPage.promise;
        return response.writeHead(503).end();
      }
      return response.end(feed("Исходное название раздела", publication));
    }
    if (url.pathname === "/book.fb2") {
      response.setHeader("Content-Type", "application/x-fictionbook+xml; charset=utf-8");
      return response.end(fb2Book(title, [["Содержимое книги"]]));
    }
    response.writeHead(404).end();
  });
  catalog.listen(0, "127.0.0.1");
  await once(catalog, "listening");
  t.after(() => {
    pendingSearch.resolve();
    pendingPage.resolve();
    return new Promise((done) => catalog.close(done));
  });

  const { page } = await openLibrary(t, { locale: "kk-KZ", viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  await page.getByRole("button", { name: "Үлгі жинақты көру", exact: true }).click();
  await page.locator(".book-card").first().waitFor();
  const origin = new URL(page.url()).origin;
  const source = await page.request.post(origin + "/api/v1/sources", {
    headers: { "X-LibreShelf-Client": "test" },
    data: { kind: "opds", name, url: `http://127.0.0.1:${catalog.address().port}/opds`, enabled: true },
  });
  assert.ok(source.ok(), await source.text());
  await page.goto(origin + "/#library");
  await page.reload();
  await page.locator("#catalog-sidebar-toggle").click();
  await page.locator("#catalog-sidebar").getByRole("button", { name, exact: true }).waitFor();
  await page.locator("#catalog-sidebar-close").click();
  await page.getByRole("searchbox", { name: "Атауы, авторы немесе сериясы", exact: true }).fill(query);
  const results = page.locator(".library-opds");
  await results.getByText("Қосылған OPDS каталогтарынан іздеп жатырмыз…", { exact: true }).waitFor();
  pendingSearch.resolve();
  await results.getByText("Тексеру мүмкін болмады: " + name, { exact: false }).waitFor();
  assert.equal(searches, 1);
  await results.getByRole("button", { name: "Қайталау", exact: true }).click();
  await results.getByRole("heading", { name: "OPDS каталогынан табылды", exact: true }).waitFor();
  await results.getByRole("heading", { name: title, exact: true }).waitFor();
  await results.getByText("Исходный автор", { exact: true }).waitFor();
  assert.equal(searches, 2);

  await page.locator("#catalog-sidebar-toggle").click();
  await page.locator("#catalog-sidebar").getByRole("button", { name, exact: true }).click();
  await page.getByRole("searchbox", { name: "OPDS бойынша іздеу", exact: true }).waitFor();
  await page.getByRole("button", { name: "Келесі бет", exact: true }).click();
  await page.getByRole("status", { name: "Каталог жүктеліп жатыр…", exact: true }).waitFor();
  pendingPage.resolve();
  await page.getByRole("heading", { name: "Каталог қолжетімсіз", exact: true }).waitFor();
  await page.getByText("Каталог HTTP 503 жауабын қайтарды", { exact: true }).waitFor();
  assert.equal(pages, 1);
  await page.getByRole("button", { name: "Қайталау", exact: true }).click();
  await page.getByRole("heading", { name: "Исходное название раздела", exact: true }).waitFor();
  await page.getByRole("heading", { name: title, exact: true }).waitFor();
  await page.getByRole("button", { name: "Жүктеп алу FB2", exact: true }).click();
  const preview = page.getByRole("dialog", { name: "Кітапты алдын ала қарау", exact: true });
  await preview.getByRole("heading", { name: title, exact: true }).waitFor();
  await preview.getByRole("button", { name: "Бас тарту", exact: true }).click();
  await page.getByRole("button", { name: "Каталогта артқа", exact: true }).click();
  await page.getByRole("searchbox", { name: "OPDS бойынша іздеу", exact: true }).waitFor();
  assert.equal(pages, 2);
});

test("browser-opds-long-label Длинные ссылки и несколько форматов остаются внутри карточки OPDS", { timeout: 30000 }, async (t) => {
  const title = "СверхдлинноеНазваниеБезПробелов".repeat(4);
  const query = "Космические дневники";
  const series = `Все книги серии «Дневники исследователей дальних планет и забытых космических станций ${"ЭкспедицияБезОстановок".repeat(3)}»`;
  const feed = (title, content) => `<feed xmlns="http://www.w3.org/2005/Atom"><title>${title}</title>${content}</feed>`;
  const formats = ["fb2", "epub", "mobi", "pdf"].map((ext) => `<link rel="http://opds-spec.org/acquisition/open-access" href="/book.${ext}" type="application/octet-stream"/>`).join("");
  const entry = `<entry><id>urn:book:long</id><title>${title}</title><author><name>Лина Волна</name></author>${formats}<link rel="related" href="/series" type="application/atom+xml" title="${series}"/></entry>`;
  const catalog = createServer((request, response) => {
    const url = new URL(request.url, "http://127.0.0.1");
    response.setHeader("Content-Type", "application/atom+xml; charset=utf-8");
    if (url.pathname === "/opds") return response.end(feed("Проверочный каталог", '<link rel="search" href="/search?q={searchTerms}" type="application/atom+xml"/>'));
    if (url.pathname === "/search" && url.searchParams.get("q") === query) return response.end(feed("Результаты", entry));
    if (url.pathname === "/series") return response.end(feed("Книги серии", entry));
    response.writeHead(404).end();
  });
  catalog.listen(0, "127.0.0.1");
  await once(catalog, "listening");
  t.after(() => new Promise((done) => catalog.close(done)));

  const { page } = await openLibrary(t, { viewport: { width: 360, height: 820 }, hasTouch: true, isMobile: true });
  const origin = new URL(page.url()).origin;
  const created = await page.request.post(`${origin}/api/v1/sources`, {
    headers: { "X-LibreShelf-Client": "test" },
    data: { kind: "opds", name: "Проверочный каталог", url: `http://127.0.0.1:${catalog.address().port}/opds`, enabled: true },
  });
  assert.ok(created.ok(), await created.text());
  // После записи через API запускаем приложение заново с актуальным списком источников.
  await page.reload();
  await catalogSearch(page).fill(query);
  await page.getByRole("heading", { name: "Найдено в OPDS", exact: true }).waitFor();
  const verifyCard = async (scope, wraps) => {
    const card = scope.locator(".opds-entry").filter({ has: page.getByRole("heading", { name: title, exact: true }) });
    const related = card.getByRole("button", { name: series, exact: true });
    await related.waitFor();
    assert.equal(await card.locator(".opds-formats button").count(), 4);
    const geometry = await related.evaluate((button) => {
      const card = button.closest(".opds-entry");
      const panel = card.closest(".panel");
      const viewport = document.documentElement;
      const rect = card.getBoundingClientRect();
      const label = button.querySelector("span");
      const range = document.createRange();
      range.selectNodeContents(label);
      return {
        contained: [...card.querySelectorAll("button"), card.querySelector("h3")].every((element) => {
          const bounds = element.getBoundingClientRect();
          return bounds.left >= rect.left - 1 && bounds.right <= rect.right + 1;
        }),
        lineCount: range.getClientRects().length,
        overflow: Math.max(panel.scrollWidth - panel.clientWidth, viewport.scrollWidth - viewport.clientWidth, card.scrollWidth - card.clientWidth),
      };
    });
    assert.ok(geometry.contained && geometry.overflow <= 1, JSON.stringify(geometry));
    if (wraps) assert.ok(geometry.lineCount > 1, JSON.stringify(geometry));
    return related;
  };
  const seriesButton = await verifyCard(page.locator(".library-opds"), true);
  await seriesButton.tap();
  await page.waitForURL(/#opds$/);
  await page.getByRole("heading", { name: "Книги серии", exact: true }).waitFor();
  await verifyCard(page.locator(".page-inner"), true);
  await page.setViewportSize({ width: 1550, height: 940 });
  await verifyCard(page.locator(".page-inner"), false);
});

test("browser-metadata-search-spelling Общий поиск находит название с переставленными буквами", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { listDefault: true });
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  const book = page.getByRole("row", { name: fixture, exact: true });
  await book.waitFor();
  const query = "Окена подо льдом";
  const response = page.waitForResponse((reply) => {
    const url = new URL(reply.url());
    return url.pathname === "/api/v1/books" && url.searchParams.get("q") === query;
  });
  await catalogSearch(page).fill(query);
  const result = await response;
  assert.ok(result.ok(), await result.text());
  assert.deepEqual((await result.json()).items.map((book) => book.metadata.title), [fixture]);
  await book.waitFor();
});

test("browser-comic-opds Поиск находит CBR без расширения ссылки OPDS", { timeout: 30000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const networkTitle = "Injustice Year Two #002 — OPDS";
  const otherIssue = join(temp, "Tenth issue.cbz");
  const rar = join(temp, "Second issue.cbr");
  await runCLI("python3", ["-c", `
from base64 import b64decode
from struct import pack
from sys import argv
from zipfile import ZipFile
from zlib import crc32

pixel = b64decode("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+X2KsAAAAASUVORK5CYII=")
def info(title, issue):
    return ("<ComicInfo><Title>%s</Title><Series>Injustice — Year Two</Series>"
            "<Number>%s</Number></ComicInfo>" % (title, issue)).encode()
with ZipFile(argv[1], "w") as book:
    book.writestr("1.png", pixel)
    book.writestr("ComicInfo.xml", info("Выпуск десятый", "10"))

# RAR 4, stored files.
def block(kind, flags, fields=b""):
    header = pack("<BHH", kind, flags, 7 + len(fields)) + fields
    return pack("<H", crc32(header) & 0xffff) + header
with open(argv[2], "wb") as book:
    book.write(bytes.fromhex("526172211a0700") + block(0x73, 0, bytes(6)))
    for name, content in [(b"1.png", pixel), (b"ComicInfo.xml", info("Выпуск второй", "002"))]:
        fields = pack("<IIBIIBBHI", len(content), len(content), 3, crc32(content), 0, 20, 0x30, len(name), 0o100644)
        book.write(block(0x74, 0x8000, fields + name) + content)
    book.write(block(0x7b, 0))
`, otherIssue, rar]);
  const archive = await readFile(rar);
  const queries = ["Injustice Year Two #2", "Injustice Year Two #002"];
  const seen = [];
  const catalog = createServer((request, response) => {
    const url = new URL(request.url, "http://127.0.0.1");
    if (url.pathname === "/download/17") {
      response.setHeader("Content-Type", "application/x-cbr");
      return response.end(archive);
    }
    response.setHeader("Content-Type", "application/atom+xml");
    if (url.pathname === "/opds") {
      return response.end('<feed xmlns="http://www.w3.org/2005/Atom"><link rel="search" href="/search?q={searchTerms}" type="application/atom+xml"/></feed>');
    }
    if (url.pathname === "/search" && queries.includes(url.searchParams.get("q"))) {
      seen.push(url.searchParams.get("q"));
      return response.end(`<feed xmlns="http://www.w3.org/2005/Atom"><entry><id>urn:comic:17</id><title>${networkTitle}</title><link rel="http://opds-spec.org/acquisition" href="/download/17" type="application/x-cbr"/></entry></feed>`);
    }
    return response.writeHead(404).end();
  });
  catalog.listen(0, "127.0.0.1");
  await once(catalog, "listening");
  t.after(() => new Promise((done) => catalog.close(done)));
  const { origin } = new URL(page.url());
  const headers = { "X-LibreShelf-Client": "test" };
  const added = await page.request.post(origin + "/api/v1/imports/books", {
    headers, multipart: { files: { name: "Tenth issue.cbz", mimeType: "application/vnd.comicbook+zip", buffer: await readFile(otherIssue) } },
  });
  assert.ok(added.ok(), await added.text());
  const source = await page.request.post(origin + "/api/v1/sources", {
    headers, data: { id: "comic-search-opds", kind: "opds", name: "Тестовый OPDS комиксов", url: `http://127.0.0.1:${catalog.address().port}/opds`, enabled: true },
  });
  assert.ok(source.ok(), await source.text());
  await page.reload();
  await page.locator(".book-card").getByText("Выпуск десятый", { exact: true }).waitFor();

  const card = page.locator(".library-opds .opds-entry").filter({ hasText: networkTitle });
  for (const query of queries) {
    const reply = page.waitForResponse((response) => {
      const url = new URL(response.url());
      return url.pathname === "/api/v1/sources/comic-search-opds/browse" && url.searchParams.get("q") === query && response.ok();
    });
    await catalogSearch(page).fill(query);
    const feed = await (await reply).json();
    const exact = feed.entries.find((entry) => entry.metadata.title === networkTitle);
    assert.equal(exact?.format, "cbr");
    await card.getByRole("button", { name: "Скачать CBR", exact: true }).waitFor();
    assert.equal(await page.locator(".book-card").count(), 0);
  }
  assert.deepEqual(seen, queries);
  await card.getByRole("button", { name: "Скачать CBR", exact: true }).click();
  const preview = page.getByRole("dialog", { name: "Предпросмотр книги" });
  await preview.getByText("Выпуск второй", { exact: true }).waitFor();
  await preview.getByRole("button", { name: "Читать", exact: true }).click();
  await page.waitForFunction(() => document.getElementById("pdf-page-image")?.naturalWidth > 0);
});

test("browser-global-search-opds Общий поиск обращается к OPDS после пустой выдачи библиотеки", { timeout: 30000 }, async (t) => {
  const query = "Маяк + остров";
  const slowQuery = "Предыдущий запрос";
  const title = "Маяк на острове";
  const name = "Книжный OPDS";
  const recoveredTitle = "Остров из восстановленного OPDS";
  const finishRetry = Promise.withResolvers();
  let unavailableRequests = 0;
  const visits = [];
  const catalog = createServer(async (request, response) => {
    const url = new URL(request.url, "http://127.0.0.1");
    visits.push(url.pathname + url.search);
    response.setHeader("Content-Type", "application/atom+xml; charset=utf-8");
    if (url.pathname === "/opds") {
      return response.end('<feed xmlns="http://www.w3.org/2005/Atom"><title>Тестовый каталог</title><link rel="search" href="/search?q={searchTerms}" type="application/atom+xml"/></feed>');
    }
    if (url.pathname === "/search" && url.searchParams.get("q") === query) {
      return response.end(`<feed xmlns="http://www.w3.org/2005/Atom"><title>Результаты</title><entry><id>urn:book:1</id><title>${title}</title><author><name>Автор OPDS</name></author><summary>Аннотация из каталога</summary><link rel="http://opds-spec.org/acquisition" href="/book.fb2" type="application/x-fictionbook+xml"/></entry></feed>`);
    }
    if (url.pathname === "/unavailable") {
      if (++unavailableRequests === 1) return response.writeHead(504).end();
      return response.end('<feed xmlns="http://www.w3.org/2005/Atom"><title>Восстановленный каталог</title><link rel="search" href="/recovered?q={searchTerms}" type="application/atom+xml"/></feed>');
    }
    if (url.pathname === "/recovered" && url.searchParams.get("q") === query) {
      catalog.emit("opds-retry-started");
      await finishRetry.promise;
      return response.end(`<feed xmlns="http://www.w3.org/2005/Atom"><title>Результаты</title><entry><id>urn:book:2</id><title>${recoveredTitle}</title><link rel="http://opds-spec.org/acquisition" href="/book.fb2" type="application/x-fictionbook+xml"/></entry></feed>`);
    }
    if (url.pathname === "/search" && url.searchParams.get("q") === slowQuery) {
      catalog.emit("slow-search", response);
      return;
    }
    if (url.pathname === "/book.fb2") {
      response.setHeader("Content-Type", "application/x-fictionbook+xml; charset=utf-8");
      return response.end(fb2Book(title, [["Текст книги из OPDS."]]));
    }
    response.writeHead(404).end();
  });
  catalog.listen(0, "127.0.0.1");
  await once(catalog, "listening");
  t.after(() => new Promise((done) => catalog.close(done)));

  const { page } = await openLibrary(t);
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  const origin = new URL(page.url()).origin;
  const fixtureURL = `http://127.0.0.1:${catalog.address().port}`;
  const sources = [[name, "/opds", true], ["Отключённый OPDS", "/disabled", false], ["Недоступный OPDS", "/unavailable", true]];
  for (const [sourceName, path, enabled] of sources) {
    const response = await page.request.post(`${origin}/api/v1/sources`, {
      headers: { "X-LibreShelf-Client": "test" },
      data: { kind: "opds", name: sourceName, url: fixtureURL + path, enabled },
    });
    assert.ok(response.ok(), await response.text());
  }
  const browses = [];
  let localMissReceived = false;
  page.on("response", (response) => {
    const url = new URL(response.url());
    if (url.pathname === "/api/v1/books" && url.searchParams.get("q") === query && response.ok()) localMissReceived = true;
  });
  page.on("request", (request) => {
    const url = new URL(request.url());
    if (/^\/api\/v1\/sources\/[^/]+\/browse$/.test(url.pathname) && !url.pathname.includes("/flibusta-opds/") && url.searchParams.has("q")) {
      browses.push([url.searchParams.get("q"), url.searchParams.get("mode"), localMissReceived]);
    }
  });
  await page.goto(`${origin}/#library`);
  // Смена хеша не обновляет список, загруженный во время создания демоколлекции.
  // В боковой панели видны только первые пять источников.
  await Promise.all([
    page.waitForResponse(async (response) => {
      if (response.url() !== `${origin}/api/v1/sources` || !response.ok()) return false;
      const catalog = await response.json().catch(() => null);
      return sources.every(([sourceName, path, enabled]) => catalog?.items?.some((source) =>
        source.name === sourceName && source.url === fixtureURL + path && source.enabled === enabled));
    }),
    page.reload(),
  ]);
  await drawerToggle(page).click();
  await page.locator(".sidebar").getByRole("button", { name, exact: true }).waitFor();
  await drawerToggle(page).click();
  await page.locator(".book-card").first().waitFor();
  assert.deepEqual(visits, []);
  const localResponse = page.waitForResponse((response) => {
    const url = new URL(response.url());
    return url.pathname === "/api/v1/books" && url.searchParams.get("q") === fixture;
  });
  await findBook(page, fixture);
  assert.ok((await (await localResponse).json()).total > 0);
  assert.deepEqual(visits, []);

  await catalogSearch(page).fill(query);
  const results = page.getByRole("heading", { name: "Найдено в OPDS", exact: true });
  await results.waitFor();
  await page.getByRole("heading", { name: title, exact: true }).waitFor();
  await page.locator(".library-opds").getByRole("heading", { name, exact: true }).waitFor();
  await page.locator(".library-opds").getByText(/Не удалось проверить: Недоступный OPDS/).waitFor();
  assert.equal(new URL(page.url()).hash, "#library");
  const searches = visits.map((path) => new URL(path, fixtureURL)).filter((url) => url.pathname === "/search");
  assert.deepEqual(searches.map((url) => url.searchParams.get("q")), [query]);
  assert.ok(!visits.includes("/disabled"));
  assert.deepEqual(browses, [[query, "books", true], [query, "books", true]]);

  const opdsResults = page.locator(".library-opds");
  try {
    await Promise.all([
      once(catalog, "opds-retry-started", { signal: AbortSignal.timeout(5000) }),
      opdsResults.getByRole("button", { name: "Повторить", exact: true }).click(),
    ]);
    assert.equal(await opdsResults.getByRole("heading", { name: title, exact: true }).isVisible(), true,
      "Успешный результат должен оставаться видимым во время повтора");
  } finally {
    finishRetry.resolve();
  }
  await opdsResults.getByRole("heading", { name: recoveredTitle, exact: true }).waitFor();
  assert.equal(await opdsResults.getByRole("heading", { name: title, exact: true }).isVisible(), true);
  assert.equal(unavailableRequests, 2);
  assert.equal(visits.filter((path) => path.startsWith("/search?")).length, 1, "Повтор перезапросил уже доступный OPDS");
  assert.equal(browses.length, 3, "Повтор должен загрузить только сбойный источник");

  // Скачивание запускает фоновое обновление библиотеки, которое может
  // заменить кнопку «Повторить» между нажатием и отпусканием мыши.
  const card = opdsResults.locator(".opds-entry").filter({
    has: page.getByRole("heading", { name: title, exact: true }),
  });
  await card.getByRole("button", { name: "Скачать FB2", exact: true }).click();
  const preview = page.getByRole("dialog", { name: "Предпросмотр книги", exact: true });
  await preview.getByText(title, { exact: true }).waitFor();
  assert.ok(visits.includes("/book.fb2"));
  await preview.getByRole("button", { name: "Отмена", exact: true }).click();
  await preview.waitFor({ state: "hidden" });

  const [[slowResponse]] = await Promise.all([
    once(catalog, "slow-search"),
    catalogSearch(page).fill(slowQuery),
  ]);
  try {
    await Promise.all([
      page.waitForEvent("requestfailed", (request) => {
        const url = new URL(request.url());
        return url.pathname.endsWith("/browse") && url.searchParams.get("q") === slowQuery;
      }),
      findBook(page, fixture),
    ]);
    assert.equal(await page.locator(".library-opds").count(), 0);
  } finally {
    slowResponse.end();
  }
});

after(async () => {
  try {
    if (coveragePath) {
      const result = {};
      for (const [file, { functions }] of scriptCoverage) {
        const covered = [...functions.values()].filter(Boolean).length;
        result[file] = { covered, total: functions.size };
      }
      assert.ok(result["app.js"]?.covered > 0, "Chromium исполнил встроенный app.js");
      await writeFile(coveragePath, JSON.stringify(result, null, 2) + "\n");
    }
  } finally {
    try {
      await browser?.close();
    } finally {
      if (defaultOPDS.listening) await new Promise((done) => defaultOPDS.close(done));
    }
  }
});

async function serve(dataDir, { executable = binary, port = "0", headers } = {}) {
  const server = spawn(executable, ["serve", "--data", dataDir, "--addr", "127.0.0.1:" + port], {
    stdio: ["ignore", "pipe", "inherit"],
  });
  const closed = once(server, "close");
  const output = createInterface({ input: server.stdout });
  const timeout = new AbortController();
  try {
    const origin = await Promise.race([
      once(output, "line").then(([line]) => line.match(/http:\/\/127\.0\.0\.1:\d+/)?.[0]),
      closed.then(([code]) => { throw new Error(`Сервер завершился: ${code}`); }),
      delay(10000, undefined, { signal: timeout.signal }).then(() => {
        throw new Error("Сервер не сообщил адрес в течение 10 секунд");
      }),
    ]);
    assert.ok(origin, "Сборка CLI должна сообщить адрес сервера");
    const health = await fetch(`${origin}/api/v1/health`, { headers, signal: AbortSignal.timeout(5000) });
    assert.equal((await health.json()).ready, true);
    return {
      origin,
      async stop() {
        const deadline = setTimeout(() => server.kill("SIGKILL"), 12000);
        server.kill("SIGTERM");
        try {
          assert.deepEqual(await closed, [0, null], "Сервер должен завершиться штатно");
        } finally {
          clearTimeout(deadline);
          output.close();
        }
      },
    };
  } catch (error) {
    server.kill("SIGKILL");
    await closed.catch(() => {});
    output.close();
    throw error;
  } finally {
    timeout.abort();
  }
}

async function openLibrary(t, { listDefault = false, ...options } = {}) {
  const temp = await mkdtemp(join(tmpdir(), "libreshelf-browser-"));
  const profile = join(temp, "profile");
  let server;
  let tracing = false;
  let page;
  const errors = [];
  const context = await browser.newContext({ locale: "ru-RU", viewport: { width: 1550, height: 980 }, ...options });
  t.after(async () => {
    try {
      if (coveragePath && page) {
        for (const entry of await page.coverage.stopJSCoverage()) {
          if (!entry.url.startsWith("http://127.0.0.1:")) continue;
          const file = new URL(entry.url).pathname.slice(1);
          if (!["app.js", "core.js", "icons.js", "advanced-filter.js"].includes(file) || !entry.source) continue;
          if (!scriptCoverage.has(file)) scriptCoverage.set(file, { length: entry.source.length, functions: new Map() });
          const item = scriptCoverage.get(file);
          assert.equal(item.length, entry.source.length, `Размер ${file} изменился во время прогона`);
          for (const { ranges: [range] } of entry.functions) {
            const key = `${range.startOffset}:${range.endOffset}`;
            item.functions.set(key, item.functions.get(key) || range.count > 0);
          }
        }
      }
      if (tracing) {
        const artifacts = resolve(process.env.LIBRESHELF_E2E_ARTIFACTS);
        await mkdir(artifacts, { recursive: true });
        await context.tracing.stop({ path: join(artifacts, `${t.name.split(" ")[0]}.zip`) });
      }
    } finally {
      try {
        try {
          await Promise.all(context.pages().map((tab) => tab.unrouteAll({ behavior: "wait" })));
          await context.close();
        } finally {
          if (server) await server.stop();
        }
      } finally {
        await rm(temp, { recursive: true, force: true });
      }
    }
    assert.deepEqual(errors, [], "В браузере не должно быть необработанных ошибок JavaScript");
  });
  if (process.env.LIBRESHELF_E2E_ARTIFACTS) {
    await context.tracing.start({ screenshots: true, snapshots: true });
    tracing = true;
  }
  page = await context.newPage();
  if (!listDefault) await page.addInitScript(() => {
    if (location.protocol.startsWith("http") && !localStorage.getItem("libreshelf.view"))
      localStorage.setItem("libreshelf.view", "grid");
  });
  // Перенаправление Android через route.fetch обходит заглушки страницы.
  await mkdir(profile);
  await writeFile(join(profile, "settings.json"), JSON.stringify({ sources: [
    { id: "flibusta-opds", kind: "opds", name: "Flibusta OPDS", enabled: true,
      url: `http://127.0.0.1:${defaultOPDS.address().port}/opds` },
  ] }));
  if (coveragePath) await page.coverage.startJSCoverage({ resetOnNavigation: false });
  page.setDefaultTimeout(10000);
  page.on("pageerror", (error) => errors.push(error.message));
  async function start() {
    server = await serve(profile);
    await page.goto(server.origin);
  }
  async function whileStopped(action) {
    await page.goto("about:blank");
    const previous = server;
    server = undefined;
    await previous.stop();
    const value = await action(profile);
    await start();
    return value;
  }
  await start();
  return {
    page, temp, whileStopped,
    restart: () => whileStopped(async () => {}),
  };
}

function catalogSearch(page) {
  return page.getByRole("searchbox", { name: "Название, автор или серия" });
}

async function findBook(page, title) {
  await catalogSearch(page).fill(title);
  const book = page.locator(".book-card").filter({ has: page.getByText(title, { exact: true }) });
  await book.waitFor({ state: "visible" });
  return book;
}

test("browser-discovery Новая библиотека показывает подборки над списком и догружает их при прокрутке", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { listDefault: true, viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).tap();
  const list = page.locator(".book-list");
  await list.locator("[data-book]").first().waitFor();
  const origin = new URL(page.url()).origin;
  const { items: [book] } = await (await page.request.get(origin + "/api/v1/books?limit=1")).json();
  const track = page.locator('[data-discovery-lane="genres"] .discovery-track');
  const offsets = [];
  await page.route("**/api/v1/discovery?*", async (route) => {
    const { searchParams } = new URL(route.request().url());
    const lane = searchParams.get("lane");
    const offset = Number(searchParams.get("offset"));
    let items;
    if (lane === "genres") {
      offsets.push(offset);
      items = Array.from({ length: offset ? 1 : 12 }, (_, index) => ({
        genre_label: "Фантастика", book: { ...book, id: (offset + index + 1).toString(16).padStart(32, "0"), metadata: { ...book.metadata, title: `Рекомендация ${offset + index + 1}` } },
      }));
    } else {
      const volume = { ...book, metadata: { ...book.metadata, series: "Испытательная серия", series_index: 2 } };
      items = lane === "series" ? [{ book: volume, genre_label: "Фантастика" }] : [{ book: volume, books: [volume] }];
    }
    await route.fulfill({ json: { items, offset, limit: 12, total: lane === "genres" ? 13 : 1 } });
  });
  await page.reload();
  await page.getByRole("heading", { name: "Следующая в серии", exact: true }).waitFor();
  assert.deepEqual(await page.locator(".library-discovery h2").allTextContents(), ["Новинки OPDS", "По жанру", "По серии", "Следующая в серии"]);
  await page.locator(".discovery-series").getByRole("heading", { name: "Испытательная серия" }).waitFor();
  await list.waitFor();
  assert.ok(await list.evaluate((el) => !!(el.previousElementSibling.previousElementSibling.compareDocumentPosition(el) & Node.DOCUMENT_POSITION_FOLLOWING)));
  await track.evaluate((el) => { el.scrollLeft = el.scrollWidth; });
  await track.getByText("Рекомендация 13", { exact: true }).waitFor();
  assert.deepEqual(offsets, [0, 12]);
  await catalogSearch(page).fill(fixture);
  await page.locator(".library-discovery").waitFor({ state: "hidden" });
  await list.getByText(fixture, { exact: true }).waitFor();
});

test("browser-discovery-opds Лента новых поступлений следует по ссылкам и повторно использует страницу", { timeout: 30000 }, async (t) => {
  const requests = [];
  const feed = (body) => `<feed xmlns="http://www.w3.org/2005/Atom"><title>Проверочная лента</title>${body}</feed>`;
  const publication = (id) => `<entry><id>book:${id}</id><title>Новинка ${id}</title><content>Описание книги.</content><link rel="http://opds-spec.org/acquisition/open-access" href="/book-${id}.txt" type="text/plain"/></entry>`;
  const upstream = createServer((request, response) => {
    requests.push(request.url);
    response.setHeader("Content-Type", "application/atom+xml");
    switch (request.url) {
      case "/opds":
        return response.end(feed('<entry><title>Новинки</title><link rel="http://opds-spec.org/sort/new" href="/new" type="application/atom+xml"/></entry>'));
      case "/new":
        return response.end(feed('<entry><title>Все новинки</title><link href="/new/0" type="application/atom+xml"/></entry>'));
      case "/new/0":
        return response.end(feed(Array.from({ length: 12 }, (_, index) => publication(index + 1)).join("") + '<link rel="next" href="/new/1"/>'));
      case "/new/1":
        return response.end(feed(publication(12) + publication(13)));
      case "/book-13.txt":
        response.setHeader("Content-Type", "text/plain");
        return response.end("Первый абзац новой книги.\n\nВторой абзац новой книги.");
      default:
        return response.writeHead(404).end();
    }
  });
  upstream.listen(0, "127.0.0.1");
  await once(upstream, "listening");
  t.after(() => new Promise((done) => upstream.close(done)));
  const { page } = await openLibrary(t, { viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });
  const response = await page.request.post(new URL("/api/v1/sources", page.url()).href, {
    headers: { "X-LibreShelf-Client": "test" },
    data: { id: "test-releases", kind: "opds", name: "Лента для проверки", url: `http://127.0.0.1:${upstream.address().port}/opds`, enabled: true },
  });
  assert.ok(response.ok());
  await page.reload();
  const source = page.getByRole("combobox", { name: "Источник новинок OPDS" });
  await source.selectOption("test-releases");
  const track = page.locator('[data-discovery-lane="opds"] .discovery-track');
  await track.getByText("Новинка 1", { exact: true }).waitFor();
  await track.evaluate((el) => { el.scrollLeft = el.scrollWidth; });
  await track.getByText("Новинка 13", { exact: true }).waitFor();
  assert.equal(await track.getByText("Новинка 12", { exact: true }).count(), 1);
  await source.selectOption("flibusta-opds");
  await source.selectOption("test-releases");
  await track.getByText("Новинка 1", { exact: true }).waitFor();
  await track.evaluate((el) => { el.scrollLeft = el.scrollWidth; });
  await track.getByText("Новинка 13", { exact: true }).tap();
  const dialog = page.getByRole("dialog", { name: "Книга в OPDS" });
  await dialog.getByText("Описание книги.", { exact: true }).waitFor();
  await dialog.getByRole("button", { name: "Скачать TXT" }).tap();
  await page.getByRole("dialog", { name: "Предпросмотр книги" }).waitFor();
  assert.deepEqual(requests, ["/opds", "/new", "/new/0", "/new/1", "/book-13.txt"]);
});

async function readText(page) {
  const text = page.frameLocator("#book-frame").locator("body", { hasText: /\S/ });
  await text.waitFor({ state: "visible" });
  return text;
}

const drawerToggle = (page) => page.getByRole("button", { name: "Foliowake · Фильтры и навигация", exact: true });
async function openSettings(page) {
  await drawerToggle(page).click();
  await page.locator("#catalog-sidebar").getByRole("button", { name: "Настройки", exact: true }).click();
}

test("browser-drawer Главная, шторка и быстрая смена темы в ридере", { timeout: 45000 }, async (t) => {
  const { page } = await openLibrary(t);
  const header = page.getByRole("navigation", { name: "Основные разделы" });
  const drawer = page.locator("#catalog-sidebar");
  const toggle = drawerToggle(page);
  await header.getByRole("button", { name: "Главная", exact: true }).click();
  await page.waitForURL(/#home$/);
  assert.equal(await drawer.isVisible(), false);
  await toggle.click();
  await drawer.getByRole("button", { name: "Настройки", exact: true }).waitFor();
  await page.keyboard.press("Escape");
  assert.equal(await toggle.getAttribute("aria-expanded"), "false");
  await header.getByRole("button", { name: "Библиотека", exact: true }).click();
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  await page.locator(".book-card").first().waitFor();
  await header.getByRole("button", { name: "Главная", exact: true }).click();
  await toggle.click();
  await drawer.getByRole("button", { name: "Недавние", exact: true }).click();
  await page.waitForURL(/#library$/);
  await (await findBook(page, fixture)).press("Enter");
  await readText(page);
  await page.setViewportSize({ width: 320, height: 660 });
  const frame = page.locator("#book-frame");
  await frame.evaluate((element) => { element.dataset.testTheme = "keep-frame"; });
  await page.getByRole("button", { name: "Дневной режим · сепия", exact: true }).click();
  await page.waitForFunction(() => document.documentElement.dataset.theme === "sepia");
  assert.equal(await frame.getAttribute("data-test-theme"), "keep-frame");
  assert.equal(await frame.evaluate((element) => element.contentWindow.getComputedStyle(element.contentDocument.documentElement).colorScheme), "light");
  assert.ok(await page.locator(".topbar").evaluate((element) => element.scrollWidth <= element.clientWidth));
  await page.reload();
  await readText(page);
  assert.equal(await page.locator("html").getAttribute("data-theme"), "sepia");
  await page.getByRole("button", { name: "Ночной режим · графит", exact: true }).click();
  await page.waitForFunction(() => document.documentElement.dataset.theme === "graphite");
  await openSettings(page);
  await page.waitForURL(/#settings$/);
  assert.equal(await drawer.isVisible(), false);
});

test("browser-theme-paper Переключатель оболочки сохраняет выбранную страницу", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t, { colorScheme: "dark" });
  const simulateFallback = async (colorScheme, parent) => {
    await page.emulateMedia({ colorScheme });
    assert.equal(await page.evaluate((mode) => matchMedia(`(prefers-color-scheme: ${mode})`).matches, colorScheme), true);
    await page.evaluate((parent) => {
      const style = document.createElement("style");
      style.className = "darkreader darkreader--fallback";
      style.media = "screen";
      style.textContent = "html, body, body :not(iframe) { background-color: #181a1b !important; border-color: #776e62 !important; color: #e8e6e3 !important; }";
      document[parent].append(style);
      return new Promise((resolve) => requestAnimationFrame(resolve));
    }, parent);
  };
  assert.equal(await page.locator('head meta[name="darkreader-lock"]').getAttribute("content"), "true");
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  await (await findBook(page, fixture)).press("Enter");
  await readText(page);
  await page.getByRole("button", { name: "Настройки чтения", exact: true }).click();
  const settings = page.getByRole("dialog", { name: "Удобное чтение" });
  await settings.getByRole("combobox", { name: "Тема страницы", exact: true }).selectOption("paper");
  await settings.getByRole("button", { name: "Сохранить", exact: true }).click();
  await settings.waitFor({ state: "hidden" });
  await readText(page);
  const appearance = () => page.locator("#book-frame").evaluate((frame) => {
    const root = getComputedStyle(document.documentElement);
    const body = getComputedStyle(document.body);
    const paper = frame.contentWindow.getComputedStyle(frame.contentDocument.documentElement);
    return {
      shell: body.backgroundColor,
      shellInk: body.color,
      shellScheme: root.colorScheme,
      chrome: document.querySelector('meta[name="theme-color"]').content,
      paper: paper.backgroundColor,
      ink: paper.color,
      scheme: paper.colorScheme,
    };
  });
  const palette = { paper: "rgb(250, 250, 250)", ink: "rgb(39, 42, 46)", scheme: "light" };
  const graphite = { shell: "rgb(16, 21, 28)", shellInk: "rgb(231, 237, 245)", shellScheme: "dark", chrome: "#10151c", ...palette };
  const sepia = { shell: "rgb(238, 229, 214)", shellInk: "rgb(68, 59, 46)", shellScheme: "light", chrome: "#eee5d6", ...palette };
  assert.deepEqual(await appearance(), graphite);
  await page.getByRole("button", { name: "Дневной режим · сепия", exact: true }).click();
  await page.waitForFunction(() => document.documentElement.dataset.theme === "sepia");
  assert.deepEqual(await appearance(), sepia);
  await page.locator(".reader-toolbar [data-action=reader-focus]").click();
  await page.locator(".app-shell.reader-focus").waitFor();
  await readText(page);
  assert.deepEqual(await appearance(), sepia);
  await simulateFallback("light", "head");
  assert.deepEqual(await appearance(), sepia);
  await page.reload();
  await readText(page);
  assert.deepEqual(await appearance(), sepia);
  await page.getByRole("button", { name: "Ночной режим · графит", exact: true }).click();
  await page.waitForFunction(() => document.documentElement.dataset.theme === "graphite");
  assert.deepEqual(await appearance(), graphite);
  await page.evaluate(() => {
    const style = document.createElement("style");
    style.className = "darkreader darkreader--test";
    style.textContent = ":root { --test-theme-sentinel: 1; }";
    document.head.append(style);
  });
  await simulateFallback("dark", "documentElement");
  assert.deepEqual(await appearance(), graphite);
  assert.equal(await page.locator("html").evaluate((root) => getComputedStyle(root).getPropertyValue("--test-theme-sentinel").trim()), "1");
});

for (const mobile of [false, true]) {
  test("browser-header-geometry " + (mobile ? "Android 360 px" : "настольный браузер"), { timeout: 35000 }, async (t) => {
    const { page } = await openLibrary(t, mobile ? {
      viewport: { width: 360, height: 780 }, isMobile: true, hasTouch: true, reducedMotion: "reduce",
    } : {});
    const backend = new URL(page.url()).origin;
    await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
    const id = await (await findBook(page, fixture)).getAttribute("data-book");
    const requested = Promise.withResolvers(), release = Promise.withResolvers();
    let pending = 1, online = false;
    let delayedStatus;
    if (mobile) {
      const android = "http://reader.test.mygo.localhost";
      await page.route(android + "/**", async (route) => {
        const { pathname, search, searchParams } = new URL(route.request().url());
        if (pathname === "/android/status") {
          if (online && delayedStatus) {
            delayedStatus.started.resolve();
            await delayedStatus.release.promise;
          }
          return route.fulfill({ json: { online, connected: true, pending } });
        }
        if (pathname === "/android/update") return route.fulfill({ status: 204 });
        if (pathname === "/api/v1/books/" + id && searchParams.get("device") === "true")
          return route.fulfill({ status: 404, json: { code: "book_not_local" } });
        const headers = route.request().headers();
        delete headers.origin;
        return route.fulfill({ response: await route.fetch({ url: backend + pathname + search, headers }) });
      });
      await page.goto(android);
    }
    await page.route("**/api/v1/books/" + id + "/open", async (route) => {
      requested.resolve();
      await release.promise;
      return route.fallback();
    });
    const nav = page.getByRole("navigation", { name: "Основные разделы" });
    const bell = page.getByRole("button", { name: "Фоновые задачи", exact: true });
    const header = page.locator(".topbar");
    const iconPositions = () => page.evaluate(() => {
      const element = document.querySelector(".topbar");
      const icons = [...element.querySelectorAll("button:not(.notification-button)")].filter((button) => button.getClientRects().length);
      return {
        width: element.clientWidth,
        scrollWidth: element.scrollWidth,
        icons: icons.map((button) => {
          const { x, y, width, height } = button.getBoundingClientRect();
          return { x, y, width, height };
        }),
      };
    });
    if (mobile) {
      await header.waitFor();
      const offline = await iconPositions();
      assert.equal(offline.scrollWidth, offline.width);
      assert.equal(await page.locator("button.notification-button").count(), 0);
      const status = { started: Promise.withResolvers(), release: Promise.withResolvers() };
      delayedStatus = status;
      online = true;
      const refresh = () => page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
      try {
        await refresh();
        await status.started.promise;
        assert.deepEqual(await iconPositions(), offline, "До ответа сервера шапка сохраняет координаты");
      } finally {
        delayedStatus = null;
        status.release.resolve();
      }
      await bell.waitFor();
      assert.deepEqual(await iconPositions(), offline, "После появления колокольчика иконки остаются на месте");
      await openSettings(page);
      await page.waitForURL(/#settings$/);
      const settings = await iconPositions();
      assert.deepEqual(settings, offline);
      online = false;
      await refresh();
      await bell.waitFor({ state: "hidden" });
      assert.equal(await page.locator("button.notification-button").count(), 0);
      assert.deepEqual(await iconPositions(), settings, "В настройках пропажа колокольчика не сдвигает иконки");
      online = true;
      await refresh();
      await bell.waitFor();
      await nav.getByRole("button", { name: "Библиотека", exact: true }).tap();
      assert.deepEqual(await iconPositions(), offline);
    } else await bell.waitFor();
    const readings = {};
    t.after(() => t.diagnostic(JSON.stringify(readings)));
    const measure = async (phase) => {
      readings[phase] = await page.evaluate(() => {
        const header = document.querySelector(".topbar").getBoundingClientRect();
        const workspace = document.getElementById("workspace");
        const content = workspace.firstElementChild;
        const first = content.querySelector(":scope > :is(.catalog-toolbar, .reader-heading)") || content;
        return {
          header: header.height,
          workspace: workspace.getBoundingClientRect().top,
          first: first.getBoundingClientRect().top,
        };
      });
    };
    const book = await findBook(page, fixture);
    if (mobile) await page.getByText("Синхронизация изменений", { exact: true }).waitFor();
    await measure("library");
    if (mobile) {
      pending = 0;
      await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
      await page.getByText("Синхронизация изменений", { exact: true }).waitFor({ state: "hidden" });
      await measure("syncedLibrary");
      pending = 1;
      await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
      await page.getByText("Синхронизация изменений", { exact: true }).waitFor();
    }
    try {
      if (mobile) {
        await book.tap();
        await page.getByRole("button", { name: "Начать чтение", exact: true }).tap();
      } else await book.press("Enter");
      await requested.promise;
      await measure("opening");
    } finally {
      release.resolve();
    }
    await readText(page);
    await measure("reader");
    await page.getByRole("button", { name: "Дневной режим · сепия", exact: true }).click();
    await page.waitForFunction(() => document.documentElement.dataset.theme === "sepia");
    await measure("theme");
    await nav.getByRole("button", { name: "Заметки", exact: true }).click();
    await page.waitForURL(/#notes$/);
    await measure("notes");
    await nav.getByRole("button", { name: "Коллекции", exact: true }).click();
    await page.waitForURL(/#collections$/);
    await measure("collections");
    await page.getByRole("button", { name: "Создать коллекцию", exact: true }).click();
    const modal = page.getByRole("dialog");
    await modal.waitFor();
    await modal.getByRole("button", { name: "Отмена", exact: true }).click();
    await measure("closedDialog");
    await nav.getByRole("button", { name: "Библиотека", exact: true }).click();
    await page.waitForURL(/#library$/);
    await measure("returned");
    for (const [phase, bounds] of Object.entries(readings))
      assert.deepEqual(bounds, readings.library, phase);
  });
}

function fb2Book(title, chapters) {
  const sections = chapters.map((texts) => `<section>${texts.map((text) => `<p>${text}</p>`).join("")}</section>`);
  return `<?xml version="1.0" encoding="utf-8"?><FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0"><description><title-info><book-title>${title}</book-title><lang>ru</lang></title-info></description><body>${sections.join("")}</body></FictionBook>`;
}

test("browser-shelf-search Поиск по полке находит текст и заметки при точном охвате", { timeout: 45000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const origin = new URL(page.url()).origin;
  const headers = { "X-LibreShelf-Client": "browser-shelf-search" };
  const search = "Маяк";
  const publications = [
    { title: "Альфа", passage: "Маяк на северном берегу", note: "Запись северной полки" },
    { title: "Бета", passage: "Маяк на южном берегу", note: "Запись южной полки" },
  ];
  for (const publication of publications) {
    publication.path = join(temp, publication.title + ".fb2");
    await writeFile(publication.path, fb2Book(publication.title, [["Предисловие"], [publication.passage]]));
  }
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Импортировать файлы", exact: true }).click();
  await (await chooser).setFiles(publications.map((publication) => publication.path));
  const post = async (path, data) => {
    const response = await page.request.post(origin + "/api/v1" + path, { headers, data });
    assert.ok(response.ok(), await response.text());
    return response.json();
  };
  for (const publication of publications) {
    publication.id = await (await findBook(page, publication.title)).getAttribute("data-book");
    await post(`/books/${publication.id}/annotations`, {
      kind: "note", title: publication.note, text: search,
      position: { chapter: 1, block: 0, offset: 0, quote: publication.passage },
    });
  }
  const north = await post("/collections", { name: "Север", description: "Обычная полка" });
  await post(`/collections/${north.id}/books`, { book_ids: [publications[0].id] });
  const south = await post("/collections", { name: "Юг", query: new URLSearchParams({ q: publications[1].title }).toString() });
  await page.goto(origin + "/#collections");
  const firstShelf = page.locator(`[data-collection-id="${north.id}"]`);
  await firstShelf.getByRole("button", { name: "Действия с коллекцией", exact: true }).click();
  await page.getByText("Искать в текстах и заметках полки", { exact: true }).click();
  await page.waitForURL(/#text-search$/);
  const scope = page.getByRole("combobox", { name: "Полка", exact: true });
  assert.equal(await scope.inputValue(), north.id);
  await page.getByText("Обработано 0 из 1 · Нет текста 0", { exact: true }).waitFor();
  const phrase = page.getByRole("searchbox", { name: "Тексты и заметки полки", exact: true });
  await phrase.fill(search);
  await phrase.press("Enter");
  const titleButton = (name) => page.getByRole("button", { name, exact: true });
  await titleButton(publications[0].note).waitFor();
  assert.equal(await titleButton(publications[1].note).count(), 0);
  await page.getByRole("button", { name: "Индексировать тексты", exact: true }).click();
  await page.getByText("Обработано 1 из 1 · Нет текста 0", { exact: true }).waitFor();
  await titleButton(publications[0].title).click();
  await page.frameLocator("#book-frame").getByText(publications[0].passage, { exact: true }).waitFor();
  await page.goBack();
  // После смены редакции сохранённое совпадение может больше не иметь точной позиции.
  await page.route("**/api/v1/reader/*/locate", (route) => route.fulfill({ json: { status: "unresolved" } }), { times: 1 });
  await titleButton(publications[0].title).click();
  await page.getByText("Результат поиска устарел. Повторите поиск.", { exact: true }).waitFor();
  assert.equal(await page.getByRole("button", { name: "Привязать к текущему месту", exact: true }).count(), 0);
  await page.goBack();
  await scope.selectOption(south.id);
  await titleButton(publications[1].note).waitFor();
  assert.equal(await titleButton(publications[0].note).count(), 0);
  assert.equal(await titleButton(publications[0].title).count(), 0);
  await titleButton(publications[1].note).click();
  await page.frameLocator("#book-frame").getByText(publications[1].passage, { exact: true }).waitFor();

  await page.route("**/api/v1/annotations?*", (route) => route.fulfill({ json: { items: [{ title: "Заметка без подтверждения полки" }] } }));
  await page.goBack();
  await page.locator(".error-box").filter({ hasText: "Сервер не подтвердил поиск в этой полке." }).waitFor();
  assert.equal(await page.getByText("Заметка без подтверждения полки", { exact: true }).count(), 0);
});

test("browser-01 Двойной щелчок открывает книгу из результатов поиска", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t);
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  const book = await findBook(page, fixture);
  await book.getByText(fixture, { exact: true }).dblclick();
  await readText(page);
  await page.getByRole("button", { name: "Вернуться в библиотеку" }).click();
  assert.equal(await catalogSearch(page).inputValue(), fixture);
});

test("browser-02 Четыре формата и закладка переживают перезапуск", { timeout: 60000 }, async (t) => {
  const { page, restart } = await openLibrary(t);
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  const back = page.getByRole("button", { name: "Вернуться в библиотеку" });
  for (const title of ["Практика ясного кода", "Карта затерянных земель", fixture]) {
    const book = await findBook(page, title);
    await book.press("Enter");
    await readText(page);
    if (title === fixture) {
      await page.getByRole("button", { name: "Поставить закладку", exact: true }).click();
      await page.locator(".reader-aside .annotation").waitFor();
      await page.locator(".reader-aside").getByRole("button", { name: "Заметки", exact: true }).click();
      await page.getByRole("button", { name: "Новая заметка", exact: true }).click();
      const note = page.getByRole("dialog");
      await note.getByRole("textbox", { name: "Заметка" }).fill("Проверка заметки после перезапуска");
      await note.getByRole("button", { name: "Сохранить", exact: true }).click();
      await page.locator(".reader-aside").getByText("Проверка заметки после перезапуска").waitFor();
    }
    await back.click();
  }
  await (await findBook(page, "The Geometry of Quiet")).press("Enter");
  await page.locator("#pdf-page-image").waitFor({ state: "visible" });
  await page.waitForFunction(() => document.querySelector("#pdf-page-image")?.naturalWidth > 0);
  await page.locator(".reader-toolbar").getByRole("button", { name: "Следующая" }).click();
  await page.locator("#pdf-page-image[alt='Страница 2']").waitFor();
  await page.waitForFunction(() => document.querySelector("#pdf-page-image")?.naturalWidth > 0);
  await back.click();
  await restart();
  await (await findBook(page, fixture)).press("Enter");
  await readText(page);
  await page.locator(".reader-aside .annotation").waitFor();
  await page.locator(".reader-aside").getByRole("button", { name: "Заметки", exact: true }).click();
  await page.locator(".reader-aside").getByText("Проверка заметки после перезапуска").waitFor();
});

test("browser-03 Пользователь импортирует файл через диалог", { timeout: 35000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const title = "Текст для импорта";
  const file = join(temp, `${title}.txt`);
  await writeFile(file, `${title}\n\nСодержимое выбранного файла.`);
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Импортировать файлы", exact: true }).click();
  await (await chooser).setFiles(file);
  await (await findBook(page, title)).press("Enter");
  assert.match(await (await readText(page)).innerText(), /Содержимое выбранного файла/);
});

test("browser-source-jobs-locale Источники, индексация и импорт на казахском", { timeout: 20000 }, async (t) => {
  const { page, temp } = await openLibrary(t, { locale: "kk-KZ" });
  const origin = new URL(page.url()).origin;
  const directory = join(temp, "sources-locale");
  const name = "Папка тестовой коллекции";
  await mkdir(directory);
  await writeFile(join(directory, "Сканируемая книга.txt"), "Сканируемая книга\n\nПример для индексации.");
  const source = await page.request.post(`${origin}/api/v1/sources`, {
    headers: { "X-LibreShelf-Client": "web" },
    data: { name, kind: "files", path: directory, enabled: true },
  });
  assert.ok(source.ok(), await source.text());

  await page.goto(`${origin}/#sources`);
  await page.locator(".page-head").getByRole("button", { name: "Дереккөз қосу", exact: true }).waitFor();
  const card = page.locator(".source-card").filter({ has: page.getByRole("heading", { name, exact: true }) });
  await card.getByText("Кітаптар бумасы", { exact: true }).waitFor();
  await card.getByRole("button", { name: "Жаңарту", exact: true }).click();
  await page.getByText("Индекстеу басталды. Каталог қолжетімді.", { exact: true }).waitFor();
  await page.getByRole("button", { name: "Барлық тапсырма", exact: true }).click();
  await page.getByRole("heading", { name: "Кітапхана толығып жатыр", exact: true }).waitFor();
  const scan = page.locator(".job").filter({ has: page.getByRole("heading", { name: `Индекстеу · ${name}`, exact: true }) });
  await scan.getByText("Аяқталды", { exact: true }).waitFor();
  await scan.getByText("Каталог", { exact: true }).waitFor();
  await scan.getByText("Каталог сақталды", { exact: true }).waitFor();
  const { items: tasks } = await (await page.request.get(`${origin}/api/v1/jobs`)).json();
  const task = tasks.find((item) => item.title === `Индексация · ${name}`);
  assert.equal(task.title_en, `Indexing · ${name}`);
  assert.equal(task.title_kk, `Индекстеу · ${name}`);
  assert.equal(task.phase, "catalog");
  assert.equal(task.message, "Каталог сохранён");
  assert.equal(task.message_en, "Catalog saved");

  await page.goto(`${origin}/#sources`);
  const imported = join(temp, "Отдельный импорт.txt");
  await writeFile(imported, "Отдельный импорт\n\nПример импортированного файла.");
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Файлдарды импорттау", exact: true }).click();
  await (await chooser).setFiles(imported);
  await page.getByRole("dialog", { name: "Кітапты алдын ала қарау" }).getByRole("heading", { name: "Отдельный импорт" }).waitFor();
  await page.getByRole("button", { name: "Импортталған файлдарды көрсету", exact: true }).waitFor();
});

test("browser-source-form-kazakh Подключение и проверка источника на казахском", { timeout: 30000 }, async (t) => {
  const { page, temp } = await openLibrary(t, { locale: "kk-KZ" });
  const origin = new URL(page.url()).origin;
  const directory = join(temp, "kazakh-source");
  await mkdir(directory);
  await writeFile(join(directory, "Кітап.txt"), "Кітап\n\nСынақ мәтіні.");
  await page.goto(origin + "/#sources");
  await page.locator(".page-head").getByRole("button", { name: "Дереккөз қосу", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Жинақты қосу" });
  const kind = dialog.getByRole("combobox", { name: "Дереккөз түрі" });
  await kind.selectOption("opds");
  await dialog.getByLabel("Каталог мекенжайы", { exact: true }).waitFor();
  await kind.selectOption("inpx");
  await dialog.getByLabel("ZIP мұрағаттары бумасы").waitFor();
  await kind.selectOption("files");
  await dialog.getByRole("checkbox", { name: "INPX индекстерін автоматты түрде жаңарту" }).waitFor();
  await dialog.getByText("Комикс сериялары атауларының нұсқалары", { exact: true }).waitFor();
  await dialog.getByRole("textbox", { name: "Атауы", exact: true }).fill("Жаңа кітаптар");
  await dialog.getByRole("textbox", { name: "Бума немесе INPX файлының жолы" }).fill(directory);
  await dialog.getByRole("button", { name: "Дереккөзді тексеру" }).click();
  await dialog.getByRole("status").getByText(/Дереккөз тексерілді/).waitFor();
  await dialog.getByRole("button", { name: "Қосылу", exact: true }).click();
  await dialog.waitFor({ state: "hidden" });
  const source = page.locator(".source-card").filter({ hasText: "Жаңа кітаптар" });
  await source.getByRole("heading", { name: "Жаңа кітаптар" }).waitFor();
  await source.getByRole("button", { name: "Дереккөз әрекеттері" }).click();
  await page.getByRole("menuitem", { name: "INPX индекстері", exact: true }).click();
  const indexes = page.getByRole("dialog", { name: "INPX индекстері" });
  await indexes.getByRole("button", { name: "Автоматты жаңартуды қосу", exact: true }).waitFor();
  await indexes.getByText("Қалталарға арналған бөлек индекстер", { exact: true }).click();
  await indexes.getByRole("button", { name: "Қалталарды сақтау", exact: true }).waitFor();
});

test("browser-backup-form-kazakh Режимы, проверка и восстановление профиля на казахском", { timeout: 30000 }, async (t) => {
  const { page, temp } = await openLibrary(t, { locale: "kk-KZ" });
  await page.goto(new URL("/#settings", page.url()).href);
  await page.getByRole("button", { name: "Деректер мен кэш", exact: true }).click();
  const downloaded = page.waitForEvent("download");
  await page.getByRole("button", { name: "Сақтық көшірмені жүктеп алу", exact: true }).click();
  const backup = join(temp, "backup.json");
  await (await downloaded).saveAs(backup);
  await page.getByRole("button", { name: "Профильді қалпына келтіру", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Профильді қалпына келтіру" });
  const mode = dialog.getByRole("combobox", { name: "Қалпына келтіру режимі" });
  assert.deepEqual(await mode.locator("option").allTextContents(), ["Жаңа профиль", "Жабық профильмен біріктіру", "Жабық профильді ауыстыру"]);
  await dialog.getByLabel("Сақтық көшірме файлы").setInputFiles(backup);
  await dialog.getByRole("status").getByText(/Оқу орындары 0 · Жазбалар мен бетбелгілер 0/).waitFor();
  const target = join(temp, "restored-profile");
  await mode.selectOption("merge");
  await dialog.getByRole("textbox", { name: "Жабық профильдің абсолютті жолы" }).fill(target);
  await dialog.getByRole("button", { name: "Профильді тексеру", exact: true }).click();
  await dialog.getByText("Бұл жолда профиль жоқ.", { exact: true }).waitFor();
  await mode.selectOption("new");
  await dialog.getByRole("textbox", { name: "Жаңа профильдің абсолютті жолы" }).waitFor();
  await dialog.getByRole("button", { name: "Қалпына келтіру", exact: true }).click();
  await page.getByText("Профиль қалпына келтірілді. Қолданбаны жаңа деректер бумасымен ашыңыз.", { exact: true }).waitFor();
  await runCLI(binary, ["verify", "--data", target], { timeout: 10000 });
});

test("browser-collection-form-kazakh Создание полки, умной коллекции и предпросмотр на казахском", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { locale: "kk-KZ" });
  await page.getByRole("button", { name: "Үлгі жинақты көру", exact: true }).click();
  const book = page.locator(".book-card").filter({ hasText: fixture }).first();
  await book.waitFor();
  const origin = new URL(page.url()).origin;
  await page.goto(`${origin}/#collections`);
  await page.getByRole("button", { name: "Жинақ жасау", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Жаңа жинақ" });
  await dialog.getByRole("textbox", { name: "Атауы", exact: true }).fill("Менің сөрем");
  await dialog.getByRole("button", { name: "Сақтау", exact: true }).click();
  const shelf = page.locator(".collection-card").filter({ hasText: "Менің сөрем" });
  await shelf.getByRole("button", { name: "Жинақ әрекеттері" }).click();
  await page.getByRole("menuitem", { name: "Жинақты өзгерту", exact: true }).waitFor();
  await page.getByRole("menuitem", { name: "Сөрені жою", exact: true }).click();
  const remove = page.getByRole("dialog", { name: "Сөре жойылсын ба?" });
  await remove.getByText(/Кітаптар кітапханада қалады/).waitFor();
  await remove.getByRole("button", { name: "Бас тарту" }).click();
  await page.goto(`${origin}/#library`);
  await book.click({ button: "right" });
  await page.getByRole("menuitem", { name: "Сөреге қосу", exact: true }).click();
  const add = page.getByRole("dialog", { name: "Жинаққа қосу" });
  assert.equal(await add.getByRole("combobox", { name: "Сөрені таңдаңыз" }).locator("option:checked").textContent(), "Менің сөрем");
  await add.getByRole("button", { name: "Қосу", exact: true }).click();
  await page.getByText("Кітаптар сөреге қосылды", { exact: true }).waitFor();
  await page.goto(`${origin}/#collections`);
  await shelf.getByText("1 кітап", { exact: true }).waitFor();
  await page.getByRole("button", { name: "Жинақ жасау", exact: true }).click();
  await dialog.getByRole("textbox", { name: "Атауы", exact: true }).fill("Сынақ жинағы");
  await dialog.getByRole("textbox", { name: "Сипаттамасы", exact: true }).fill("Тек FB2 кітаптары");
  await dialog.getByRole("radio", { name: "Ақылды жинақ", exact: true }).check();
  await dialog.getByRole("combobox", { name: "Өріс", exact: true }).selectOption("format");
  await dialog.getByRole("combobox", { name: "Мән", exact: true }).selectOption("fb2");
  await dialog.getByRole("button", { name: "Нәтижелерді алдын ала қарау" }).click();
  await dialog.getByText(/Табылған кітаптар: [1-9]/).waitFor();
  await dialog.getByRole("button", { name: "Сақтау", exact: true }).click();
  await page.locator(".collection-card").filter({ hasText: "Сынақ жинағы" }).getByText("Ақылды жинақ", { exact: true }).waitFor();
  await page.getByRole("button", { name: "Сынақ жинағы", exact: true }).click();
  await page.waitForFunction(() => {
    const formats = [...document.querySelectorAll(".book-card .pill")];
    return formats.length > 0 && formats.every((badge) => badge.textContent === "FB2");
  });
});

test("browser-audiobook MP3 и M4B играют, глава и время доступны другому клиенту", { timeout: 40000 }, async (t) => {
  const { page, restart } = await openLibrary(t);
  const files = ["audiobook-sine.mp3", "audiobook-chapters.m4b"].map((name) =>
    fileURLToPath(new URL("../../tests/testdata/" + name, import.meta.url)));
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Импортировать файлы", exact: true }).click();
  await (await chooser).setFiles(files);
  const audio = page.locator(".audiobook audio");
  const back = page.getByRole("button", { name: "Вернуться в библиотеку" });
  const open = async (title, client = page) => {
    const card = await findBook(client, title);
    if (title === "Fixture audiobook") {
      await card.getByText("Читает Synthetic Speaker · 0:04", { exact: true }).waitFor();
      await client.waitForFunction((id) => document.querySelector(`#${id} .cover-wrap img`)?.naturalWidth === 2,
        await card.getAttribute("id"));
    }
    await card.press("Enter");
    await client.locator(".audiobook audio").waitFor();
    await client.waitForFunction(() => document.querySelector(".audiobook audio")?.duration >= 3.9);
  };
  for (const title of ["audiobook-sine", "Fixture audiobook"]) {
    await open(title);
    await audio.evaluate((element) => {
      element.muted = true;
      return element.play();
    });
    await page.waitForFunction(() => document.querySelector(".audiobook audio")?.currentTime > 0.1);
    await audio.evaluate((element) => element.pause());
    if (title === "audiobook-sine") await back.click();
  }
  await page.getByLabel("Скорость", { exact: true }).selectOption("1.5");
  assert.equal(await audio.evaluate((element) => element.playbackRate), 1.5);
  await page.getByLabel("Глава", { exact: true }).selectOption({ label: "Chapter Two" });
  assert.ok(Math.abs(await audio.evaluate((element) => element.currentTime) - 1.6) < .05);
  const saved = page.waitForResponse((response) => response.request().method() === "PATCH" &&
    /\/books\/[^/]+\/state$/.test(new URL(response.url()).pathname) &&
    response.request().postDataJSON().position?.offset === 2400);
  await audio.evaluate((element) => { element.currentTime = 2.4; });
  assert.ok((await saved).ok());
  await back.click();
  await restart();
  await open("Fixture audiobook");
  await page.waitForFunction(() => Math.abs(document.querySelector(".audiobook audio")?.currentTime - 2.4) < .05);
  assert.equal(await page.getByLabel("Глава", { exact: true }).inputValue(), "1");

  const secondContext = await browser.newContext({ locale: "ru-RU", viewport: { width: 390, height: 844 }, hasTouch: true });
  t.after(() => secondContext.close());
  const secondClient = await secondContext.newPage();
  secondClient.setDefaultTimeout(10000);
  await secondClient.addInitScript(() => localStorage.setItem("libreshelf.view", "grid"));
  await secondClient.goto(new URL(page.url()).origin);
  await open("Fixture audiobook", secondClient);
  await secondClient.waitForFunction(() => Math.abs(document.querySelector(".audiobook audio")?.currentTime - 2.4) < .05);
  assert.equal(await secondClient.getByLabel("Глава", { exact: true }).inputValue(), "1");
});

test("browser-audiobook-folder-preview Владелец видит порядок MP3 и подтверждает одну карточку", { timeout: 35000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const title = "Аудиокнига владельца";
  const folder = join(temp, title);
  await mkdir(folder);
  const fixture = await readFile(new URL("../../tests/testdata/audiobook-sine.mp3", import.meta.url));
  const tracks = ["02. Глава.mp3", "10. Глава.mp3"];
  for (const file of tracks.toReversed()) await writeFile(join(folder, file), fixture);
  const open = async () => {
    const name = "Импортировать папку MP3";
    await page.getByRole("button", { name, exact: true }).click();
    const dialog = page.getByRole("dialog", { name, exact: true });
    await dialog.getByRole("textbox", { name: "Путь к папке MP3" }).fill(folder);
    return dialog;
  };
  const dialog = await open();
  const preview = dialog.getByRole("button", { name: "Показать порядок", exact: true });
  const confirm = dialog.getByRole("button", { name: "Импортировать аудиокнигу", exact: true });
  assert.equal(await confirm.isDisabled(), true);
  await preview.click();
  const order = dialog.getByRole("list", { name: "Порядок дорожек", exact: true });
  await order.getByText(tracks[1], { exact: true }).waitFor();
  assert.deepEqual(await order.getByRole("listitem").allTextContents(), tracks);
  const tag = Buffer.alloc(128);
  tag.write("TAGChanged");
  await writeFile(join(folder, tracks[1]), Buffer.concat([fixture, tag]));
  await confirm.click();
  await dialog.getByText(/состав или порядок папки изменился/i).waitFor();
  assert.equal(await confirm.isDisabled(), true);
  assert.equal(await page.locator(".book-card").count(), 0);
  await writeFile(join(folder, tracks[1]), fixture);
  await preview.click();
  await order.getByText(tracks[1], { exact: true }).waitFor();
  await confirm.click();
  await dialog.waitFor({ state: "hidden" });
  const item = await findBook(page, title);
  const id = await item.getAttribute("data-book");
  await open();
  await preview.click();
  await order.getByText(tracks[1], { exact: true }).waitFor();
  await confirm.click();
  await dialog.waitFor({ state: "hidden" });
  assert.equal(await item.getAttribute("data-book"), id);
  assert.equal(await page.locator(".book-card").count(), 1);
});

test("browser-audiobook-folder-kazakh Порядок MP3 и импорт аудиокниги на казахском", { timeout: 30000 }, async (t) => {
  const { page, temp } = await openLibrary(t, { locale: "kk-KZ" });
  const title = "Дыбыстық кітап";
  const folder = join(temp, title);
  await mkdir(folder);
  const fixture = await readFile(new URL("../../tests/testdata/audiobook-sine.mp3", import.meta.url));
  const tracks = ["02. Тарау.mp3", "10. Тарау.mp3"];
  for (const file of tracks.toReversed()) await writeFile(join(folder, file), fixture);
  const name = "MP3 қалтасын импорттау";
  await page.getByRole("button", { name, exact: true }).click();
  const dialog = page.getByRole("dialog", { name, exact: true });
  await dialog.getByRole("textbox", { name: "MP3 қалтасының жолы" }).fill(folder);
  await dialog.getByRole("textbox", { name: "Ойнату тізімі" }).waitFor();
  const confirm = dialog.getByRole("button", { name: "Аудиокітапты импорттау", exact: true });
  assert.equal(await confirm.isDisabled(), true);
  await dialog.getByRole("button", { name: "Ретін көрсету", exact: true }).click();
  const order = dialog.getByRole("list", { name: "Дыбыс жолдарының реті" });
  await order.getByText(tracks[1], { exact: true }).waitFor();
  assert.deepEqual(await order.getByRole("listitem").allTextContents(), tracks);
  await confirm.click();
  await dialog.waitFor({ state: "hidden" });
  await page.locator(".book-card").getByText(title, { exact: true }).waitFor();
  assert.equal(await page.locator(".book-card").count(), 1);
});

test("browser-audiobook-folder Подтверждённая папка MP3 открывается одной карточкой", { timeout: 40000 }, async (t) => {
  const { page, temp, whileStopped } = await openLibrary(t);
  const title = "Аудиокнига из папки";
  const folder = join(temp, title);
  await mkdir(join(folder, "Disc 2"), { recursive: true });
  const fixture = await readFile(new URL("../../tests/testdata/audiobook-sine.mp3", import.meta.url));
  const withTag = (text) => {
    const tag = Buffer.alloc(128);
    tag.write("TAG" + text);
    return Buffer.concat([fixture, tag]);
  };
  const filenames = ["00 Пролог.mp3", "02. Часть.mp3", "Disc 2/03 Эпилог.mp3"];
  for (const file of [filenames[1], filenames[2], filenames[0]])
    await writeFile(join(folder, file), withTag(file));
  await writeFile(join(folder, "sections.cue"), [
    'TITLE "Аудиокнига с CUE"', `FILE "${filenames[0]}" MP3`, "  TRACK 01 AUDIO",
    '    TITLE "Введение"', "    INDEX 01 00:00:00", "  TRACK 02 AUDIO",
    '    TITLE "Продолжение"', "    INDEX 01 00:01:15", "",
  ].join("\n"));
  const importFolder = (profile, ...args) => runCLI(binary, ["import", "--data", profile, "--path", folder, "--kind", "audiobook", ...args])
    .then(({ stdout }) => JSON.parse(stdout));
  await whileStopped(async (profile) => {
    const preview = await importFolder(profile, "--preview");
    assert.deepEqual(preview.tracks.map((track) => track.path), filenames);
    const first = await importFolder(profile, "--confirm-order", preview.confirmation);
    const repeated = await importFolder(profile, "--confirm-order", preview.confirmation);
    assert.equal(repeated.id, first.id);
    assert.equal(repeated.duplicate, true);
    await writeFile(join(folder, filenames[2]), withTag("changed"));
    await assert.rejects(importFolder(profile, "--confirm-order", preview.confirmation), /состав или порядок папки изменился/);
    await writeFile(join(folder, filenames[2]), withTag(filenames[2]));
    const cue = await importFolder(profile, "--playlist", "sections.cue", "--preview");
    assert.equal(cue.tracks.length, 1);
    assert.deepEqual(cue.chapters.map(({ start_ms }) => start_ms), [0, 1200]);
    await importFolder(profile, "--playlist", "sections.cue", "--confirm-order", cue.confirmation);
  });
  const audio = page.locator(".audiobook audio");
  const chapters = page.getByLabel("Глава", { exact: true });
  const open = async () => {
    await (await findBook(page, title)).press("Enter");
    await audio.waitFor();
    await page.waitForFunction(() => document.querySelector(".audiobook audio")?.duration >= 3.9);
  };
  await open();
  assert.deepEqual(await chapters.locator("option").allTextContents(), ["00 Пролог", "02. Часть", "03 Эпилог"]);
  await page.getByLabel("Скорость", { exact: true }).selectOption("1.5");
  await audio.evaluate((player) => {
    player.currentTime = player.duration - .15;
    player.muted = true;
    return player.play();
  });
  await page.waitForFunction(() => document.querySelector(".audiobook audio")?.currentSrc.endsWith("/audio/1"));
  await page.waitForFunction(() => document.querySelector(".audiobook audio")?.currentTime > .1);
  assert.equal(await audio.evaluate((element) => element.playbackRate), 1.5);
  await audio.evaluate((player) => player.pause());
  const saved = page.waitForResponse((response) => response.request().method() === "PATCH" &&
    /\/books\/[^/]+\/state$/.test(new URL(response.url()).pathname) &&
    response.request().postDataJSON().position?.chapter === 1 &&
    response.request().postDataJSON().position?.offset === 1200);
  await audio.evaluate((player) => { player.currentTime = 1.2; });
  assert.ok((await saved).ok());
  await whileStopped((profile) => runCLI(binary, ["scan", "--data", profile, "--id", "managed-books"]));
  await open();
  await page.waitForFunction(() => Math.abs(document.querySelector(".audiobook audio")?.currentTime - 1.2) < .05);
  assert.equal(await chapters.inputValue(), "1");
  assert.match(await audio.evaluate((element) => element.currentSrc), /\/audio\/1$/);
  await page.getByRole("button", { name: "Вернуться в библиотеку" }).click();
  await (await findBook(page, "Аудиокнига с CUE")).press("Enter");
  await audio.waitFor();
  await page.waitForFunction(() => document.querySelector(".audiobook audio")?.readyState > 0);
  const source = await audio.evaluate((player) => player.currentSrc);
  await chapters.selectOption({ label: "Продолжение" });
  assert.equal(await audio.evaluate((player) => player.currentSrc), source);
  assert.ok(Math.abs(await audio.evaluate((player) => player.currentTime) - 1.2) < .05);
  for (const file of filenames) assert.deepEqual(await readFile(join(folder, file)), withTag(file));
});

test("browser-cbr Диалог импорта сохраняет комикс с обложкой без дубликатов", { timeout: 35000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const title = "Проверочный комикс";
  const file = join(temp, `${title}.cbr`);
  const png = "iVBORw0KGgoAAAANSUhEUgAAAAIAAAACCAIAAAD91JpzAAAAEElEQVR4nGOYHWEIRAwQCgAhpgSRczeo2wAAAABJRU5ErkJggg==";
  await runCLI("python3", ["-c", "import base64, sys, zipfile\nwith zipfile.ZipFile(sys.argv[1], 'w') as archive:\n    archive.writestr('1.png', base64.b64decode(sys.argv[2]))", file, png]);
  let id;
  for (const duplicate of [false, true]) {
    const uploaded = page.waitForResponse((response) => response.request().method() === "POST" && /\/api\/v1\/imports(?:\/books)?$/.test(new URL(response.url()).pathname));
    const chooser = page.waitForEvent("filechooser");
    await page.getByRole("button", { name: "Импортировать файлы", exact: true }).click();
    await (await chooser).setFiles(file);
    const response = await uploaded;
    assert.equal(new URL(response.url()).pathname, "/api/v1/imports/books");
    assert.ok(response.ok(), await response.text());
    const { items: [item] } = await response.json();
    assert.equal(item.format, "cbr");
    assert.equal(item.duplicate, duplicate);
    assert.equal(item.metadata.title, title);
    assert.equal(item.cover_source, "embedded");
    if (id) assert.equal(item.id, id);
    id = item.id;
    const message = duplicate ? "Книга уже есть в библиотеке." : "Книга добавлена в библиотеку.";
    await page.getByRole("region", { name: "Предпросмотр импорта" }).getByText(message, { exact: true }).waitFor();
  }
  const cover = await page.request.get(new URL(`/api/v1/books/${id}/cover`, page.url()).href);
  assert.ok(cover.ok());
  assert.equal(cover.headers()["content-type"], "image/png");
  assert.deepEqual(await cover.body(), Buffer.from(png, "base64"));
});

test("browser-comic-series Тома комиксов показывают порядок выпусков при смене автора", { timeout: 35000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const issues = [
    ["Нулевой выпуск", "Первый автор", "0", "0", "cbr"],
    ["Второй выпуск", "Другой автор", "0", "002", "cbz"],
    ["Выпуск с буквой", "Третий автор", "0", "2A", "cbr"],
    ["Десятый выпуск", "Другой автор", "0", "10", "cbz"],
    ["Отдельный том", "Первый автор", "1", "001", "cbz"],
    ["Космический порт: справочник", "Первый автор", "0", "1", "cbz", "Космический порт архив"],
  ];
  const files = issues.map(([title, , , , format]) => join(temp, `${title}.${format}`));
  await runCLI("python3", ["-c", `
from base64 import b64decode
from json import loads
from sys import argv
from xml.sax.saxutils import escape
from zipfile import ZipFile
for file, (title, writer, volume, number, _, *series) in zip(loads(argv[1]), loads(argv[2])):
    with ZipFile(file, 'w') as archive:
        archive.writestr('001.png', b64decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+X2aQAAAAASUVORK5CYII='))
        archive.writestr('ComicInfo.xml', f'<ComicInfo><Title>{escape(title)}</Title><Series>{escape(series[0] if series else "Космический порт")}</Series><Volume>{volume}</Volume><Number>{number}</Number><Writer>{escape(writer)}</Writer><LanguageISO>ru</LanguageISO></ComicInfo>')`, JSON.stringify(files), JSON.stringify(issues)]);
  const chooser = page.waitForEvent("filechooser");
  const upload = page.waitForResponse((response) => response.request().method() === "POST" && response.url().endsWith("/api/v1/imports/books"));
  await page.getByRole("button", { name: "Импортировать файлы", exact: true }).click();
  await (await chooser).setFiles(files);
  const imported = await (await upload).json();
  assert.equal(imported.items.length, issues.length);
  await catalogSearch(page).fill("космический-порт");
  const searchGroups = page.locator(".comic-search-group");
  const firstResults = searchGroups.filter({ has: page.getByRole("button", { name: "Космический порт · Том 0", exact: true }) });
  const secondResults = searchGroups.filter({ has: page.getByRole("button", { name: "Космический порт · Том 1", exact: true }) });
  await firstResults.getByText("Второй выпуск", { exact: true }).waitFor();
  await secondResults.getByText("Отдельный том", { exact: true }).waitFor();
  await page.getByRole("heading", { name: "Другие результаты", exact: true }).waitFor();
  assert.equal(await searchGroups.getByText("Космический порт: справочник", { exact: true }).count(), 0);
  assert.equal(await searchGroups.count(), 2);
  assert.equal(await firstResults.locator("[data-book]").count(), 4);
  await firstResults.getByRole("button", { name: "Космический порт · Том 0", exact: true }).click();
  await page.locator(".series-order-book h3").getByText("Десятый выпуск", { exact: true }).waitFor();
  await page.getByRole("button", { name: "К библиотеке", exact: true }).click();
  await catalogSearch(page).fill("Отдельный том");
  await searchGroups.first().waitFor({ state: "detached" });
  await findBook(page, "Отдельный том");
  assert.equal(await page.locator("#catalog-scroll [data-book]").count(), 1);

  const seriesURL = new URL("/#series", page.url());
  await page.goto(seriesURL.href);
  const groups = page.locator(".directory-row").filter({ has: page.getByRole("button", { name: "Космический порт", exact: true }) });
  const firstVolume = groups.filter({ hasText: "Том 0" });
  await firstVolume.getByText("4 выпуска", { exact: true }).waitFor();
  await groups.filter({ hasText: "Том 1" }).getByText("1 выпуск", { exact: true }).waitFor();
  assert.equal(await groups.count(), 2);
  await firstVolume.getByRole("button", { name: "Космический порт", exact: true }).click();
  const entries = page.locator(".series-order-book h3");
  await entries.getByText("Десятый выпуск", { exact: true }).waitFor();
  assert.deepEqual(await entries.allTextContents(), issues.slice(0, 4).map(([title]) => title));
  await page.locator(".series-order-start").getByText("Нулевой выпуск", { exact: true }).waitFor();
  assert.equal(await page.getByRole("button", { name: "Все авторы серии", exact: true }).count(), 0);
  await page.getByRole("button", { name: "Открыть в библиотеке", exact: true }).click();
  await findBook(page, "Выпуск с буквой");
  assert.equal(await page.locator(".book-card").getByText("Отдельный том", { exact: true }).count(), 0);
  const query = "Космический порт Том 0 #2";
  const searched = page.waitForResponse(response => {
    const url = new URL(response.url());
    return url.pathname === "/api/v1/books" && url.searchParams.get("q") === query;
  });
  await page.locator("#catalog-search").fill(query);
  const matches = await (await searched).json();
  assert.equal(matches.total, 1);
  assert.equal(matches.items[0].metadata.series_number, "002");
  await page.locator(".book-card").getByText("Второй выпуск", { exact: true }).waitFor();
  await page.locator(".book-card").getByText("Выпуск с буквой", { exact: true }).waitFor({ state: "detached" });
  assert.equal(await searchGroups.count(), 0);
});

test("browser-epub-linked-css Локальные стили EPUB сохраняют координаты без загрузок", { timeout: 35000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const file = join(temp, "linked-fixed.epub");
  await runCLI("python3", ["-c", `
from sys import argv
from zipfile import ZipFile
with ZipFile(argv[1], 'w') as book:
    book.writestr('mimetype', 'application/epub+zip')
    book.writestr('META-INF/container.xml', '<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="book.opf" media-type="application/oebps-package+xml"/></rootfiles></container>')
    book.writestr('book.opf', """<package version="3.0" unique-identifier="id" xmlns="http://www.idpf.org/2007/opf" xmlns:dc="http://purl.org/dc/elements/1.1/">
    <metadata><dc:title>Локальные стили EPUB</dc:title><dc:identifier id="id">urn:foliowake:linked-style-test</dc:identifier><dc:language>ru</dc:language><meta property="dcterms:modified">2026-12-13T00:00:00Z</meta><meta property="rendition:layout">pre-paginated</meta></metadata>
    <manifest><item id="p1" href="Text/one.xhtml" media-type="application/xhtml+xml"/><item id="p2" href="Text/two.xhtml" media-type="application/xhtml+xml"/><item id="base" href="Styles/base.css" media-type="text/css"/><item id="page" href="Styles/page.css" media-type="text/css"/><item id="unsafe" href="Styles/unsupported.css" media-type="text/css"/></manifest>
    <spine><itemref idref="p1"/><itemref idref="p2"/></spine></package>""")
    head = '<html xmlns="http://www.w3.org/1999/xhtml"><head><title>Страница</title><meta name="viewport" content="width=800,height=1000"/>'
    book.writestr('Styles/base.css', 'body{margin:0}.placed{position:absolute;left:20px}#placed{left:120px}')
    book.writestr('Styles/page.css', 'div.placed{left:30px;top:234px;width:300px}')
    book.writestr('Styles/unsupported.css', '@import url("https://asset.example.invalid/remote.css"); .placed{position:absolute;left:80px}')
    book.writestr('Text/one.xhtml', head + '<link rel="stylesheet" href="../Styles/base.css"/><link rel="stylesheet" href="../Styles/page.css"/></head><body><div class="placed" id="placed" style="width:280px">Точные координаты</div></body></html>')
    book.writestr('Text/two.xhtml', head + '<link rel="stylesheet" href="../Styles/unsupported.css"/></head><body><div class="placed" id="fallback">Безопасный текст второй страницы</div></body></html>')
`, file]);
  let outgoing = 0;
  await page.route("https://asset.example.invalid/**", (route) => { outgoing++; return route.abort(); });
  const upload = await page.request.post(new URL("/api/v1/imports/books", page.url()).href, {
    headers: { "X-LibreShelf-Client": "test" },
    multipart: { files: { name: "linked-fixed.epub", mimeType: "application/epub+zip", buffer: await readFile(file) } },
  });
  assert.ok(upload.ok(), await upload.text());
  const [{ id }] = (await upload.json()).items;
  await page.goto(new URL(`/?book=${id}`, page.url()).href);
  const frame = page.frameLocator("#book-frame");
  const box = frame.locator("#placed");
  await box.waitFor();
  assert.deepEqual(await box.evaluate((el) => {
    const win = el.ownerDocument.defaultView;
    const css = win.getComputedStyle(el);
    return [win.innerWidth, win.innerHeight, css.position, css.left, css.top, css.width];
  }), [800, 1000, "absolute", "120px", "234px", "280px"]);
  assert.equal(await frame.locator("link").count(), 0);
  await page.keyboard.press("ArrowRight");
  const fallback = frame.locator("#fallback");
  await fallback.waitFor();
  assert.equal(await fallback.getAttribute("style"), null);
  assert.equal(await page.locator(".fixed-reader-viewport").count(), 0);
  assert.equal(outgoing, 0);
});

test("browser-epub-fixed Сохраняет геометрию страницы EPUB и изолирует сложную вёрстку", { timeout: 35000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const file = join(temp, "fixed.epub");
  await runCLI("python3", ["-c", `
from base64 import b64decode
from sys import argv
from zipfile import ZipFile
with ZipFile(argv[1], 'w') as book:
    book.writestr('mimetype', 'application/epub+zip')
    book.writestr('META-INF/container.xml', '<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="package.opf" media-type="application/oebps-package+xml"/></rootfiles></container>')
    book.writestr('package.opf', """<package version="3.0" unique-identifier="uuid" xmlns="http://www.idpf.org/2007/opf" xmlns:dc="http://purl.org/dc/elements/1.1/">
    <metadata><dc:title>Фиксированный EPUB</dc:title><dc:identifier id="uuid">urn:uuid:d40860a9-3db8-47db-a846-3739e8546cd0</dc:identifier><dc:language>ru</dc:language><meta property="dcterms:modified">2026-12-13T00:00:00Z</meta><meta property="rendition:layout">pre-paginated</meta></metadata>
    <manifest><item id="next" href="next.xhtml" media-type="application/xhtml+xml" properties="scripted svg"/><item id="art" href="pixel.png" media-type="image/png"/><item id="start" href="start.xhtml" media-type="application/xhtml+xml" properties="svg"/><item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/></manifest>
    <spine page-progression-direction="rtl"><itemref idref="start"/><itemref idref="next"/></spine></package>""")
    book.writestr('nav.xhtml', """<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops"><head><title>Содержание</title></head><body><nav epub:type="toc"><h1>Содержание</h1><ol><li><a href="start.xhtml">Первая</a></li><li><a href="next.xhtml">Вторая</a></li></ol></nav></body></html>""")
    book.writestr('start.xhtml', """<html xmlns="http://www.w3.org/1999/xhtml"><head><title>Первая</title><meta name="viewport" content="width=800,height=1000"/></head>
    <body style="margin:0"><div id="placed" style="position:absolute;left:120px;top:234px;width:280px">Первый блок <svg xmlns="http://www.w3.org/2000/svg" width="24" height="36" viewBox="0 0 24 36" aria-label="Локальный рисунок"><image href="pixel.png" width="24" height="36"/></svg></div></body></html>""")
    book.writestr('next.xhtml', """<html xmlns="http://www.w3.org/1999/xhtml"><head><title>Вторая</title><meta name="viewport" content="width=900,height=1100"/><style>@import url('https://asset.example.invalid/page.css');</style></head>
    <body><script>document.documentElement.className = 'unexpected';</script><form><input name="removed"/></form><svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><rect width="10" height="10"/></svg><p>Безопасный текст</p></body></html>""")
    book.writestr('pixel.png', b64decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+X2aQAAAAASUVORK5CYII='))
`, file]);
  let external = 0;
  await page.route("https://asset.example.invalid/**", (route) => { external++; return route.abort(); });
  const upload = await page.request.post(new URL("/api/v1/imports/books", page.url()).href, {
    headers: { "X-LibreShelf-Client": "test" },
    multipart: { files: { name: "fixed.epub", mimeType: "application/epub+zip", buffer: await readFile(file) } },
  });
  assert.ok(upload.ok(), await upload.text());
  const [{ id }] = (await upload.json()).items;
  await page.goto(new URL(`/?book=${id}`, page.url()).href);
  const frame = page.frameLocator("#book-frame");
  const placed = frame.locator("#placed");
  await placed.waitFor();
  assert.deepEqual(await placed.evaluate((el) => {
    const win = el.ownerDocument.defaultView;
    const style = win.getComputedStyle(el);
    return [win.innerWidth, win.innerHeight, style.position, style.left, style.top, style.width];
  }), [800, 1000, "absolute", "120px", "234px", "280px"]);
  const image = frame.getByRole("img", { name: "Локальный рисунок" });
  await page.waitForFunction(() => document.querySelector("#book-frame")?.contentDocument?.querySelector("img")?.naturalWidth === 1);
  assert.equal(await image.getAttribute("alt"), "Локальный рисунок");
  assert.deepEqual(await image.evaluate((el) => {
    const style = el.ownerDocument.defaultView.getComputedStyle(el);
    return [style.width, style.height, style.objectFit];
  }), ["24px", "36px", "contain"]);
  const width = (await placed.boundingBox()).width;
  await page.getByRole("button", { name: "Увеличить", exact: true }).click();
  assert.ok((await placed.boundingBox()).width >= width * 1.15);
  await page.keyboard.press("ArrowLeft");
  await frame.getByText("Безопасный текст", { exact: true }).waitFor();
  assert.equal(await page.locator(".fixed-reader-viewport").count(), 0);
  assert.equal(await frame.locator("script, form, svg").count(), 0);
  assert.equal(await frame.locator("html.unexpected").count(), 0);
  assert.equal(external, 0);
  await page.getByText("Позиция сохранена", { exact: true }).waitFor();
  await page.reload();
  await frame.getByText("Безопасный текст", { exact: true }).waitFor();
  if (!(await page.locator("#reader-toc").isVisible()))
    await page.getByRole("button", { name: "Оглавление", exact: true }).click();
  await page.locator("#reader-toc").getByRole("button", { name: "Первая", exact: true }).click();
  await placed.waitFor();
  await page.setViewportSize({ width: 390, height: 844 });
  await page.waitForFunction(() => {
    const documentWidth = document.documentElement.clientWidth;
    const frame = document.querySelector("#book-frame");
    if (!frame?.contentWindow || frame.contentWindow.innerWidth !== 800) return false;
    return frame.getBoundingClientRect().width <= documentWidth && document.documentElement.scrollWidth === documentWidth;
  });
});

test("browser-epub-spread Разворот EPUB соблюдает стороны, ориентацию и позицию", { timeout: 35000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  await page.setViewportSize({ width: 1280, height: 800 });
  const file = join(temp, "spread.epub");
  await runCLI("python3", ["-c", `
from sys import argv
from zipfile import ZipFile
with ZipFile(argv[1], 'w') as book:
    book.writestr('mimetype', 'application/epub+zip')
    book.writestr('META-INF/container.xml', '<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="package.opf" media-type="application/oebps-package+xml"/></rootfiles></container>')
    sides = ['page-spread-left','page-spread-right','page-spread-left','rendition:page-spread-center']
    manifest = ''.join(f'<item id="p{i}" href="p{i}.xhtml" media-type="application/xhtml+xml"/>' for i in range(1, 5))
    refs = ''.join(f'<itemref idref="p{i}" properties="{side}"/>' for i, side in enumerate(sides, 1))
    book.writestr('package.opf', f'<package version="3.0" unique-identifier="uuid" xmlns="http://www.idpf.org/2007/opf" xmlns:dc="http://purl.org/dc/elements/1.1/"><metadata><dc:title>Разворот EPUB</dc:title><dc:identifier id="uuid">urn:uuid:a2f5a042-7c06-4b6c-84bb-0743da17470b</dc:identifier><dc:language>ru</dc:language><meta property="rendition:layout">pre-paginated</meta><meta property="rendition:spread">landscape</meta></metadata><manifest>{manifest}</manifest><spine page-progression-direction="rtl">{refs}</spine></package>')
    for i in range(1, 5):
        book.writestr(f'p{i}.xhtml', f'<html xmlns="http://www.w3.org/1999/xhtml"><head><title>Лист {i}</title><meta name="viewport" content="width=600,height=900"/></head><body style="margin:0"><p>Лист {i}</p></body></html>')
`, file]);
  const upload = await page.request.post(new URL("/api/v1/imports/books", page.url()).href, {
    headers: { "X-LibreShelf-Client": "test" },
    multipart: { files: { name: "spread.epub", mimeType: "application/epub+zip", buffer: await readFile(file) } },
  });
  assert.ok(upload.ok(), await upload.text());
  const [{ id }] = (await upload.json()).items;
  await page.goto(new URL("/?book=" + id, page.url()).href);
  const primary = page.frameLocator("#book-frame");
  const other = page.frameLocator("#book-spread-frame");
  await primary.getByText("Лист 1", { exact: true }).waitFor();
  assert.equal(await page.locator("#book-spread-frame").count(), 0);
  const cover = await page.locator("#book-frame").boundingBox(), strip = await page.locator(".fixed-reader-strip").boundingBox();
  assert.equal(cover.x, strip.x);
  assert.ok(Math.abs(strip.width - 2 * cover.width) < 1, "справа от обложки оставлен пустой слот");
  await page.keyboard.press("ArrowLeft");
  await primary.getByText("Лист 2", { exact: true }).waitFor();
  await other.getByText("Лист 3", { exact: true }).waitFor();
  const left = await page.locator("#book-spread-frame").boundingBox(), right = await page.locator("#book-frame").boundingBox();
  assert.ok(left.x < right.x, "первый лист разворота RTL находится справа");
  assert.ok(Math.abs(left.x + left.width - right.x) < 1, "между листами нет зазора");
  assert.equal(left.width, right.width);
  await other.getByText("Лист 3", { exact: true }).evaluate((el) => {
    const range = el.ownerDocument.createRange();
    range.selectNodeContents(el);
    el.ownerDocument.defaultView.getSelection().addRange(range);
    el.dispatchEvent(new MouseEvent("mouseup", { bubbles: true }));
  });
  const savedHighlight = page.waitForResponse((response) => response.request().method() === "POST" &&
    response.url().endsWith("/annotations"));
  await page.locator('.selection-bar [data-action="highlight"]').first().click();
  const annotation = await savedHighlight;
  assert.ok(annotation.ok(), await annotation.text());
  const { position } = await annotation.json();
  assert.deepEqual([position.page, position.chapter, position.quote], [3, 2, "Лист 3"]);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.locator("#book-spread-frame").waitFor({ state: "hidden" });
  await primary.getByText("Лист 2", { exact: true }).waitFor();
  await page.setViewportSize({ width: 1280, height: 800 });
  await other.getByText("Лист 3", { exact: true }).waitFor();
  await page.keyboard.press("ArrowLeft");
  await primary.getByText("Лист 4", { exact: true }).waitFor();
  await page.getByText("Позиция сохранена", { exact: true }).waitFor();
  await page.reload();
  await primary.getByText("Лист 4", { exact: true }).waitFor();
  await page.keyboard.press("ArrowRight");
  await primary.getByText("Лист 3", { exact: true }).waitFor();
  await other.getByText("Лист 2", { exact: true }).waitFor();
});

test("browser-djvu Импорт DjVu с обложкой и переход к физической странице", {
  timeout: 35000, skip: !process.env.FOLIOWAKE_DJVULIBRE_DIR,
}, async (t) => {
  const { page } = await openLibrary(t);
  const file = new URL("../../tests/testdata/synthetic-pages.djvu", import.meta.url);
  const upload = await page.request.post(new URL("/api/v1/imports/books", page.url()).href, {
    headers: { "X-LibreShelf-Client": "test" },
    multipart: { files: { name: "Скан.djvu", mimeType: "image/vnd.djvu", buffer: await readFile(file) } },
  });
  assert.ok(upload.ok(), await upload.text());
  const [{ id }] = (await upload.json()).items;
  const cover = await page.request.get(new URL(`/api/v1/books/${id}/cover`, page.url()).href);
  assert.ok(cover.ok(), await cover.text());
  assert.equal(cover.headers()["content-type"], "image/png");
  const api = new URL("/api/v1/", page.url());
  const headers = { "X-LibreShelf-Client": "test" };
  const indexing = await page.request.post(new URL("text-index", api).href, { headers, data: { book_ids: [id] } });
  assert.ok(indexing.ok(), await indexing.text());
  const job = await indexing.json();
  let snapshot;
  for (let attempt = 0; attempt < 50; attempt++) {
    const response = await page.request.get(new URL("jobs", api).href);
    assert.ok(response.ok(), await response.text());
    snapshot = (await response.json()).items.find((item) => item.id === job.id);
    if (["failed", "completed", "cancelled"].includes(snapshot?.state)) break;
    await delay(100);
  }
  assert.equal(snapshot?.state, "completed", JSON.stringify(snapshot));
  const search = await page.request.get(new URL("text-search?q=Synthetic+page+number+2", api).href);
  assert.ok(search.ok(), await search.text());
  const hits = await search.json();
  assert.ok(hits.items.some((hit) => hit.book_id === id && hit.position.page === 3), JSON.stringify({ hits, index: snapshot }));
  await page.goto(new URL(`/?book=${id}`, page.url()).href);
  const waitPage = (number) => page.waitForFunction((expected) => {
    const image = document.getElementById("pdf-page-image");
    return image?.parentElement.dataset.sheetPage === String(expected) && image.naturalWidth > 0;
  }, number);
  await waitPage(1);
  const next = page.locator(".reader-toolbar [data-action=reader-next]");
  await next.click();
  await waitPage(2);
  await next.click();
  await waitPage(3);
  await page.getByRole("button", { name: "Текст", exact: true }).click();
  await page.frameLocator("#book-frame").getByText("Synthetic page number 2", { exact: true }).waitFor();
  await page.getByText("Позиция сохранена", { exact: true }).waitFor();
  const annotationURL = new URL(`books/${id}/annotations`, api).href;
  const bookmark = await page.request.post(annotationURL, { headers, data: { kind: "bookmark", title: "Страница 3", position: { chapter: 2, page: 3 } } });
  assert.ok(bookmark.ok(), await bookmark.text());
  await page.reload();
  await waitPage(3);
  const annotations = await page.request.get(annotationURL);
  assert.ok(annotations.ok(), await annotations.text());
  assert.ok((await annotations.json()).items.some((item) => item.kind === "bookmark" && item.position.page === 3));
});

for (const mobile of [false, true]) {
  test(`browser-djvu Причина отсутствия поиска рядом с режимом чтения (${mobile ? "телефон" : "компьютер"})`, {
    timeout: 35000, skip: !process.env.FOLIOWAKE_DJVULIBRE_DIR,
  }, async (t) => {
    const options = mobile ? { viewport: { width: 360, height: 720 }, isMobile: true, hasTouch: true } : {};
    const { page } = await openLibrary(t, options);
    const file = new URL("../../tests/testdata/synthetic-image-only.djvu", import.meta.url);
    const upload = await page.request.post(new URL("/api/v1/imports/books", page.url()).href, {
      headers: { "X-LibreShelf-Client": "test" },
      multipart: { files: { name: "Только страницы.djvu", mimeType: "image/vnd.djvu", buffer: await readFile(file) } },
    });
    assert.ok(upload.ok(), await upload.text());
    const [{ id }] = (await upload.json()).items;
    await Promise.all([
      page.waitForResponse((response) => response.ok() && new URL(response.url()).pathname === `/api/v1/books/${id}/annotations`),
      page.goto(new URL(`/?book=${id}`, page.url()).href),
    ]);
    await page.waitForFunction(() => document.getElementById("pdf-page-image")?.naturalWidth > 0);
    const controls = page.locator(".reader-toolbar");
    const diagnostic = "DjVu не содержит текстового слоя; доступны графические страницы.";
    await controls.getByText(diagnostic, { exact: true }).waitFor();
    assert.equal(await controls.locator("[data-mode=text]").isDisabled(), true);
    assert.equal(await page.locator("#reader-search").isVisible(), false);
    if (!mobile) {
      const aside = page.locator("#reader-aside");
      if (!await aside.isVisible()) await controls.getByRole("button", { name: "Закладки и заметки", exact: true }).click();
      await aside.waitFor();
      assert.equal(await aside.getByText(diagnostic, { exact: true }).count(), 0);
    }
  });
}

test("browser-cbz Перелистывание справа налево и вебтун сохраняют физическую страницу", { timeout: 35000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const file = join(temp, "архив страниц.cbz");
  await runCLI("python3", ["-c", `
from struct import pack
from sys import argv
from zipfile import ZipFile
from zlib import compress, crc32
def chunk(tag, data):
    return pack('!I', len(data)) + tag + data + pack('!I', crc32(tag + data))
def image(width):
    return bytes.fromhex('89504e470d0a1a0a') + chunk(b'IHDR', pack('!IIBBBBB', width, 100, 8, 0, 0, 0, 0)) + chunk(b'IDAT', compress(bytes(100 * (width + 1)))) + chunk(b'IEND', b'')
with ZipFile(argv[1], 'w') as archive:
    for number in (10, 1, 2):
        archive.writestr(f'pages/{number}.png', image(16 + number))
    archive.writestr('ComicInfo.xml', '<ComicInfo><Title>Проверка режимов</Title><Series>Листы</Series><Volume>0</Volume><Number>1A</Number><Summary>Тестовый комикс.</Summary><Pages><Page Image="1" Type="FrontCover"/></Pages></ComicInfo>')`, file]);
  const chooser = page.waitForEvent("filechooser");
  const uploaded = page.waitForResponse((response) => response.request().method() === "POST" && response.url().endsWith("/api/v1/imports/books"));
  await page.getByRole("button", { name: "Импортировать файлы", exact: true }).click();
  await (await chooser).setFiles(file);
  const { items: [item] } = await (await uploaded).json();
  assert.equal(item.format, "cbz");
  assert.equal(item.metadata.title, "Проверка режимов");
  assert.equal(item.metadata.series_number, "1A");
  assert.equal(item.metadata.series_volume, "0");
  assert.equal(item.cover_source, "embedded");
  const card = await findBook(page, "Проверка режимов");
  await card.getByText("Листы · Том 0 · Выпуск 1A", { exact: true }).waitFor();
  await card.click();
  const inspector = page.locator(".inspector");
  await inspector.getByText("Том 0 · Выпуск 1A", { exact: true }).waitFor();
  await page.getByRole("button", { name: "Список", exact: true }).click();
  await page.locator(".book-list").getByText("Листы · Том 0 · Выпуск 1A", { exact: true }).waitFor();
  await inspector.getByRole("button", { name: "Порядок серии", exact: true }).click();
  const entry = page.locator(".series-order-book");
  await entry.getByText("Том 0 · Выпуск 1A", { exact: true }).waitFor();
  await entry.getByRole("button", { name: "Изменить сведения о выпуске", exact: true }).click();
  const details = page.getByRole("dialog", { name: "Сведения о книге" });
  const volume = details.getByRole("spinbutton", { name: "Том", exact: true });
  const issue = details.getByRole("textbox", { name: "Выпуск", exact: true });
  assert.equal(await volume.inputValue(), "0");
  assert.equal(await issue.inputValue(), "1A");
  await volume.fill("4");
  await issue.fill("002");
  const changed = page.waitForResponse((response) => response.request().method() === "PATCH" && response.url().endsWith(`/api/v1/books/${item.id}/metadata`));
  await details.getByRole("button", { name: "Сохранить", exact: true }).click();
  const saved = await changed;
  assert.ok(saved.ok(), await saved.text());
  const payload = saved.request().postDataJSON();
  assert.equal(payload.series_number, "002");
  assert.equal(payload.series_volume, "4");
  assert.equal(Object.hasOwn(payload, "series_index"), false);
  await entry.getByText("Том 4 · Выпуск 002", { exact: true }).waitFor();
  const url = new URL(`/?book=${item.id}`, page.url()).href;
  await page.goto(url);
  const waitPage = (n, width) => page.waitForFunction(([number, expected]) => {
    const image = document.getElementById("pdf-page-image");
    return image?.parentElement.dataset.sheetPage === String(number) && image.naturalWidth === expected;
  }, [n, width]);
  await waitPage(1, 17);
  await page.locator(".reader-toolbar [data-action=reader-next]").click();
  await waitPage(2, 18);
  const control = page.getByRole("combobox", { name: "Режим комикса" });
  const setMode = async (mode) => {
    const saved = page.waitForResponse((response) => response.request().method() === "PUT" && response.url().endsWith("/api/v1/settings"));
    await control.selectOption(mode);
    const response = await saved;
    assert.ok(response.ok(), await response.text());
    assert.equal((await response.json()).reader.comic_mode, mode);
  };
  await setMode("rtl");
  await waitPage(2, 18);
  const arrows = page.locator(".reader-toolbar :is([data-action=reader-prev], [data-action=reader-next])");
  assert.equal(await arrows.first().getAttribute("data-action"), "reader-next");
  await page.keyboard.press("ArrowLeft");
  await waitPage(3, 26);
  await page.keyboard.press("ArrowRight");
  await waitPage(2, 18);
  await setMode("webtoon");
  await page.locator(".comic-webtoon").waitFor();
  await waitPage(2, 18);
  await page.locator(".comic-webtoon").evaluate((viewport) => {
    viewport.scrollTop = viewport.querySelector('[data-sheet-page="3"]').offsetTop;
  });
  await waitPage(3, 26);
  await page.waitForFunction(() => document.getElementById("reader-save-state")?.textContent === "Позиция сохранена");
  await page.goto(url);
  await page.locator(".comic-webtoon").waitFor();
  await waitPage(3, 26);
});

test("browser-23 Импорт INPX и ZIP через диалог открывает книгу из архива", { timeout: 35000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const generator = fileURLToPath(new URL("../../tests/e2e/process/test_import_restart.py", import.meta.url));
  await runCLI("python3", ["-c", "from pathlib import Path; from runpy import run_path; import sys; run_path(sys.argv[1])['make_index'](Path(sys.argv[2]), 1)", generator, temp]);
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Импортировать файлы", exact: true }).click();
  await (await chooser).setFiles([join(temp, "collection.inpx"), join(temp, "books.zip")]);
  await (await findBook(page, "Книга 00000")).press("Enter");
  assert.match(await (await readText(page)).innerText(), /Первая сохранённая книга/);
});

test("browser-04 История возвращает выдачу, выбор и фокус", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t);
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  const book = await findBook(page, fixture);
  const sort = page.getByRole("combobox", { name: "Сортировка" });
  await sort.selectOption("title");
  await page.evaluate(() => {
    const deferred = { frame: null, resume: null };
    window.deferredReaderRestore = deferred;
    // Доставляем событие загрузки главы после отсоединения её iframe.
    function holdRestore(event) {
      const frame = event.target;
      if (!(frame instanceof HTMLIFrameElement) || frame.id !== "book-frame" ||
          !frame.contentDocument?.querySelector("meta[name=libreshelf-document]")) return;
      document.removeEventListener("load", holdRestore, true);
      deferred.frame = frame;
      const onLoad = frame.onload;
      frame.onload = (loadEvent) => {
        frame.onload = onLoad;
        deferred.resume = () => onLoad.call(frame, loadEvent);
      };
    }
    document.addEventListener("load", holdRestore, true);
  });
  await book.press("Enter");
  await readText(page);
  await page.waitForFunction(() => !!window.deferredReaderRestore.resume);
  await page.goBack();
  await book.waitFor({ state: "visible" });
  assert.equal(await catalogSearch(page).inputValue(), fixture);
  assert.equal(await sort.inputValue(), "title");
  assert.equal(await book.getAttribute("aria-current"), "true");
  assert.equal(await book.evaluate((card) => card === document.activeElement), true);
  assert.equal(await page.evaluate(() => {
    const frame = window.deferredReaderRestore.frame;
    return !frame.isConnected && frame.contentWindow === null;
  }), true, "возврат в каталог отсоединяет прежний iframe");
  await page.evaluate(() => window.deferredReaderRestore.resume());
  await page.goForward();
  await readText(page);
});

test("browser-05 Короткое сканирование обновляет открытую библиотеку", { timeout: 35000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const title = "Короткое сканирование";
  const file = join(temp, `${title}.txt`);
  await writeFile(file, `${title}\n\nФайл отдельного источника.`);
  await page.route("**/api/v1/jobs", async (route) => {
    // Первый ответ интерфейса приходит после завершения настоящей задачи.
    const endpoint = route.request().url();
    for (let attempt = 0; attempt < 100; attempt++) {
      const result = await (await fetch(endpoint, { signal: AbortSignal.timeout(2000) })).json();
      if (result.items.some((job) => job.kind === "scan" && job.state === "completed")) break;
      await delay(25);
    }
    await route.continue();
  });
  await page.getByRole("button", { name: "Подключить коллекцию", exact: true }).click();
  const dialog = page.getByRole("dialog");
  await dialog.locator("[name=name]").fill("Временный источник");
  await dialog.getByRole("combobox", { name: "Тип источника" }).selectOption("files");
  await dialog.locator("[name=path]").fill(file);
  await dialog.getByRole("button", { name: "Проверить источник", exact: true }).click();
  await dialog.getByText(/Источник проверен/).waitFor();
  await dialog.getByRole("button", { name: "Подключить", exact: true }).click();
  await page.locator(".book-card").getByText(title, { exact: true }).waitFor();
});

test("browser-07 Смена темы сохраняет временный языковой фильтр", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t);
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  await page.locator(".book-card").first().waitFor();
  const filters = page.getByRole("button", { name: "Все фильтры" });
  await page.evaluate(() => {
    document.activeElement.blur();
    document.getElementById("catalog-filters").click();
  });
  const dialog = page.getByRole("dialog");
  await dialog.locator('input[name="language"][value="en"]').check();
  await dialog.getByRole("button", { name: "Применить фильтры" }).click();
  await dialog.waitFor({ state: "hidden" });
  await page.waitForFunction(() => document.activeElement?.id === "catalog-filters", undefined, { timeout: 2000 });
  await openSettings(page);
  await page.getByRole("button", { name: "Сепия", exact: true }).click();
  await page.getByRole("button", { name: "Сохранить настройки", exact: true }).click();
  await page.getByText("Настройки сохранены", { exact: true }).waitFor();
  await page.getByRole("navigation", { name: "Основные разделы" }).getByRole("button", { name: "Библиотека", exact: true }).click();
  await filters.click();
  assert.equal(await dialog.locator('input[name="language"][value="en"]').isChecked(), true);
});

test("browser-08 Отмена массового действия сохраняет избранное", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t);
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  const first = page.locator(".book-card .book-title").nth(0);
  const second = page.locator(".book-card .book-title").nth(1);
  await first.click({ modifiers: ["Shift"] });
  await second.click({ modifiers: ["Shift"] });
  await page.locator(".filterbar").getByRole("button", { name: "В избранное", exact: true }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: "Отмена", exact: true }).click();
  for (const selected of [0, 1]) {
    const star = page.locator(".book-card").nth(selected).getByRole("button", { name: "Избранное", exact: true });
    assert.equal(await star.getAttribute("aria-pressed"), "false");
  }
});

test("browser-09 Резервная копия восстанавливает закладку в новом профиле", { timeout: 45000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  await (await findBook(page, fixture)).press("Enter");
  await readText(page);
  await page.getByRole("button", { name: "Поставить закладку", exact: true }).click();
  await page.locator(".reader-aside .annotation").waitFor();
  await openSettings(page);
  await page.getByRole("button", { name: "Данные и кеш", exact: true }).click();
  const downloaded = page.waitForEvent("download");
  await page.getByRole("button", { name: "Скачать резервную копию", exact: true }).click();
  const file = join(temp, "backup.json");
  await (await downloaded).saveAs(file);
  await page.getByRole("button", { name: "Восстановить профиль", exact: true }).click();
  const dialog = page.getByRole("dialog");
  await dialog.locator('[name="backup"]').setInputFiles(file);
  await dialog.getByText(/Заметок и закладок 1/).waitFor();
  const restored = join(temp, "restored profile");
  await dialog.getByRole("textbox", { name: "Абсолютный путь нового профиля" }).fill(restored);
  await dialog.getByRole("button", { name: "Восстановить", exact: true }).click();
  await page.getByText(/Профиль восстановлен/).waitFor();
  const { stdout } = await runCLI(binary, ["export-notes", "--data", restored], { timeout: 10000 });
  assert.equal(JSON.parse(stdout).filter((note) => note.kind === "bookmark" && note.book_title === fixture).length, 1);
});

test("browser-android-localized-errors Типизированная ошибка сервера и статус передачи на казахском", { timeout: 25000 }, async (t) => {
  const { page } = await openLibrary(t, { locale: "kk-KZ", viewport: { width: 360, height: 720 }, hasTouch: true, isMobile: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const note = { id: "a".repeat(32), kind: "note", title: "Жеке жазба" };
  let attempts = 0;
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search, searchParams } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { connected: true, online: true, downloaded: 1,
      nearby_transfer: { id: "failed", phase: "failed", sending: false, error: "соединение для передачи книги прервалось или не установлено" } } });
    if (pathname === "/android/update") return route.fulfill({ status: 204 });
    if (pathname === "/api/v1/annotations") {
      if (searchParams.get("notes_scope") === "device") return route.fulfill({ json: { items: [note] } });
      if (++attempts === 1) return route.fulfill({ status: 503, json: { code: "server_unavailable", error: "Связь с сервером потеряна" } });
      return route.fulfill({ json: { items: [{ ...note, id: "b".repeat(32), title: "Сервердегі жазба" }] } });
    }
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });
  await page.goto(`${android}/#notes`);
  await page.getByText("Жеке жазба", { exact: true }).waitFor();
  await page.getByText("Сервермен байланыс үзілді", { exact: true }).waitFor();
  await page.getByRole("button", { name: "Қайталау", exact: true }).click();
  await page.getByText("Сервердегі жазба", { exact: true }).waitFor();
  await page.locator(".notification-button").click();
  await page.locator("#activity-nearby-transfer").getByRole("alert").getByText("Кітапты тасымалдау байланысы үзілді немесе орнатылмады", { exact: true }).waitFor();
});

test("browser-android-local-notes Заметки устройства видны до ответа сервера и после тайм-аута", { timeout: 25000 }, async (t) => {
  const received = Promise.withResolvers(), timeout = Promise.withResolvers();
  const searchingServer = Promise.withResolvers(), resumeServer = Promise.withResolvers();
  t.after(() => {
    timeout.resolve();
    resumeServer.resolve();
  });
  const { page } = await openLibrary(t);
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  let device = { id: "1".repeat(32), kind: "note", title: "Маяк на устройстве", text: "Запись", updated_at: 1000 };
  const deleted = { id: "2".repeat(32), kind: "note", title: "Удалённая запись" };
  const server = { id: "3".repeat(32), kind: "note", title: "Маяк на сервере" };
  const cached = { id: "4".repeat(32), kind: "note", title: "Старая серверная запись", updated_at: 1000 };
  const fresh = { ...cached, title: "Обновлённая серверная запись", updated_at: 2000 };
  const changedTitle = "К маяку вернусь";
  let deviceRequests = 0, serverRequests = 0, online = true, deviceAvailable = true;
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search, searchParams } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { connected: true, online, downloaded: 1 } });
    if (pathname === "/android/update") return route.fulfill({ status: 204 });
    if (pathname === `/api/v1/annotations/${device.id}` && route.request().method() === "PATCH") {
      device = { ...device, ...route.request().postDataJSON(), updated_at: 3000 };
      return route.fulfill({ json: device });
    }
    if (pathname === "/api/v1/annotations") {
      const scope = searchParams.get("notes_scope");
      if (scope === "device") {
        deviceRequests++;
        if (!deviceAvailable) return route.fulfill({ status: 500, json: { error: "Ошибка чтения устройства" } });
        return route.fulfill({ json: { items: [device, cached], pending_ids: [device.id, deleted.id] } });
      }
      assert.equal(scope, "server");
      if (++serverRequests === 1) {
        received.resolve();
        await timeout.promise;
        return route.fulfill({ status: 504, json: { error: "Сервер не успел ответить", code: "server_timeout" } });
      }
      if (serverRequests === 4) {
        searchingServer.resolve();
        await resumeServer.promise;
      }
      return route.fulfill({ json: { items: [{ ...device, title: "Старая локальная запись", updated_at: 4000 }, deleted, server, fresh] } });
    }
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });
  await page.goto(`${android}/#notes`);
  await received.promise;
  const local = page.getByText(device.title, { exact: true });
  await local.waitFor();
  await page.getByText(cached.title, { exact: true }).waitFor();
  await page.getByText("Загружаем заметки…", { exact: true }).waitFor();
  timeout.resolve();
  await page.getByText("Сервер не успел ответить", { exact: true }).waitFor();
  assert.equal(await local.isVisible(), true);
  await page.getByRole("button", { name: "Повторить", exact: true }).click();
  const remote = page.getByText(server.title, { exact: true });
  await remote.waitFor();
  await page.getByText(fresh.title, { exact: true }).waitFor();
  assert.equal(await page.getByText(cached.title, { exact: true }).count(), 0);
  assert.equal(deviceRequests, 1);
  assert.equal(await page.getByText(deleted.title, { exact: true }).count(), 0);
  assert.equal(await page.getByText("Старая локальная запись", { exact: true }).count(), 0);
  const refreshStatus = () => page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  online = false;
  await refreshStatus();
  await remote.waitFor({ state: "hidden" });
  assert.equal(await local.isVisible(), true);
  online = true;
  await refreshStatus();
  await remote.waitFor();
  assert.equal(await local.isVisible(), true);
  assert.equal(deviceRequests, 1);
  assert.equal(serverRequests, 3);
  deviceAvailable = false;
  await page.getByRole("searchbox", { name: "Поиск по заметкам" }).fill("Маяк");
  await page.getByText("Ошибка чтения устройства", { exact: true }).waitFor();
  await searchingServer.promise;
  deviceAvailable = true;
  await page.getByRole("button", { name: "Повторить", exact: true }).click();
  await local.waitFor();
  resumeServer.resolve();
  await remote.waitFor();
  assert.equal(serverRequests, 4, "Повтор чтения на устройстве перезапустил запрос сервера");
  const localCard = page.locator("article.annotation").filter({ hasText: device.title });
  await localCard.getByRole("button", { name: "Изменить запись", exact: true }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Заголовок").fill(changedTitle);
  await dialog.getByRole("button", { name: "Сохранить", exact: true }).click();
  await page.getByText(changedTitle, { exact: true }).waitFor();
  await page.getByText(fresh.title, { exact: true }).waitFor();
});

test("browser-android-legacy-quote Android копирует цитату с источником со старого сервера", { timeout: 25000 }, async (t) => {
  const { page } = await openLibrary(t, { permissions: ["clipboard-read", "clipboard-write"], viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const record = {
    id: "2".repeat(32), format: "pdf", metadata: { title: "Атлас маяков", authors: ["Анна Лесная"] },
  };
  const note = {
    id: "1".repeat(32), book_id: record.id, book_title: record.metadata.title, kind: "highlight",
    title: "Старая запись", text: "Комментарий к цитате", position: { quote: "Погас последний маяк", chapter: 5 },
  };
  let legacy = true;
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search, searchParams } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { connected: true, online: true, downloaded: 0 } });
    if (pathname === "/api/v1/annotations") return route.fulfill({ json: { items: [note] } });
    if (pathname === `/api/v1/annotations/${note.id}`) {
      assert.equal(searchParams.get("format"), "markdown");
      return route.fulfill(legacy ? { json: note } : { contentType: "text/html", body: "<p>Войдите в систему</p>" });
    }
    if (pathname === `/api/v1/books/${record.id}`) return route.fulfill({ json: record });
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });
  await page.goto(`${android}/#notes`);
  await page.getByRole("button", { name: "Копировать цитату с источником", exact: true }).tap();
  await page.getByText("Цитата с источником скопирована", { exact: true }).waitFor();
  const copied = await page.evaluate(() => navigator.clipboard.readText());
  assert.ok(!copied.startsWith("{"), copied);
  for (const part of [note.position.quote, note.text, "Анна Лесная · Атлас маяков · Страница 6", "libreshelf://annotation/" + note.id]) {
    assert.ok(copied.includes(part), copied);
  }
  legacy = false;
  await page.getByRole("button", { name: "Копировать цитату с источником", exact: true }).tap();
  await page.getByText("Не удалось получить текст цитаты", { exact: true }).waitFor();
  assert.equal(await page.evaluate(() => navigator.clipboard.readText()), copied);
});

function citationPDF(title, author, secondPageGeometry = "") {
  const metadata = (value) => "<FEFF" + Buffer.from(value, "utf16le").swap16().toString("hex") + ">";
  const stream = (body) => `<< /Length ${body.length} >>\nstream\n${body}\nendstream`;
  const sheet = (contents, geometry = "") => `<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 400] ${geometry} /Resources << /Font << /F1 7 0 R >> >> /Contents ${contents} 0 R >>`;
  const cmap = "/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n/CMapName /TestCyrillic def\n/CMapType 2 def\n1 begincodespacerange\n<00> <FF>\nendcodespacerange\n4 beginbfchar\n<41> <041C>\n<42> <0430>\n<43> <044F>\n<44> <043A>\nendbfchar\nendcmap\nCMapName currentdict /CMap defineresource pop\nend\nend";
  const objects = [
    "<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R 5 0 R] /Count 2 >>",
    sheet(4), stream("BT /F1 14 Tf 40 340 Td (1) Tj ET"),
    sheet(6, secondPageGeometry), stream("BT /F1 14 Tf 40 340 Td (ABCD) Tj ET"),
    "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /FirstChar 65 /LastChar 68 /Widths [720 550 600 540] /Encoding << /Differences [65 /afii10030 /afii10065 /afii10097 /afii10076] >> /ToUnicode 8 0 R >>",
    stream(cmap), `<< /Title ${metadata(title)} /Author ${metadata(author)} >>`,
  ];
  let pdf = "%PDF-1.4\n";
  const offsets = objects.map((value, index) => {
    const offset = pdf.length;
    pdf += `${index + 1} 0 obj\n${value}\nendobj\n`;
    return String(offset).padStart(10, "0") + " 00000 n \n";
  });
  return pdf + `xref\n0 10\n0000000000 65535 f \n${offsets.join("")}trailer\n<< /Size 10 /Root 1 0 R /Info 9 0 R >>\nstartxref\n${pdf.length}\n%%EOF\n`;
}

test("browser-study-notes Конспект полки сохраняет цитаты, поиск и Markdown после перезапуска", { timeout: 45000 }, async (t) => {
  const { page, restart } = await openLibrary(t);
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  await findBook(page, fixture);
  const origin = new URL(page.url()).origin;
  const headers = { "X-LibreShelf-Client": "web" };
  async function send(path, data, method = "POST") {
    const response = await page.request.fetch(origin + "/api/v1" + path, { method, headers, data });
    assert.ok(response.ok(), await response.text());
    return response.json();
  }
  const sources = [];
  for (const title of [fixture, "Архитектура тишины"]) {
    const bookID = await (await findBook(page, title)).getAttribute("data-book");
    const bookPath = "/books/" + bookID;
    const session = await send(bookPath + "/open", {});
    const reader = "/reader/" + session.id;
    const { blocks } = await send(reader + "/chapters/1", undefined, "GET");
    const block = blocks.findIndex((item) => item.text.length > 40 && /^\p{Script=Cyrillic}/u.test(item.text));
    assert.ok(block >= 0);
    const quote = blocks[block].text.split(/\s+/).slice(0, 4).join(" ");
    const note = await send(bookPath + "/annotations", { kind: "highlight", title: "Ссылка",
      position: { chapter: 1, block, quote, content_id: session.content_id } });
    sources.push({ link: `${origin}/#annotation=${note.id}`, quote, bookID, title });
    await page.request.delete(origin + "/api/v1" + reader, { headers });
  }
  assert.equal(sources.length, 2);
  const shelf = await send("/collections", { name: "Курс истории" });
  const root = `/collections/${shelf.id}/study-notes`;
  await page.getByRole("navigation", { name: "Основные разделы" }).getByRole("button", { name: "Коллекции", exact: true }).click();
  await page.getByRole("button", { name: "Действия с коллекцией", exact: true }).click();
  await page.getByRole("menuitem", { name: "Учебные конспекты" }).click();
  const list = page.getByRole("dialog", { name: "Учебные конспекты" });
  await list.getByRole("button", { name: "Новый конспект" }).click();
  let editor = page.getByRole("dialog", { name: "Новый конспект" });
  await editor.getByRole("textbox", { name: "Заголовок" }).fill("Два берега");
  await editor.getByRole("textbox", { name: "Текст", exact: true }).fill("Сравнение морских маршрутов.\nЛичная мысль.");
  await editor.getByRole("textbox", { name: "Ссылка на цитату" }).fill(sources[0].link);
  await editor.getByRole("button", { name: "Сохранить" }).click();
  await list.getByRole("button", { name: "Два берега" }).click();
  editor = page.getByRole("dialog", { name: "Изменить конспект" });
  await editor.getByText(sources[0].quote).waitFor();
  await editor.getByRole("textbox", { name: "Ссылка на цитату" }).fill(sources[1].link);
  await editor.getByRole("button", { name: "Сохранить" }).click();
  const query = list.getByRole("searchbox", { name: "Поиск по заголовку и тексту" });
  await query.fill("не найдено");
  await list.getByRole("button", { name: "Найти", exact: true }).click();
  await list.getByText("Конспекты не найдены").waitFor();
  await query.fill("МОРСКИХ");
  await list.getByRole("button", { name: "Найти", exact: true }).click();
  await list.getByRole("button", { name: "Два берега" }).click();
  await editor.locator("blockquote").filter({ hasText: sources[1].title }).getByText(sources[1].quote).waitFor();
  const file = page.waitForEvent("download");
  await editor.getByRole("button", { name: "Экспорт Markdown" }).click();
  const markdown = await readFile(await (await file).path(), "utf8");
  assert.match(markdown, /^# Два берега\n\nСравнение морских маршрутов\.\nЛичная мысль\./);
  for (const source of sources) {
    assert.ok(markdown.includes("> " + source.quote));
    assert.ok(markdown.includes(source.link));
  }
  const saved = await send(root + "?q=Два", undefined, "GET");
  assert.equal(saved.items.length, 1);
  const conflict = await page.request.patch(`${origin}/api/v1${root}/${saved.items[0].id}`, {
    headers, data: { title: "Устаревшая версия", body: "Правка другого сеанса", revision: 1 },
  });
  assert.equal(conflict.status(), 409);
  await restart();
  const restored = await page.request.get(new URL("/api/v1" + root + "?q=Два", page.url()).href, { headers });
  assert.ok(restored.ok(), await restored.text());
  assert.deepEqual(await restored.json(), saved);
  await page.getByRole("navigation", { name: "Основные разделы" }).getByRole("button", { name: "Коллекции", exact: true }).click();
  await page.getByRole("button", { name: "Действия с коллекцией", exact: true }).click();
  await page.getByRole("menuitem", { name: "Учебные конспекты" }).click();
  await list.getByRole("button", { name: "Два берега" }).click();
  for (const source of sources) {
    await editor.locator("blockquote").filter({ hasText: source.title }).getByText(source.quote).waitFor();
  }
  const opened = page.waitForResponse((response) => response.ok() &&
    new URL(response.url()).pathname === `/api/v1/books/${sources[0].bookID}/open`);
  await editor.getByRole("button", { name: "Открыть источник" }).first().click();
  await opened;
  await page.locator("#book-frame, #pdf-page-image").first().waitFor();

  const kk = await browser.newPage({ locale: "kk-KZ" });
  try {
    await kk.goto(new URL("/#collections", page.url()).href);
    await kk.getByRole("button", { name: "Жинақ әрекеттері", exact: true }).click();
    await kk.getByRole("menuitem", { name: "Оқу конспектілері" }).click();
    const kkList = kk.getByRole("dialog", { name: "Оқу конспектілері" });
    await kkList.getByRole("button", { name: "Два берега" }).click();
    const kkEditor = kk.getByRole("dialog", { name: "Конспектіні өңдеу" });
    await kkEditor.getByRole("textbox", { name: "Дәйексөз сілтемесі" }).waitFor();
    assert.equal(await kkEditor.getByRole("textbox", { name: "Тақырып", exact: true }).inputValue(), "Два берега");
    await kkEditor.getByRole("button", { name: "Дереккөзді ашу" }).first().waitFor();
  } finally {
    await kk.close();
  }
});

test("browser-review-cards Карточки заметок сохраняют источник, очередь и Anki TSV", { timeout: 45000 }, async (t) => {
  const { page } = await openLibrary(t);
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  const origin = new URL(page.url()).origin;
  const bookID = await (await findBook(page, fixture)).getAttribute("data-book");
  const headers = { "X-LibreShelf-Client": "web" };
  const titles = ["Первая запись", "Вторая запись"];
  const notes = [];
  for (const title of titles) {
    const response = await page.request.post(`${origin}/api/v1/books/${bookID}/annotations`, {
      headers, data: { title, kind: "note", text: "Исходная заметка", tags: ["курс истории"], position: {} },
    });
    assert.ok(response.ok(), await response.text());
    notes.push(await response.json());
  }
  await page.getByRole("navigation", { name: "Основные разделы" }).getByRole("button", { name: "Заметки", exact: true }).click();
  const wide = page.viewportSize();
  await page.setViewportSize({ width: 360, height: 720 });
  await page.locator(".annotation footer").first().waitFor();
  assert.ok(await page.locator(".annotation footer").evaluateAll((footers) =>
    footers.every((footer) => footer.scrollWidth <= footer.clientWidth)));
  await page.setViewportSize(wide);
  const question = "# Маяк?\nВторая строка";
  const answers = ['Ответ: "Маяк".\nВкладка\t<свет>', "Другой ответ"];
  for (const [index, title] of titles.entries()) {
    const item = page.locator("article.annotation").filter({ has: page.getByRole("heading", { name: title }) });
    await item.getByRole("button", { name: "Сделать карточку", exact: true }).click();
    const editor = page.getByRole("dialog", { name: "Карточка для повторения" });
    await editor.getByRole("textbox", { name: "Вопрос" }).fill(question);
    await editor.getByRole("textbox", { name: "Ответ" }).fill(answers[index]);
    await editor.getByRole("button", { name: "Сохранить", exact: true }).click();
    await editor.waitFor({ state: "hidden" });
    await item.getByRole("button", { name: "Изменить карточку" }).waitFor();
  }
  const response = await page.request.patch(`${origin}/api/v1/annotations/${notes[0].id}`, {
    headers, data: { text: "Старая форма сохраняет запись" },
  });
  assert.ok(response.ok(), await response.text());
  assert.equal((await response.json()).review.answer, answers[0]);
  await page.reload();
  const open = page.getByRole("button", { name: "Повторить карточки" });
  await open.click();
  const review = page.getByRole("dialog", { name: "Повторение карточек" });
  await review.getByRole("heading", { name: question }).waitFor();
  await review.getByRole("button", { name: "Открыть источник" }).click();
  await page.locator("#book-frame").waitFor();
  await page.getByRole("navigation", { name: "Основные разделы" }).getByRole("button", { name: "Заметки", exact: true }).click();
  await open.click();
  await review.getByRole("heading", { name: question }).waitFor();
  await review.getByText("курс истории", { exact: true }).waitFor();
  assert.equal(await review.getByText(/Ответ:|Другой ответ/).count(), 0);
  await review.getByRole("button", { name: "Показать ответ" }).click();
  await review.getByText(/Ответ:|Другой ответ/).waitFor();
  await review.getByRole("button", { name: "Запомнил" }).click();
  await review.getByText("К повторению · 1", { exact: true }).waitFor();
  await review.getByRole("button", { name: "Показать ответ" }).click();
  await review.getByRole("button", { name: "Повторить позже" }).click();
  await review.getByText("Карточек к повторению пока нет").waitFor();
  const file = page.waitForEvent("download");
  await review.getByRole("button", { name: "Экспорт Anki TSV" }).click();
  const exportFile = await file;
  assert.equal(exportFile.suggestedFilename(), "foliowake-cards.tsv");
  const tsv = await readFile(await exportFile.path(), "utf8");
  assert.ok(tsv.startsWith("#separator:tab\n#html:false\n#columns:Front\tBack\tTags\n#tags column:3\n"));
  assert.equal(tsv.split(question).length - 1, 2);
  assert.ok(tsv.includes('Ответ: ""Маяк"".\nВкладка\t<свет>'));
  for (const note of notes) assert.ok(tsv.includes(`${origin}/#annotation=${note.id}"\t"курс_истории"`));
  const cards = await (await page.request.get(`${origin}/api/v1/annotations?cards=true`)).json();
  assert.deepEqual(cards.items.map(({ review }) => review.step), [0, 1]);
  assert.ok(cards.items.every(({ review }) => review.due_at > Date.now()));

  await page.reload();
  await open.click();
  await review.getByText("Карточек к повторению пока нет").waitFor();
});

test("browser-review-card-locale Карточка и повторение на казахском", { timeout: 45000 }, async (t) => {
  const { page, restart } = await openLibrary(t, { locale: "kk-KZ", viewport: { width: 320, height: 720 } });
  await page.getByRole("button", { name: "Үлгі жинақты көру" }).click();
  await page.locator(".book-card[data-book]").first().waitFor();
  const origin = new URL(page.url()).origin;
  const book = await page.locator(".book-card[data-book]").first().getAttribute("data-book");
  const headers = { "X-LibreShelf-Client": "web" };
  const note = await page.request.post(`${origin}/api/v1/books/${book}/annotations`, {
    headers, data: { title: "Пример заметки", text: "Текст заметки", kind: "note", tags: ["history"], position: {} },
  });
  assert.ok(note.ok(), await note.text());
  const { id } = await note.json();
  await page.goto(origin + "/#notes");
  await page.getByRole("button", { name: "Карточка жасау", exact: true }).click();
  const editor = page.getByRole("dialog", { name: "Қайталауға арналған карточка" });
  const question = "Вопрос из заметки";
  const answer = "Mixed answer: жауап";
  await editor.getByRole("textbox", { name: "Сұрақ", exact: true }).fill(question);
  await editor.getByRole("textbox", { name: "Жауап", exact: true }).fill(answer);
  await editor.getByRole("button", { name: "Сақтау", exact: true }).click();
  await page.getByRole("button", { name: "Карточканы өңдеу", exact: true }).waitFor();

  const review = page.getByRole("dialog", { name: "Карточкаларды қайталау" });
  const open = page.getByRole("button", { name: "Карточкаларды қайталау", exact: true });
  const failure = "Fixture unavailable";
  const finish = Promise.withResolvers();
  await page.route("**/api/v1/annotations?cards=true", async (route) => {
    await finish.promise;
    await route.fulfill({ status: 503, json: { error: failure } });
  }, { times: 1 });
  try {
    await open.click();
    await review.getByText("Карточкалар жүктеліп жатыр…", { exact: true }).waitFor();
  } finally {
    finish.resolve();
  }
  await review.getByText(`Карточкаларды жүктеу мүмкін болмады. ${failure}`, { exact: true }).waitFor();
  await review.getByRole("button", { name: "Жабу", exact: true }).last().click();
  await open.click();
  await review.getByRole("heading", { name: question }).waitFor();
  await review.getByText("Қайталау керек · 1", { exact: true }).waitFor();
  await review.getByRole("button", { name: "Дереккөзді ашу", exact: true }).waitFor();
  await review.getByRole("button", { name: "Anki TSV экспорты", exact: true }).waitFor();
  assert.equal(await review.getByText(answer, { exact: true }).count(), 0);
  await review.getByRole("button", { name: "Жауапты көрсету", exact: true }).click();
  await review.getByText(answer, { exact: true }).waitFor();
  await review.getByRole("button", { name: "Кейін қайталау", exact: true }).waitFor();
  assert.ok(await review.evaluate((dialog) => dialog.scrollWidth <= dialog.clientWidth));
  await page.route(`**/api/v1/annotations/${id}`, (route) => route.fulfill({ status: 503, json: { error: failure } }), { times: 1 });
  const remember = review.getByRole("button", { name: "Есте сақтадым", exact: true });
  await remember.click();
  await page.getByRole("alert").filter({ hasText: `Карточканы сақтау мүмкін болмады. ${failure}` }).waitFor();
  await review.getByText(answer, { exact: true }).waitFor();
  await remember.click();
  const empty = review.getByText("Қайталауға арналған карточкалар әзірге жоқ", { exact: true });
  await empty.waitFor();

  await restart();
  const currentOrigin = new URL(page.url()).origin;
  await page.goto(currentOrigin + "/#notes");
  await open.click();
  await empty.waitFor();
  assert.equal(await page.locator("html").getAttribute("lang"), "kk");
  const cards = await (await page.request.get(`${currentOrigin}/api/v1/annotations?cards=true`)).json();
  assert.deepEqual(cards.items.map(({ review }) => [review.question, review.answer, review.step]), [[question, answer, 1]]);
  assert.ok(cards.items[0].review.due_at > Date.now());
});

test("browser-android-review-cards Карточки устройства доступны до ответа сервера", { timeout: 20000 }, async (t) => {
  const pending = Promise.withResolvers(), release = Promise.withResolvers();
  t.after(release.resolve);
  const { page } = await openLibrary(t);
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const cards = ["Первый вопрос", "Второй вопрос", "Вопрос с сервера"].map((question, i) => ({
    id: String(i + 1).repeat(32), kind: "note", title: question, updated_at: 1000,
    review: { question, answer: question + " — ответ", due_at: i < 2 ? i : 0, step: 0 },
  }));
  const saved = [];
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search, searchParams } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { connected: true, online: true, downloaded: 1 } });
    if (pathname === "/android/update") return route.fulfill({ status: 204 });
    if (pathname === "/api/v1/annotations") {
      if (searchParams.get("notes_scope") === "device") {
        return route.fulfill({ json: { items: cards.slice(0, 2) } });
      }
      if (searchParams.has("cards")) {
        pending.resolve();
        await release.promise;
      }
      return route.fulfill({ json: { items: [{ ...cards[0], updated_at: 2000 }, cards[2]] } });
    }
    if (pathname.startsWith("/api/v1/annotations/") && route.request().method() === "PATCH") {
      const id = pathname.split("/").pop();
      const body = route.request().postDataJSON();
      assert.equal(body.updated_at_base, 1000);
      assert.ok(body.review.due_at > Date.now());
      saved.push(id);
      return route.fulfill({ json: { ...cards.find((item) => item.id === id), updated_at: 3000, review: body.review } });
    }
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });
  await page.goto(`${android}/#notes`);
  await page.getByRole("button", { name: "Повторить карточки", exact: true }).click();
  await pending.promise;
  const dialog = page.getByRole("dialog", { name: "Повторение карточек" });
  const reveal = dialog.getByRole("button", { name: "Показать ответ", exact: true });
  const remember = dialog.getByRole("button", { name: "Запомнил", exact: true });
  await dialog.getByRole("heading", { name: cards[0].review.question, exact: true }).waitFor({ timeout: 4000 });
  await reveal.click();
  await remember.click();
  await dialog.getByRole("heading", { name: cards[1].review.question, exact: true }).waitFor();
  await reveal.click();
  await remember.focus();
  release.resolve();
  await dialog.getByText("К повторению · 2", { exact: true }).waitFor();
  assert.equal(await dialog.getByText(cards[1].review.answer, { exact: true }).isVisible(), true);
  assert.equal(await remember.evaluate((button) => button === document.activeElement), true);
  await remember.click();
  await dialog.getByRole("heading", { name: cards[2].review.question, exact: true }).waitFor();
  assert.deepEqual(saved, cards.slice(0, 2).map((item) => item.id));
});

test("browser-annotation-links Цитаты EPUB и PDF сохраняют источник и ссылку на исходный фрагмент", { timeout: 50000 }, async (t) => {
  const { page, temp } = await openLibrary(t, { permissions: ["clipboard-read", "clipboard-write"] });
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  const origin = new URL(page.url()).origin;
  const pdfTitle = "Атлас маяков", pdfAuthor = "Анна Лесная";
  const pdfPath = join(temp, pdfTitle + ".pdf");
  await writeFile(pdfPath, citationPDF(pdfTitle, pdfAuthor));
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Импортировать файлы", exact: true }).click();
  await (await chooser).setFiles(pdfPath);
  const notes = page.getByRole("navigation", { name: "Основные разделы" }).getByRole("button", { name: "Заметки", exact: true });
  const headers = { "X-LibreShelf-Client": "web" };
  async function makeQuote(bookTitle, title, pdf = false) {
    const card = await findBook(page, bookTitle);
    const bookID = await card.getAttribute("data-book");
    const route = `${origin}/api/v1/books/${bookID}`;
    const sessionResponse = await page.request.post(route + "/open", { headers, data: {} });
    assert.ok(sessionResponse.ok(), await sessionResponse.text());
    const session = await sessionResponse.json();
    const reader = `${origin}/api/v1/reader/${session.id}`;
    let position;
    if (pdf) {
      const layer = await (await page.request.get(reader + "/pages/2/text")).json();
      const word = layer.words.find((item) => item.text === "Маяк");
      assert.ok(word, "Кириллический текст PDF извлечён");
      position = { chapter: layer.chapter, block: word.block, offset: word.offset, quote: word.text };
    } else {
      const { blocks } = await (await page.request.get(reader + "/chapters/1")).json();
      const block = blocks.findIndex((item) => /^\p{Script=Cyrillic}/u.test(item.text) && item.text.length > 24);
      assert.ok(block >= 0, "Кириллический фрагмент EPUB найден");
      position = { chapter: 1, block, quote: blocks[block].text.split(/\s+/).slice(0, 3).join(" ") };
    }
    const saved = await page.request.post(route + "/annotations", {
      headers, data: { title, kind: "highlight", text: "Личный текст записи", position: { ...position, content_id: session.content_id } },
    });
    assert.ok(saved.ok(), await saved.text());
    const { id } = await saved.json();
    await page.request.delete(reader, { headers });
    return { id, quote: position.quote };
  }
  const titles = ["Запись EPUB", "Старая запись PDF", "Запись из текста PDF"];
  const quotations = [await makeQuote(fixture, titles[0]), await makeQuote(pdfTitle, titles[1], true)];
  await (await findBook(page, pdfTitle)).press("Enter");
  await page.locator("#pdf-page-image[alt='Страница 1']").waitFor();
  await page.getByRole("button", { name: "Текст", exact: true }).click();
  await readText(page);
  await page.locator(".reader-toolbar [data-action='reader-next']").first().click();
  await page.frameLocator("#book-frame").getByText("Маяк", { exact: true }).dblclick();
  await page.getByRole("toolbar", { name: "Действия с выделенным текстом" }).getByRole("button", { name: "Заметка", exact: true }).click();
  const editor = page.getByRole("dialog", { name: "Сохранить мысль" });
  await editor.getByRole("textbox", { name: "Заголовок", exact: true }).fill(titles[2]);
  await editor.getByRole("textbox", { name: "Заметка", exact: true }).fill("Личный текст записи");
  const posted = page.waitForResponse((response) => response.request().method() === "POST" && response.url().endsWith("/annotations"));
  await editor.getByRole("button", { name: "Сохранить", exact: true }).click();
  const selected = await (await posted).json();
  assert.equal(selected.position.page, 2);
  assert.equal(selected.position.quote, "Маяк");
  quotations.push({ id: selected.id, quote: selected.position.quote });
  await editor.waitFor({ state: "hidden" });
  await notes.click();
  const download = page.waitForEvent("download");
  await page.getByRole("button", { name: "Экспорт Markdown", exact: true }).click();
  const markdown = await readFile(await (await download).path(), "utf8");
  for (const [i, title] of titles.entries()) {
    await notes.click();
    const card = page.locator(".annotation").filter({ has: page.getByRole("heading", { name: title, exact: true }) });
    await card.getByRole("button", { name: "Копировать цитату с источником", exact: true }).click();
    await page.getByText("Цитата с источником скопирована", { exact: true }).last().waitFor();
    const copied = await page.evaluate(() => navigator.clipboard.readText());
    const { id, quote } = quotations[i];
    assert.ok(copied.includes("> " + quote));
    assert.ok(copied.includes("Личный текст записи"));
    assert.ok(copied.includes(i === 0 ? `Ника Волна · ${fixture} · Глава 2` : `${pdfAuthor} · ${pdfTitle} · Страница 2`));
    assert.ok(markdown.includes(copied));
    const exportedLink = copied.match(/\(<(https?:\/\/[^>]+)>\)/)?.[1];
    assert.equal(exportedLink, `${origin}/#annotation=${id}`);
    await card.getByRole("button", { name: "Копировать ссылку на запись", exact: true }).click();
    await page.getByText("Ссылка на запись скопирована", { exact: true }).last().waitFor();
    const link = await page.evaluate(() => navigator.clipboard.readText());
    assert.equal(link, exportedLink);
    await page.goto("about:blank");
    await page.goto(exportedLink);
    if (i === 0) {
      await readText(page);
      await page.getByText(/Глава 2 \/ \d+/).waitFor();
      await page.frameLocator("#book-frame").locator("mark").getByText(quote, { exact: true }).waitFor();
    } else {
      await page.locator("#pdf-page-image[alt='Страница 2']").waitFor();
      assert.equal(await page.locator("#pdf-page-image").getAttribute("alt"), "Страница 2");
      await page.locator(".pdf-word.pdf-search-hit").getByText(quote, { exact: true }).waitFor();
    }
  }
  await notes.click();
  await page.getByRole("button", { name: "Открыть ссылку", exact: true }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("textbox", { name: "Ссылка", exact: true }).fill(`libreshelf://annotation/${quotations[0].id}`);
  await dialog.getByRole("button", { name: "Открыть", exact: true }).click();
  await readText(page);
  await page.getByText(/Глава 2 \/ \d+/).waitFor();
  await page.goto(`${origin}/#annotation=${"0".repeat(32)}`);
  await page.getByText("Запись недоступна в этой библиотеке или профиле", { exact: true }).waitFor();
  assert.equal(await page.getByText("Личный текст записи", { exact: true }).count(), 0);
});

test("browser-11 PDF показывает настоящий разворот", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t);
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  await (await findBook(page, "The Geometry of Quiet")).press("Enter");
  const viewport = page.locator("#pdf-viewport");
  const first = viewport.getByRole("img", { name: "Страница 1", exact: true });
  const second = viewport.getByRole("img", { name: "Страница 2", exact: true });
  await first.waitFor();
  await page.getByRole("button", { name: "Разворот", exact: true }).click();
  await second.waitFor();
  await page.waitForFunction(() => [...document.querySelectorAll("#pdf-viewport img")].every((image) => image.naturalWidth > 0));
  assert.equal(await viewport.locator("img").count(), 2);
  assert.ok((await first.boundingBox()).x < (await second.boundingBox()).x);
  await page.getByRole("button", { name: "Разворот", exact: true }).click();
  await second.waitFor({ state: "detached" });
  await first.waitFor();
});

test("browser-android-pdf-ink Перо, координаты, отмена и удаление штрихов", { timeout: 45000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 740, height: 830 }, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://pdf.reader.mygo.localhost";
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  const id = await (await findBook(page, "The Geometry of Quiet")).getAttribute("data-book");
  const routeBook = "/api/v1/books/" + id;
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { connected: true, online: false, downloaded: 1 } });
    const headers = { ...route.request().headers() };
    if (headers.origin === android) headers.origin = backend;
    const response = await route.fetch({ url: backend + pathname + search, headers });
    if (pathname === routeBook + "/open" && response.ok()) {
      return route.fulfill({ response, json: { ...await response.json(), pdf_ink: true } });
    }
    return route.fulfill({ response });
  });
  const annotations = () => page.request.get(backend + routeBook + "/annotations")
    .then(response => response.json()).then(data => data.items.filter(item => item.position.ink));
  const originalPDF = await page.request.get(backend + routeBook + "/download").then(response => response.body());
  const pen = await page.context().newCDPSession(page);
  const tool = async (name) => {
    const menu = page.locator(".reader-tools");
    if (await menu.getAttribute("open") === null) await menu.locator("summary").click();
    await menu.getByRole("button", { name, exact: true }).click();
  };
  const canvas = page.locator(".pdf-ink-layer");
  const image = page.locator("#pdf-page-image");
  const box = async () => {
    await page.waitForFunction(() => document.querySelector("#pdf-page-image")?.naturalWidth > 0);
    return image.boundingBox();
  };
  const send = (type, x, y) => pen.send("Input.dispatchMouseEvent", {
    type, x, y, pointerType: "pen", button: type === "mouseMoved" ? "none" : "left", buttons: type === "mouseReleased" ? 0 : 1,
    clickCount: type === "mouseMoved" ? 0 : 1,
  });
  const draw = async (start, end) => {
    await send("mousePressed", ...start);
    await send("mouseMoved", ...end);
    await send("mouseReleased", ...end);
  };
  await page.goto(`${android}/?book=${id}`);
  await box();
  await tool("Рисовать пером");
  const touch = (type, y) => pen.send("Input.dispatchTouchEvent", { type, touchPoints: y ? [{ x: 320, y }] : [] });
  await touch("touchStart", 470);
  await touch("touchMove", 421);
  await touch("touchMove", 365);
  await touch("touchEnd");
  await page.waitForFunction(() => document.getElementById("pdf-viewport").scrollTop > 20);
  assert.deepEqual(await annotations(), [], "Свайп пальцем прокручивает страницу без штриха");
  await page.reload();
  await box();
  await tool("Рисовать пером");
  const initial = await box();
  const left = initial.x + initial.width * .28, top = initial.y + initial.height * .18;
  const right = initial.x + initial.width * .43, bottom = initial.y + initial.height * .30;
  await page.touchscreen.tap(left, top);
  assert.deepEqual(await annotations(), [], "Палец не рисует");
  await draw([left, top], [right, bottom]);
  await canvas.locator("g").waitFor();
  const [note] = await annotations();
  const start = note.position.ink.split(" ")[0].split(",").map(Number);
  assert.ok(Math.abs(start[0] - 2800) < 40 && Math.abs(start[1] - 1800) < 40, note.position.ink);
  assert.equal(note.position.page, 1);
  const invalid = await page.request.post(backend + routeBook + "/annotations", { headers: { "X-LibreShelf-Client": "web" }, data: {
    kind: "note", position: { ...note.position, ink: "0,0 10001,200" },
  } });
  assert.equal(invalid.status(), 400);
  await tool("Повернуть страницу");
  await tool("Увеличить");
  await canvas.locator("g").waitFor();
  const rotated = await box();
  const drawn = await canvas.locator("g polyline").first().evaluate(line => {
    const point = line.points.getItem(0).matrixTransform(line.getScreenCTM());
    return [point.x, point.y];
  });
  assert.ok(Math.abs((drawn[0] - rotated.x) / rotated.width - (1 - start[1] / 10000)) < .008);
  assert.ok(Math.abs((drawn[1] - rotated.y) / rotated.height - start[0] / 10000) < .008);
  await page.reload();
  await canvas.locator("g").waitFor();
  assert.equal(await canvas.locator("g polyline").first().getAttribute("points"), note.position.ink);
  await tool("Рисовать пером");
  const reopened = await box();
  await draw([reopened.x + reopened.width * .26, reopened.y + reopened.height * .37],
    [reopened.x + reopened.width * .45, reopened.y + reopened.height * .40]);
  await canvas.locator("g").nth(1).waitFor();
  await page.getByRole("button", { name: "Отменить штрих", exact: true }).click();
  await canvas.locator("g").nth(1).waitFor({ state: "detached" });
  assert.deepEqual((await annotations()).map(item => item.id), [note.id]);
  await page.getByRole("button", { name: "Стереть штрих", exact: true }).click();
  const erase = await canvas.locator("g polyline").first().evaluate(line => {
    const point = line.getPointAtLength(line.getTotalLength() / 2).matrixTransform(line.getScreenCTM());
    return [point.x, point.y];
  });
  await send("mousePressed", ...erase);
  await send("mouseReleased", ...erase);
  await canvas.locator("g").waitFor({ state: "detached" });
  assert.deepEqual(await annotations(), []);
  assert.deepEqual(await page.request.get(backend + routeBook + "/download").then(response => response.body()), originalPDF);
});

test("browser-pdf-region Комментарии к области сохраняют страницу и координаты", { timeout: 45000 }, async (t) => {
  const { page, restart, temp } = await openLibrary(t);
  const origin = new URL(page.url()).origin;
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  const ordinary = await findBook(page, "The Geometry of Quiet");
  await ordinary.press("Enter");
  const image = page.locator("#pdf-page-image");
  const tool = page.getByRole("button", { name: "Отметить область PDF", exact: true });
  const mark = page.locator(".pdf-region-mark");
  const dialog = page.getByRole("dialog");
  const expected = { x: .26, y: .29, width: .18, height: .19 };
  const near = (a, b) => assert.ok(Math.abs(a - b) < .008, `${a} != ${b}`);
  const measure = async (rotated = false, region = expected) => {
    await mark.waitFor();
    const [box, rect] = await Promise.all([image.boundingBox(), mark.boundingBox()]);
    near((rect.x - box.x) / box.width, rotated ? 1 - region.y - region.height : region.x);
    near((rect.y - box.y) / box.height, rotated ? region.x : region.y);
    near(rect.width / box.width, rotated ? region.height : region.width);
    near(rect.height / box.height, rotated ? region.width : region.height);
  };
  const save = async (title) => {
    await dialog.getByRole("textbox", { name: "Заголовок", exact: true }).fill(title);
    await dialog.getByRole("textbox", { name: "Заметка", exact: true }).fill("Комментарий к области");
    await dialog.getByRole("button", { name: "Сохранить", exact: true }).click();
  };
  const add = async (title, rotated = false) => {
    await tool.click();
    const surface = page.locator(".pdf-region-layer.selecting");
    await surface.waitFor();
    await image.scrollIntoViewIfNeeded();
    await page.waitForFunction(() => document.getElementById("pdf-page-image")?.naturalWidth > 0);
    const box = await image.boundingBox();
    const x = rotated ? 1 - expected.y - expected.height : expected.x;
    const y = rotated ? expected.x : expected.y;
    const w = rotated ? expected.height : expected.width;
    const h = rotated ? expected.width : expected.height;
    await page.mouse.move(box.x + x * box.width, box.y + y * box.height);
    await page.mouse.down();
    await page.mouse.move(box.x + (x + w) * box.width, box.y + (y + h) * box.height, { steps: 8 });
    await page.mouse.up();
    await save(title);
    await measure(rotated);
  };
  const importSecondPage = async (fixture, title) => {
    const chooser = page.waitForEvent("filechooser");
    await page.getByRole("button", { name: "Импортировать файлы", exact: true }).click();
    await (await chooser).setFiles(fixture);
    const imported = await findBook(page, title);
    const id = await imported.getAttribute("data-book");
    await page.goto(`${origin}/?book=${id}&page=2`);
    await page.locator('#pdf-page-image[alt="Страница 2"]').waitFor();
    return id;
  };
  await add("Текстовая страница");
  await page.getByRole("button", { name: "Текст", exact: true }).click();
  await page.locator("#book-frame").waitFor();
  await page.goto(origin + "/#notes");
  const areaInNotes = page.locator(".annotation").filter({ has: page.getByRole("heading", { name: "Текстовая страница", exact: true }) });
  await areaInNotes.getByRole("button", { name: "Стр. 1", exact: true }).click();
  await page.locator(".pdf-region-target").waitFor({ timeout: 5000 });
  await measure();
  await page.getByRole("button", { name: "Вернуться в библиотеку" }).click();
  const rotatedTitle = "Обрезанная и повёрнутая страница";
  const rotatedFile = join(temp, "rotated.pdf");
  await writeFile(rotatedFile, citationPDF(rotatedTitle, "Тест", "/CropBox [20 50 280 370] /Rotate 90"));
  await importSecondPage(rotatedFile, rotatedTitle);
  await page.waitForFunction(() => document.getElementById("pdf-page-image")?.naturalWidth > 0);
  await tool.press("Enter");
  const keyboardArea = page.getByRole("group", { name: "Область на странице 2", exact: true });
  await page.waitForFunction(() => document.activeElement?.classList.contains("pdf-region-layer"));
  await keyboardArea.press("ArrowRight");
  await keyboardArea.press("Shift+ArrowDown");
  await keyboardArea.press("Enter");
  await save("Область на странице с поворотом PDF");
  const keyboardRegion = { x: .4, y: .35, width: .3, height: .35 };
  await measure(false, keyboardRegion);
  near(await image.evaluate((el) => el.naturalWidth / el.naturalHeight), 320 / 260);
  await page.getByRole("button", { name: "Повернуть страницу", exact: true }).click();
  await measure(true, keyboardRegion);
  await page.getByRole("button", { name: "Вернуться в библиотеку" }).click();

  const fixture = fileURLToPath(new URL("../../tests/testdata/scanned-two-pages.pdf", import.meta.url));
  const id = await importSecondPage(fixture, "Scanned two pages");
  await page.getByRole("button", { name: "Повернуть страницу", exact: true }).click();
  await add("Область на скане", true);
  await page.getByRole("button", { name: "Увеличить", exact: true }).click();
  await measure(true);
  await page.setViewportSize({ width: 1350, height: 860 });
  await measure(true);

  await restart();
  await page.goto(new URL("#notes", page.url()).href);
  const card = page.locator(".annotation").filter({ has: page.getByRole("heading", { name: "Область на скане", exact: true }) });
  await card.getByRole("button", { name: "Стр. 2", exact: true }).click();
  await page.locator('#pdf-page-image[alt="Страница 2"]').waitFor();
  await measure();
  await page.goto(new URL("#notes", page.url()).href);
  await card.getByRole("button", { name: "Изменить запись", exact: true }).click();
  await dialog.getByRole("textbox", { name: "Заметка", exact: true }).fill("Уточнённый комментарий");
  await dialog.getByRole("button", { name: "Сохранить", exact: true }).click();
  await card.getByText("Уточнённый комментарий", { exact: true }).waitFor();
  const original = await page.request.get(new URL(`/api/v1/books/${id}/download`, page.url()).href);
  assert.deepEqual(await original.body(), await readFile(fixture));
  await card.getByRole("button", { name: "Удалить заметку", exact: true }).click();
  await dialog.getByRole("button", { name: "Удалить", exact: true }).click();
  await card.waitFor({ state: "detached" });
  await page.getByRole("navigation", { name: "Основные разделы" }).getByRole("button", { name: "Чтение", exact: true }).click();
  await page.locator('#pdf-page-image[alt="Страница 2"]').waitFor();
  assert.equal(await page.locator(".pdf-region-mark, .pdf-region-target").count(), 0);
});

test("browser-pdf-export Выбранные пометки скачиваются отдельной копией PDF", { timeout: 45000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  let downloads = 0;
  page.on("download", () => downloads++);
  const origin = new URL(page.url()).origin;
  const original = await readFile(new URL("../../tests/testdata/pdf-annotation-export.pdf", import.meta.url));
  const title = "Мой PDF";
  const path = join(temp, "annotation-export-mixed.pdf");
  await writeFile(path, original);
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Импортировать файлы", exact: true }).click();
  await (await chooser).setFiles(path);
  const book = await findBook(page, "annotation-export-mixed");
  const id = await book.getAttribute("data-book");
  const headers = { "X-LibreShelf-Client": "test" };
  const bookURL = `${origin}/api/v1/books/${id}`;
  const open = await page.request.post(bookURL + "/open", { headers });
  assert.ok(open.ok(), await open.text());
  const { content_id } = await open.json();
  const region = { x: .2, y: .26, width: .28, height: .29 };
  const selected = [
    { kind: "highlight", title: "Выбранная цитата", text: "Выбранная фраза — примечание", position: { content_id, chapter: 0, page: 1, quote: "Marked phrase" } },
    { kind: "note", title: "Выбранный скан", text: "Комментарий к скану ☀", position: { content_id, chapter: 1, page: 2, region } },
    { kind: "note", title: "Личная заметка", text: "Личная заметка", position: { content_id, chapter: 0, page: 1 } },
    { kind: "note", title: "Устаревшая отметка", text: "Страница изменилась", position: { content_id: "stale", chapter: 1, page: 2, region } },
  ];
  const renamed = await page.request.patch(bookURL + "/metadata", { headers, data: { title } });
  assert.ok(renamed.ok(), await renamed.text());
  for (const item of selected) {
    const response = await page.request.post(bookURL + "/annotations", { headers, data: item });
    assert.ok(response.ok(), await response.text());
  }
  await page.goto(`${origin}/?book=${id}`);
  const panel = page.locator(".reader-aside");
  await page.locator("#pdf-page-image").waitFor();
  if (!(await panel.isVisible())) {
    await page.getByRole("button", { name: "Закладки и заметки", exact: true }).click();
  }
  await panel.getByRole("button", { name: "Заметки", exact: true }).click();
  const action = panel.getByRole("button", { name: "Экспортировать PDF с пометками", exact: true });
  const viewport = page.viewportSize();
  for (const width of [1240, 320]) {
    await page.setViewportSize({ ...viewport, width });
    if (!(await panel.isVisible())) {
      await page.getByRole("button", { name: "Закладки и заметки", exact: true }).click();
    }
    await action.waitFor();
    assert.ok(await action.evaluate((button) => {
      const bounds = button.getBoundingClientRect();
      const icon = button.querySelector("svg").getBoundingClientRect();
      const range = document.createRange();
      range.selectNodeContents(button.querySelector("span"));
      return icon.width > 0 && [icon, ...range.getClientRects()].every(({ left, right }) =>
        left >= bounds.left && right <= bounds.right);
    }), `Значок и текст экспорта PDF помещаются в кнопку при ширине ${width}px`);
  }
  await page.setViewportSize(viewport);
  const dialog = page.getByRole("dialog", { name: "Экспорт PDF с пометками", exact: true });
  const submit = dialog.getByRole("button", { name: "Скачать PDF", exact: true });
  await action.click();
  await dialog.getByText("Пометки, уже встроенные в исходный PDF, сохранятся в копии.", { exact: true }).waitFor();
  await dialog.getByRole("checkbox", { name: /^Устаревшая отметка/ }).check();
  await submit.click();
  await dialog.getByText(/не привязана к текущей версии PDF/).waitFor();
  await dialog.getByRole("button", { name: "Отмена", exact: true }).click();

  const routePattern = "**/api/v1/reader/*/annotations/pdf";
  let finish;
  const pending = new Promise(resolve => { finish = resolve; });
  const intercept = async route => {
    await pending;
    await route.abort().catch(() => {});
  };
  await page.route(routePattern, intercept);
  await action.click();
  await dialog.getByRole("checkbox", { name: /^Выбранный скан/ }).check();
  const started = page.waitForRequest(request => request.url().endsWith("/annotations/pdf"));
  const cancelled = page.waitForEvent("requestfailed", { predicate: request => request.url().endsWith("/annotations/pdf") });
  await submit.click();
  await started;
  await dialog.getByRole("status").getByText("Подготавливаем копию PDF…").waitFor();
  await dialog.getByRole("button", { name: "Отмена", exact: true }).click();
  try {
    assert.match((await cancelled).failure().errorText, /abort|cancel/i);
  } finally {
    finish();
    await page.unroute(routePattern, intercept);
  }

  await action.click();
  for (const item of selected.slice(0, -1)) {
    await dialog.getByRole("checkbox", { name: new RegExp("^" + item.title) }).check();
  }
  const downloaded = page.waitForEvent("download");
  await submit.click();
  const copy = await downloaded;
  assert.equal(copy.suggestedFilename().normalize(), title + " - Foliowake.pdf");
  const data = await readFile(await copy.path());
  assert.ok(data.length > original.length);
  assert.deepEqual(data.subarray(0, original.length), original);
  const binary = data.subarray(original.length).toString("latin1");
  for (const subtype of ["Highlight", "Square", "Text"]) {
    assert.match(binary, new RegExp("/Subtype\\s*/" + subtype));
  }
  const source = await page.request.get(bookURL + "/download");
  assert.deepEqual(await source.body(), original);
  await dialog.waitFor({ state: "detached" });
  assert.equal(downloads, 1);

  const kk = await browser.newPage({ locale: "kk-KZ" });
  try {
    await kk.goto(`${origin}/?book=${id}`);
    await kk.locator("#pdf-page-image").waitFor();
    const kkPanel = kk.locator(".reader-aside");
    if (!(await kkPanel.isVisible())) await kk.getByRole("button", { name: "Бетбелгілер мен жазбалар", exact: true }).click();
    await kkPanel.getByRole("button", { name: "Жазбалар", exact: true }).click();
    await kkPanel.getByRole("button", { name: "Белгілері бар PDF файлын экспорттау", exact: true }).click();
    const kkExport = kk.getByRole("dialog", { name: "Белгілері бар PDF экспорты" });
    await kkExport.getByRole("group", { name: "Бөлек көшірмеге кіретін жазбалар мен белгіленген үзінділерді таңдаңыз" }).waitFor();
    await kkExport.getByRole("button", { name: "PDF жүктеп алу", exact: true }).waitFor();
  } finally {
    await kk.close();
  }
});

for (const [locale, demo, timeoutMessage, pageLabel] of [
  ["en-US", "Try demo library", "PDF processing timed out. Try again", "Page"],
  ["kk-KZ", "Үлгі жинақты көру", "PDF өңдеу уақыты аяқталды. Қайта көріңіз", "Бет"],
]) test(`browser-pdf-recovery ${locale} PDF search retries and localizes synthetic page labels`, { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { locale });
  await page.getByRole("button", { name: demo }).click();
  await page.locator(".book-card").filter({ hasText: "The Geometry of Quiet" }).press("Enter");
  const image = page.locator("#pdf-page-image");
  await image.waitFor();
  let fail = true;
  await page.route("**/api/v1/reader/*/search?*", async (route) => {
    if (fail) return route.fulfill({ status: 422, json: { code: "pdf_timeout", error: "Deadline: Истекло время обработки PDF" } });
    return route.continue();
  });
  const search = page.locator("#reader-search");
  await search.fill("independent");
  await page.getByText(timeoutMessage, { exact: true }).waitFor();
  fail = false;
  await search.fill("");
  await search.fill("independent");
  await page.locator(".reader-search-result").filter({ hasText: "independent" }).click();
  await page.locator(".pdf-word.pdf-search-hit").getByText("independent", { exact: true }).waitFor();
  assert.equal(await image.getAttribute("alt"), `${pageLabel} 2`);
  const chapterResponse = page.waitForResponse((res) => /\/reader\/[^/]+\/chapters\/1(?:\?|$)/.test(res.url()));
  await page.locator('.reader-toolbar [data-action="reader-mode"][data-mode="text"]').click();
  const chapter = await (await chapterResponse).json();
  assert.equal(chapter.id, "page-2");
  assert.equal(chapter.title, "Страница 2");
  const heading = page.locator(".reader-heading > small").filter({ hasText: new RegExp(`^${pageLabel} 2$`) });
  await heading.waitFor();
  assert.equal(await heading.textContent(), `${pageLabel} 2`);
});

test("browser-24 Поиск и выделение текста на PDF сохраняются на физической странице", { timeout: 45000 }, async (t) => {
  const { page, restart } = await openLibrary(t);
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  const book = await findBook(page, "The Geometry of Quiet");
  const id = await book.getAttribute("data-book");
  await book.press("Enter");
  await page.getByRole("img", { name: "Страница 1", exact: true }).first().waitFor();
  await page.getByRole("searchbox", { name: "Поиск в книге", exact: true }).fill("independent");
  await page.locator(".reader-search-result").filter({ hasText: "independent" }).click();

  const image = page.locator("#pdf-page-image");
  const hit = page.locator(".pdf-word.pdf-search-hit").getByText("independent", { exact: true });
  await hit.waitFor();
  assert.equal(await image.getAttribute("alt"), "Страница 2");
  const [sheet, word] = await Promise.all([image.boundingBox(), hit.boundingBox()]);
  assert.ok(word.x >= sheet.x && word.y >= sheet.y);
  assert.ok(word.x + word.width <= sheet.x + sheet.width && word.y + word.height <= sheet.y + sheet.height);
  await hit.dblclick();
  for (const color of ["жёлтым", "зелёным", "синим", "розовым"]) {
    await page.getByRole("button", { name: `Выделить ${color}`, exact: true }).waitFor();
  }
  await page.getByRole("button", { name: "Выделить жёлтым", exact: true }).click();
  const highlight = page.locator(".pdf-word.pdf-highlight-yellow").getByText("independent", { exact: true });
  await highlight.waitFor();
  const response = await page.request.get(new URL(`/api/v1/books/${encodeURIComponent(id)}/annotations`, page.url()).href);
  const { items } = await response.json();
  const annotation = items.find((item) => item.kind === "highlight");
  assert.equal(annotation.position.page, 2);
  assert.equal(annotation.position.quote, "independent");
  assert.ok(annotation.position.offset > 0);

  await restart();
  const link = new URL(page.url());
  link.searchParams.set("book", id);
  link.searchParams.set("page", "2");
  await page.goto(link.href);
  await highlight.waitFor();
  await page.getByRole("button", { name: "Повернуть страницу", exact: true }).click();
  await highlight.waitFor();
  const [rotatedSheet, rotatedWord] = await Promise.all([image.boundingBox(), highlight.boundingBox()]);
  assert.ok(rotatedWord.x >= rotatedSheet.x && rotatedWord.y >= rotatedSheet.y);
  assert.ok(rotatedWord.x + rotatedWord.width <= rotatedSheet.x + rotatedSheet.width);
});

test("browser-notes-kazakh Создание, правка и экспорт заметки на казахском", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t, { locale: "kk-KZ" });
  const origin = new URL(page.url()).origin;
  await page.goto(`${origin}/#notes`);
  await page.getByRole("heading", { name: "Маңызды ойларды сақтаңыз", exact: true }).waitFor();
  await page.getByRole("button", { name: "Кітап таңдау", exact: true }).click();
  await page.getByRole("button", { name: "Үлгі жинақты көру", exact: true }).click();

  const card = page.locator(".book-card").filter({ hasText: fixture }).first();
  await card.click({ button: "right" });
  await page.getByRole("menuitem", { name: "Жазба қосу", exact: true }).click();
  const create = page.getByRole("dialog", { name: "Ойыңызды жазып қойыңыз", exact: true });
  const original = "Түпнұсқа мәтін & <важная запись>";
  await create.getByRole("textbox", { name: "Жазба", exact: true }).fill(original);
  await create.getByRole("textbox", { name: "Тегтер", exact: true }).fill("Мұрағат");
  await create.getByRole("button", { name: "Сақтау", exact: true }).click();
  await create.waitFor({ state: "hidden" });

  await page.goto(`${origin}/#notes`);
  const note = page.locator(".annotation").filter({ hasText: original });
  await note.getByRole("heading", { name: "Жазба", exact: true }).waitFor();
  await page.getByRole("searchbox", { name: "Жазбалардан іздеу", exact: true }).fill("Түпнұсқа");
  await page.getByRole("combobox", { name: "Жазба түрі", exact: true }).selectOption("note");
  await page.getByRole("textbox", { name: "Тег бойынша сүзу", exact: true }).fill("Мұрағат");
  await note.getByRole("button", { name: "Жазбаны өңдеу", exact: true }).click();
  const editor = page.getByRole("dialog", { name: "Жазбаны өңдеу", exact: true });
  const text = editor.getByRole("textbox", { name: "Жазба", exact: true });
  assert.equal(await text.inputValue(), original);
  const updated = original + " — сақталды";
  await text.fill(updated);
  await editor.getByRole("button", { name: "Сақтау", exact: true }).click();
  await page.getByText("Жазба жаңартылды", { exact: true }).waitFor();
  await page.reload();
  await page.locator(".annotation").getByText(updated, { exact: true }).waitFor();

  const downloading = page.waitForEvent("download");
  await page.getByRole("button", { name: "JSON", exact: true }).click();
  const notes = JSON.parse(await readFile(await (await downloading).path(), "utf8"));
  assert.deepEqual(notes.map(({ text, tags }) => ({ text, tags })), [{ text: updated, tags: ["Мұрағат"] }]);

  await note.getByRole("button", { name: "Жазбаны жою", exact: true }).click();
  const remove = page.getByRole("dialog", { name: "Осы жазбаны жою керек пе?", exact: true });
  await remove.getByRole("button", { name: "Бас тарту", exact: true }).click();
  await note.getByText(updated, { exact: true }).waitFor();
  await note.getByRole("button", { name: "Тарау 1", exact: true }).click();
  await page.frameLocator("#book-frame").locator("[data-ls-block]").filter({ hasText: /\S/ }).first().evaluate((block) => {
    const range = block.ownerDocument.createRange();
    range.selectNodeContents(block);
    block.ownerDocument.defaultView.getSelection().addRange(range);
    block.dispatchEvent(new MouseEvent("mouseup", { bubbles: true }));
  });
  const selection = page.getByRole("toolbar", { name: "Белгіленген мәтін әрекеттері", exact: true });
  await selection.getByRole("button", { name: "Сары түспен белгілеу", exact: true }).waitFor();
  await selection.getByRole("button", { name: "Жазба", exact: true }).click();
  await create.getByRole("button", { name: "Бас тарту", exact: true }).click();
});

test("browser-notes-filtered-export Экспорт сохраняет подборку заметок из нескольких книг", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t);
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  const origin = new URL(page.url()).origin;
  await page.locator(".book-card").first().waitFor();
  const { items: books } = await (await page.request.get(`${origin}/api/v1/books?limit=2`)).json();
  const wanted = ["Маяк на берегу", "Маяк на карте"];
  for (const [book, kind, tag, body] of [
    [books[0], "note", "Экспедиция", wanted[0]],
    [books[1], "note", "Экспедиция", wanted[1]],
    [books[0], "bookmark", "Экспедиция", "Маяк в закладке"],
    [books[1], "note", "Личное", "Маяк в личных записях"],
    [books[1], "note", "Экспедиция", "Другой материал"],
  ]) {
    const response = await page.request.post(`${origin}/api/v1/books/${book.id}/annotations`, {
      headers: { "X-LibreShelf-Client": "test" },
      data: { kind, text: body, tags: [tag] },
    });
    assert.ok(response.ok(), await response.text());
  }
  await page.goto(`${origin}/#notes`);
  await page.getByText("Маяк в личных записях", { exact: true }).waitFor();
  await page.getByRole("searchbox", { name: "Поиск по заметкам" }).fill("МАЯК");
  await page.getByRole("combobox", { name: "Тип заметки" }).selectOption("note");
  await page.getByRole("textbox", { name: "Фильтр по тегу" }).fill("ЭКСПЕДИЦИЯ");
  const visible = page.locator(".annotation p");
  await page.waitForFunction(() => document.querySelectorAll(".annotation p").length === 2);
  assert.deepEqual((await visible.allTextContents()).sort(), wanted);

  const markdownDownload = page.waitForEvent("download");
  await page.getByRole("button", { name: "Экспорт Markdown" }).click();
  const markdown = await readFile(await (await markdownDownload).path(), "utf8");
  for (const item of wanted) assert.ok(markdown.includes(item));
  assert.doesNotMatch(markdown, /Маяк в закладке|Маяк в личных записях|Другой материал/);

  const jsonDownload = page.waitForEvent("download");
  await page.getByRole("button", { name: "JSON", exact: true }).click();
  const json = JSON.parse(await readFile(await (await jsonDownload).path(), "utf8"));
  assert.deepEqual(json.map((entry) => entry.text).sort(), wanted);
});

test("browser-12 Полнотекстовый поиск показывает покрытие и открывает фрагмент", { timeout: 45000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const title = "Поисковый образец";
  const file = join(temp, `${title}.txt`);
  await writeFile(file, `${title}\n\nНочью барсучий след остался у ручья.`);
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Импортировать файлы", exact: true }).click();
  await (await chooser).setFiles(file);
  await findBook(page, title);
  await page.getByRole("button", { name: "Поиск по текстам", exact: true }).click();
  await page.getByRole("combobox", { name: "Источник", exact: true }).selectOption({ index: 1 });
  await page.getByText(/Обработано 0 из 1/).waitFor();
  await page.getByRole("button", { name: "Индексировать тексты", exact: true }).click();
  await page.getByText(/Обработано 1 из 1/).waitFor();
  const search = page.getByRole("searchbox", { name: "Текст всех книг" });
  await search.fill("барсучий");
  await search.press("Enter");
  await page.getByText(/Ночью барсучий след/).waitFor();
  await page.getByRole("button", { name: title, exact: true }).click();
  assert.match(await (await readText(page)).innerText(), /барсучий след/);
});

test("browser-14 Имя автора и серия сохраняют точную выдачу и порядок", { timeout: 45000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const files = [];
  for (const [title, surname, sequence] of [["Том первый", "Борева", 1], ["Том второй", "Борева", 2], ["Другой цикл", "Борисова", 1]]) {
    const file = join(temp, `${title}.fb2`);
    await writeFile(file, `<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0"><description><title-info><author><first-name>Мира</first-name><last-name>${surname}</last-name></author><book-title>${title}</book-title><lang>ru</lang><sequence name="Дальний свет" number="${sequence}"/></title-info></description><body><section><title><p>${title}</p></title><p>Текст проверочной книги.</p></section></body></FictionBook>`);
    files.push(file);
  }
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Импортировать файлы", exact: true }).click();
  await (await chooser).setFiles(files);
  for (const title of ["Том первый", "Том второй", "Другой цикл"]) {
    await (await findBook(page, title)).press("Enter");
    await readText(page);
    await page.getByRole("button", { name: "Вернуться в библиотеку", exact: true }).click();
  }
  await catalogSearch(page).clear();
  await page.locator(".book-card").nth(2).waitFor();
  const directory = page.getByRole("button", { name: "Авторы и серии", exact: true });
  await drawerToggle(page).click();
  await directory.click();
  await page.getByRole("button", { name: "Мира Борева", exact: true }).click();
  await page.locator(".book-card").getByText("Том первый", { exact: true }).waitFor();
  assert.equal(await page.locator(".book-card").count(), 2);
  await drawerToggle(page).click();
  await directory.click();
  await page.getByRole("button", { name: "Серии", exact: true }).click();
  await page.locator(".directory-row").filter({ hasText: "Мира Борева" }).getByRole("button", { name: "Дальний свет", exact: true }).click();
  await page.getByRole("heading", { name: "Дальний свет", exact: true }).waitFor();
  await page.getByRole("button", { name: "Открыть в библиотеке", exact: true }).click();
  const cards = page.locator(".book-card .book-title");
  await cards.first().waitFor();
  assert.deepEqual(await cards.allTextContents(), ["Том первый", "Том второй"]);
  await (await findBook(page, "Том второй")).click();
  await page.getByRole("button", { name: "Все книги серии", exact: true }).click();
  await cards.getByText("Том первый", { exact: true }).waitFor();
  assert.equal(await catalogSearch(page).inputValue(), "");
  assert.deepEqual(await cards.allTextContents(), ["Том первый", "Том второй"]);
  await cards.first().click();
  await page.getByRole("button", { name: "Следующая книга серии", exact: true }).click();
  await page.locator(".reader-heading strong").getByText("Том второй", { exact: true }).waitFor();
  await readText(page);
});

test("browser-series-order Рекомендация открывает всю серию, исправление номера обновляет порядок", { timeout: 45000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const series = "Янтарный архипелаг";
  const readings = [
    ["Моя прочитанная книга", "Север", 0],
    ["Второй остров", "Запад", 2],
    ["Первый остров", "Восток", 1],
    ["Последний остров", "Запад", 0],
  ];
  const files = [];
  for (const [title, author, number] of readings) {
    const file = join(temp, `${title}.fb2`);
    const sequence = author !== "Север" ? `<sequence name="${series}" number="${number}"/>` : "";
    await writeFile(file, `<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0"><description><title-info><genre>sf_fantasy</genre><author><last-name>${author}</last-name></author><book-title>${title}</book-title><lang>ru</lang>${sequence}</title-info></description><body><section><p>Проверочный текст ${title}.</p></section></body></FictionBook>`);
    files.push(file);
  }
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Импортировать файлы", exact: true }).click();
  await (await chooser).setFiles(files);
  await (await findBook(page, readings[0][0])).press("Enter");
  await readText(page);
  await page.getByRole("button", { name: "Вернуться в библиотеку", exact: true }).click();
  await catalogSearch(page).clear();
  const recommendations = page.locator('[data-discovery-lane="series"]');
  await recommendations.getByText(/По жанрам книг, которые вы читаете/).waitFor();
  await recommendations.getByRole("button", { name: new RegExp(series) }).click();
  await page.waitForURL(/#series-order\?/);
  await page.getByRole("heading", { name: series, exact: true }).waitFor();
  const rows = page.locator(".series-order-book");
  await rows.nth(2).getByText("Номер не указан", { exact: true }).waitFor();
  assert.deepEqual(await rows.locator("h3").allTextContents(), ["Первый остров", "Второй остров", "Последний остров"]);
  await page.locator(".series-order-start").getByText("Первый остров", { exact: true }).waitFor();
  await page.reload();
  await rows.nth(2).getByRole("button", { name: "Изменить сведения о томе", exact: true }).click();
  const details = page.getByRole("dialog", { name: "Сведения о книге" });
  await details.getByRole("spinbutton", { name: "Номер в серии", exact: true }).fill("3");
  const changed = page.waitForRequest((request) => request.method() === "PATCH" && request.url().endsWith("/metadata"));
  await details.getByRole("button", { name: "Сохранить", exact: true }).click();
  const payload = (await changed).postDataJSON();
  assert.equal(payload.series_index, 3);
  assert.equal(Object.hasOwn(payload, "series_number"), false);
  assert.equal(Object.hasOwn(payload, "series_volume"), false);
  await rows.nth(2).getByText("Том 3", { exact: true }).waitFor();
});

test("browser-comic-preview Проверка источника, исправление выпуска и поиск по варианту серии", { timeout: 30000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const root = join(temp, "Тихий порт");
  const names = ["Тихий порт 02-03.cbz", "Тихий порт #04 и #05.cbz"];
  const seventh = "Тихий порт #7";
  const legacy = "Injustice - Year Three 002";
  await mkdir(root);
  await runCLI("python3", ["-c", `import base64, sys, zipfile
for filename in sys.argv[1:]:
    with zipfile.ZipFile(filename, "w") as archive:
        archive.writestr("1.png", base64.b64decode("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+X2KsAAAAASUVORK5CYII="))
`, ...[...names, seventh + ".cbz", legacy + ".cbr"].map((name) => join(root, name))]);
  const origin = new URL(page.url()).origin;
  const catalog = async () => (await (await page.request.get(origin + "/api/v1/books")).json()).items;
  await page.getByRole("button", { name: "Подключить коллекцию", exact: true }).click();
  const dialog = page.getByRole("dialog");
  const check = dialog.getByRole("button", { name: "Проверить источник", exact: true });
  await dialog.locator('[name="name"]').fill("Мои комиксы");
  await dialog.locator('[name="path"]').fill(root);
  await check.click();
  await dialog.getByRole("heading", { name: "Неоднозначные имена комиксов", exact: true }).waitFor();
  const range = dialog.getByRole("listitem").filter({ hasText: names[0] });
  const multiple = dialog.getByRole("listitem").filter({ hasText: names[1] });
  await range.getByText("Диапазон выпусков", { exact: true }).waitFor();
  await multiple.getByText("Несколько номеров выпуска", { exact: true }).waitFor();
  assert.equal(await dialog.getByRole("button", { name: "Уточнить сведения", exact: true }).count(), 0);
  await multiple.getByRole("button", { name: "Пропустить", exact: true }).click();
  await multiple.waitFor({ state: "detached" });
  assert.equal((await catalog()).length, 0);
  await dialog.getByRole("button", { name: "Подключить", exact: true }).click();
  const bookID = await (await findBook(page, names[0].slice(0, -4))).getAttribute("data-book");
  const oldComic = (await catalog()).find((item) => item.metadata.title === legacy);
  assert.ok(oldComic);
  assert.equal(oldComic.metadata.series_number, undefined);
  await page.goto(origin + "/#sources");
  const openSource = async () => {
    await page.locator(".source-card").filter({ hasText: "Мои комиксы" }).getByRole("button", { name: "Действия с источником", exact: true }).click();
    await page.getByRole("menuitem", { name: "Изменить источник" }).click();
  };
  await openSource();
  await dialog.locator('[name="name"]').fill("Несохранённое имя");
  await check.click();
  await dialog.getByText("Сохраните настройки источника перед правкой выпуска.", { exact: true }).waitFor();
  assert.equal(await range.getByRole("button", { name: "Уточнить сведения", exact: true }).count(), 0);
  await dialog.locator('[name="name"]').fill("Мои комиксы");
  await check.click();
  const edit = range.getByRole("button", { name: "Уточнить сведения", exact: true });
  const details = `${origin}/api/v1/books/${bookID}`;
  async function changeDuringLookup(change) {
    const requested = Promise.withResolvers(), release = Promise.withResolvers();
    await page.route(details, async (route) => {
      requested.resolve();
      await release.promise;
      await route.continue();
    }, { times: 1 });
    const response = page.waitForResponse(details);
    try {
      await edit.click();
      await requested.promise;
      await change();
    } finally {
      release.resolve();
    }
    await (await response).finished();
    await page.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    assert.equal(await dialog.getByRole("heading").first().textContent(), "Изменить источник");
  }
  await changeDuringLookup(() => dialog.locator('[name="name"]').fill("Новый черновик источника"));
  assert.equal(await dialog.locator('[name="name"]').inputValue(), "Новый черновик источника");
  await dialog.locator('[name="name"]').fill("Мои комиксы");
  await check.click();
  await changeDuringLookup(async () => {
    await dialog.getByRole("button", { name: "Отмена", exact: true }).click();
    await openSource();
    await dialog.locator('[name="name"]').fill("Черновик в новом окне");
  });
  assert.equal(await dialog.locator('[name="name"]').inputValue(), "Черновик в новом окне");
  await dialog.locator('[name="name"]').fill("Мои комиксы");
  await check.click();
  await edit.click();
  const editor = page.getByRole("dialog", { name: "Сведения о книге", exact: true });
  await editor.getByRole("textbox", { name: "Серия", exact: true }).fill("Тихий порт");
  await editor.getByRole("spinbutton", { name: "Том", exact: true }).fill("1");
  await editor.getByRole("textbox", { name: "Выпуск", exact: true }).fill("02");
  await editor.getByRole("button", { name: "Сохранить", exact: true }).click();
  await page.getByText("Сведения обновлены", { exact: true }).waitFor();
  const [unreviewed, corrected] = await Promise.all(names.slice().reverse().map(async (name) => {
    const found = (await catalog()).find((item) => item.metadata.title === name.slice(0, -4));
    assert.ok(found, name);
    return found;
  }));
  assert.equal(unreviewed.metadata.series_number, undefined);
  assert.equal(corrected.metadata.series_number, "02");
  assert.equal(corrected.metadata.series_volume, "1");
  assert.equal(corrected.metadata_state, "manual");

  await openSource();
  const aliases = dialog.getByRole("textbox", { name: /Варианты названий серий комиксов/ });
  const variant = "Quiet Harbor Vol 2";
  const rule = variant + " => Тихий порт";
  await aliases.fill(rule);
  await dialog.getByRole("button", { name: "Сохранить", exact: true }).click();
  await page.getByText("Источник сохранён", { exact: true }).waitFor();
  await dialog.waitFor({ state: "hidden" });
  await openSource();
  assert.equal(await aliases.inputValue(), rule);
  await dialog.getByRole("button", { name: "Отмена", exact: true }).click();
  await page.getByRole("navigation", { name: "Основные разделы" }).getByRole("button", { name: "Библиотека", exact: true }).click();

  async function searchAlias(query) {
    const searched = page.waitForResponse((response) => {
      const url = new URL(response.url());
      return url.pathname === "/api/v1/books" && url.searchParams.get("q") === query;
    });
    await catalogSearch(page).fill(query);
    return (await searched).json();
  }
  const matches = await searchAlias(variant);
  assert.equal(matches.total, 2);
  const anotherIssue = page.locator(".book-card").getByText(seventh, { exact: true });
  await anotherIssue.waitFor();
  await page.locator(".comic-search-group").getByRole("button", { name: "Тихий порт · Том 1", exact: true }).waitFor();
  const exact = await searchAlias(variant + " #2");
  assert.equal(exact.total, 1);
  assert.equal(exact.items[0].id, bookID);
  assert.equal(exact.items[0].metadata.series, "Тихий порт");
  assert.equal(exact.items[0].metadata.series_number, "02");
  await page.locator(".book-card").getByText(corrected.metadata.title, { exact: true }).waitFor();
  await anotherIssue.waitFor({ state: "detached" });
  assert.equal(await page.locator(".comic-search-group").count(), 0);

  await page.route("**/api/v1/settings", async (route) => {
    const response = await route.fetch();
    return route.fulfill({ response, headers: { ...response.headers(), "X-LibreShelf-Access": "reader" } });
  });
  await page.goto(origin + "/#sources");
  await page.reload();
  const card = page.locator(".source-card").filter({ hasText: "Мои комиксы" });
  const protectedEditor = card.getByRole("button", { name: "Варианты названий серий комиксов", exact: true });
  await protectedEditor.click();
  assert.equal(await card.getByRole("button", { name: "Действия с источником", exact: true }).count(), 0);
  assert.equal(await aliases.inputValue(), rule);
  const newRule = "Quiet Inlet => Тихий порт\nInjustice - Year Three => Injustice - Year Three";
  await aliases.fill(newRule);
  const apply = dialog.getByRole("button", { name: "Обновить по именам файлов", exact: true });
  await apply.click();
  await page.getByText("Сохраните варианты серий перед обновлением.", { exact: true }).waitFor();
  await dialog.getByRole("button", { name: "Сохранить", exact: true }).click();
  await page.getByText("Варианты серий сохранены", { exact: true }).waitFor();
  await dialog.waitFor({ state: "hidden" });
  await protectedEditor.click();
  assert.equal(await aliases.inputValue(), newRule);
  const rescan = page.waitForResponse((response) => new URL(response.url()).pathname.endsWith("/comic-aliases/scan"));
  await apply.click();
  const repair = await rescan;
  assert.ok(repair.ok());
  await dialog.waitFor({ state: "hidden" });
  const { id: repairID } = await repair.json();
  await page.waitForFunction(async (id) => {
    const response = await fetch("/api/v1/jobs");
    return (await response.json()).items.some((job) => job.id === id && job.state === "completed");
  }, repairID);
  await page.getByRole("navigation", { name: "Основные разделы" }).getByRole("button", { name: "Библиотека", exact: true }).click();
  const repaired = await searchAlias("Injustice Year Three #2");
  assert.equal(repaired.total, 1);
  assert.equal(repaired.items[0].id, oldComic.id);
  assert.equal(repaired.items[0].metadata.series_number, "002");
  await page.locator(".book-card").getByText(legacy, { exact: true }).waitFor();
  await page.goto(origin + "/#sources");

  await page.route("**/api/v1/sources", async (route) => {
    const response = await route.fetch();
    const payload = await response.json();
    for (const source of payload.items) delete source.comic_alias_access;
    return route.fulfill({ response, json: payload });
  });
  await page.reload();
  await card.waitFor();
  assert.equal(await protectedEditor.count(), 0);
});

test("browser-15 Предпросмотр перепривязки сохраняет книгу и закладку", { timeout: 45000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const previous = join(temp, "первая папка");
  const moved = join(temp, "новая папка");
  const title = "Книжный переезд";
  await mkdir(previous);
  await writeFile(join(previous, `${title}.txt`), `${title}\n\nОригинал остаётся доступен по новому пути.`);
  await page.getByRole("button", { name: "Подключить коллекцию", exact: true }).click();
  const dialog = page.getByRole("dialog");
  const inpx = dialog.getByRole("checkbox", { name: "Обновлять индексы INPX автоматически", exact: true });
  await inpx.waitFor({ state: "hidden" });
  await dialog.locator('[name="kind"]').selectOption("files");
  await inpx.waitFor();
  assert.equal(await inpx.isChecked(), false);
  await dialog.locator('[name="kind"]').selectOption("auto");
  await inpx.waitFor({ state: "hidden" });
  await dialog.locator('[name="name"]').fill("Мои книги");
  await dialog.locator('[name="path"]').fill(previous);
  await dialog.getByRole("button", { name: "Проверить источник", exact: true }).click();
  await dialog.getByText(/Источник проверен/).waitFor();
  await dialog.getByRole("button", { name: "Подключить", exact: true }).click();
  const book = await findBook(page, title);
  const id = await book.getAttribute("data-book");
  await book.press("Enter");
  await readText(page);
  await page.getByRole("button", { name: "Поставить закладку", exact: true }).click();
  await page.locator(".reader-aside .annotation").waitFor();
  await page.getByRole("button", { name: "Вернуться в библиотеку", exact: true }).click();
  await rename(previous, moved);
  await drawerToggle(page).click();
  await page.getByRole("button", { name: "Управление источниками", exact: true }).click();
  await page.locator(".source-card").filter({ has: page.getByRole("heading", { name: "Мои книги", exact: true }) })
    .getByRole("button", { name: "Действия с источником", exact: true }).click();
  await page.getByRole("menuitem", { name: "Изменить источник" }).click();
  await dialog.locator('[name="path"]').fill(moved);
  await inpx.check();
  await dialog.getByRole("button", { name: "Проверить источник", exact: true }).click();
  await dialog.getByText(/Совпало 1 из 1/).waitFor();
  await dialog.getByRole("button", { name: "Сохранить", exact: true }).click();
  const movedCard = page.locator(".source-card").filter({ hasText: moved });
  await movedCard.waitFor();
  await movedCard.getByRole("button", { name: "Действия с источником", exact: true }).click();
  await page.getByRole("menuitem", { name: "Изменить источник" }).click();
  assert.equal(await inpx.isChecked(), true);
  await inpx.uncheck();
  await dialog.getByRole("button", { name: "Сохранить", exact: true }).click();
  await dialog.waitFor({ state: "hidden" });
  await movedCard.getByRole("button", { name: "Действия с источником", exact: true }).click();
  await page.getByRole("menuitem", { name: "Изменить источник" }).click();
  assert.equal(await inpx.isChecked(), false);
  await page.keyboard.press("Escape");
  await page.waitForFunction(async ({ id, moved }) => {
    const record = await (await fetch(`/api/v1/books/${id}`)).json();
    return record.id === id && record.location?.path.startsWith(moved);
  }, { id, moved });
  await page.getByRole("navigation", { name: "Основные разделы" }).getByRole("button", { name: "Библиотека", exact: true }).click();
  await (await findBook(page, title)).press("Enter");
  await readText(page);
  await page.locator(".reader-aside .annotation").waitFor();
});

test("browser-inpx-folder-books Подпапки являются отдельными областями поиска", { timeout: 35000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const root = join(temp, "Коллекции");
  const id = "folder-books";
  const titles = { "Север": "Сигнал северного маяка", "Юг": "Сигнал южного маяка" };
  for (const [folder, title] of Object.entries(titles)) {
    const path = join(root, folder);
    await mkdir(path, { recursive: true });
    await writeFile(join(path, title + ".txt"), title);
  }
  const api = new URL("/api/v1/", page.url()).href;
  const headers = { "X-LibreShelf-Client": "test" };
  const saveFolders = async (inpx_folders) => {
    const saved = await page.request.put(api + "sources/" + id + "/inpx", { headers, data: { maintain_inpx: false, inpx_folders } });
    assert.ok(saved.ok(), await saved.text());
  };
  const source = await page.request.post(api + "sources", { headers,
    data: { id, kind: "files", name: "Архив", path: root, enabled: true, recursive: true } });
  assert.ok(source.ok(), await source.text());
  const scan = await page.request.post(api + "sources/" + id + "/scan", { headers, data: {} });
  assert.ok(scan.ok(), await scan.text());
  await saveFolders(Object.keys(titles));
  await page.reload();
  const books = page.locator(".book-card");
  const north = books.filter({ hasText: titles.Север }), south = books.filter({ hasText: titles.Юг });
  await north.first().waitFor();
  await south.first().waitFor();
  await drawerToggle(page).click();
  await page.locator(".sidebar").getByRole("button", { name: "Север", exact: true }).click();
  await south.waitFor({ state: "detached" });
  await north.waitFor();
  const q = catalogSearch(page);
  const searched = page.waitForResponse((response) => {
    const url = new URL(response.url());
    return url.pathname === "/api/v1/books" && url.searchParams.get("q") === "Сигнал" && url.searchParams.has("folder_id");
  });
  await q.fill("Сигнал");
  const filtered = await (await searched).json();
  assert.deepEqual(filtered.items.map((book) => book.metadata.title), [titles.Север]);
  await page.getByRole("button", { name: "Все фильтры", exact: true }).click();
  const filters = page.getByRole("dialog", { name: "Найдите именно свою книгу" });
  await filters.getByRole("combobox", { name: "Источник", exact: true }).selectOption({ label: "Архив / Юг" });
  await filters.getByRole("button", { name: "Применить фильтры" }).click();
  await south.waitFor();
  assert.equal(await north.count(), 0);
  await page.locator('.chip[data-key="source_id"]').click();
  await north.waitFor();
  await south.waitFor();
  assert.equal(await page.locator('.chip[data-key="folder_id"]').count(), 0);

  await drawerToggle(page).click();
  await page.locator(".sidebar").getByRole("button", { name: "Север", exact: true }).click();
  await south.waitFor({ state: "detached" });
  const refresh = async () => {
    const response = page.waitForResponse((result) => {
      const url = new URL(result.url());
      return url.pathname === "/api/v1/books" && url.searchParams.get("source_id") === id && url.searchParams.has("folder_id");
    });
    const [result] = await Promise.all([response, page.getByRole("button", { name: "Обновить каталог", exact: true }).click()]);
    return result;
  };
  await saveFolders(["Север"]);
  const retained = await refresh();
  assert.equal(retained.status(), 200);
  assert.deepEqual((await retained.json()).items.map((book) => book.metadata.title), [titles.Север]);
  await north.waitFor();

  const unavailable = page.getByText("Папка больше недоступна. Снимите фильтр или выберите другую папку.", { exact: true });
  await saveFolders(["Юг"]);
  assert.equal((await refresh()).status(), 404);
  await unavailable.waitFor({ timeout: 3500 });
  assert.equal(await books.count(), 0);
  assert.equal(await page.locator('.chip[data-key="folder_id"]').count(), 1);
  await page.locator('.chip[data-key="source_id"]').click();
  await north.waitFor();
  await south.waitFor();

  await drawerToggle(page).click();
  await page.locator(".sidebar").getByRole("button", { name: "Юг", exact: true }).click();
  await north.waitFor({ state: "detached" });
  await south.waitFor();
  await drawerToggle(page).click();
  await page.getByRole("button", { name: "Управление источниками", exact: true }).click();
  await page.locator(".source-card").filter({ hasText: "Архив" })
    .getByRole("button", { name: "Действия с источником", exact: true }).click();
  await page.getByRole("menuitem", { name: "Индексы INPX", exact: true }).click();
  const indexes = page.getByRole("dialog", { name: "Индексы INPX", exact: true });
  await indexes.locator('textarea[name="inpx_folders"]').fill("Север");
  await indexes.getByRole("button", { name: "Сохранить папки", exact: true }).click();
  await indexes.getByRole("group", { name: "Север", exact: true }).waitFor();
  await page.keyboard.press("Escape");
  await page.getByRole("navigation", { name: "Основные разделы" }).getByRole("button", { name: "Библиотека", exact: true }).click();
  await unavailable.waitFor({ timeout: 3500 });
  assert.equal(await books.count(), 0);
});

test("browser-inpx-owner Владелец включает, исправляет и скачивает INPX", { timeout: 60000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  // Manual folder extraction must start before automatic cover extraction enriches the fixtures.
  const settingsURL = new URL("/api/v1/settings", page.url()).href;
  const settings = await (await page.request.get(settingsURL)).json();
  settings.indexing.extract_visible_covers = false;
  assert.ok((await page.request.put(settingsURL, { data: settings, headers: { "X-LibreShelf-Client": "web" } })).ok());
  const folder = join(temp, "Папка INPX");
  await mkdir(folder);
  await writeFile(join(folder, "Книга.txt"), "Текст книги для индекса.");
  const separateFolders = ["Bubble", " Star Wars & Comics/Canon"];
  const issues = ["Звёздный маяк #001.cbz", "Лунные карты #002.cbz"];
  for (const subfolder of separateFolders) await mkdir(join(folder, subfolder), { recursive: true });
  await runCLI("python3", ["-c", `import base64, sys, zipfile
for filename in sys.argv[1:]:
    with zipfile.ZipFile(filename, "w") as archive:
        archive.writestr("1.png", base64.b64decode("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+XQ4cAAAAASUVORK5CYII="))
        archive.writestr("ComicInfo.xml", "<ComicInfo><Title>Встроенный выпуск</Title><Series>Обсерватория</Series><Number>27</Number></ComicInfo>")`,
    ...separateFolders.map((name, i) => join(folder, name, issues[i]))]);
  const response = await page.request.post(new URL("/api/v1/sources", page.url()).href, {
    headers: { "X-LibreShelf-Client": "test" },
    data: { id: "folder-inpx", kind: "files", name: "INPX источник", path: folder, enabled: true },
  });
  assert.ok(response.ok());
  const scan = await page.request.post(new URL("/api/v1/sources/folder-inpx/scan", page.url()).href, {
    headers: { "X-LibreShelf-Client": "test" },
    data: {},
  });
  assert.ok(scan.ok());
  const statusURL = new URL("/api/v1/sources/folder-inpx/inpx", page.url()).href;
  async function waitForIndexes(state, expectedFolders = []) {
    // Фоновая публикация ждёт до 8 секунд после действий в библиотеке и проверяет каталог каждые 3 секунды.
    const deadline = Date.now() + 15000;
    let status;
    while (Date.now() < deadline) {
      const response = await page.request.get(statusURL);
      assert.ok(response.ok());
      status = await response.json();
      const { items, folders } = status;
      const isCurrent = (entries) => entries.length === 2 && entries.every((index) => index.state === state);
      if (isCurrent(items) && folders.length === expectedFolders.length &&
          folders.every((entry) => expectedFolders.includes(entry.path) && isCurrent(entry.items))) return folders;
      await delay(100);
    }
    assert.fail(`Индексы не перешли в состояние ${state}: ${JSON.stringify(status)}`);
  }
  await waitForIndexes("disabled");
  await drawerToggle(page).click();
  await page.getByRole("button", { name: "Управление источниками", exact: true }).click();
  await page.locator(".source-card").filter({ hasText: "INPX источник" })
    .getByRole("button", { name: "Действия с источником", exact: true }).click();
  await page.getByRole("menuitem", { name: "Индексы INPX", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Индексы INPX", exact: true });
  const enable = dialog.getByRole("button", { name: "Включить автообновление", exact: true });
  const disable = dialog.getByRole("button", { name: "Выключить автообновление", exact: true });
  await enable.waitFor();

  let metadataEdit = true;
  await page.route("**/api/v1/settings", async (route) => {
    const response = await route.fetch();
    const headers = { ...response.headers(), "x-libreshelf-access": "reader" };
    if (metadataEdit) headers["x-libreshelf-metadata-edit"] = "1";
    return route.fulfill({ response, headers });
  });
  await page.reload();
  const card = page.locator(".source-card").filter({ hasText: "INPX источник" });
  const protectedINPX = card.getByRole("button", { name: "Индексы INPX", exact: true });
  await protectedINPX.waitFor();
  assert.equal(await card.getByRole("button", { name: "Действия с источником", exact: true }).count(), 0);
  assert.equal(await card.getByRole("button", { name: "Обновить", exact: true }).count(), 0);
  assert.equal(await page.getByRole("button", { name: "Добавить источник", exact: true }).count(), 0);
  await protectedINPX.click();
  await enable.click();
  await disable.waitFor();
  await waitForIndexes("ready");

  await dialog.getByText("Отдельные индексы для папок", { exact: true }).click();
  const foldersField = dialog.locator('textarea[name="inpx_folders"]');
  const saveFolders = dialog.getByRole("button", { name: "Сохранить папки", exact: true });
  await foldersField.fill("../другая папка");
  await saveFolders.click();
  await dialog.locator("#modal-error").waitFor({ state: "visible" });
  assert.equal(await foldersField.inputValue(), "../другая папка");
  await foldersField.fill(separateFolders.join("\n"));
  await saveFolders.click();
  const group = dialog.getByRole("group", { name: separateFolders[1], exact: true });
  await group.waitFor();
  const extract = group.getByRole("button", { name: "Извлечь встроенные сведения", exact: true });
  await group.getByText("Папка доступна", { exact: true }).waitFor();
  await group.getByText("В каталоге · 1", { exact: true }).waitFor();
  await group.getByText("К извлечению · 1", { exact: true }).waitFor();
  const publications = await waitForIndexes("ready", separateFolders);
  const destination = publications.find((publication) => publication.path === separateFolders[1]);
  // Маленькая задача может завершиться до первого ответа диалога, поэтому показываем её активной один раз.
  await page.route("**/api/v1/sources/folder-inpx/inpx?counts=all", async (route) => {
    const response = await route.fetch();
    const view = await response.json();
    const selected = view.folders.find((entry) => entry.id === destination.id);
    selected.metadata_job.state = "running";
    selected.catalog.needs_metadata = 1;
    await route.fulfill({ response, json: view });
  }, { times: 1 });
  const refreshed = page.waitForResponse((response) => response.url() === statusURL + "?counts=" + destination.id);
  const jobDraft = separateFolders.join("\n") + "\nНе сохранено";
  await foldersField.fill(jobDraft);
  await extract.click();
  await refreshed;
  await group.locator(".job").getByText("Готово", { exact: true }).waitFor();
  await group.getByText("К извлечению · 0", { exact: true }).waitFor();
  assert.equal(await extract.isDisabled(), true);
  assert.equal(await foldersField.inputValue(), jobDraft);
  await foldersField.fill(separateFolders.join("\n"));
  assert.equal(await group.locator(".job").getByText("1 / 1", { exact: true }).count(), 1);
  const untouchedFolder = dialog.getByRole("group", { name: separateFolders[0], exact: true });
  assert.equal(await untouchedFolder.locator(".job").count(), 0);
  await untouchedFolder.getByText("К извлечению · 1", { exact: true }).waitFor();
  await waitForIndexes("ready", separateFolders);
  await disable.click();
  await enable.waitFor();
  assert.equal(await foldersField.inputValue(), separateFolders.join("\n"));
  await group.getByText("Готов", { exact: true }).first().waitFor();
  const [folderDownload] = await Promise.all([
    page.waitForEvent("download"),
    group.getByRole("button", { name: "Скачать индекс комиксов · " + separateFolders[1], exact: true }).click(),
  ]);
  assert.equal(new URL(folderDownload.url()).searchParams.get("folder"), destination.id);
  const branchIndex = join(temp, "subfolder-comics.inpx"), branchCatalog = join(temp, "subfolder-roundtrip");
  await writeFile(branchIndex, await readFile(await folderDownload.path()));
  await runCLI(binary, ["import", "--data", branchCatalog, "--kind", "inpx", "--path", branchIndex, "--archive-root", join(folder, separateFolders[1])]);
  const branchRows = JSON.parse((await runCLI(binary, ["list", "--data", branchCatalog])).stdout).items;
  assert.equal(branchRows.length, 1);
  assert.equal(branchRows[0].location.path, join(folder, separateFolders[1], issues[1]));
  assert.equal(branchRows[0].metadata.title, "Встроенный выпуск");
  assert.equal(branchRows[0].metadata.series_number, "27");

  await page.evaluate(() => {
    const layer = document.getElementById("layer");
    const previous = layer.querySelector("textarea");
    // Выбираем текст сразу после появления новой формы, до следующего кадра.
    const observer = new MutationObserver(() => {
      const field = layer.querySelector("textarea");
      if (!field || field === previous) return;
      observer.disconnect();
      field.focus();
      field.select();
    });
    observer.observe(layer, { childList: true });
  });
  await enable.click();
  await disable.waitFor();
  await page.evaluate(() => new Promise((resolve) => requestAnimationFrame(resolve)));
  await page.keyboard.press("Delete");
  assert.equal(await foldersField.inputValue(), "");
  await saveFolders.click();
  await group.waitFor({ state: "detached" });
  await waitForIndexes("ready");

  await page.keyboard.press("Escape");
  await card.getByRole("button", { name: "Показать книги", exact: true }).click();
  await (await findBook(page, "Книга")).click();
  const inspector = page.locator(".inspector");
  await inspector.getByRole("button", { name: "Изменить сведения", exact: true }).click();
  const details = page.getByRole("dialog", { name: "Сведения о книге", exact: true });
  assert.equal(await details.getByRole("button", { name: "Найти обложку и описание", exact: true }).count(), 0);
  const editedTitle = "Проверенное название книги";
  await details.getByRole("textbox", { name: "Название", exact: true }).fill(editedTitle);
  await details.getByRole("button", { name: "Сохранить", exact: true }).click();
  await inspector.getByRole("heading", { name: editedTitle, exact: true }).waitFor();
  await waitForIndexes("ready");
  const snapshot = await page.request.get(statusURL + "/books");
  assert.ok(snapshot.ok());
  const snapshotFile = join(temp, "published-books.inpx"), roundtrip = join(temp, "roundtrip");
  await writeFile(snapshotFile, await snapshot.body());
  await runCLI(binary, ["import", "--data", roundtrip, "--kind", "inpx", "--path", snapshotFile, "--archive-root", folder]);
  const listing = await runCLI(binary, ["list", "--data", roundtrip]);
  const { items: [restored] } = JSON.parse(listing.stdout);
  assert.equal(restored.metadata.title, editedTitle);
  assert.equal(await readFile(restored.location.path, "utf8"), "Текст книги для индекса.");

  metadataEdit = false;
  await page.reload();
  await (await findBook(page, editedTitle)).click();
  await inspector.getByRole("heading", { name: editedTitle, exact: true }).waitFor();
  assert.equal(await inspector.getByRole("button", { name: "Изменить сведения", exact: true }).count(), 0);
  metadataEdit = true;
  await drawerToggle(page).click();
  await page.getByRole("button", { name: "Управление источниками", exact: true }).click();
  await protectedINPX.click();
  await dialog.getByRole("button", { name: "Обновить статус", exact: true }).click();
  const books = dialog.getByRole("button", { name: "Скачать индекс книг", exact: true });
  const comics = dialog.getByRole("button", { name: "Скачать индекс комиксов", exact: true });
  await books.waitFor();
  await comics.waitFor();
  assert.equal(await dialog.getByText(/Последняя публикация/).count(), 2);
  await rename(folder, folder + "-offline");
  await waitForIndexes("offline");
  await dialog.getByRole("button", { name: "Обновить статус", exact: true }).click();
  await dialog.getByText("Папка недоступна", { exact: true }).first().waitFor();
  const downloading = page.waitForEvent("download");
  await books.click();
  const download = await downloading;
  assert.equal(download.suggestedFilename(), "books.inpx");
  assert.equal((await readFile(await download.path())).subarray(0, 2).toString(), "PK");

  await disable.click();
  await enable.waitFor();
  await waitForIndexes("disabled");
  const protectedDownload = page.waitForEvent("download");
  await comics.click();
  assert.equal((await protectedDownload).suggestedFilename(), "comics.inpx");

  await page.route("**/api/v1/sources", async (route) => {
    const response = await route.fetch();
    const body = await response.json();
    for (const source of body.items) delete source.inpx_access;
    return route.fulfill({ response, json: body });
  });
  await page.reload();
  await card.getByRole("heading", { name: "INPX источник", exact: true }).waitFor();
  assert.equal(await protectedINPX.count(), 0);
});

test("browser-16 Стартовый экран и скрытие статистики переживают перезапуск", { timeout: 45000 }, async (t) => {
  const { page, restart } = await openLibrary(t);
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  await page.locator(".book-card").first().waitFor();
  await openSettings(page);
  await page.locator(".settings-nav").getByRole("button", { name: "Библиотека", exact: true }).click();
  await page.getByRole("combobox", { name: "Стартовый экран", exact: true }).selectOption("home");
  await page.getByRole("checkbox", { name: "Скрывать статистику", exact: true }).check();
  await page.getByRole("button", { name: "Сохранить настройки", exact: true }).click();
  await page.getByText("Настройки сохранены", { exact: true }).waitFor();
  await restart();
  await page.getByRole("heading", { name: "Последние поступления", exact: true }).waitFor();
  await page.locator(".home-books button").first().waitFor();
  assert.equal(await page.getByRole("navigation", { name: "Основные разделы" }).getByRole("button", { name: "Статистика", exact: true }).count(), 0);
});

test("browser-book-count-language Счётчик одной книги учитывает язык интерфейса", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 320, height: 720 } });
  const origin = new URL(page.url()).origin;
  const headers = { "X-LibreShelf-Client": "test" };
  const imported = await page.request.post(origin + "/api/v1/imports/books", { headers, multipart: {
    files: { name: "book-count.txt", mimeType: "text/plain", buffer: Buffer.from("Одна книга в тестовом каталоге.\n") },
  } });
  assert.ok(imported.ok(), await imported.text());

  const settings = origin + "/api/v1/settings";
  const config = await (await page.request.get(settings)).json();
  const expected = [["ru", "1 книга"], ["en", "1 book"], ["kk", "1 кітап"]];
  const results = [];
  await page.goto(origin + "/#library");
  for (const [language] of expected) {
    config.appearance.language = language;
    const saved = await page.request.put(settings, { headers, data: config });
    assert.ok(saved.ok(), await saved.text());
    await page.reload();
    await page.waitForFunction((code) => document.documentElement.lang === code, language);
    await page.locator(".result-count").getByText(/^1 /).waitFor();
    results.push([language, await page.locator(".result-count").textContent()]);
  }
  assert.deepEqual(results, expected);
});

test("browser-collection-stats-kazakh Статистика и проверка коллекции на казахском", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { locale: "kk-KZ", viewport: { width: 320, height: 720 } });
  await page.getByRole("button", { name: "Үлгі жинақты көру", exact: true }).click();
  await page.locator(".book-card").first().waitFor();
  const origin = new URL(page.url()).origin;
  const statsPath = origin + "/api/v1/stats";
  const snapshot = await (await page.request.get(statsPath)).json();
  assert.ok(snapshot.books > 0);

  await page.goto(origin + "/#stats");
  await page.getByRole("heading", { name: "Кітапханаңыздың статистикасы", exact: true }).waitFor();
  assert.equal(await page.locator("html").getAttribute("lang"), "kk");
  const books = page.locator(".stat-card").filter({ hasText: "Каталогтағы кітаптар" });
  const expected = new Intl.NumberFormat("kk").format(snapshot.books);
  await books.getByText(expected, { exact: true }).waitFor();
  await page.getByRole("heading", { name: "Жинағыңыздағы тілдер", exact: true }).waitFor();
  await page.getByRole("heading", { name: "Пішімдер", exact: true }).waitFor();
  const refreshed = page.waitForResponse(statsPath);
  await page.getByRole("button", { name: "Жаңарту", exact: true }).click();
  assert.equal((await (await refreshed).json()).books, snapshot.books);

  await page.goto(origin + "/#health");
  await page.getByRole("heading", { name: "Жинақ күйі", exact: true }).waitFor();
  await page.getByRole("button", { name: "Дереккөздерді тексеру", exact: true }).waitFor();
  await page.getByRole("button", { name: "Мәліметтері толық емес кітаптарды көрсету", exact: true }).waitFor();
  const missing = page.getByRole("button", { name: /Табылмаған файлдар/ });
  const overflow = await page.locator(".page-inner").evaluate((el) => {
    const limit = el.getBoundingClientRect().right;
    return [...el.querySelectorAll("*")].filter((child) => child.getBoundingClientRect().right > limit + 1)
      .map((child) => [child.className, child.textContent.trim().slice(0, 50), child.getBoundingClientRect().width]).slice(0, 12);
  });
  assert.deepEqual(overflow, []);
  await missing.click();
  await page.waitForURL("**/#library");
});

test("browser-home Загрузка новинок не задерживает остальные разделы главной", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t);
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  await page.locator(".book-card").first().waitFor();
  const requests = [];
  page.on("request", (request) => requests.push(new URL(request.url())));
  const recent = Promise.withResolvers();
  await page.route(/\/api\/v1\/books\?/, async (route) => {
    if (new URL(route.request().url()).searchParams.get("count") === "false") await recent.promise;
    await route.continue();
  });

  try {
    await page.goto(new URL("/?preview=home#home", page.url()).href);
    await page.locator("#home-reading").getByText("Пока нет книг.", { exact: true }).waitFor();
    await page.locator("#home-recent").getByRole("status").waitFor();
    assert.ok(requests.some((url) => url.pathname === "/api/v1/books" && url.searchParams.get("count") === "false"));
    for (const path of ["/api/v1/facets", "/api/v1/stats", "/api/v1/collections"]) {
      assert.ok(!requests.some((url) => url.pathname === path), `Главная запрашивает ${path}`);
    }
  } finally {
    recent.resolve();
  }
  await page.locator("#home-recent .home-books button").first().waitFor();
});

test("browser-home-widgets Виджеты можно скрыть и вернуть без автоматических запросов к OPDS", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t);
  const origin = new URL(page.url()).origin;
  await page.goto(origin + "/?preview=widgets#home");
  await page.locator("#home-reading").waitFor();
  let opdsRequests = 0;
  await page.route(/\/api\/v1\/sources\/[^/]+\/browse\?/, async (route) => {
    opdsRequests++;
    return route.fulfill({ status: 502, json: { error: "tls: failed to verify certificate: x509: certificate has expired or is not yet valid" } });
  });
  await page.getByRole("button", { name: "Настроить виджеты" }).click();
  const dialog = page.getByRole("dialog", { name: "Настроить виджеты" });
  await dialog.getByRole("checkbox", { name: "Последние поступления" }).uncheck();
  await dialog.getByRole("checkbox", { name: "Новинки OPDS" }).uncheck();
  await dialog.getByRole("checkbox", { name: "По жанру" }).uncheck();
  await dialog.getByRole("button", { name: "Сохранить", exact: true }).click();
  await dialog.waitFor({ state: "hidden" });
  assert.equal(await page.locator("#home-recent").count(), 0);
  const saved = await page.request.get(origin + "/api/v1/settings").then((r) => r.json());
  assert.deepEqual(saved.library.home_sections, ["reading", "collections"]);
  assert.deepEqual(saved.library.hidden_discovery, ["opds", "genres"]);
  await page.goto(origin + "/#library");
  await page.locator('[data-discovery-lane="series"]').waitFor();
  assert.equal(await page.locator('[data-discovery-lane="opds"], [data-discovery-lane="genres"]').count(), 0);
  assert.equal(opdsRequests, 0);
  await page.getByRole("button", { name: "Настроить виджеты", exact: true }).click();
  await dialog.getByRole("checkbox", { name: "Новинки OPDS" }).check();
  await dialog.getByRole("button", { name: "Сохранить", exact: true }).click();
  await dialog.waitFor({ state: "hidden" });
  const lane = page.locator('[data-discovery-lane="opds"]');
  await lane.getByText(/Сертификат внешнего каталога истёк/).waitFor();
  assert.ok(opdsRequests > 0);
  assert.equal(await page.locator('[data-discovery-lane="genres"]').count(), 0);
  await lane.getByRole("button", { name: "Настроить виджеты" }).click();
  await dialog.getByRole("checkbox", { name: "Новинки OPDS" }).uncheck();
  await dialog.getByRole("button", { name: "Сохранить", exact: true }).click();
  await dialog.waitFor({ state: "hidden" });
  assert.equal(await lane.count(), 0);
  // Even with no widgets, the controls remain reachable and the catalog still exists.
  await page.getByRole("button", { name: "Настроить виджеты", exact: true }).click();
  for (const checkbox of await dialog.getByRole("checkbox").all()) await checkbox.uncheck();
  await dialog.getByRole("button", { name: "Сохранить", exact: true }).click();
  await dialog.waitFor({ state: "hidden" });
  assert.equal(await page.locator("[data-discovery-lane]").count(), 0);
  await page.goto(origin + "/#home");
  await page.getByRole("button", { name: "Настроить виджеты" }).focus();
  await page.keyboard.press("Enter");
  await dialog.waitFor();
  for (const checkbox of await dialog.getByRole("checkbox").all()) {
    await checkbox.focus();
    await page.keyboard.press("Space");
  }
  await dialog.getByRole("button", { name: "Сохранить", exact: true }).click();
  await dialog.waitFor({ state: "hidden" });
  await page.locator("#home-recent").waitFor();
  assert.deepEqual((await page.request.get(origin + "/api/v1/settings").then((r) => r.json())).library.hidden_discovery, []);
  for (const [language, title, widget] of [["en", "Customize widgets", "New in OPDS"], ["kk", "Виджеттерді баптау", "OPDS жаңалықтары"]]) {
    const settings = await page.request.get(origin + "/api/v1/settings").then((r) => r.json());
    settings.appearance.language = language;
    const response = await page.request.put(origin + "/api/v1/settings", { data: settings, headers: { "X-LibreShelf-Client": "web" } });
    assert.ok(response.ok(), await response.text());
    await page.reload();
    await page.getByRole("button", { name: title, exact: true }).click();
    const translated = page.getByRole("dialog", { name: title });
    assert.equal(await translated.getByRole("checkbox", { name: widget }).isChecked(), true);
    await page.keyboard.press("Escape");
    await translated.waitFor({ state: "hidden" });
  }
});

test("browser-home-widgets Скрытие OPDS с главной отменяет незавершённую загрузку подборки", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t);
  const origin = new URL(page.url()).origin;
  // Завершаем первую навигацию до перехвата. Иначе её поздний запрос
  // корня каталога можно принять за запрос документа, который мы проверяем.
  await page.goto("about:blank");
  const started = Promise.withResolvers(), release = Promise.withResolvers();
  t.after(() => release.resolve());
  const requests = [];
  const rootFeed = `http://127.0.0.1:${defaultOPDS.address().port}/opds`;
  await page.route(/\/api\/v1\/sources\/[^/]+\/browse\?/, async (route) => {
    const request = route.request();
    const target = new URL(request.url()).searchParams.get("url");
    requests.push(target);
    if (target === "") {
      started.resolve(request);
      await release.promise;
      return route.fulfill({ json: { url: rootFeed, links: [{ title: "Новинки", rel: "http://opds-spec.org/sort/new", url: rootFeed + "/new/0" }] } }).catch(() => {});
    }
    return route.fulfill({ json: { url: rootFeed + "/new/0", entries: [] } });
  });
  await page.goto(origin);
  const root = await started.promise;
  const canceled = page.waitForEvent("requestfailed", (request) => request === root);
  await page.getByRole("button", { name: "Главная", exact: true }).click();
  await page.getByRole("button", { name: "Настроить виджеты", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Настроить виджеты" });
  await dialog.getByRole("checkbox", { name: "Новинки OPDS" }).uncheck();
  await dialog.getByRole("button", { name: "Сохранить", exact: true }).click();
  await dialog.waitFor({ state: "hidden" });
  release.resolve();
  await canceled;
  await page.getByRole("button", { name: "Библиотека", exact: true }).click();
  await page.locator('[data-discovery-lane="genres"]').waitFor();
  assert.deepEqual(requests, [""], "скрытый OPDS продолжил переход по ссылкам каталога");
  assert.equal(await page.locator('[data-discovery-lane="opds"]').count(), 0);
});

test("browser-android-home-local На главной сохранённые книги видны до ответа сервера", { timeout: 25000 }, async (t) => {
  const { page } = await openLibrary(t);
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  await findBook(page, fixture);
  const items = (await page.request.get(backend + "/api/v1/books").then((r) => r.json())).items;
  const saved = items.find((book) => book.metadata.title === fixture);
  assert.ok(saved);
  const reading = "/api/v1/reading/continue", recent = "/api/v1/books";
  const local = { ...saved, search_remote_id: "2".repeat(32) };
  const duplicate = { id: local.search_remote_id, metadata: { title: "Та же книга с сервера" } };
  const remote = { id: "3".repeat(32), metadata: { title: "Книга с сервера" } };
  const readingTimeout = Promise.withResolvers(), recentResponse = Promise.withResolvers();
  const calls = [], localReads = [];
  let online = true;
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search, searchParams } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { online, connected: true, downloaded: 1 } });
    if (pathname === "/api/v1/settings") {
      const settings = await (await route.fetch({ url: backend + pathname })).json();
      settings.library.start_screen = "home";
      settings.library.home_sections = ["reading", "recent"];
      return route.fulfill({ json: settings });
    }
    if (pathname === "/android/update") return route.fulfill({ status: 204 });
    if (pathname === `/api/v1/books/${local.id}` || pathname === `/api/v1/books/${local.id}/open`) {
      assert.equal(searchParams.get("device"), "true");
      localReads.push(route.request().method());
    }
    if (pathname === reading || (pathname === recent && searchParams.get("count") === "false")) {
      const scope = searchParams.get("search_scope"), tag = pathname + ":" + scope;
      calls.push(tag);
      if (scope === "device") {
        assert.equal(searchParams.get("device"), "true");
        return route.fulfill({ json: { items: [local] } });
      }
      if (pathname === reading && calls.filter((call) => call === tag).length === 1) {
        await readingTimeout.promise;
        return route.fulfill({ status: 504, json: { error: "Сервер не успел ответить", code: "server_timeout" } });
      }
      if (pathname === recent) await recentResponse.promise;
      return route.fulfill({ json: { items: [duplicate, remote] } });
    }
    const headers = { ...route.request().headers() };
    if (headers.origin === android) headers.origin = backend;
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search, headers }) });
  });
  try {
    await page.goto(android);
    const continuing = page.locator("#home-reading"), arrivals = page.locator("#home-recent");
    const title = (panel, book) => panel.getByRole("button", { name: book.metadata.title, exact: true });
    await title(continuing, local).waitFor({ timeout: 3000 });
    await title(arrivals, local).waitFor();
    readingTimeout.resolve();
    await continuing.getByRole("alert").filter({ hasText: "Сервер не успел ответить" }).waitFor();
    assert.equal(await title(continuing, local).isVisible(), true);
    await continuing.getByRole("button", { name: "Повторить", exact: true }).click();
    await title(continuing, remote).waitFor();
    assert.equal(await title(continuing, duplicate).count(), 0);
    assert.equal(calls.filter((call) => call.startsWith(reading)).length, 3);
    assert.equal(calls.filter((call) => call.startsWith(recent)).length, 2);
    recentResponse.resolve();
    await title(arrivals, remote).waitFor();
    assert.equal(await title(arrivals, duplicate).count(), 0);
    online = false;
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    await title(continuing, remote).waitFor({ state: "hidden" });
    await title(arrivals, remote).waitFor({ state: "hidden" });
    assert.equal(await title(continuing, local).isVisible(), true);
    assert.equal(await title(arrivals, local).isVisible(), true);
    online = true;
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    await title(continuing, remote).waitFor();
    await title(arrivals, remote).waitFor();
    assert.equal(await title(continuing, local).isVisible(), true);
    assert.equal(await title(arrivals, local).isVisible(), true);
    online = false;
    const requestsBeforeRestart = calls.filter((call) => call.endsWith(":server")).length;
    await page.goto(android + "/?cold=offline");
    await title(continuing, local).waitFor();
    await title(arrivals, local).waitFor();
    assert.equal(calls.filter((call) => call.endsWith(":server")).length, requestsBeforeRestart);
    await title(continuing, local).click();
    await readText(page);
    assert.deepEqual(localReads.sort(), ["GET", "POST"]);
  } finally {
    readingTimeout.resolve();
    recentResponse.resolve();
  }
});

test("browser-17 Теги заметок сохраняются и фильтруют выдачу", { timeout: 45000 }, async (t) => {
  const { page, restart } = await openLibrary(t);
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  await (await findBook(page, fixture)).press("Enter");
  await readText(page);
  await page.locator(".reader-aside").getByRole("button", { name: "Заметки", exact: true }).click();
  await page.getByRole("button", { name: "Новая заметка", exact: true }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("textbox", { name: "Заметка", exact: true }).fill("Проверка личных тегов");
  await dialog.getByRole("textbox", { name: "Теги", exact: true }).fill("Экспедиция, 中文");
  await dialog.getByRole("button", { name: "Сохранить", exact: true }).click();
  await page.locator(".reader-aside").getByRole("button", { name: "Экспедиция", exact: true }).waitFor();
  await restart();
  await page.getByRole("navigation", { name: "Основные разделы" }).getByRole("button", { name: "Заметки", exact: true }).click();
  const tag = page.getByRole("textbox", { name: "Фильтр по тегу", exact: true });
  await tag.fill("неизвестный тег");
  await page.locator(".annotation").first().waitFor({ state: "detached" });
  await tag.fill("ЭКСПЕДИЦИЯ");
  await page.getByText("Проверка личных тегов", { exact: true }).waitFor();
});

test("browser-18 Сохранённое представление возвращает столбцы и оставляет запрос", { timeout: 45000 }, async (t) => {
  const { page, restart } = await openLibrary(t);
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  await findBook(page, fixture);
  await page.getByRole("button", { name: "Список", exact: true }).click();
  await page.getByRole("button", { name: "Столбцы таблицы", exact: true }).click();
  const columns = page.getByRole("dialog");
  await columns.getByRole("spinbutton", { name: "Порядок Формат", exact: true }).fill("1");
  await columns.getByRole("spinbutton", { name: "Порядок Книга", exact: true }).fill("2");
  await columns.getByRole("spinbutton", { name: "Ширина Формат", exact: true }).fill("145");
  await columns.getByRole("button", { name: "Сохранить столбцы", exact: true }).click();
  await columns.waitFor({ state: "hidden" });
  assert.equal(await page.locator(".book-list th").first().textContent(), "Формат");
  await page.getByRole("button", { name: "Представления", exact: true }).click();
  const views = page.getByRole("dialog");
  await views.getByRole("textbox", { name: "Название представления", exact: true }).fill("Мой список");
  await views.getByRole("button", { name: "Сохранить представление", exact: true }).click();
  await views.waitFor({ state: "hidden" });
  await restart();
  await catalogSearch(page).fill(fixture);
  await page.getByRole("button", { name: "Обложки", exact: true }).click();
  await page.getByRole("button", { name: "Представления", exact: true }).click();
  await views.getByRole("button", { name: "Мой список", exact: true }).click();
  await page.locator(".book-list").waitFor();
  assert.equal(await page.locator(".book-list th").first().textContent(), "Формат");
  assert.equal(await page.locator(".book-list col").first().evaluate((col) => col.style.width), "145px");
  assert.equal(await catalogSearch(page).inputValue(), fixture);
});

test("browser-19 История метаданных показывает правку и восстанавливает название", { timeout: 45000 }, async (t) => {
  const { page } = await openLibrary(t);
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  await (await findBook(page, fixture)).getByText(fixture, { exact: true }).click();
  await page.getByRole("button", { name: "Изменить сведения", exact: true }).click();
  const modal = page.getByRole("dialog");
  await modal.getByRole("textbox", { name: "Название", exact: true }).fill("Сохранённое исправление");
  await modal.getByRole("button", { name: /Сохранить/ }).click();
  await page.locator(".inspector h2").getByText("Сохранённое исправление", { exact: true }).waitFor();
  await page.getByRole("button", { name: "История метаданных", exact: true }).click();
  await modal.getByRole("button", { name: "Отменить изменение", exact: true }).click();
  await page.locator(".inspector h2").getByText(fixture, { exact: true }).waitFor();
  await modal.getByText("Отменено", { exact: true }).waitFor();
});

test("browser-book-details-kazakh Карточка, копии, метаданные и порядок серии на казахском", { timeout: 45000 }, async (t) => {
  const { page, temp, whileStopped } = await openLibrary(t, { locale: "kk-KZ" });
  const directory = join(temp, "book-details-kk");
  const first = "Первый остров", second = "Второй остров", series = "Янтарный архипелаг";
  await mkdir(directory);
  const book = (title, number, text) => fb2Book(title, [[text]])
    .replace("<title-info>", "<title-info><author><last-name>Север</last-name></author>")
    .replace("</title-info>", `<sequence name="${series}" number="${number}"/></title-info>`);
  const firstFile = join(directory, "a.fb2");
  const firstText = book(first, 1, "Исходный текст.");
  await Promise.all([
    writeFile(firstFile, firstText),
    writeFile(join(directory, "b.fb2"), firstText),
    writeFile(join(directory, "c.fb2"), book(second, 2, "Текст второго тома.")),
  ]);
  await whileStopped((data) => runCLI(binary, ["import", "--data", data, "--kind", "files", "--path", directory]));
  const origin = new URL(page.url()).origin;
  const { items } = await (await page.request.get(origin + "/api/v1/books")).json();
  const record = items.find((item) => item.location.path === firstFile);
  assert.ok(record);
  await page.goto(origin + "/#library");
  const card = page.locator(`[data-book="${record.id}"]`);
  await card.click({ button: "right" });
  const menu = page.getByRole("menu");
  await menu.getByRole("menuitem", { name: "Кітап туралы мәліметтер", exact: true }).click();
  const inspector = page.getByRole("complementary", { name: "Кітап туралы мәліметтер" });
  await inspector.getByRole("heading", { name: first, exact: true }).waitFor();
  await inspector.getByRole("heading", { name: "Файл туралы", exact: true }).waitFor();
  const file = inspector.locator(".meta-line").filter({ hasText: "Файл атауы" });
  await file.getByText("a.fb2", { exact: true }).waitFor();
  await inspector.getByText(series, { exact: true }).waitFor();
  await inspector.getByRole("button", { name: "Үзіндіні көрсету", exact: true }).click();
  const excerpt = page.getByRole("dialog", { name: "Кітаптан үзінді" });
  await excerpt.getByText(/Исходный текст\./).waitFor();
  await excerpt.getByRole("button", { name: "Жабу", exact: true }).last().click();
  await inspector.getByRole("button", { name: "Көшірмелерді табу", exact: true }).click();
  const copies = page.getByRole("dialog", { name: "Кітап көшірмелері" });
  await copies.getByText("Файлдар байт бойынша дәл сәйкес келеді", { exact: true }).waitFor();
  await copies.getByRole("region", { name: "Дәл көшірмелер" }).getByRole("button", { name: "b.fb2", exact: true }).waitFor();
  await copies.getByRole("button", { name: "Жабу", exact: true }).last().click();
  await inspector.getByRole("button", { name: "Мәліметтерді өзгерту", exact: true }).click();
  const edit = page.getByRole("dialog", { name: "Кітап туралы мәліметтер" });
  const title = edit.getByRole("textbox", { name: "Атауы", exact: true });
  assert.equal(await title.inputValue(), first);
  assert.equal(await edit.getByRole("textbox", { name: "Серия", exact: true }).inputValue(), series);
  await title.fill("Исправленное название");
  await edit.getByRole("button", { name: "Сақтау", exact: true }).click();
  await inspector.getByRole("heading", { name: "Исправленное название", exact: true }).waitFor();
  await inspector.getByRole("button", { name: "Метадеректер тарихы", exact: true }).click();
  const history = page.getByRole("dialog", { name: "Метадеректер тарихы" });
  await history.getByText("Бұрынғысы", { exact: false }).first().waitFor();
  await history.getByRole("button", { name: "Өзгерісті болдырмау", exact: true }).click();
  await inspector.getByRole("heading", { name: first, exact: true }).waitFor();
  await history.getByText("Болдырылмады", { exact: true }).waitFor();
  await history.getByRole("button", { name: "Жабу", exact: true }).last().click();
  await inspector.getByRole("button", { name: "Сериядағы рет", exact: true }).click();
  await page.getByRole("heading", { name: "Каталог бойынша реті", exact: true }).waitFor();
  await page.getByRole("heading", { name: "Неден бастау керек", exact: true }).waitFor();
  const rows = page.locator(".series-order-book");
  await rows.filter({ hasText: second }).getByText("Том 2", { exact: true }).waitFor();
  assert.equal(await rows.first().locator("h3").textContent(), first);
  assert.equal(await readFile(firstFile, "utf8"), firstText);
});

test("browser-genre-labels Каталог читает названия жанров и отправляет исходные коды", { timeout: 45000 }, async (t) => {
  const { page } = await openLibrary(t);
  const origin = new URL(page.url()).origin;
  const title = "Проверка названий жанров";
  const expected = {
    love_contemporary: "Современные любовные романы",
    sf_action: "Боевая фантастика",
    sci_history: "История",
    nonf_publicism: "Публицистика",
    extra_genre: "Extra genre",
  };
  const imported = await page.request.post(origin + "/api/v1/imports/books", {
    headers: { "X-LibreShelf-Client": "web" },
    multipart: { files: { name: "genres.fb2", mimeType: "application/xml", buffer: Buffer.from(
      fb2Book(title, [["Текст проверочной книги."]]).replace("<title-info>", "<title-info>" +
        Object.keys(expected).map((code) => `<genre>${code}</genre>`).join("")),
    ) } },
  });
  assert.ok(imported.ok(), await imported.text());
  await page.addInitScript(() => { Object.hasOwn = undefined; });
  await page.reload();
  const card = await findBook(page, title);
  await card.getByText(title, { exact: true }).click();
  await page.locator(".inspector .pill").getByText(expected.love_contemporary, { exact: true }).waitFor();
  const side = page.locator(".sidebar");
  await drawerToggle(page).click();
  for (const [code, label] of Object.entries(expected)) {
    const control = side.getByRole("checkbox", { name: new RegExp(label) });
    await control.waitFor();
    assert.equal(await control.inputValue(), code);
  }
  await side.getByRole("button", { name: "Закрыть", exact: true }).click();
  await page.getByRole("button", { name: "Сложный фильтр", exact: true }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("combobox", { name: "Поле", exact: true }).selectOption("genre");
  const value = dialog.getByRole("combobox", { name: "Значение", exact: true });
  assert.deepEqual(await value.locator("option").evaluateAll((options) =>
    Object.fromEntries(options.filter((option) => option.value).map((option) => [option.value, option.text]))), expected);
  await value.selectOption({ label: expected.nonf_publicism });
  await dialog.getByRole("button", { name: "Указать код жанра", exact: true }).click();
  assert.equal(await dialog.getByRole("textbox", { name: "Значение", exact: true }).inputValue(), "nonf_publicism");
  await dialog.getByRole("button", { name: "Выбрать жанр", exact: true }).click();
  assert.equal(await value.inputValue(), "nonf_publicism");
  const search = page.waitForRequest((request) => {
    const query = new URL(request.url()).searchParams;
    const rules = JSON.parse(query.get("rules") || "null");
    return rules?.children?.some((condition) => condition.field === "genre" && condition.value === "nonf_publicism");
  });
  await dialog.getByRole("button", { name: "Применить условие", exact: true }).click();
  await search;
  await dialog.waitFor({ state: "hidden" });
  await page.locator(".book-card").getByText(title, { exact: true }).waitFor();
  const schema = await page.request.get(origin + "/api/v1/settings/schema").then(r => r.json());
  const codes = Object.keys(schema.genre_labels).sort();
  for (const language of ["en", "kk"]) {
    assert.deepEqual(Object.keys(schema.genre_translations[language]).sort(), codes);
  }
  const settingsURL = origin + "/api/v1/settings";
  const settings = await page.request.get(settingsURL).then(r => r.json());
  settings.library.genre_mapping.sf_action = "Қазақша жеке жанр";
  for (const [language, labels] of [
    ["en", { love_contemporary: "Contemporary romance", sf_action: "Қазақша жеке жанр", sci_history: "History", nonf_publicism: "Journalism and commentary", extra_genre: "Extra genre" }],
    ["kk", { love_contemporary: "Қазіргі махаббат романдары", sf_action: "Қазақша жеке жанр", sci_history: "Тарих", nonf_publicism: "Публицистика", extra_genre: "Extra genre" }],
  ]) {
    settings.appearance.language = language;
    const saved = await page.request.put(settingsURL, { headers: { "X-LibreShelf-Client": "web" }, data: settings });
    assert.ok(saved.ok(), await saved.text());
    await page.reload();
    await page.waitForFunction(code => document.documentElement.lang === code, language);
    await page.locator(".book-card").getByText(title, { exact: true }).click();
    await page.locator(".inspector .pill").getByText(labels.love_contemporary, { exact: true }).waitFor();
    const toggle = page.getByRole("button", { name: language === "en" ? "Foliowake · Filters and navigation" : "Foliowake · Сүзгілер мен навигация", exact: true });
    if (await toggle.getAttribute("aria-expanded") !== "true") await toggle.click();
    for (const [code, label] of Object.entries(labels)) {
      const control = side.getByRole("checkbox", { name: new RegExp(label) });
      await control.waitFor();
      assert.equal(await control.inputValue(), code);
    }
  }
});

test("browser-advanced-filter-kazakh Библиотечные условия и поиск серии на казахском", { timeout: 25000 }, async (t) => {
  const { page } = await openLibrary(t, { locale: "kk-KZ" });
  await page.getByRole("button", { name: "Үлгі жинақты көру", exact: true }).click();
  await page.locator(".book-card").nth(6).waitFor();
  await page.getByRole("button", { name: "Барлық сүзгілер", exact: true }).click();
  const simple = page.getByRole("dialog", { name: "Іздеген кітабыңызды табыңыз" });
  await simple.getByRole("combobox", { name: "Қолжетімділігі", exact: true }).waitFor();
  await page.keyboard.press("Escape");
  await simple.waitFor({ state: "hidden" });
  await page.getByRole("button", { name: "Кеңейтілген сүзгі", exact: true }).click();

  const dialog = page.getByRole("dialog", { name: "Кеңейтілген сүзгі" });
  await dialog.getByText("Шарттарды топтастырыңыз, аралықтар мен алып тастау шарттарын белгілеңіз.", { exact: true }).waitFor();
  const condition = dialog.getByRole("combobox", { name: "Шарт", exact: true });
  await condition.first().selectOption({ label: "Барлық шарт (ЖӘНЕ)" });
  await condition.nth(1).selectOption({ label: "Тең" });
  await dialog.getByRole("combobox", { name: "Өріс", exact: true }).selectOption({ label: "Пішім" });
  await dialog.getByRole("textbox", { name: "Мән", exact: true }).fill("txt");
  await dialog.getByRole("button", { name: "Нәтижелерді алдын ала көру", exact: true }).click();
  await dialog.getByRole("status").getByText(/^Табылған кітаптар: [1-9]/).waitFor();
  await dialog.getByRole("button", { name: "Шартты қолдану", exact: true }).click();
  await dialog.waitFor({ state: "hidden" });
  await page.waitForFunction(() => {
    const formats = [...document.querySelectorAll(".book-card .pill")];
    return formats.length && formats.every((format) => format.textContent === "TXT");
  });

  await page.goto(new URL("#series", page.url()).href);
  await page.getByRole("searchbox", { name: "Серия атауы", exact: true }).fill("missing-synthetic-series-2026");
  await page.locator("#directory-form").getByRole("button", { name: "Іздеу", exact: true }).click();
  await page.getByText("Сәйкестік табылмады.", { exact: true }).waitFor();
});

test("browser-20 Сложный фильтр показывает предварительную выдачу и сохраняется в умной полке", { timeout: 45000 }, async (t) => {
  const { page } = await openLibrary(t);
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  await page.locator(".book-card").nth(6).waitFor();
  await page.evaluate(() => {
    document.activeElement.blur();
    document.getElementById("catalog-advanced-filter")?.click();
  });
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("combobox", { name: "Условие", exact: true }).first().selectOption("or");
  await dialog.getByRole("combobox", { name: "Поле", exact: true }).first().selectOption("format");
  await dialog.getByRole("textbox", { name: "Значение", exact: true }).first().fill("fb2");
  await dialog.getByRole("button", { name: "Добавить условие", exact: true }).click();
  await dialog.getByRole("combobox", { name: "Поле", exact: true }).nth(1).selectOption("format");
  await dialog.getByRole("textbox", { name: "Значение", exact: true }).nth(1).fill("txt");
  await dialog.getByRole("button", { name: "Предпросмотр выдачи", exact: true }).click();
  const preview = dialog.getByText(/Книг в выдаче: [1-9]/);
  await preview.waitFor();
  const count = (await preview.textContent()).split(": ").at(-1);
  const resultCount = page.locator(".result-count").getByText(new RegExp(`^${count} книг(?:а|и)?$`));
  const checking = Promise.withResolvers(), release = Promise.withResolvers();
  await page.route("**/api/v1/books?*", async (route) => {
    const query = new URL(route.request().url()).searchParams;
    if (query.has("rules") && query.get("limit") === "1") {
      checking.resolve();
      await release.promise;
    }
    return route.continue();
  });
  try {
    await dialog.getByRole("button", { name: "Применить условие", exact: true }).click();
    await checking.promise;
    await dialog.waitFor({ state: "hidden", timeout: 2000 });
    await page.locator("#catalog-drawer").waitFor({ state: "hidden" });
    await page.waitForFunction(() => document.activeElement?.id === "catalog-advanced-filter", undefined, { timeout: 2000 });
  } finally {
    release.resolve();
  }
  await resultCount.waitFor();
  const formats = await page.locator(".book-card .pill").allTextContents();
  assert.ok(formats.includes("FB2") && formats.includes("TXT"));
  assert.ok(formats.every((format) => ["FB2", "TXT"].includes(format)), JSON.stringify(formats));
  await page.getByRole("button", { name: "Сохранить условие как полку", exact: true }).click();
  await dialog.locator('[name="name"]').fill("Только FB2 и TXT");
  const collectionsURL = new URL("/api/v1/collections", page.url()).href;
  const collectionRead = Promise.withResolvers(), deferredRead = Promise.withResolvers();
  await page.route(collectionsURL, async (route) => {
    if (route.request().method() !== "GET") return route.continue();
    collectionRead.resolve();
    await deferredRead.promise;
    return route.fulfill({ status: 504, json: { error: "Сервер не успел загрузить список коллекций" } });
  });
  try {
    await dialog.getByRole("button", { name: "Сохранить", exact: true }).click();
    await collectionRead.promise;
    await dialog.waitFor({ state: "hidden", timeout: 2000 });
    const receipt = page.getByRole("status").filter({ hasText: "Коллекция сохранена" });
    await receipt.waitFor();
    const timeout = page.waitForResponse((response) => response.url() === collectionsURL && response.status() === 504);
    deferredRead.resolve();
    await timeout;
    await receipt.getByRole("button", { name: "Открыть коллекцию", exact: true }).click();
    await resultCount.waitFor();
  } finally {
    deferredRead.resolve();
  }
  await page.getByRole("button", { name: "Сбросить", exact: true }).click();
  await page.locator(".book-card .pill").getByText("EPUB", { exact: true }).first().waitFor();
  await page.getByRole("navigation", { name: "Основные разделы" }).getByRole("button", { name: "Коллекции", exact: true }).click();
  await page.getByRole("button", { name: "Только FB2 и TXT", exact: true }).click();
  await resultCount.waitFor();
  assert.deepEqual((await page.locator(".book-card .pill").allTextContents()).sort(), formats.sort());
});

test("browser-shelf-removal Подтверждение, отказ и удаление полки не сбрасывают экран и книгу", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 580, height: 720 } });
  const request = (path) => new URL("/api/v1" + path, page.url()).href;
  const headers = { "X-LibreShelf-Client": "test" };
  const response = await page.request.post(request("/imports/books"), { headers, multipart: {
    files: { name: "last-book.fb2", mimeType: "application/xml", buffer: Buffer.from(fb2Book("Книга с полки", [["Текст книги должен сохраниться."]])) },
  } });
  assert.ok(response.ok(), await response.text());
  const { items: [book] } = await (await page.request.get(request("/books"))).json();
  const shelves = [];
  for (const name of ["Альбомы", "Важная полка", "Документы", "История"]) {
    const result = await page.request.post(request("/collections"), { headers, data: { name } });
    assert.ok(result.ok(), await result.text());
    shelves.push(await result.json());
  }
  const shelf = shelves[1];
  const link = await page.request.post(request(`/collections/${shelf.id}/books`), { headers, data: { book_ids: [book.id] } });
  assert.ok(link.ok(), await link.text());
  const annotations = request(`/books/${book.id}/annotations`);
  const note = await page.request.post(annotations, { headers, data: {
    title: "Заметка к книге", kind: "bookmark", position: { content_id: "shelf-delete", chapter: 0, block: 0, offset: 3 },
  } });
  assert.ok(note.ok(), await note.text());
  await page.goto(new URL("/#collections", page.url()).href);
  const card = page.locator(".collection-card").filter({ has: page.getByRole("button", { name: shelf.name, exact: true }) });
  const section = page.locator(".page");
  await card.getByText("1 книга", { exact: true }).waitFor();
  await section.evaluate((el) => { el.dataset.scrollMarker = "same"; el.scrollTop = 110; });
  const dialog = page.getByRole("dialog", { name: "Удалить полку?", exact: true });
  const confirm = dialog.getByRole("button", { name: "Удалить полку", exact: true });
  const open = async () => {
    await card.getByRole("button", { name: "Действия с коллекцией", exact: true }).click();
    await page.getByRole("menuitem", { name: "Удалить полку", exact: true }).click();
    await dialog.waitFor();
  };
  const refused = Promise.withResolvers(), permitRefusal = Promise.withResolvers();
  const succeeded = Promise.withResolvers(), permitSuccess = Promise.withResolvers();
  const refresh = Promise.withResolvers(), completeRefresh = Promise.withResolvers();
  let calls = 0;
  await page.route(request(`/collections/${shelf.id}`), async (route) => {
    assert.equal(route.request().method(), "DELETE");
    if (++calls === 1) {
      refused.resolve();
      await permitRefusal.promise;
      return route.fulfill({ status: 409, json: { error: "Полку временно нельзя удалить" } });
    }
    succeeded.resolve();
    await permitSuccess.promise;
    return route.continue();
  });
  try {
    await open();
    await dialog.getByRole("button", { name: "Отмена", exact: true }).click();
    assert.equal(calls, 0);
    await card.getByText("1 книга", { exact: true }).waitFor();

    await open();
    await confirm.click();
    await refused.promise;
    await dialog.waitFor({ state: "hidden", timeout: 2000 });
    await card.getByRole("status").getByText("Удаляем…", { exact: true }).waitFor();
    assert.equal(await card.getByText("1 книга", { exact: true }).count(), 1);
    permitRefusal.resolve();
    await page.getByRole("alert").getByText("Полку временно нельзя удалить", { exact: true }).waitFor();
    await card.getByRole("button", { name: "Действия с коллекцией", exact: true }).waitFor();
    assert.equal(await card.getByRole("status").count(), 0);

    await page.route(request("/collections"), async (route) => {
      if (route.request().method() !== "GET") return route.continue();
      refresh.resolve();
      await completeRefresh.promise;
      return route.fulfill({ status: 504, json: { error: "Полки временно недоступны" } }).catch(() => {});
    });
    await open();
    const scroll = await section.evaluate((el) => el.scrollTop);
    await confirm.click();
    await succeeded.promise;
    await card.getByText("Удаляем…", { exact: true }).waitFor();
    permitSuccess.resolve();
    await refresh.promise;
    await card.waitFor({ state: "detached", timeout: 2000 });
    assert.equal(await section.getAttribute("data-scroll-marker"), "same");
    assert.equal(await section.evaluate((el) => el.scrollTop), scroll);
    assert.equal(await page.locator(".collection-card").count(), 3);
    const { items } = await (await page.request.get(request("/collections"))).json();
    assert.ok(!items.some(({ id }) => id === shelf.id));
    const bookResponse = await page.request.get(request(`/books/${book.id}/download`));
    assert.ok(bookResponse.ok(), await bookResponse.text());
    assert.match(await bookResponse.text(), /Текст книги должен сохраниться/u);
    assert.deepEqual((await (await page.request.get(annotations)).json()).items.map(({ title }) => title), ["Заметка к книге"]);
  } finally {
    permitRefusal.resolve();
    permitSuccess.resolve();
    completeRefresh.resolve();
  }
});

test("browser-android-shelf-removal Офлайн-удаление последней полки переживает переход на главную", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const shelf = { id: "1".repeat(32), name: "Последняя закреплённая полка", count: 1 };
  const deleteStarted = Promise.withResolvers(), allowDelete = Promise.withResolvers();
  const oldList = Promise.withResolvers(), allowOldList = Promise.withResolvers();
  const staleDelivered = Promise.withResolvers();
  let deleting = false, deleted = false;
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { online: false, connected: true, downloaded: 1, pending: Number(deleted) } });
    if (pathname === "/api/v1/settings") {
      const settings = await (await route.fetch({ url: backend + pathname })).json();
      settings.library.pinned_shelves = [shelf.id];
      return route.fulfill({ json: settings });
    }
    if (pathname === `/api/v1/collections/${shelf.id}` && route.request().method() === "DELETE") {
      deleting = true;
      deleteStarted.resolve();
      await allowDelete.promise;
      deleted = true;
      return route.fulfill({ json: { ...shelf, sync_pending: true } });
    }
    if (pathname === "/api/v1/collections") {
      const items = deleted ? [] : [shelf];
      if (deleting && !deleted) {
        oldList.resolve();
        await allowOldList.promise;
        await route.fulfill({ json: { items } }).catch(() => {});
        staleDelivered.resolve();
        return;
      }
      return route.fulfill({ json: { items } });
    }
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });
  try {
    await page.goto(`${android}/#collections`);
    const card = page.locator(".collection-card");
    await card.getByText("1 книга", { exact: true }).waitFor();
    await card.getByRole("button", { name: "Действия с коллекцией", exact: true }).tap();
    await page.getByRole("menuitem", { name: "Удалить полку", exact: true }).tap();
    const dialog = page.getByRole("dialog", { name: "Удалить полку?", exact: true });
    await dialog.getByRole("button", { name: "Удалить полку", exact: true }).tap();
    await deleteStarted.promise;
    await dialog.waitFor({ state: "hidden", timeout: 2000 });
    await card.getByText("Удаляем…", { exact: true }).waitFor();
    const header = page.getByRole("navigation", { name: "Основные разделы" });
    await header.getByRole("button", { name: "Главная", exact: true }).tap();
    await oldList.promise;
    allowDelete.resolve();
    await page.locator("#home-collections").getByText("Закрепите полку в разделе коллекций.", { exact: true }).waitFor();
    allowOldList.resolve();
    await staleDelivered.promise;
    await page.evaluate(() => new Promise(requestAnimationFrame));
    assert.equal(await page.getByRole("button", { name: shelf.name, exact: true }).count(), 0);
    await header.getByRole("button", { name: "Коллекции", exact: true }).tap();
    await page.getByRole("button", { name: "Создать первую полку", exact: true }).waitFor();
    assert.equal(await card.count(), 0);
  } finally {
    allowDelete.resolve();
    allowOldList.resolve();
  }
});

test("browser-android-smart-shelf Предпросмотр и сохранённая полка доступны на устройстве", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const id = "1".repeat(32);
  const book = { id: "2".repeat(32), format: "epub", metadata: { title: "Локальная книга для умной полки" }, downloaded: true, availability: "present" };
  const editedBook = { ...book, id: "3".repeat(32), format: "mobi", metadata: { title: "Локальная книга по новым условиям" } };
  const remoteBook = { ...book, id: "4".repeat(32), downloaded: false, metadata: { title: "Книга с сервера" } };
  const timeoutResponse = Promise.withResolvers(), remoteStarted = Promise.withResolvers();
  const refreshStatus = () => page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  let saved, remoteQuery, revision = 0, online = true, pinned = false, offlineWrites = true;
  const remoteRules = [];
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search, searchParams } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { connected: true, online, downloaded: 2,
      pending: Number(!!saved?.sync_pending), shelf_revision: revision, offline_writes: offlineWrites } });
    if (pathname === "/android/update") return route.fulfill({ status: 204 });
    if (pathname === "/api/v1/settings") {
      if (route.request().method() === "PUT") {
        const settings = route.request().postDataJSON();
        pinned = settings.library.pinned_shelves.includes(id);
        return route.fulfill({ json: settings });
      }
      const settings = await (await route.fetch({ url: backend + pathname })).json();
      settings.library.pinned_shelves = pinned ? [id] : [];
      return route.fulfill({ json: settings });
    }
    if (pathname === "/api/v1/collections" && route.request().method() === "POST" ||
      pathname === `/api/v1/collections/${id}` && route.request().method() === "PATCH") {
      saved = { ...route.request().postDataJSON(), id, sync_pending: true };
      revision++;
      return route.fulfill({ json: saved });
    }
    if (pathname === "/api/v1/collections") return route.fulfill({ json: { items: saved ? [saved] : [], shelf_revision: revision } });
    if (pathname === "/api/v1/books") {
      const local = searchParams.get("device") === "true";
      const shelfID = searchParams.get("collection_id");
      let rules = searchParams.get("rules");
      if (shelfID) {
        assert.equal(shelfID, id);
        assert.equal(searchParams.get("search_scope"), local ? "device" : "server");
        assert.equal(searchParams.get("sort"), "title");
        assert.equal(rules, null, "Условия загружаются по ID сохранённой коллекции");
        if (local && !offlineWrites) return route.fulfill({ json: { items: [], total: 0 } });
        rules = new URLSearchParams(local ? saved.query : remoteQuery).get("rules");
      }
      if (!local && (shelfID || rules)) {
        remoteRules.push(rules);
        assert.equal(saved.sync_pending, false, "Пока редакция ожидает синхронизации, серверные условия устарели");
        if (remoteRules.length === 1) {
          remoteStarted.resolve();
          await timeoutResponse.promise;
          return route.fulfill({ status: 504, json: { error: "Сервер не успел ответить" } }).catch(() => {});
        }
      }
      const items = (local ? [book, editedBook] : [remoteBook]).filter(({ format }) => rules?.includes(`"value":"${format}"`));
      return route.fulfill({ json: { items, total: items.length } });
    }
    if (pathname === "/api/v1/facets") return route.fulfill({ json: { total: 2, genres: [], languages: [], formats: [], offline: searchParams.get("device") === "true" } });
    if (pathname.endsWith("/cover")) return route.fulfill({ status: 404 });
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });
  await page.goto(`${android}/#collections`);
  await page.getByRole("button", { name: "Создать коллекцию", exact: true }).tap();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("textbox", { name: "Название", exact: true }).fill("Форматы на устройстве");
  await dialog.getByRole("radio", { name: "Умная коллекция", exact: true }).check();
  await dialog.getByText(/Например, условие «Формат равен EPUB»/).waitFor();
  await dialog.getByRole("combobox", { name: "Поле", exact: true }).selectOption("format");
  const value = dialog.getByRole("combobox", { name: "Значение", exact: true });
  const preview = dialog.getByRole("button", { name: "Предпросмотр на устройстве", exact: true });
  await value.selectOption("pdf");
  await preview.tap();
  await dialog.getByText("На устройстве нет подходящих книг", { exact: true }).waitFor();
  await value.selectOption("epub");
  await preview.tap();
  await dialog.getByRole("status").getByText(/Локальная книга для умной полки/).waitFor();
  await dialog.getByRole("combobox", { name: "Сортировка", exact: true }).selectOption("title");
  assert.deepEqual(remoteRules, []);
  await dialog.getByRole("button", { name: "Сохранить", exact: true }).tap();
  const localReceipt = page.getByRole("status").filter({ hasText: "Сохранено на устройстве" });
  await localReceipt.getByRole("button", { name: "Открыть коллекцию", exact: true }).tap();
  const device = page.locator('[data-search-group="device"]');
  const server = page.locator('[data-search-group="server"]');
  await device.getByText(book.metadata.title, { exact: true }).waitFor();
  await server.getByText("Ожидает синхронизации", { exact: true }).waitFor();
  assert.deepEqual(remoteRules, []);

  const confirm = async () => {
    remoteQuery = saved.query;
    saved = { ...saved, sync_pending: false };
    revision++;
    await refreshStatus();
  };
  try {
    await confirm();
    await remoteStarted.promise;
    await server.getByText("Загружаем книги…", { exact: true }).waitFor();
    await device.getByText(book.metadata.title, { exact: true }).waitFor();
    timeoutResponse.resolve();
    await server.getByText("Сервер не успел ответить", { exact: true }).waitFor();
    await device.getByText(book.metadata.title, { exact: true }).waitFor();
    await server.getByRole("button", { name: "Повторить", exact: true }).tap();
    await server.getByText(remoteBook.metadata.title, { exact: true }).waitFor();
  } finally {
    timeoutResponse.resolve();
  }

  await page.getByRole("navigation", { name: "Основные разделы" }).getByRole("button", { name: "Коллекции", exact: true }).tap();
  const collection = page.locator(".collection-card").filter({ hasText: "Форматы на устройстве" });
  await collection.getByRole("button", { name: "Действия с коллекцией", exact: true }).tap();
  await page.getByRole("menuitem", { name: "Изменить коллекцию", exact: true }).tap();
  await dialog.getByRole("textbox", { name: "Название", exact: true }).fill("Сохранённые форматы");
  await value.selectOption("mobi");
  await dialog.getByRole("button", { name: "Сохранить", exact: true }).tap();
  await localReceipt.getByRole("button", { name: "Открыть коллекцию", exact: true }).tap();
  await device.getByText(editedBook.metadata.title, { exact: true }).waitFor();
  await server.getByText("Ожидает синхронизации", { exact: true }).waitFor();
  assert.equal(await server.getByText(remoteBook.metadata.title, { exact: true }).count(), 0);
  assert.equal(remoteRules.length, 2);

  await confirm();
  await server.getByText("Совпадений нет", { exact: true }).waitFor();
  assert.match(remoteRules.at(-1), /"value":"mobi"/);
  online = false;
  await refreshStatus();
  await server.getByText("Сервер недоступен", { exact: true }).waitFor();
  await page.getByRole("navigation", { name: "Основные разделы" }).getByRole("button", { name: "Коллекции", exact: true }).tap();
  await page.getByRole("button", { name: "Закрепить", exact: true }).tap();
  await page.getByRole("button", { name: "Открепить", exact: true }).waitFor();
  await page.getByRole("button", { name: "Сохранённые форматы", exact: true }).tap();
  await device.getByText(editedBook.metadata.title, { exact: true }).waitFor();
  await page.goto(`${android}/#home`);
  await page.reload();
  await page.locator("#home-collections").getByRole("button", { name: "Сохранённые форматы", exact: true }).tap();
  await device.getByText(editedBook.metadata.title, { exact: true }).waitFor();
  offlineWrites = false;
  online = true;
  await page.goto(`${android}/#collections`);
  await page.reload();
  await page.getByRole("button", { name: "Сохранённые форматы", exact: true }).tap();
  await device.getByText(editedBook.metadata.title, { exact: true }).waitFor();
  await server.getByText("Совпадений нет", { exact: true }).waitFor();
  assert.equal(saved.name, "Сохранённые форматы");
});

test("browser-21 Очередь метаданных показывает пропуски за пределами первой страницы", { timeout: 45000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const dir = join(temp, "missing-metadata");
  await mkdir(dir);
  await Promise.all(Array.from({ length: 63 }, (_, i) =>
    writeFile(join(dir, `Книга ${String(i + 1).padStart(2, "0")}.txt`), "Обычный текст без библиографического описания."),
  ));
  await page.getByRole("button", { name: "Подключить коллекцию", exact: true }).click();
  const dialog = page.getByRole("dialog");
  await dialog.locator("[name=name]").fill("Книги без описания");
  await dialog.getByRole("combobox", { name: "Тип источника" }).selectOption("files");
  await dialog.locator("[name=path]").fill(dir);
  await dialog.getByRole("button", { name: "Проверить источник", exact: true }).click();
  await dialog.getByRole("status").getByText("Источник проверен").waitFor();
  await dialog.getByRole("button", { name: "Подключить", exact: true }).click();
  await page.getByText("63 книги", { exact: true }).waitFor();
  await page.getByRole("button", { name: /Командная палитра/ }).click();
  await page.getByRole("button", { name: "Обложки и описания", exact: true }).click();
  await page.getByText("1–60 / 63", { exact: true }).waitFor();
  await page.getByRole("button", { name: "Далее", exact: true }).click();
  await page.getByText("61–63 / 63", { exact: true }).waitFor();
  assert.equal(await page.getByRole("button", { name: "Извлечь из файла", exact: true }).count(), 3);

  const backStarted = Promise.withResolvers();
  const releaseBack = Promise.withResolvers();
  let heldBack, jobCompleted = false;
  const metadataRequest = (request) => {
    const url = new URL(request.url());
    return url.pathname === "/api/v1/books" && url.searchParams.has("rules");
  };
  await page.route("**/api/v1/books?*", async (route) => {
    if (metadataRequest(route.request()) && !heldBack && Number(new URL(route.request().url()).searchParams.get("offset")) === 0) {
      heldBack = route.request();
      backStarted.resolve();
      await Promise.race([releaseBack.promise, delay(5000)]);
    }
    await route.fallback();
  });
  await page.route("**/api/v1/jobs", (route) => jobCompleted
    ? route.fulfill({ json: { items: [{ id: "metadata-scan", kind: "scan", state: "completed" }] } })
    : route.fallback());
  await page.getByRole("button", { name: "Назад", exact: true }).click();
  await backStarted.promise;
  const refresh = page.waitForRequest((request) => request !== heldBack && metadataRequest(request));
  jobCompleted = true;
  await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  const pageAfterJob = await refresh;
  releaseBack.resolve();
  assert.equal(new URL(pageAfterJob.url()).searchParams.get("offset") || "0", "0");
  await page.getByText("1–60 / 63", { exact: true }).waitFor();
});

test("browser-22 Кодировка TXT проверяется до сохранения и переживает перезапуск", { timeout: 45000 }, async (t) => {
  const { page, temp, restart } = await openLibrary(t);
  const title = "Текст без метки кодировки";
  const text = "Пример технического текста\n    строка  с  пробелами";
  const bytes = Buffer.from(text, "utf16le");
  const path = join(temp, `${title}.txt`);
  await writeFile(path, bytes);
  await page.getByRole("button", { name: "Подключить коллекцию", exact: true }).click();
  const dialog = page.getByRole("dialog");
  await dialog.locator("[name=name]").fill("Текстовые документы");
  await dialog.getByRole("combobox", { name: "Тип источника" }).selectOption("files");
  await dialog.locator("[name=path]").fill(path);
  await dialog.getByRole("button", { name: "Проверить источник", exact: true }).click();
  await dialog.getByRole("status").getByText("Источник проверен").waitFor();
  await dialog.getByRole("button", { name: "Подключить", exact: true }).click();
  const open = async () => {
    await page.locator(".book-card").getByText(title, { exact: true }).dblclick();
  };
  await open();
  await page.getByText("Не удалось открыть книгу", { exact: true }).waitFor();
  const encodingButton = page.getByRole("button", { name: "Кодировка TXT", exact: true });
  await encodingButton.click();
  await dialog.getByRole("combobox", { name: "Кодировка", exact: true }).selectOption("utf-16le");
  await dialog.getByRole("button", { name: "Предпросмотр текста", exact: true }).click();
  await dialog.locator("pre").waitFor();
  assert.equal(await dialog.locator("pre").textContent(), text);
  await dialog.getByRole("button", { name: "Отмена", exact: true }).click();
  await page.getByRole("button", { name: "Повторить", exact: true }).click();
  await page.getByText("Не удалось открыть книгу", { exact: true }).waitFor();
  await encodingButton.click();
  await dialog.getByRole("combobox", { name: "Кодировка", exact: true }).selectOption("utf-16le");
  await dialog.getByRole("button", { name: "Сохранить кодировку", exact: true }).click();
  assert.match(await (await readText(page)).innerText(), /Пример технического текста/);
  await restart();
  await open();
  assert.match(await (await readText(page)).innerText(), /Пример технического текста/);
  assert.deepEqual(await readFile(path), bytes);
});

test("browser-06 Заметки после замены книги сохраняют привязки до подтверждения", { timeout: 45000 }, async (t) => {
  const { page, temp, restart } = await openLibrary(t);
  const title = "Замена редакции";
  const unique = "Уникальный фрагмент новой главы";
  const repeated = "Повторившийся фрагмент";
  const path = join(temp, `${title}.fb2`);
  await writeFile(path, fb2Book(title, [[unique, repeated], ["Старая глава", repeated]]));
  await page.getByRole("button", { name: "Подключить коллекцию", exact: true }).click();
  const dialog = page.getByRole("dialog");
  await dialog.locator("[name=name]").fill("Источник для смены редакции");
  await dialog.getByRole("combobox", { name: "Тип источника" }).selectOption("files");
  await dialog.locator("[name=path]").fill(path);
  await dialog.getByRole("button", { name: "Проверить источник", exact: true }).click();
  await dialog.getByRole("status").getByText("Источник проверен").waitFor();
  await dialog.getByRole("button", { name: "Подключить", exact: true }).click();
  const book = await findBook(page, title);
  const bookID = encodeURIComponent(await book.getAttribute("data-book"));
  async function request(method, path, body) {
    const response = await page.request.fetch(new URL(`/api/v1${path}`, page.url()).href, {
      method,
      data: body,
      headers: { "X-LibreShelf-Client": "browser-test" },
    });
    assert.ok(response.ok(), `${method} ${path}: ${response.status()} ${await response.text()}`);
    return response.json();
  }
  const initial = await request("POST", `/books/${bookID}/open`, {});
  const privateText = "Личный текст остаётся после смены редакции";
  const existing = [];
  for (const [label, quote, kind, chapter, block] of [
    ["Однозначная заметка", unique, "note", 0, 0],
    ["Неоднозначная заметка", repeated, "note", 0, 1],
    ["Прежнее выделение", repeated, "highlight", 1, 1],
  ]) {
    existing.push(await request("POST", `/books/${bookID}/annotations`, {
      kind, title: label, text: privateText,
      position: { content_id: initial.content_id, chapter, block, quote },
    }));
  }
  await writeFile(path, fb2Book(title, [["Новая первая глава"], [`中🙂 ${unique}`, repeated, repeated]]));
  await restart();
  const notes = page.getByRole("navigation", { name: "Основные разделы" }).getByRole("button", { name: "Заметки", exact: true });
  const noteCard = (label) => page.locator(".annotation").filter({ has: page.getByRole("heading", { name: label, exact: true }) });
  await notes.click();
  await noteCard("Однозначная заметка").getByRole("button", { name: "Глава 1", exact: true }).click();
  const chapter = await readText(page);
  assert.match(await chapter.innerText(), /中🙂 Уникальный фрагмент новой главы/);
  assert.equal(await chapter.locator("mark").count(), 0, "Выделение старой версии не должно появляться поверх новой");
  await notes.click();
  await noteCard("Неоднозначная заметка").getByRole("button", { name: "Глава 1", exact: true }).click();
  await page.getByText("Нужно проверить место", { exact: true }).waitFor();
  assert.match(await (await readText(page)).innerText(), /中🙂 Уникальный фрагмент новой главы/);
  const before = await request("GET", `/books/${bookID}/annotations`);
  assert.deepEqual(before.items.find((a) => a.id === existing[1].id).position, existing[1].position);

  await page.getByRole("button", { name: "Привязать к текущему месту", exact: true }).click();
  await dialog.getByRole("button", { name: "Привязать", exact: true }).click();
  await page.getByText("Место заметки обновлено", { exact: true }).waitFor();
  const after = await request("GET", `/books/${bookID}/annotations`);
  const manual = after.items.find((a) => a.id === existing[1].id);
  assert.notEqual(manual.position.content_id, initial.content_id);
  assert.equal(manual.position.chapter, 1);
  assert.equal(manual.text, privateText);
});

test("browser-pdf-ocr Запускает и возобновляет OCR, затем открывает найденное слово", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t);
  const languages = ["ru", "en", "ru+en"];
  const starts = [];
  let bookID, contentID, job, cancelled = false, ready = false;
  let guest = false, guestOCRRequests = 0;
  await page.route(/\/api\/v1\/books\/[^/]+\/ocr\?/, async (route) => {
    if (guest) {
      guestOCRRequests++;
      return route.fulfill({ status: 403 });
    }
    const request = route.request();
    const url = new URL(request.url());
    assert.equal(url.pathname, `/api/v1/books/${bookID}/ocr`);
    contentID ||= url.searchParams.get("content_id");
    assert.match(contentID, /^sha256:[a-f0-9]{64}$/);
    assert.equal(url.searchParams.get("content_id"), contentID);
    if (request.method() === "POST") {
      const body = request.postDataJSON();
      assert.equal(body.content_id, contentID);
      starts.push(body.language);
      job = { id: String(starts.length), state: "running", processed: 1, total: 2 };
    } else if (request.method() === "DELETE") {
      assert.equal(job.state, "running");
      job.state = "cancelled";
      cancelled = true;
    }
    await route.fulfill({ json: { languages, job, ready } });
  });
  await page.route("**/api/v1/reader/*/search?*", (route) => {
    const query = new URL(route.request().url()).searchParams;
    assert.equal(query.get("ocr"), ready ? "true" : null);
    return route.fulfill({ json: { items: ready && query.get("q") === "Маяк"
      ? [{ chapter: 1, block: 0, offset: 0, text: "Маяк над морем" }] : [] } });
  });
  await page.route(/\/api\/v1\/reader\/[^/]+\/pages\/2\/text(?:\?|$)/, (route) => {
    assert.equal(new URL(route.request().url()).searchParams.get("ocr"), ready ? "true" : null);
    return route.fulfill({
      json: ready ? { page: 2, chapter: 1, width: 200, height: 300, blocks: ["Маяк над морем"], words: [
        { text: "Маяк", x_min: 20, x_max: 60, y_min: 20, y_max: 30, block: 0, offset: 0 },
      ] } : { words: [] },
    });
  });
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Импортировать файлы", exact: true }).click();
  await (await chooser).setFiles(fileURLToPath(new URL("../../tests/testdata/scanned-two-pages.pdf", import.meta.url)));
  const card = page.locator(".book-card").first();
  await card.waitFor();
  bookID = await card.getAttribute("data-book");
  await card.press("Enter");
  await page.locator('button[data-action="reader-ocr"]').click();
  const ocr = page.locator("#reader-ocr");
  const language = ocr.getByRole("combobox", { name: "Язык распознавания" });
  assert.equal(await language.inputValue(), "ru");
  const reopenOCR = async () => {
    await page.getByRole("button", { name: "Вернуться в библиотеку", exact: true }).click();
    await card.press("Enter");
    await page.locator('button[data-action="reader-ocr"]').click();
  };
  await language.selectOption("ru+en");
  await ocr.getByRole("button", { name: "Распознать скан" }).click();
  await ocr.getByText("1 / 2", { exact: true }).waitFor();
  await ocr.getByRole("button", { name: "Отменить распознавание" }).click();
  await ocr.getByText("Распознавание отменено", { exact: true }).waitFor();
  assert.equal(cancelled, true);
  await reopenOCR();
  await ocr.getByText("Распознавание отменено", { exact: true }).waitFor();
  assert.equal(await language.inputValue(), "ru+en");
  await ocr.getByRole("button", { name: "Продолжить распознавание" }).click();
  await ocr.getByText("1 / 2", { exact: true }).waitFor();
  assert.deepEqual(starts, ["ru+en", "ru+en"]);
  job = { ...job, state: "completed", processed: 2 };
  ready = true;
  await ocr.getByText("Распознанный текст доступен в поиске", { exact: true }).waitFor();
  await page.getByRole("searchbox", { name: "Поиск в книге", exact: true }).fill("Маяк");
  await page.getByRole("button", { name: /Страница 2.*Маяк над морем/u }).click();
  await page.locator("#pdf-page-image[alt='Страница 2']").waitFor();
  await page.locator(".pdf-word.pdf-search-hit").getByText("Маяк", { exact: true }).waitFor();

  await language.selectOption("ru");
  await ocr.getByRole("button", { name: "Распознать скан" }).click();
  await ocr.getByText("1 / 2", { exact: true }).waitFor();
  await page.getByRole("button", { name: "Закладки и заметки", exact: true }).click();
  await ocr.waitFor({ state: "hidden" });
  const searchRefreshed = page.waitForRequest((request) => new URL(request.url()).pathname.endsWith("/search"));
  job = { ...job, state: "completed", processed: 2 };
  await searchRefreshed;
  await ocr.waitFor({ state: "hidden" });
  assert.equal(await page.locator("#pdf-page-image").getAttribute("alt"), "Страница 2");

  languages.splice(0, languages.length, "en");
  await reopenOCR();
  assert.equal(await language.inputValue(), "en");

  guest = true;
  await page.route("**/api/v1/settings", async (route) => {
    const response = await route.fetch();
    return route.fulfill({ response, headers: { ...response.headers(), "X-LibreShelf-Access": "lan-reader" } });
  });
  await page.route(`**/api/v1/books/${bookID}/open`, async (route) => {
    const response = await route.fetch();
    return route.fulfill({ response, json: { ...await response.json(), ocr_ready: true } });
  });
  const guestReader = new URL(page.url());
  guestReader.searchParams.set("book", bookID);
  guestReader.searchParams.set("page", "1");
  await page.goto(guestReader.href);
  await page.getByRole("searchbox", { name: "Поиск в книге", exact: true }).fill("Маяк");
  await page.getByRole("button", { name: /Страница 2.*Маяк над морем/u }).click();
  await page.locator(".pdf-word.pdf-search-hit").getByText("Маяк", { exact: true }).waitFor();
  assert.equal(await page.locator("#pdf-page-image").getAttribute("alt"), "Страница 2");
  assert.equal(await page.locator('[data-action="reader-mode"][data-mode="text"]').isDisabled(), true);
  assert.equal(await page.locator("#reader-ocr,[data-action=reader-ocr]").count(), 0);
  assert.equal(guestOCRRequests, 0);
});

test("browser-10 Прямая ссылка открывает физическую страницу скана", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t);
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Импортировать файлы", exact: true }).click();
  await (await chooser).setFiles(fileURLToPath(new URL("../../tests/testdata/scanned-two-pages.pdf", import.meta.url)));
  const card = page.locator(".book-card").first();
  await card.waitFor({ state: "visible" });
  const url = new URL(page.url());
  url.searchParams.set("book", await card.getAttribute("data-book"));
  url.searchParams.set("page", "2");
  await page.goto(url.href);
  const image = page.locator("#pdf-page-image");
  await image.waitFor({ state: "visible" });
  await page.waitForFunction(() => document.querySelector("#pdf-page-image")?.naturalWidth > 0);
  assert.equal(await image.getAttribute("alt"), "Страница 2");
  assert.match(await image.getAttribute("src"), /\/pages\/2\?/);
  assert.equal(await page.getByRole("searchbox", { name: "Поиск в книге", exact: true }).isDisabled(), true);
  if (!(await page.locator("#reader-toc").isVisible())) {
    await page.getByRole("button", { name: "Оглавление", exact: true }).click();
  }
  await page.locator('.pdf-thumbs [data-page="2"].active').waitFor();
  assert.equal(await page.locator(".pdf-outline").count(), 0);
  url.searchParams.set("page", "0");
  await page.goto(url.href);
  await page.getByText("Некорректная ссылка на книгу", { exact: true }).waitFor();
  assert.equal(await page.locator("#pdf-page-image").count(), 0);
});

test("browser-pdf-outline Вложенный раздел открывает физическую страницу и сохраняет позицию", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 360, height: 680 }, isMobile: true, hasTouch: true });
  await page.getByRole("button", { name: "Действия каталога", exact: true }).tap();
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("menuitem", { name: "Импортировать файлы", exact: true }).tap();
  const buffer = await readFile(new URL("../../format/pdf/testdata/outline.pdf", import.meta.url));
  const destination = "/Dest [3 0 R /Fit]";
  const offset = buffer.indexOf(destination);
  assert.ok(offset > 0);
  buffer.fill(32, offset, offset + destination.length);
  await (await chooser).setFiles({ name: "outline.pdf", mimeType: "application/pdf", buffer });
  const card = page.locator(".book-card").first();
  await card.waitFor({ state: "visible" });
  const url = new URL(page.url());
  const id = await card.getAttribute("data-book");
  url.searchParams.set("book", id);
  await page.goto(url.href);
  await page.getByLabel("Инструменты чтения", { exact: true }).tap();
  await page.getByRole("button", { name: "Оглавление", exact: true }).tap();
  const outline = page.getByRole("navigation", { name: "Оглавление" });
  const parent = outline.locator(".toc-group").getByText("Intro", { exact: true });
  const child = outline.getByRole("button", { name: "Вложенный раздел", exact: true });
  assert.ok(await child.evaluate((el) => parseInt(getComputedStyle(el).paddingInlineStart)) >
    await parent.evaluate((el) => parseInt(getComputedStyle(el).paddingInlineStart)));
  const saved = page.waitForResponse((response) =>
    response.request().method() === "PATCH" && response.url().endsWith(`/api/v1/books/${id}/state`) &&
    response.request().postDataJSON()?.position?.page === 3);
  await child.tap();
  await page.locator("#reader-toc").waitFor({ state: "hidden" });
  await page.locator('#pdf-page-image[alt="Страница 3"]').waitFor();
  assert.ok((await saved).ok());
  await page.reload();
  await page.locator('#pdf-page-image[alt="Страница 3"]').waitFor();
});

test("browser-13 Браузер и настоящий TUI продолжают работу с одним профилем", { timeout: 60000 }, async (t) => {
  const { page, temp, whileStopped } = await openLibrary(t);
  const title = "Межклиентская Передача";
  const passage = "HANDOFF353";
  const noteTitle = "ПроверкаПередачи";
  const edited = "Заметка после редактирования в TUI";
  const path = join(temp, `${title}.fb2`);
  await writeFile(path, `<?xml version="1.0" encoding="utf-8"?><FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0"><description><title-info><book-title>${title}</book-title><lang>ru</lang></title-info></description><body><section><title><p>Первый раздел</p></title><p>Чтение начинается здесь.</p></section><section><title><p>Раздел передачи</p></title><p>${passage}</p></section></body></FictionBook>`);
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Импортировать файлы", exact: true }).click();
  await (await chooser).setFiles(path);
  const card = await findBook(page, title);
  const bookID = await card.getAttribute("data-book");
  await card.press("Enter");
  const positionSaved = page.waitForResponse((response) => {
    const request = response.request();
    return response.ok() && request.method() === "PATCH"
      && new URL(response.url()).pathname === `/api/v1/books/${bookID}/state`
      && request.postDataJSON()?.position?.chapter === 1;
  });
  await page.locator(".reader-toc").getByRole("button", { name: "Раздел передачи", exact: true }).click();
  const chapter = () => page.frameLocator("#book-frame").getByText(passage, { exact: true });
  await chapter().waitFor();
  await page.locator(".reader-aside").getByRole("button", { name: "Заметки", exact: true }).click();
  await page.getByRole("button", { name: "Новая заметка", exact: true }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("textbox", { name: "Заголовок", exact: true }).fill(noteTitle);
  await dialog.getByRole("textbox", { name: "Заметка", exact: true }).fill("Заметка из браузера");
  await dialog.getByRole("button", { name: "Сохранить", exact: true }).click();
  await page.locator(".reader-aside").getByText(noteTitle, { exact: true }).waitFor();
  assert.equal((await (await positionSaved).json()).state.position.chapter, 1);

  const exported = await whileStopped(async (profile) => {
    const path = fileURLToPath(new URL("../../tests/e2e/tui/handoff.py", import.meta.url));
    const result = await runCLI("python3", ["-B", path, binary, profile, title, passage, noteTitle, edited, join(temp, "terminal-notes.json")], { timeout: 35000 });
    return JSON.parse(result.stdout);
  });
  assert.equal(exported.book_id, bookID);
  assert.equal(exported.position.chapter, 1);
  assert.equal(exported.text, edited);

  await (await findBook(page, title)).press("Enter");
  await chapter().waitFor();
  await page.locator(".reader-aside").getByRole("button", { name: "Заметки", exact: true }).click();
  await page.locator(".reader-aside").getByText(edited, { exact: true }).waitFor();
});

test("browser-25 Колесо в ридере прокручивает текст и переходит только через край главы", { timeout: 45000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const title = "Переход колесом между главами";
  const path = join(temp, `${title}.fb2`);
  const markers = ["Начало короткой главы", "Вторая короткая глава", "Начало длинной главы", "Четвёртая глава"];
  const firstEnd = "Последний абзац первой главы";
  await writeFile(path, fb2Book(title, [
    [markers[0], firstEnd],
    [markers[1]],
    [markers[2], ...Array.from({ length: 110 }, (_, index) => `Абзац ${index + 1}. Длинный раздел можно прокручивать колесом внутри окна чтения.`)],
    [markers[3]],
  ]));
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Импортировать файлы", exact: true }).click();
  await (await chooser).setFiles(path);
  await (await findBook(page, title)).press("Enter");

  const iframe = page.locator("#book-frame");
  const text = page.frameLocator("#book-frame");
  const footer = page.locator(".reader-footer .position");
  const waitChapter = async (number) => {
    await page.waitForFunction((marker) => {
      const doc = document.querySelector("#book-frame")?.contentDocument;
      return !!doc && [...doc.querySelectorAll("[data-ls-block]")].some((block) => block.textContent === marker);
    }, markers[number - 1]);
    assert.match(await footer.innerText(), new RegExp(`Глава ${number} / 4`));
  };
  const wheel = async (delta) => {
    const box = await iframe.boundingBox();
    assert.ok(box, "iframe книги виден");
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    await page.mouse.wheel(0, delta);
  };

  await waitChapter(1);
  assert.ok(await iframe.evaluate((frame) => {
    const scroll = frame.contentDocument.scrollingElement;
    return scroll.scrollHeight - scroll.clientHeight <= 1;
  }), "первая глава помещается целиком");
  await wheel(1800);
  await waitChapter(2);
  await wheel(-700);
  await waitChapter(1);

  // Прогон воспроизводит один непрерывный жест независимо от задержек между вызовами Playwright.
  await page.evaluate(() => {
    const started = performance.now();
    performance.now = () => started;
  });
  await wheel(1800);
  for (const delta of [930, 810, 690, 570, 450, 330]) await page.mouse.wheel(0, delta);
  await waitChapter(2);
  await iframe.evaluate((frame) => {
    const doc = frame.contentDocument;
    doc.documentElement.dataset.testWheels = "0";
    doc.addEventListener("wheel", (event) => {
      if (event.isTrusted && event.deltaY > 0) doc.documentElement.dataset.testWheels++;
    }, { capture: true });
  });
  for (const delta of [240, 160, 100, 60]) await page.mouse.wheel(0, delta);
  await page.waitForFunction(() => document.querySelector("#book-frame")?.contentDocument?.documentElement.dataset.testWheels === "4");
  assert.match(await footer.innerText(), /Глава 2 \/ 4/, "инерция не перелистывает вторую главу");
  await page.evaluate(() => { delete performance.now; });
  await wheel(-700);
  await waitChapter(1);
  assert.ok(await text.getByText(firstEnd, { exact: true }).evaluate((paragraph) => {
    const box = paragraph.getBoundingClientRect();
    return box.top >= 0 && box.bottom <= paragraph.ownerDocument.documentElement.clientHeight;
  }), "конец предыдущей короткой главы виден");

  const next = page.locator(".reader-toolbar").getByRole("button", { name: "Следующая", exact: true });
  await next.click();
  await waitChapter(2);
  await next.click();
  await waitChapter(3);
  await wheel(320);
  await page.waitForFunction(() => {
    const scroll = document.querySelector("#book-frame")?.contentDocument?.scrollingElement;
    return scroll && scroll.scrollTop > 100 && scroll.scrollHeight - scroll.clientHeight - scroll.scrollTop > 300;
  });
  assert.match(await footer.innerText(), /Глава 3 \/ 4/, "колесо внутри длинной главы прокручивает текст");

  await next.click();
  await waitChapter(4);
  await wheel(-700);
  await waitChapter(3);
  await page.waitForFunction(() => {
    const scroll = document.querySelector("#book-frame")?.contentDocument?.scrollingElement;
    if (!scroll) return false;
    const maximum = scroll.scrollHeight - scroll.clientHeight;
    return maximum > 800 && Math.abs(maximum - scroll.scrollTop) <= 2;
  });
});

test("browser-26 Состояние коллекции различает файлы, источники и метаданные", { timeout: 45000 }, async (t) => {
  const { page, temp, restart } = await openLibrary(t);
  const directory = join(temp, "health-source");
  const title = "Книга проверки состояния";
  await mkdir(directory);
  await writeFile(join(directory, `${title}.txt`), `${title}\n\nФайл доступен при первой проверке.`);
  await page.getByRole("button", { name: "Подключить коллекцию", exact: true }).click();
  const dialog = page.getByRole("dialog");
  await dialog.locator('[name="name"]').fill("Источник проверки");
  await dialog.getByRole("combobox", { name: "Тип источника" }).selectOption("files");
  await dialog.locator('[name="path"]').fill(directory);
  await dialog.getByRole("button", { name: "Проверить источник", exact: true }).click();
  await dialog.getByText(/Источник проверен/).waitFor();
  await dialog.getByRole("button", { name: "Подключить", exact: true }).click();
  const bookID = await (await findBook(page, title)).getAttribute("data-book");
  await page.waitForFunction(async () => {
    const result = await fetch("/api/v1/sources");
    return result.ok && (await result.json()).items.some((source) => source.health === "online");
  });

  const health = page.getByRole("button", { name: "Состояние коллекции", exact: true });
  const card = (status) => page.locator(`[data-action="health-filter"][data-value="${status}"]`);
  const value = (status) => card(status).locator(".stat-value");
  await drawerToggle(page).click();
  await health.click();
  await value("missing").filter({ hasText: /^0$/ }).waitFor();
  assert.equal(await value("unverified").textContent(), "0");
  await value("offline").filter({ hasText: /^0$/ }).waitFor();

  await rename(directory, join(temp, "moved-health-source"));
  await page.getByRole("button", { name: "Проверить источники", exact: true }).click();
  await value("offline").filter({ hasText: /^1$/ }).waitFor();
  assert.equal(await value("missing").textContent(), "0");
  const response = await page.request.get(new URL(`/api/v1/books/${bookID}`, page.url()).href);
  assert.ok(response.ok());
  assert.equal((await response.json()).availability, "present");
  await card("offline").click();
  await page.locator(".source-card").getByText("Недоступен", { exact: true }).waitFor();

  await restart();
  await drawerToggle(page).click();
  await health.click();
  await card("offline").getByText("Ещё не проверено в этом запуске: 2", { exact: true }).waitFor();
  assert.equal(await value("offline").textContent(), "0");
  await page.getByRole("button", { name: "Показать книги с пропусками", exact: true }).click();
  await page.getByRole("heading", { name: "Обложки и описания", exact: true }).waitFor();
  await page.getByRole("heading", { name: title, exact: true }).waitFor();
});

test("browser-27 Сигнал чтения прекращается при возврате из ридера", { timeout: 35000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const title = "Окно чтения";
  const path = join(temp, `${title}.fb2`);
  await writeFile(path, fb2Book(title, [["Чтение в окне с фокусом."]]));
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Импортировать файлы", exact: true }).click();
  await (await chooser).setFiles(path);
  const isJobPoll = (request) => new URL(request.url()).pathname === "/api/v1/jobs" && request.method() === "GET";
  await (await findBook(page, title)).press("Enter");
  await readText(page);
  await page.waitForRequest((request) => isJobPoll(request) && request.headers()["x-libreshelf-activity"] === "reading");
  await page.getByRole("button", { name: "Вернуться в библиотеку", exact: true }).click();
  await catalogSearch(page).waitFor();
  const poll = await page.waitForRequest(isJobPoll);
  assert.equal(poll.headers()["x-libreshelf-activity"], undefined);
});

test("browser-28 Последний переход по истории открывает нужную книгу при сохранении позиции", { timeout: 35000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const titles = ["Книга с сохранением", "Промежуточная книга", "Последняя книга истории"];
  const marker = "Текст последней книги истории";
  const files = [];
  for (const [index, title] of titles.entries()) {
    const file = join(temp, `${title}.fb2`);
    const paragraphs = index === 0
      ? Array.from({ length: 100 }, (_, i) => `Абзац ${i + 1}. Позиция сохраняется во время перехода.`)
      : [index === 2 ? marker : "Текст промежуточной книги"];
    await writeFile(file, fb2Book(title, [paragraphs]));
    files.push(file);
  }
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Импортировать файлы", exact: true }).click();
  await (await chooser).setFiles(files);
  const ids = [];
  for (const title of titles) ids.push(await (await findBook(page, title)).getAttribute("data-book"));
  const [current, intermediate, latest] = ids;
  await (await findBook(page, titles[0])).press("Enter");
  await readText(page);
  await page.frameLocator("#book-frame").locator("[data-ls-block]").last().waitFor();

  const saved = Promise.withResolvers();
  const releaseSave = Promise.withResolvers();
  await page.route(`**/api/v1/books/${current}/state`, async (route) => {
    if (route.request().method() === "PATCH") {
      saved.resolve(route.request().postDataJSON());
      await releaseSave.promise;
    }
    await route.continue();
  });
  try {
    const box = await page.locator("#book-frame").boundingBox();
    assert.ok(box);
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    await page.mouse.wheel(0, 960);
    await page.waitForFunction(() => document.querySelector("#book-frame")?.contentDocument?.scrollingElement?.scrollTop > 200);

    // Две записи истории позволяют повторить переход до завершения одного реального PATCH.
    await page.evaluate(([current, intermediate, latest]) => {
      history.replaceState({ view: "reader", bookID: latest }, "", "#reader");
      history.pushState({ view: "reader", bookID: intermediate }, "", "#reader");
      history.pushState({ view: "reader", bookID: current }, "", "#reader");
    }, ids);
    await page.goBack();
    await page.waitForFunction((id) => history.state?.bookID === id, intermediate);
    assert.ok((await saved.promise).position.block > 0);
    await page.goBack();
    await page.waitForFunction((id) => history.state?.bookID === id, latest);
  } finally {
    releaseSave.resolve();
  }

  const text = page.frameLocator("#book-frame").getByText(marker, { exact: true });
  const errors = page.locator(".toast.error .toast-text");
  await Promise.race([text.waitFor(), errors.first().waitFor()]);
  assert.deepEqual(await errors.allTextContents(), []);
  await text.waitFor();
});

test("browser-30 Выход во время открытия закрывает полученную сессию", { timeout: 35000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const title = "Книга с задержанными сведениями";
  const marker = "Текст книги после повторного открытия.";
  const file = join(temp, `${title}.fb2`);
  await writeFile(file, fb2Book(title, [[marker]]));
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Импортировать файлы", exact: true }).click();
  await (await chooser).setFiles(file);
  const book = await findBook(page, title);
  const id = await book.getAttribute("data-book");
  const releaseMetadata = Promise.withResolvers();
  await page.route(`**/api/v1/books/${id}`, async (route) => {
    await releaseMetadata.promise;
    await route.continue();
  }, { times: 1 });
  const opened = page.waitForResponse((response) => new URL(response.url()).pathname === `/api/v1/books/${id}/open`);
  try {
    await book.press("Enter");
    await page.getByRole("button", { name: "Отменить", exact: true }).waitFor();
    const { id: session } = await (await opened).json();
    const closed = page.waitForResponse((response) => new URL(response.url()).pathname === `/api/v1/reader/${session}` && response.request().method() === "DELETE");
    await page.getByRole("navigation", { name: "Основные разделы" }).getByRole("button", { name: "Библиотека", exact: true }).click();
    await catalogSearch(page).waitFor();
    releaseMetadata.resolve();
    assert.ok((await closed).ok());
  } finally {
    releaseMetadata.resolve();
  }
  await book.press("Enter");
  await page.frameLocator("#book-frame").getByText(marker, { exact: true }).waitFor();
  assert.equal(await page.locator(".toast.error").count(), 0);
});

test("browser-29 Фрагмент доступен без аннотации и открытия ридера", { timeout: 35000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const title = "Книга без аннотации";
  const file = join(temp, `${title}.fb2`);
  await writeFile(file, fb2Book(title, [["Начало &lt;главы&gt; из локального файла."]]));
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Импортировать файлы", exact: true }).click();
  await (await chooser).setFiles(file);
  await (await findBook(page, title)).getByText(title, { exact: true }).click();
  const inspector = page.getByRole("complementary", { name: "Сведения о книге" });
  await inspector.getByRole("button", { name: "Показать фрагмент", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Фрагмент из книги" });
  await dialog.getByText("Начало <главы> из локального файла.", { exact: true }).waitFor();
  assert.equal(await page.locator("#book-frame").count(), 0);
  await dialog.getByRole("button", { name: "Закрыть", exact: true }).click();
  await inspector.getByText("Обложка по шаблону", { exact: true }).waitFor();
});

test("browser-31 Главная и каталог помещаются в узкое окно", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t);
  const origin = new URL(page.url()).origin;
  const title = "Фолиант " + "ДлинноеНазваниеБезПробела".repeat(8);
  const shelfName = "Закреплённая полка " + "ДлинноеИмяПолки".repeat(10);
  const text = "Строка для проверки открытия с главной.";
  const request = async (method, path, body) => {
    const form = body instanceof FormData;
    const response = await fetch(`${origin}/api/v1${path}`, {
      method,
      headers: { "X-LibreShelf-Client": "browser-31", ...(body && !form ? { "Content-Type": "application/json" } : {}) },
      body: form || !body ? body : JSON.stringify(body),
      signal: AbortSignal.timeout(5000),
    });
    assert.ok(response.ok, `${method} ${path}: ${response.status}`);
    return response.json();
  };
  const waitJob = async (job) => {
    const deadline = Date.now() + 6000;
    for (;;) {
      const current = (await request("GET", "/jobs")).items.find((item) => item.id === job.id);
      if (current.state === "completed") return;
      assert.ok(Date.now() < deadline && ["queued", "running"].includes(current.state), "Подготовка книги должна завершиться");
      await delay(35);
    }
  };
  const upload = new FormData();
  upload.append("files", new Blob([fb2Book(title, [[text]])]), "long-title.fb2");
  await waitJob((await request("POST", "/imports", upload)).job);
  const imported = (await request("GET", "/books?limit=1")).items[0];
  await waitJob(await request("POST", `/books/${imported.id}/enrich`, {}));
  const shelf = await request("POST", "/collections", { name: shelfName });
  const settings = await request("GET", "/settings");
  settings.library.start_screen = "home";
  settings.library.pinned_shelves = [shelf.id];
  await request("PUT", "/settings", settings);
  await page.reload();

  const widths = [320, 375, 390];
  const book = page.locator(".home-books").getByRole("button", { name: title, exact: true }).first();
  const pinned = page.locator(".home-books").getByRole("button", { name: shelfName, exact: true });
  await book.waitFor();
  await pinned.waitFor();
  for (const width of widths) {
    await page.setViewportSize({ width, height: 844 });
    const controls = await page.locator(".home-books > button").evaluateAll((buttons) => buttons.map((button) => {
      const label = button.querySelector("span");
      const { left, right } = button.getBoundingClientRect();
      const panel = button.closest(".panel").getBoundingClientRect();
      return { left, right, panelLeft: panel.left, panelRight: panel.right, scrollWidth: label.scrollWidth, labelWidth: label.clientWidth };
    }));
    for (const { left, right, panelLeft, panelRight, scrollWidth, labelWidth } of controls) {
      assert.ok(left >= panelLeft && right <= Math.min(width, panelRight) + 1, `На ширине ${width}px кнопка должна оставаться внутри панели`);
      assert.ok(scrollWidth <= labelWidth + 1, `На ширине ${width}px название должно быть видно целиком`);
    }
  }
  await book.click();
  await page.frameLocator("#book-frame").getByText(text, { exact: true }).waitFor();
  await page.getByRole("button", { name: "Вернуться в библиотеку" }).click();
  await catalogSearch(page).waitFor();

  const toolbar = page.locator(".catalog-toolbar");
  const actions = toolbar.getByRole("button", { name: "Действия каталога", exact: true });
  for (const width of widths) {
    await page.setViewportSize({ width, height: 844 });
    await actions.waitFor();
    const layout = await page.waitForFunction((width) => {
      const element = document.querySelector(".catalog-toolbar");
      const searchWidth = element?.querySelector("#catalog-search")?.getBoundingClientRect().width;
      if (innerWidth !== width || !(searchWidth > 180)) return false;
      const outer = element.getBoundingClientRect();
      const outside = [...element.querySelectorAll("button,select,input")].filter((control) => {
        const rect = control.getBoundingClientRect();
        return rect.width > 0 && (rect.left < outer.left - 1 || rect.right > outer.right + 1);
      }).map((control) => control.getAttribute("aria-label") || control.outerHTML);
      return { outside, searchWidth };
    }, width, { timeout: 4000 });
    const geometry = await layout.jsonValue();
    assert.deepEqual(geometry.outside, [], `На ширине ${width}px действия каталога должны помещаться в панель`);
    assert.ok(geometry.searchWidth > 180, `На ширине ${width}px поле должно вмещать поисковый запрос`);
  }
  await catalogSearch(page).fill("Фолиант");
  await page.locator(".book-card").getByText(title, { exact: true }).waitFor();
  await actions.click();
  await page.getByRole("menuitem", { name: "Список", exact: true }).click();
  await page.locator(".book-list [data-book]").getByText(title, { exact: true }).waitFor();
  await drawerToggle(page).click();
  const drawer = page.locator(".sidebar.drawer-open");
  await drawer.getByRole("button", { name: "Авторы и серии" }).waitFor();
  await drawer.getByRole("button", { name: "Закрыть", exact: true }).click();
  await page.setViewportSize({ width: 1550, height: 980 });
  assert.equal(await catalogSearch(page).inputValue(), "Фолиант");
  await page.locator(".book-list [data-book]").getByText(title, { exact: true }).waitFor();
});

test("browser-catalog-scale Масштаб каталога и обложки в списке доступны на узком экране", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 390, height: 800 }, isMobile: true, hasTouch: true });
  const title = "Фолиант " + "НеобычайноДлинноеНазваниеБезПробела".repeat(7);
  const author = "ДлинноеИмяАвтораБезПробела".repeat(10);
  const imported = await page.request.post(new URL("/api/v1/imports/books", page.url()).href, {
    headers: { "X-LibreShelf-Client": "web" },
    multipart: { files: { name: "catalog-size.fb2", mimeType: "application/xml",
      buffer: Buffer.from(fb2Book(title, [["Текст проверочной книги."]])
        .replace("<title-info>", `<title-info><author><first-name>${author}</first-name></author>`)) } },
  });
  assert.ok(imported.ok());
  const filteredPage = page.waitForResponse((response) => {
    const url = new URL(response.url());
    return url.pathname === "/api/v1/books" && url.searchParams.get("q") === title && response.ok();
  });
  const card = await findBook(page, title);
  await filteredPage;
  await page.locator('.catalog-scroll[aria-busy="false"]').waitFor();
  const scale = page.getByRole("slider", { name: "Размер обложек" });
  const toggle = page.getByRole("button", { name: "Размер обложек" });
  const measure = (element) => element.evaluateAll(([book]) => {
    if (!book) return { width: 0, cover: 0, fits: false };
    const rect = book.getBoundingClientRect();
    const catalog = book.closest(".catalog-scroll");
    const children = [...book.querySelectorAll("img, .book-title, .list-title, button")];
    const fits = document.documentElement.scrollWidth === innerWidth &&
      catalog.scrollWidth <= catalog.clientWidth &&
      children.every((child) => {
        const box = child.getBoundingClientRect();
        return !box.width || (box.left >= rect.left - 1 && box.right <= rect.right + 1);
      });
    return { width: rect.width, fits, cover: book.querySelector(".list-cover")?.getBoundingClientRect().width || 0 };
  });
  let previousWidths;
  for (const width of [320, 390, 1550]) {
    await page.setViewportSize({ width, height: 800 });
    if (width < 600) await toggle.tap();
    const widths = [];
    for (const limit of [125, 230]) {
      if (width < 600) {
        await scale.waitFor({ state: "visible" });
        const { width, height } = await scale.evaluate((element) => element.getBoundingClientRect().toJSON());
        await scale.tap({ position: { x: limit === 125 ? 2 : width - 2, y: height / 2 } });
      } else await scale.press(limit === 125 ? "Home" : "End");
      assert.equal(await scale.inputValue(), String(limit));
      const geometry = await measure(card);
      assert.ok(geometry.width > 0 && geometry.fits);
      widths.push(geometry.width);
    }
    assert.ok(widths[1] > widths[0] && widths[1] <= width);
    if (width < 600) {
      await page.keyboard.press("Escape");
      await scale.waitFor({ state: "hidden" });
    } else previousWidths = widths;
  }
  await page.reload();
  await card.waitFor();
  assert.equal(await scale.inputValue(), "230");
  assert.ok(Math.abs((await measure(card)).width - previousWidths[1]) < 1);
  await page.setViewportSize({ width: 320, height: 800 });
  await page.getByRole("button", { name: "Действия каталога" }).tap();
  await page.getByRole("menuitem", { name: "Список", exact: true }).tap();
  const row = page.locator(".book-list tr[data-book]");
  const cover = row.locator(".list-cover");
  await cover.waitFor();
  await page.waitForFunction(() => document.querySelector(".list-cover")?.naturalWidth > 0);
  const enlarged = (await measure(row)).cover;
  await toggle.tap();
  await scale.press("Home");
  const compact = await measure(row);
  assert.ok(compact.cover > 0 && compact.cover < enlarged);
  assert.equal(await row.locator(".list-title").getAttribute("title"), title);
  assert.equal(await row.locator(".list-author").getAttribute("title"), author);
  assert.ok(compact.fits);
});

test("browser-reader-kazakh Қазақша оқу, мазмұн, іздеу және оқу баптаулары", { timeout: 35000 }, async (t) => {
  const { page, temp, whileStopped } = await openLibrary(t, {
    locale: "kk-KZ", viewport: { width: 320, height: 760 }, hasTouch: true,
  });
  const title = "Таңғы жарық";
  const opening = "Тұманды таң";
  const chapter = "Ашық аспан";
  const first = "Өзеннің жағасында тұман қалықтады.";
  const second = "Көкжиектен күн сәулесі көрінді.";
  const file = join(temp, title + ".fb2");
  await writeFile(file, fb2Book(title, [[first], [second]])
    .replace("<lang>ru</lang>", "<lang>kk</lang>")
    .replace("<section><p>" + first, "<section><title><p>" + opening + "</p></title><p>" + first)
    .replace("<section><p>" + second, "<section><title><p>" + chapter + "</p></title><p>" + second));
  await whileStopped((data) => runCLI(binary, ["import", "--data", data, "--path", file]));
  const card = page.locator(".book-card, .book-list tr[data-book]").filter({ hasText: title });
  const bookID = await card.getAttribute("data-book");
  await card.press("Enter");
  const reader = page.locator(".reader-shell");
  const book = page.frameLocator("#book-frame");
  await book.getByText(first, { exact: true }).waitFor();
  assert.equal(await page.locator("html").getAttribute("lang"), "kk");
  const menu = reader.locator(".reader-tools");
  const tool = async (name) => {
    if ((await menu.getAttribute("open")) === null) await menu.getByLabel("Оқу құралдары", { exact: true }).tap();
    await menu.getByRole("button", { name, exact: true }).tap();
  };
  await tool("Мазмұны");
  await page.locator("#reader-toc").getByRole("button", { name: chapter, exact: true }).tap();
  await book.getByText(second, { exact: true }).waitFor();
  await reader.getByRole("button", { name: "Алдыңғы", exact: true }).tap();
  await book.getByText(first, { exact: true }).waitFor();

  await tool("Кітаптан іздеуді ашу");
  const search = reader.getByRole("searchbox", { name: "Кітаптан іздеу", exact: true });
  await search.fill("Жоқ іздеу нәтиже");
  await reader.getByText("Сәйкестік табылмады.", { exact: true }).waitFor();
  await search.fill("Көкжиектен");
  const result = reader.locator(".reader-search-result").filter({ hasText: second });
  await result.getByText("Тарау 2", { exact: true }).waitFor();
  await result.tap();
  await book.getByText(second, { exact: true }).waitFor();

  await tool("Оқу баптаулары");
  const settings = page.getByRole("dialog", { name: "Ыңғайлы оқу", exact: true });
  const flow = settings.getByRole("combobox", { name: "Оқу режимі", exact: true });
  assert.deepEqual(await flow.locator("option").allTextContents(), ["Үздіксіз айналдыру", "Беттеп оқу"]);
  await settings.getByLabel("Өлшемі, пиксель").fill("27");
  await settings.getByRole("button", { name: "Сақтау", exact: true }).tap();
  await page.getByText("Оқу баптаулары сақталды", { exact: true }).waitFor();
  assert.equal(await book.locator("body").evaluate((element) => getComputedStyle(element).fontSize), "27px");
  assert.ok(await reader.evaluate((element) => element.scrollWidth <= element.clientWidth));
  await reader.getByRole("button", { name: "Кітапханаға оралу", exact: true }).tap();
  await card.waitFor();
  await card.press("Enter");
  await book.getByText(second, { exact: true }).waitFor();
  assert.equal(await book.locator("body").evaluate((element) => getComputedStyle(element).fontSize), "27px");

  const origin = new URL(page.url()).origin;
  for (const [locale, controls, preferences, dialog] of [
    ["en-US", "Reading tools", "Reading settings", "Make yourself comfortable"],
    ["ru-RU", "Инструменты чтения", "Настройки чтения", "Удобное чтение"],
  ]) {
    const context = await browser.newContext({ locale, viewport: { width: 320, height: 760 }, hasTouch: true });
    try {
      const legacy = await context.newPage();
      await legacy.goto(origin + "/?book=" + bookID);
      await legacy.frameLocator("#book-frame").getByText(second, { exact: true }).waitFor();
      await legacy.getByLabel(controls, { exact: true }).tap();
      await legacy.getByRole("button", { name: preferences, exact: true }).tap();
      await legacy.getByRole("dialog", { name: dialog, exact: true }).waitFor();
    } finally {
      await context.close();
    }
  }
});

test("browser-32 Узкое окно оставляет одну область ридера", { timeout: 35000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  await page.route("**/narration/voices", (route) => route.fulfill({
    json: { voices: [{ id: "nano", language: "ru", model: "Kitten Nano", label: "Ольга" }] },
  }));
  const title = "Книга для узкого окна";
  const file = join(temp, `${title}.fb2`);
  await writeFile(file, fb2Book(title, [["Первый раздел в узком окне."], ["Второй раздел в узком окне."]])
    .replace("<section><p>Первый", "<section><title><p>Начало</p></title><p>Первый")
    .replace("<section><p>Второй", "<section><title><p>Продолжение</p></title><p>Второй"));
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Импортировать файлы", exact: true }).click();
  await (await chooser).setFiles(file);
  const card = await findBook(page, title);
  const bookID = await card.getAttribute("data-book");
  await card.press("Enter");
  await readText(page);
  await page.getByLabel("Параметры озвучки", { exact: true }).waitFor();
  await page.locator(".reader-toc:visible").waitFor();
  await page.locator(".reader-aside:visible").waitFor();

  const toc = page.getByRole("button", { name: "Оглавление", exact: true });
  const notes = page.getByRole("button", { name: "Закладки и заметки", exact: true });
  const regions = page.locator(".reader-toc:visible, .reader-aside:visible, .reading-surface:visible");
  for (const width of [390, 320]) {
    await page.setViewportSize({ width, height: 760 });
    assert.deepEqual(await regions.evaluateAll((elements) => elements.map((element) => element.classList[0])), ["reading-surface"]);
    assert.ok(await page.locator(".reader-shell,.reader-toolbar,.reader-footer").evaluateAll((elements) =>
      elements.every((element) => element.scrollWidth <= element.clientWidth)));
    assert.equal(await page.locator(".topbar").isVisible(), true);
    assert.equal(await page.getByRole("searchbox", { name: "Поиск в книге", exact: true }).isVisible(), false);
    assert.ok(await page.locator(".reading-surface").evaluate((element) =>
      element.getBoundingClientRect().top - document.querySelector(".topbar").offsetHeight <= 110));
    assert.ok(await page.locator(".reader-heading button:visible, .reader-toolbar button:visible, .narration-options summary:visible").evaluateAll((elements) =>
      elements.every((element) => element.getBoundingClientRect().height >= 44)));
    assert.ok(await page.getByRole("button", { name: "Поставить закладку", exact: true }).isVisible());
  }
  await page.locator('.reader-toolbar [data-action="reader-toc"][aria-expanded="false"]').waitFor();
  await toc.click();
  assert.deepEqual(await regions.evaluateAll((elements) => elements.map((element) => element.classList[0])), ["reader-toc"]);
  await notes.click();
  assert.equal(await notes.getAttribute("aria-expanded"), "true");
  assert.deepEqual(await regions.evaluateAll((elements) => elements.map((element) => element.classList[0])), ["reader-aside"]);
  await page.getByRole("button", { name: "Вернуться к тексту", exact: true }).click();
  await readText(page);

  await page.locator(".reader-footer").getByRole("button", { name: "Следующая", exact: true }).click();
  await page.frameLocator("#book-frame").getByText("Второй раздел в узком окне.", { exact: true }).waitFor();
  await page.waitForFunction(async (id) => {
    const response = await fetch(`/api/v1/books/${encodeURIComponent(id)}`);
    return response.ok && (await response.json()).state?.position?.chapter === 1;
  }, bookID, { timeout: 3000, polling: 100 });

  await toc.click();
  await page.locator('.reader-toc [data-chapter="0"]').click();
  await page.frameLocator("#book-frame").getByText("Первый раздел в узком окне.", { exact: true }).waitFor();
  const searchBox = page.getByRole("searchbox", { name: "Поиск в книге", exact: true });
  await page.getByRole("button", { name: "Открыть поиск в книге", exact: true }).click();
  await searchBox.waitFor();
  await searchBox.fill("Второй раздел");
  await page.locator(".reader-search-result").filter({ hasText: "Второй раздел" }).click();
  await page.frameLocator("#book-frame").getByText("Второй раздел в узком окне.", { exact: true }).waitFor();
  assert.equal(await searchBox.isVisible(), false);

  await page.setViewportSize({ width: 1550, height: 980 });
  await page.locator(".reader-toc:visible").waitFor();
  await page.locator(".reader-aside:visible").waitFor();
});

test("browser-33 Карточка сравнивает точные копии по содержимому", { timeout: 35000 }, async (t) => {
  const { page, temp, restart } = await openLibrary(t);
  const title = "Одно название для трёх файлов";
  const directory = join(temp, "copies");
  await mkdir(directory);
  const files = ["a", "b", "c"].map((name) => join(directory, name + ".fb2"));
  const fb2 = fb2Book(title, [["Первый текст"]]).replace("<title-info>", "<title-info><author><first-name>Анна</first-name><last-name>Петрова</last-name></author>");
  await Promise.all([writeFile(files[0], fb2), writeFile(files[1], fb2), writeFile(files[2], fb2.replace("Первый", "Другой"))]);
  await page.getByRole("button", { name: "Подключить коллекцию", exact: true }).click();
  const source = page.getByRole("dialog");
  await source.locator('[name="name"]').fill("Источник точных копий");
  await source.getByRole("combobox", { name: "Тип источника" }).selectOption("files");
  await source.locator('[name="path"]').fill(directory);
  await source.getByRole("button", { name: "Проверить источник", exact: true }).click();
  await source.getByText(/Источник проверен/).waitFor();
  await source.getByRole("button", { name: "Подключить", exact: true }).click();
  await page.locator(".book-card").nth(2).waitFor();
  const loaded = await page.request.get(new URL("/api/v1/books", page.url()).href);
  const { items } = await loaded.json();
  const [original, same, distinct] = files.map((path) => items.find((item) => item.location.path === path));
  assert.ok(original && same && distinct);
  await page.locator(`[data-book="${original.id}"] .book-title`).click();
  const inspector = page.getByRole("complementary", { name: "Сведения о книге" });
  await inspector.getByRole("button", { name: "Найти копии", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Копии книги" });
  const exact = dialog.getByRole("region", { name: "Точные копии" });
  const other = exact.getByRole("button", { name: "b.fb2", exact: true });
  await other.waitFor();
  assert.equal(await exact.getByRole("button", { name: "c.fb2", exact: true }).count(), 0);
  const possible = dialog.getByRole("region", { name: "Совпадения по метаданным" });
  await possible.getByRole("button", { name: "c.fb2", exact: true }).waitFor();
  await possible.getByRole("button", { name: "Скрыть из библиотеки", exact: true }).click();
  await possible.getByRole("button", { name: "Вернуть в библиотеку", exact: true }).waitFor();
  const candidate = page.locator(`[data-book="${distinct.id}"]`);
  await candidate.waitFor({ state: "detached" });

  await restart();
  await page.locator(`[data-book="${original.id}"]`).waitFor();
  assert.equal(await candidate.count(), 0);
  await page.locator("#catalog-filters").click();
  const filters = page.getByRole("dialog");
  await filters.getByRole("checkbox", { name: "Скрытые копии", exact: true }).check();
  await filters.getByRole("button", { name: "Применить фильтры", exact: true }).click();
  await candidate.waitFor();
  assert.equal(await page.locator(`[data-book="${original.id}"]`).count(), 0);
  await candidate.locator(".book-title").click();
  await inspector.getByRole("button", { name: "Действия с книгой", exact: true }).click();
  await page.getByRole("menuitem", { name: "Вернуть в библиотеку", exact: true }).click();
  await candidate.waitFor({ state: "detached" });
  await page.getByRole("button", { name: "Скрытые копии", exact: true }).click();
  await candidate.waitFor();
  assert.ok((await readFile(files[2], "utf8")).includes("Другой текст"));
  await page.locator(`[data-book="${original.id}"] .book-title`).click();
  await inspector.getByRole("button", { name: "Найти копии", exact: true }).click();
  await other.click();
  await page.locator(`[data-book="${same.id}"][aria-current="true"]`).waitFor();
});

test("browser-34 Тема, типографика и позиция ридера при перевёрстке на другом экране", { timeout: 40000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const title = "Книга для перевёрстки";
  const file = join(temp, `${title}.fb2`);
  const paragraph = Array.from({ length: 420 }, (_, index) => `Метка ${index} · разные экраны и строки длинного абзаца.`).join(" ");
  await writeFile(file, fb2Book(title, [[paragraph]]));
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Импортировать файлы", exact: true }).click();
  await (await chooser).setFiles(file);
  const card = await findBook(page, title);
  const id = await card.getAttribute("data-book");
  await openSettings(page);
  await page.getByRole("button", { name: "Светлая", exact: true }).click();
  await page.getByRole("button", { name: "Сохранить настройки", exact: true }).click();
  await page.locator(".toast.success").getByText("Настройки сохранены", { exact: true }).waitFor();
  const url = new URL("/?book=" + id, page.url()).href;
  await page.goto(url);
  await readText(page);
  const frame = page.frameLocator("#book-frame");
  assert.equal(await frame.locator("html").evaluate((el) => getComputedStyle(el).colorScheme), "light");

  const typography = page.getByRole("button", { name: "Настройки чтения", exact: true });
  const edit = async (settings) => {
    await typography.click();
    const form = page.getByRole("dialog");
    if (settings.flow) await form.getByLabel("Режим чтения").selectOption(settings.flow);
    if (settings.alignment) await form.getByLabel("Выравнивание текста").selectOption(settings.alignment);
    if (settings.full) await form.getByLabel("На всю ширину").check();
    await form.getByLabel("Межстрочный интервал").fill(settings.spacing);
    await form.getByRole("button", { name: "Сохранить", exact: true }).click();
    await form.waitFor({ state: "hidden" });
    await readText(page);
  };
  const pages = page.locator("#reader-screen-pages");
  const totalPages = async () => {
    await pages.filter({ hasText: /\d+\s*\/\s*\d+/ }).waitFor();
    return Number((await pages.innerText()).match(/\d+\s*\/\s*(\d+)/)?.[1]);
  };
  await edit({ flow: "pages", alignment: "justify", full: true, spacing: "1" });
  const less = await totalPages();
  assert.ok(less > 2);
  const p = frame.locator("p").first();
  assert.deepEqual(await p.evaluate((el) => [getComputedStyle(el).textAlign, getComputedStyle(el).lineHeight]), ["justify", "22px"]);

  const saved = page.waitForResponse((response) =>
    response.request().method() === "PATCH" && response.url().endsWith(`/books/${id}/state`) &&
    response.request().postDataJSON()?.position?.offset > 0);
  await page.locator(".reader-footer").getByRole("button", { name: "Следующая", exact: true }).click();
  const savedResponse = await saved;
  assert.ok(savedResponse.ok());
  const { position } = (await savedResponse.json()).state;
  assert.equal(position.block, 0);
  assert.ok(position.quote.trim().length >= 20);

  await edit({ alignment: "left", spacing: "2.5" });
  const more = await totalPages();
  assert.ok(more > less);
  assert.deepEqual(await p.evaluate((el) => [getComputedStyle(el).textAlign, getComputedStyle(el).lineHeight]), ["left", "55px"]);
  const positionOnScreen = (locator) => locator.evaluate((el, offset) => {
    const range = el.ownerDocument.createRange();
    range.setStart(el.firstChild, offset);
    range.setEnd(el.firstChild, offset + 1);
    const { left, right } = range.getBoundingClientRect();
    return left >= 0 && right <= el.ownerDocument.documentElement.clientWidth;
  }, position.offset);
  assert.ok(await positionOnScreen(p));
  await page.setViewportSize({ width: 390, height: 760 });
  await page.waitForFunction((wideCount) => Number(document.getElementById("reader-screen-pages")?.textContent.split("/").at(-1)) > wideCount, more);
  assert.ok(await totalPages() > more);
  assert.ok(await positionOnScreen(p));

  const phone = await browser.newContext({ locale: "ru-RU", viewport: { width: 390, height: 760 }, isMobile: true, hasTouch: true });
  t.after(() => phone.close());
  const mobile = await phone.newPage();
  await mobile.goto(url);
  await readText(mobile);
  await mobile.locator("#reader-screen-pages").filter({ hasText: /\d+\s*\/\s*\d+/ }).waitFor();
  assert.ok(await positionOnScreen(mobile.frameLocator("#book-frame").locator("p").first()));
  const { state } = await (await mobile.request.get(new URL(`/api/v1/books/${id}`, url).href)).json();
  assert.deepEqual([state.position.block, state.position.offset, state.position.quote], [position.block, position.offset, position.quote]);
});

test("browser-mobile-inspector Касание показывает карточку, чтение открывается отдельной кнопкой", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 360, height: 680 }, isMobile: true, hasTouch: true });
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).tap();
  const card = await findBook(page, fixture);
  assert.equal(await card.locator(".cover-hover").isVisible(), false);
  assert.equal(await card.evaluate((element) => getComputedStyle(element).webkitTapHighlightColor), "rgba(0, 0, 0, 0)");
  await card.locator(".cover-wrap img").tap();
  const details = page.getByRole("complementary", { name: "Сведения о книге", exact: true });
  await details.getByRole("heading", { name: fixture, exact: true }).waitFor();
  assert.equal(await page.locator("#book-frame").count(), 0);
  const library = page.getByRole("navigation").getByRole("button", { name: "Библиотека", exact: true });
  await library.tap();
  await details.waitFor({ state: "hidden" });
  await card.locator(".cover-wrap img").tap();
  await details.waitFor();
  await page.goBack();
  await details.waitFor({ state: "hidden" });
  await card.locator(".cover-wrap img").tap();
  await details.getByRole("button", { name: "Показать фрагмент", exact: true }).tap();
  await page.getByRole("dialog", { name: "Фрагмент из книги", exact: true }).waitFor();
  await page.getByRole("dialog").getByRole("button", { name: "Закрыть", exact: true }).tap();
  await details.getByRole("button", { name: "Начать чтение", exact: true }).tap();
  await readText(page);
  await page.goBack();
  await page.waitForURL(/#library$|\/$/);
  await details.waitFor({ state: "hidden" });
  await card.waitFor();
  await card.getByRole("button", { name: "Действия с книгой", exact: true }).tap();
  const menu = page.getByRole("menu");
  await menu.getByRole("menuitem", { name: "Сведения о книге", exact: true }).waitFor();
  assert.equal(await menu.evaluate((element) => getComputedStyle(element).userSelect), "none");
  assert.ok(await menu.evaluate((element) => element.getBoundingClientRect().bottom <= innerHeight));
});

test("browser-eink Электронные чернила убирают эффекты и сохраняют контраст книги", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 360, height: 700 }, isMobile: true, hasTouch: true });
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).tap();
  const card = await findBook(page, fixture);
  const bookID = await card.getAttribute("data-book");
  await openSettings(page);
  await page.getByRole("button", { name: /Электронные чернила/ }).tap();
  await page.getByRole("button", { name: "Сохранить настройки", exact: true }).tap();
  await page.getByText("Настройки сохранены", { exact: true }).waitFor();
  await page.goBack();
  await card.waitFor();
  assert.equal(await page.locator("html").getAttribute("data-theme"), "eink");
  assert.deepEqual(await card.locator(".cover-wrap img").evaluate((img) => {
    const style = getComputedStyle(img);
    return [style.filter, style.animationName, style.transitionProperty, style.boxShadow];
  }), ["grayscale(1)", "none", "none", "none"]);
  await page.goto(new URL("/?book=" + bookID, page.url()).href);
  await readText(page);
  const palette = await page.locator("#book-frame").evaluate((frame) => {
    const style = frame.contentWindow.getComputedStyle(frame.contentDocument.documentElement);
    return [style.backgroundColor, style.color, style.colorScheme];
  });
  assert.deepEqual(palette, ["rgb(255, 255, 255)", "rgb(0, 0, 0)", "light"]);
  await page.goBack();
  await page.waitForURL(/#library$/);
  await card.waitFor();
});

test("browser-mobile-pinch Два касания меняют размер текста и масштаб PDF", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 360, height: 680 }, isMobile: true, hasTouch: true });
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).tap();
  const client = await page.context().newCDPSession(page);
  const pinch = async (content, grow = true) => {
    const point = await content.boundingBox();
    const x = Math.floor(point.x + point.width / 2), y = Math.floor(point.y + point.height / 2);
    const coordinates = (distance) => [{ x: x - distance, y, id: 1 }, { x: x + distance, y, id: 2 }];
    await client.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: coordinates(grow ? 33 : 75) });
    await client.send("Input.dispatchTouchEvent", { type: "touchMove", touchPoints: coordinates(grow ? 52 : 54) });
    await client.send("Input.dispatchTouchEvent", { type: "touchMove", touchPoints: coordinates(grow ? 70 : 40) });
    await client.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
  };
  await (await findBook(page, fixture)).press("Enter");
  await readText(page);
  const body = page.frameLocator("#book-frame").locator("body");
  const font = () => body.evaluate((element) => Number.parseFloat(getComputedStyle(element).fontSize));
  const initial = await font();
  await pinch(page.locator("#book-frame"));
  assert.ok(await font() > initial);
  await pinch(page.locator("#book-frame"), false);
  assert.ok(await font() < 48);
  await page.getByRole("button", { name: "Вернуться в библиотеку", exact: true }).tap();
  await (await findBook(page, "The Geometry of Quiet")).press("Enter");
  const viewport = page.locator("#pdf-viewport");
  await page.waitForFunction(() => document.getElementById("pdf-page-image")?.naturalWidth > 0);
  const sheet = page.locator(".pdf-sheet:has(#pdf-page-image)");
  const width = (await sheet.boundingBox()).width;
  await pinch(viewport);
  assert.ok((await sheet.boundingBox()).width > width * 1.25);
  assert.ok(await viewport.evaluate((element) => element.scrollLeft > 20 && element.scrollTop > 20));
  assert.equal(await page.locator("#pdf-page").inputValue(), "1");
});

test("browser-mobile-reading PDF листается вертикально, а касание возвращает интерфейс", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 360, height: 680 }, isMobile: true, hasTouch: true });
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).tap();
  const card = await findBook(page, "The Geometry of Quiet");
  const id = await card.getAttribute("data-book");
  // Загрузка аннотаций заменяет область просмотра.
  await Promise.all([
    page.waitForResponse((response) => response.ok() && new URL(response.url()).pathname === `/api/v1/books/${id}/annotations`),
    card.press("Enter"),
  ]);
  const viewport = page.locator("#pdf-viewport");
  const displayPage = page.locator("#pdf-page");
  await page.waitForFunction(() => document.getElementById("pdf-page-image")?.naturalWidth > 0);
  const tools = page.getByLabel("Инструменты чтения", { exact: true });
  assert.equal(await tools.count(), 1);
  await tools.tap();
  await page.getByRole("button", { name: "Увеличить", exact: true }).tap();
  assert.equal(await page.locator("#pdf-zoom-value").textContent(), "120%");
  await page.getByRole("button", { name: "Уменьшить", exact: true }).tap();
  assert.equal(await page.locator("#pdf-zoom-value").textContent(), "100%");
  await tools.tap();
  await page.waitForFunction(() => {
    const images = [...document.querySelectorAll("#pdf-viewport .pdf-sheet-image")];
    return images.length === 2 && images.every((image) => image.naturalWidth > 0);
  });
  const client = await page.context().newCDPSession(page);
  const swipe = async (direction) => {
    const point = await viewport.boundingBox();
    const x = Math.round(point.x + point.width / 2);
    const y = Math.round(point.y + point.height * (direction > 0 ? 0.9 : 0.1));
    const stepSize = Math.floor(point.height / 10);
    // Один жест проходит границу второй страницы без зависимости от инерции.
    await client.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [{ x, y }] });
    for (let step = 1; step <= 8; step++)
      await client.send("Input.dispatchTouchEvent", { type: "touchMove", touchPoints: [{ x, y: y - direction * step * stepSize }] });
    await client.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
  };
  const waitPage = (number) => page.waitForFunction((p) => document.getElementById("pdf-page")?.value === p, String(number));
  const waitSavedPage = (number) => page.waitForFunction(async ({ id, number }) => {
    const response = await fetch(`/api/v1/books/${id}`, { cache: "no-store" });
    return response.ok && (await response.json()).state?.position?.page === number;
  }, { id, number }, { polling: 200 });
  await waitPage(1);
  await swipe(1);
  await waitPage(2);
  await waitSavedPage(2);
  await page.getByRole("button", { name: "Только книга", exact: true }).tap();
  await page.locator(".reader-toolbar").waitFor({ state: "hidden" });
  assert.equal(await page.locator(".reader-heading").isVisible(), false);
  assert.equal(await page.locator(".reader-footer").isVisible(), false);
  assert.equal(await page.locator(".topbar").isVisible(), false);
  await viewport.tap();
  await page.locator(".reader-toolbar").waitFor({ state: "visible" });
  assert.equal(await displayPage.inputValue(), "2");
  await swipe(-1);
  await waitPage(1);
  await waitSavedPage(1);
});

test("browser-mobile-text-swipe Свайп перелистывает короткую главу, режим книги сохраняет это место", { timeout: 30000 }, async (t) => {
  const { page, temp, whileStopped } = await openLibrary(t, { viewport: { width: 360, height: 680 }, isMobile: true, hasTouch: true });
  const title = "Переход между главами касанием";
  const path = join(temp, `${title}.fb2`);
  const markers = ["Начало первой главы", "Начало второй главы"];
  await writeFile(path, fb2Book(title, markers.map((marker) => [marker])));
  await whileStopped((profile) => runCLI(binary, ["import", "--path", path, "--data", profile]));
  await (await findBook(page, title)).press("Enter");
  const content = page.frameLocator("#book-frame");
  await content.getByText(markers[0], { exact: true }).waitFor();
  const tools = page.getByLabel("Инструменты чтения", { exact: true });
  assert.equal(await tools.count(), 1);
  const toolbar = page.locator(".reader-toolbar");
  assert.equal(await toolbar.locator("strong").textContent(), title);
  assert.ok((await toolbar.boundingBox()).height <= 52);
  const reading = page.locator('.topbar [data-view="reader"]');
  assert.equal(await reading.evaluate((element) => getComputedStyle(element).borderRadius), "50%");
  assert.equal(await page.getByRole("button", { name: "Настройки чтения", exact: true }).isVisible(), false);
  const frame = await page.locator("#book-frame").elementHandle();
  await tools.tap();
  await page.getByRole("button", { name: "Настройки чтения", exact: true }).waitFor();
  const bounds = await frame.boundingBox();
  await page.touchscreen.tap(bounds.x + 12, bounds.y + bounds.height - 32);
  await page.getByRole("button", { name: "Настройки чтения", exact: true }).waitFor({ state: "hidden" });
  assert.ok(await frame.evaluate((element) => element === document.querySelector("#book-frame")));
  const client = await page.context().newCDPSession(page);
  const swipe = async (direction) => {
    const frame = await page.locator("#book-frame").boundingBox();
    const x = Math.floor(frame.x + frame.width / 2);
    const y = Math.floor(frame.y + frame.height * (direction > 0 ? 0.8 : 0.2));
    await client.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [{ x, y }] });
    for (let step = 1; step <= 6; step++)
      await client.send("Input.dispatchTouchEvent", { type: "touchMove", touchPoints: [{ x, y: y - direction * step * 15 }] });
    await client.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
  };
  await swipe(1);
  await content.getByText(markers[1], { exact: true }).waitFor();
  await page.getByRole("button", { name: "Только книга", exact: true }).tap();
  await page.locator(".reader-toolbar").waitFor({ state: "hidden" });
  await swipe(-1);
  await content.getByText(markers[0], { exact: true }).waitFor();
  assert.equal(await page.locator(".reader-toolbar").isVisible(), false);
  await content.locator("body").tap();
  await page.locator(".reader-toolbar").waitFor();
  await content.getByText(markers[0], { exact: true }).waitFor();
});

for (const [locale, labels] of [
  ["ru-RU", {"inspector": "Сведения о книге", "save": "Сохранить офлайн", "download": "Скачивание аудиокниги", "close": "Закрыть", "cancel": "Отменить скачивание", "cancelled": "Скачивание отменено", "retry": "Повторить", "saved": "Сохранено на устройстве", "failure": "Не удалось сохранить аудиокнигу за отведённое время"}],
  ["kk-KZ", {"inspector": "Кітап туралы мәліметтер", "save": "Офлайнға сақтау", "download": "Аудиокітапты жүктеп алу", "close": "Жабу", "cancel": "Жүктеп алудан бас тарту", "cancelled": "Жүктеп алу тоқтатылды", "retry": "Қайталау", "saved": "Құрылғыда сақталды", "failure": "Аудиокітапты сақтау уақыты аяқталды. Қайта көріңіз"}]
]) test(`browser-android-audiobook-download ${locale} Сохранение аудиокниги показывает ход, отмену и повтор`, { timeout: 25000 }, async (t) => {
  const { page } = await openLibrary(t, { locale, viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const megabyte = 1024 * 1024;
  const book = {
    id: "a".repeat(32), format: "m4b", availability: "present", size: 457 * megabyte,
    metadata: { title: "Дежурный маяк" },
  };
  const bookPath = `/api/v1/books/${book.id}`;
  let capability = false, download = null, starts = 0, cancels = 0;
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search, searchParams } = new URL(route.request().url());
    if (pathname === "/android/status") {
      return route.fulfill({ json: {
        online: true, connected: true, audiobook_downloads: capability, downloaded: Number(download?.state === "ready"),
      } });
    }
    if (pathname === bookPath) {
      if (searchParams.get("device") === "true" && download?.state !== "ready") return route.fulfill({ status: 404, json: {} });
      return route.fulfill({ json: book });
    }
    if (pathname === `/android/audiobook-download/${book.id}`) {
      switch (route.request().method()) {
        case "POST":
          if (!download || ["cancelled", "failed"].includes(download.state)) {
            starts++;
            download = { book_id: book.id, state: "downloading", bytes: 16 * megabyte, total: book.size };
          }
          return route.fulfill({ status: 202, json: download });
        case "DELETE":
          cancels++;
          download.state = "cancelling";
          return route.fulfill({ status: 202, json: download });
        default:
          if (download.state === "cancelling") download.state = "cancelled";
          return route.fulfill({ json: download });
      }
    }
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });
  const inspector = page.getByRole("complementary", { name: labels.inspector });
  const save = inspector.getByRole("button", { name: labels.save, exact: true });
  await page.goto(`${android}/?details=${book.id}`);
  await inspector.getByRole("heading", { name: book.metadata.title }).waitFor();
  assert.equal(await save.count(), 0);
  capability = true;
  await page.goto(`${android}/?details=${book.id}`);
  await save.tap();
  const dialog = page.getByRole("dialog", { name: labels.download });
  const bar = dialog.getByRole("progressbar");
  await bar.waitFor();
  assert.equal(await bar.getAttribute("value"), String(16 * megabyte));
  assert.equal(await bar.getAttribute("max"), String(book.size));
  await dialog.locator(".modal-footer").getByRole("button", { name: labels.close, exact: true }).tap();
  await save.tap();
  await dialog.getByRole("button", { name: labels.cancel, exact: true }).tap();
  await dialog.getByText(labels.cancelled, { exact: true }).waitFor();
  assert.equal(starts, 1);
  assert.equal(cancels, 1);
  await dialog.getByRole("button", { name: labels.retry, exact: true }).tap();
  await bar.waitFor();
  Object.assign(download, { state: "failed", code: "audio_download_failed", error: "Не удалось сохранить аудиокнигу за отведённое время" });
  await dialog.getByText(labels.failure, { exact: true }).waitFor();
  await dialog.getByRole("button", { name: labels.retry, exact: true }).tap();
  await bar.waitFor();
  download.state = "ready";
  await dialog.getByText(labels.saved, { exact: true }).waitFor();
  await inspector.getByText(labels.saved, { exact: true }).waitFor();
  assert.equal(starts, 3);
});

test("browser-mobile-apk Офлайн-старт и импорт ведут к библиотеке, сервер открывается из настроек", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 360, height: 680 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin;
  const android = "http://reader.test.mygo.localhost";
  let downloaded = 0;
  await page.route(`${android}/**`, async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname === "/android/status")
      return route.fulfill({ json: { online: false, connected: false, downloaded, pending: 0, conflicts: 0 } });
    if (url.pathname === "/android/import-downloads") return route.fulfill({ status: 204 });
    if (url.pathname.endsWith("/cover")) return route.fulfill({ status: 404 });
    return route.fulfill({ response: await route.fetch({ url: backend + url.pathname + url.search }) });
  });
  await page.goto(android);
  await page.getByText("На устройстве пока нет книг", { exact: true }).waitFor();
  assert.equal(await page.getByRole("link", { name: "Выбрать файлы", exact: true }).getAttribute("href"), "/android/import");
  assert.equal(await page.getByRole("link", { name: "Импортировать из загрузок", exact: true }).getAttribute("href"), "/android/import-downloads");
  assert.equal(await page.getByRole("link", { name: "Найти книги в папке", exact: true }).getAttribute("href"), "/android/import-folder");
  assert.equal(await page.locator('a[href="/android/connect"]').count(), 0);
  await page.getByRole("button", { name: "Действия каталога", exact: true }).tap();
  assert.equal(await page.getByRole("menuitem", { name: "Выбрать файлы", exact: true }).getAttribute("href"), "/android/import");
  assert.equal(await page.getByRole("menuitem", { name: "Импортировать из загрузок", exact: true }).getAttribute("href"), "/android/import-downloads");
  assert.equal(await page.getByRole("menuitem", { name: "Найти книги в папке", exact: true }).getAttribute("href"), "/android/import-folder");
  assert.equal(await page.getByRole("menuitem", { name: "Найти во внутренней памяти", exact: true }).getAttribute("href"), "/android/import-storage");
  await page.getByRole("menuitem", { name: "Импортировать из загрузок", exact: true }).tap();
  await page.getByRole("menuitem", { name: "Импортировать из загрузок", exact: true }).waitFor({ state: "hidden" });
  await openSettings(page);
  await page.getByRole("combobox", { name: "Разделы настроек", exact: true }).selectOption("server");
  assert.equal(await page.getByRole("link", { name: "Подключить сервер", exact: true }).getAttribute("href"), "/android/connect");
  assert.equal(await page.getByRole("link", { name: "Сменить адрес сервера", exact: true }).count(), 0);

  await page.goto(backend);
  assert.equal(await page.locator('a[href="/android/import-downloads"], a[href="/android/import-storage"]').count(), 0);
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).tap();
  const id = await (await findBook(page, fixture)).getAttribute("data-book");
  downloaded = 1;
  await page.goto(`${android}/?details=${id}`);
  await page.getByRole("complementary", { name: "Сведения о книге", exact: true }).getByRole("heading", { name: fixture, exact: true }).waitFor();
  await page.waitForFunction(() => {
    const image = document.querySelector(".inspector .inspect-cover");
    return image?.src.startsWith("data:image/svg+xml,") && image.naturalWidth > 0;
  });
  assert.equal(await page.locator("#book-frame").count(), 0);
});

test("browser-android-grouped-search Поиск отделяет устройство, сервер и OPDS при обратном порядке ответов", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { listDefault: true, viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin;
  const android = "http://reader.test.mygo.localhost";
  const book = (id, title, isbn) => ({
    id: id.repeat(32), format: "epub", availability: "present", metadata: { title, isbn, language: "ru" },
  });
  const local = { ...book("a", "Комета на устройстве", "0306406152"), downloaded: true, device_book: true, search_remote_id: "b".repeat(32) };
  const remoteAlias = book("b", "Комета, синхронизированный файл");
  const remote = book("c", "Комета на сервере");
  const otherEdition = book("d", "Комета на устройстве");
  const uploadedBook = book("f", "Комета после отправки");
  const opds = { id: "search-fixture", name: "Проверочный OPDS", kind: "opds", enabled: true, url: "https://catalog.example.test/opds" };
  const extraOPDS = { ...opds, id: "search-second", name: "Второй OPDS", url: "https://second.example.test/opds" };
  const entry = (id, title, isbn) => ({
    key: id, metadata: { title, isbn, language: "ru" }, links: [{ format: "epub", url: opds.url + "/" + id }],
  });
  const opdsPage = { entries: [entry("same", "Комета с тем же ISBN", "9780306406157"), entry("unique", "Комета из OPDS")],
    next: opds.url + "?page=2" };
  const failedDeviceQuery = "Комета с ошибкой устройства";
  const calls = { device: 0, server: 0, opds: 0 };
  const waitForDevice = Promise.withResolvers();
  const waitForServer = Promise.withResolvers();
  const waitForExtraOPDS = Promise.withResolvers();
  const staleStarted = Promise.withResolvers(), releaseStale = Promise.withResolvers();
  let online = true;
  let sent = 0;
  t.after(() => waitForDevice.resolve());
  t.after(() => waitForServer.resolve());
  t.after(() => waitForExtraOPDS.resolve());
  t.after(() => releaseStale.resolve());
  await page.route(android + "/**", async (route) => {
    const { pathname, search, searchParams } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { online, connected: true, auth_mode: "token", opds_available: true, downloaded: 1, imports: { sent } } });
    if (pathname === "/android/update") return route.fulfill({ status: 204 });
    if (pathname === "/api/v1/sources") return route.fulfill({ json: { items: [opds, extraOPDS], offline: !online } });
    if (pathname === "/api/v1/books") {
      if (!searchParams.has("q")) return route.fulfill({ json: { items: [online ? remote : local], total: 1 } });
      if (searchParams.get("q") === "Предыдущий запрос") {
        if (searchParams.get("search_scope") === "server") {
          staleStarted.resolve();
          await releaseStale.promise;
          return route.fulfill({ json: { items: [book("e", "Запоздавший ответ")], total: 1 } }).catch(() => {});
        }
        return route.fulfill({ json: { items: [], total: 0 } });
      }
      if (searchParams.get("search_scope") === "device") {
        assert.equal(searchParams.get("device"), "true");
        if (searchParams.get("q") === failedDeviceQuery)
          return route.fulfill({ status: 503, json: { error: "Поиск на устройстве недоступен" } });
        calls.device++;
        await waitForDevice.promise;
        return route.fulfill({ json: { items: [local], total: 1 } });
      }
      if (searchParams.get("search_scope") === "server") {
        calls.server++;
        await waitForServer.promise;
        const offset = Number(searchParams.get("offset"));
        return route.fulfill({ json: { items: offset ? [sent ? uploadedBook : otherEdition] : [remoteAlias, remote], total: 3, limit: 2, offset } });
      }
    }
    if (pathname === "/api/v1/sources/" + opds.id + "/browse") {
      if (searchParams.get("q") === failedDeviceQuery) return route.fulfill({ json: opdsPage });
      if (searchParams.get("q") !== "Комтеа") return route.fulfill({ json: { entries: [] } });
      calls.opds++;
      return route.fulfill({ json: opdsPage });
    }
    if (pathname === "/api/v1/sources/" + extraOPDS.id + "/browse") {
      if (searchParams.get("q") !== "Комтеа") return route.fulfill({ json: { entries: [] } });
      calls.opds++;
      await waitForExtraOPDS.promise;
      return route.fulfill({ json: { entries: [entry("other", "Комета из второго OPDS")] } });
    }
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });
  await page.goto(android);
  await page.getByRole("row", { name: remote.metadata.title, exact: true }).waitFor();
  assert.equal(await page.locator("[data-search-group]").count(), 0);
  try {
    await catalogSearch(page).fill("Предыдущий запрос");
    await staleStarted.promise;
    await catalogSearch(page).fill("Комтеа");
  } finally {
    releaseStale.resolve();
  }

  const groups = page.locator("[data-search-group]");
  const device = page.locator('[data-search-group="device"]');
  const server = page.locator('[data-search-group="server"]');
  const network = page.locator('[data-search-group="opds"]');
  const opdsDuplicate = network.getByRole("heading", { name: "Комета с тем же ISBN", exact: true });
  const remoteDuplicate = server.getByRole("row", { name: remoteAlias.metadata.title, exact: true });
  const waiting = "Ждём книги на устройстве…";
  try {
    await network.getByText(waiting, { exact: true }).or(opdsDuplicate).first().waitFor();
    assert.equal(await opdsDuplicate.count(), 0, "OPDS дождался проверки ISBN устройства");
    waitForServer.resolve();
    await server.getByText(waiting, { exact: true }).or(remoteDuplicate).first().waitFor();
    assert.equal(await remoteDuplicate.count(), 0, "Сервер дождался проверки привязки устройства");
    assert.equal(await server.getByRole("row").count(), 0);
  } catch (error) {
    waitForServer.resolve();
    waitForExtraOPDS.resolve();
    throw error;
  } finally {
    waitForDevice.resolve();
  }

  await device.getByRole("row", { name: local.metadata.title, exact: true }).waitFor();
  await network.getByRole("heading", { name: "Комета из OPDS", exact: true }).waitFor();
  assert.equal(await opdsDuplicate.count(), 0);
  await server.getByRole("row", { name: remote.metadata.title, exact: true }).waitFor();
  waitForExtraOPDS.resolve();
  await network.getByRole("heading", { name: "Комета из второго OPDS", exact: true }).waitFor();
  assert.deepEqual(await groups.evaluateAll((nodes) => nodes.map((node) => node.dataset.searchGroup)), ["device", "server", "opds"]);
  assert.equal(await remoteDuplicate.count(), 0);
  assert.equal(await groups.getByRole("row", { name: "Запоздавший ответ", exact: true }).count(), 0);
  await server.getByRole("button", { name: "Далее", exact: true }).tap();
  await server.getByRole("row", { name: otherEdition.metadata.title, exact: true }).waitFor();
  await device.getByRole("row", { name: local.metadata.title, exact: true }).waitFor();
  assert.deepEqual(calls, { device: 1, server: 2, opds: 2 });

  sent = 1;
  await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  await server.getByRole("row", { name: uploadedBook.metadata.title, exact: true }).waitFor();
  assert.deepEqual(calls, { device: 2, server: 3, opds: 2 });

  online = false;
  await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  await server.getByText("Сервер недоступен", { exact: true }).waitFor();
  await device.getByRole("row", { name: local.metadata.title, exact: true }).waitFor();
  await network.getByRole("button", { name: "Все результаты каталога", exact: true }).tap();
  await page.waitForURL(/#opds$/);
  await page.getByRole("heading", { name: "Комета из OPDS", exact: true }).waitFor();
  assert.deepEqual(calls, { device: 2, server: 3, opds: 2 });

  await page.getByRole("navigation", { name: "Основные разделы" }).getByRole("button", { name: "Библиотека", exact: true }).tap();
  await catalogSearch(page).fill(failedDeviceQuery);
  await device.getByText("Поиск на устройстве недоступен", { exact: true }).waitFor();
  await network.getByRole("heading", { name: "Комета из OPDS", exact: true }).waitFor();
});

test("browser-android-comic-series Группы томов сохраняют порядок источников и остаются офлайн", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { listDefault: true, viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const comic = (id, title, volume) => ({
    id: id.repeat(32), format: "cbz", availability: "present", series_group: "fixture-volume-" + volume,
    metadata: { title, series: "Тихая орбита", series_volume: volume, series_number: "002", language: "ru" },
  });
  const local = { ...comic("a", "Орбита на устройстве", "1"), downloaded: true };
  const remote = comic("b", "Орбита на сервере", "1");
  const second = comic("c", "Новая орбита на сервере", "2");
  const opds = { id: "comic-search-fixture", name: "Проверочный OPDS", kind: "opds", enabled: true, url: "https://catalog.example.test/opds" };
  const delayedServer = Promise.withResolvers();
  let online = true;
  await page.route(android + "/**", async (route) => {
    const { pathname, search, searchParams } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { online, connected: true, auth_mode: "token", opds_available: true, downloaded: 1 } });
    if (pathname === "/android/update") return route.fulfill({ status: 204 });
    if (pathname === "/api/v1/sources") return route.fulfill({ json: { items: [opds] } });
    if (pathname === "/api/v1/books") {
      if (searchParams.get("search_scope") === "server") {
        await delayedServer.promise;
        return route.fulfill({ json: { items: [remote, second], total: 2 } });
      }
      return route.fulfill({ json: { items: [local], total: 1 } });
    }
    if (pathname === "/api/v1/sources/" + opds.id + "/browse")
      return route.fulfill({ json: { entries: [{ key: "issue", metadata: { title: "Орбита из OPDS" }, links: [{ format: "cbr", url: opds.url + "/issue" }] }] } });
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });
  await page.goto(android);
  await page.getByRole("row", { name: local.metadata.title, exact: true }).waitFor();
  const device = page.locator('[data-search-group="device"]');
  const server = page.locator('[data-search-group="server"]');
  const network = page.locator('[data-search-group="opds"]');
  const volume = device.getByRole("button", { name: "Тихая орбита · Том 1", exact: true });
  try {
    await catalogSearch(page).fill("Тихая орбита");
    await volume.waitFor();
    assert.equal(await volume.getAttribute("data-discovery-device"), "true");
    assert.equal(await server.locator(".comic-search-group").count(), 0);
  } finally {
    delayedServer.resolve();
  }
  await server.getByRole("button", { name: "Тихая орбита · Том 2", exact: true }).waitFor();
  await network.getByRole("heading", { name: "Орбита из OPDS", exact: true }).waitFor();
  assert.equal(await server.getByRole("button", { name: "Тихая орбита · Том 1", exact: true }).getAttribute("data-discovery-device"), "false");
  assert.equal(await network.locator(".comic-search-group").count(), 0);
  assert.deepEqual(await page.locator("[data-search-group]").evaluateAll((groups) => groups.map((group) => group.dataset.searchGroup)), ["device", "server", "opds"]);

  online = false;
  await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  await server.getByText("Сервер недоступен", { exact: true }).waitFor();
  await volume.waitFor();
  assert.equal(await server.locator(".comic-search-group").count(), 0);
});

test("browser-android-shelf-opds OPDS проверяет правила полки и не ждёт серверную группу", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t, { listDefault: true, viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const regular = { id: "1".repeat(32), name: "Обычная полка OPDS" };
  const smart = { id: "2".repeat(32), name: "Умная полка OPDS", query: "q=" + encodeURIComponent("Катаолг") + "&rules=" + encodeURIComponent(JSON.stringify({
    op: "and", children: [{ op: "eq", field: "format", value: "epub" },
      { op: "or", children: [{ op: "match", field: "title", value: "Каталог" }, { op: "eq", field: "favorite", value: true }] }],
  })) };
  const source = { id: "opds-shelf-fixture", kind: "opds", name: "Образец OPDS", enabled: true, url: "https://catalog.example.test/opds" };
  const slowSource = { ...source, id: "opds-shelf-slow", name: "Медленный каталог", url: "https://second.example.test/opds" };
  const book = { id: "3".repeat(32), format: "epub", downloaded: true, availability: "present",
    metadata: { title: "Сохранённая книга", isbn: "9780306406157" } };
  const remote = { ...book, id: "4".repeat(32), downloaded: false, metadata: { title: "Ответ домашнего сервера" } };
  const entry = (id, title, formats, isbn) => ({ key: id, metadata: { title, isbn },
    links: formats.map((format) => ({ format, url: `${source.url}/${id}.${format}` })) });
  const next = source.url + "?page=2", late = source.url + "?page=3";
  const slowNext = slowSource.url + "?page=2";
  const started = Promise.withResolvers(), firstPage = Promise.withResolvers(), home = Promise.withResolvers();
  const devicePage = Promise.withResolvers();
  const slowPage = Promise.withResolvers();
  const lateStarted = Promise.withResolvers(), latePage = Promise.withResolvers(), lateFinished = Promise.withResolvers();
  const downloaded = Promise.withResolvers();
  let pageTwo = 0, slowPageTwo = 0, browses = 0, failedDevice = false;
  await page.route(android + "/**", async (route) => {
    const { pathname, search, searchParams } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { connected: true, online: true, auth_mode: "account",
      opds_available: true, downloaded: 1, offline_writes: true } });
    if (pathname === "/android/update") return route.fulfill({ status: 204 });
    if (pathname === "/api/v1/collections") return route.fulfill({ json: { items: [regular, smart] } });
    if (pathname === "/api/v1/sources") return route.fulfill({ json: { items: [source, slowSource] } });
    if (pathname === "/api/v1/books" && searchParams.has("collection_id")) {
      if (searchParams.get("search_scope") === "device") {
        if (searchParams.get("q") && !failedDevice) {
          failedDevice = true;
          return route.fulfill({ status: 500, json: { error: "Не удалось открыть локальную полку" } });
        }
        if (searchParams.get("collection_id") === smart.id) await devicePage.promise;
        return route.fulfill({ json: { items: [book], total: 1, on_device_ids: [book.id] } });
      }
      if (searchParams.get("collection_id") === smart.id) await home.promise;
      return route.fulfill({ json: { items: [remote], total: 1 } }).catch(() => {});
    }
    if (pathname === `/api/v1/sources/${source.id}/acquire`) {
      downloaded.resolve(route.request().postDataJSON());
      return route.fulfill({ json: book });
    }
    if (pathname === `/api/v1/sources/${slowSource.id}/browse`) {
      browses++;
      if (searchParams.has("q")) return route.fulfill({ json: { entries: [] } }).catch(() => {});
      if (searchParams.get("url") === slowNext) {
        if (++slowPageTwo === 1) return route.fulfill({ status: 504, json: { error: "Каталог не успел ответить" } });
        return route.fulfill({ json: { url: slowNext, entries: [entry("slow-second", "Каталог B после повтора", ["epub"])] } });
      }
      await slowPage.promise;
      return route.fulfill({ json: { url: slowSource.url, next: slowNext,
        entries: [entry("slow-first", "Каталог B, первая страница", ["epub"])] } }).catch(() => {});
    }
    if (pathname === `/api/v1/sources/${source.id}/browse`) {
      browses++;
      if (searchParams.get("q") === "Отдельный запрос") {
        return route.fulfill({ json: { entries: [entry("query", "Ответ по запросу", ["pdf"])] } });
      }
      assert.equal(searchParams.has("q"), false, "Условия полки остаются на устройстве");
      const url = searchParams.get("url");
      if (!url) {
        started.resolve();
        await firstPage.promise;
        return route.fulfill({ json: { url: source.url, next, entries: [
          entry("matching", "Каталог с EPUB и PDF", ["pdf", "epub"]),
          entry("copy", "Каталог с сохранённой книгой", ["epub"], book.metadata.isbn),
          entry("pdf", "Каталог только с PDF", ["pdf"]),
          entry("unknown", "Книга без подходящих сведений", ["epub"]),
        ] } }).catch(() => {});
      }
      if (url === next) {
        if (++pageTwo === 1) return route.fulfill({ status: 502, json: { error: "OPDS недоступен" } });
        return route.fulfill({ json: { url, next: late, entries: [entry("second", "Каталог на второй странице", ["epub"])] } });
      }
      assert.equal(url, late);
      lateStarted.resolve();
      await latePage.promise;
      await route.fulfill({ json: { url, entries: [entry("late", "Запоздавшая страница каталога", ["epub"])] } }).catch(() => {});
      lateFinished.resolve();
      return;
    }
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });
  const network = page.locator('[data-search-group="opds"]');
  const device = page.locator('[data-search-group="device"]');
  const server = page.locator('[data-search-group="server"]');
  const nav = page.getByRole("navigation", { name: "Основные разделы" });
  const saved = device.getByRole("row", { name: book.metadata.title, exact: true });
  try {
    await page.goto(android + "/#collections");
    await page.getByRole("button", { name: regular.name, exact: true }).tap();
    await network.getByText("Введите запрос, чтобы найти книги во внешних каталогах.", { exact: true }).waitFor();
    assert.equal(browses, 0);
    await nav.getByRole("button", { name: "Коллекции", exact: true }).tap();
    await page.getByRole("button", { name: smart.name, exact: true }).tap();
    await started.promise;
    firstPage.resolve();
    const match = network.locator(".opds-entry").filter({ hasText: "Каталог с EPUB и PDF" });
    await network.getByText("Ждём книги на устройстве…", { exact: true }).waitFor();
    assert.equal(await network.locator(".opds-entry").count(), 0);
    devicePage.resolve();
    await saved.waitFor();
    assert.equal(await server.getByText(remote.metadata.title, { exact: true }).count(), 0);
    await match.getByRole("button", { name: "Скачать EPUB", exact: true }).waitFor();
    assert.equal(await match.getByRole("button", { name: "Скачать PDF", exact: true }).count(), 0);
    await network.getByText(/В OPDS нельзя проверить некоторые условия.*Избранное/).waitFor();
    assert.equal(await network.getByRole("heading", { name: /с сохранённой книгой|только с PDF|без подходящих/ }).count(), 0);
    await match.getByRole("button", { name: "Скачать EPUB", exact: true }).tap();
    const acquired = await downloaded.promise;
    assert.equal(acquired.format, "epub");
    assert.equal(acquired.location.url, source.url + "/matching.epub");
    const preview = page.getByRole("dialog");
    await preview.getByRole("button", { name: "Закрыть", exact: true }).tap();

    await network.getByRole("button", { name: "Следующая страница", exact: true }).tap();
    await network.getByText("Не удалось загрузить страницу.", { exact: true }).waitFor();
    await match.waitFor();
    await saved.waitFor();
    await network.getByRole("button", { name: "Повторить", exact: true }).tap();
    await network.getByRole("heading", { name: "Каталог на второй странице", exact: true }).waitFor();
    assert.equal(await network.locator("section[aria-busy=true]").getByText("Медленный каталог", { exact: true }).count(), 1);
    await network.getByRole("button", { name: "Следующая страница", exact: true }).tap();
    await lateStarted.promise;
    slowPage.resolve();
    const secondCatalog = network.locator("section.panel").filter({ has: page.getByRole("heading", { name: slowSource.name, exact: true }) });
    await secondCatalog.getByRole("heading", { name: "Каталог B, первая страница", exact: true }).waitFor();
    const nextInSecond = secondCatalog.getByRole("button", { name: "Следующая страница", exact: true });
    assert.equal(await nextInSecond.isEnabled(), true, "Медленная страница A не блокирует B");
    await nextInSecond.tap();
    await secondCatalog.getByText("Не удалось загрузить страницу.", { exact: true }).waitFor();
    await secondCatalog.getByRole("button", { name: "Повторить", exact: true }).tap();
    await secondCatalog.getByRole("heading", { name: "Каталог B после повтора", exact: true }).waitFor();
    assert.equal(await secondCatalog.getByRole("heading", { name: "Каталог B, первая страница", exact: true }).count(), 0);
    await nav.getByRole("button", { name: "Коллекции", exact: true }).tap();
    await page.getByRole("button", { name: regular.name, exact: true }).tap();
    await catalogSearch(page).fill("Отдельный запрос");
    await network.getByRole("heading", { name: "Ответ по запросу", exact: true }).waitFor();
    latePage.resolve();
    await lateFinished.promise;
    slowPage.resolve();
    home.resolve();
    assert.equal(await network.getByRole("heading", { name: "Запоздавшая страница каталога", exact: true }).count(), 0);
    await device.getByText("Не удалось открыть локальную полку", { exact: true }).waitFor();
    await server.getByRole("row", { name: remote.metadata.title, exact: true }).waitFor();
    await device.getByRole("button", { name: "Повторить", exact: true }).tap();
    await saved.waitFor();
    await network.getByRole("heading", { name: "Ответ по запросу", exact: true }).waitFor();
  } finally {
    devicePage.resolve();
    firstPage.resolve();
    home.resolve();
    latePage.resolve();
    slowPage.resolve();
  }
});

test("browser-android-manual-shelf Ручная полка показывает сохранённые книги до ответа сервера", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t, { listDefault: true, viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin;
  const android = "http://reader.test.mygo.localhost";
  const shelf = { id: "a".repeat(32), name: "Первая полка", sync_pending: true };
  const second = { id: "b".repeat(32), name: "Вторая полка" };
  const book = (id, title) => ({
    id: id.repeat(32), format: "epub", availability: "present", metadata: { title, language: "ru", isbn: "9780306406157" },
  });
  const deviceBook = { ...book("c", "Том на устройстве"), device_book: true, downloaded: true, search_remote_id: "d".repeat(32) };
  const alias = book("d", "Серверная копия тома");
  const remote = book("e", "Отдельный том с тем же ISBN");
  const removed = book("f", "Удалённый том");
  const alreadySaved = book("4", "Сохранённый том за пределами первой страницы");
  const secondDevice = { ...book("1", "Второй локальный том"), device_book: true, downloaded: true };
  const secondRemote = book("2", "Второй серверный том");
  const timeoutResponse = Promise.withResolvers(), confirmed = Promise.withResolvers(), delayedPage = Promise.withResolvers();
  const pageRequested = Promise.withResolvers(), secondLocal = Promise.withResolvers(), secondServer = Promise.withResolvers();
  let online = true, revision = 0, serverCalls = 0;
  const device = page.locator('[data-search-group="device"]');
  const server = page.locator('[data-search-group="server"]');
  const nav = page.getByRole("navigation", { name: "Основные разделы" });
  await page.route(android + "/**", async (route) => {
    const { pathname, search, searchParams } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { online, connected: true, downloaded: 2, shelf_revision: revision } });
    if (pathname === "/android/update") return route.fulfill({ status: 204 });
    if (pathname === "/api/v1/collections") return route.fulfill({ json: { items: [shelf, second] } });
    if (pathname === "/api/v1/books" && searchParams.has("collection_id")) {
      const local = searchParams.get("search_scope") === "device";
      assert.equal(searchParams.has("device"), local);
      if (searchParams.get("collection_id") === second.id) {
        if (local) await secondLocal.promise;
        await route.fulfill({ json: { items: [local ? secondDevice : secondRemote], total: 1 } });
        if (!local) secondServer.resolve();
        return;
      }
      if (local) return route.fulfill({ json: { items: [deviceBook], total: 2, limit: 1,
        removed_members: revision ? [] : [removed.id], on_device_ids: [alias.id, alreadySaved.id] } });
      assert.equal(searchParams.get("search_scope"), "server");
      serverCalls++;
      const offset = Number(searchParams.get("offset"));
      if (offset > 0) {
        pageRequested.resolve();
        await delayedPage.promise;
        return route.fulfill({ json: { items: [book("3", "Запоздавшая страница первой полки")], total: 5, limit: 4, offset } }).catch(() => {});
      }
      if (serverCalls === 1) {
        await timeoutResponse.promise;
        return route.fulfill({ status: 504, json: { error: "Сервер не успел ответить" } });
      }
      if (revision) await confirmed.promise;
      return route.fulfill({ json: { items: revision ? [alias, remote, alreadySaved] : [alias, remote, removed, alreadySaved], total: 5, limit: 4, offset } });
    }
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });
  try {
    await page.goto(android + "/#collections");
    await page.getByRole("button", { name: shelf.name, exact: true }).tap();
    await device.getByRole("row", { name: deviceBook.metadata.title, exact: true }).waitFor();
    await server.getByText("Загружаем книги…", { exact: true }).waitFor();
    assert.equal(await server.locator("[data-book]").count(), 0);
    timeoutResponse.resolve();
    await server.getByText("Сервер не успел ответить", { exact: true }).waitFor();
    await device.getByRole("row", { name: deviceBook.metadata.title, exact: true }).waitFor();
    await server.getByRole("button", { name: "Повторить", exact: true }).tap();
    await server.getByRole("row", { name: remote.metadata.title, exact: true }).waitFor();
    assert.equal(await server.locator("[data-book]").count(), 1);
    await page.locator('[data-search-group="opds"]').getByText("Введите запрос, чтобы найти книги во внешних каталогах.", { exact: true }).waitFor();

    revision++;
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    await server.getByText("Загружаем книги…", { exact: true }).waitFor();
    assert.equal(await server.getByRole("row", { name: removed.metadata.title, exact: true }).count(), 0);
    confirmed.resolve();
    await server.getByRole("button", { name: "Далее", exact: true }).tap();
    await pageRequested.promise;
    await nav.getByRole("button", { name: "Коллекции", exact: true }).tap();
    await page.getByRole("button", { name: second.name, exact: true }).tap();
    await secondServer.promise;
    assert.equal(await server.locator("[data-book]").count(), 0);
    secondLocal.resolve();
    delayedPage.resolve();
    await device.getByRole("row", { name: secondDevice.metadata.title, exact: true }).waitFor();
    await server.getByRole("row", { name: secondRemote.metadata.title, exact: true }).waitFor();
    assert.equal(await page.getByRole("row", { name: "Запоздавшая страница первой полки", exact: true }).count(), 0);

    online = false;
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    await server.getByText("Сервер недоступен", { exact: true }).waitFor();
    await device.getByRole("row", { name: secondDevice.metadata.title, exact: true }).waitFor();
  } finally {
    timeoutResponse.resolve();
    confirmed.resolve();
    delayedPage.resolve();
    secondLocal.resolve();
  }
});

test("browser-android-shelf-cache Список полок обновляется по ревизии профиля", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin;
  const android = "http://reader.test.mygo.localhost";
  const shelf = (id, name) => ({ id: id.repeat(32), name });
  const cached = shelf("a", "Сохранённая полка");
  const stale = shelf("b", "Устаревшая полка");
  const current = shelf("c", "Обновлённая полка");
  let status = { online: true, connected: true, auth_mode: "account", shelf_revision: 1 };
  let list = { items: [cached], shelf_revision: 1 };
  const delayed = Promise.withResolvers(), requested = Promise.withResolvers(), delivered = Promise.withResolvers();
  let block = false;
  await page.route(android + "/**", async (route) => {
    const { pathname, search } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: status });
    if (pathname === "/android/update") return route.fulfill({ status: 204 });
    if (pathname === "/api/v1/collections") {
      const snapshot = list;
      if (block) {
        block = false;
        requested.resolve();
        await delayed.promise;
        await route.fulfill({ json: snapshot }).catch(() => {});
        delivered.resolve();
        return;
      }
      return route.fulfill({ json: snapshot }).catch(() => {});
    }
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });
  const shelfButton = (item) => page.getByRole("button", { name: item.name, exact: true });
  const refresh = () => page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  const waitForList = () => page.waitForResponse((response) => new URL(response.url()).pathname === "/api/v1/collections");
  try {
    await page.goto(android + "/#collections");
    await shelfButton(cached).waitFor();

    status = { ...status, shelf_revision: 2 };
    list = { items: [stale], shelf_revision: 1 };
    const outdated = waitForList();
    await refresh();
    await outdated;
    await shelfButton(cached).waitFor();
    assert.equal(await shelfButton(stale).count(), 0);

    status = { ...status, shelf_revision: 3 };
    list = { items: [current], shelf_revision: 3 };
    await refresh();
    await shelfButton(current).waitFor();
    const offline = waitForList();
    status = { ...status, online: false };
    await refresh();
    await offline;
    await shelfButton(current).waitFor();

    status = { ...status, online: true, shelf_revision: 4 };
    list = { items: [cached, current], shelf_revision: 4 };
    await refresh();
    await shelfButton(cached).waitFor();

    status = { ...status, shelf_revision: 5 };
    list = { items: [stale], shelf_revision: 5 };
    block = true;
    await refresh();
    await requested.promise;
    status = { online: false, connected: false, auth_mode: "", shelf_revision: 0 };
    list = { items: [], shelf_revision: 0 };
    await refresh();
    await shelfButton(current).waitFor({ state: "hidden" });
    delayed.resolve();
    await delivered.promise;
    assert.equal(await shelfButton(stale).count(), 0);
    assert.equal(await shelfButton(cached).count(), 0);
  } finally {
    delayed.resolve();
  }
});

test("browser-mobile-apk-opds OPDS остаётся доступен без домашнего сервера и показывает сохранённую книгу", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin;
  const android = "http://reader.test.mygo.localhost";
  const source = { id: "trusted-opds", name: "Книжный OPDS", kind: "opds", enabled: true, url: "https://catalog.example.test/opds" };
  const folder = { id: "server-folder", name: "Папка на сервере", kind: "files", enabled: true };
  const title = "Дом на солнечной стороне";
  const publication = { metadata: { title, description: "Небольшая история.", authors: ["Автор каталога"] } };
  const book = { ...publication, id: "0123456789abcdef0123456789abcdef", format: "fb2", availability: "present", cover_source: "embedded" };
  const file = { format: "fb2", url: "https://catalog.example.test/books/home.fb2" };
  const acquired = [];
  let online = true;
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search } = new URL(route.request().url());
    if (pathname === "/android/status") {
      const saved = acquired.includes(false);
      return route.fulfill({ json: { online, connected: true, opds_available: true, downloaded: Number(saved), pending: Number(saved) } });
    }
    if (pathname === "/android/update") return route.fulfill({ status: 204 });
    if (pathname === "/api/v1/sources") return route.fulfill({ json: { items: online ? [source, folder] : [source] } });
    if (pathname === `/api/v1/sources/${source.id}/browse`)
      return route.fulfill({ json: { title: source.name, url: source.url, entries: [{ ...publication, links: [file] }] } });
    if (pathname === `/api/v1/sources/${source.id}/acquire`) {
      assert.equal(route.request().method(), "POST");
      assert.equal(route.request().postDataJSON().location.url, file.url);
      acquired.push(online);
      return route.fulfill({ json: online ? { ...book, duplicate: true } : { ...book, device_book: true, downloaded: true } });
    }
    const headers = route.request().headers();
    delete headers.origin;
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search, headers }) });
  });

  const drawer = drawerToggle(page);
  const sidebar = page.getByRole("complementary", { name: "Навигация и фильтры" });
  await page.goto(android);
  await drawer.tap();
  await sidebar.getByRole("button", { name: folder.name, exact: true }).waitFor();
  await sidebar.getByRole("button", { name: source.name, exact: true }).tap();
  await page.waitForURL(/#opds$/);

  const download = page.getByRole("button", { name: "Скачать FB2", exact: true });
  const preview = page.getByRole("dialog", { name: "Предпросмотр книги" });
  await download.tap();
  await preview.getByText("Книга уже есть в библиотеке.", { exact: true }).waitFor();
  await preview.getByRole("button", { name: "Отмена", exact: true }).tap();

  online = false;
  await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  const back = page.getByRole("button", { name: "В библиотеку", exact: true });
  await back.waitFor();
  assert.equal(new URL(page.url()).hash, "#opds");
  await download.tap();
  await preview.getByText("Сохранено на устройстве. Книга синхронизируется при подключении к домашнему серверу.", { exact: true }).waitFor();
  await preview.getByRole("heading", { name: title, exact: true }).waitFor();
  await preview.getByRole("button", { name: "Читать", exact: true }).waitFor();
  assert.deepEqual(acquired, [true, false]);

  await preview.getByRole("button", { name: "Отмена", exact: true }).tap();
  await back.tap();
  await drawer.tap();
  await sidebar.getByRole("button", { name: source.name, exact: true }).waitFor();
	assert.equal(await sidebar.getByRole("button", { name: folder.name, exact: true }).isDisabled(), true);
  assert.equal(await sidebar.getByRole("button", { name: "Управление источниками", exact: true }).count(), 0);
  await page.goto(android);
  await drawer.tap();
  await sidebar.getByRole("button", { name: source.name, exact: true }).tap();
  await page.waitForURL(/#opds$/);
  await download.waitFor();
});

for (const [locale, labels] of [
  ["ru-RU", {"unavailable": "Не удалось загрузить новинки OPDS. Проверьте подключение к интернету.", "opds": "Новинки OPDS", "retry": "Повторить", "catalog": "Действия каталога", "widgets": "Настроить виджеты", "save": "Сохранить"}],
  ["kk-KZ", {"unavailable": "OPDS жаңалықтарын жүктеу мүмкін болмады. Интернет қосылымын тексеріңіз.", "opds": "OPDS жаңалықтары", "retry": "Қайталау", "catalog": "Каталог әрекеттері", "widgets": "Виджеттерді баптау", "save": "Сақтау"}]
]) test(`browser-discovery-opds ${locale} Новинки появляются первыми в APK без подключения к домашнему серверу`, { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { locale, viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const source = { id: "flibusta-opds", name: "Flibusta OPDS", kind: "opds", enabled: true, url: "https://flibusta.is/opds" };
  const independentReads = Promise.withResolvers();
  let unavailable = true, remoteRecommendations = 0, browseRequests = 0;
  t.after(() => independentReads.resolve());
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search, searchParams } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { connected: false, online: false, opds_available: true, downloaded: 0 } });
    if (pathname === "/api/v1/sources") return route.fulfill({ json: { items: [source] } });
    if (pathname === "/api/v1/discovery") remoteRecommendations++;
    if (pathname === "/android/discovery") {
      await independentReads.promise;
      return route.fulfill({ json: { items: [], total: 0 } }).catch(() => {});
    }
    if (pathname === `/api/v1/sources/${source.id}/browse`) {
      browseRequests++;
      if (unavailable) return route.fulfill({ status: 502, json: { error: "Каталог недоступен" } });
      const news = `${source.url}/new/0`;
      return route.fulfill({ json: searchParams.get("url") ? { url: news, entries: [
        { key: "first", metadata: { title: "Новинка без домашнего сервера" } },
      ] } : { url: source.url, links: [{ title: "Новинки", rel: "http://opds-spec.org/sort/new", url: news }] } });
    }
    const headers = { ...route.request().headers() };
    if (headers.origin === android) headers.origin = backend;
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search, headers }) });
  });
  await page.goto(android);
  const shelf = page.locator('[data-discovery-lane="opds"]');
  await shelf.getByText(labels.unavailable, { exact: true }).waitFor();
  assert.equal(await page.locator(".library-discovery h2").first().innerText(), labels.opds);
  const before = await shelf.evaluate((element) => element.offsetHeight);
  unavailable = false;
  await shelf.getByRole("button", { name: labels.retry, exact: true }).tap();
  const publication = shelf.getByRole("button", { name: "Новинка без домашнего сервера", exact: true });
  await publication.waitFor();
  assert.equal(await publication.getAttribute("aria-disabled"), "false");
  assert.equal(await shelf.evaluate((element) => element.offsetHeight), before);
  assert.equal(remoteRecommendations, 0);
  independentReads.resolve();
  await page.getByRole("button", { name: labels.catalog, exact: true }).tap();
  await page.getByText(labels.widgets, { exact: true }).tap();
  const dialog = page.getByRole("dialog", { name: labels.widgets });
  await dialog.getByRole("checkbox", { name: labels.opds }).uncheck();
  await dialog.getByRole("button", { name: labels.save, exact: true }).tap();
  await dialog.waitFor({ state: "hidden" });
  assert.equal(await shelf.count(), 0);
  const requests = browseRequests;
  await page.reload();
  await page.locator('[data-discovery-lane="genres"]').waitFor();
  assert.equal(await shelf.count(), 0);
  assert.equal(browseRequests, requests);
  assert.equal((await page.request.get(backend + "/api/v1/settings").then((r) => r.json())).library.hidden_discovery.includes("opds"), true);
});

test("browser-discovery-bounded Android ограничивает карточки новинок и открывает весь список по частям", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const source = { id: "flibusta-opds", name: "Тестовый OPDS", kind: "opds", enabled: true, url: "https://flibusta.is/opds" };
  const news = source.url + "/new";
  const entries = Array.from({ length: 144 }, (_, i) => ({
    key: `new-${i}`, metadata: { title: `Новинка №${i + 1}` },
    links: [{ url: `https://flibusta.is/b/${i + 1}/fb2`, format: "fb2" }],
  }));
  let requests = 0;
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search, searchParams } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { connected: false, online: false, opds_available: true, downloaded: 0 } });
    if (pathname === "/android/discovery") return route.fulfill({ json: { items: [], total: 0 } });
    if (pathname === "/api/v1/sources") return route.fulfill({ json: { items: [source] } });
    if (pathname === `/api/v1/sources/${source.id}/browse`) {
      if (!searchParams.get("url")) return route.fulfill({ json: { url: source.url, links: [{ title: "Новинки", rel: "http://opds-spec.org/sort/new", url: news }] } });
      assert.equal(searchParams.get("url"), news);
      requests++;
      return route.fulfill({ json: { url: news, entries } });
    }
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });
  await page.goto(android);
  const shelf = page.locator('[data-discovery-lane="opds"]');
  await shelf.getByRole("button", { name: "Новинка №1", exact: true }).waitFor();
  assert.equal(await shelf.locator(".discovery-card").count(), 60);
  await shelf.getByRole("button", { name: "Открыть каталог новинок", exact: true }).tap();
  await page.getByRole("heading", { name: "Новинка №60", exact: true }).waitFor();
  assert.equal(await page.locator(".opds-entry").count(), 60);
  await page.getByRole("button", { name: "Следующая страница", exact: true }).tap();
  const next = page.locator(".opds-entry").filter({ has: page.getByRole("heading", { name: "Новинка №61", exact: true }) });
  await next.waitFor();
  assert.equal(await next.getByRole("button", { name: "Скачать FB2", exact: true }).getAttribute("data-index"), "60");
  assert.equal(await page.locator(".opds-entry").count(), 60);
  await page.getByRole("button", { name: "Следующая страница", exact: true }).tap();
  await page.getByRole("heading", { name: "Новинка №144", exact: true }).waitFor();
  assert.equal(await page.locator(".opds-entry").count(), 24);
  assert.equal(requests, 2);
});

test("browser-catalog-loading Загрузка сетки и обложки сохраняет размер карточки", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t);
  await page.evaluate(() => localStorage.setItem("libreshelf.coverSize", "187"));
  const book = { id: "39491bd5d5d04bdca41381219c18dfa1", format: "epub", availability: "present",
    metadata: { title: "Книга с медленной обложкой", authors: ["Тестовый автор"] } };
  const catalog = Promise.withResolvers(), cover = Promise.withResolvers();
  const png = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAIAAAACCAIAAAD91JpzAAAAEElEQVR4nGOYHWEIRAwQCgAhpgSRczeo2wAAAABJRU5ErkJggg==", "base64");
  await page.addInitScript(() => {
    const decode = HTMLImageElement.prototype.decode;
    HTMLImageElement.prototype.decode = function () {
      const decoded = decode.call(this);
      return this.closest(".cover-wrap") ? decoded.then(() => new Promise((resolve) => { window.finishCoverDecode = resolve; })) : decoded;
    };
  });
  await page.route("**/api/v1/books?*", async (route) => {
    await catalog.promise;
    await route.fulfill({ json: { items: [book], total: 1 } });
  });
  await page.route(`**/api/v1/books/${book.id}/cover`, async (route) => {
    await cover.promise;
    await route.fulfill({ body: png, contentType: "image/png" });
  });

  try {
    await page.reload();
    const loading = page.locator(".book-grid.catalog-placeholder");
    await loading.waitFor();
    assert.equal(await page.locator("#catalog-scroll").getAttribute("aria-busy"), "true");
    assert.equal(await loading.evaluate((grid) => getComputedStyle(grid).animationIterationCount), "2");
    assert.equal(await loading.evaluate((grid) => getComputedStyle(grid).getPropertyValue("--cover-width")), "187px");
    const bounds = await loading.locator(".cover-wrap").first().boundingBox();
    catalog.resolve();
    const image = page.locator(`[data-book="${book.id}"] .cover-wrap img`);
    await image.locator("..").waitFor();
    await page.waitForFunction((id) => document.querySelector(`[data-book="${id}"] img`).classList.contains("cover-loading"), book.id);
    assert.deepEqual(await image.boundingBox(), bounds);
    assert.equal(await page.locator("#catalog-scroll").getAttribute("aria-busy"), "false");

    cover.resolve();
    await page.waitForFunction(() => typeof window.finishCoverDecode === "function");
    assert.equal(await image.evaluate((item) => item.classList.contains("cover-loading")), true);
    await page.evaluate(() => window.finishCoverDecode());
    await page.waitForFunction((id) => {
      const image = document.querySelector(`[data-book="${id}"] img`);
      return image?.classList.contains("cover-arrived") && image.naturalWidth > 0;
    }, book.id);
    assert.deepEqual(await image.boundingBox(), bounds);
    assert.equal(await image.evaluate((item) => getComputedStyle(item).animationName), "cover-arrive");
    await page.emulateMedia({ reducedMotion: "reduce" });
    assert.equal(await image.evaluate((item) => getComputedStyle(item).animationName), "none");
  } finally {
    catalog.resolve();
    cover.resolve();
  }
});

test("browser-catalog-loading-eink Первичная загрузка списка E-Ink статична, запасная обложка остаётся до замены", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { listDefault: true, viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const book = { id: "6fdd517ba90f4d87886577a8dc2ad414", format: "epub", availability: "present",
    cover_source: "embedded", metadata_state: "enriched", metadata: { title: "Книга с запасной обложкой" } };
  const catalog = Promise.withResolvers(), nextCover = Promise.withResolvers(), cover = Promise.withResolvers();
  const png = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAIAAAACCAIAAAD91JpzAAAAEElEQVR4nGOYHWEIRAwQCgAhpgSRczeo2wAAAABJRU5ErkJggg==", "base64");
  let requests = 0;
  await page.addInitScript(() => {
    let covers = 0;
    const decode = HTMLImageElement.prototype.decode;
    HTMLImageElement.prototype.decode = function () {
      const decoded = decode.call(this);
      if (!this.isConnected && this.src.startsWith("blob:") && ++covers === 2) {
        return decoded.then(() => new Promise((resolve) => { window.finishCoverDecode = resolve; }));
      }
      return decoded;
    };
  });
  const geometry = (image) => image.evaluate((element) => {
    const { x, y, width, height } = element.getBoundingClientRect();
    return { x, y: y + element.closest("#catalog-scroll").scrollTop, width, height };
  });
  await page.route("**/api/v1/settings", async (route) => {
    const response = await route.fetch();
    const settings = await response.json();
    settings.appearance.theme = "eink";
    await route.fulfill({ response, json: settings });
  });
  await page.route("**/api/v1/books?*", async (route) => {
    await catalog.promise;
    await route.fulfill({ json: { items: [book], total: 1 } });
  });
  await page.route(`**/api/v1/books/${book.id}/cover`, async (route) => {
    const first = ++requests === 1;
    if (!first) {
      nextCover.resolve();
      await cover.promise;
    }
    await route.fulfill({ body: png, contentType: "image/png", headers: { "X-LibreShelf-Cover-State": first ? "fallback" : "ready" } });
  });
  try {
    await page.reload();
    const loading = page.locator(".book-list.catalog-placeholder");
    await loading.waitFor();
    assert.equal(await page.locator("html").getAttribute("data-theme"), "eink");
    assert.equal(await loading.evaluate((table) => getComputedStyle(table).animationName), "none");
    const row = loading.locator("tbody tr").first();
    await row.scrollIntoViewIfNeeded();
    const bounds = await geometry(row.locator(".list-cover"));
    catalog.resolve();
    const image = page.locator(`[data-book="${book.id}"] .list-cover`);
    await image.waitFor();
    await image.scrollIntoViewIfNeeded();
    await page.waitForFunction((id) => document.querySelector(`[data-book="${id}"] img`)?.src.startsWith("blob:"), book.id);
    const fallback = await image.getAttribute("src");
    assert.equal(await image.evaluate((img) => img.classList.contains("cover-arrived")), false);

    await nextCover.promise;
    assert.equal(await image.getAttribute("src"), fallback);
    assert.deepEqual(await geometry(image), bounds);
    cover.resolve();
    await page.waitForFunction(() => typeof window.finishCoverDecode === "function");
    assert.equal(await image.getAttribute("src"), fallback);
    await page.evaluate(() => window.finishCoverDecode());
    await page.waitForFunction(({ id, fallback }) => {
      const image = document.querySelector(`[data-book="${id}"] img`);
      return image?.src.startsWith("blob:") && image.src !== fallback && image.naturalWidth > 0;
    }, { id: book.id, fallback });
    assert.equal(await image.evaluate((img) => getComputedStyle(img).animationName), "none");
    assert.deepEqual(await geometry(image), bounds);
  } finally {
    catalog.resolve();
    cover.resolve();
  }
});

test("browser-covers-bounded Android ограничивает одновременную загрузку обложек в длинном списке", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { listDefault: true, viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const books = Array.from({ length: 60 }, (_, i) => ({
    id: (i + 1).toString(16).padStart(32, "0"), format: "epub", availability: "present",
    cover_source: "embedded", metadata_state: "enriched", metadata: { title: `Книга ${i + 1}` },
  }));
  const pending = Promise.withResolvers(), wave = Promise.withResolvers();
  const png = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAIAAAACCAIAAAD91JpzAAAAEElEQVR4nGOYHWEIRAwQCgAhpgSRczeo2wAAAABJRU5ErkJggg==", "base64");
  let active = 0, peak = 0;
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { connected: false, online: false, downloaded: books.length } });
    if (pathname === "/android/discovery") return route.fulfill({ json: { items: [], total: 0 } });
    if (pathname === "/api/v1/books") return route.fulfill({ json: { items: books, total: books.length } });
    const cover = /^\/api\/v1\/books\/([a-f0-9]+)(\/cover)?$/.exec(pathname);
    if (cover?.[2]) {
      peak = Math.max(peak, ++active);
      if (active >= 4) wave.resolve();
      try {
        await pending.promise;
        return await route.fulfill({ body: png, contentType: "image/png" });
      } finally {
        active--;
      }
    }
    if (cover) return route.fulfill({ json: books.find((book) => book.id === cover[1]) });
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });
  await page.goto(android);
  const row = page.getByRole("row", { name: "Книга 1", exact: true });
  await row.scrollIntoViewIfNeeded();
  try {
    await Promise.race([wave.promise, delay(3500).then(() => assert.fail("Недостаточно видимых книг для проверки"))]);
    await delay(200);
    assert.equal(peak, 4);
  } finally {
    pending.resolve();
  }
  await page.waitForFunction(() => {
    const image = document.querySelector(".list-cover");
    return image?.src.startsWith("blob:") && image.naturalWidth > 0;
  });
  await page.getByRole("row", { name: "Книга 40", exact: true }).scrollIntoViewIfNeeded();
  await page.waitForFunction(() => {
    const image = document.querySelector('tr[aria-label="Книга 40"] .list-cover');
    return image?.src.startsWith("blob:") && image.naturalWidth > 0;
  });
});

test("browser-filtered-drawer-count Все книги в шторке учитывают фильтры каталога и область устройства", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const books = [
    ["Река", "fb2", "sf", "reading", true], ["Гора", "fb2", "sf", "unread", false],
    ["Океан", "epub", "sf", "unread", true], ["Лес", "fb2", "history", "unread", true],
    ["Город", "epub", "history", "unread", false],
  ].map(([title, format, genre, status, downloaded], i) => ({
    id: String(i + 1).padStart(32, "0"), format, downloaded, availability: "present",
    metadata: { title, genres: [genre], language: "ru" }, state: { status },
  }));
  let online = true;
  const started = Promise.withResolvers(), release = Promise.withResolvers(), late = Promise.withResolvers();
  const offlineCount = Promise.withResolvers(), confirmOffline = Promise.withResolvers();
  const received = [];
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search, searchParams } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { online, connected: true, downloaded: 3 } });
    if (pathname === "/android/update" || pathname.endsWith("/cover")) return route.fulfill({ status: 404 });
    if (pathname === "/api/v1/facets") return route.fulfill({ json: {
      total: online ? 5 : 3, offline: !online,
      genres: [{ value: "sf", label: "Фантастика", count: 3 }],
      formats: [{ value: "fb2", label: "FB2", count: 3 }], languages: [],
    } });
    if (pathname === "/api/v1/stats") return route.fulfill({ json: { books: online ? 5 : 3, reading: 1 } });
    if (pathname === "/api/v1/books") {
      received.push(searchParams);
      const q = searchParams.get("q") || "", status = searchParams.get("status");
      const limit = Number(searchParams.get("limit") || 60), offset = Number(searchParams.get("offset") || 0);
      const list = books.filter((book) => (online && searchParams.get("device") !== "true" || book.downloaded) &&
        (!status || book.state.status === status) && book.metadata.title.toLowerCase().includes(q.toLowerCase()) &&
        ["genre", "format"].every((key) => !searchParams.has(key) || searchParams.getAll(key).includes(key === "genre" ? book.metadata.genres[0] : book.format)));
      const result = { json: { items: list.slice(offset, offset + limit), total: list.length } };
      if (q === "река" && !status && limit === 1) {
        started.resolve();
        await release.promise;
        await route.fulfill(result).catch(() => {});
        late.resolve();
        return;
      }
      if (!online && !status && limit === 1) {
        offlineCount.resolve();
        await confirmOffline.promise;
      }
      return route.fulfill(result);
    }
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });

  try {
    await page.goto(`${android}/#library`);
    const catalogCount = page.locator(".catalog-main .result-count");
    const side = page.locator(".sidebar");
    const total = side.locator('[data-section="all"] .count');
    const waitTotal = (number) => total.getByText(String(number), { exact: true }).waitFor();
    await catalogCount.getByText("5 книг", { exact: true }).waitFor();
    await drawerToggle(page).tap();
    await waitTotal(5);
    await side.locator('[data-filter="genre"][value="sf"]').check();
    await waitTotal(3);
    await side.locator('[data-filter="format"][value="fb2"]').check();
    await waitTotal(2);
    assert.equal(await catalogCount.textContent(), "2 книги");

    await side.locator('[data-section="reading"]').tap();
    await catalogCount.getByText("1 книга", { exact: true }).waitFor();
    await drawerToggle(page).tap();
    await waitTotal(2);
    assert.equal(await side.locator('[data-section="reading"] .count').textContent(), "1");
    await drawerToggle(page).tap();
    const matching = page.waitForResponse((response) => new URL(response.url()).searchParams.get("q") === "река");
    await catalogSearch(page).fill("река");
    await matching;
    await drawerToggle(page).tap();
    await started.promise;
    await drawerToggle(page).tap();
    await catalogSearch(page).fill("нет совпадений");
    await page.locator('[data-search-group="device"]').getByText("Совпадений нет", { exact: true }).waitFor();
    await page.locator('[data-search-group="server"]').getByText("Совпадений нет", { exact: true }).waitFor();
    await drawerToggle(page).tap();
    await waitTotal(0);
    release.resolve();
    await late.promise;
    await page.evaluate(() => new Promise(requestAnimationFrame));
    await waitTotal(0);
    assert.ok(received.some((params) => params.get("limit") === "1" && params.get("genre") === "sf" && params.get("format") === "fb2" && !params.has("status")));

    await drawerToggle(page).tap();
    await catalogSearch(page).fill("");
    await catalogCount.getByText("1 книга", { exact: true }).waitFor();
    await drawerToggle(page).tap();
    await waitTotal(2);
    online = false;
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    await offlineCount.promise;
    await total.waitFor({ state: "hidden" });
    confirmOffline.resolve();
    await waitTotal(1);
    await drawerToggle(page).tap();
    await page.getByRole("button", { name: "Действия каталога", exact: true }).tap();
    await page.getByRole("menuitem", { name: "Сбросить фильтры", exact: true }).tap();
    await catalogCount.getByText("3 книги", { exact: true }).waitFor();
    await drawerToggle(page).tap();
    await waitTotal(3);

    await drawerToggle(page).tap();
    await catalogSearch(page).fill("океан");
    await findBook(page, "Океан");
    await drawerToggle(page).tap();
    await waitTotal(1);
  } finally {
    release.resolve();
    confirmOffline.resolve();
  }
});

test("browser-android-facets Фильтры переживают тайм-аут и переключаются между каталогами", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true, listDefault: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const serverBook = { id: "0123456789abcdef0123456789abcdef", format: "fb2", metadata: { title: "Книга сервера", language: "ru", genres: ["sf"] },
    availability: "present", metadata_state: "enriched", state: { status: "unread" } };
  const localBook = { ...serverBook, id: "1234567890abcdef1234567890abcdef", format: "epub", metadata: { title: "Книга на устройстве", language: "en", genres: ["history"] } };
  const facetResult = (local) => ({
    total: local ? 1 : 431583,
    genres: [{ value: local ? "history" : "sf", label: local ? "История" : "Фантастика", count: 1 }],
    languages: [{ value: local ? "en" : "ru", label: local ? "English" : "Русский", count: 1 }],
    formats: [{ value: local ? "epub" : "fb2", label: local ? "epub" : "fb2", count: 1 }],
    offline: local,
  });
  let online = true, facetFailure = false, allowFallback = false, requests = 0;
  const first = Promise.withResolvers(), reconnect = Promise.withResolvers();
  let delayReconnect = false;
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { online, connected: true, auth_mode: "token", downloaded: 1 } });
    if (pathname === "/api/v1/stats") return route.fulfill({ json: { books: online ? 431583 : 1 } });
    if (pathname === "/api/v1/books") {
      const items = [online ? serverBook : localBook];
      return route.fulfill({ json: { items, total: online ? 431583 : 1 } });
    }
    if (pathname === "/api/v1/sources") return route.fulfill({ json: { items: online ? [{ id: "home", name: "Домашний каталог", kind: "files", enabled: true }] : [], offline: !online } });
    if (pathname === "/api/v1/facets") {
      if (new URLSearchParams(search).get("device") === "true") return route.fulfill({ json: facetResult(true) });
      const request = ++requests;
      if (request === 1) await first.promise;
      if (request <= 2 || facetFailure) return route.fulfill({ status: 504, json: { code: "server_timeout", error: "Сервер занят" } });
      if (delayReconnect) await reconnect.promise;
      return route.fulfill({ json: facetResult(!online || allowFallback) });
    }
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });
  await page.clock.install();
  try {
    await page.goto(android);
    await page.getByRole("row", { name: "Книга сервера", exact: true }).waitFor();
    await drawerToggle(page).tap();
    const sidebar = page.locator("#catalog-sidebar");
    const remoteGenre = sidebar.locator('[data-filter="genre"][value="sf"]');
    const localGenre = sidebar.locator('[data-filter="genre"][value="history"]');
    await sidebar.getByRole("button", { name: "Домашний каталог", exact: true }).waitFor();
    await sidebar.getByText("Показаны значения с устройства", { exact: true }).waitFor();
    await sidebar.getByText("Загружаем фильтры сервера…", { exact: true }).waitFor();
    await localGenre.waitFor();
    assert.match(await sidebar.locator('[data-section="all"]').innerText(), /431\s*583/);
    assert.equal(requests, 1, "Открытие шторки не прерывает первый запрос");
    first.resolve();
    const retry = sidebar.getByRole("button", { name: "Повторить загрузку фильтров", exact: true });
    await retry.waitFor();
    await sidebar.getByText("Фильтры сервера временно недоступны", { exact: true }).waitFor();
    assert.ok(await localGenre.isVisible(), "Локальные значения остаются после ошибки сервера");
    assert.equal(requests, 2, "После тайм-аута выполняется одна автоматическая попытка");
    await retry.tap();
    await remoteGenre.waitFor();
    assert.equal(await localGenre.count(), 0);
    for (const [kind, value] of [["language", "ru"], ["format", "fb2"]])
      await sidebar.locator(`[data-filter="${kind}"][value="${value}"]`).waitFor();
    assert.equal(await remoteGenre.locator("..").locator("small").innerText(), "1");
    const remoteQuery = page.waitForResponse((response) => new URL(response.url()).searchParams.get("genre") === "sf" && response.ok());
    await remoteGenre.check();
    await remoteQuery;
    await remoteGenre.uncheck();

    facetFailure = true;
    await page.evaluate(() => window.dispatchEvent(new Event("online")));
    await retry.waitFor();
    assert.ok(await remoteGenre.isVisible(), "Кеш сервера переживает ошибку обновления");

    facetFailure = false;
    allowFallback = true;
    const fallback = page.waitForResponse((response) => new URL(response.url()).pathname === "/api/v1/facets" && response.ok());
    await retry.tap();
    await fallback;
    assert.ok(await remoteGenre.isVisible(), "Резервный локальный ответ не заменяет кеш сервера");
    assert.equal(await localGenre.count(), 0);

    online = false;
    await page.clock.runFor(2500);
    await localGenre.waitFor();
    for (const [kind, value] of [["language", "en"], ["format", "epub"]])
      await sidebar.locator(`[data-filter="${kind}"][value="${value}"]`).waitFor();
    assert.equal(await remoteGenre.count(), 0);
    const localQuery = page.waitForRequest((request) => new URL(request.url()).searchParams.get("genre") === "history");
    await localGenre.check();
    await localQuery;
    await localGenre.uncheck();

    allowFallback = false;
    delayReconnect = true;
    online = true;
    await page.clock.runFor(3000);
    await remoteGenre.waitFor();
    assert.equal(await localGenre.count(), 0);
  } finally {
    first.resolve();
    reconnect.resolve();
  }
});

test("browser-android-device-facets Импортированный CBR доступен в фильтрах устройства при активном сервере", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true, listDefault: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const serverBook = { id: "0123456789abcdef0123456789abcdef", format: "epub", metadata: { title: "Книга сервера" },
    availability: "present", metadata_state: "enriched", state: { status: "unread" } };
  const comic = { ...serverBook, id: "1234567890abcdef1234567890abcdef", format: "cbr",
    metadata: { title: "Комикс в очереди импорта" }, device_book: true, pending: true };
  const zippedComic = { ...comic, id: "2234567890abcdef1234567890abcdef", format: "cbz", metadata: { title: "Комикс в ZIP" } };
  let imported = false, holdServer = false;
  const started = Promise.withResolvers(), finish = Promise.withResolvers();
  const applying = Promise.withResolvers(), finishApply = Promise.withResolvers();
  t.after(() => finish.resolve());
  await page.route(`${android}/**`, async (route) => {
    const { pathname, searchParams, search } = new URL(route.request().url());
    const device = searchParams.get("device") === "true";
    if (pathname === "/android/status")
      return route.fulfill({ json: { online: true, connected: true, auth_mode: "token", downloaded: imported ? 2 : 0 } });
    if (pathname === "/android/import") {
      imported = true;
      return route.fulfill({ status: 204 });
    }
    if (pathname === "/api/v1/books") {
      const items = (device ? (imported ? [comic, zippedComic] : []) : [serverBook])
        .filter((book) => !searchParams.has("format") || searchParams.getAll("format").includes(book.format));
      if (device && searchParams.get("format") === "cbr") {
        applying.resolve();
        await finishApply.promise;
      }
      return route.fulfill({ json: { items, total: items.length } });
    }
    if (pathname === "/api/v1/facets") {
      if (!device && holdServer) {
        started.resolve();
        await finish.promise;
      }
      const formats = (device ? (imported ? ["cbr", "cbz"] : []) : ["epub"])
        .map((format) => ({ value: format, label: format, count: 1 }));
      return route.fulfill({ json: { total: formats.length, genres: [], languages: [], formats, offline: device } });
    }
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });
  await page.goto(android);
  await page.getByRole("row", { name: serverBook.metadata.title, exact: true }).waitFor();
  const sidebar = page.locator("#catalog-sidebar");
  const serverFormat = sidebar.locator('[data-filter="format"][value="epub"]');
  const localFormat = sidebar.locator('[data-filter="format"][value="cbr"]');
  await drawerToggle(page).tap();
  await serverFormat.waitFor();
  assert.equal(await localFormat.count(), 0);
  await sidebar.getByRole("button", { name: "Закрыть", exact: true }).tap();
  await page.getByRole("button", { name: "Действия каталога", exact: true }).tap();
  const completedImport = page.waitForResponse((response) => new URL(response.url()).pathname === "/android/import");
  await page.getByRole("menuitem", { name: "Выбрать файлы", exact: true }).tap();
  assert.equal((await completedImport).status(), 204);

  holdServer = true;
  await page.evaluate(() => window.dispatchEvent(new Event("online")));
  await started.promise;
  const cancelledServer = page.waitForEvent("requestfailed", (request) => new URL(request.url()).pathname === "/api/v1/facets" && !new URL(request.url()).search);
  await drawerToggle(page).tap();
  await sidebar.locator('[data-section="device"]').tap();
  await cancelledServer;
  finish.resolve();
  holdServer = false;
  await page.getByRole("row", { name: comic.metadata.title, exact: true }).waitFor();
  await drawerToggle(page).tap();
  await localFormat.waitFor();
  await sidebar.getByText("Фильтры по книгам на устройстве", { exact: true }).waitFor();
  assert.equal(await localFormat.locator("..").locator("small").innerText(), "1");
  assert.equal(await serverFormat.count(), 0);
  await sidebar.getByRole("button", { name: "Закрыть", exact: true }).tap();
  const filters = page.getByRole("button", { name: "Все фильтры", exact: true });
  await filters.focus();
  await filters.tap();
  const dialog = page.getByRole("dialog", { name: "Найдите именно свою книгу", exact: true });
  const modalFormat = (value) => dialog.locator(`input[name="format"][value="${value}"]`);
  await modalFormat("cbz").waitFor();
  assert.equal(await modalFormat("epub").count(), 0);
  await modalFormat("cbr").check();
  const filteredDevice = page.waitForResponse((response) => {
    const url = new URL(response.url());
    return url.pathname === "/api/v1/books" && url.searchParams.get("device") === "true" && url.searchParams.get("format") === "cbr";
  });
  try {
    await dialog.getByRole("button", { name: "Применить фильтры", exact: true }).tap();
    await applying.promise;
    await dialog.waitFor({ state: "hidden", timeout: 2000 });
    await page.locator("#catalog-drawer").waitFor({ state: "hidden" });
    await page.waitForFunction(() => document.activeElement?.id === "catalog-filters", undefined, { timeout: 2000 });
  } finally {
    finishApply.resolve();
  }
  assert.ok((await filteredDevice).ok());
  await page.getByRole("row", { name: comic.metadata.title, exact: true }).waitFor();
  await page.getByRole("row", { name: zippedComic.metadata.title, exact: true }).waitFor({ state: "detached" });
  await drawerToggle(page).tap();
  assert.match(await sidebar.locator('[data-section="device"]').getAttribute("class"), /\bactive\b/u);
  await sidebar.locator('[data-section="all"]').tap();
  await drawerToggle(page).tap();
  await serverFormat.waitFor();
  assert.equal(await localFormat.count(), 0);
});

test("browser-discovery-retry Повтор ошибки подборки запрашивает только сбойный источник", { timeout: 25000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const items = (label, start, count) => Array.from({ length: count }, (_, n) => ({
    book: { id: (start + n + 1).toString(16).padStart(32, "0"), format: "fb2", downloaded: label === "Устройство",
      metadata: { title: `${label} ${start + n + 1}` }, availability: "present", metadata_state: "enriched" },
  }));
  const deviceOffsets = [], serverOffsets = [];
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search, searchParams } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { online: true, connected: true, downloaded: 13 } });
    if (pathname === "/android/update") return route.fulfill({ status: 204 });
    if (pathname === "/api/v1/sources") return route.fulfill({ json: { items: [] } });
    if (pathname === "/api/v1/books") return route.fulfill({ json: { items: [], total: 0 } });
    if (pathname === "/android/discovery" || pathname === "/api/v1/discovery") {
      if (searchParams.get("lane") !== "genres") return route.fulfill({ json: { items: [], total: 0 } });
      const offset = Number(searchParams.get("offset"));
      if (pathname === "/android/discovery") {
        const firstNextPage = offset === 12 && !deviceOffsets.includes(12);
        deviceOffsets.push(offset);
        if (firstNextPage) return route.fulfill({ status: 504, json: { error: "Устройство не ответило" } });
        return route.fulfill({ json: { items: items("Устройство", offset, offset ? 1 : 12), total: 13 } });
      }
      serverOffsets.push(offset);
      if (serverOffsets.length === 1) return route.fulfill({ status: 504, json: { error: "Сервер не ответил" } });
      return route.fulfill({ json: { items: items("Сервер", 100 + offset, 12), total: 25 } });
    }
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });
  await page.goto(android);
  const lane = page.locator('[data-discovery-lane="genres"]');
  const track = lane.locator(".discovery-track");
  const retry = lane.getByRole("button", { name: "Повторить", exact: true });
  await track.getByText("Устройство 12", { exact: true }).waitFor();
  const first = await track.getByText("Устройство 1", { exact: true }).elementHandle();
  t.after(() => first.dispose());
  await retry.click();
  await track.getByText("Сервер 101", { exact: true }).waitFor();
  assert.deepEqual(serverOffsets, [0, 0]);
  assert.deepEqual(deviceOffsets, [0], "Повтор сервера загрузил следующую страницу устройства");
  assert.equal(await first.evaluate((node) => node.isConnected), true);

  await track.evaluate((el) => { el.scrollLeft = el.scrollWidth; });
  await track.getByText("Сервер 113", { exact: true }).waitFor();
  await retry.click();
  await track.getByText("Устройство 13", { exact: true }).waitFor();
  assert.deepEqual(deviceOffsets, [0, 12, 12]);
  assert.deepEqual(serverOffsets, [0, 0, 12], "Повтор устройства загрузил следующую страницу сервера");
  assert.equal(await first.evaluate((node) => node.isConnected), true);
});

test("browser-discovery-android Ленты сохраняются при переподключении и обновлении каталога", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const source = { id: "cached-feed", name: "Сетевой каталог", kind: "opds", enabled: true, url: "https://catalog.example.test/opds" };
  const book = { id: "0123456789abcdef0123456789abcdef", format: "fb2", metadata: { title: "Книга", authors: ["Автор"], language: "ru" },
    availability: "present", metadata_state: "enriched", state: { status: "unread" } };
  const idAt = (index) => (index + 1).toString(16).padStart(32, "0");
  const seriesItem = (index, author) => ({ book: { ...book, id: idAt(index), metadata: { ...book.metadata, series: "Приключения", authors: [author], series_index: 1 } } });
  const currentTitle = "Подборка текущего подключения", staleTitle = "Подборка старого подключения";
  const delayed = Promise.withResolvers(), localDelayed = Promise.withResolvers(), newPairLocal = Promise.withResolvers();
  let online = false, connected = true, opdsAvailable = true, downloaded = 0, genreRequests = 0, nextRequests = 0;
  let delayNewPairLocal = false;
  t.after(() => delayed.resolve());
  t.after(() => localDelayed.resolve());
  t.after(() => newPairLocal.resolve());
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search, searchParams } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { online, connected, opds_available: opdsAvailable, downloaded } });
    if (pathname === "/android/update") return route.fulfill({ status: 204 });
    if (pathname === "/android/series/order") return route.fulfill({ json: { items: [], total: 0 } });
    if (pathname === "/android/discovery") {
      if (searchParams.get("lane") === "series" && downloaded >= 2) {
        return route.fulfill({ json: { items: [seriesItem(54, "Анна"), seriesItem(55, "Борис")], total: 2 } });
      }
      if (searchParams.get("lane") !== "genres" || downloaded < 2) return route.fulfill({ json: { items: [], total: 0 } });
      await localDelayed.promise;
      if (delayNewPairLocal) await newPairLocal.promise;
      const items = [{ id: idAt(51), title: "Только на устройстве" }, { id: idAt(52), remote_id: idAt(3), title: "Локальный экземпляр" }].map(({ title, ...ids }) => ({
        book: { ...book, ...ids, downloaded: true, metadata: { ...book.metadata, title } },
      }));
      return route.fulfill({ json: { items, total: items.length } });
    }
    if (pathname === "/api/v1/books") return route.fulfill({ json: { items: downloaded ? [{ ...book, metadata: { ...book.metadata, title: `Книга ${downloaded}${online ? "" : " офлайн"}` } }] : [], total: Number(downloaded > 0) } });
    if (pathname === "/api/v1/sources") return route.fulfill({ json: { items: online ? [
      { ...source, url: "" }, { ...source, id: "extra-feed", name: "Другой каталог", url: "" },
      { id: "home-files", name: "Домашние архивы", kind: "files", enabled: true },
    ] : [source], offline: !online } });
    if (pathname === `/api/v1/sources/${source.id}/browse`) {
      const newBooks = `${source.url}/new`;
      return route.fulfill({ json: searchParams.get("url") ? { url: newBooks, entries: [{ key: "new", metadata: { title: "Новинка OPDS" } }] }
        : { url: source.url, links: [{ rel: "http://opds-spec.org/sort/new", url: newBooks }] } });
    }
    if (pathname === "/api/v1/discovery") {
      if (searchParams.get("lane") === "next" && ++nextRequests === 1) return route.fulfill({ status: 500, json: { error: "Подборка недоступна" } });
      if (searchParams.get("lane") === "series") return route.fulfill({ json: { items: [seriesItem(56, "Анна"), seriesItem(57, "Вера")], total: 2 } });
      if (searchParams.get("lane") !== "genres") return route.fulfill({ json: { items: [], total: 0 } });
      const first = ++genreRequests === 1;
      if (first) await delayed.promise;
      const items = Array.from({ length: 6 }, (_, index) => ({
        book: { ...book, id: idAt(index), metadata: { ...book.metadata, title: index ? `Рекомендация ${index}` : first ? staleTitle : currentTitle } },
      }));
      return route.fulfill({ json: { items, total: items.length } }).catch(() => {});
    }
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });
  await page.addInitScript(() => { AbortSignal.any = AbortSignal.timeout = undefined; });
  await page.clock.install();
  await page.goto(android);
  const opds = page.getByRole("button", { name: "Новинка OPDS", exact: true });
  const genres = page.locator('[data-discovery-lane="genres"]');
  const next = page.locator('[data-discovery-lane="next"]');
  const lanes = page.locator(".library-discovery [data-discovery-lane]");
  const opdsCard = await opds.elementHandle();
  t.after(() => opdsCard.dispose());
  await genres.getByText("На устройстве пока нет новых книг по вашим жанрам").waitFor();
  assert.equal(await page.locator(".book-card").count(), 0);
  const laneSizes = () => lanes.evaluateAll((items) => items.map((el) => el.offsetHeight));
  const initialSizes = await laneSizes();
  assert.equal(initialSizes.length, 4);
  assert.equal(new Set(initialSizes).size, 1);
  const initialLanes = await lanes.elementHandles();
  t.after(() => Promise.all(initialLanes.map((el) => el.dispose())));
  const refreshStatus = () => page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  try {
    const pendingRecommendation = page.waitForRequest((request) => /\/discovery\?lane=genres&/.test(request.url()));
    online = true;
    downloaded = 1;
    await refreshStatus();
    await pendingRecommendation;
    await genres.getByText("Загружаем подборку…", { exact: true }).waitFor();
    assert.deepEqual(await laneSizes(), initialSizes);
    await page.getByRole("combobox", { name: "Источник новинок OPDS" }).waitFor();
    await next.getByRole("button", { name: "Повторить", exact: true }).click();
    await next.getByText("Пока нет доступных продолжений серий").waitFor();
    assert.equal(await opdsCard.evaluate((el) => el.isConnected), true);
    await drawerToggle(page).click();
    const sidebar = page.locator("#catalog-sidebar");
    const files = sidebar.getByRole("button", { name: "Домашние архивы", exact: true });
    await files.waitFor();
    assert.equal(await files.isEnabled(), true);
    online = false;
    await refreshStatus();
    await page.locator(".book-card").getByText("Книга 1 офлайн", { exact: true }).waitFor();
    await page.getByRole("combobox", { name: "Источник новинок OPDS" }).waitFor({ state: "hidden" });
    await genres.getByText("На устройстве пока нет новых книг по вашим жанрам").waitFor();
    await sidebar.getByText("Сервер недоступен", { exact: true }).waitFor();
    assert.equal(await files.isVisible(), true);
    assert.equal(await files.isDisabled(), true);
    assert.equal(await sidebar.getByRole("button", { name: "Сетевой каталог", exact: true }).isEnabled(), true);
    await sidebar.getByRole("button", { name: "Закрыть", exact: true }).click();
    online = true;
    await refreshStatus();
    await genres.getByText(currentTitle, { exact: true }).waitFor();
  } finally {
    delayed.resolve();
  }
  const recommendation = await genres.getByText(currentTitle, { exact: true }).elementHandle();
  t.after(() => recommendation.dispose());
  const track = genres.locator(".discovery-track");
  await track.evaluate((el) => { el.scrollLeft = 80; });
  const anchorLeft = await recommendation.evaluate((el) => el.getBoundingClientRect().left);
  const waitLocal = page.waitForRequest((r) => /\/android\/discovery\?lane=genres&/.test(r.url()));
  downloaded = 2;
  await refreshStatus();
  await waitLocal;
  await page.locator(".book-card").getByText("Книга 2", { exact: true }).waitFor();
  localDelayed.resolve();
  const localBooks = track.locator('[data-discovery-device="true"]');
  await localBooks.first().waitFor();
  assert.deepEqual(await track.locator(".discovery-card strong").allTextContents(), ["Только на устройстве", "Локальный экземпляр", currentTitle, "Рекомендация 1", "Рекомендация 2", "Рекомендация 4", "Рекомендация 5"]);
  assert.equal(await recommendation.evaluate((el) => el.getBoundingClientRect().left), anchorLeft);
  const preservedScroll = await track.evaluate((el) => el.scrollLeft);
  assert.equal(await opdsCard.evaluate((el) => el.isConnected), true);
  assert.equal(await recommendation.evaluate((el) => el.isConnected), true);
  assert.equal(await page.getByText(staleTitle, { exact: true }).count(), 0);
  opdsAvailable = false;
  const genresState = async (enabled) => genres.locator(`button[data-discovery-device="false"][aria-disabled="${!enabled}"]`).first().waitFor();
  const opdsState = async (enabled) => opds.and(page.locator(`[aria-disabled="${!enabled}"]`)).waitFor();
  for (let cycle = 0; cycle < 3; cycle++) {
    online = false;
    await refreshStatus();
    await genresState(false);
    await opdsState(false);
    assert.equal(await recommendation.evaluate((el) => el.isConnected), true);
    assert.equal(await opdsCard.evaluate((el) => el.isConnected), true);
    assert.equal(await track.evaluate((el) => el.scrollLeft), preservedScroll);
    assert.equal(await localBooks.and(page.locator('[aria-disabled="true"]')).count(), 0);
    if (cycle < 2) {
      online = true;
      await refreshStatus();
      await genresState(true);
      await opdsState(true);
    }
  }
  assert.equal(genreRequests, 2);
  await page.clock.fastForward(45_000);
  await genresState(false);
  await opdsState(false);
  assert.equal(await recommendation.evaluate((el) => el.isConnected), true);
  assert.equal(await opdsCard.evaluate((el) => el.isConnected), true);
  assert.deepEqual(await laneSizes(), initialSizes);
  online = true;
  await refreshStatus();
  await genresState(true);
  connected = online = false;
  await refreshStatus();
  await genres.getByText(currentTitle, { exact: true }).waitFor({ state: "hidden" });
  await opds.waitFor({ state: "hidden" });
  await localBooks.first().waitFor();
  assert.ok((await Promise.all(initialLanes.map((el) => el.evaluate((node) => node.isConnected)))).every(Boolean));
  assert.deepEqual(await laneSizes(), initialSizes);
  delayNewPairLocal = true;
  const serverReady = page.waitForResponse((r) => /\/api\/v1\/discovery\?lane=genres&/.test(r.url()));
  connected = online = true;
  await refreshStatus();
  await serverReady;
  try {
    await genres.getByText("Загружаем подборку…", { exact: true }).waitFor();
    assert.equal(await track.locator(".discovery-card").count(), 0);
  } finally {
    newPairLocal.resolve();
  }
  await genresState(true);
  assert.equal(await track.locator(".discovery-card strong").first().textContent(), "Только на устройстве");
  const series = page.locator('[data-discovery-lane="series"] .discovery-card');
  await series.filter({ hasText: "Борис" }).waitFor();
  assert.deepEqual(await series.evaluateAll((cards) => cards.map((card) => [card.dataset.author, card.dataset.allAuthors])),
    [["Анна", "false"], ["Борис", "false"], ["Вера", "true"]]);
  const orderRequest = page.waitForRequest((r) => new URL(r.url()).pathname === "/android/series/order");
  await series.filter({ hasText: "Борис" }).click();
  assert.equal(new URL((await orderRequest).url()).searchParams.get("series_author"), "Борис");
});

test("browser-mobile-apk-nearby Найденный сервер предлагается только при первом подключении", { timeout: 25000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 360, height: 680 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin;
  const android = "http://reader.test.mygo.localhost";
  let connected = false;
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { online: false, connected, server_found: true, downloaded: 0 } });
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });
  await page.goto(android);
  const prompt = page.locator("#connection-state").getByText("Foliowake найден в локальной сети", { exact: true });
  await prompt.waitFor();
  assert.equal(await page.locator("#connection-state").getByRole("link", { name: "Подключить", exact: true }).getAttribute("href"), "/android/connect");
  connected = true;
  await prompt.waitFor({ state: "hidden" });
});

test("browser-android-share Локальная книга и публичный QR сайта доступны офлайн", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 360, height: 720 }, isMobile: true, hasTouch: true });
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).tap();
  const title = "The Geometry of Quiet";
  const card = await findBook(page, title);
  const id = await card.getAttribute("data-book");
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const address = "http://192.168.20.46:7410", website = "https://mak-alex.github.io/foliowake/?lang=auto";
  const png = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+a87sAAAAASUVORK5CYII=";
  let online = true;
  let bookQRs = 0;
  const sent = [];
  const fields = "invite=" + "A".repeat(43) + "&pin=" + "c".repeat(64) + "&server=https%3A%2F%2F192.168.20.46%3A7411";
  const invitation = address + "/connect/device#" + fields;
  const legacyInvitation = "libreshelf://device?" + fields;
  let qrInvitation = invitation;
  const installer = address + "/downloads/libreshelf.apk";
  await page.addInitScript(() => {
    Object.defineProperty(navigator, "clipboard", { value: {
      writeText: async (value) => { window.copiedShareLink = value; },
    } });
  });
  await page.route(`${android}/**`, async (route) => {
    const request = route.request(), url = new URL(request.url());
    if (url.pathname === "/android/status") return route.fulfill({ json: { online, connected: true, downloaded: 1, auth_mode: "token", device_invites: true } });
    if (url.pathname === "/android/update") return route.fulfill({ status: 204 });
    if (url.pathname === "/android/share") {
      if (request.method() === "POST") {
        assert.equal(request.headers()["x-libreshelf-client"], "android");
        const payload = request.postDataJSON();
        sent.push(payload);
        if (payload.kind === "device" && !payload.invitation) return route.fulfill({ json: { url: qrInvitation, qr: png, apk: installer } });
        if (payload.kind === "book-file" && online) return route.fulfill({ status: 404, json: { code: "book_not_local" } });
        return route.fulfill({ status: 204 });
      }
      const kind = url.searchParams.get("kind");
      if (kind === "app") {
        assert.equal(url.search, "?kind=app");
        return route.fulfill({ json: { url: website, qr: png } });
      }
      if (kind === "book") {
        bookQRs++;
        assert.equal(url.searchParams.get("id"), id);
      }
      else assert.equal(kind, "apk");
      return route.fulfill({ json: { url: address + (kind === "apk" ? "/downloads/libreshelf.apk" : `/?book=${id}`), qr: png } });
    }
    const response = await route.fetch({ url: backend + url.pathname + url.search });
    if (!online && url.pathname === "/api/v1/books") {
      const result = await response.json();
      result.items = result.items.map((book) => book.id === id ? { ...book, format: "cbr", downloaded: true, device_book: true } : book);
      return route.fulfill({ response, json: result });
    }
    return route.fulfill({ response });
  });
  const openBookActions = async () => {
    await catalogSearch(page).fill(title);
    // Both groups replace catalog cards when their search response arrives.
    await page.locator('[data-search-group="device"][aria-busy="false"]').waitFor();
    await page.locator('[data-search-group="server"][aria-busy="false"]').waitFor();
    await page.locator(`[data-search-group] .book-card[data-book="${id}"]`).getByRole("button", { name: "Действия с книгой" }).tap();
  };
  await page.goto(android);
  const actions = page.getByRole("button", { name: "Действия каталога", exact: true });
  await actions.tap();
  await page.getByRole("menuitem", { name: "Поделиться приложением", exact: true }).tap();
  const app = page.getByRole("dialog", { name: "Поделиться приложением", exact: true });
  assert.equal(await app.getByRole("textbox", { name: "Сайт Foliowake" }).inputValue(), website);
  assert.equal(await app.getByRole("img", { name: "Сайт Foliowake" }).getAttribute("src"), png);
  await app.getByRole("button", { name: "Копировать ссылку" }).tap();
  await page.waitForFunction((value) => window.copiedShareLink === value, website);
  await app.getByRole("button", { name: "Отправить ссылку" }).tap();
  await app.waitFor({ state: "hidden" });
  await actions.tap();
  await page.getByRole("menuitem", { name: "Пригласить устройство", exact: true }).tap();
  const invite = page.getByRole("dialog", { name: "Приглашение устройства" });
  assert.equal(await invite.getByRole("textbox", { name: "Ссылка-приглашение" }).inputValue({ timeout: 3500 }), invitation);
  assert.equal(await invite.getByRole("textbox", { name: "Скачать APK" }).inputValue(), installer);
  await invite.getByText(/Отсканируйте QR обычной камерой/).waitFor();
  await invite.getByRole("button", { name: "Копировать приглашение" }).tap();
  await page.waitForFunction((value) => window.copiedShareLink === value, invitation);
  await invite.getByRole("button", { name: "Отправить APK и приглашение" }).tap();
  await invite.waitFor({ state: "hidden" });
  qrInvitation = legacyInvitation;
  await actions.tap();
  await page.getByRole("menuitem", { name: "Пригласить устройство", exact: true }).tap();
  assert.equal(await invite.getByRole("textbox", { name: "Ссылка-приглашение" }).inputValue(), legacyInvitation);
  await invite.getByText(/отсканируйте QR в настройках сервера/).waitFor();
  await invite.getByRole("button", { name: "Поделиться только APK" }).tap();
  const apk = page.getByRole("dialog", { name: "Поделиться APK", exact: true });
  await apk.getByRole("img", { name: "Скачивание APK Foliowake" }).waitFor();
  assert.equal(await apk.getByRole("textbox").inputValue(), address + "/downloads/libreshelf.apk");
  assert.equal(await apk.getByRole("img").getAttribute("src"), png);
  await apk.getByRole("button", { name: "Отправить ссылку" }).tap();
  await apk.waitFor({ state: "hidden" });
  await openBookActions();
  await page.getByRole("menuitem", { name: "Поделиться книгой", exact: true }).tap();
  const book = page.getByRole("dialog", { name: "Поделиться книгой", exact: true });
  assert.equal(await book.getByRole("textbox").inputValue(), address + `/?book=${id}`);
  await book.getByRole("button", { name: "Отправить ссылку" }).tap();
  await book.waitFor({ state: "hidden" });
  await openSettings(page);
  await page.getByRole("combobox", { name: "Разделы настроек", exact: true }).selectOption("server");
  const shareButton = page.getByRole("button", { name: "Поделиться приложением", exact: true });
  await shareButton.waitFor();
  online = false;
  await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  await page.getByText("Офлайн · сервер недоступен", { exact: true }).waitFor();
  assert.equal(await page.getByRole("link", { name: "Сменить адрес сервера", exact: true }).getAttribute("href"), "/android/migrate-server");
  assert.equal(await page.getByRole("button", { name: "Пригласить устройство", exact: true }).count(), 0);
  await shareButton.tap();
  assert.equal(await app.getByRole("textbox", { name: "Сайт Foliowake" }).inputValue(), website);
  await app.getByRole("button", { name: "Отправить ссылку" }).tap();
  await app.waitFor({ state: "hidden" });
  await page.goto(android);
  await openBookActions();
  const file = page.waitForResponse((response) => response.url() === android + "/android/share" &&
    response.request().postDataJSON()?.kind === "book-file");
  await page.getByRole("menuitem", { name: "Поделиться книгой", exact: true }).tap();
  assert.equal((await file).status(), 204);
  await openBookActions();
  const archive = page.waitForResponse((response) => response.url() === android + "/android/share" &&
    response.request().postDataJSON()?.kind === "book-zip");
  await page.getByRole("menuitem", { name: "Поделиться в ZIP", exact: true }).tap();
  assert.equal((await archive).status(), 204);
  assert.equal(await book.count(), 0);
  assert.equal(bookQRs, 1);
  assert.deepEqual(sent, [
    { kind: "app" }, { kind: "device" }, { kind: "device", invitation }, { kind: "device" },
    { kind: "apk" }, { kind: "book-file", id }, { kind: "book", id }, { kind: "app" }, { kind: "book-file", id }, { kind: "book-zip", id },
  ]);
  const settings = await page.request.get(backend + "/api/v1/settings").then((r) => r.json());
  settings.appearance.language = "kk";
  assert.ok((await page.request.put(backend + "/api/v1/settings", { data: settings, headers: { "X-LibreShelf-Client": "web" } })).ok());
  online = true;
  qrInvitation = invitation;
  await page.reload();
  await page.getByRole("button", { name: "Каталог әрекеттері", exact: true }).tap();
  await page.getByRole("menuitem", { name: "Foliowake қолданбасын бөлісу", exact: true }).tap();
  const localized = page.getByRole("dialog", { name: "Foliowake қолданбасын бөлісу" });
  assert.equal(await localized.getByRole("textbox", { name: "Foliowake сайты" }).inputValue(), website);
  await localized.getByRole("button", { name: "Сілтемені жіберу" }).tap();
  await localized.waitFor({ state: "hidden" });
  await page.getByRole("button", { name: "Каталог әрекеттері", exact: true }).tap();
  await page.getByRole("menuitem", { name: "Құрылғыны шақыру", exact: true }).tap();
  const kkInvite = page.getByRole("dialog", { name: "Құрылғыны шақыру" });
  assert.equal(await kkInvite.getByRole("textbox", { name: "Шақыру сілтемесі" }).inputValue(), invitation);
  await kkInvite.getByText(/15 минут жарамды/).waitFor();
});

test("browser-android-nearby QR, подтверждённые байты и открытие офлайн-копии", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 360, height: 720 }, isMobile: true, hasTouch: true });
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).tap();
  const title = "Архитектура тишины";
  const id = await (await findBook(page, title)).getAttribute("data-book");
  const backend = new URL(page.url()).origin, android = "http://nearby.test.mygo.localhost";
  await page.addInitScript(() => { Object.hasOwn = undefined; });
  const address = "192.168.20.46";
  const link = "foliowake://transfer?test=one-time-invitation";
  const retryLink = "foliowake://transfer?test=fresh-invitation";
  const qr = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+a87sAAAAASUVORK5CYII=";
  const commands = [];
  const opened = [];
  const total = 65536;
  let job = null;
  let incoming = null;
  await page.route(`${android}/**`, async (route) => {
    const request = route.request(), url = new URL(request.url());
    if (url.pathname === "/android/status") {
      return route.fulfill({ json: { connected: true, online: false, downloaded: 1, nearby_transfer: job } });
    }
    if (url.pathname === "/android/nearby") {
      if (request.method() === "GET") {
        assert.equal(request.headers()["x-libreshelf-client"], "android");
        const match = incoming && !!url.searchParams.get("book") === incoming.sending;
        return route.fulfill({ json: { addresses: [address], invitation: match ? incoming.link : undefined } });
      }
      assert.equal(request.headers()["x-libreshelf-client"], "android");
      const command = request.postDataJSON();
      commands.push(command);
      if (command.action === "host") {
        incoming = null;
        const retry = job?.phase === "failed";
        job = command.book ? { id: retry ? "sender-retry" : "sender", phase: "waiting", sending: true,
          source_book_id: command.book, title, qr, link: retry ? retryLink : link, bytes: 0, total }
          : { id: "recipient", phase: "waiting", sending: false, qr, link, bytes: 0 };
      }
      else if (command.action === "cancel") job = { ...job, phase: "cancelled", qr: "", link: "" };
      else if (command.action === "accept") job = { ...job, phase: "transferring", bytes: total / 2 };
      else assert.fail(`Лишняя команда: ${command.action}`);
      return route.fulfill({ status: 204 });
    }
    const headers = { ...request.headers() };
    if (headers.origin === android) headers.origin = backend;
    const response = await route.fetch({ url: backend + url.pathname + url.search, headers });
    if (url.pathname === "/api/v1/books") {
      const result = await response.json();
      result.items = result.items.map((item) => item.id === id ? { ...item, downloaded: true, device_book: true } : item);
      return route.fulfill({ response, json: result });
    }
    if (url.searchParams.get("device") === "true" && [`/api/v1/books/${id}`, `/api/v1/books/${id}/open`].includes(url.pathname))
      opened.push([request.method(), url.pathname]);
    return route.fulfill({ response });
  });
  const transfer = page.getByRole("dialog", { name: "Передача книги рядом" });
  incoming = { sending: false, link };
  // Системный ACTION_VIEW открывает локальный экран с приглашением в памяти, без автоматического join.
  await page.goto(android + "/?nearby=receive#library");
  await transfer.getByRole("textbox", { name: "Вставить приглашение" }).waitFor();
  await page.waitForFunction((expected) => document.querySelector("[data-nearby-link]")?.value === expected, link, { timeout: 3000 });
  assert.equal(commands.length, 0);
  assert.equal(await transfer.getByRole("link", { name: "Сканировать QR-код" }).getAttribute("href"), "/android/nearby-scan");
  assert.equal(new URL(page.url()).search, "");
  await transfer.getByRole("button", { name: "Готово" }).tap();
  incoming = { sending: true, link: retryLink };
  await page.goto(android + "/?nearby=send#library");
  await transfer.getByText(/Приглашение получено. Выберите скачанную книгу/).waitFor();
  await transfer.getByRole("button", { name: "Готово" }).tap();
  await page.locator(`.book-card[data-book="${id}"]`).getByRole("button", { name: "Действия с книгой" }).tap();
  await page.getByRole("menuitem", { name: "Передать в Foliowake рядом" }).tap();
  const scan = transfer.getByRole("link", { name: "Сканировать QR-код" });
  assert.equal(await scan.getAttribute("href"), `/android/nearby-scan?book=${id}`);
  await page.waitForFunction((expected) => document.querySelector("[data-nearby-link]")?.value === expected, retryLink, { timeout: 3000 });
  assert.equal(commands.length, 0);
  await transfer.getByText(/Интернет не нужен/).waitFor();
  await transfer.getByRole("button", { name: "Показать QR-код" }).tap();
  assert.equal(await transfer.getByRole("img", { name: "QR-код передачи книги" }).getAttribute("src"), qr);
  await transfer.getByText(/Фоновые задачи.*Получить рядом.*Сканировать QR-код/).waitFor();
  await transfer.getByText(/Не отправляйте одноразовое приглашение в Google Lens или поиск/).waitFor();
  assert.equal(await transfer.getByRole("textbox", { name: "Одноразовое приглашение" }).inputValue(), link);
  job = { ...job, phase: "awaiting_consent", qr: "", link: "" };
  await transfer.getByText("Ждём согласия получателя", { exact: true }).waitFor({ timeout: 3500 });
  assert.equal(await transfer.getByRole("img", { name: "QR-код передачи книги" }).count(), 0);
  assert.equal(await transfer.getByRole("progressbar", { name: "Подтверждённые байты" }).evaluate((meter) => meter.value), 0);
  assert.equal(await transfer.getByRole("button", { name: "Отменить передачу" }).isEnabled(), true);
  job = { ...job, phase: "transferring", bytes: total / 4 };
  await transfer.getByText(/^25%/).waitFor();
  assert.equal(await transfer.getByRole("progressbar", { name: "Подтверждённые байты" }).evaluate((meter) => meter.value), total / 4);
  await transfer.getByRole("button", { name: "Готово" }).tap();
  await page.locator(".notification-button").tap();
  await page.locator("#activity-nearby-transfer").getByText(/^25%/).waitFor();
  await page.getByRole("button", { name: "Открыть передачу" }).tap();
  await transfer.getByRole("button", { name: "Готово" }).tap();
  const error = "Соединение для передачи книги прервалось.";
  job = { ...job, phase: "failed", error };
  await page.locator(".notification-button").tap();
  const activity = page.locator("#activity-nearby-transfer");
  await activity.getByRole("alert").filter({ hasText: error }).waitFor();
  await activity.getByRole("button", { name: "Получить рядом" }).waitFor();
  await activity.getByRole("button", { name: "Повторить отправку" }).tap();
  assert.equal(await scan.getAttribute("href"), `/android/nearby-scan?book=${id}`);
  assert.equal(commands.length, 1);
  await transfer.getByRole("button", { name: "Показать QR-код" }).tap();
  assert.equal(await transfer.getByRole("textbox", { name: "Одноразовое приглашение" }).inputValue(), retryLink);
  await transfer.getByRole("button", { name: "Отменить передачу" }).tap();
  await transfer.getByText("Передача отменена", { exact: true }).waitFor();
  assert.equal(await scan.getAttribute("href"), `/android/nearby-scan?book=${id}`);
  assert.equal(await transfer.getByRole("img").count(), 0);
  await transfer.getByRole("button", { name: "Готово" }).tap();
  await page.locator(".notification-button").tap();
  await page.getByRole("button", { name: "Получить рядом" }).tap();
  assert.equal(await scan.getAttribute("href"), "/android/nearby-scan");

  await transfer.getByRole("button", { name: "Показать QR-код" }).tap();
  assert.equal(await transfer.getByRole("img", { name: "QR-код передачи книги" }).getAttribute("src"), qr);
  await transfer.getByText(/выберите скачанную книгу.*Передать в Foliowake рядом.*Сканировать QR-код/).waitFor();
  await transfer.getByText(/точке доступа телефона/).waitFor();
  job = { id: "recipient", phase: "offered", sending: false, title, format: "epub", bytes: 0, total };
  await transfer.getByText(title, { exact: true }).waitFor();
  await transfer.getByText(/^EPUB · /).waitFor();
  assert.equal(opened.length, 0);
  await transfer.getByRole("button", { name: "Принять", exact: true }).tap();
  await transfer.getByText(/^50%/).waitFor();
  assert.equal(await transfer.getByRole("progressbar", { name: "Подтверждённые байты" }).evaluate((meter) => meter.value), total / 2);
  job = { ...job, phase: "done", bytes: total, book_id: id };
  await readText(page);
  await transfer.waitFor({ state: "hidden" });
  assert.deepEqual(opened.sort(), [["GET", `/api/v1/books/${id}`], ["POST", `/api/v1/books/${id}/open`]]);
  assert.deepEqual(commands, [
    { action: "host", book: id, address }, { action: "host", book: id, address },
    { action: "cancel", job: "sender-retry" },
    { action: "host", book: "", address }, { action: "accept", job: "recipient" },
  ]);
});

test("browser-pages-share Язык QR-ссылки определяется настройками браузера получателя", { timeout: 15000 }, async (t) => {
  const javascript = await readFile(new URL("../../site/interactions.js", import.meta.url), "utf8");
  const prefix = "/foliowake/";
  const languages = { en: "", ru: "ru/", kk: "kk/" };
  const links = Object.entries(languages).map(([language, folder]) =>
    `<a data-language hreflang="${language}" href="${prefix + folder}">${language}</a>`).join("");
  const server = createServer((request, response) => {
    const pathname = new URL(request.url, "http://127.0.0.1").pathname;
    if (pathname === prefix + "assets/interactions.js") {
      response.writeHead(200, { "Content-Type": "application/javascript" }).end(javascript);
      return;
    }
    const language = Object.keys(languages).find((key) => pathname === prefix + languages[key]);
    if (!language) {
      response.writeHead(404).end();
      return;
    }
    response.writeHead(200, { "Content-Type": "text/html; charset=utf-8" }).end(
      `<!doctype html><html lang="${language}"><head><script defer src="${prefix}assets/interactions.js"></script></head><body>${links}<main id="downloads"></main></body></html>`);
  });
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  t.after(() => new Promise((done) => server.close(done)));
  const origin = `http://127.0.0.1:${server.address().port}`;
  for (const [locale, language] of [["en-US", "en"], ["ru-RU", "ru"], ["kk-KZ", "kk"], ["fr-CA", "en"]]) {
    const context = await browser.newContext({ locale });
    try {
      const page = await context.newPage();
      const expected = origin + prefix + languages[language] + "?ref=qr#downloads";
      await page.goto(origin + prefix + "?lang=auto&ref=qr#downloads", { waitUntil: "commit" });
      await page.waitForURL(expected);
      assert.equal(await page.locator("html").getAttribute("lang"), language);
      if (language === "kk") {
        const explicit = origin + prefix + "ru/#downloads";
        await page.goto(explicit);
        assert.equal(page.url(), explicit);
      }
    } finally {
      await context.close();
    }
  }
});

test("browser-mobile-apk-pdf Режим книги управляет системными панелями, поиск учитывает доступность текста", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 360, height: 680 }, isMobile: true, hasTouch: true });
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).tap();
  const book = await (await findBook(page, "The Geometry of Quiet")).getAttribute("data-book");
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  let online = false, local = false;
  const bars = [];
  await page.route(`${android}/**`, async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname === "/android/status")
      return route.fulfill({ json: { online, connected: true, downloaded: 1, pending: 0, conflicts: 0 } });
    if (url.pathname === "/android/immersive") {
      assert.equal(route.request().method(), "POST");
      assert.equal(route.request().headers()["x-libreshelf-client"], "android");
      bars.push(route.request().postData());
      return route.fulfill({ status: 204 });
    }
    const headers = route.request().headers();
    delete headers.origin;
    const response = await route.fetch({ url: backend + url.pathname + url.search, headers });
    if (url.pathname.endsWith("/open") && local)
      return route.fulfill({ json: { ...await response.json(), local_text: true } });
    return route.fulfill({ response });
  });
  await page.goto(`${android}/?book=${book}`);
  await page.waitForFunction(() => document.getElementById("pdf-page-image")?.naturalWidth > 0);
  assert.equal(await page.locator("#reader-search").count(), 0);
  const refresh = () => page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  online = true;
  await refresh();
  const tools = page.getByLabel("Инструменты чтения", { exact: true });
  await tools.tap();
  await page.getByRole("button", { name: "Открыть поиск в книге", exact: true }).waitFor();
  online = false;
  await refresh();
  await page.getByRole("button", { name: "Открыть поиск в книге", exact: true }).waitFor({ state: "detached" });
  local = true;
  await page.reload();
  await tools.tap();
  await page.getByRole("button", { name: "Открыть поиск в книге", exact: true }).waitFor();
  const setting = page.waitForResponse(`${android}/android/immersive`);
  await page.getByRole("button", { name: "Только книга", exact: true }).tap();
  await setting;
  assert.equal(bars.at(-1), "true");
  const restore = page.waitForResponse(`${android}/android/immersive`);
  await page.locator("#pdf-viewport").tap();
  await restore;
  assert.equal(bars.at(-1), "false");
});

test("browser-35 Импорт открывается при активном языковом фильтре", { timeout: 35000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const settingsURL = new URL("/api/v1/settings", page.url()).href;
  const settings = await (await page.request.get(settingsURL)).json();
  settings.library.languages = ["ru"];
  settings.indexing.extract_visible_covers = false;
  const saved = await page.request.put(settingsURL, { data: settings, headers: { "X-LibreShelf-Client": "web" } });
  assert.ok(saved.ok());
  await page.reload();

  const title = "Imported with unknown language";
  const file = join(temp, title + ".txt");
  await writeFile(file, title + "\n\nA book outside the preferred language.");
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Импортировать файлы", exact: true }).click();
  await (await chooser).setFiles(file);
  await page.getByRole("button", { name: "Показать импорт", exact: true }).click();
  await page.locator(".book-card").getByText(title, { exact: true }).waitFor();
  assert.equal(await page.locator('.filterbar [data-key="language"]').count(), 0);
  assert.ok(await page.locator('.filterbar [data-key="source_id"]').isVisible());
  const preview = page.getByRole("region", { name: "Предпросмотр импорта", exact: true });
  await preview.getByText("Книга добавлена в библиотеку.", { exact: true }).waitFor();
  const coverChooser = page.waitForEvent("filechooser");
  await preview.getByRole("button", { name: "Загрузить обложку", exact: true }).click();
  await (await coverChooser).setFiles({ name: "cover.png", mimeType: "image/png", buffer: Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAIAAAACCAIAAAD91JpzAAAAEElEQVR4nGOYHWEIRAwQCgAhpgSRczeo2wAAAABJRU5ErkJggg==", "base64") });
  await page.getByText("Обложка обновлена", { exact: true }).waitFor();
  const duplicateChooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Импортировать файлы", exact: true }).click();
  await (await duplicateChooser).setFiles(file);
  await preview.getByText("Книга уже есть в библиотеке.", { exact: true }).waitFor();
  assert.equal(await page.locator(".book-card").count(), 1);
  const after = await (await page.request.get(settingsURL)).json();
  assert.deepEqual(after.library.languages, ["ru"]);
});

test("browser-36 Сетевой запрос можно уточнить без правки книги", { timeout: 35000 }, async (t) => {
  const { page, temp } = await openLibrary(t);
  const settingsURL = new URL("/api/v1/settings", page.url()).href;
  const settings = await (await page.request.get(settingsURL)).json();
  settings.network.allow_remote_metadata = true;
  assert.ok((await page.request.put(settingsURL, { data: settings, headers: { "X-LibreShelf-Client": "web" } })).ok());
  await page.reload();

  const title = "Книга для уточнения запроса";
  const file = join(temp, title + ".fb2");
  await writeFile(file, fb2Book(title, [["Один абзац локальной книги."]]));
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Импортировать файлы", exact: true }).click();
  await (await chooser).setFiles(file);
  const card = await findBook(page, title);
  const id = await card.getAttribute("data-book");
  const calls = [];
  await page.route((url) => url.pathname === `/api/v1/books/${id}/metadata/candidates`, (route) => {
    const query = Object.fromEntries(new URL(route.request().url()).searchParams);
    calls.push(query);
    return route.fulfill({ json: { items: query.isbn ? [{
      id: "provider-work", provider: "Каталог проверки", confidence: 1, kind: "work",
      metadata: { title: "Уточнённое произведение", description: "Аннотация самого произведения." },
    }, {
      id: "provider-collection", provider: "Каталог проверки", confidence: 1, exact_isbn: true, kind: "collection",
      cover_url: "https://covers.example.invalid/book.jpg",
      metadata: { title: "Уточнённое издание", isbn: query.isbn, description: "Описание сборника." },
    }] : [] } });
  });
  await page.route(new RegExp(`/api/v1/books/${id}/metadata/candidates/[^/]+/cover$`), (route) =>
    route.fulfill({ contentType: "image/png", body: Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+a9GQAAAAASUVORK5CYII=", "base64") }));
  await card.getByText(title, { exact: true }).click();
  await page.getByRole("button", { name: "Найти обложку и описание", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Найти обложку и описание", exact: true });
  await dialog.getByText("Подходящих изданий не найдено", { exact: true }).waitFor();
  await dialog.getByLabel("Название для поиска").fill("Другое написание");
  await dialog.getByLabel("ISBN для поиска").fill("978-5-4461-1655-3");
  await dialog.getByRole("button", { name: "Искать", exact: true }).click();
  await dialog.getByText("Уточнённое издание", { exact: true }).waitFor();
  assert.deepEqual(calls, [{}, { title: "Другое написание", author: "", isbn: "978-5-4461-1655-3" }]);
  const book = await (await page.request.get(new URL(`/api/v1/books/${id}`, page.url()).href)).json();
  assert.equal(book.metadata.title, title);
  assert.equal(book.metadata.isbn || "", "");

  const collection = dialog.locator(".candidate-card").filter({ hasText: "Уточнённое издание" });
  await collection.getByText("Обложка сборника", { exact: true }).waitFor();
  await collection.getByRole("button", { name: "Сравнить и выбрать", exact: true }).click();
  const comparison = page.getByRole("dialog", { name: "Какие сведения сохранить?", exact: true });
  assert.equal(await comparison.getByRole("checkbox").count(), 1);
  assert.equal(await comparison.getByRole("checkbox", { name: "Обложка", exact: true }).isChecked(), false);
  await comparison.getByRole("button", { name: "К результатам", exact: true }).click();
  const work = dialog.locator(".candidate-card").filter({ hasText: "Уточнённое произведение" });
  await work.getByRole("button", { name: "Сравнить и выбрать", exact: true }).click();
  assert.equal(await comparison.getByRole("checkbox").count(), 1);
  assert.ok(await comparison.getByRole("checkbox", { name: "Описание", exact: true }).isChecked());
});

test("browser-37 Мобильные инструменты каталога занимают две строки, фильтр доступен касанием", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t);
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  await page.locator(".book-card").nth(6).waitFor();
  const toolbar = page.locator(".catalog-toolbar");
  const actions = toolbar.getByRole("button", { name: "Действия каталога", exact: true });
  const filters = toolbar.getByRole("button", { name: "Все фильтры", exact: true });
  for (const width of [320, 390]) {
    await page.setViewportSize({ width, height: 780 });
    await actions.waitFor({ timeout: 2500 });
    const geometry = await toolbar.evaluate((element) => ({
      height: element.getBoundingClientRect().height,
      controls: [...element.querySelectorAll("button,select,input[type=search]")].map((control) => control.getBoundingClientRect().toJSON()).filter((box) => box.width > 0),
    }));
    assert.equal(new Set(geometry.controls.map(({ top }) => Math.round(top))).size, 2);
    assert.ok(geometry.height <= 110, `На ширине ${width}px панель заняла ${geometry.height}px`);
    assert.ok(geometry.controls.every(({ height, left, right }) => height >= 44 && left >= 0 && right <= width));
  }
  await actions.focus();
  await page.keyboard.press("Enter");
  const menu = page.getByRole("menu");
  assert.equal(await actions.getAttribute("aria-expanded"), "true");
  for (const name of ["Список", "Представления", "Поиск по текстам", "Сложный фильтр", "Импортировать файлы", "Обновить каталог"]) {
    const item = menu.getByRole("menuitem", { name, exact: true });
    assert.ok((await item.boundingBox()).height >= 44);
  }
  await page.keyboard.press("Escape");
  assert.equal(await actions.getAttribute("aria-expanded"), "false");
  assert.ok(await actions.evaluate((element) => document.activeElement === element));

  await page.setViewportSize({ width: 320, height: 660 });
  await filters.click();
  let dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: "Сложный фильтр", exact: true }).click();
  dialog = page.getByRole("dialog", { name: "Сложный фильтр", exact: true });
  await dialog.getByRole("button", { name: "Добавить группу", exact: true }).click();
  const bounds = await dialog.evaluate((element) => {
    const outer = element.getBoundingClientRect();
    return [...element.querySelectorAll("button,input,select")].map((control) => {
      const box = control.getBoundingClientRect();
      return { width: box.width, height: box.height, within: box.left >= outer.left && box.right <= outer.right };
    });
  });
  assert.ok(bounds.every(({ width, height, within }) => width === 0 || (height >= 44 && within)));
  for (const field of await dialog.getByRole("combobox", { name: "Поле", exact: true }).all()) await field.selectOption("format");
  for (const value of await dialog.getByRole("textbox", { name: "Значение", exact: true }).all()) await value.fill("fb2");
  await dialog.getByRole("button", { name: "Предпросмотр выдачи", exact: true }).click();
  await dialog.getByRole("status").filter({ hasText: /Книг в выдаче: [1-9]/ }).waitFor();
  await dialog.getByRole("button", { name: "Применить условие", exact: true }).click();
  await dialog.waitFor({ state: "hidden" });
  const geometry = await page.waitForFunction(() => {
    const chips = document.querySelector(".filterbar");
    const rule = [...(chips?.querySelectorAll("button") || [])].find((button) => button.textContent.trim() === "Сложное условие");
    return rule?.getClientRects().length && {
      height: chips.getBoundingClientRect().height, width: document.documentElement.scrollWidth,
    };
  });
  const { height, width } = await geometry.jsonValue();
  assert.ok(height <= 54);
  assert.equal(width, 320);
});

test("browser-mobile-drawer Касание вне панели фильтров закрывает её без открытия книги", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 390, height: 780 }, isMobile: true, hasTouch: true });
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).tap();
  const backend = new URL(page.url()).origin;
  const android = "http://reader.test.mygo.localhost";
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search } = new URL(route.request().url());
    if (pathname === "/android/status")
      return route.fulfill({ json: { online: true, connected: true, downloaded: 0 } });
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });
  const toggle = drawerToggle(page);
  const sidebar = page.getByRole("complementary", { name: "Навигация и фильтры" });
  for (const origin of [backend, android]) {
    await page.goto(origin);
    await toggle.tap();
    await sidebar.waitFor();
    await sidebar.locator("summary").filter({ hasText: "Жанры" }).tap();
    const point = await page.waitForFunction(() => {
      const card = document.querySelectorAll(".book-card")[1];
      if (!card) return null;
      card.scrollIntoView({ block: "nearest" });
      const { right, top } = card.getBoundingClientRect();
      const x = right - 10, y = top + 12;
      return document.elementFromPoint(x, y)?.matches(".sidebar-backdrop") ? { x, y } : null;
    });
    const { x, y } = await point.jsonValue();
    await page.touchscreen.tap(x, y);
    await sidebar.waitFor({ state: "hidden" });
    assert.equal(await page.locator(".inspector.drawer-open").count(), 0);
    assert.equal(await toggle.getAttribute("aria-expanded"), "false");
    assert.ok(await toggle.evaluate((element) => document.activeElement === element));
  }
});

test("browser-ui-collections Полка и умная коллекция создаются без параметров URL", { timeout: 40000 }, async (t) => {
  const { page } = await openLibrary(t);
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  await page.locator(".book-card").nth(6).waitFor();
  await page.getByRole("navigation", { name: "Основные разделы" }).getByRole("button", { name: "Коллекции" }).click();
  const dialog = page.getByRole("dialog");
  await page.getByRole("button", { name: /Создать первую полку|Создать коллекцию/ }).last().click();
  await dialog.getByRole("textbox", { name: "Название", exact: true }).fill("Моя пустая полка");
  assert.equal(await dialog.getByText("Предпросмотр выдачи", { exact: true }).isVisible(), false);
  await dialog.getByRole("button", { name: "Сохранить", exact: true }).click();
  const empty = page.locator(".collection-card").filter({ hasText: "Моя пустая полка" });
  await empty.getByText("0 книг", { exact: true }).waitFor();
  await page.getByRole("button", { name: "Создать коллекцию", exact: true }).click();
  await dialog.getByRole("textbox", { name: "Название", exact: true }).fill("Только формат FB2");
  await dialog.getByRole("radio", { name: "Умная коллекция", exact: true }).check();
  await dialog.getByRole("combobox", { name: "Поле", exact: true }).selectOption("format");
  await dialog.getByRole("combobox", { name: "Значение", exact: true }).selectOption("fb2");
  await dialog.getByRole("button", { name: "Предпросмотр выдачи", exact: true }).click();
  await dialog.getByText(/Книг в выдаче: [1-9]/).waitFor();
  await dialog.getByRole("button", { name: "Сохранить", exact: true }).click();
  await page.locator(".collection-card").filter({ hasText: "Только формат FB2" }).getByText("Умная подборка", { exact: true }).waitFor();
  await page.getByRole("button", { name: "Только формат FB2", exact: true }).click();
  await page.waitForFunction(() => {
    const formats = [...document.querySelectorAll(".book-card .pill")];
    return formats.length > 0 && formats.every((badge) => badge.textContent === "FB2");
  });
});

test("browser-ui-library Меню сохраняет заметку, фильтр удерживает карточки до ответа", { timeout: 40000 }, async (t) => {
  const { page } = await openLibrary(t, { reducedMotion: "reduce" });
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  await page.locator(".book-card").nth(6).waitFor();
  const card = page.locator(".book-card").filter({ hasText: fixture }).first();
  const id = await card.getAttribute("data-book");
  await card.click({ button: "right" });
  await page.getByRole("menu").getByRole("menuitem", { name: "Добавить заметку", exact: true }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("textbox", { name: "Заметка", exact: true }).fill("Мысль из карточки");
  await dialog.getByRole("button", { name: "Сохранить", exact: true }).click();
  await dialog.waitFor({ state: "hidden" });
  const response = await page.request.get(new URL(`/api/v1/books/${id}/annotations`, page.url()).href);
  assert.ok((await response.json()).items.some((note) => note.text === "Мысль из карточки"));
  assert.equal(await page.locator("#book-frame").count(), 0);
  const original = await card.elementHandle();

  let unblock;
  const gate = new Promise((resolve) => { unblock = resolve; });
  const delaySearch = async (route) => {
    await gate;
    await route.continue();
  };
  await page.route(/\/api\/v1\/books\?.*q=Fantazii/, delaySearch);
  const pending = page.waitForRequest(/\/api\/v1\/books\?.*q=Fantazii/);
  await catalogSearch(page).fill("Fantazii");
  await pending;
  try {
    assert.equal(await page.locator("#catalog-scroll").getAttribute("aria-busy"), "true");
    assert.ok(await card.isVisible());
    assert.equal(await original.evaluate((element) => document.contains(element)), true);
  } finally {
    unblock();
  }
  await card.waitFor({ state: "hidden" });
  assert.equal(await page.locator("#catalog-scroll").evaluate((node) => node.getAnimations({ subtree: true }).length), 0);
});

test("browser-ui-mobile На телефоне настройки помещаются, аппаратные сочетания остаются браузеру", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 320, height: 660 }, isMobile: true, hasTouch: true });
  await openSettings(page);
  const sections = page.getByRole("combobox", { name: "Разделы настроек", exact: true });
  for (const id of ["appearance", "reader", "network", "advanced"]) {
    await sections.selectOption(id);
    assert.ok(await page.locator("#settings-page").evaluate((el) => el.scrollWidth <= el.clientWidth));
    assert.ok(await page.getByRole("button", { name: "Сохранить настройки" }).isVisible());
  }
  assert.equal(await page.getByRole("button", { name: "Горячие клавиши", exact: true }).isVisible(), false);
  const intercepted = await page.evaluate(() => {
    const event = new KeyboardEvent("keydown", { key: "k", ctrlKey: true, cancelable: true, bubbles: true });
    document.body.dispatchEvent(event);
    return event.defaultPrevented;
  });
  assert.equal(intercepted, false);
  assert.equal(await page.getByRole("dialog").count(), 0);
});

test("browser-ui-recommendations Читаю предлагает доступные непрочитанные книги того же автора", { timeout: 40000 }, async (t) => {
  const { page } = await openLibrary(t);
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  await page.locator(".book-card").nth(6).waitFor();
  const anchor = page.locator(".book-card").filter({ hasText: "Карта затерянных земель" });
  await anchor.click({ button: "right" });
  await page.getByRole("menu").getByRole("menuitem", { name: "Читаю", exact: true }).click();
  await drawerToggle(page).click();
  await page.locator('.sidebar [data-section="reading"]').click();
  const recommendations = page.getByRole("region", { name: "Что почитать дальше", exact: true });
  await recommendations.getByText("Тот же автор", { exact: true }).first().waitFor();
  assert.equal(await recommendations.getByText("Карта затерянных земель", { exact: true }).count(), 0);
  await recommendations.getByRole("button", { name: /Город между страницами/ }).click();
  await readText(page);
});

test("browser-android-reading-recommendations У «Читаю» остаются рекомендации устройства при тайм-ауте", { timeout: 25000 }, async (t) => {
  const { page } = await openLibrary(t);
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const reading = { id: "1".repeat(32), format: "fb2", metadata: { title: "Читаю на устройстве", authors: ["Мира Тест"] } };
  const local = { id: "2".repeat(32), search_remote_id: "3".repeat(32), format: "fb2", metadata: { title: "Сохранённая рекомендация", authors: ["Мира Тест"] } };
  const duplicate = { id: local.search_remote_id, metadata: local.metadata };
  const remote = { id: "4".repeat(32), format: "fb2", metadata: { title: "Рекомендация сервера", authors: ["Мира Тест"] } };
  const tableGate = Promise.withResolvers(), serverGate = Promise.withResolvers();
  let on = true, deviceQueries = 0, serverQueries = 0;
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search, searchParams } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { online: on, connected: true, downloaded: 2 } });
    if (pathname === "/android/update") return route.fulfill({ status: 204 });
    if (pathname === "/android/discovery") return route.fulfill({ json: { items: [], total: 0 } });
    const scope = searchParams.get("search_scope");
    if (pathname === "/api/v1/reading/continue" && scope) {
      return route.fulfill({ json: { items: [reading], total: 1 } });
    }
    if (pathname === "/api/v1/books" && searchParams.get("status") === "reading") {
      if (on) await tableGate.promise;
      return route.fulfill({ json: { items: [reading], total: 1 } }).catch(() => {});
    }
    if (pathname === "/api/v1/books" && searchParams.get("status") === "unread" && searchParams.get("author")) {
      if (scope === "device") {
        assert.equal(searchParams.get("device"), "true");
        deviceQueries++;
        return route.fulfill({ json: { items: [local], total: 1 } });
      }
      if (++serverQueries === 1) {
        await serverGate.promise;
        return route.fulfill({ status: 504, json: { error: "Сервер не успел ответить", code: "server_timeout" } }).catch(() => {});
      }
      return route.fulfill({ json: { items: [duplicate, remote], total: 2 } });
    }
    if (pathname === "/api/v1/books") return route.fulfill({ json: { items: [reading], total: 1 } });
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });
  try {
    await page.goto(android);
    await drawerToggle(page).click();
    await page.locator('.sidebar [data-section="reading"]').click();
    const region = page.getByRole("region", { name: "Что почитать дальше", exact: true });
    const saved = region.getByRole("button", { name: /Сохранённая рекомендация/ });
    const online = region.getByRole("button", { name: /Рекомендация сервера/ });
    await saved.waitFor({ timeout: 3000 });
    assert.equal(deviceQueries, 1);
    serverGate.resolve();
    await region.getByRole("alert").filter({ hasText: "Сервер не успел ответить" }).waitFor();
    assert.equal(await saved.isVisible(), true);
    await region.getByRole("button", { name: "Повторить", exact: true }).click();
    await online.waitFor();
    assert.equal(await saved.count(), 1);
    assert.equal(deviceQueries, 1);
    assert.equal(serverQueries, 2);
    on = false;
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    await online.waitFor({ state: "hidden" });
    assert.equal(await saved.isVisible(), true);
    on = true;
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    await online.waitFor();
    assert.equal(await saved.isVisible(), true);
    assert.equal(deviceQueries, 1);
  } finally {
    tableGate.resolve();
    serverGate.resolve();
  }
});

test("browser-reading-list Отдельное удаление, сброс всей вкладки и отмена сохраняют данные книг", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t);
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  await page.locator(".book-card").nth(4).waitFor();
  const origin = new URL(page.url()).origin;
  const request = (path) => origin + "/api/v1" + path;
  const headers = { "X-LibreShelf-Client": "test" };
  const state = async (id) => (await (await page.request.get(request(`/books/${id}`))).json()).state;
  const { items: [first, second, finished] } = await (await page.request.get(request("/books?limit=3"))).json();
  const position = { content_id: "reading-list-test", chapter: 0, block: 3, offset: 2, fraction: .23, quote: "Проверочное место" };
  for (const [book, status] of [[first, "reading"], [second, "reading"], [finished, "finished"]]) {
    const response = await page.request.patch(request(`/books/${book.id}/state`), { headers, data: { status, position, favorite: true } });
    assert.ok(response.ok());
  }
  const annotation = await page.request.post(request(`/books/${first.id}/annotations`), {
    headers, data: { kind: "bookmark", title: "Сохранённая закладка", position },
  });
  assert.ok(annotation.ok(), await annotation.text());
  await drawerToggle(page).click();
  await page.locator('.sidebar [data-section="reading"]').click();
  const firstCard = page.locator(`.book-card[data-book="${first.id}"]`);
  await firstCard.click({ button: "right" });
  await page.getByRole("menuitem", { name: "Убрать из «Читаю»", exact: true }).click();
  await firstCard.waitFor({ state: "hidden" });
  assert.equal((await state(first.id)).position.fraction, position.fraction);
  await page.locator(".toast").filter({ hasText: "Убрано из «Читаю»" }).getByRole("button", { name: "Отменить", exact: true }).click();
  await firstCard.waitFor();
  await catalogSearch(page).fill(first.metadata.title);
  await page.locator(`.book-card[data-book="${second.id}"]`).waitFor({ state: "hidden" });
  await page.getByRole("button", { name: "Очистить «Читаю»", exact: true }).click();
  await page.getByRole("dialog", { name: "Очистить список «Читаю»?", exact: true })
    .getByRole("button", { name: "Очистить список", exact: true }).click();
  await page.getByText("Убрано из «Читаю»: 2", { exact: true }).waitFor();
  for (const book of [first, second]) {
    const current = await state(book.id);
    assert.equal(current.status, "unread");
    assert.equal(current.position.fraction, position.fraction);
    assert.equal(current.favorite, true);
  }
  assert.equal((await state(finished.id)).status, "finished");
  const notes = await (await page.request.get(request(`/books/${first.id}/annotations`))).json();
  assert.equal(notes.items[0].title, "Сохранённая закладка");
  const stale = await page.request.patch(request(`/books/${finished.id}/state`), {
    headers, data: { status: "unread", status_base: "reading" },
  });
  assert.equal(stale.status(), 409);
  await page.locator(".toast").filter({ hasText: "Убрано из «Читаю»: 2" }).getByRole("button", { name: "Отменить", exact: true }).click();
  await page.getByText("Возвращено в «Читаю»: 2", { exact: true }).waitFor();
  assert.equal((await state(first.id)).status, "reading");
  assert.equal((await state(second.id)).status, "reading");
});

test("browser-reading-state Задержанный ответ не возвращает удаляемую книгу и счётчики", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t);
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).click();
  await page.locator(".book-card").first().waitFor();
  const origin = new URL(page.url()).origin;
  const { items: [book] } = await (await page.request.get(`${origin}/api/v1/books?limit=1`)).json();
  const stateURL = `${origin}/api/v1/books/${book.id}/state`;
  const marked = await page.request.patch(stateURL, { headers: { "X-LibreShelf-Client": "test" }, data: { status: "reading", favorite: true } });
  assert.ok(marked.ok());
  const card = page.locator(`.book-card[data-book="${book.id}"]`);
  const counter = (section) => page.locator(`.sidebar [data-section="${section}"] .count`);
  const count = page.locator(".catalog-main .result-count");
  await page.evaluate(() => window.dispatchEvent(new Event("online")));
  await drawerToggle(page).click();
  await page.locator('.sidebar [data-section="reading"]').click();
  await card.waitFor();
  await page.waitForFunction(() => document.querySelector('.sidebar [data-section="reading"] .count')?.textContent === "1");

  let fail = true, signalPatch, releasePatch;
  let patchStarted = new Promise((resolve) => { signalPatch = resolve; });
  let patchGate = new Promise((resolve) => { releasePatch = resolve; });
  await page.route(stateURL, async (route) => {
    signalPatch();
    await patchGate;
    if (fail) return route.fulfill({ status: 503, json: { error: "Не удалось сохранить состояние" } });
    return route.continue();
  });
  async function remove() {
    await card.click({ button: "right" });
    await page.getByRole("menuitem", { name: "Убрать из «Читаю»", exact: true }).click();
    await patchStarted;
    await card.waitFor({ state: "hidden", timeout: 1500 });
    assert.equal(await counter("reading").textContent(), "0");
    assert.equal(await count.textContent(), "0 книг");
  }

  try {
    await remove();
    const stalePage = page.waitForResponse((response) => new URL(response.url()).pathname === "/api/v1/books" && new URL(response.url()).searchParams.get("status") === "reading");
    const staleStats = page.waitForResponse(`${origin}/api/v1/stats`);
    await page.evaluate(() => window.dispatchEvent(new Event("online")));
    assert.equal((await (await stalePage).json()).total, 1);
    assert.equal((await (await staleStats).json()).reading, 1);
    assert.equal(await card.count(), 0);
    assert.equal(await counter("reading").textContent(), "0");
    releasePatch();
    await page.locator(".toast").filter({ hasText: /Не удалось сохранить состояние/ }).waitFor();
    await card.waitFor();
    assert.equal(await counter("reading").textContent(), "1");
    assert.equal(await count.textContent(), "1 книга");

    fail = false;
    patchStarted = new Promise((resolve) => { signalPatch = resolve; });
    patchGate = new Promise((resolve) => { releasePatch = resolve; });
    await remove();
    await drawerToggle(page).click();
    await page.locator('.sidebar [data-section="favorites"]').click();
    await card.waitFor();
    const saved = page.waitForResponse((response) => response.url() === stateURL && response.ok());
    releasePatch();
    await saved;
    await page.getByText("Убрано из «Читаю»: 1", { exact: true }).waitFor();
    assert.equal(await counter("reading").textContent(), "0");
    assert.equal(await counter("favorites").textContent(), "1");
    assert.equal(await count.textContent(), "1 книга");
    await card.getByRole("button", { name: "Избранное", exact: true }).click();
    await card.waitFor({ state: "hidden" });
    assert.equal(await counter("favorites").textContent(), "0");
    assert.equal(await count.textContent(), "0 книг");
  } finally {
    releasePatch();
  }
});

test("browser-android-reading-state Офлайн-изменение сохраняется при возвращении в сеть до синхронизации", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const book = { id: "0123456789abcdef0123456789abcdef", format: "epub", availability: "present", downloaded: true,
    metadata: { title: "Автономное чтение", language: "ru" }, metadata_state: "enriched" };
  let online = false, remote = "reading", local = "reading";
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search, searchParams } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { online, connected: true, downloaded: 1,
      pending_book_states: local === remote ? [] : [book.id] } });
    if (pathname === "/android/update") return route.fulfill({ status: 204 });
    if (pathname === `/api/v1/books/${book.id}/state`) {
      local = route.request().postDataJSON().status;
      return route.fulfill({ json: { ...book, state: { status: local }, state_pending: local !== remote } });
    }
    const status = online ? remote : local;
    if (pathname === "/api/v1/books") {
      const items = searchParams.get("status") && searchParams.get("status") !== status ? [] : [{ ...book, state: { status } }];
      return route.fulfill({ json: { items, total: items.length } });
    }
    if (pathname === "/api/v1/stats") return route.fulfill({ json: { books: 1, reading: Number(status === "reading") } });
    if (pathname === "/api/v1/facets") return route.fulfill({ json: { total: 1, genres: [], languages: [], formats: [], offline: !online } });
    if (pathname === "/api/v1/sources") return route.fulfill({ json: { items: [] } });
    if (pathname.endsWith("/cover")) return route.fulfill({ status: 404 });
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });
  await page.goto(`${android}/#library`);
  const counter = page.locator('.sidebar [data-section="reading"] .count');
  const card = page.locator(`.book-card[data-book="${book.id}"]`);
  await card.waitFor();
  await page.waitForFunction(() => document.querySelector('.sidebar [data-section="reading"] .count')?.textContent === "1");
  await drawerToggle(page).tap();
  await page.locator('.sidebar [data-section="reading"]').tap();
  await card.getByRole("button", { name: "Действия с книгой" }).tap();
  await page.getByRole("menuitem", { name: "Убрать из «Читаю»", exact: true }).tap();
  await page.getByText("Убрано из «Читаю»: 1", { exact: true }).waitFor();
  assert.equal(await counter.textContent(), "0");
  assert.equal(await card.count(), 0);

  online = true;
  const stats = page.waitForResponse((response) => new URL(response.url()).pathname === "/api/v1/stats" && response.ok());
  await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  assert.equal((await (await stats).json()).reading, 1);
  assert.equal(await counter.textContent(), "0");
  assert.equal(await card.count(), 0);

  remote = local;
  const sync = page.waitForResponse((response) => new URL(response.url()).pathname === "/api/v1/stats" && response.ok());
  await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  assert.equal((await (await sync).json()).reading, 0);
  assert.equal(await counter.textContent(), "0");
  assert.equal(await card.count(), 0);
});

test("browser-android-sources-scroll Фоновое обновление сохраняет прокрутку источников", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 390, height: 720 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const sources = Array.from({ length: 12 }, (_, i) => ({
    id: "fixture-" + i, kind: "files", name: "Тестовый источник " + i,
    path: "/books/fixture-" + i, enabled: true, health: "online",
  }));
  let job = { id: "fixture-scan", kind: "scan", title: "Проверка источника", state: "running",
    total: 10, processed: 1 };
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { online: true, connected: true } });
    if (pathname === "/android/update") return route.fulfill({ status: 204 });
    if (pathname === "/api/v1/sources") return route.fulfill({ json: { items: sources } });
    if (pathname === "/api/v1/jobs") return route.fulfill({ json: { items: [job] } });
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });
  await page.goto(`${android}/#sources`);
  await page.getByRole("heading", { name: "Тестовый источник 11", exact: true }).waitFor();
  await page.getByRole("heading", { name: job.title, exact: true }).waitFor();
  const scroll = page.locator("#workspace > .page");
  const original = await scroll.elementHandle();
  const offset = await scroll.evaluate((element) => {
    element.scrollTop = 460;
    return element.scrollTop;
  });
  assert.equal(offset, 460, "Страница должна прокручиваться");
  const assertScroll = async () => {
    assert.equal(await original.evaluate((element) => element.isConnected), true);
    assert.equal(await scroll.evaluate((element) => element.scrollTop), offset);
  };
  const unchanged = await page.waitForResponse((response) => new URL(response.url()).pathname === "/api/v1/jobs");
  await unchanged.finished();
  await page.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))));
  await assertScroll();

  job = { ...job, processed: 6 };
  await page.getByText("6 / 10", { exact: true }).waitFor();
  await assertScroll();

  sources[6].health = "offline";
  job = { ...job, state: "completed", processed: 10 };
  await page.locator(".source-card").filter({ hasText: "Тестовый источник 6" })
    .getByText("Недоступен", { exact: true }).waitFor();
  await page.locator(".job").getByText("Готово", { exact: true }).last().waitFor();
  await assertScroll();

  await page.getByRole("button", { name: "Все задачи", exact: true }).tap();
  await page.getByRole("heading", { name: "Библиотека становится лучше", exact: true }).waitFor();
  await page.getByRole("button", { name: "Источники", exact: true }).tap();
  await page.getByRole("heading", { name: "Всё начинается с источника", exact: true }).waitFor();
  assert.equal(await scroll.evaluate((element) => element.scrollTop), 0);
});

test("browser-android-server-kazakh Подключение и состояние Android на казахском", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { locale: "kk-KZ", viewport: { width: 320, height: 720 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  let status;
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: status });
    if (pathname === "/android/update") return route.fulfill({ status: 204 });
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });

  const panel = page.locator("#android-server-settings");
  const openServer = async (message, connection) => {
    await page.getByRole("combobox", { name: "Баптаулар бөлімдері", exact: true }).selectOption("server");
    await panel.getByRole("heading", { name: "Үй сервері", exact: true }).waitFor();
    await panel.getByRole("status").getByText(message, { exact: true }).waitFor();
    assert.equal(await panel.getByRole("link", { name: connection, exact: true }).getAttribute("href"), "/android/connect");
  };

  status = { online: false, connected: false, server_found: true };
  await page.goto(`${android}/#library`);
  const connect = page.getByRole("link", { name: "Қосылу", exact: true });
  assert.equal(await connect.getAttribute("href"), "/android/connect");
  await connect.locator("..").getByText("Жергілікті желіден Foliowake табылды", { exact: true }).waitFor();
  await page.goto(`${android}/#settings`);
  await openServer("Жергілікті желіден Foliowake сервері табылды", "Серверге қосылу");
  assert.equal(await panel.getByRole("link", { name: "Ажырату", exact: true }).count(), 0);

  status = { online: false, connected: true, downloaded: 3, pending: 3, imports: { pending: 2 } };
  await page.reload();
  await openServer("Офлайн · сервер қолжетімсіз", "Қосылымды басқару");
  await panel.getByText("Осы құрылғыдағы кітаптар · 3", { exact: true }).waitFor();
  await panel.getByText("Жіберуді күтіп тұрған кітаптар · 2", { exact: true }).waitFor();
  await panel.getByText("Байланыс қалпына келгенде жіберу жалғасады.", { exact: true }).waitFor();
  assert.equal(await panel.getByRole("link", { name: "Сервер мекенжайын өзгерту", exact: true }).getAttribute("href"), "/android/migrate-server");
  assert.equal(await panel.getByRole("link", { name: "Ажырату", exact: true }).getAttribute("href"), "/android/disconnect");

  status = { online: true, connected: true, device_invites: true, device_admin: true, imports: { pending: 1, active: true }, import_progress: { bytes: 24, total: 24 } };
  await page.reload();
  await openServer("Сервер қосылды", "Қосылымды басқару");
  await panel.getByText("Сервердің растауын күтіп тұрмыз", { exact: true }).waitFor();
  for (const name of ["Құрылғыны шақыру", "Қосылған құрылғылар", "Жаңартуларды тексеру"])
    await panel.getByRole("button", { name, exact: true }).waitFor();
});

test("browser-android-import-status Android объясняет отказ сервера и обновляет форматы после отправки", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const comic = { id: "0123456789abcdef0123456789abcdef", format: "cbr", availability: "present", downloaded: true,
    metadata: { title: "Локальный комикс" }, metadata_state: "enriched" };
  let uploaded = false, holdFacets = false;
  const staleFacets = Promise.withResolvers(), releaseFacets = Promise.withResolvers();
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search, searchParams } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { online: true, connected: true, downloaded: 1,
      pending: 1, offline_writes: true, imports: uploaded ? { pending: 1, sent: 1 } : { pending: 1, rejected: 1 } } });
    if (pathname === "/android/update") return route.fulfill({ status: 204 });
    if (pathname === "/api/v1/books" || pathname === "/api/v1/facets") {
      const device = searchParams.get("device") === "true";
      const items = (uploaded || device) ? [comic] : [];
      if (pathname.endsWith("/facets") && !device && holdFacets && !uploaded) {
        staleFacets.resolve();
        await releaseFacets.promise;
      }
      return route.fulfill({ json: pathname.endsWith("/books") ? { items, total: items.length } :
        { total: items.length, genres: [], languages: [], formats: items.map(() => ({ value: "cbr", count: 1 })), offline: device } });
    }
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });

  await page.goto(`${android}/#library`);
  await page.getByRole("button", { name: "Есть неотправленные книги" }).tap();
  await page.locator("#android-server-settings").getByText("Книг ждут отправки · 1", { exact: true }).waitFor();
  await page.getByText(/Сервер отклонил файлы/).waitFor();
  try {
    await page.goto(`${android}/#library`);
    holdFacets = true;
    await page.reload();
    await page.getByRole("button", { name: "Есть неотправленные книги" }).waitFor();
    await staleFacets.promise;
    const refreshed = page.waitForResponse((response) => {
      const url = new URL(response.url());
      return url.pathname === "/api/v1/facets" && !url.searchParams.get("device") && response.ok();
    });
    uploaded = true;
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    const { formats } = await (await refreshed).json();
    assert.equal(formats[0].value, "cbr");
    await page.locator(`.book-card[data-book="${comic.id}"]`).waitFor();
    assert.equal(await page.getByRole("button", { name: "Есть неотправленные книги" }).count(), 0);
  } finally {
    releaseFacets.resolve();
  }
});

test("browser-android-import-bell Колокольчик показывает очередь, байты и подтверждение отправки", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const pending = { connected: true, online: false, downloaded: 1, pending: 1, imports: { pending: 1 } };
  const active = { ...pending, online: true, imports: { pending: 1, active: 1 }, offline_writes: true };
  const book = { book_id: "0123456789abcdef0123456789abcdef", title: "Тестовая книга", total: 8192 };
  let status = pending;
  const jobsBlocked = Promise.withResolvers(), releaseJobs = Promise.withResolvers();
  t.after(() => releaseJobs.resolve());
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: status });
    if (pathname === "/android/update") return route.fulfill({ status: 204 });
    if (pathname === "/android/narration-model") return route.fulfill({ status: 404 });
    if (pathname === "/api/v1/jobs" && status.online) {
      jobsBlocked.resolve();
      await releaseJobs.promise;
    }
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });
  await page.goto(`${android}/#library`);
  const bell = page.getByRole("button", { name: "Фоновые задачи" });
  await bell.tap();
  const panel = page.locator("#activity-android-imports");
  await panel.getByText("Книг ждут отправки · 1").waitFor();
  await panel.getByText("Отправка продолжится после восстановления соединения.").waitFor();
  const refresh = () => page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  const progress = panel.getByRole("progressbar", { name: "Отправка файла" });

  status = { ...active, import_progress: { ...book, bytes: 3072 } };
  await refresh();
  await panel.getByText(book.title).waitFor();
  await panel.getByText(/37%/).waitFor();
  assert.equal(await progress.getAttribute("value"), "3072");
  assert.equal(await progress.getAttribute("max"), "8192");
  assert.equal(await panel.getByText(/Книг отправлено/).count(), 0);
  const sendingBell = await bell.elementHandle();
  await jobsBlocked.promise;

  status = { ...active, import_progress: { ...book, bytes: book.total } };
  await panel.getByText("Ждём подтверждения сервера").waitFor();
  assert.equal(await progress.getAttribute("value"), "8192");
  assert.equal(await sendingBell.evaluate((button) => button.isConnected), true);
  assert.equal(await panel.getByText(/Книг отправлено/).count(), 0);

  status = { ...pending, online: true, imports: { pending: 1, retry: 1 } };
  await refresh();
  await panel.getByText("Отправка не завершилась. Повторим автоматически.").waitFor();
  assert.equal(await progress.count(), 0);
  assert.equal(await panel.getByText("Книг ждут отправки · 1").count(), 1);

  status = { ...active, pending: 0, imports: { sent: 1 } };
  await refresh();
  await panel.getByText("Книг отправлено · 1").waitFor();
  assert.equal(await panel.getByText(/Книг ждут отправки|Ждём подтверждения сервера/).count(), 0);
  releaseJobs.resolve();
});

test("browser-profile-kazakh Регистрация по приглашению и повтор входа на RU, EN и KK", { timeout: 30000 }, async (t) => {
  const profile = await mkdtemp(join(tmpdir(), "foliowake-browser-family-"));
  const context = await browser.newContext({ locale: "kk-KZ", viewport: { width: 320, height: 720 } });
  const page = await context.newPage();
  const loginContexts = [];
  let server;
  t.after(async () => {
    const contexts = [context, ...loginContexts];
    await Promise.all(contexts.flatMap((session) => session.pages().map((tab) =>
      tab.unrouteAll({ behavior: "wait" }))));
    await Promise.all(contexts.map((session) => session.close()));
    await server?.stop();
    await rm(profile, { recursive: true, force: true });
  });
  const token = "synthetic-browser-owner-token-2026";
  const headers = { Authorization: "Bearer " + token };
  await writeFile(join(profile, "settings.json"), JSON.stringify({
    server: { allow_remote: true, token },
    sources: [{ id: "flibusta-opds", kind: "opds", name: "Test OPDS", enabled: false, url: `http://127.0.0.1:${defaultOPDS.address().port}/opds` }],
  }));
  server = await serve(profile, { headers });
  const invitation = await fetch(server.origin + "/api/v1/auth/invites", {
    method: "POST", headers: { ...headers, "X-LibreShelf-Client": "web" },
  });
  assert.equal(invitation.status, 200);
  const { invite } = await invitation.json();

  const accountOrigin = "https://family.example.test";
  // HTTPS снаружи, настоящий сервер в локальном профиле за обратным прокси.
  const proxyAccount = async (route) => {
    const url = new URL(route.request().url());
    const forwarded = route.request().headers();
    if (forwarded.origin === accountOrigin) forwarded.origin = server.origin;
    const response = await route.fetch({ url: server.origin + url.pathname + url.search, headers: forwarded });
    await route.fulfill({ response });
  };
  await page.route(accountOrigin + "/**", proxyAccount);
  await page.goto(accountOrigin + "/#invite=" + invite);
  const register = page.getByRole("dialog", { name: "Есептік жазба жасау", exact: true });
  const password = "synthetic-reader-password-2026";
  const inviteField = register.getByLabel("Шақыру", { exact: true });
  assert.equal(await inviteField.inputValue(), invite);
  await inviteField.fill("invalid-test-invitation");
  await register.getByLabel("Лақап ат", { exact: true }).fill("reader");
  await register.getByLabel("Электрондық пошта", { exact: true }).fill("reader@example.test");
  await register.getByLabel("Құпиясөз", { exact: true }).fill(password);
  const create = register.getByRole("button", { name: "Жасау", exact: true });
  await create.click();
  await register.getByText("Тіркелу мүмкін болмады. Шақыруды және енгізілген деректерді тексеріңіз.", { exact: true }).waitFor();
  await inviteField.fill(invite);
  await create.click();
  await register.waitFor({ state: "hidden" });

  const openAccount = async () => {
    await page.goto(accountOrigin + "/#settings");
    await page.getByRole("combobox", { name: "Баптаулар бөлімдері", exact: true }).selectOption("account");
    await page.getByText("reader@example.test", { exact: false }).waitFor();
  };
  await openAccount();
  await page.getByRole("button", { name: "Екі факторлы қорғауды қосу", exact: true }).click();
  const totp = page.getByRole("dialog", { name: "Екі факторлы қорғау", exact: true });
  await totp.getByText("Құпиясөзіңізді растаңыз.", { exact: true }).waitFor();
  await totp.getByRole("button", { name: "Бас тарту", exact: true }).click();
  await page.getByRole("button", { name: "Шығу", exact: true }).click();

  for (const [locale, language, title, loginLabel, passwordLabel, submit, message] of [
    ["kk-KZ", "kk", "Foliowake жүйесіне кіру", "Лақап ат немесе электрондық пошта", "Құпиясөз", "Кіру",
      "Лақап ат, электрондық пошта, құпиясөз немесе кодты тексеріңіз."],
    ["en-US", "en", "Sign in to Foliowake", "Nickname or email", "Password", "Sign in",
      "Check your nickname, email, password, or code."],
    ["ru-RU", "ru", "Войти в Foliowake", "Никнейм или почта", "Пароль", "Войти",
      "Проверьте никнейм, почту, пароль или код."],
  ]) {
    let loginPage = page;
    if (language !== "kk") {
      const loginContext = await browser.newContext({ locale, viewport: { width: 320, height: 720 } });
      loginContexts.push(loginContext);
      loginPage = await loginContext.newPage();
      await loginPage.route(accountOrigin + "/**", proxyAccount);
      await loginPage.goto(accountOrigin);
    }
    const login = loginPage.getByRole("dialog", { name: title, exact: true });
    const button = login.getByRole("button", { name: submit, exact: true });
    await login.getByLabel(loginLabel, { exact: true }).fill("reader");
    await login.getByLabel(passwordLabel, { exact: true }).fill("invalid-test-password");
    const rejected = loginPage.waitForResponse(accountOrigin + "/api/v1/auth/login");
    await button.click();
    const response = await rejected;
    assert.equal(response.status(), 401);
    assert.equal((await response.json()).code, "invalid_credentials");
    await login.getByText(message, { exact: true }).waitFor();
    await login.getByLabel(passwordLabel, { exact: true }).fill(password);
    const retried = loginPage.waitForResponse(accountOrigin + "/api/v1/auth/login");
    await button.click();
    assert.equal((await retried).status(), 200);
    await login.waitFor({ state: "hidden" });
    assert.equal(await loginPage.locator("html").getAttribute("lang"), language);
  }
  await openAccount();
});

test("browser-mobile-account Вход в семейный профиль и скачивание личного индекса", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 360, height: 680 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const accountWeb = "https://reader.example.test";
  let personal = false;
  const accountRoute = async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname === "/android/status")
      return route.fulfill({ json: { online: true, connected: true, auth_mode: personal ? "profile" : "token" } });
    if (url.pathname === "/android/update") return route.fulfill({ status: 204 });
    if (url.pathname === "/api/v1/auth/profile") return personal
      ? route.fulfill({ json: { id: "ab".repeat(16), nickname: "Читатель", device: true } })
      : route.fulfill({ status: 403 });
    if (url.pathname === "/api/v1/profile/inpx/books") {
      assert.equal(personal, true);
      assert.equal(url.origin, accountWeb);
      return route.fulfill({ body: "Личный индекс", headers: {
        "Content-Disposition": 'attachment; filename="books.inpx"',
        "Content-Type": "application/octet-stream",
      } });
    }
    const headers = route.request().headers();
    delete headers.origin;
    return route.fulfill({ response: await route.fetch({ url: backend + url.pathname + url.search, headers }) });
  };
  await page.route(`${android}/**`, accountRoute);
  await page.route(`${accountWeb}/**`, accountRoute);
  await page.goto(android);
  await openSettings(page);
  await page.getByRole("combobox", { name: "Разделы настроек" }).selectOption("account");
  await page.getByText("Сейчас открыт профиль владельца по токену.", { exact: true }).waitFor();
  const signIn = page.getByRole("link", { name: "Войти или создать учётную запись", exact: true });
  assert.equal(await signIn.getAttribute("href"), "/android/account");
  assert.equal(await page.getByRole("button", { name: "Сохранить настройки", exact: true }).count(), 0);
  const personalBooks = page.getByRole("button", { name: "Скачать личный индекс книг", exact: true });
  assert.equal(await personalBooks.count(), 0);
  personal = true;
  await page.goto(android);
  await openSettings(page);
  await page.getByRole("combobox", { name: "Разделы настроек" }).selectOption("account");
  await page.getByText("Читатель", { exact: true }).waitFor();
  assert.equal(await personalBooks.count(), 0);
  await page.goto(accountWeb);
  await openSettings(page);
  await page.getByRole("combobox", { name: "Разделы настроек" }).selectOption("account");
  await page.getByText("Читатель", { exact: true }).waitFor();
  await page.getByRole("button", { name: "Скачать личный индекс комиксов", exact: true }).waitFor();
  const downloading = page.waitForEvent("download");
  await personalBooks.tap();
  const file = await downloading;
  assert.equal(file.suggestedFilename(), "books.inpx");
  assert.equal(await readFile(await file.path(), "utf8"), "Личный индекс");
});

test("browser-android-update-kazakh Native update recovery localizes the installer failure", { timeout: 25000 }, async (t) => {
  const { page } = await openLibrary(t, { locale: "kk-KZ", viewport: { width: 360, height: 680 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  let installs = 0;
  let progress = { stage: "idle", attempt: 0 };
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { connected: true, online: true, update_source: true } });
    if (pathname === "/android/update") return route.fulfill({ json: { version: "0.1.9", changes: [] } });
    if (pathname === "/android/update-progress") return route.fulfill({ json: progress });
    if (pathname === "/android/install-update") {
      installs++;
      progress = { stage: "error", attempt: installs, code: "update_unavailable", error: installs === 1
        ? "Permission: Разрешите установку для LibreShelf, затем снова выберите обновление" : "unknown native detail" };
      return route.fulfill({ status: 204 });
    }
    const headers = route.request().headers();
    delete headers.origin;
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search, headers }) });
  });
  await page.goto(android);
  const dialog = page.getByRole("dialog", { name: "Foliowake жаңартуы 0.1.9" });
  await dialog.getByRole("link", { name: "Жаңарту", exact: true }).click();
  await dialog.getByText("Foliowake қолданбасына орнатуға рұқсат беріп, жаңартуды қайта таңдаңыз", { exact: true }).waitFor();
  await dialog.getByRole("link", { name: "Қайталау", exact: true }).click();
  await dialog.getByText("Жаңарту қолжетімсіз · unknown native detail", { exact: true }).waitFor();
  assert.equal(installs, 2);
});

test("browser-android-update Android показывает список изменений и передаёт установку системе", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 360, height: 680 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const changes = ["Озвучка подсвечивает фразу в тексте.", "Главная страница открывается быстрее."];
  let checks = 0, installs = 0, source = true;
  let updateProgress = { stage: "error", attempt: 7, error: "Ошибка предыдущей попытки" };
  await page.addInitScript(() => { Object.hasOwn = undefined; });
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { online: source, connected: source, update_source: source } });
    if (pathname === "/android/update") {
      checks++;
      return source ? route.fulfill({ json: { version: "0.1.9", changes } }) : route.fulfill({ status: 503 });
    }
    if (pathname === "/android/update-progress") return route.fulfill({ json: updateProgress });
    if (pathname === "/android/install-update") {
      installs++;
      return route.fulfill({ status: 204 });
    }
    const headers = route.request().headers();
    delete headers.origin;
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search, headers }) });
  });
  await page.goto(android);
  const prompt = page.getByRole("dialog", { name: "Обновление Foliowake 0.1.9", exact: true });
  await prompt.waitFor();
  assert.deepEqual(await prompt.getByRole("listitem").allTextContents(), changes);
  await prompt.getByRole("button", { name: "Позже", exact: true }).tap();
  await prompt.waitFor({ state: "hidden" });
  assert.equal(await page.locator('a[href="/android/install-update"]').count(), 0);

  await page.reload();
  await openSettings(page);
  await page.getByRole("combobox", { name: "Разделы настроек" }).selectOption("server");
  const reopen = page.getByRole("button", { name: "Что нового", exact: true });
  await reopen.waitFor();
  assert.ok(checks >= 2);
  assert.equal(await prompt.count(), 0);
  await reopen.tap();
  const install = prompt.getByRole("link", { name: "Обновить", exact: true });
  assert.equal(await install.getAttribute("href"), "/android/install-update");
  const [result] = await Promise.all([
    page.waitForResponse((response) => response.url() === android + "/android/install-update"),
    install.tap(),
  ]);
  assert.equal(result.status(), 204);
  assert.equal(installs, 1);
  const progress = prompt.getByRole("progressbar", { name: "Ход загрузки APK" });
  await progress.waitFor();
  assert.equal(await progress.getAttribute("aria-valuenow"), null);
  await prompt.getByText("Проверяем обновление…", { exact: true }).waitFor();
  assert.equal(await prompt.getByText("Ошибка предыдущей попытки", { exact: true }).count(), 0);
  assert.equal(await install.getAttribute("aria-disabled"), "true");
  await install.evaluate((el) => el.click());

  const mib = 1024 * 1024;
  updateProgress = { stage: "downloading", attempt: 8, received: mib, total: 4 * mib };
  await prompt.getByText("25% · 1.0 MB / 4.0 MB", { exact: true }).waitFor();
  assert.equal(await progress.getAttribute("aria-valuenow"), "25");
  assert.equal(installs, 1);
  source = false;
  await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  await page.locator("#android-server-settings").getByText("Работа на устройстве", { exact: true }).waitFor();
  assert.equal(await prompt.isVisible(), true);
  updateProgress = { stage: "error", attempt: 8, error: "Скачивание прервалось" };
  await prompt.getByText("Скачивание прервалось", { exact: true }).waitFor();
  await progress.waitFor({ state: "hidden" });

  source = true;
  await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  await Promise.all([
    page.waitForResponse((response) => response.url() === android + "/android/install-update"),
    prompt.getByRole("link", { name: "Повторить", exact: true }).tap(),
  ]);
  await prompt.getByText("Проверяем обновление…", { exact: true }).waitFor();
  assert.equal(await prompt.getByText("Скачивание прервалось", { exact: true }).count(), 0);
  updateProgress = { stage: "verifying", attempt: 9, received: 4 * mib, total: 4 * mib };
  await prompt.getByText("Проверяем скачанный файл…", { exact: true }).waitFor();
  assert.equal(await progress.getAttribute("aria-valuenow"), "100");
  updateProgress = { ...updateProgress, stage: "installing" };
  await prompt.getByText("Открываем установщик Android…", { exact: true }).waitFor();
  updateProgress = { ...updateProgress, stage: "handed_off" };
  await prompt.getByText("APK передан Android. Подтвердите установку в системном окне.", { exact: true }).waitFor();
  await progress.waitFor({ state: "hidden" });
  assert.equal(await prompt.getByRole("link", { name: "Повторить", exact: true }).getAttribute("aria-disabled"), "false");
  assert.equal(installs, 2);
});

test("browser-android-update-kk Этапы установки Android отображаются на казахском", { timeout: 20000 }, async (t) => {
  const { page } = await openLibrary(t, { locale: "kk-KZ", viewport: { width: 360, height: 680 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  let stage = "checking";
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { online: true, connected: true, update_source: true } });
    if (pathname === "/android/update") return route.fulfill({ json: { version: "0.1.9", changes: [] } });
    if (pathname === "/android/update-progress") return route.fulfill({ json: { stage, attempt: 1 } });
    const headers = route.request().headers();
    delete headers.origin;
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search, headers }) });
  });
  await page.goto(android);
  const prompt = page.getByRole("dialog", { name: "Foliowake жаңартуы 0.1.9", exact: true });
  for (const [phase, message] of [
    ["checking", "Жаңарту тексеріліп жатыр…"],
    ["downloading", "APK жүктеліп жатыр…"],
    ["verifying", "Жүктелген файл тексеріліп жатыр…"],
    ["installing", "Android орнатқышы ашылып жатыр…"],
  ]) {
    stage = phase;
    await prompt.getByText(message, { exact: true }).waitFor();
  }
  stage = "handed_off";
  await prompt.getByText("APK Android жүйесіне берілді. Жүйелік терезеде орнатуды растаңыз.", { exact: true }).waitFor();
});

test("browser-android-update-legacy Обновление находится после временной ошибки без входа и новых API WebView", { timeout: 25000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 360, height: 680 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  await page.addInitScript(() => {
    delete AbortSignal.timeout;
    delete AbortSignal.any;
  });
  let found = true, checks = 0;
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { online: false, connected: false, server_found: found, update_source: found } });
    if (pathname === "/android/update-progress") return route.fulfill({ json: { stage: "idle", attempt: 0, received: 0, total: 0 } });
    if (pathname === "/android/update") {
      checks++;
      if (checks === 1) return route.fulfill({ status: 503, json: { error: "Временная ошибка" } });
      return route.fulfill({ json: { version: "0.2.2", changes: ["Восстановлена проверка обновлений."] } });
    }
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });
  await page.goto(android);
  const prompt = page.getByRole("dialog", { name: "Обновление Foliowake 0.2.2", exact: true });
  await prompt.waitFor({ timeout: 13000 });
  assert.equal(checks, 2);
  found = false;
  await prompt.waitFor({ state: "hidden" });
  found = true;
  await prompt.waitFor();
  await prompt.getByRole("button", { name: "Позже", exact: true }).tap();
  await openSettings(page);
  await page.getByRole("combobox", { name: "Разделы настроек" }).selectOption("server");
  await page.getByRole("button", { name: "Что нового", exact: true }).tap();
  await prompt.waitFor();
});

test("browser-android-update-github Подключение к домашнему серверу для обновления не требуется", { timeout: 25000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 360, height: 680 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const version = "0.3.1", changes = ["Обновление доступно вне домашней сети."];
  let checks = 0;
  await page.clock.install();
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search } = new URL(route.request().url());
    if (pathname === "/android/status")
      return route.fulfill({ json: { online: false, connected: false, update_source: false, github_updates: true } });
    if (pathname === "/android/update") {
      checks++;
      return checks === 1 ? route.fulfill({ status: 503 }) : route.fulfill({ json: { version, changes } });
    }
    if (pathname === "/android/update-progress")
      return route.fulfill({ json: { stage: "idle", attempt: 0 } });
    if (pathname === "/android/install-update") return route.fulfill({ status: 204 });
    const headers = route.request().headers();
    delete headers.origin;
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search, headers }) });
  });
  const initialCheck = page.waitForResponse(android + "/android/update");
  await page.goto(android);
  assert.equal((await initialCheck).status(), 503);
  await page.locator("#catalog-scroll").waitFor();
  await page.clock.fastForward(35_000);
  const prompt = page.getByRole("dialog", { name: "Обновление Foliowake " + version, exact: true });
  await prompt.waitFor();
  assert.deepEqual(await prompt.getByRole("listitem").allTextContents(), changes);
  await prompt.getByRole("button", { name: "Позже", exact: true }).tap();
  await openSettings(page);
  await page.getByRole("combobox", { name: "Разделы настроек" }).selectOption("server");
  await page.locator("#android-server-settings").getByText("Работа на устройстве", { exact: true }).waitFor();
  await page.getByRole("button", { name: "Что нового", exact: true }).tap();
  const install = prompt.getByRole("link", { name: "Обновить", exact: true });
  const path = "/android/install-update?version=" + version;
  assert.equal(await install.getAttribute("href"), path);
  const [response] = await Promise.all([page.waitForResponse(android + path), install.tap()]);
  assert.equal(response.status(), 204);
  assert.equal(checks, 2);
});

function narrationWave() {
  const sampleRate = 8000;
  const samples = sampleRate * 2;
  const wav = Buffer.alloc(44 + samples * 2);
  wav.write("RIFF", 0);
  wav.writeUInt32LE(wav.length - 8, 4);
  wav.write("WAVEfmt ", 8);
  wav.writeUInt32LE(16, 16);
  wav.writeUInt16LE(1, 20);
  wav.writeUInt16LE(1, 22);
  wav.writeUInt32LE(sampleRate, 24);
  wav.writeUInt32LE(sampleRate * 2, 28);
  wav.writeUInt16LE(2, 32);
  wav.writeUInt16LE(16, 34);
  wav.write("data", 36);
  wav.writeUInt32LE(samples * 2, 40);
  return wav;
}

async function openNarrationFixture(t, options) {
  const { page } = await openLibrary(t, options);
  const title = "Синхронизация озвучки";
  const first = "Он увидел 🌧 над лесом.", second = "За окном шелестел дождь.";
  const third = "Вода собралась в лужи.", fourth = "Утром дождь закончился.";
  const response = await page.request.post(new URL("/api/v1/imports/books", page.url()).href, {
    headers: { "X-LibreShelf-Client": "web" },
    multipart: { files: { name: "narration.fb2", mimeType: "application/xml", buffer: Buffer.from(fb2Book(title, [[`${first} ${second.replace("шелестел", "<emphasis>шелестел</emphasis>")}`, third], [fourth]])) } },
  });
  assert.ok(response.ok(), await response.text());
  const voices = [
    { id: "nano", language: "ru", model: "Kitten Nano", label: "Ольга" },
    { id: "mini", language: "ru", model: "Kitten Mini", label: "Анастасия" },
  ];
  const requests = [];
  await page.route("**/narration/voices", (route) => route.fulfill({ json: { voices } }));
  await page.route("**/reader/*/narration", (route) => {
    requests.push(route.request().postDataJSON());
    return route.fulfill({ status: 200, contentType: "audio/wav", body: narrationWave() });
  });
  const book = await findBook(page, title);
  const id = await book.getAttribute("data-book");
  await book.press("Enter");
  await readText(page);
  await page.locator(".narration-options:not([hidden])").waitFor({ state: "attached" });
  return { page, id, first, second, third, fourth, requests };
}

async function expectNarrationHighlight(page, text) {
  await page.waitForFunction((expected) => {
    const frame = document.querySelector("#book-frame");
    const highlight = frame?.contentWindow?.CSS?.highlights?.get("libreshelf-narration");
    return highlight ? [...highlight].map((range) => range.toString()).join("") === expected : expected === null;
  }, text);
}

for (const [locale, labels] of [
  ["ru-RU", {"listen": "Слушать", "tasks": "Фоновые задачи", "done": "Готово", "checking": "Проверяем список голосов на сервере…", "failed": "Не удалось получить список голосов.", "retry": "Проверить голоса снова", "ready": "Озвучка готова к запуску.", "preparing": "Готовим фрагмент озвучки…", "pause": "Пауза", "paused": "Озвучка на паузе", "resume": "Продолжить озвучку"}],
  ["kk-KZ", {"listen": "Тыңдау", "tasks": "Фондық тапсырмалар", "done": "Дайын", "checking": "Сервердегі дауыстар тізімі тексеріліп жатыр…", "failed": "Дауыстар тізімін алу мүмкін болмады.", "retry": "Дауыстарды қайта тексеру", "ready": "Дыбыстауды бастауға болады.", "preparing": "Дыбыстау үзіндісі дайындалып жатыр…", "pause": "Кідірту", "paused": "Дыбыстау кідіртілді", "resume": "Дыбыстауды жалғастыру"}]
]) test(`browser-narration-activity ${locale} Колокольчик показывает проверку голосов, подготовку фрагмента и паузу`, { timeout: 25000 }, async (t) => {
  let releaseVoices;
  const voiceGate = new Promise((resolve) => { releaseVoices = resolve; });
  let releaseAudio;
  const audioGate = new Promise((resolve) => { releaseAudio = resolve; });
  t.after(() => { releaseVoices(); releaseAudio(); });
  const { page } = await openLibrary(t, { locale, viewport: { width: 360, height: 700 }, isMobile: true, hasTouch: true });
  const title = "Фоновая подготовка озвучки";
  const phrase = "У окна лежала новая книга.";
  const imported = await page.request.post(new URL("/api/v1/imports/books", page.url()).href, {
    headers: { "X-LibreShelf-Client": "web" },
    multipart: { files: { name: "narration-status.fb2", mimeType: "application/xml", buffer: Buffer.from(fb2Book(title, [[phrase]])) } },
  });
  assert.ok(imported.ok());
  const voices = [{ id: "nano", language: "ru", model: "Kitten Nano", label: "Ольга" }];
  let checks = 0;
  await page.route("**/api/v1/jobs", (route) => route.fulfill({ json: { items: [] } }));
  await page.route("**/narration/voices", async (route) => {
    if (++checks === 1) {
      await voiceGate;
      return route.fulfill({ status: 503, json: { error: "Временная ошибка" } });
    }
    return route.fulfill({ json: { voices } });
  });
  await page.route("**/reader/*/narration", async (route) => {
    await audioGate;
    return route.fulfill({ status: 200, contentType: "audio/wav", body: narrationWave() });
  });
  await page.locator("#catalog-search").fill(title);
  await page.locator(".book-card").filter({ has: page.getByText(title, { exact: true }) }).press("Enter");
  await readText(page);
  const listen = page.getByRole("button", { name: labels.listen, exact: true });
  const bell = page.getByRole("button", { name: labels.tasks, exact: true });
  const busy = bell.locator(".dot");
  const dialog = page.getByRole("dialog", { name: labels.tasks, exact: true });
  const message = dialog.getByRole("status");
  const close = dialog.getByRole("button", { name: labels.done, exact: true });
  assert.ok(await listen.isVisible());
  await busy.waitFor();
  await bell.tap();
  await message.getByText(labels.checking).waitFor();
  releaseVoices();
  await message.getByText(labels.failed).waitFor();
  await busy.waitFor({ state: "hidden" });
  await dialog.getByRole("button", { name: labels.retry }).tap();
  await message.getByText(labels.ready).waitFor();
  await close.tap();
  await listen.tap();
  await busy.waitFor();
  await bell.tap();
  await message.getByText(labels.preparing).waitFor();
  await close.tap();
  await page.getByRole("button", { name: labels.pause, exact: true }).tap();
  await bell.tap();
  await message.getByText(labels.paused).waitFor();
  await busy.waitFor({ state: "hidden" });
  assert.match(page.url(), /#reader$/);
  releaseAudio();
  await close.tap();
  await page.getByRole("button", { name: labels.resume, exact: true }).tap();
  await expectNarrationHighlight(page, phrase);
});

test("browser-narration Озвучка подсвечивает фразы, прокручивает текст и меняет главу в читалке", { timeout: 30000 }, async (t) => {
  const { page, id, first, second, third, fourth, requests } = await openNarrationFixture(t);
  const frame = page.locator("#book-frame");
  const book = page.frameLocator("#book-frame");
  await book.locator('[data-ls-block="1"]').evaluate((block) => { block.style.marginTop = "1600px"; });
  const original = await frame.evaluateHandle((element) => {
    const document = element.contentDocument;
    const block = document.querySelector('[data-ls-block="0"]');
    const rect = block.getBoundingClientRect();
    return { element, document, block, html: block.innerHTML, width: rect.width, height: rect.height };
  });
  const saved = page.waitForResponse((response) => response.request().method() === "PATCH" &&
    response.url().endsWith(`/books/${id}/state`) && response.request().postDataJSON()?.position?.quote === second);
  await page.getByRole("button", { name: "Слушать", exact: true }).click();
  await expectNarrationHighlight(page, first);
  await expectNarrationHighlight(page, second);
  assert.ok(await frame.evaluate((element, initial) => {
    const block = element.contentDocument.querySelector('[data-ls-block="0"]');
    const rect = block.getBoundingClientRect();
    return element === initial.element && element.contentDocument === initial.document && block === initial.block &&
      block.innerHTML === initial.html && rect.height === initial.height && rect.width === initial.width &&
      element.contentWindow.getSelection().isCollapsed;
  }, original));
  await page.getByRole("button", { name: "Пауза", exact: true }).click();
  assert.ok((await saved).ok());
  const options = page.getByLabel("Параметры озвучки", { exact: true });
  await options.click();
  await page.getByLabel("Скорость").waitFor();
  const nextVoice = page.waitForRequest((request) => request.url().endsWith("/narration") && request.postDataJSON()?.voice === "mini");
  await page.getByLabel("Модель и голос").selectOption("mini");
  await page.getByRole("button", { name: "Продолжить озвучку", exact: true }).click();
  assert.equal((await nextVoice).postDataJSON().start, [...first].length + 1);
  await expectNarrationHighlight(page, second);
  assert.equal(await page.getByLabel("Модель и голос").inputValue(), "mini");
  assert.ok(requests.some((item) => item.voice === "nano" && item.start === 0));
  await expectNarrationHighlight(page, third);
  await page.waitForFunction(() => {
    const frame = document.querySelector("#book-frame");
    const block = frame?.contentDocument?.querySelector('[data-ls-block="1"]');
    if (!block || !frame.contentWindow.scrollY) return false;
    const { top, bottom } = block.getBoundingClientRect();
    return top < frame.clientHeight && bottom > 0;
  });
  await expectNarrationHighlight(page, fourth);
  assert.ok(await frame.evaluate((element, initial) => element === initial.element && element.contentDocument !== initial.document, original));
  const stop = page.getByRole("button", { name: "Остановить озвучку", exact: true });
  if (!await stop.isVisible()) await options.click();
  await stop.click();
  await expectNarrationHighlight(page, null);
  await book.getByText(fourth, { exact: true }).waitFor();
});

test("browser-pronunciation Ударение сохраняется для книги и общего словаря, не меняя выделение", { timeout: 30000 }, async (t) => {
  const { page, id, first, second, requests } = await openNarrationFixture(t);
  const paragraph = page.frameLocator("#book-frame").getByText(second, { exact: false });
  const selectWord = async () => {
    await paragraph.evaluate((el) => {
      const word = [...el.querySelectorAll("em")].find((node) => node.textContent === "шелестел");
      if (!word) throw new Error("Слово для ударения отсутствует");
      const range = word.ownerDocument.createRange();
      range.selectNodeContents(word);
      const selection = word.ownerDocument.defaultView.getSelection();
      selection.removeAllRanges();
      selection.addRange(range);
      word.dispatchEvent(new MouseEvent("mouseup", { bubbles: true }));
    });
    await page.getByRole("button", { name: "Ударение", exact: true }).click();
  };
  const readRules = async () => (await page.request.get(new URL("/api/v1/settings", page.url()).href).then((r) => r.json())).reader.pronunciations || [];
  await selectWord();
  await page.getByLabel("Во всех книгах", { exact: true }).selectOption("шеле́стел");
  await page.getByLabel("В этой книге", { exact: true }).selectOption("шелесте́л");
  await page.getByRole("button", { name: "Сохранить", exact: true }).click();
  await page.getByRole("dialog", { name: "Ударение", exact: true }).waitFor({ state: "hidden" });
  const rules = await readRules();
  assert.deepEqual(rules.map(({ word, spoken }) => [word, spoken]), [["шелестел", "шеле́стел"], ["шелестел", "шелесте́л"]]);
  assert.match(rules[1].content_id, /^sha256:[0-9a-f]{64}$/);
  await page.goto(new URL("/?book=" + id, page.url()).href);
  await selectWord();
  assert.equal(await page.getByLabel("В этой книге", { exact: true }).inputValue(), "шелесте́л");
  assert.equal(await page.getByLabel("Во всех книгах", { exact: true }).inputValue(), "шеле́стел");
  await page.getByLabel("В этой книге", { exact: true }).selectOption("");
  await page.getByText("После сохранения начать озвучку с выделения", { exact: true }).click();
  await page.getByRole("button", { name: "Сохранить", exact: true }).click();
  await expectNarrationHighlight(page, second);
  assert.equal(requests[0].start, [...first].length + 1);
  assert.deepEqual(await readRules(), [{ word: "шелестел", spoken: "шеле́стел" }]);
});

test("browser-narration-position После паузы озвучка запускается с нового места чтения", { timeout: 25000 }, async (t) => {
  const { page, first, third } = await openNarrationFixture(t);
  const listen = page.getByRole("button", { name: "Слушать", exact: true });
  const later = page.frameLocator("#book-frame").locator('[data-ls-block="1"]');
  await later.evaluate((block) => {
    block.style.marginTop = "1600px";
    block.style.marginBottom = "800px";
  });
  await listen.click();
  await expectNarrationHighlight(page, first);
  await page.getByRole("button", { name: "Пауза", exact: true }).click();
  await later.evaluate((block) => block.scrollIntoView());
  await listen.click();
  await expectNarrationHighlight(page, third);
});

test("browser-typography-axes Пробелы, ширина букв и контраст меняются при сохранении позиции озвучки", { timeout: 30000 }, async (t) => {
  const { page, first } = await openNarrationFixture(t);
  const book = page.frameLocator("#book-frame");
  const typography = page.getByRole("button", { name: "Настройки чтения", exact: true });
  const dialog = page.getByRole("dialog");
  const stretch = dialog.locator('[name="word_stretch"]');
  const save = async () => {
    await dialog.getByRole("button", { name: "Сохранить", exact: true }).click();
    await dialog.waitFor({ state: "hidden" });
    await readText(page);
  };
  const metrics = () => book.locator('[data-ls-block="0"]').evaluate(async (el) => {
    const doc = el.ownerDocument;
    await doc.fonts.ready;
    const range = doc.createRange();
    range.setStart(el.firstChild, 0);
    range.setEnd(el.firstChild, 2);
    const css = doc.defaultView.getComputedStyle(el);
    return {
      loaded: [...doc.fonts].some((face) => face.family.includes("Roboto Flex") && face.status === "loaded"),
      width: range.getBoundingClientRect().width,
      weight: css.fontWeight,
      spacing: parseFloat(css.wordSpacing),
      kerning: css.fontKerning,
      rendering: css.textRendering.toLowerCase(),
      color: css.color,
    };
  });
  await typography.click();
  assert.equal(await stretch.isVisible(), false);
  await dialog.getByLabel("Шрифт", { exact: true }).selectOption("Roboto Flex");
  await dialog.getByLabel("Размер, px").fill("24");
  await dialog.getByLabel("Режим чтения").selectOption("pages");
  await dialog.getByLabel("Интервал между словами").selectOption("-4");
  await dialog.getByLabel("Растяжка слов").selectOption("custom");
  await stretch.fill("-20");
  await dialog.getByLabel("Насыщенность шрифта").selectOption("-0.5");
  await dialog.getByLabel("Хинтинг и отрисовка").selectOption("geometricPrecision");
  await dialog.getByLabel("Кернинг").selectOption("none");
  await dialog.getByLabel("Высокий контраст текста").check();
  await save();
  await page.locator("#reader-screen-pages").filter({ hasText: "1 / 1" }).waitFor();
  const narrow = await metrics();
  assert.deepEqual([narrow.loaded, narrow.weight, narrow.kerning, narrow.rendering, narrow.color],
    [true, "350", "none", "geometricprecision", "rgb(255, 255, 255)"]);
  assert.ok(narrow.spacing < 0);

  await page.getByRole("button", { name: "Слушать", exact: true }).click();
  await expectNarrationHighlight(page, first);
  await page.getByRole("button", { name: "Пауза", exact: true }).click();
  await typography.click();
  assert.equal(await stretch.inputValue(), "-20");
  await stretch.fill("20");
  await dialog.getByLabel("Интервал между словами").selectOption("custom");
  await dialog.getByLabel("Свой интервал, % от кегля").fill("12.5");
  await dialog.getByLabel("Режим чтения").selectOption("scroll");
  await save();
  assert.equal(await page.locator("#reader-screen-pages").count(), 0);
  const wide = await metrics();
  assert.ok(wide.loaded && wide.width > narrow.width * 1.08);
  assert.equal(wide.spacing, 3);
  await expectNarrationHighlight(page, first);
  await page.getByRole("button", { name: "Продолжить озвучку", exact: true }).click();
  await expectNarrationHighlight(page, first);
  const { reader } = await (await page.request.get(new URL("/api/v1/settings", page.url()).href)).json();
  assert.deepEqual([reader.flow, reader.word_spacing, reader.word_stretch, reader.font_weight, reader.high_contrast], ["scroll", 12.5, 20, -.5, true]);
});

test("browser-narration-swipe На узком экране свайп листает текст, озвучку включает кнопка", { timeout: 25000 }, async (t) => {
  const { page, fourth, requests } = await openNarrationFixture(t, { viewport: { width: 360, height: 700 }, isMobile: true, hasTouch: true });
  const client = await page.context().newCDPSession(page);
  const swipe = async (points) => {
    const { x, y, width, height } = await page.locator("#book-frame").boundingBox();
    for (const [index, [fx, fy]] of points.entries()) {
      await client.send("Input.dispatchTouchEvent", {
        type: index === 0 ? "touchStart" : "touchMove",
        touchPoints: [{ x: Math.round(x + width * fx), y: Math.round(y + height * fy), id: 1 }],
      });
    }
    await client.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
  };
  await swipe([[.50, .38], [.33, .38], [.12, .38]]);
  await swipe([[.50, .65], [.50, .45], [.50, .23]]);
  await page.frameLocator("#book-frame").getByText(fourth, { exact: true }).waitFor();
  assert.deepEqual(requests, []);
  await page.getByRole("button", { name: "Слушать", exact: true }).tap();
  await expectNarrationHighlight(page, fourth);
});

test("browser-narration-native Android со старым WebView запускает звук и восстанавливает место фонового плеера", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 360, height: 700 }, isMobile: true, hasTouch: true });
  await page.addInitScript(() => {
    delete AbortSignal.timeout;
    delete AbortSignal.any;
  });
  const backend = new URL(page.url()).origin;
  const android = "http://reader.test.mygo.localhost";
  const title = "Озвучка при блокировке";
  const imported = await page.request.post(backend + "/api/v1/imports/books", {
    headers: { "X-LibreShelf-Client": "web" },
    multipart: { files: { name: "background.fb2", mimeType: "application/xml", buffer: Buffer.from(fb2Book(title, [["Мы остались дома."], ["Наутро показалось солнце."]])) } },
  });
  assert.ok(imported.ok());
  const book = await findBook(page, title);
  const id = await book.getAttribute("data-book");
  const actions = [], saved = [];
  let native, nativeReady = true, requestsForWAV = 0;
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { connected: true, online: true } });
    if (pathname === "/android/narration") {
      if (route.request().method() === "GET") {
        assert.match(new URLSearchParams(search).get("session"), /^[A-Z2-7]{26}$/);
        return route.fulfill({ json: { available: nativeReady, ...native } });
      }
      const data = route.request().postDataJSON();
      actions.push(data.action);
      if (data.action === "start") {
        assert.equal(data.book_id, id);
        assert.equal(data.position.chapter, 0);
        native = { wanted: true, active: true, playing: true, position: data.position, phrase: "Мы остались дома." };
      } else if (data.action === "stop") native = { ...native, active: false, wanted: false, playing: false };
      return route.fulfill({ json: { available: true, ...native } });
    }
    if (pathname === "/api/v1/narration/voices") return route.fulfill({ json: { voices: [{ id: "slow", language: "ru", model: "Shtorm", label: "Диктор" }] } });
    if (/\/reader\/[^/]+\/narration$/.test(pathname)) {
      requestsForWAV++;
      return route.fulfill({ contentType: "audio/wav", body: narrationWave() });
    }
    if (pathname.endsWith("/state") && route.request().method() === "PATCH") saved.push(route.request().postDataJSON());
    const headers = route.request().headers();
    delete headers.origin;
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search, headers }) });
  });
  await page.goto(`${android}/?book=${id}`);
  await readText(page);
  const frame = await page.locator("#book-frame").elementHandle();
  await page.frameLocator("#book-frame").getByText("Мы остались дома.", { exact: true }).evaluate((el) => {
    const text = el.firstChild, start = text.textContent.indexOf("дома");
    const range = el.ownerDocument.createRange();
    range.setStart(text, start);
    range.setEnd(text, start + 4);
    el.ownerDocument.defaultView.getSelection().addRange(range);
    el.dispatchEvent(new MouseEvent("mouseup", { bubbles: true }));
  });
  await page.getByRole("button", { name: "Ударение", exact: true }).tap();
  const settings = page.getByRole("dialog", { name: "Ударение", exact: true });
  await settings.getByText(/выберите установленный голос Shtorm/).waitFor();
  assert.equal(await settings.getByRole("checkbox", { name: /начать озвучку/ }).count(), 0);
  await settings.getByRole("button", { name: "Отмена", exact: true }).tap();
  await page.getByRole("button", { name: "Слушать", exact: true }).tap();
  await expectNarrationHighlight(page, "Мы остались дома.");
  native = { ...native, position: { ...native.position, chapter: 1, block: 0, offset: 0, quote: "Наутро показалось солнце.", fraction: .5 }, phrase: "Наутро показалось солнце." };
  await expectNarrationHighlight(page, native.phrase);
  assert.ok(await frame.evaluate((element) => element === document.querySelector("#book-frame")));
  await page.getByLabel("Инструменты чтения", { exact: true }).tap();
  await page.getByLabel("Параметры озвучки", { exact: true }).tap();
  await page.getByRole("button", { name: "Остановить озвучку", exact: true }).tap();
  await expectNarrationHighlight(page, null);
  await page.frameLocator("#book-frame").getByText(native.phrase, { exact: true }).waitFor();
  assert.deepEqual(actions, ["start", "stop"]);
  assert.ok(!saved.some(({ position }) => position.chapter === 1));
  assert.equal(requestsForWAV, 0);
  nativeReady = false;
  await page.getByRole("button", { name: "Слушать", exact: true }).tap();
  await expectNarrationHighlight(page, native.phrase);
  assert.ok(requestsForWAV > 0);
  assert.deepEqual(actions, ["start", "stop"]);
});

test("browser-narration-offline Android сохраняет озвучку главы и продолжает с места чтения без сети", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 360, height: 700 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin;
  const android = "http://reader.test.mygo.localhost";
  const title = "Аудио без сети";
  const later = "Дорога вела к берегу.";
  const imported = await page.request.post(backend + "/api/v1/imports/books", {
    headers: { "X-LibreShelf-Client": "web" },
    multipart: { files: { name: "offline-narration.fb2", mimeType: "application/xml",
      buffer: Buffer.from(fb2Book(title, [["Солнце уже взошло.", later], ["Началась следующая глава."]])) } },
  });
  assert.ok(imported.ok());
  const id = await (await findBook(page, title)).getAttribute("data-book");
  const cached = { id: "slow", language: "ru", model: "Shtorm Slow Q8", label: "Диктор" };
  const other = { id: "fast", language: "ru", model: "Shtorm Fast Q8", label: "Чтец" };
  let online = true, preparation, playback, hasCache = false, offlineRequests = 0;
  const actions = [];
  await page.route(`${android}/**`, async (route) => {
    const { pathname, searchParams, search } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { connected: true, online } });
    if (pathname === "/android/narration") {
      if (route.request().method() === "POST") {
        const request = route.request().postDataJSON();
        actions.push(request);
        if (request.action === "prepare") {
          assert.ok(online);
          assert.deepEqual(request.voice_info, cached);
          preparation = { chapter: request.position.chapter, voice: request.voice, state: "running", completed: 1, total: 2 };
        } else if (request.action === "cancel_prepare") {
          preparation = { ...preparation, state: "cancelled" };
        } else if (request.action === "start") {
          assert.equal(online, false);
          assert.equal(request.position.chapter, 0);
          assert.equal(request.position.block, 1);
          assert.equal(request.voice, cached.id);
          playback = { wanted: true, active: true, playing: true, position: request.position, phrase: later };
        } else if (request.action === "stop") {
          playback = undefined;
        }
      }
      const chapter = Number(searchParams.get("chapter") || 0);
      return route.fulfill({ json: {
        available: online || hasCache && chapter === 0,
        can_prepare: online,
        voices: hasCache && chapter === 0 ? [cached] : [],
        preparation: online ? preparation : undefined,
        ...playback,
      } });
    }
    if (pathname === "/api/v1/narration/voices") {
      if (!online) offlineRequests++;
      return route.fulfill({ json: { voices: [cached, other] } });
    }
    if (/\/reader\/[^/]+\/narration$/.test(pathname)) {
      if (!online) offlineRequests++;
      return route.abort();
    }
    const headers = route.request().headers();
    delete headers.origin;
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search, headers }) });
  });
  const readerURL = `${android}/?book=${id}`;
  await page.goto(readerURL);
  await readText(page);
  const bell = page.getByRole("button", { name: "Фоновые задачи", exact: true });
  const dialog = page.getByRole("dialog", { name: "Фоновые задачи", exact: true });
  await bell.tap();
  await dialog.getByRole("button", { name: "Сохранить озвучку главы", exact: true }).tap();
  await dialog.getByRole("status").getByText(/Сохраняем озвучку главы.*1 \/ 2/).waitFor();
  await bell.locator(".dot").waitFor();
  await dialog.getByRole("button", { name: "Отменить сохранение озвучки", exact: true }).tap();
  await dialog.getByRole("status").getByText("Сохранение озвучки отменено.").waitFor();
  await dialog.getByRole("button", { name: "Сохранить озвучку главы", exact: true }).tap();
  await dialog.getByRole("status").getByText(/Сохраняем озвучку главы.*1 \/ 2/).waitFor();
  preparation = { ...preparation, state: "done", completed: 2 };
  hasCache = true;
  await dialog.getByRole("status").getByText("Озвучка главы сохранена для прослушивания без сети.").waitFor();
  await page.getByRole("button", { name: "Готово", exact: true }).tap();
  online = false;
  await page.goto(readerURL);
  await readText(page);
  await page.getByLabel("Инструменты чтения", { exact: true }).tap();
  await page.getByLabel("Параметры озвучки", { exact: true }).tap();
  assert.deepEqual(await page.getByLabel("Модель и голос").locator("option").allTextContents(), ["Shtorm Slow Q8 · Диктор"]);
  await page.getByLabel("Инструменты чтения", { exact: true }).tap();
  await page.frameLocator("#book-frame").getByText(later, { exact: true }).evaluate((block) => {
    block.style.marginTop = "1400px";
    block.style.marginBottom = "800px";
    block.scrollIntoView();
  });
  await page.getByRole("button", { name: "Слушать", exact: true }).tap();
  await expectNarrationHighlight(page, later);
  await page.locator(".reader-footer").getByRole("button", { name: "Следующая", exact: true }).tap();
  await page.frameLocator("#book-frame").getByText("Началась следующая глава.", { exact: true }).waitFor();
  await bell.tap();
  await dialog.getByRole("status").getByText(/Для этой главы нет сохранённой озвучки/).waitFor();
  assert.equal(await dialog.getByRole("button", { name: "Сохранить озвучку главы", exact: true }).count(), 0);
  assert.deepEqual(actions.map((action) => action.action), ["prepare", "cancel_prepare", "prepare", "start", "stop"]);
  assert.equal(offlineRequests, 0);
});

test("browser-narration-localized-recovery Android translates cached narration and model failures", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { locale: "kk-KZ", viewport: { width: 360, height: 740 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const title = "Дыбыстау сынағы";
  const imported = await page.request.post(backend + "/api/v1/imports/books", {
    headers: { "X-LibreShelf-Client": "web" },
    multipart: { files: { name: "narration-recovery.fb2", mimeType: "application/xml", buffer: Buffer.from(fb2Book(title, [["Первый фрагмент для чтения."]])) } },
  });
  assert.ok(imported.ok());
  await page.locator("#catalog-search").fill(title);
  const card = page.locator(".book-card").filter({ hasText: title });
  await card.waitFor();
  const id = await card.getAttribute("data-book");
  const fast = { id: "shtorm-fast-q8:default", model: "Shtorm Fast Q8", label: "Диктор", language: "ru", on_device: true };
  let playback;
  await page.route(`${android}/**`, async (route) => {
    const request = route.request(), { pathname, search } = new URL(request.url());
    if (pathname === "/android/status") return route.fulfill({ json: { online: false, connected: false, downloaded: 1 } });
    if (pathname === "/android/narration-model") return route.fulfill({ json: { models: [
      { voice: "shtorm-slow-q8:default", label: "Shtorm Slow Q8", state: "error", code: "model_install_failed", error: "Не удалось установить модель. Источник модели вернул HTTP 503", bytes: 0, total: 238892632 },
      { voice: fast.id, label: fast.model, state: "ready", bytes: 238892632, total: 238892632 },
    ] } });
    if (pathname === "/android/narration") {
      if (request.method() === "POST") {
        const command = request.postDataJSON();
        assert.equal(command.voice, fast.id);
        assert.equal(command.voice_info.label, "Диктор");
        playback = { active: false, wanted: false, code: "narration_failed", error: "не удалось загрузить словарь ударений офлайн-голоса" };
      }
      return route.fulfill({ json: { available: true, can_prepare: false, voices: [fast],
        preparation: { chapter: 0, voice: fast.id, state: "error", code: "narration_failed", error: "время подготовки главы истекло" }, ...playback } });
    }
    const headers = request.headers();
    delete headers.origin;
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search, headers }) });
  });
  await page.goto(`${android}/?book=${id}`);
  await readText(page);
  const bell = page.getByRole("button", { name: "Фондық тапсырмалар", exact: true });
  const dialog = page.getByRole("dialog", { name: "Фондық тапсырмалар", exact: true });
  await bell.tap();
  await dialog.getByText("Тарауды дайындау уақыты аяқталды. Қайта көріңіз", { exact: true }).waitFor();
  await dialog.getByText("Модельді орнату мүмкін болмады. Модель көзі HTTP 503 жауабын қайтарды", { exact: true }).waitFor();
  await dialog.getByRole("button", { name: "Дайын", exact: true }).tap();
  await page.getByLabel("Оқу құралдары", { exact: true }).tap();
  await page.getByLabel("Дыбыстау параметрлері", { exact: true }).tap();
  assert.deepEqual(await page.getByLabel("Модель және дауыс").locator("option").allTextContents(), ["Shtorm Fast Q8 · Баяндаушы · құрылғыда"]);
  await page.getByLabel("Оқу құралдары", { exact: true }).tap();
  await page.getByRole("button", { name: "Тыңдау", exact: true }).tap();
  const status = page.locator("#narration-status").filter({ hasText: /^Офлайн дауыстың екпін сөздігін жүктеу мүмкін болмады$/ });
  await status.waitFor({ state: "attached" });
  assert.equal(await status.textContent(), "Офлайн дауыстың екпін сөздігін жүктеу мүмкін болмады");
});

test("browser-narration-local-model Голос можно загрузить и запустить без подключения к библиотеке", { timeout: 30000 }, async (t) => {
  const { page, id, first } = await openNarrationFixture(t, { viewport: { width: 360, height: 740 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const fast = { id: "shtorm-fast-q8:default", model: "Shtorm Fast Q8", label: "Диктор", language: "ru", on_device: true };
  let pack = "missing", playback, command;
  await page.route(`${android}/**`, async (route) => {
    const request = route.request(), { pathname, search } = new URL(request.url());
    if (pathname === "/android/status") return route.fulfill({ json: { online: false, connected: false, downloaded: 1 } });
    if (pathname === "/android/narration-model") {
      if (request.method() === "POST") {
        assert.deepEqual(request.postDataJSON(), { voice: fast.id });
        pack = "downloading";
      }
      return route.fulfill({ json: { models: [
        { voice: "shtorm-slow-q8:default", label: "Shtorm Slow Q8", state: "missing", bytes: 0, total: 238892632 },
        { voice: fast.id, label: fast.model, state: pack, bytes: pack === "ready" ? 238892632 : pack === "downloading" ? 119446316 : 0, total: 238892632 },
      ] } });
    }
    if (pathname === "/android/narration") {
      if (request.method() === "POST") {
        command = request.postDataJSON();
        playback = { active: true, wanted: true, playing: true, on_device: true, position: command.position, phrase: first };
      }
      return route.fulfill({ json: { available: pack === "ready", can_prepare: false, voices: pack === "ready" ? [fast] : [], ...playback } });
    }
    const headers = request.headers();
    delete headers.origin;
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search, headers }) });
  });
  await page.goto(`${android}/?book=${id}`);
  await readText(page);
  const bell = page.getByRole("button", { name: "Фоновые задачи", exact: true });
  await bell.tap();
  const dialog = page.getByRole("dialog", { name: "Фоновые задачи" });
  await dialog.getByRole("button", { name: "Скачать Shtorm Fast Q8", exact: true }).tap();
  await dialog.getByRole("progressbar", { name: "Shtorm Fast Q8" }).waitFor();
  pack = "ready";
  await dialog.getByText("На устройстве", { exact: true }).waitFor();
  await dialog.getByRole("button", { name: "Готово", exact: true }).tap();
  await page.getByRole("button", { name: "Слушать", exact: true }).tap();
  await expectNarrationHighlight(page, first);
  assert.equal(command.action, "start");
  assert.equal(command.voice, fast.id);
  assert.match(await bell.getAttribute("title"), /Озвучка на устройстве/);
});

test("browser-narration-connected-local Android использует загруженный голос, когда сервер недоступен для синтеза", { timeout: 30000 }, async (t) => {
  const { page, id, first } = await openNarrationFixture(t, { viewport: { width: 360, height: 740 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const voice = { id: "shtorm-slow-q8:default", model: "Shtorm Slow Q8", label: "Диктор", language: "ru" };
  let serverMode = "empty", playback, command;
  await page.route(`${android}/**`, async (route) => {
    const request = route.request(), { pathname, search } = new URL(request.url());
    if (pathname === "/android/status") return route.fulfill({ json: { online: true, connected: true, downloaded: 1 } });
    if (pathname === "/api/v1/narration/voices") {
      if (serverMode === "error") return route.fulfill({ status: 503, json: { error: "Недоступно" } });
      return route.fulfill({ json: { voices: serverMode === "ready" ? [voice] : [] } });
    }
    if (pathname === "/android/narration") {
      if (request.method() === "POST") {
        command = request.postDataJSON();
        playback = { active: true, wanted: true, playing: true, on_device: !!command.voice_info.on_device, position: command.position, phrase: first };
      }
      return route.fulfill({ json: { available: true, can_prepare: true, voices: [{ ...voice, on_device: true }], ...playback } });
    }
    const headers = request.headers();
    delete headers.origin;
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search, headers }) });
  });
  for (serverMode of ["empty", "ready", "error"]) {
    playback = command = undefined;
    const list = page.waitForResponse(android + "/api/v1/narration/voices");
    await page.goto(`${android}/?book=${id}`);
    await readText(page);
    await list;
    const bell = page.getByRole("button", { name: "Фоновые задачи", exact: true });
    const dialog = page.getByRole("dialog", { name: "Фоновые задачи" });
    await bell.tap();
    if (serverMode === "ready") {
      await dialog.getByRole("button", { name: "Сохранить озвучку главы", exact: true }).waitFor();
    } else {
      await dialog.getByText("Диктор готов озвучивать книгу на устройстве.", { exact: true }).waitFor();
      assert.equal(await dialog.getByRole("button", { name: "Сохранить озвучку главы", exact: true }).count(), 0);
    }
    await dialog.getByRole("button", { name: "Готово", exact: true }).tap();
    await page.getByRole("button", { name: "Слушать", exact: true }).tap();
    await expectNarrationHighlight(page, first);
    assert.equal(command.action, "start");
    assert.equal(command.voice, voice.id);
    assert.equal(!!command.voice_info.on_device, serverMode !== "ready");
  }
});

test("browser-android-book-actions Android показывает рабочие действия в карточке книги", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).tap();
  await page.locator(".book-card").first().waitFor();
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { online: true, connected: true, downloaded: 0 } });
    if (pathname === "/android/discovery") return route.fulfill({ json: { items: [], total: 0 } });
    if (pathname.includes("/metadata/")) return route.fulfill({ status: 404, body: "404 page not found" });
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });

  await page.goto(android);
  await page.locator(".book-card").first().tap();
  const inspector = page.locator(".inspector.drawer-open");
  await inspector.getByRole("button", { name: /^(Начать|Продолжить) чтение$/ }).waitFor();
  assert.equal(await inspector.getByRole("button", { name: "История метаданных", exact: true }).count(), 0);
  assert.equal(await inspector.getByRole("button", { name: "Найти обложку и описание", exact: true }).count(), 0);
  assert.equal(await inspector.getByRole("button", { name: "Изменить сведения", exact: true }).count(), 0);
  await inspector.getByRole("button", { name: "Действия с книгой", exact: true }).tap();
  await page.getByRole("menuitem", { name: "Добавить заметку", exact: true }).waitFor();
  assert.equal(await page.locator("#toasts .error").count(), 0);

  await page.goto(android + "/?view=sources#sources");
  await page.getByRole("heading", { name: "Всё начинается с источника", exact: true }).waitFor();
  await page.getByRole("button", { name: "Открыть каталог", exact: true }).first().waitFor();
  assert.equal(await page.getByRole("button", { name: "Обновить всё", exact: true }).count(), 0);
  assert.equal(await page.getByRole("button", { name: "Действия с источником", exact: true }).count(), 0);
});

test("browser-android-local-inspector Карточка скачанной книги остаётся доступной без сервера", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  await page.getByRole("button", { name: "Попробовать демоколлекцию" }).tap();
  await findBook(page, fixture);
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const { items } = await page.request.get(backend + "/api/v1/books").then((r) => r.json());
  const saved = items.find((book) => book.metadata.title === fixture);
  const remote = items.find((book) => book.id !== saved.id);
  assert.ok(saved && remote);
  const local = { ...saved, downloaded: true };
  const noteGate = Promise.withResolvers(), noteDelivered = Promise.withResolvers();
  const notesURL = `/api/v1/books/${saved.id}/annotations`;
  const localNote = { id: "8".repeat(32), book_id: saved.id, title: "Закладка сохранена на устройстве" };
  const serverNote = { id: "7".repeat(32), book_id: saved.id, title: "Актуальная закладка сервера" };
  const metadataURL = `/api/v1/books/${saved.id}`;
  const localReads = [];
  let online = true, authMode = "token", holdNotes = false, exposeServerNote = false;
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search, searchParams } = new URL(route.request().url());
    if (pathname === "/android/status")
      return route.fulfill({ json: { online, connected: true, downloaded: authMode === "token" ? 1 : 0, auth_mode: authMode } });
    if (pathname === "/android/update") return route.fulfill({ status: 204 });
    if (pathname === "/android/discovery") return route.fulfill({ json: { items: [], total: 0 } });
    if (pathname === "/api/v1/books") {
      const books = authMode !== "token" ? [] : online ? [remote, saved] : [local];
      return route.fulfill({ json: { items: books, total: books.length } });
    }
    if (pathname === `/api/v1/books/${remote.id}` && searchParams.get("device") === "true")
      return route.fulfill({ status: 404, json: { code: "book_not_local" } });
    if (pathname === metadataURL && searchParams.get("device") === "true") {
      localReads.push(route.request().method());
      return authMode === "token" ? route.fulfill({ json: local }) : route.fulfill({ status: 404, json: { code: "book_not_local" } });
    }
    if (pathname === "/api/v1/annotations" && searchParams.get("notes_scope") === "device") {
      assert.equal(searchParams.get("book_id"), saved.id);
      return route.fulfill({ json: { items: authMode === "token" ? [localNote] : [] } });
    }
    if (pathname === notesURL && route.request().method() === "GET") {
      if (holdNotes && online) {
        await noteGate.promise;
        await route.fulfill({ json: { items: [{ id: "9".repeat(32), title: "Заметка прежнего подключения" }] } }).catch(() => {});
        noteDelivered.resolve();
        return;
      }
      if (online && exposeServerNote) return route.fulfill({ json: { items: [localNote, serverNote] } });
      return route.fulfill(online ? { status: 504, json: { error: "Сервер не успел ответить", code: "server_timeout" } }
        : { json: { items: [] } });
    }
    if (pathname === metadataURL + "/open") {
      assert.equal(searchParams.get("device"), "true");
      localReads.push(route.request().method());
    }
    const headers = { ...route.request().headers() };
    if (headers.origin === android) headers.origin = backend;
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search, headers }) });
  });

  const statusChanged = () => page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  const inspector = page.locator(".inspector.drawer-open");
  const card = (book) => page.locator(`.book-card[data-book="${book.id}"]`);
  const title = (book) => inspector.getByRole("heading", { name: book.metadata.title, exact: true });
  try {
    await page.goto(android);
    const timeout = page.waitForResponse((response) => response.url() === android + notesURL && response.status() === 504);
    await card(saved).tap();
    await title(saved).waitFor();
    await timeout;
    online = false;
    await statusChanged();
    await card(remote).waitFor({ state: "hidden" });
    assert.equal(await title(saved).isVisible(), true);
    const savedBookmark = inspector.getByRole("button", { name: localNote.title, exact: true });
    await savedBookmark.waitFor();
    const reconnectTimeout = page.waitForResponse((response) => response.url() === android + notesURL && response.status() === 504);
    online = true;
    await statusChanged();
    await reconnectTimeout;
    await card(remote).waitFor();
    assert.equal(await savedBookmark.isVisible(), true);
    online = false;
    await statusChanged();
    await card(remote).waitFor({ state: "hidden" });
    await savedBookmark.waitFor();
    online = true;
    exposeServerNote = true;
    await statusChanged();
    await inspector.getByRole("button", { name: serverNote.title, exact: true }).waitFor();
    assert.equal(await savedBookmark.isVisible(), true);
    await inspector.getByRole("button", { name: /^(Начать|Продолжить) чтение$/ }).tap();
    await readText(page);
    assert.equal(localReads.filter((method) => method === "POST").length, 1);

    await page.getByRole("navigation", { name: "Основные разделы" })
      .getByRole("button", { name: "Библиотека", exact: true }).tap();
    online = true;
    await statusChanged();
    await card(remote).tap();
    await title(remote).waitFor();
    online = false;
    await statusChanged();
    await inspector.waitFor({ state: "hidden" });

    online = true;
    holdNotes = true;
    await statusChanged();
    await card(remote).waitFor();
    const pending = page.waitForRequest((request) => request.url() === android + notesURL);
    await card(saved).tap();
    await title(saved).waitFor();
    await pending;
    authMode = "guest";
    await statusChanged();
    await inspector.waitFor({ state: "hidden" });
    noteGate.resolve();
    await noteDelivered.promise;
    await page.evaluate(() => new Promise(requestAnimationFrame));
    await card(saved).waitFor({ state: "hidden" });
    assert.equal(await page.getByText("Заметка прежнего подключения", { exact: true }).count(), 0);
  } finally {
    noteGate.resolve();
  }
});

test("browser-android-diagnostics-kazakh Локальный сбой и конфликт синхронизации на казахском", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { locale: "kk-KZ", viewport: { width: 360, height: 720 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  const id = "ab".repeat(16);
  const title = "Исходное название книги";
  let drafts = 0, resolutions = 0;
  await page.route("https://github.com/mak-alex/foliowake/issues/new?**", (route) => {
    drafts++;
    return route.abort();
  });
  await page.route(android + "/**", async (route) => {
    const { pathname, search } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { online: true, connected: true, conflicts: 1 } });
    if (pathname === "/android/update") return route.fulfill({ status: 204 });
    if (pathname === "/diagnostics/crashes") {
      assert.equal(route.request().method(), "GET");
      return route.fulfill({ json: { version: "0.3.5", os_version: "Android 16 (API 36)", events: [{
        reason: "renderer_gone", timestamp_ms: Date.now() - 1000, activity: "narration_pause", detail: "killed",
        frames: ["libreshelf/reader.Open", "/private/test.epub"], foreground: true, raw: "token=synthetic",
      }] } });
    }
    if (pathname === "/android/conflicts") return route.fulfill({
      json: { items: [{ id, title, format: "pdf", local: { page: 4, fraction: 0.2 }, server: { page: 7, fraction: 0.35 } }] },
    });
    if (pathname === "/android/conflicts/" + id) {
      assert.equal(route.request().method(), "POST");
      assert.deepEqual(route.request().postDataJSON(), { keep: "local" });
      resolutions++;
      return route.fulfill({ status: 500, json: { code: "storage", error: "Не удалось сохранить выбор" } });
    }
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });
  await page.goto(android + "/#library");
  const notice = page.getByRole("alert").filter({ hasText: "Foliowake соңғы ақау туралы деректерді сақтады" });
  await notice.getByRole("button", { name: "Қарау", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Ақау туралы хабарлау", exact: true });
  const preview = await dialog.getByRole("textbox", { name: "Ақауды диагностикалау деректері", exact: true }).inputValue();
  assert.match(preview, /Android WebView процесі аяқталды/);
  assert.match(preview, /Соңғы әрекет: Дыбыстау кідіртілді/);
  assert.match(preview, /WebView: killed/);
  assert.match(preview, /libreshelf\/reader.Open/);
  assert.doesNotMatch(preview, /private|token=/);
  const draft = new URL(await dialog.getByRole("link", { name: "GitHub-та нобайды ашу", exact: true }).getAttribute("href"));
  assert.equal(draft.searchParams.get("template"), "bug.yml");
  assert.equal(draft.searchParams.get("result"), "Процесс Android WebView завершился");
  assert.match(draft.searchParams.get("attachments"), /Последнее действие: Пауза озвучки/);
  assert.doesNotMatch(draft.href, /private|synthetic/);
  await dialog.getByRole("button", { name: "Жабу", exact: true }).last().click();
  assert.equal(drafts, 0);

  await page.getByRole("button", { name: "Құрылғылардағы өзгерістер әртүрлі", exact: true }).click();
  const conflict = page.getByRole("dialog", { name: "Екі құрылғыдағы өзгерістер", exact: true });
  await conflict.getByText(title, { exact: true }).waitFor();
  await conflict.getByText("Бет 4 · 20%", { exact: true }).waitFor();
  await conflict.getByText("Бет 7 · 35%", { exact: true }).waitFor();
  await conflict.getByRole("button", { name: "Құрылғыдағы нұсқаны сақтау", exact: true }).click();
  await page.getByRole("alert").getByText("Таңдалған нұсқаны сақтау мүмкін болмады", { exact: true }).waitFor();
  assert.equal(await conflict.isVisible(), true);
  assert.equal(resolutions, 1);
  assert.equal(drafts, 0);
});

test("browser-crash-report Диагностика видна до перехода к черновику Issue", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 390, height: 744 } });
  await drawerToggle(page).click();
  assert.equal(await page.getByRole("button", { name: "Сообщить о сбое", exact: true }).count(), 0);
  await page.addInitScript(() => {
    window.mygo = {
      call: async (method) => {
        if (method !== "DesktopCrash.History") throw new Error(method);
        return {
          platform: "desktop", os: "linux", arch: "amd64", version: "0.3.2",
          events: [{ reason: "go_fatal", timestamp_ms: Date.now() - 1000,
            frames: ["libreshelf/reader.Open", "/home/test/Secret.epub"] }],
        };
      },
    };
  });
  let drafts = 0;
  await page.route("https://github.com/mak-alex/foliowake/issues/new?**", (route) => {
    drafts++;
    return route.fulfill({ body: "GitHub draft" });
  });
  await page.reload();
  const notice = page.getByRole("alert").filter({ hasText: "Foliowake сохранил сведения о недавнем сбое" });
  await notice.getByRole("button", { name: "Посмотреть", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Сообщить о сбое" });
  const diagnostics = await dialog.getByRole("textbox", { name: "Диагностические данные" }).inputValue();
  assert.match(diagnostics, /Linux · amd64/);
  assert.match(diagnostics, /libreshelf\/reader.Open/);
  assert.doesNotMatch(diagnostics, /Secret/);
  assert.equal(drafts, 0);
  await dialog.getByRole("link", { name: "Открыть черновик на GitHub" }).click();
  await page.waitForURL("https://github.com/mak-alex/foliowake/issues/new?**");
  const result = new URL(page.url());
  assert.equal(result.searchParams.get("template"), "bug.yml");
  assert.match(result.searchParams.get("attachments"), /libreshelf\/reader.Open/);
  assert.equal(drafts, 1);
});

test("browser-android-study-notes Черновик редактируется без сети, конфликт показывает обе версии", { timeout: 35000 }, async (t) => {
  const { page } = await openLibrary(t, { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const backend = new URL(page.url()).origin;
  const android = "http://reader.test.mygo.localhost";
  const shelf = { id: "a".repeat(32), name: "Семинар" };
  const root = `/api/v1/collections/${shelf.id}/study-notes`;
  let online = false, draft, edits = 0;
  await page.route(android + "/**", async (route) => {
    const { pathname, search } = new URL(route.request().url());
    if (pathname === "/android/status") return route.fulfill({ json: { online, connected: true, study_notes: true } });
    if (pathname === "/android/update") return route.fulfill({ status: 204 });
    if (pathname === "/api/v1/collections") return route.fulfill({ json: { items: [shelf] } });
    if (pathname === root && route.request().method() === "GET")
      return route.fulfill({ json: { items: draft ? [draft] : [], cached: !online } });
    if (pathname === root && route.request().method() === "POST") {
      const input = route.request().postDataJSON();
      draft = { id: "c".repeat(32), title: input.title, body: input.body, revision: 0, sync_pending: true, draft_version: "first" };
      return route.fulfill({ json: draft });
    }
    if (draft && pathname === root + "/" + draft.id) {
      if (route.request().method() === "PATCH") {
        const input = route.request().postDataJSON();
        assert.equal(input.draft_version, draft.draft_version);
        if (online) {
          assert.equal(input.resolve, "merge");
          assert.equal(input.revision, 2);
          assert.match(input.body, /Локальная правка[\s\S]+Правка с другого устройства/);
          draft = { id: draft.id, title: input.title, body: input.body, revision: 3 };
        } else {
          assert.equal(input.revision, 0);
          draft = { ...draft, body: input.body, draft_version: "second" };
        }
        edits++;
      }
      return route.fulfill({ json: draft });
    }
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search }) });
  });
  const openNotes = async () => {
    await page.getByRole("button", { name: "Действия с коллекцией", exact: true }).tap();
    await page.getByRole("menuitem", { name: "Учебные конспекты" }).tap();
  };
  const list = page.getByRole("dialog", { name: "Учебные конспекты" });
  await page.goto(android + "/#collections");
  await openNotes();
  await list.getByRole("button", { name: "Новый конспект" }).tap();
  const create = page.getByRole("dialog", { name: "Новый конспект" });
  await create.getByRole("textbox", { name: "Заголовок" }).fill("Офлайн конспект");
  await create.getByRole("textbox", { name: "Текст", exact: true }).fill("Исходный текст");
  await create.getByRole("button", { name: "Сохранить" }).tap();
  await list.getByRole("button", { name: /Офлайн конспект.*Ждёт отправки/ }).tap();
  const editor = page.getByRole("dialog", { name: "Изменить конспект" });
  const body = editor.getByRole("textbox", { name: "Текст", exact: true });
  await body.fill("Локальная правка");
  await editor.getByRole("button", { name: "Сохранить" }).tap();
  await list.getByRole("button", { name: /Офлайн конспект.*Ждёт отправки/ }).waitFor();
  assert.equal(edits, 1);

  await page.reload();
  await openNotes();
  await list.getByRole("button", { name: /Офлайн конспект.*Ждёт отправки/ }).tap();
  assert.equal(await body.inputValue(), "Локальная правка");
  online = true;
  draft = { ...draft, revision: 1, sync_conflict: "study_note_conflict",
    server_note: { title: draft.title, body: "Правка с другого устройства", revision: 2 } };
  await page.reload();
  await openNotes();
  await list.getByRole("button", { name: /Офлайн конспект.*Нужна сверка/ }).tap();
  await editor.getByText("Правка с другого устройства", { exact: true }).waitFor();
  assert.match(await body.inputValue(), /Локальная правка[\s\S]+Правка с другого устройства/);
  await editor.getByRole("checkbox", { name: "Подтверждаю объединение текста и цитат" }).check();
  await editor.getByRole("button", { name: "Сохранить" }).tap();
  await list.getByRole("button", { name: "Офлайн конспект", exact: true }).waitFor();
  assert.equal(edits, 2);
});

test("browser-android-reading-conflicts Различает главы EPUB при одинаковой странице экрана", { timeout: 30000 }, async (t) => {
  const { page } = await openLibrary(t);
  const backend = new URL(page.url()).origin, android = "http://reader.test.mygo.localhost";
  await page.route(`${android}/**`, async (route) => {
    const { pathname, search } = new URL(route.request().url());
    if (pathname === "/android/status") {
      return route.fulfill({ json: { online: true, connected: true, conflicts: 2 } });
    }
    if (pathname === "/android/conflicts") {
      return route.fulfill({ json: { items: [
        { id: "a".repeat(32), title: "Проверочный EPUB", format: "epub",
          local: { chapter: 0, page: 1, fraction: 0 }, server: { chapter: 2, page: 1, fraction: 2 / 3 } },
        { id: "b".repeat(32), title: "Проверочный PDF", format: "pdf",
          local: { chapter: 3, page: 4, fraction: 0.4 }, server: { chapter: 8, page: 9, fraction: 0.9 } },
      ] } });
    }
    const headers = route.request().headers();
    delete headers.origin;
    return route.fulfill({ response: await route.fetch({ url: backend + pathname + search, headers }) });
  });
  await page.goto(android + "/#settings");
  await page.locator('[data-action="settings-group"][data-group="server"]').click();
  await page.getByRole("button", { name: /Сравнить изменения/ }).click();
  const dialog = page.getByRole("dialog", { name: "Изменения на двух устройствах" });
  const epub = dialog.locator("article").filter({ hasText: "Проверочный EPUB" });
  await epub.getByText("Глава 1 · 0%", { exact: true }).waitFor();
  await epub.getByText("Глава 3 · 67%", { exact: true }).waitFor();
  const pdf = dialog.locator("article").filter({ hasText: "Проверочный PDF" });
  await pdf.getByText("Страница 4 · 40%", { exact: true }).waitFor();
  await pdf.getByText("Страница 9 · 90%", { exact: true }).waitFor();
});


test("browser-settings-validation-languages Settings server rejects invalid drafts in the interface language", { timeout: 35000 }, async(t) => {
  const {page} = await openLibrary(t);
  const origin = new URL(page.url()).origin;
  const settingsURL = origin + "/api/v1/settings";
  const headers = { "X-LibreShelf-Client": "test" };
  const settings = await page.request.get(settingsURL).then(r => r.json());
  for (const [language, expected] of [["ru", "укажите одно русское слово и тот же вариант с ударением или буквой ё; размер шрифта: 12–48"], ["en", "Enter a single Russian word and the same word with stress or the letter ё; Font size: 12–48"], ["kk", "Бір орыс сөзін және сол сөздің екпін қойылған немесе ё әрпі бар нұсқасын көрсетіңіз; Қаріп өлшемі: 12–48"]]) {
    settings.appearance.language = language;
    const saved = await page.request.put(settingsURL, { headers, data: settings });
    assert.ok(saved.ok(), await saved.text());
    await page.goto(origin + "/#settings");
    await page.reload();
    await page.waitForFunction(code => document.documentElement.lang === code, language);
    await page.locator('[data-action="settings-group"][data-group="advanced"]').click();
    const editor = page.locator("#settings-json");
    const proposed = JSON.parse(await editor.inputValue());
    proposed.reader.font_size = 100;
    proposed.reader.pronunciations = [{ word: "invalid", spoken: "different" }];
    const draft = JSON.stringify(proposed, null, 2);
    await editor.fill(draft);
    await page.locator('[data-action="settings-save"]').click();
    await page.locator("#settings-error").getByText(expected, {exact: true}).waitFor();
    assert.equal(JSON.parse(await editor.inputValue()).reader.font_size, 100);
    assert.deepEqual(JSON.parse(await editor.inputValue()).reader.pronunciations, proposed.reader.pronunciations);
    assert.equal((await page.request.get(settingsURL).then(r => r.json())).reader.font_size, settings.reader.font_size);
  }
});
