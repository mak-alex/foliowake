import assert from "node:assert/strict";
import { test } from "node:test";
import { interfaceLanguage, startupText } from "../static/startup.js";

test("every startup message has English, Russian and Kazakh text", () => {
  assert.deepEqual(Object.keys(startupText).sort(), ["en", "kk", "ru"]);
  const keys = ["advice", "details", "failure", "loading", "notifications", "opening", "retry", "skip", "title"];
  for (const [locale, messages] of Object.entries(startupText)) {
    assert.deepEqual(Object.keys(messages).sort(), keys, locale);
    for (const key of keys) assert.ok(messages[key].trim(), `${locale}: ${key}`);
  }
});

test("system language chooses the first supported locale while existing choices stay explicit", () => {
  const preferred = ["fr-FR", "kk-Cyrl-KZ", "en-US", "ru-RU"];
  assert.equal(interfaceLanguage("system", preferred), "kk");
  assert.equal(interfaceLanguage("system", ["de", "en-GB", "ru"]), "en");
  assert.equal(interfaceLanguage("system", ["de-AT"]), "ru");
  assert.equal(interfaceLanguage("ru", preferred), "ru");
  assert.equal(interfaceLanguage("en", preferred), "en");
  assert.equal(interfaceLanguage("kk", ["en"]), "kk");
});
