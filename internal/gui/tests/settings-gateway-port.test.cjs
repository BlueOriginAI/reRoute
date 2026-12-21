// Run with Node's test runner and Playwright on the module path; see README.md.
// The Settings page's Gateway address field shows the port the gateway is
// on: the default one when Settings sets none, the one it sets, and
// REROUTE_ADDR's whole address where that sets it. A number of the page's own
// showed 3425 there while the gateway listened on the default 8787, so the
// row named one port and "Now …" the other.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");

// base is what the Settings page reads besides the port: the values a real
// reroute answers with, one never reached here.
const base = {
  theme: "light", lang: "en", tray: "panel", currency: "usd", textSize: 100,
  proxyNow: "", proxySource: "none", trayUsageEvery: 3, version: "test", dir: "/test",
  builtins: [], lanURLs: [], visionModels: [], imageGenModels: [], workbuddyCheckins: [],
  fx: { rate: 7.2, at: new Date().toISOString(), stale: false },
};

function server(settings) {
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = ${JSON.stringify({ lang: "en", theme: "light", web: true })};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang: "en", theme: "light" } });
    if (url.pathname === "/api/settings") return json({ ...base, ...settings() });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const type = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    return route.fulfill({ body: await fs.readFile(file), contentType: type });
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(`${engine}: the Gateway address field shows the port the gateway is on`, async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    const context = await browser.newContext({ viewport: { width: 1100, height: 760 }, reducedMotion: "reduce" });
    const page = await context.newPage();
    page.setDefaultTimeout(4000);
    const errors = [];
    page.on("pageerror", (e) => errors.push(e.message));

    let seen = {};
    await page.route("**/*", server(() => seen));
    const open = async (settings) => {
      seen = settings;
      await page.goto("http://reroute.test/?view=settings&tab=network");
      const field = page.locator("#portList input.gateway-port");
      await field.waitFor();
      return field;
    };

    // no port of its own: the default, 8787, and not one of the page's
    let field = await open({ defaultPort: 8787, gateway: "http://127.0.0.1:8787" });
    assert.equal(await field.inputValue(), "8787", "the field shows the gateway's default port");
    assert.equal(await field.isDisabled(), false);
    const sub = await page.locator("#portList .sub").textContent();
    assert.match(sub, /127\.0\.0\.1:8787/, "the row and its address name one port");

    // a port of its own: that one, the default left for a Settings that
    // sets none again
    field = await open({ port: 9123, defaultPort: 8787, gateway: "http://127.0.0.1:9123" });
    assert.equal(await field.inputValue(), "9123");
    assert.equal(await field.getAttribute("placeholder"), "8787", "the default is what an empty field means");

    // REROUTE_ADDR sets the whole address: the field shows it, off
    field = await open({ addrEnv: "0.0.0.0:8787", defaultPort: 8787, gateway: "http://127.0.0.1:8787" });
    assert.equal(await field.inputValue(), "0.0.0.0:8787");
    assert.equal(await field.isDisabled(), true);

    assert.deepEqual(errors, [], "the page draws without a script error");
  });
}
