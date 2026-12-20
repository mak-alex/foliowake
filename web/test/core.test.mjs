import { test } from "node:test";
import assert from "node:assert/strict";
import { opdsShelfRules } from "../static/advanced-filter.js";
import {
  escapeHTML,
  queryString,
  parseQuery,
  annotationPosition,
  progress,
  getPath,
  setPath,
  runeLength,
  utf16Offset,
} from "../static/core.js";
import { pdfPagePoint } from "../static/reading-layout.js";

test("область PDF привязана к странице при любом повороте читалки", () => {
  const bounds = { left: 30, top: 50, width: 400, height: 200 };
  const coordinates = [[0, [.25, .125]], [90, [.125, .75]], [180, [.75, .875]], [270, [.875, .25]]];
  for (const [rotation, expected] of coordinates)
    assert.deepEqual(pdfPagePoint(bounds, rotation, 130, 75), expected);
  assert.deepEqual(pdfPagePoint(bounds, 90, 500, 0), [0, 0]);
});

test("пользовательский текст не превращается в разметку", () => {
  assert.equal(
    escapeHTML('<img src=x onerror="alert(1)">'),
    "&lt;img src=x onerror=&quot;alert(1)&quot;&gt;",
  );
});
test("комбинированные фасеты сохраняют все значения и не превращают false в пустое условие", () => {
  const query = queryString({
    q: "Лем & море",
    language: ["ru", "en"],
    format: ["fb2"],
    include_deleted: false,
    limit: 60,
    offset: 120,
  });
  const parsed = new URLSearchParams(query);
  assert.deepEqual(parsed.getAll("language"), ["ru", "en"]);
  assert.equal(parsed.get("q"), "Лем & море");
  assert.equal(parsed.get("include_deleted"), "false");
  assert.equal(parseQuery(query).offset, "120");
  assert.equal(new URLSearchParams(queryString({ series: "Серия", series_author: "" })).has("series_author"), true);
  assert.equal(
    new URLSearchParams(
      queryString({ language: ["ru"], limit: 60, offset: 120 }, false),
    ).has("offset"),
    false,
  );
});
test("устойчивая позиция не использует процент вместо главы и диапазона", () => {
  const pos = annotationPosition({
    content_id: "hash",
    chapter: 4,
    block: 12,
    offset: 6,
    page: 0,
    fraction: 1.2,
    quote: "Русская цитата",
  });
  assert.equal(pos.fraction, 1);
  assert.equal(pos.chapter, 4);
  assert.equal(pos.block, 12);
  assert.equal(pos.offset, 6);
  assert.equal(pos.content_id, "hash");
  assert.equal(progress({ state: { position: pos } }), 100);
});
test("параметр изменяется по пути без потери соседних полей", () => {
  const c = { reader: { font_size: 22, width: 780 } };
  setPath(c, "reader.font_size", 25);
  assert.equal(getPath(c, "reader.font_size"), 25);
  assert.equal(c.reader.width, 780);
  assert.throws(() => setPath(c, "__proto__.modified", true));
});

test("позиции GUI и TUI используют одинаковые Unicode-смещения", () => {
  const text = "А😀中𝄞я";
  assert.equal(runeLength(text), 5);
  assert.equal(utf16Offset(text, 3), 4);
  assert.equal(text.slice(utf16Offset(text, 3)), "𝄞я");
});

test("умная полка проверяет каждый формат OPDS и сохраняет смысл ИЛИ и НЕ", () => {
  const eq = (field, value) => ({ op: "eq", field, value });
  const book = { metadata: { title: "Лесные истории", authors: ["Иван Сергеев"], year: "1992" } };
  const rules = { op: "and", children: [
    eq("format", "epub"),
    { op: "range", field: "year", min: 1990, max: 2000 },
    { op: "or", children: [{ op: "match", field: "author", value: "серг Ива" }, eq("favorite", true)] },
  ] };
  const evaluator = opdsShelfRules({ rules: JSON.stringify(rules), format: ["epub", "pdf"] }, {});
  assert.deepEqual([...evaluator.unsupported], ["favorite"]);
  assert.equal(evaluator.matches(book, { format: "epub" }, "source", new Set()), true);
  assert.equal(evaluator.matches(book, { format: "pdf" }, "source", new Set()), false);
  assert.equal(evaluator.matches({ metadata: { year: "1992" } }, { format: "epub" }, "source", new Set()), false);

  const excluded = opdsShelfRules({ rules: JSON.stringify({ op: "not", children: [eq("language", "ru")] }) }, {});
  const missing = new Set();
  assert.equal(excluded.matches(book, { format: "epub" }, "source", missing), false);
  assert.deepEqual([...missing], ["language"]);
  assert.equal(excluded.matches({ metadata: { language: "en" } }, { format: "epub" }, "source", new Set()), true);
  const nested = opdsShelfRules({ collection_id: "other-shelf" }, { collection_id: "open-shelf" });
  assert.deepEqual([...nested.unsupported], ["collection_id"]);
  assert.equal(nested.matches(book, { format: "epub" }, "source", new Set()), false);

  const savedFilter = opdsShelfRules({ q: "лесные", format: ["epub"] }, { q: "серг", format: ["pdf"] });
  assert.equal(savedFilter.matches(book, { format: "pdf" }, "source", new Set()), false);
  const savedQuery = opdsShelfRules({ q: "лесные" }, { q: "серг" });
  assert.equal(savedQuery.matches(book, { format: "epub" }, "source", new Set()), true);
  assert.equal(savedQuery.matches({ metadata: { title: "Лесные истории" } }, { format: "epub" }, "source", new Set()), false);
});

test("поиск на умной полке OPDS снимает диакритику только с латинских букв", () => {
  const matches = (query, title) => opdsShelfRules({ rules: JSON.stringify({ op: "match", field: "title", value: query }) }, {})
    .matches({ metadata: { title } }, { format: "epub" }, "source", new Set());
  assert.equal(matches("miserables sot", "Les Mise\u0301rables Sột"), true);
  assert.equal(matches("елка", "Ёлка"), false);
  assert.equal(matches("αλφα", "άλφα"), false);
  assert.equal(matches("istanbul", "İstanbul"), true);
});

test("сохранённый запрос OPDS обрабатывает ограниченную опечатку и раскладку", () => {
  const matches = (query, title) => opdsShelfRules({ q: query }, {}).matches({ metadata: { title } }, { format: "epub" }, "source", new Set());
  for (const query of ["cmoet", "comt", "comat", "comett", "сщьуе"]) assert.equal(matches(query, "Comet"), true, query);
  assert.equal(matches("rjvtnf", "Комета"), true);
  assert.equal(matches("Қазақтсан", "Қазақстан"), true);
  assert.equal(matches("И проснетс", "И проснётся"), true);
  assert.equal(matches("miserables", "Les Misérables"), true);
  assert.equal(matches("octem", "Comet"), false);
  assert.equal(matches("cm", "Comet"), false);
  const scoped = opdsShelfRules({ q: "cmoet", format: ["epub"] }, {});
  assert.equal(scoped.matches({ metadata: { title: "Comet" } }, { format: "pdf" }, "source", new Set()), false);
  const missing = new Set();
  assert.equal(scoped.matches({}, { format: "epub" }, "source", missing), false);
  assert.deepEqual([...missing], ["q"]);
});

test("OPDS проверяет известную доступность и отмечает отсутствующую", () => {
  const rule = { op: "not", children: [{ op: "eq", field: "availability", value: "present" }] };
  const scoped = opdsShelfRules({ rules: JSON.stringify(rule) }, {});
  const missing = new Set();
  assert.equal(scoped.matches({ availability: "remote" }, { format: "epub" }, "source", missing), true);
  assert.equal(scoped.matches({ availability: "present" }, { format: "epub" }, "source", missing), false);
  assert.equal(scoped.matches({}, { format: "epub" }, "source", missing), false);
  assert.deepEqual([...scoped.unsupported], []);
  assert.deepEqual([...missing], ["availability"]);
});

test("typed API errors are localized without dropping raw diagnostics", async () => {
  const { apiResponseError, localizeAPIError } = await import("../static/core.js");
  const en = (ru, english) => english;
  const kk = (ru, english, kazakh) => kazakh;
  const ru = (russian) => russian;
  const response = { status: 503, statusText: "Service Unavailable" };
  const value = { code: "server_unavailable", error: "Связь с сервером потеряна" };
  const localized = apiResponseError(response, value, kk);
  assert.equal(localized.message, "Сервермен байланыс үзілді");
  assert.equal(localized.detail, value.error);
  assert.equal(localized.code, value.code);
  assert.equal(localized.status, response.status);
  assert.equal(apiResponseError(response, value, en).message, "Connection to the server was lost");
  assert.equal(apiResponseError(response, value, ru).message, value.error);
  const raw = "connection refused: 10.0.0.1:1234";
  assert.equal(apiResponseError(response, { ...value, error: raw }, en).message, `Server unavailable · ${raw}`);
  assert.equal(apiResponseError(response, { code: "future_code", error: raw }, kk).message, raw);
  assert.equal(apiResponseError(response, "proxy error", en).message, "503: proxy error");
  const opds = { code: "invalid_request", error: "каталог вернул HTTP 503" };
  assert.equal(apiResponseError(response, opds, kk).message, "Каталог HTTP 503 жауабын қайтарды");
  assert.equal(apiResponseError(response, opds, en).message, "The catalog returned HTTP 503");
  assert.equal(apiResponseError(response, opds, ru).message, opds.error);
  assert.equal(apiResponseError(response, opds, en).detail, opds.error);
  assert.equal(localizeAPIError({ error: "Соединение для передачи книги прервалось." }, kk), "Кітапты тасымалдау байланысы үзілді.");
  const nearby = { code: "nearby_transfer", error: "контрольная сумма полученной книги не совпала" };
  assert.equal(localizeAPIError(nearby, en), "The received book checksum did not match");
  assert.equal(localizeAPIError(nearby, ru), nearby.error);
  assert.equal(localizeAPIError(nearby, kk), "Алынған кітаптың бақылау сомасы сәйкес келмеді");
  const share = { code: "share_unavailable", error: "Не удалось открыть меню Android. Скопируйте приглашение вручную" };
  assert.equal(localizeAPIError(share, en), "Could not open the Android share menu. Copy the invitation manually");
  assert.equal(localizeAPIError(share, kk), "Android бөлісу мәзірін ашу мүмкін болмады. Шақыруды қолмен көшіріңіз");
  assert.equal(localizeAPIError({ error: "Произвольная диагностика" }, kk), "Произвольная диагностика");
});

test("native server diagnostics retain their details after translation", async () => {
  const { localizeAPIError } = await import("../static/core.js");
  const ru = (russian) => russian;
  const en = (ru, english) => english;
  const kk = (ru, en, kazakh) => kazakh;
  const rows = [
    ["выберите доступный адрес локальной сети", "Choose an available local network address", "Қолжетімді жергілікті желі мекенжайын таңдаңыз"],
    ["порт должен быть в диапазоне 0–65535", "The port must be between 0 and 65535", "Порт 0–65535 аралығында болуы керек"],
    ["некорректное приглашение", "Invalid invitation", "Шақыру жарамсыз"],
    ["сначала запустите сервер в настройках", "Start the server in Settings first", "Алдымен баптауларда серверді іске қосыңыз"],
    ["сначала запустите мобильный сервер в настройках", "Start the mobile server in Settings first", "Алдымен баптауларда мобильді серверді іске қосыңыз"],
    ["защищённый адрес недоступен", "The secure address is unavailable", "Қорғалған мекенжай қолжетімсіз"],
    ["защищённый адрес в локальной сети недоступен", "The secure address is unavailable on the local network", "Қорғалған мекенжай жергілікті желіде қолжетімсіз"],
    ["выберите книгу для ссылки", "Choose a book for the link", "Сілтеме үшін кітапты таңдаңыз"],
    ["не удалось запустить мобильный сервер: bind: address already in use", "Could not start the mobile server: bind: address already in use", "Мобильді серверді іске қосу мүмкін болмады: bind: address already in use"],
    ["ключ мобильного доступа: permission denied", "Mobile access key: permission denied", "Мобильді кіру кілті: permission denied"],
    ["Защищённый вход недоступен: certificate <error>", "Secure sign-in is unavailable: certificate <error>", "Қорғалған кіру қолжетімсіз: certificate <error>"],
    ["мобильный сервер остановлен: connection closed", "The mobile server stopped: connection closed", "Мобильді сервер тоқтады: connection closed"],
    ["Не удалось отозвать сохранённый токен: permission denied", "Could not revoke the saved token: permission denied", "Сақталған токенді кері қайтару мүмкін болмады: permission denied"],
    ["constructor: future diagnostic", "Home server error · constructor: future diagnostic", "Үй серверінің қатесі · constructor: future diagnostic"],
  ];
  for (const [error, english, kazakh] of rows) {
    const value = { code: "mobile_server", error };
    assert.equal(localizeAPIError(value, ru), error);
    assert.equal(localizeAPIError(value, en), english);
    assert.equal(localizeAPIError(value, kk), kazakh);
  }
});


test("shared settings diagnostics choose interface language and retain raw error code", async () => {
  const { apiResponseError } = await import("../static/core.js");
  const value = { code: "invalid_request", error: "размер шрифта: 12–48", error_en: "Font size: 12–48", error_kk: "Қаріп өлшемі: 12–48" };
  for (const [i, expected] of [value.error, value.error_en, value.error_kk].entries()) {
    const error = apiResponseError({ status: 400 }, value, (...labels) => labels[i]);
    assert.equal(error.message, expected);
    assert.equal(error.detail, value.error);
    assert.equal(error.code, value.code);
    assert.equal(error.status, 400);
  }
  const fallback = apiResponseError({ status: 400 }, { ...value, error_kk: null }, ru => ru);
  assert.equal(fallback.detail, value.error);
});
