import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { randomBytes } from "node:crypto";
import { once } from "node:events";
import { mkdir, mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { test } from "node:test";
import { setTimeout as delay } from "node:timers/promises";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";

// Run on a private test interface in an isolated network namespace.
const ip = process.env.LIBRESHELF_TEST_LAN_IP;
const binary = process.env.LIBRESHELF_E2E_BINARY
  ? resolve(process.env.LIBRESHELF_E2E_BINARY)
  : fileURLToPath(new URL("../../bin/libreshelf", import.meta.url));

test("browser-lan-admin Guest access, admin sign-in, source policy and separate OPDS password", {
  skip: !ip, timeout: 60000,
}, async (t) => {
  const dir = await mkdtemp(join(tmpdir(), "foliowake-lan-"));
  const profile = join(dir, "profile"), hash = join(dir, "lan-admin.hash");
  const origin = "http://" + ip + ":17410";
  const password = randomBytes(20).toString("hex");
  t.after(() => rm(dir, { recursive: true, force: true }));
  await writeFile(hash, execFileSync(binary, ["lan-admin-password"], { input: password + "\n" }), { mode: 0o600 });
  for (const title of ["Ocean", "Жұлдыз"]) {
    const source = join(dir, title);
    await mkdir(source);
    await writeFile(join(source, title + ".txt"), title + "\n\nA page of text.");
    execFileSync(binary, ["import", "--data", profile, "--kind", "files", "--path", source], { stdio: "ignore" });
  }
  const server = spawn(binary, ["serve-mobile", "--data", profile, "--addr", ip + ":17410",
    "--lan-web", "--lan-admin-file", hash], { stdio: "ignore" });
  t.after(async () => {
    if (server.exitCode === null && server.signalCode === null) {
      const exit = once(server, "exit");
      server.kill();
      await exit;
    }
  });
  for (let n = 0; n < 100; ++n) {
    assert.equal(server.exitCode, null, "test server exited");
    if (await fetch(origin + "/api/v1/health").then(r => r.ok, () => false)) break;
    await delay(50);
  }
  const browser = await chromium.launch({ executablePath: process.env.LIBRESHELF_CHROME_EXECUTABLE, args: ["--no-proxy-server"] });
  t.after(() => browser.close());
  const action = name => '[data-action="' + name + '"]';
  for (const [locale, width, label] of [["en-US", 1366, "Sign in"], ["ru-RU", 390, "Войти"], ["kk-KZ", 320, "Кіру"]]) {
    const page = await browser.newPage({ locale, viewport: { width, height: 760 } });
    page.setDefaultTimeout(4500);
    const errors = [];
    page.on("pageerror", e => errors.push(e.message));
    page.on("request", req => {
      const path = new URL(req.url()).pathname;
      const headers = req.headers();
      if (headers.authorization) errors.push("Authorization on " + path);
      if (/^\/api\/v1\/(lan-admin\/session|lan-reader\/sources|opds-publication)$/.test(path)
          && headers["x-libreshelf-client"] !== "web") errors.push("Missing client header on " + path);
    });
    await page.addInitScript(() => sessionStorage.setItem("libreshelf.token", "unused-owner-token"));
    const fits = async () => assert.ok(await page.evaluate(() =>
      [document.documentElement, ...document.querySelectorAll(".lan-admin, .modal, .modal-body")].every(
        node => node.scrollWidth <= node.clientWidth + 1)), "horizontal overflow at " + width);
    await page.goto(origin);
    await page.click('.topnav [data-view="settings"]');
    await page.waitForSelector("#lan-admin-password");
    assert.equal(await page.textContent("#lan-admin-login [type=submit]"), label);
    assert.match(await page.textContent("#lan-admin-warning"), /HTTP.*DSM/);
    assert.equal(await page.evaluate(() => sessionStorage.getItem("libreshelf.token")), null);
    await fits();
    const login = async value => {
      await page.fill("#lan-admin-password", value);
      await page.click("#lan-admin-login [type=submit]");
    };
    if (width === 1366) {
      await login("incorrect-password");
      await page.waitForSelector(".lan-admin [role=alert]");
      assert.equal(await page.inputValue("#lan-admin-password"), "");
    }
    await login(password);
    await page.waitForSelector("#lan-admin-controls");
    await fits();
    const cookie = (await page.context().cookies()).find(c => c.name === "foliowake-lan-admin");
    assert.ok(cookie?.httpOnly && cookie.sameSite === "Strict");
    assert.ok(!await page.evaluate(value => JSON.stringify([sessionStorage, localStorage]).includes(value), password));
    await page.reload();
    await page.waitForSelector("#lan-admin-controls");
    if (width === 1366) {
      await page.click(action("lan-reader-policy"));
      const choices = page.locator("#modal-form [name=source]");
      await choices.first().waitFor();
      assert.equal(await choices.count(), 2);
      await choices.first().check();
      await choices.last().uncheck();
      await page.click("#modal-form [type=submit]");
      await page.locator("#modal-form").waitFor({ state: "hidden" });
    }
    await page.click(action("opds-publication"));
    await page.waitForSelector("#modal-form [name=source]");
    assert.equal(await page.locator("#modal-form [name=source]").count(), 1);
    await fits();
    if (width === 320) {
      await page.check("#modal-form [name=source]");
      await page.click("#modal-form [type=submit]");
      await page.waitForSelector("#opds-publication-password");
      assert.equal(await page.inputValue("#opds-publication-address"), origin + "/opds");
      assert.equal(await page.inputValue("#opds-publication-address-v2"), origin + "/opds/v2");
      const generated = await page.inputValue("#opds-publication-password");
      assert.ok(generated && generated !== password);
      const feed = () => fetch(origin + "/opds", { headers: {
        Authorization: "Basic " + Buffer.from("foliowake:" + generated).toString("base64"),
      } });
      assert.equal((await feed()).status, 200);
      await fits();
      await page.keyboard.press("Escape");
      await page.click(action("opds-publication"));
      await page.waitForSelector(action("opds-publication-revoke"));
      assert.equal(await page.locator("#opds-publication-password").count(), 0);
      await page.click(action("opds-publication-revoke"));
      await page.locator("#opds-publication-address").waitFor({ state: "hidden" });
      assert.notEqual((await feed()).status, 200);
    }
    await page.keyboard.press("Escape");
    if (width === 1366) {
      await page.route("**/api/v1/lan-admin/session", route => route.fulfill({
        json: { active: true, remaining_seconds: 1 },
      }), { times: 1 });
      await page.reload();
      await page.click(action("opds-publication"));
      await page.waitForSelector(".lan-admin-modal");
      await page.waitForSelector("#lan-admin-password");
      assert.equal(await page.locator(".lan-admin-modal").count(), 0);
      await page.reload();
      await page.waitForSelector("#lan-admin-controls");
    }
    if (width === 390) {
      await page.context().clearCookies();
      await page.click(action("lan-reader-policy"));
      await page.waitForSelector(".lan-admin [role=alert]");
    } else {
      await page.click(action("lan-admin-logout"));
    }
    await page.waitForSelector("#lan-admin-password");
    await page.reload();
    await page.waitForSelector("#lan-admin-password");
    assert.deepEqual(errors, []);
    await page.close();
  }
});
