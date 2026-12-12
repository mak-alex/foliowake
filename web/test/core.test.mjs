import { test } from "node:test";
import assert from "node:assert/strict";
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
