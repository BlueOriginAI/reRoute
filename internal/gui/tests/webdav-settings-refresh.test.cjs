// Settings no longer owns sync or backup. Old links and saved tab choices
// return to a supported Settings section without reading the legacy APIs.
// Account cloud sync and file operations are covered by account-cloud-sync.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { openPart, watchSettingsReads, settingsDrawn } = require("./reader.cjs");

const assets = path.resolve(__dirname, "../assets");
const tabs = ["account", "general", "usage", "network", "models", "privacy", "otel", "about"];

function serve(lang, reads) {
  const settings = { lang, theme: "light", visionModels: [], imageGenModels: [] };
  return async (route) => {
    const pathname = new URL(route.request().url()).pathname;
    const json = (data) => route.fulfill({ json: data });
    if (pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:${JSON.stringify(lang)},theme:"light",web:false};` });
    if (pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (pathname.startsWith("/api/")) {
      reads.push(pathname);
      if (pathname === "/api/state" || pathname === "/api/sync") return json({ agents: [], profiles: [], settings });
      if (pathname === "/api/settings") return json(settings);
      if (pathname === "/api/providers") return json({ providers: [], gateway: {} });
      if (pathname === "/api/usage/quotas") return json([]);
      if (pathname === "/api/groups") return json({ groups: [], models: [] });
      if (pathname === "/api/plugins") return json({ plugins: [] });
      return json({});
    }
    const file = path.join(assets, pathname === "/" ? "index.html" : pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    return route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(`${engine}: Settings has no legacy sync or backup surface`, async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    for (const lang of ["en", "zh", "zh-TW", "ja", "de"]) for (const width of [900, 440]) {
      await t.test(`${lang} ${width}px: old links, saved choices and refresh`, async () => {
        const context = await browser.newContext({ viewport: { width, height: 700 }, reducedMotion: "reduce" });
        try {
          // As left by an older release, before the Sync section was removed.
          await context.addInitScript(() => localStorage.setItem("reroute.settingsTab", "sync"));
          const page = await context.newPage();
          page.setDefaultTimeout(5000);
          const reads = [], errors = [];
          page.on("pageerror", (e) => errors.push(e.message));
          await page.route("**/*", serve(lang, reads));
          await watchSettingsReads(page);
          for (const query of ["?view=settings&tab=sync", "?view=settings"]) {
            await page.goto("http://reroute.test/" + query);
            await settingsDrawn(page);
            assert.equal(await page.locator("#setPage-account").isVisible(), true, "an obsolete tab or plain Settings opens Account");
            assert.equal(new URL(page.url()).searchParams.get("tab"), "account");
            for (const tab of tabs) {
              await openPart(page, tab);
              await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
              assert.equal(await page.locator("#setPage-" + tab).isVisible(), true, tab);
            }
            assert.equal(await page.locator("#setTab-sync, #setPage-sync, #syncList, .nav-s[data-of=setTab-sync]").count(), 0, "no sync section or sidebar entry");
            assert.equal(await page.locator("#view-settings .sync-form, #view-settings input[type=file]").count(), 0, "no legacy sync or backup forms");
            assert.equal(await page.locator("#view-settings").getByText(/WebDAV|S3 sync|GitHub sync/).count(), 0, "no legacy storage options");
            const focused = page.waitForResponse((r) => new URL(r.url()).pathname === "/api/settings");
            await page.evaluate(() => window.dispatchEvent(new Event("focus")));
            await focused;
            await settingsDrawn(page);
            const read = page.waitForResponse((r) => new URL(r.url()).pathname === "/api/sync");
            await page.locator("#sync").click();
            await read;
            await settingsDrawn(page);
            assert.deepEqual(reads.filter((p) => /^\/api\/(?:davsync|backup)(?:\/|$)/.test(p)), [], "Settings never calls legacy sync or backup APIs");
            assert.deepEqual(errors, []);
          }
        } finally {
          await context.close();
        }
      });
    }
  });
}
