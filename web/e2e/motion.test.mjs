import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";
import { test } from "node:test";
import { chromium } from "playwright";

const stylesheet = fileURLToPath(new URL("../static/app.css", import.meta.url));

async function motionFixture(browser, options) {
  const page = await browser.newPage(options);
  await page.setContent(`<div class="app-shell reader-focus"><div class="catalog-scroll catalog-enter">
    <div></div><h2>Каталог</h2><div class="book-grid"><div class="book-card">Книга</div></div>
    <div class="catalog-placeholder" aria-hidden="true"><span class="skeleton"></span></div>
    <div class="progress-track indeterminate"><span></span></div>
    </div><div class="reader-focus-hint">Коснитесь страницы, чтобы вернуть интерфейс</div></div>
    <div id="layer"><div class="modal-backdrop"><div class="modal">Настройки</div></div></div>`);
  await page.addStyleTag({ path: stylesheet });
  return page;
}

test("browser-motion На сенсорном экране фон и списки статичны, индикатор продолжает работать", async (t) => {
  const browser = await chromium.launch({ executablePath: process.env.LIBRESHELF_CHROME_EXECUTABLE });
  t.after(() => browser.close());
  const desktop = await motionFixture(browser);
  const touch = await motionFixture(browser, { isMobile: true, hasTouch: true, viewport: { width: 400, height: 800 } });
  const styles = (page) => page.evaluate(() => ({
    result: getComputedStyle(document.querySelector(".book-grid")).animationName,
    loading: getComputedStyle(document.querySelector(".catalog-placeholder")).animationName,
    card: getComputedStyle(document.querySelector(".book-card")).transitionDuration,
    backdrop: getComputedStyle(document.querySelector(".modal-backdrop")).backdropFilter,
    progress: getComputedStyle(document.querySelector(".progress-track > span")).animationName,
  }));
  assert.equal(await touch.evaluate(() => matchMedia("(pointer: coarse)").matches), true);
  assert.deepEqual(await styles(touch), { result: "none", loading: "none", card: "0s", backdrop: "none", progress: "indeterminate" });
  assert.deepEqual(await styles(desktop), { result: "catalog-enter", loading: "catalog-placeholder-pulse", card: "0.15s, 0.15s", backdrop: "blur(4px)", progress: "indeterminate" });
});

test("browser-motion Подсказка исчезает без плавного затухания на E-Ink и при уменьшении движения", async (t) => {
  const browser = await chromium.launch({ executablePath: process.env.LIBRESHELF_CHROME_EXECUTABLE });
  t.after(() => browser.close());
  const page = await motionFixture(browser);
  const hint = page.locator(".reader-focus-hint");
  for (const mode of ["theme", "settings", "system"]) {
    await page.evaluate((mode) => {
      document.documentElement.dataset.theme = mode === "theme" ? "eink" : "graphite";
      document.documentElement.dataset.reduceMotion = String(mode === "settings");
      document.querySelector(".reader-focus-hint").replaceWith(document.querySelector(".reader-focus-hint").cloneNode(true));
    }, mode);
    await page.emulateMedia({ reducedMotion: mode === "system" ? "reduce" : "no-preference" });
    const opacity = await hint.evaluate((element) => {
      const animation = element.getAnimations()[0];
      if (!animation) return [getComputedStyle(element).opacity];
      animation.pause();
      animation.currentTime = 1900;
      const during = getComputedStyle(element).opacity;
      animation.currentTime = 2100;
      const after = getComputedStyle(element).opacity;
      animation.finish();
      return [during, after, getComputedStyle(element).opacity];
    });
    assert.deepEqual(opacity, ["1", "0", "0"], mode);
  }
});
