import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { createHash, createPublicKey } from "node:crypto";
import { once } from "node:events";
import { closeSync, mkdtempSync, openSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { request } from "node:https";
import { createServer } from "node:net";
import { networkInterfaces, tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { connect } from "node:tls";
import { fileURLToPath } from "node:url";
import { parseArgs } from "node:util";
import { chromium } from "playwright";

const { values, positionals } = parseArgs({ allowPositionals: true, options: {
  sdk: { type: "string", default: process.env.ANDROID_HOME || process.env.ANDROID_SDK_ROOT },
  avd: { type: "string" }, address: { type: "string" }, port: { type: "string", default: "5602" },
} });
assert.equal(process.platform, "darwin", "This joint test requires macOS with an Aqua session.");
assert.ok(values.sdk && values.avd && values.address && positionals.length === 3,
  "Usage: node web/e2e/macos-android-sync.mjs --sdk SDK --avd NAME --address IP CLI DESKTOP DEBUG_APK");
assert.ok(/^(?:10\.|172\.(?:1[6-9]|2\d|3[01])\.|192\.168\.)/.test(values.address)
  && Object.values(networkInterfaces()).flat().some(
    (entry) => !entry.internal && entry.family === "IPv4" && entry.address === values.address),
"The test address must be a private IPv4 address on a local interface.");
const consolePort = Number(values.port);
assert.ok(Number.isInteger(consolePort) && consolePort >= 5554 && consolePort <= 5680 && consolePort % 2 === 0,
  "The emulator console port must be even and between 5554 and 5680.");

const root = fileURLToPath(new URL("../../", import.meta.url));
const [cli, desktop, apk] = positionals.map((path) => resolve(path));
const adbTool = join(values.sdk, "platform-tools", "adb");
const emulatorTool = join(values.sdk, "emulator", "emulator");
const serial = "emulator-" + consolePort;
const packageName = "org.libreshelf.android";
const appDir = "files/LibreShelf";
const address = values.address;
const stage = mkdtempSync(join(tmpdir(), "foliowake-native-sync-"));
const profile = join(stage, "desktop-profile");
const fixture = join(root, "tests", "testdata", "scanned-two-pages.pdf");
const readerHelper = join(stage, "inspect-reader");
let emulator, mac, mobilePort, certificate, token, cleaning;

function run(program, args, options = {}) {
  return execFileSync(program, args, { encoding: "utf8", timeout: 30000, stdio: ["pipe", "pipe", "pipe"], ...options }).trim();
}
const adb = (...args) => run(adbTool, ["-s", serial, ...args], { timeout: 90000 });
const shell = (...args) => adb("shell", ...args);
const launchAndroid = () => shell("am", "start", "-W", "-n", packageName + "/dev.mygo.MyGoActivity");

async function waitFor(check, description, timeout = 35000) {
  const end = Date.now() + timeout;
  let error;
  while (Date.now() < end) {
    assert.ok(!cleaning, "The test was interrupted.");
    try {
      const value = await check();
      if (value) return value;
    } catch (caught) {
      error = caught;
    }
    await delay(300);
  }
  throw Error(description, { cause: error });
}

function child(program, args, name) {
  assert.ok(!cleaning, "The test was interrupted.");
  const log = openSync(join(stage, name + ".log"), "a", 0o600);
  try {
    return spawn(program, args, { stdio: ["ignore", log, log] });
  } finally {
    closeSync(log);
  }
}

async function stop(process) {
  if (!process?.pid || process.exitCode !== null || process.signalCode !== null) return;
  const exited = once(process, "exit");
  process.kill();
  const timeout = setTimeout(() => process.kill("SIGKILL"), 10000);
  try {
    await exited;
  } finally {
    clearTimeout(timeout);
  }
}

function listen(port) {
  return new Promise((resolve, reject) => {
    const server = createServer();
    server.once("error", reject);
    server.listen(port, address, () => resolve(server));
  });
}

async function adjacentPort() {
  for (let attempt = 0; attempt < 20; attempt++) {
    const http = await listen(0);
    try {
      const port = http.address().port;
      if (port >= 65535) continue;
      const https = await listen(port + 1);
      await new Promise((done) => https.close(done));
      return port;
    } catch (error) {
      if (error.code !== "EADDRINUSE" && error.code !== "EACCES") throw error;
    } finally {
      await new Promise((done) => http.close(done));
    }
  }
  throw Error("No adjacent ports available for the temporary home server.");
}

async function startMac(book) {
  const flags = ["--data-dir", profile, "--mobile-listen", address + ":" + mobilePort];
  if (book) flags.push("--book-id", book);
  mac = child(desktop, flags, "desktop");
  await once(mac, "spawn");
  const peer = await waitFor(() => new Promise((resolve, reject) => {
    // The first handshake receives the certificate only. No bearer is sent here.
    const socket = connect({ host: address, port: mobilePort + 1, rejectUnauthorized: false, timeout: 2500 });
    socket.once("error", reject);
    socket.once("timeout", () => socket.destroy(Error("HTTPS probe timed out.")));
    socket.once("secureConnect", () => {
      const leaf = socket.getPeerX509Certificate();
      socket.destroy();
      resolve(leaf);
    });
  }), "The desktop home HTTPS listener did not start.");
  const presented = peer.publicKey.export({ type: "spki", format: "der" });
  const expected = createPublicKey(readFileSync(join(profile, ".mobile-tls-key"))).export({ type: "spki", format: "der" });
  assert.deepEqual(presented, expected, "The HTTPS key does not belong to the temporary profile.");
  certificate = peer.toString();
  const bearer = readFileSync(join(profile, ".mobile-access"), "utf8").trim();
  assert.equal(bearer.length, 43);
  if (token) assert.ok(bearer === token, "Owner access changed after restart.");
  token = bearer;
  return createHash("sha256").update(presented).digest("hex");
}

function home(path) {
  return new Promise((resolve, reject) => {
    const req = request({
      host: address, port: mobilePort + 1, path: "/api/v1" + path,
      ca: certificate, agent: false, signal: AbortSignal.timeout(6000),
      headers: { "X-LibreShelf-Client": "android", Authorization: "Bearer " + token },
    }, async (res) => {
      try {
        assert.equal(res.statusCode, 200, path);
        let text = "";
        for await (const part of res.setEncoding("utf8")) text += part;
        resolve(JSON.parse(text));
      } catch (error) {
        reject(error);
      }
    });
    req.once("error", reject);
    req.end();
  });
}

async function usingAndroid(drive) {
  const pid = await waitFor(() => shell("pidof", packageName), "Android app process not found.");
  const port = adb("forward", "tcp:0", "localabstract:webview_devtools_remote_" + pid);
  let browser;
  try {
    browser = await waitFor(async () => {
      const target = "http://127.0.0.1:" + port;
      const list = await (await fetch(target + "/json", { signal: AbortSignal.timeout(1500) })).json();
      return list.length && chromium.connectOverCDP(target, { timeout: 4000, noDefaults: true });
    }, "Debuggable Android WebView not found.");
    const page = browser.contexts()[0].pages()[0];
    page.setDefaultTimeout(20000);
    await drive(page);
  } finally {
    if (browser) await browser.close();
    adb("forward", "--remove", "tcp:" + port);
  }
}

function airplane(on) {
  shell("cmd", "connectivity", "airplane-mode", on ? "enable" : "disable");
  shell("svc", "wifi", on ? "disable" : "enable");
  shell("svc", "data", on ? "disable" : "enable");
}

const status = (page, fields) => page.waitForFunction(async (fields) => {
  try {
    const response = await fetch("/android/status", { cache: "no-store" });
    const state = await response.json();
    return Object.entries(fields).every(([key, value]) => state[key] === value);
  } catch {
    return false;
  }
}, fields, { timeout: 45000 });

const pageNumber = (page, number) => page.waitForFunction((number) => {
  const image = document.getElementById("pdf-page-image");
  return image?.complete && image.naturalWidth > 0 && image.parentElement.dataset.sheetPage === String(number);
}, number, { timeout: 25000 });

async function openOnAndroid(page, book) {
  await status(page, { connected: true, online: true, auth_mode: "token" });
  const row = page.locator('[data-book="' + book + '"]').first();
  if (!(await row.isVisible())) {
    await page.getByRole("navigation", { name: /Основные разделы|Main navigation/ })
      .getByRole("button", { name: /^(Библиотека|Library)$/ }).click();
  }
  await row.click();
  await page.getByRole("button", { name: /^(Начать чтение|Продолжить чтение|Start reading|Continue reading|Читать)$/ }).first().click();
  await pageNumber(page, 1);
}

function cleanup() {
  cleaning ??= Promise.all([stop(mac), stop(emulator)])
    .finally(() => rmSync(stage, { recursive: true, force: true }));
  return cleaning;
}

function interrupt(code) {
  cleanup().then(() => process.exit(code), () => process.exit(1));
}

const interruptINT = () => interrupt(130);
const interruptTERM = () => interrupt(143);
process.once("SIGINT", interruptINT);
process.once("SIGTERM", interruptTERM);

try {
  assert.equal(run("launchctl", ["managername"]), "Aqua", "An interactive macOS Aqua session is required.");
  run("swiftc", ["-module-cache-path", join(stage, "swift-cache"),
    join(root, "tests", "e2e", "desktop", "macos_accessibility.swift"), "-o", readerHelper]);
  run(readerHelper, ["--check"]);
  assert.ok(!run(adbTool, ["devices"]).split("\n").some((row) => row.split(/\s+/)[0] === serial),
    "The requested emulator port is already in use.");
  emulator = child(emulatorTool, ["-avd", values.avd, "-port", values.port, "-read-only",
    "-no-snapshot", "-no-window", "-no-audio", "-no-boot-anim", "-gpu", "swiftshader_indirect"], "emulator");
  await once(emulator, "spawn");
  await waitFor(() => {
    assert.equal(emulator.exitCode, null, "Test emulator stopped.");
    return shell("getprop", "sys.boot_completed") === "1";
  }, "The temporary AVD did not boot.", 90000);
  assert.equal(adb("emu", "avd", "name").split(/\r?\n/)[0], values.avd, "Unexpected emulator identity.");
  shell("wm", "dismiss-keyguard");
  shell("wm", "size", "640x900");
  shell("wm", "density", "320");
  airplane(false);
  assert.ok(!shell("pm", "list", "packages", packageName).split("\n").includes("package:" + packageName),
    "Use a clean AVD without an existing Foliowake installation.");
  adb("install", apk);
  shell("cmd", "locale", "set-app-locales", packageName, "--user", "0", "--locales", "ru-RU");
  launchAndroid();
  await waitFor(() => shell("run-as", packageName, "find", "files", "-maxdepth", "3", "-type", "d").includes(appDir),
    "The temporary Android profile is missing. Use a debuggable APK for this path.");
  shell("am", "force-stop", packageName);

  run(cli, ["import", "--data", profile, "--id", "native-sync-pdf", "--path", fixture]);
  const settings = join(profile, "settings.json");
  const config = JSON.parse(readFileSync(settings));
  config.appearance.language = "ru";
  writeFileSync(settings, JSON.stringify(config));
  mobilePort = await adjacentPort();
  const pin = await startMac();
  assert.equal((await home("/auth/profile")).id, "owner");
  const { items } = await home("/books?limit=4");
  assert.equal(items.length, 1);
  assert.equal(items[0].format, "pdf");
  const book = items[0].id;
  assert.match(book, /^[a-f0-9]{32}$/);
  const bookPath = "/books/" + book;
  const saved = JSON.stringify({ address: "https://" + address + ":" + (mobilePort + 1), pin, token });
  run(adbTool, ["-s", serial, "shell", "run-as", packageName, "sh", "-c",
    "'umask 077; cat > files/LibreShelf/server.json'"], { input: saved });
  launchAndroid();

  let queued;
  await usingAndroid(async (page) => {
    await openOnAndroid(page, book);
    await page.waitForFunction(async () => (await (await fetch("/android/status")).json()).downloaded > 0);
    airplane(true);
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    await status(page, { online: false });
    await page.getByRole("button", { name: "Следующая", exact: true }).first().click();
    await pageNumber(page, 2);
    await page.waitForFunction(async (id) => {
      const local = await (await fetch("/api/v1/books/" + id + "?device=true")).json();
      const current = await (await fetch("/android/status")).json();
      return local.state?.position?.page === 2 && current.pending > 0;
    }, book);
    // The reader debounces persistence. Read again after the final page layout settles.
    await delay(900);
    await pageNumber(page, 2);
    queued = await page.evaluate(async (path) => {
      const local = await (await fetch("/api/v1" + path + "?device=true", { cache: "no-store" })).json();
      return local.state.position;
    }, bookPath);
    assert.equal(queued.page, 2);
    assert.notEqual((await home(bookPath)).state.position?.page, 2);
    console.log("Android queued page 2 offline; the home server still had the earlier position.");
    airplane(false);
    launchAndroid();
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    await status(page, { online: true, pending: 0 });
  });

  const content = "sha256:" + createHash("sha256").update(readFileSync(fixture)).digest("hex");
  assert.equal(queued.content_id, content);
  await waitFor(async () => {
    assert.deepEqual((await home(bookPath)).state.position, queued);
    return true;
  }, "The home server did not receive the exact queued Android position.");
  await stop(mac);
  assert.equal(await startMac(book), pin, "The native restart changed the HTTPS identity.");
  assert.deepEqual((await home(bookPath)).state.position, queued);
  run(readerHelper, [String(mac.pid), "", "", "sync-pdf"], { timeout: 45000 });
  const returned = await waitFor(async () => {
    const { position } = (await home(bookPath)).state;
    return position?.page === 1 && position;
  }, "Native macOS did not save its page change to the owner profile.");
  assert.equal(returned.content_id, content);

  shell("am", "force-stop", packageName);
  launchAndroid();
  await usingAndroid(async (page) => {
    await openOnAndroid(page, book);
    await delay(900);
    await pageNumber(page, 1);
    const actual = await page.evaluate(async (path) => {
      const cached = await (await fetch("/api/v1" + path + "?device=true", { cache: "no-store" })).json();
      return cached.state?.position;
    }, bookPath);
    assert.deepEqual(actual, returned, "Android did not retain the macOS position after its cold open.");
    await status(page, { online: true, pending: 0 });
    assert.deepEqual((await home(bookPath)).state.position, returned, "Android reverted the home position.");
  });
  await stop(mac);
  run(cli, ["verify", "--data", profile]);
  console.log("Native sync PASS: Android offline page → cold macOS → cold Android, preserving the PDF identity and owner key.");
} finally {
  try {
    await cleanup();
  } finally {
    process.off("SIGINT", interruptINT);
    process.off("SIGTERM", interruptTERM);
  }
}
