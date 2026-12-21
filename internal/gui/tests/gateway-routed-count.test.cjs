// Run with Node's test runner and Playwright on the module path; see README.md.
// The Gateway card counts the agents it routes: those whose config points
// here, and those its recent calls name — an agent sent here by hand (an
// ANTHROPIC_BASE_URL, a key of another computer) is routed all the same.
// English and Chinese, both engines; no backend.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");

function server(lang, calls) {
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true,gateway:true};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" } });
    if (url.pathname === "/api/providers") return json({ providers: [{ id: "relay", name: "Relay", on: true, models: ["m1"], agents: [] }], agents: [], presets: [], excluded: [],
      gateway: { url: "http://127.0.0.1:3425", lan: false, running: true, mine: true, window: true, models: 1, calls, groups: [], archive: {} } });
    if (url.pathname === "/api/groups") return json({ groups: [], models: [{ id: "relay/m1", name: "m1", providerName: "Relay", icon: "generic" }], pools: [] });
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/window/fit") return route.fulfill({ status: 204 });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); }
    catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

const W = {
  en: { one: "1 agent routed through it", none: "no agent routed through it yet" },
  zh: { one: "1 个 Agent 经由此路由", none: "尚无 Agent 经由此路由" },
};
const call = (id, agent) => ({ id, time: new Date().toISOString(), agent, model: "relay/m1", provider: "relay", status: 200, ms: 10 });

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    test(`${engine} ${lang}: the card counts an agent its calls name`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      t.after(() => browser.close());
      const page = await browser.newPage({ viewport: { width: 1100, height: 760 }, reducedMotion: "reduce" });
      page.setDefaultTimeout(5000);
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));
      await page.route("**/*", server(lang, [call(1, "claude-code")]));
      await page.goto("http://reroute.test/?view=gateway");
      const sub = page.locator("#gateway .sub");
      await sub.waitFor();
      assert.equal((await sub.textContent()).includes(W[lang].one), true, await sub.textContent());
      assert.deepEqual(errors, []);
    });

    test(`${engine} ${lang}: with no call and no config, it says so`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      t.after(() => browser.close());
      const page = await browser.newPage({ viewport: { width: 1100, height: 760 }, reducedMotion: "reduce" });
      page.setDefaultTimeout(5000);
      await page.route("**/*", server(lang, []));
      await page.goto("http://reroute.test/?view=gateway");
      const sub = page.locator("#gateway .sub");
      await sub.waitFor();
      assert.equal((await sub.textContent()).includes(W[lang].none), true, await sub.textContent());
    });
  }
}
