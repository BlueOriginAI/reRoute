// Run with Node's test runner and Playwright on the module path; see README.md.
// The tray panel's pin, the Routing tab's own: pinned, the card stays over the
// windows the user goes to (pinned and panelHides in app.go), the panel is that
// tab's normal summary and stage, blocking clicks behind it, and a small pin in its
// corner is hidden: the native tray icon restores interaction. The main window has no pin.
// Chromium and WebKit, no backend, the API is faked here.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const OFF = "Keep this card on top while you work in other windows";

// a request under way, and one answered, so the Routing tab draws its stage
const relay = { id: "relay:team", provider: "relay", name: "Relay", icon: "minimax-color", kind: "key", who: "team", model: "gpt-6-sol" };
const route = (id, done) => ({
  id, seq: id, time: new Date().toISOString(), agent: "codex", model: `relay/m-${id}`, provider: "relay", order: [relay],
  tries: [{ id: relay.id, model: "gpt-6-sol", start: new Date().toISOString(), done, status: done ? 200 : 0, ms: done ? 900 : 0 }],
  done, status: done ? 200 : 0, ms: done ? 900 : 0,
});

function serve(lang, calls, panelPinned = false, idle = false) {
  const settings = { lang, theme: "light" };
  const state = { agents: [{ id: "codex", name: "Codex", icon: "claudecode-color", path: "/test/config.toml", fields: [] }], profiles: [], settings };
  return async (r) => {
    const url = new URL(r.request().url());
    const json = (data) => r.fulfill({ json: data });
    if (url.pathname === "/boot.js") return r.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true,panelPinned:true,panelPinned:${panelPinned}};` });
    if (url.pathname === "/wails/runtime.js") return r.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json(state);
    if (url.pathname === "/api/gateway/trace") {
      const paused = typeof idle === "function" ? idle() : idle;
      return json({ mine: true, now: new Date().toISOString(), seq: 2, ids: paused ? [] : [1, 2], totals: { requests: 2 }, routes: paused ? [] : [route(1, true), route(2, false)] });
    }
    if (url.pathname === "/api/gateway/history") return json({ cut: false, days: [], routes: [] });
    if (url.pathname === "/api/usage") return json({ calls: 2, input: 1000, output: 200, series: [] });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/groups") return json({ groups: [] });
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true } });
    if (url.pathname.startsWith("/api/window/")) {
      calls.push(url.pathname + url.search);
      return r.fulfill({ status: 204 });
    }
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await r.fulfill({ body: await fs.readFile(file), contentType });
  };
}

// A removed feature must not be restored by an old saved boot preference.
for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh", "zh-TW", "ja", "de"]) {
    test(`${engine} ${lang}: routing remains available without Pin controls`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: process.env.PLAYWRIGHT_CHANNEL || "chromium" }));
      t.after(() => browser.close());
      const page = await browser.newPage({ viewport: { width: 440, height: 620 } }), calls = [], errors = [];
      page.on("pageerror", e => errors.push(e.message));
      await page.addInitScript(() => { localStorage.setItem("reroute.panelTab", "routing"); });
      await page.route("**/*", serve(lang, calls));
      await page.goto("http://reroute.test/?mode=panel");
      await page.locator("#panelRouting .pr-stage").waitFor();
      assert.equal(await page.locator("#pin, #pinExit").count(), 0);
      assert.equal(await page.evaluate(() => document.body.classList.contains("pinned")), false);
      assert.equal(await page.locator("#ptabs").isVisible(), true);
      assert.equal(calls.some(c => c.startsWith("/api/window/pin")), false);
      assert.deepEqual(errors, []);
    });
  }
}
