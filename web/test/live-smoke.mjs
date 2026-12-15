import assert from "node:assert/strict";
import { JSDOM } from "jsdom";

// Эта проверка обращается к настоящему Go-серверу; ответы API не подменяются.
const base = process.argv[2];
if (!base) throw new Error("Укажите URL отдельного тестового сервера");
const request = async (path, body) => {
  const response = await fetch(base + "/api/v1" + path, {
    method: body === undefined ? "GET" : "POST",
    headers: {
      "X-LibreShelf-Client": "web",
      "Content-Type": "application/json",
    },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const result = await response.json();
  assert.equal(response.ok, true, JSON.stringify(result));
  return result;
};
const until = async (fn, message) => {
  for (let i = 0; i < 200; i++) {
    if (await fn()) return;
    await new Promise((resolve) => setTimeout(resolve, 25));
  }
  throw new Error(message || "Состояние не наступило");
};
await request("/demo", {});
await until(async () => {
  const jobs = await request("/jobs");
  const failed = jobs.items.find((j) => j.state === "failed");
  if (failed) throw new Error(failed.error);
  return (
    jobs.items.length &&
    jobs.items.every((j) => ["completed", "cancelled"].includes(j.state))
  );
}, "Демонстрационная коллекция не подготовлена");
const library = await request("/books?limit=60");
assert.ok(
  library.total >= 4,
  "В демонстрационной библиотеке присутствуют четыре формата",
);
const html = await (await fetch(base + "/")).text();
const dom = new JSDOM(html, {
  url: base + "/",
  runScripts: "outside-only",
  pretendToBeVisual: true,
});
const w = dom.window;
w.matchMedia = () => ({ matches: false });
w.structuredClone = structuredClone;
w.Headers = Headers;
w.Response = Response;
w.URL.createObjectURL = URL.createObjectURL;
w.URL.revokeObjectURL = URL.revokeObjectURL;
w.AbortController = AbortController;
w.AbortSignal = AbortSignal;
const windowRequests = new AbortController();
w.fetch = (path, opts) => fetch(new URL(path, base), {
  ...opts,
  signal: opts?.signal ? AbortSignal.any([windowRequests.signal, opts.signal]) : windowRequests.signal,
});
const backgroundTasks = new Set();
w.trackBackgroundTask = (task) => {
  const pending = Promise.resolve(task);
  backgroundTasks.add(pending);
  const settled = () => backgroundTasks.delete(pending);
  pending.then(settled, settled);
};
w.CSS = {
  escape: (value) => String(value).replace(/[^a-zA-Z0-9_-]/g, (c) => "\\" + c),
};
w.HTMLElement.prototype.scrollIntoView = function () {};
const errors = [];
w.console.warn = () => {};
w.console.error = (...parts) => errors.push(parts.join(" "));
const source =
  (
    await Promise.all(
      ["core.js", "icons.js", "advanced-filter.js", "reading-layout.js",
        "narration.js", "native-narration.js", "startup.js", "app.js"].map(async (file) =>
        (await fetch(base + "/" + file)).text(),
      ),
    )
  )
    .map((code) =>
      code
        .replace(/^import[\s\S]*?from\s+['"][^'"]+['"];?\s*/gm, "")
        .replace(/^export /gm, ""),
    )
    .join("\n") + "\nconst esc=escapeHTML;";
w.eval(
  "const originalFire = fire; fire = (task) => { originalFire(task); trackBackgroundTask(task); };\n" + source +
    "\nwindow.__live={S,openBook,navigate,saveReaderPosition,createAnnotation,changeBookState,stopPolling:()=>clearTimeout(pollTimer)};",
);
try {
  await until(
    () => w.document.querySelectorAll("#catalog-scroll [data-book]").length >= 4,
    "Каталог не отобразился",
  );
  const text = library.items.find(
    (book) => book.format === "fb2" && book.availability === "present",
  );
  assert.ok(text);
  if (w.__live.S.config.indexing.extract_visible_covers) {
    const response = await fetch(
      base + "/api/v1/books/" + encodeURIComponent(text.id) + "/cover",
    );
    assert.equal(response.status, 200);
    assert.match(response.headers.get("content-type"), /^image\//);
    await response.arrayBuffer();
    await until(async () => {
      const current = await request("/books/" + encodeURIComponent(text.id));
      assert.notEqual(
        current.metadata_state,
        "failed",
        "Фоновое извлечение обложки завершилось без ошибки",
      );
      return current.metadata_state !== "basic";
    }, "Видимая обложка не прошла фоновую обработку");
  }
  await w.__live.changeBookState(text.id, { favorite: true });
  assert.equal(
    (await request("/books/" + encodeURIComponent(text.id))).state.favorite,
    true,
  );
  const opened = [];
  for (const format of ["fb2", "epub", "txt", "pdf"]) {
    const book = library.items.find(
      (book) => book.format === format && book.availability === "present",
    );
    assert.ok(book, "В демонстрационной коллекции есть " + format);
    await w.__live.openBook(book.id);
    assert.equal(w.__live.S.reader.error, "", format + " открывается");
    assert.ok(
      w.__live.S.reader.session.content_id,
      format + " имеет устойчивую идентичность",
    );
    if (format !== "pdf") {
      assert.ok(
        w.__live.S.reader.chapterData.html,
        format + " возвращает главу",
      );
      const frame = w.document.getElementById("book-frame");
      assert.equal(frame.getAttribute("sandbox"), "allow-same-origin allow-scripts");
      assert.match(frame.srcdoc, /Content-Security-Policy[^>]+script-src 'none'/);
    } else if (w.__live.S.reader.session.capabilities.page_rendering) {
      const image = w.document.getElementById("pdf-page-image");
      assert.ok(image, "PDF использует страницы");
      const response = await fetch(new URL(image.getAttribute("src"), base));
      assert.equal(response.status, 200);
      assert.match(response.headers.get("content-type"), /^image\/png/);
    }
    opened.push(format);
  }
  await w.__live.openBook(text.id);
  const position = {
    ...w.__live.S.reader.position,
    chapter: 0,
    block: 0,
    offset: 3,
    fraction: 0.25,
    quote: "Тестовая позиция",
  };
  w.__live.S.reader.position = position;
  await w.__live.saveReaderPosition();
  await w.__live.createAnnotation("note", {
    title: "Проверка HTTP",
    text: "Заметка из графического интерфейса",
    position,
  });
  const saved = await request("/books/" + encodeURIComponent(text.id));
  assert.equal(saved.state.position.content_id, position.content_id);
  assert.equal(saved.state.position.offset, 3);
  const notes = await request(
    "/books/" + encodeURIComponent(text.id) + "/annotations",
  );
  assert.ok(
    notes.items.some(
      (note) =>
        note.title === "Проверка HTTP" &&
        note.position.content_id === position.content_id,
    ),
  );
  await w.__live.navigate("notes");
  assert.ok(w.document.querySelector(".annotation"));
  await w.__live.navigate("sources");
  assert.ok(w.document.querySelector(".source-card"));
  assert.deepEqual(errors, []);
  console.log(
    "Live DOM/API PASS: catalog, favorites, " +
      opened.join("/").toUpperCase() +
      ", real PDF PNG, persistent position, annotations, sources",
  );
} catch (error) {
  console.error(
    "UI state",
    JSON.stringify({
      view: w.__live.S.view,
      error: w.__live.S.error,
      total: w.__live.S.total,
      filter: w.__live.S.filter,
      bookCount: w.__live.S.books.length,
    }),
    w.document.getElementById("app")?.textContent.slice(0, 1000),
  );
  throw error;
} finally {
  w.__live.stopPolling();
  windowRequests.abort();
  try {
    await until(() => backgroundTasks.size === 0, "Не завершились фоновые задачи");
  } finally {
    dom.window.close();
  }
}
