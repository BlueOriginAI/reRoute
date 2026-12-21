// Run with Node's test runner and Playwright on the module path; see README.md.
// The sidebar stays visible across window widths and text sizes. The
// breadcrumb and Update button must not overlap, even in a narrow window.
// Chromium and WebKit, English and Chinese; the API is faked here.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");

function server(lang) {
  return async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:false};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return route.fulfill({ json: { agents: [], profiles: [], settings: { lang, theme: "light" } } });
    if (url.pathname === "/api/update") return route.fulfill({ json: { state: "ready", version: "0.1.590", latest: "0.1.592" } });
    if (url.pathname === "/api/providers") return route.fulfill({ json: { providers: [], presets: [], excluded: [], gateway: { running: true, window: true } } });
    if (url.pathname === "/api/groups") return route.fulfill({ json: { groups: [] } });
    if (url.pathname === "/api/plugins") return route.fulfill({ json: { plugins: [] } });
    if (url.pathname.startsWith("/api/")) return route.fulfill({ json: {} });
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

const settled = (page) => page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
const header = (page) => page.evaluate(() => {
  const top = document.querySelector(".top"), r = top.getBoundingClientRect();
  const n = document.querySelector("#crumb").getBoundingClientRect(), a = document.querySelector(".actions").getBoundingClientRect();
  return {
    update: !document.querySelector("#update").hidden,
    sidebar: document.querySelector("#side #nav") !== null,
    left: n.left - r.left, right: a.left - n.right,
  };
});

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(engine + ": the sidebar header fits at every text size", async (t) => {
    assert(["chromium", "webkit"].includes(engine), "BROWSER must be chromium or webkit");
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    const errors = [];
    t.after(async () => {
      if (errors.length) console.log(errors);
      await browser.close();
    });
    for (const lang of ["zh", "en"]) for (const zoom of [1, 1.1, 1.25]) {
      await t.test(`${lang} at ${Math.round(zoom * 100)}%`, async () => {
        const ctx = await browser.newContext({ viewport: { width: Math.round(1100 / zoom), height: 600 }, deviceScaleFactor: zoom });
        await ctx.addInitScript(() => { Object.defineProperty(Navigator.prototype, "platform", { get: () => "Win32" }); });
        const page = await ctx.newPage();
        page.on("pageerror", (e) => errors.push(e.stack));
        await page.route("**/*", server(lang));
        await page.goto("http://reroute.test/");
        await page.waitForSelector("#nav button.on");
        await page.waitForFunction(() => !document.querySelector("#update").hidden);
        for (let w = 1100; w >= 560; w -= 10) {
          await page.setViewportSize({ width: Math.round(w / zoom), height: 600 });
          await settled(page);
          const h = await header(page), at = `${w}pt: ${JSON.stringify(h)}`;
          assert(h.update, "the Update pill is up");
          assert(h.sidebar, "navigation stays in the sidebar at " + at);
          assert(h.left >= 0, "the breadcrumb runs off the header at " + at);
          assert(h.right >= 7.5, "the breadcrumb touches the buttons at " + at);
        }
        await ctx.close();
      });
    }
    assert.deepEqual(errors, []);
  });
}
