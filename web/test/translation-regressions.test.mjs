import assert from "node:assert/strict";
import test from "node:test";
import { findTranslations, newMissingTranslations } from "../scripts/check-translations.mjs";

test("translation comparison counts new missing arguments inside template literals", () => {
  const baseSource = 'const view = `<p>Before ${tr("Старый долг", "Existing debt")} ${tr("Да", "Yes", "Иә")}</p>`;';
  const base = findTranslations("app.js", baseSource).missing;
  const changed = baseSource.replace("Before", "After").replace('"Иә"', '"Мақұл"').replace('"Existing debt"', "'Existing debt'");
  assert.deepEqual(newMissingTranslations(base, findTranslations("app.js", "\n" + changed).missing), []);
  const regressions = findTranslations("app.js", changed.replace(', "Мақұл"', '') + '\ntr("Старый долг", "Existing debt");').missing;
  assert.deepEqual(newMissingTranslations(base, regressions).map(({ absent }) => absent), [["KK"], ["KK"]]);

  const dynamic = findTranslations("profile.js", `
    // tr("ignore", "ignore")
    const example = 'tr("ignore", "ignore")';
    tr(ru, en);
    tr(ru, en, kk);
    tr(...values);
    tr(" ", null, undefined);
    tr("RU", void 0, "KK");
  `);
  assert.deepEqual(dynamic.missing.map(({ absent }) => absent), [["KK"], ["RU", "EN", "KK"], ["EN"]]);
  assert.deepEqual(dynamic.unknown.map(({ reason }) => reason), ["dynamic RU, EN", "dynamic RU, EN, KK", "spread arguments"]);
  const reformatted = findTranslations("profile.js", "\ntr(ru, en, null);").missing;
  assert.deepEqual(newMissingTranslations(dynamic.missing, reformatted), []);
});
