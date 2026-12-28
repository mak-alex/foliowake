import { test } from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { JSDOM } from "jsdom";
import { defaultConfig } from "../static/core.js";

// DOM-проверка выполняет пользовательские события и сверяет реальные контракты запросов.
test("каталог, фильтры, чтение, настройки, заметки и источники используют HTTP API", async () => {
  const html = await readFile(
    new URL("../static/index.html", import.meta.url),
    "utf8",
  );
  const dom = new JSDOM(html, {
    url: "http://127.0.0.1:7410/",
    runScripts: "outside-only",
    pretendToBeVisual: true,
  });
  const w = dom.window;
  Object.defineProperty(w.navigator, "languages", { value: ["ru-RU"] });
  w.structuredClone = structuredClone;
  w.fetch = null;
  w.Headers = Headers;
  w.Response = Response;
  w.URL.createObjectURL = URL.createObjectURL;
  w.URL.revokeObjectURL = URL.revokeObjectURL;
  w.CSS = {
    escape: (s) => String(s).replace(/[^a-zA-Z0-9_-]/g, (c) => "\\" + c),
  };
  w.HTMLElement.prototype.scrollIntoView = function () {};
  const errors = [];
  w.console.warn = () => {};
  w.console.error = (...a) => errors.push(a.join(" "));
  const calls = [];
  const releaseTimers = new Map();
  const windowSetTimeout = w.setTimeout.bind(w);
  w.setTimeout = (fn, delay, ...args) => {
    if ([400, 5000, 60000, 3600000, 86400000].includes(delay)) {
      releaseTimers.set(delay, async () => {
        releaseTimers.delete(delay);
        await fn(...args);
      });
      return -1;
    }
    return windowSetTimeout(fn, delay, ...args);
  };
  let desktopUpdates = false, releaseOffline = false, networkOnline = true, latestRelease = "0.3.5";
  let opdsEnabled = false;
  let desktopPackageSize = 2 * 1024 * 1024;
  Object.defineProperty(w.navigator, "onLine", { get: () => networkOnline });
  const config = defaultConfig();
  config.library.view = "grid";
  const book = {
    id: "one",
    source_id: "local",
    format: "fb2",
    size: 10240,
    metadata: {
      title: "Перевал <ветров>",
      authors: ["Алекс Тестов"],
      language: "ru",
      genres: ["sf_fantasy"],
      description: "Тестовая аннотация.",
    },
    location: { path: "/books/one.fb2" },
    availability: "present",
    metadata_state: "basic",
    state: {
      status: "unread",
      favorite: false,
      position: {
        content_id: "sha",
        chapter: 1,
        block: 3,
        offset: 8,
        fraction: 0.4,
      },
    },
    added_at: "2026-12-10T00:00:00Z",
  };
  let coverFetches = 0,
    coverResponseState = "fallback";
  let releaseFacets;
  const facetsReady = new Promise((resolve) => {
    releaseFacets = resolve;
  });
  let notes = [],
    requireAuth = false;
  let jobs = [], heldSearch = null, catalogTimeouts = 1;
  const firstCatalogPage = Promise.withResolvers();
  const token = "test-token-for-session-only-12345";
  const candidate = {
    id: "edition",
    provider: "openlibrary",
    source_url: "https://openlibrary.org/books/edition",
    metadata: {
      title: "Другое название",
      description: "Проверенное описание",
      year: "1999",
    },
    cover_url: "https://covers.openlibrary.org/test.jpg",
    confidence: 0.89,
    exact_isbn: true,
    reasons: ["ISBN совпал"],
  };
  w.fetch = async (path, opts = {}) => {
    const u = new URL(path, w.location.origin),
      route = u.pathname.replace("/api/v1", ""),
      method = opts.method || "GET";
    const body = opts.body ? JSON.parse(opts.body) : null;
    calls.push({
      route,
      method,
      query: u.searchParams,
      headers: opts.headers,
      body,
    });
    if (requireAuth && opts.headers?.Authorization !== "Bearer " + token)
      return new Response(
        JSON.stringify({ error: "authentication required" }),
        { status: 401, headers: { "Content-Type": "application/json" } },
      );
    if (route === "/books/one/cover") {
      coverFetches++;
      return new Response(
        '<svg xmlns="http://www.w3.org/2000/svg" width="200" height="300"></svg>',
        {
          status: 200,
          headers: {
            "Content-Type": "image/svg+xml",
            "X-LibreShelf-Cover-State": coverResponseState,
          },
        },
      );
    }
    if (route === "/books/not-found") return new Response("404 page not found\n", { status: 404 });
    let value;
    const headers = { "Content-Type": "application/json" };
    if (route === "/health") value = { ok: true };
    else if (route === "/settings") {
      if (method === "PUT") Object.assign(config, body);
      headers["X-LibreShelf-Release-Check"] = "0.3.4";
      headers["X-LibreShelf-OPDS-Publication"] = "1";
      if (desktopUpdates) headers["X-LibreShelf-Release-Automatic"] = "1";
      value = config;
    } else if (route === "/opds-publication") {
      if (method === "PUT") {
        assert.deepEqual(body, { selected: ["local"] });
        opdsEnabled = true;
      }
      if (method === "DELETE") opdsEnabled = false;
      value = {
        enabled: opdsEnabled, path: "/opds", path_v2: "/opds/v2", username: "foliowake",
        sources: [{ id: "local", name: "Мои книги" }], selected: opdsEnabled ? ["local"] : [],
        ...(method === "PUT" ? { password: "synthetic-opds-only-password" } : {}),
      };
    } else if (route === "/updates/check") {
      if (releaseOffline) throw new TypeError("offline");
      value = {
        current: "0.3.4", latest: latestRelease, newer: true, notes: "Улучшения читалки",
        release_url: "https://github.com/mak-alex/foliowake/releases/tag/v" + latestRelease,
      };
      if (desktopUpdates) value.package_size = desktopPackageSize;
    } else if (route === "/settings/schema")
      value = {
        groups: [
          {
            id: "appearance",
            title: "Внешний вид",
            fields: [
              {
                path: "appearance.language",
                label: "Язык интерфейса",
                type: "select",
                options: ["ru", "en"],
              },
              {
                path: "appearance.theme",
                label: "Тема",
                type: "select",
                options: ["graphite", "light", "sepia", "gruvbox"],
              },
            ],
          },
          {
            id: "reader",
            fields: [
              {
                path: "reader.font_size",
                label: "Размер шрифта",
                type: "number",
                min: 12,
                max: 48,
              },
            ],
          },
        ],
      };
    else if (route === "/facets") {
      await facetsReady;
      value = {
        total: 1,
        languages: [
          { value: "ru", label: "Русский", count: 1 },
          { value: "en", label: "English", count: 0 },
        ],
        formats: [{ value: "fb2", label: "FB2", count: 1 }],
        genres: [{ value: "sf_fantasy", label: "Фэнтези", count: 1 }],
        sources: [],
      };
    } else if (route === "/stats")
      value = {
        books: 1,
        reading: 0,
        finished: 0,
        favorites: 0,
        notes: notes.length,
        collections: 0,
        sources: 1,
        missing: 0,
        deleted: 0,
      };
    else if (route === "/sources")
      value = {
        items: [
          {
            id: "local",
            kind: "files",
            name: "Мои книги",
            path: "/books",
            enabled: true,
            recursive: true,
          },
        ],
      };
    else if (route === "/collections")
      value = method === "GET" ? { items: [] } : { id: "shelf", ...body };
    else if (route === "/jobs") value = { items: jobs };
    else if (route === "/books") {
      if (catalogTimeouts > 0) {
        catalogTimeouts--;
        return Response.json({ error: "Сервер не успел обработать запрос", code: "server_timeout" }, { status: 504 });
      }
      await firstCatalogPage.promise;
      if (heldSearch?.query === u.searchParams.get("q") && !heldSearch.signal) {
        heldSearch.signal = opts.signal;
        await heldSearch.wait;
        if (opts.signal.aborted) throw new w.DOMException("Запрос отменён", "AbortError");
      }
      value = { items: [book], total: 1, limit: 60, offset: 0 };
    } else if (route === "/books/one") value = book;
    else if (route === "/books/one/metadata/candidates")
      value = { items: [candidate] };
    else if (route === "/books/one/metadata/apply") {
      for (const key of body.fields)
        if (key !== "cover") book.metadata[key] = candidate.metadata[key];
      book.metadata_source = candidate.source_url;
      value = book;
    } else if (route === "/books/one/metadata") {
      Object.assign(book.metadata, body);
      value = book;
    } else if (route === "/annotations/note0" && method === "PATCH") {
      Object.assign(notes[0], body);
      value = notes[0];
    } else if (route === "/books/one/state") {
      book.state = { ...book.state, ...body };
      value = book;
    } else if (route === "/books/one/open")
      value = {
        id: "session",
        content_id: "sha",
        book_id: "one",
        metadata: book.metadata,
        format: "fb2",
        capabilities: { text: true, toc: true, images: true },
        chapter_count: 2,
        toc: [
          { title: "Первая", chapter: 0, level: 0 },
          { title: "Вторая", chapter: 1, level: 0 },
        ],
        position: book.state.position,
      };
    else if (route.startsWith("/reader/session/chapters/"))
      value = {
        id: "chapter",
        title: "Вторая",
        html: '<h1>Вторая</h1><p id="b0">Спокойное чтение.</p>',
        blocks: [{ id: "b0", kind: "paragraph", text: "Спокойное чтение." }],
      };
    else if (route === "/books/one/annotations") {
      if (method === "POST") {
        const a = {
          id: "note" + notes.length,
          book_id: "one",
          book_title: book.metadata.title,
          ...body,
        };
        notes.push(a);
        value = a;
      } else value = { items: notes };
    } else if (route === "/annotations") value = { items: notes };
    else if (route.startsWith("/reader/")) value = { ok: true };
    else throw new Error("Unexpected API route " + method + " " + route);
    return new Response(JSON.stringify(value), {
      status: 200,
      headers,
    });
  };
  const source =
    (
      await Promise.all(
        ["core.js", "icons.js", "advanced-filter.js", "startup.js", "app.js"].map((x) =>
          readFile(new URL("../static/" + x, import.meta.url), "utf8"),
        ),
      )
    )
      .map((s) =>
        s
          .replace(/^import[\s\S]*?from\s+['"][^'"]+['"];?\s*/gm, "")
          .replace(/^export /gm, ""),
      )
      .join("\n") + "\nconst esc=escapeHTML;";
  w.eval(
    source +
      "\nwindow.__test={S,api,fire,toast,navigate,action,loadBooks,loadJobs,sanitizedChapter,openBook,saveReaderPosition,findMetadata,editMetadata,applyHighlights,refreshVisibleCovers,refreshEvictedCovers,render,mobileServerState,notifyDesktopInstall,jobHTML};",
  );
  const until = async (fn) => {
    for (let i = 0; i < 100; i++) {
      if (fn()) return;
      await new Promise((r) => setTimeout(r, 5));
    }
    assert.ok(fn(), "состояние интерфейса не наступило");
  };
  const click = (el) => {
    assert.ok(el, "элемент существует");
    el.dispatchEvent(new w.MouseEvent("click", { bubbles: true }));
  };
  try {
    const bookRequests = () => calls.filter((call) => call.route === "/books").length;
    await until(() => bookRequests() === 2);
    assert.equal(w.document.querySelector(".result-count").textContent, "Загружаем…");
    assert.equal(calls.find((call) => call.route === "/books").headers["X-LibreShelf-Activity"], "catalog");
    firstCatalogPage.resolve();
    await until(() => w.document.querySelector(".book-card"));
    const releaseRequests = () => calls.filter(({ route }) => route === "/updates/check").length;
    assert.equal(releaseRequests(), 0);
    assert.equal(releaseTimers.has(5000), false, "ручная проверка обычного веба не запускает фоновую");
    desktopUpdates = true;
    await w.__test.api("/settings");
    networkOnline = false;
    await releaseTimers.get(5000)();
    assert.equal(releaseRequests(), 0, "офлайн фоновая проверка ждёт сеть");
    assert.ok(w.document.querySelector(".book-card"));
    networkOnline = true;
    releaseOffline = true;
    await releaseTimers.get(60000)();
    assert.equal(releaseRequests(), 1);
    assert.equal(w.__test.S.offline, false, "сбой проверки не меняет статус библиотеки");
    assert.equal(w.document.querySelector("#release-status"), null);
    releaseOffline = false;
    await releaseTimers.get(3600000)();
    assert.ok(releaseTimers.has(86400000));
    assert.equal(releaseRequests(), 2);
    const notice = [...w.document.querySelectorAll("#toasts .toast")].find((el) => /Доступно обновление · 0\.3\.5/.test(el.textContent));
    assert.ok(notice);
    assert.equal(w.document.querySelector("#release-status"), null, "диалог не открывается автоматически");
    let preparation = { phase: "unavailable" }, outcome, revealError;
    const desktopCalls = [];
    w.mygo = { call: async (method, ...args) => {
      desktopCalls.push([method, args]);
      if (method === "DesktopUpdate.Outcome") return outcome;
      if (method === "DesktopUpdate.Reveal" && revealError) throw new Error(revealError);
      if (method === "DesktopUpdate.Prepare") preparation = {
        phase: "downloading", downloaded: 1024, total: 2048, version: args[0],
      };
      if (method === "DesktopUpdate.Install") preparation = { phase: "installing", version: "0.3.5" };
      return preparation;
    }};
    click(notice.querySelector(".btn"));
    assert.match(w.document.querySelector("#release-details").textContent, /Улучшения читалки/);
    assert.match(w.document.querySelector("#release-details").textContent, /Размер пакета 2\.0 MB/);
    assert.equal(w.document.querySelector("#release-installed").textContent, "0.3.4");
    assert.equal(releaseRequests(), 2, "описание использует результат фоновой проверки");
    const preparedSection = () => w.document.querySelector("[data-prepare-release]");
    const prepare = () => preparedSection().querySelector('button[data-prepare="Prepare"]:not([hidden])');
    await until(() => /штатным способом/.test(preparedSection().textContent));
    assert.equal(prepare(), null);
    assert.deepEqual(desktopCalls, [["DesktopUpdate.Status", []]]);
    click(w.document.querySelector('.modal-footer [data-action="modal-close"]'));
    preparation = { phase: "idle" };
    await w.__test.action("release-check", w.document.body);
    await until(prepare);
    click(prepare());
    const downloadProgress = () => preparedSection().querySelector("progress:not([hidden])");
    await until(downloadProgress);
    assert.equal(downloadProgress().value, 1024);
    assert.equal(downloadProgress().max, 2048);
    const originalLanguage = w.__test.S.config.appearance.language;
    w.__test.S.config.appearance.language = "kk";
    for (const [phase, message] of [
      ["checking", "Шығарылым тексеріліп жатыр…"],
      ["downloading", "Пакет жүктеліп жатыр…"],
      ["verifying", "Тұтастығы мен шығу тегі тексеріліп жатыр…"],
      ["unpacking", "Тексерілген пакет ашылып жатыр…"],
    ]) {
      const status = preparedSection().querySelector('[role="status"]');
      const previousStatus = status.textContent;
      preparation = { ...preparation, phase };
      await releaseTimers.get(400)();
      await until(() => status.textContent !== previousStatus);
      assert.equal(status.textContent, message);
    }
    preparation = { phase: "error", error: "GitHub CLI не подтвердил происхождение архива. <unsafe>", error_code: "verifying", version: "0.3.5" };
    await releaseTimers.get(400)();
    await until(() => /Пакеттің тұтастығы мен шығу тегін растау мүмкін болмады/.test(preparedSection().querySelector('[role="status"]').textContent));
    const diagnostics = () => preparedSection().querySelector("details");
    assert.equal(diagnostics().hidden, false);
    assert.equal(diagnostics().querySelector("p").textContent, preparation.error);
    assert.equal(diagnostics().querySelector("unsafe"), null);
    w.__test.S.config.appearance.language = originalLanguage;
    click(prepare());
    await until(downloadProgress);
    assert.equal(diagnostics().hidden, true);
    preparation = { phase: "ready", version: "0.3.5", can_install: true };
    await releaseTimers.get(400)();
    const revealPackage = () => preparedSection().querySelector('button[data-prepare="Reveal"]:not([hidden])');
    await until(revealPackage);
    w.__test.S.config.appearance.language = "en";
    revealError = "папка исчезла";
    click(revealPackage());
    await until(() => /Could not open the release folder/.test(preparedSection().querySelector('[role="status"]').textContent));
    assert.equal(diagnostics().querySelector("p").textContent, revealError);
    revealError = null;
    w.__test.S.config.appearance.language = originalLanguage;
    click(revealPackage());
    await until(() => diagnostics().hidden);
    assert.equal(desktopCalls.filter(([method]) => method === "DesktopUpdate.Install").length, 0);
    const installPackage = () => preparedSection().querySelector('button[data-prepare="Install"]:not([hidden]):not([disabled])');
    await until(installPackage);
    w.__test.S.settingsDirty = true;
    click(installPackage());
    assert.match(preparedSection().textContent, /Сохраните изменения настроек перед перезапуском/);
    assert.equal(desktopCalls.filter(([method]) => method === "DesktopUpdate.Install").length, 0);
    w.__test.S.settingsDirty = false;
    click(installPackage());
    await until(() => /Закрываем Foliowake для установки/.test(preparedSection().textContent));
    assert.deepEqual(desktopCalls.filter(([method]) => method === "DesktopUpdate.Install"), [["DesktopUpdate.Install", []]]);
    assert.deepEqual(desktopCalls.filter(([method]) => method === "DesktopUpdate.Prepare"), [
      ["DesktopUpdate.Prepare", ["0.3.5"]],
      ["DesktopUpdate.Prepare", ["0.3.5"]],
    ]);
    await releaseTimers.get(86400000)();
    assert.equal(releaseRequests(), 3);
    assert.equal(w.document.querySelector("#toasts .toast"), null, "тот же выпуск повторно не показывается");
    latestRelease = "0.3.6";
    desktopPackageSize = 0;
    const releaseForm = w.document.querySelector("#modal-form");
    releaseForm.dispatchEvent(new w.Event("submit", { bubbles: true, cancelable: true }));
    await until(() => /0\.3\.6/.test(w.document.querySelector("#release-details")?.textContent));
    assert.match(w.document.querySelector("#release-details").textContent, /нет совместимого переносимого пакета/);
    assert.equal(preparedSection(), null);
    assert.equal(releaseRequests(), 4);
    assert.equal(calls.filter(({ route }) => route === "/updates/check").at(-1).query.has("background"), false);
    const closeRelease = () => w.document.querySelector('.modal-footer [data-action="modal-close"]');
    assert.equal(closeRelease().textContent.trim(), "Позже");
    click(closeRelease());
    await w.__test.action("release-check", w.document.body);
    assert.match(w.document.querySelector("#release-details").textContent, /0\.3\.6/);
    assert.equal(releaseRequests(), 4);
    click(closeRelease());
    w.__test.S.config.appearance.language = "en";
    outcome = { version: "0.3.5", error: "профиль остался занят", error_code: "profile_busy" };
    await w.__test.notifyDesktopInstall();
    click(w.document.querySelector("#toasts .toast .btn"));
    assert.match(w.document.querySelector("#modal-form").textContent, /The profile is busy. Close other Foliowake instances./);
    assert.equal(w.document.querySelector("#modal-form details p").textContent, outcome.error);
    click(closeRelease());
    outcome = { version: "0.3.5", error: "старый отчёт" };
    await w.__test.notifyDesktopInstall();
    click(w.document.querySelector("#toasts .toast .btn"));
    assert.match(w.document.querySelector("#modal-form").textContent, /Update error./);
    assert.equal(w.document.querySelector("#modal-form details p").textContent, outcome.error);
    click(closeRelease());
    w.__test.S.config.appearance.language = originalLanguage;
    desktopUpdates = false;
    await w.__test.api("/settings");
    await w.__test.action("release-check", w.document.body);
    w.document.querySelector("#modal-form").dispatchEvent(new w.Event("submit", { bubbles: true, cancelable: true }));
    await until(() => /Улучшения читалки/.test(w.document.querySelector("#release-details")?.textContent));
    assert.doesNotMatch(w.document.querySelector("#release-details").textContent, /Размер пакета|нет совместимого переносимого пакета/);
    assert.equal(preparedSection(), null);
    assert.equal(closeRelease().textContent.trim(), "Закрыть");
    assert.equal(releaseRequests(), 5);
    click(closeRelease());
    delete w.mygo;
    w.__test.mobileServerState.current = {
      browser_url: "http://192.168.1.20:17410",
      secure_url: "https://192.168.1.20:17411",
    };
    await w.__test.action("opds-publication", w.document.body);
    assert.match(w.document.querySelector(".modal-header p").textContent, /Каталог выключен/);
    w.document.querySelector('#modal-form input[name="source"]').checked = true;
    w.document.querySelector("#modal-form").dispatchEvent(new w.Event("submit", { bubbles: true, cancelable: true }));
    await until(() => w.document.querySelector("#opds-publication-password"));
    assert.equal(w.document.querySelector("#opds-publication-address").value, "https://192.168.1.20:17411/opds");
    assert.equal(w.document.querySelector("#opds-publication-password").value, "synthetic-opds-only-password");
    let copiedOPDSAddress = "";
    Object.defineProperty(w.navigator, "clipboard", { configurable: true, value: {
      writeText: async (value) => { copiedOPDSAddress = value; },
    } });
    click(w.document.querySelector('[data-action="mobile-server-copy"][data-target="opds-publication-address"]'));
    await until(() => copiedOPDSAddress === "https://192.168.1.20:17411/opds");
    assert.equal(w.document.querySelector("#opds-publication-address-v2").value, "https://192.168.1.20:17411/opds/v2");
    click(w.document.querySelector('[data-action="mobile-server-copy"][data-target="opds-publication-address-v2"]'));
    await until(() => copiedOPDSAddress === "https://192.168.1.20:17411/opds/v2");
    w.__test.mobileServerState.current.browser_url = "https://library.example.org:17411";
    await w.__test.action("opds-publication", w.document.body);
    assert.equal(w.document.querySelector("#opds-publication-address").value, "https://library.example.org:17411/opds");
    assert.equal(w.document.querySelector("#opds-publication-password"), null, "пароль не возвращается при повторном открытии");
    click(w.document.querySelector('[data-action="opds-publication-revoke"]'));
    await until(() => w.document.querySelector(".modal-header p")?.textContent === "Каталог выключен");
    assert.equal(w.document.querySelector("#opds-publication-password"), null);
    click(w.document.querySelector('[data-action="modal-close"]'));
    w.__test.mobileServerState.current = null;
    delete w.navigator.clipboard;
    w.setTimeout = windowSetTimeout;
    assert.equal(
      w.__test.S.facets.total,
      undefined,
      "Каталог показан до окончания расчёта фасетов",
    );
    releaseFacets();
    await until(() =>
      w.document.querySelector("[data-filter=language][value=ru]"),
    );
    assert.match(
      w.document.querySelector(".book-title").textContent,
      /Перевал <ветров>/,
    );
    assert.equal(w.document.querySelector(".book-title script"), null);
    let beforeTimeout = bookRequests();
    catalogTimeouts = 1;
    await w.__test.loadBooks({ background: true });
    assert.equal(bookRequests(), beforeTimeout + 1);
    assert.ok(w.document.querySelector(".book-card"));
    assert.equal(w.document.querySelector(".result-count").textContent, "1 книга");

    beforeTimeout = bookRequests();
    catalogTimeouts = 2;
    w.__test.S.filter.q = "Другой поиск";
    await w.__test.loadBooks({ reset: true });
    assert.equal(bookRequests(), beforeTimeout + 2);
    assert.equal(w.document.querySelector(".result-count").textContent, "");
    assert.equal(w.document.querySelector(".book-card"), null);
    assert.match(w.document.querySelector(".catalog-scroll").textContent, /Не удалось открыть каталог/);
    w.__test.S.filter.q = "";
    await w.__test.loadBooks({ reset: true });
    const initialRequests = bookRequests();
    const jobLanguage = w.__test.S.config.appearance.language;
    const jobPreview = w.document.createElement("div");
    const localizedJob = {
      id: "locale-proof", kind: "scan", state: "completed", title: "Индексация · Коллекция", title_en: "Indexing · Коллекция", title_kk: "Индекстеу · Коллекция",
      phase: "catalog", phase_ru: "Каталог", phase_en: "Catalog", phase_kk: "Каталог", message: "Каталог сохранён", message_en: "Catalog saved", message_kk: "Каталог сақталды",
    };
    for (const [language, title, phase, message] of [
      ["ru", "Индексация · Коллекция", "Каталог", "Каталог сохранён"],
      ["en", "Indexing · Коллекция", "Catalog", "Catalog saved"],
      ["kk", "Индекстеу · Коллекция", "Каталог", "Каталог сақталды"],
    ]) {
      w.__test.S.config.appearance.language = language;
      jobPreview.innerHTML = w.__test.jobHTML(localizedJob);
      assert.equal(jobPreview.querySelector("h3").textContent, title);
      assert.deepEqual([...jobPreview.querySelectorAll(".job-message")].map(el => el.textContent), [phase, message]);
      jobPreview.innerHTML = w.__test.jobHTML({ id: "old", title: "Имя <источника>", phase: "vendor-phase", message: "Файл.zip", error: "RAW <error>" });
      assert.equal(jobPreview.querySelector("h3").textContent, "Имя <источника>");
      assert.equal(jobPreview.querySelector(".job-message").textContent, "vendor-phase");
      assert.equal(jobPreview.querySelector("span.job-message").textContent, "RAW <error>");
      assert.equal(jobPreview.querySelector("error"), null);
    }
    w.__test.S.config.appearance.language = jobLanguage;
    const enrich = { id: "enrich", kind: "enrich", state: "running", processed: 1 };
    jobs = [enrich];
    await w.__test.loadJobs();
    assert.equal(bookRequests(), initialRequests, "извлечение метаданных не перезапрашивает выдачу по ходу работы");
    assert.ok(w.document.querySelector(".notification-button .dot.busy"));
    const scan = { id: "scan", kind: "scan", state: "running", phase: "catalog", processed: 1 };
    jobs = [enrich, scan];
    await w.__test.loadJobs();
    await until(() => bookRequests() === initialRequests + 1);

    let releaseSearch;
    heldSearch = { query: "Приоритет поиска", wait: new Promise((resolve) => { releaseSearch = resolve; }) };
    w.__test.S.filter.q = heldSearch.query;
    const foreground = w.__test.loadBooks({ reset: true });
    await until(() => heldSearch.signal);
    const pendingRequests = bookRequests();
    jobs = [{ ...enrich, state: "completed" }, scan];
    try {
      await w.__test.loadJobs();
      assert.equal(heldSearch.signal.aborted, false, "завершение задания не отменяет поиск пользователя");
      assert.equal(bookRequests(), pendingRequests, "фоновый запрос ждёт окончания поиска");
    } finally {
      releaseSearch();
    }
    await foreground;
    await until(() => bookRequests() === pendingRequests + 1);
    assert.equal(calls.filter((call) => call.route === "/books").at(-1).headers["X-LibreShelf-Activity"], "background");
    heldSearch = null;
    jobs = [];
    await w.__test.loadJobs();

    const search = w.document.getElementById("catalog-search");
    search.value = "Лем";
    search.dispatchEvent(new w.Event("input", { bubbles: true }));
    await until(() =>
      calls.some((c) => c.route === "/books" && c.query.get("q") === "Лем"),
    );
    assert.equal(
      calls
        .filter((c) => c.route === "/books")
        .at(-1)
        .query.get("limit"),
      "60",
    );
    const lang = w.document.querySelector("[data-filter=language][value=ru]");
    lang.checked = true;
    lang.dispatchEvent(new w.Event("change", { bubbles: true }));
    await until(() =>
      calls.some(
        (c) =>
          c.route === "/books" && c.query.getAll("language").includes("ru"),
      ),
    );
    click(w.document.querySelector(".book-card [data-action=favorite]"));
    await until(() => book.state.favorite === true);
    const mutation = calls.find(
      (c) => c.route === "/books/one/state" && c.body?.favorite === true,
    );
    assert.equal(mutation.headers["X-LibreShelf-Client"], "web");
    click(
      w.document.querySelector("[data-action=navigate][data-view=settings]"),
    );
    await until(() => w.document.querySelector("[data-action=set-theme]"));
    click(
      w.document.querySelector("[data-action=set-theme][data-theme=sepia]"),
    );
    assert.equal(w.document.documentElement.dataset.theme, "sepia");
    w.__test.S.settingsDraft.library.page_size = 24;
    click(w.document.querySelector("[data-action=settings-save]"));
    await until(
      () => config.appearance.theme === "sepia" && !w.__test.S.settingsDirty,
    );
    assert.equal(w.__test.S.filter.limit, 24);
    const previousServerLanguage = w.__test.S.config.appearance.language;
    const serverState = w.__test.mobileServerState;
    const previousServer = { ...serverState };
    const serverCalls = [];
    w.mygo = { call: async (method, ...args) => {
      serverCalls.push([method, args]);
      if (method === "MobileServer.Status") return { running: false, addresses: ["192.168.1.20"] };
      if (method === "MobileServer.Start" && args[1] > 65535) throw new Error("порт должен быть в диапазоне 0–65535");
      if (method === "MobileServer.Start") return { running: true, addresses: ["192.168.1.20"], url: "http://192.168.1.20:17410", token: "synthetic-token", secure_error: "Защищённый вход недоступен: certificate <error>" };
      if (method === "MobileServer.OwnerQR") throw new Error("защищённый адрес недоступен");
      return null;
    }};
    w.__test.S.config.appearance.language = "en";
    const serverSection = w.document.createElement("button");
    serverSection.dataset.group = "server";
    await w.__test.action("settings-group", serverSection);
    for (const language of ["ru", "kk", "en"]) {
      w.__test.S.config.appearance.language = language;
      w.__test.render();
      const folder = language === "en" ? "" : language + "/";
      const site = w.document.querySelector('#settings-page a[href^="https://mak-alex.github.io/folioink/"]');
      assert.match(site.textContent, /FolioInk/);
      assert.equal(site.href, "https://mak-alex.github.io/folioink/" + folder);
      assert.equal(site.target, "", "MyGo сам открывает ссылку в браузере");
      const wiki = w.document.querySelector('#settings-page a[href^="https://github.com/mak-alex/folioink/wiki/"]');
      assert.equal(wiki.href, "https://github.com/mak-alex/folioink/wiki/" + language.toUpperCase() + "-FolioWake");
      assert.equal(wiki.rel, "noopener noreferrer");
    }
    w.document.querySelector("#mobile-server-port").value = "65536";
    await w.__test.action("mobile-server-start", w.document.body);
    assert.equal(w.document.querySelector(".error-box[role=alert]").textContent, "The port must be between 0 and 65535");
    w.__test.S.config.appearance.language = "kk";
    w.__test.render();
    assert.equal(w.document.querySelector(".error-box[role=alert]").textContent, "Порт 0–65535 аралығында болуы керек");
    w.document.querySelector("#mobile-server-port").value = "17410";
    await w.__test.action("mobile-server-start", w.document.body);
    const serverError = w.document.querySelector("#settings-page .error-box");
    assert.equal(serverError.textContent, "Қорғалған кіру қолжетімсіз: certificate <error>");
    assert.equal(serverError.querySelector("error"), null);
    assert.deepEqual(serverCalls.filter(([method]) => method === "MobileServer.Start"), [["MobileServer.Start", ["0.0.0.0", 65536]], ["MobileServer.Start", ["0.0.0.0", 17410]]]);
    await assert.rejects(w.__test.action("owner-secure-qr", w.document.body), /Қорғалған мекенжай қолжетімсіз/);
    Object.assign(serverState, previousServer);
    delete w.mygo;
    w.__test.S.config.appearance.language = previousServerLanguage;
    serverSection.dataset.group = "appearance";
    await w.__test.action("settings-group", serverSection);
    await w.__test.loadBooks();
    assert.equal(
      calls
        .filter((c) => c.route === "/books")
        .at(-1)
        .query.get("limit"),
      "24",
    );
    await w.__test.navigate("sources");
    assert.ok(w.document.querySelector(".source-card"));
    click(w.document.querySelector("[data-action=add-source]"));
    assert.equal(
      w.document.querySelector("[role=dialog]").getAttribute("aria-modal"),
      "true",
    );
    click(w.document.querySelector("[data-action=modal-close]"));
    await w.__test.openBook("one");
    const frame = w.document.querySelector("#book-frame");
    assert.equal(
      frame.getAttribute("sandbox"),
      "allow-same-origin allow-scripts",
    );
    assert.match(frame.srcdoc, /Content-Security-Policy[^>]+script-src 'none'/);
    assert.match(frame.srcdoc, /img\{[^}]*background-color:#fafafa/);
    assert.equal(w.__test.S.reader.position.content_id, "sha");
    assert.equal(w.__test.S.reader.position.chapter, 1);
    assert.equal(w.__test.S.reader.position.block, 3);
    let focused = true;
    let visibility = "visible";
    const originalFocus = w.document.hasFocus;
    w.document.hasFocus = () => focused;
    Object.defineProperty(w.document, "visibilityState", { configurable: true, get: () => visibility });
    const readingHeader = () => calls.filter((call) => call.route === "/jobs").at(-1).headers["X-LibreShelf-Activity"];
    try {
      await w.__test.loadJobs();
      assert.equal(readingHeader(), "reading");
      focused = false;
      await w.__test.loadJobs();
      assert.equal(readingHeader(), undefined);
      focused = true;
      visibility = "hidden";
      await w.__test.loadJobs();
      assert.equal(readingHeader(), undefined);
      visibility = "visible";
      w.dispatchEvent(new w.Event("focus"));
      await until(() => readingHeader() === "reading");
    } finally {
      w.document.hasFocus = originalFocus;
      delete w.document.visibilityState;
    }
    const clean = w.__test.sanitizedChapter(
      '<p onclick="alert(1)">Текст</p><script>alert(1)</script><img src="https://evil.test/a"><a href="javascript:alert(1)">x</a><img src="bookres://sha">',
      "session",
    );
    assert.ok(!clean.includes("onclick"));
    assert.ok(!clean.includes("<script"));
    assert.ok(!clean.includes("evil.test"));
    assert.ok(!clean.includes("javascript:"));
    assert.ok(clean.includes("/api/v1/reader/session/resources/sha"));
    const highlighted = new w.DOMParser().parseFromString(
      '<p data-ls-block="0">А😀 <strong>красивая</strong> книга.</p><p data-ls-block="1">Следующая мысль.</p>',
      "text/html",
    );
    w.__test.applyHighlights(highlighted, {
      chapter: 0,
      session: { content_id: "sha" },
      annotations: [
        {
          kind: "highlight",
          color: "blue",
          position: {
            content_id: "sha",
            chapter: 0,
            block: 0,
            offset: 1,
            quote: "😀 красивая книга.\n\nСледующая",
          },
        },
      ],
    });
    assert.equal(
      [...highlighted.querySelectorAll("mark")]
        .map((x) => x.textContent)
        .join("")
        .replace(/\s/g, ""),
      "😀красиваякнига.Следующая",
    );
    click(w.document.querySelector("[data-action=reader-bookmark]"));
    await until(() => notes.length === 1);
    assert.equal(notes[0].kind, "bookmark");
    assert.equal(notes[0].position.content_id, "sha");
    await w.__test.navigate("notes");
    assert.ok(w.document.querySelector(".annotation"));
    click(w.document.querySelector("[data-action=edit-annotation]"));
    let edit = w.document.getElementById("modal-form");
    edit.elements.namedItem("title").value = "Важное место";
    edit.dispatchEvent(
      new w.Event("submit", { bubbles: true, cancelable: true }),
    );
    await until(
      () =>
        notes[0].title === "Важное место" &&
        !w.document.querySelector("[role=dialog]"),
    );
    await w.__test.editMetadata("one");
    edit = w.document.getElementById("modal-form");
    edit.elements.namedItem("year").value = "1999";
    edit.dispatchEvent(
      new w.Event("submit", { bubbles: true, cancelable: true }),
    );
    await until(
      () =>
        calls.some((c) => c.route === "/books/one/metadata") &&
        !w.document.querySelector("[role=dialog]"),
    );
    assert.equal(
      calls.find((c) => c.route === "/books/one/metadata").body.year,
      "1999",
    );
    await w.__test.findMetadata("one");
    assert.ok(w.document.querySelector("[data-action=metadata-network]"));
    click(w.document.querySelector("[data-action=modal-close]"));
    w.__test.S.config.network.allow_remote_metadata = true;
    await w.__test.findMetadata("one");
    click(w.document.querySelector("[data-action=metadata-candidate]"));
    edit = w.document.getElementById("modal-form");
    assert.equal(
      edit.querySelector("[name=fields][value=title]").checked,
      false,
    );
    edit.dispatchEvent(
      new w.Event("submit", { bubbles: true, cancelable: true }),
    );
    await until(
      () =>
        calls.some((c) => c.route === "/books/one/metadata/apply") &&
        !w.document.querySelector("[role=dialog]"),
    );
    assert.deepEqual(
      calls.find((c) => c.route === "/books/one/metadata/apply").body.fields,
      ["cover", "description"],
    );
    assert.equal(book.metadata.title, "Перевал <ветров>");
    await w.__test.navigate("library");
    w.__test.S.books = [];
    w.__test.S.selected = { ...book, metadata_state: "basic" };
    w.__test.render();
    w.document.querySelector(".inspect-cover").getBoundingClientRect = () => ({
      top: 100,
      left: 900,
      right: 1000,
      bottom: 250,
      width: 100,
      height: 150,
    });
    const beforeInspector = calls.filter(
      (c) => c.route === "/books/one",
    ).length;
    w.__test.S.config.indexing.extract_visible_covers = false;
    await w.__test.refreshVisibleCovers();
    assert.equal(
      calls.filter((c) => c.route === "/books/one").length,
      beforeInspector,
    );
    w.__test.S.config.indexing.extract_visible_covers = true;
    book.updated_at = "2026-12-10T01:00:00Z";
    book.metadata_state = "enriched";
    await w.__test.refreshVisibleCovers();
    assert.equal(
      calls.filter((c) => c.route === "/books/one").length,
      beforeInspector + 1,
    );
    assert.ok(
      w.document
        .querySelector(".inspect-cover")
        .getAttribute("src")
        .includes(encodeURIComponent(book.updated_at)),
    );
    w.Date.now = () => Date.now() + 3000;
    w.__test.S.books = [{ ...book, metadata_state: "basic" }];
    w.__test.S.selected = null;
    w.__test.render();
    w.document.getElementById("catalog-scroll").getBoundingClientRect = () => ({
      top: 50,
      left: 0,
      right: 800,
      bottom: 700,
      width: 800,
      height: 650,
    });
    w.document.querySelector(".book-card").getBoundingClientRect = () => ({
      top: 100,
      left: 20,
      right: 200,
      bottom: 400,
      width: 180,
      height: 300,
    });
    const beforeCover = calls.filter((c) => c.route === "/books").length;
    await w.__test.refreshVisibleCovers();
    assert.equal(
      calls.filter((c) => c.route === "/books").length,
      beforeCover + 1,
    );
    assert.equal(w.__test.S.books[0].metadata_state, "enriched");
    const afterCover = calls.filter((c) => c.route === "/books").length;
    w.Date.now = () => Date.now() + 6000;
    await w.__test.refreshVisibleCovers();
    assert.equal(calls.filter((c) => c.route === "/books").length, afterCover);

    w.__test.S.books[0].cover_source = "embedded";
    w.__test.S.selected = null;
    w.__test.render();
    await until(
      () =>
        coverFetches === 1 &&
        w.document
          .querySelector(".book-card img")
          .getAttribute("src")
          .startsWith("blob:"),
    );
    let coverImage = w.document.querySelector(".book-card img");
    w.document.getElementById("catalog-scroll").getBoundingClientRect=()=>({top:50,left:0,right:800,bottom:700,width:800,height:650});
    coverImage.getBoundingClientRect = () => ({
      top: 100,
      left: 20,
      right: 200,
      bottom: 400,
      width: 180,
      height: 300,
    });
    const fallbackURL = coverImage.getAttribute("src");
    coverResponseState = "ready";
    w.Date.now = () => Date.now() + 9000;
    w.__test.refreshEvictedCovers();
    await until(
      () =>
        coverFetches === 2 && coverImage.getAttribute("src") !== fallbackURL,
    );
    const readyRequests = coverFetches;
    w.Date.now = () => Date.now() + 12000;
    w.__test.refreshEvictedCovers();
    assert.equal(
      coverFetches,
      readyRequests,
      "Готовая embedded-обложка не опрашивается повторно",
    );
    coverResponseState = "fallback";
    w.__test.S.books[0].updated_at = "2026-12-10T02:00:00Z";
    w.__test.render();
    await until(
      () =>
        coverFetches === 3 &&
        w.document
          .querySelector(".book-card img")
          .getAttribute("src")
          .startsWith("blob:"),
    );
    coverImage = w.document.querySelector(".book-card img");
    w.document.getElementById("catalog-scroll").getBoundingClientRect=()=>({top:50,left:0,right:800,bottom:700,width:800,height:650});
    coverImage.getBoundingClientRect = () => ({
      top: 100,
      left: 20,
      right: 200,
      bottom: 400,
      width: 180,
      height: 300,
    });
    w.Date.now = () => Date.now() + 60000;
    w.__test.refreshEvictedCovers();
    assert.equal(
      coverFetches,
      3,
      "Повторные запросы прекращаются по предельному времени",
    );
    w.__test.S.books[0].cover_source = "manual";
    w.__test.render();
    assert.ok(
      w.document
        .querySelector(".book-card img")
        .getAttribute("src")
        .startsWith("/api/v1/"),
    );
    w.__test.refreshEvictedCovers();
    assert.equal(
      coverFetches,
      3,
      "Ручная обложка не попадает в автоматический retry",
    );
    await w.__test.navigate("collections");
    click(w.document.querySelector("[data-action=new-collection]"));
    const form = w.document.getElementById("modal-form");
    form.elements.namedItem("name").value = "Любимые";
    form.dispatchEvent(
      new w.Event("submit", { bubbles: true, cancelable: true }),
    );
    await until(() =>
      calls.some((c) => c.route === "/collections" && c.method === "POST"),
    );
    await until(() => !w.document.querySelector("[role=dialog]"));
    requireAuth = true;
    const protectedRequest = w.__test.api("/stats");
    await until(() => w.document.querySelector("[name=token]"));
    edit = w.document.getElementById("modal-form");
    edit.elements.namedItem("token").value = token;
    edit.dispatchEvent(
      new w.Event("submit", { bubbles: true, cancelable: true }),
    );
    await protectedRequest;
    assert.equal(w.sessionStorage.getItem("libreshelf.token"), token);
    assert.equal(w.localStorage.getItem("libreshelf.token"), null);
    assert.ok(
      calls.some(
        (c) =>
          c.route === "/stats" && c.headers.Authorization === "Bearer " + token,
      ),
    );
    assert.deepEqual(errors, []);

    const stack = w.document.getElementById("toasts");
    stack.replaceChildren();
    let undone = false;
    const undo = w.__test.toast("Изменение сохранено", "success", () => { undone = true; });
    const missing = Array.from({ length: 9 }, () => w.__test.api("/books/not-found"));
    missing.forEach(w.__test.fire);
    await Promise.allSettled(missing);
    const alerts = stack.querySelectorAll('[role="alert"]');
    assert.equal(alerts.length, 1);
    assert.match(alerts[0].textContent, /404 page not found/);
    const dismiss = alerts[0].lastElementChild;
    dismiss.focus();
    for (const error of ["Ошибка открытия", "Ошибка загрузки", "Ошибка синхронизации"])
      w.__test.toast(error, "error");
    assert.equal(stack.children.length, 3);
    assert.equal(w.document.activeElement, dismiss);
    assert.ok(stack.contains(undo));
    click(dismiss);
    assert.ok(!stack.contains(alerts[0]));
    click(undo.querySelector(".btn"));
    assert.equal(undone, true);
  } finally {
    dom.window.close();
  }
});
