import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";
import { JSDOM } from "jsdom";

const assets = new URL("../../httpapi/device_invitation/", import.meta.url);
const html = await readFile(new URL("device.html", assets), "utf8");
const script = await readFile(new URL("device.js", assets), "utf8");
const origin = "http://192.168.1.5:7410";
const invite = "A".repeat(43);
const pin = "5a".repeat(32);
const server = "https://192.168.1.5:8123";
const params = new URLSearchParams({ invite, pin, server }).toString();

async function landing(t, fragment, apk = true) {
  const dom = new JSDOM(html, {
    url: `${origin}/connect/device#${fragment}`,
    runScripts: "outside-only",
  });
  t.after(() => dom.window.close());
  const requests = [];
  dom.window.fetch = async (url, options) => {
    requests.push([url, options.method]);
    return { ok: apk };
  };
  dom.window.eval(script);
  await Promise.resolve();
  return { document: dom.window.document, requests };
}

test("QR открывает приглашение в LibreShelf и оставляет обычную ссылку на APK", async t => {
  const {document, requests} = await landing(t, params);
  const open = document.getElementById("invitation-open");
  const download = document.getElementById("invitation-download");
  assert.equal(open.hidden, false);
  assert.equal(open.href, `intent://device?${params}#Intent;scheme=libreshelf;package=org.libreshelf.android;end`);
  assert.equal(download.hidden, false);
  assert.equal(download.href, `${origin}/downloads/libreshelf.apk`);
  assert.deepEqual(requests, [[download.href, "HEAD"]]);
});

test("Повреждённое приглашение и другой сервер не запускают приложение", async t => {
  const invalid = [
    "", `${params}&invite=${invite}`, `${params}&other=1`,
    new URLSearchParams({ invite: "A".repeat(42) + "B", pin, server }).toString(),
    new URLSearchParams({ invite, pin, server: "https://192.168.1.6:8123" }).toString(),
    new URLSearchParams({ invite, pin, server: "https://192.168.1.5:65536" }).toString(),
    new URLSearchParams({ invite, pin, server: "https://192.168.1.5:8123/app" }).toString(),
  ];
  for (const fragment of invalid) {
    const {document} = await landing(t, fragment, false);
    const open = document.getElementById("invitation-open");
    assert.equal(open.hidden, true);
    assert.equal(open.getAttribute("href"), null);
    assert.equal(document.getElementById("invitation-error").hidden, false);
    assert.equal(document.getElementById("invitation-download").hidden, true);
  }
});
