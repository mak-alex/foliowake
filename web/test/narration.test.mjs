import { test } from "node:test";
import assert from "node:assert/strict";
import { narrationPhrase } from "../static/narration.js";

test("длинный абзац без разделителя предложений озвучивается в старом WebView", () => {
  const findLastIndex = Array.prototype.findLastIndex;
  try {
    Array.prototype.findLastIndex = undefined;
    const blocks = [{ text: "голос ".repeat(70) }];
    const first = narrationPhrase(blocks, { block: 0, offset: 0 });
    const second = narrationPhrase(blocks, { block: 0, offset: first.end });
    assert.equal(first.text, "голос ".repeat(53).trim());
    assert.equal(second.text, "голос ".repeat(17).trim());
    assert.equal(second.start, first.end + 1);
  } finally {
    Array.prototype.findLastIndex = findLastIndex;
  }
});
