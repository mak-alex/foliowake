import assert from "node:assert/strict";
import { test } from "node:test";
import { startupText } from "../static/startup.js";

test("every startup message has English, Russian and Kazakh text", () => {
  assert.deepEqual(Object.keys(startupText).sort(), ["en", "kk", "ru"]);
  const keys = ["advice", "details", "failure", "loading", "notifications", "opening", "retry", "skip", "title"];
  for (const [locale, messages] of Object.entries(startupText)) {
    assert.deepEqual(Object.keys(messages).sort(), keys, locale);
    for (const key of keys) assert.ok(messages[key].trim(), `${locale}: ${key}`);
  }
});
