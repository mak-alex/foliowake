import assert from "node:assert/strict";
import { test } from "node:test";
import { crashReport } from "../static/crash-report.js";

const now = Date.UTC(2026, 11, 12);

test("готовит черновик с проверенными полями и именами функций", () => {
  const report = crashReport({
    platform: "desktop",
    os: "darwin",
    arch: "arm64",
    version: "0.3.2",
    events: [{
      reason: "go_fatal",
      version: "0.3.1",
      timestamp_ms: now - 1000,
      frames: ["libreshelf/reader.Open", "/Users/private/book.epub", "main.boot", "main.panic(secret) secret"],
      raw: "token=private",
    }],
  }, now);
  const issue = new URL(report.issue);
  assert.equal(issue.origin + issue.pathname, "https://github.com/mak-alex/foliowake/issues/new");
  assert.equal(issue.searchParams.get("template"), "bug.yml");
  assert.equal(issue.searchParams.get("version"), "0.3.1");
  assert.equal(issue.searchParams.get("environment"), "macOS · arm64");
  assert.match(report.preview, /libreshelf\/reader.Open\nmain.boot/);
  assert.equal(report.recent, true);
  assert.doesNotMatch(decodeURIComponent(report.issue), /secret|private|token=|book\.epub/);
});

test("принимает причину и стадию озвучки, оставляет ручной отчёт без событий", () => {
  const report = crashReport({
    platform: "android",
    version: "0.3.2",
    os_version: "Android 16 (API 36)",
    events: [{ reason: "low_memory", timestamp_ms: now - 1000, rss_kib: 220160, activity: "narration_play" }],
  }, now);
  assert.match(report.preview, /Android 16 \(API 36\)/);
  assert.match(report.preview, /Воспроизведение озвучки/);
  assert.match(report.preview, /215 МиБ/);
  const empty = crashReport({ platform: "android", version: "0.3.2", events: [{ reason: "user_stop", timestamp_ms: now }] }, now);
  assert.equal(new URL(empty.issue).searchParams.get("title"), "Сбой Foliowake");
  assert.equal(empty.recent, false);
});
