import test from "node:test";
import assert from "node:assert/strict";
import { latestPage, releaseLinks, repository } from "./releases.mjs";

test("Ссылки ведут на реально опубликованные групповые пакеты текущей версии", () => {
  const tag = "v1.2.3";
  const base = repository + "/releases/download/" + tag + "/";
  const apk = "foliowake-1.2.3-android.apk";
  const release = releaseLinks({
    tag_name: tag,
    assets: [
      { name: apk, browser_download_url: base + apk, state: "uploaded" },
      { name: "SHA256SUMS", browser_download_url: base + "SHA256SUMS", state: "uploaded" },
      { name: "foliowake-1.2.3-windows-amd64.zip", browser_download_url: "https://example.com/package", state: "uploaded" },
      { name: "foliowake-1.2.3-linux-amd64.zip", browser_download_url: base + "foliowake-1.2.3-linux-amd64.zip", state: "open" },
    ],
  });
  assert.equal(release.page, repository + "/releases/tag/v1.2.3");
  assert.deepEqual(Array.from(release.downloads), [["android.apk", base + apk], ["SHA256SUMS", base + "SHA256SUMS"]]);
});

test("При недоступных или предварительных данных открывается страница последнего выпуска", () => {
  for (const data of [null, { tag_name: "v1.2.3", prerelease: true }, { tag_name: "v1.2.3", draft: true }]) {
    assert.deepEqual(releaseLinks(data), { page: latestPage, version: "", downloads: new Map() });
  }
});
