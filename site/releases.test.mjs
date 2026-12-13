import test from "node:test";
import assert from "node:assert/strict";
import { latestPage, releaseLinks, repository } from "./releases.mjs";

test("Ссылки ведут на реально опубликованные групповые пакеты текущей версии", () => {
  const tag = "v1.2.3";
  const base = repository + "/releases/download/" + tag + "/";
  const apk = "foliowake-1.2.3-android.apk";
  const spk = "foliowake-1.2.3-2002003-dsm7-v1000.spk";
  const release = releaseLinks({
    tag_name: tag,
    assets: [
      { name: apk, browser_download_url: base + apk, state: "uploaded" },
      { name: spk, browser_download_url: base + spk, state: "uploaded" },
      { name: "SHA256SUMS", browser_download_url: base + "SHA256SUMS", state: "uploaded" },
      { name: "foliowake-1.2.3-windows-amd64.zip", browser_download_url: "https://example.com/package", state: "uploaded" },
      { name: "foliowake-1.2.3-linux-amd64.zip", browser_download_url: base + "foliowake-1.2.3-linux-amd64.zip", state: "open" },
    ],
  });
  assert.equal(release.page, repository + "/releases/tag/v1.2.3");
  assert.deepEqual(Array.from(release.downloads), [
    ["android.apk", base + apk], ["dsm7-v1000.spk", base + spk], ["SHA256SUMS", base + "SHA256SUMS"],
  ]);
});

test("Ссылка на SPK требует стабильную сборку v1000 из текущего выпуска", () => {
  const tag = "v0.3.5";
  const base = repository + "/releases/download/" + tag + "/";
  const spk = "foliowake-0.3.5-1003005-dsm7-v1000.spk";
  const pilot = "foliowake-0.3.5-1003006-dsm7-v1000.spk";
  const wrongPlatform = "foliowake-0.3.5-1003005-dsm7-arm64.spk";
  const assets = [
    { name: pilot, browser_download_url: base + pilot, state: "uploaded" },
    { name: wrongPlatform, browser_download_url: base + wrongPlatform, state: "uploaded" },
    { name: spk, browser_download_url: "https://example.com/" + spk, state: "uploaded" },
    { name: spk, browser_download_url: repository + "/releases/download/v0.3.4/" + spk, state: "uploaded" },
    { name: spk, browser_download_url: base + spk, state: "open" },
  ];
  assert.equal(releaseLinks({ tag_name: tag, assets }).downloads.has("dsm7-v1000.spk"), false);
});

test("При недоступных или предварительных данных открывается страница последнего выпуска", () => {
  for (const data of [null, { tag_name: "v1.2.3", prerelease: true }, { tag_name: "v1.2.3", draft: true }]) {
    assert.deepEqual(releaseLinks(data), { page: latestPage, version: "", downloads: new Map() });
  }
});
