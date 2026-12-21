// Run with Node's test runner and Playwright on the module path; see README.md.
// Desktop navigation stays in the sidebar, including old saved top layouts.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
function serve(lang, web = false) {
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = ${JSON.stringify({ lang, theme: "light", web })};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" } });
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { url: "http://127.0.0.1:3425", running: true, window: true } });
    if (url.pathname === "/api/groups") return json({ groups: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}
const frame = (page) => page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
async function sidebar(page) {
  assert.ok(await page.locator("#side .side-scroll #nav").isVisible(), "navigation stays in the sidebar");
  assert.equal(await page.locator(".top #nav").count(), 0, "no desktop header tabs");
  assert.equal(await page.locator("#sideToggle").count(), 0, "no layout switch");
  assert.ok(await page.locator("#crumb").isVisible());
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth), "no horizontal page overflow");
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(`${engine}: sidebar is the only desktop layout`, async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    for (const lang of ["en", "zh", "zh-TW", "ja", "de"]) for (const saved of ["", "top", "side"]) await t.test(`${lang}, saved ${saved || "default"}`, async (t) => {
      const context = await browser.newContext({ viewport: { width: 900, height: 760 }, reducedMotion: "reduce" });
      t.after(() => context.close());
      await context.addInitScript((saved) => {
        if (saved) localStorage.setItem("reroute.navLayout", saved);
      }, saved);
      const page = await context.newPage();
      page.setDefaultTimeout(5000);
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));
      await page.route("**/*", serve(lang));
      await page.goto("http://reroute.test/");
      await page.waitForSelector("#nav button.on");
      await sidebar(page);
      for (const width of [640, 1023, 1024, 1280]) {
        await page.setViewportSize({ width, height: 760 });
        await frame(page);
        await sidebar(page);
      }
      for (const key of ["Control+Meta+KeyS", "Control+Shift+KeyS"]) {
        await page.keyboard.press(key);
        await frame(page);
        await sidebar(page);
      }
      await page.reload();
      await page.waitForSelector("#nav button.on");
      await sidebar(page);
      await page.locator('#nav button[data-view="providers"]').click();
      assert.ok(await page.locator("#view-providers").isVisible());
      await page.locator("#prefs").click();
      await page.locator("#side .nav-sub:not(.leaving) .nav-s").first().waitFor();
      assert.deepEqual(errors, []);
    });
    await t.test("header tabs never flash while app.js is loading", async (t) => {
      const context = await browser.newContext({ viewport: { width: 900, height: 760 } });
      t.after(() => context.close());
      const page = await context.newPage();
      await page.route("**/*", serve("en"));
      let release;
      const held = new Promise((resolve) => { release = resolve; });
      t.after(() => release());
      await page.route("**/app.js*", async (route) => { await held; await route.fallback(); });
      await page.goto("http://reroute.test/", { waitUntil: "commit" });
      await page.locator(".top #nav").waitFor({ state: "attached" });
      assert.equal(await page.locator(".top #nav").isVisible(), false, "retired layout never paints");
      release();
      await page.locator("#side #nav").waitFor();
      await sidebar(page);
    });
    await t.test("phone web keeps its navigation and changes back at desktop width", async (t) => {
      const context = await browser.newContext({ viewport: { width: 390, height: 844 }, hasTouch: true });
      t.after(() => context.close());
      const page = await context.newPage();
      await page.route("**/*", serve("zh", true));
      await page.goto("http://reroute.test/");
      await page.waitForSelector("#nav button.on");
      assert.equal(await page.locator("#side").isVisible(), false);
      assert.ok(await page.locator(".top #nav").isVisible());
      await page.setViewportSize({ width: 1280, height: 844 });
      await page.locator("#side #nav").waitFor();
      await sidebar(page);
      await page.setViewportSize({ width: 390, height: 844 });
      await page.locator(".top #nav").waitFor();
      assert.equal(await page.locator("#side").isVisible(), false);
    });
  });
}
