// Run with Node's test runner and Playwright on the module path; see README.md.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { openPart, reach } = require("./reader.cjs");

const assets = path.resolve(__dirname, "../assets");

const want = {
  en: { off: "Off", note: "Active account · Gemini 5h", two: "2 shown" },
  zh: { off: "关闭", note: "当前账号 · Gemini 5 小时", two: "已选 2 项" },
  "zh-TW": { off: "關閉", note: "目前帳號 · Gemini 5 小時", two: "已選 2 項" },
  ja: { off: "オフ", note: "使用中のアカウント · Gemini 5時間", two: "2 件を表示" },
  de: { off: "Aus", note: "Aktives Konto · Gemini 5h", two: "2 angezeigt" },
};

const quotas = [
  { provider: "codex", name: "Codex", icon: "codex-color", user: "x@y.z", plan: "Plus", windows: [{ name: "5-hour", used: 8 }] },
];

function server(lang, posts, over = {}, cards = quotas) {
  let cur = {
    theme: "light", lang, tray: "panel", quotaLeft: true, currency: "usd",
    dock: false, dockWindow: false, proxy: "", redact: false, redactPersonal: false, redactWords: [],
    codexWarmup: "", claudeWarmup: "", codexWarmAt: "", claudeWarmAt: "", workbuddyCheckin: false, noStats: false,
    trayUsage: "", trayUsages: [], trayUsageEvery: 3, vision: "", imageGen: "",
    version: "0.1.400", dir: "~/.config/reroute", gateway: "http://127.0.0.1:3425",
    proxyNow: "none", proxySource: "none", login: false, antigravityAgent: true,
    visionModels: [], imageGenModels: [], workbuddyCheckins: [], lanURLs: [],
    fx: { rate: 7.2, at: new Date().toISOString(), stale: false },
    ...over,
  };
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:false};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" }, fx: cur.fx });
    if (url.pathname === "/api/settings") {
      if (req.method() === "POST") {
        const body = req.postDataJSON();
        posts.push(body);
        cur = { ...cur, ...body, trayUsage: (body.trayUsages || [])[0] || "" };
      }
      return json(cur);
    }
    if (url.pathname === "/api/usage/quotas") return json(cards);
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of (process.env.LANGS ? process.env.LANGS.split(",") : Object.keys(want))) {
    test(`${engine} ${lang}: Antigravity Gemini 5h menu bar picker option`, async (t) => {
      const w = want[lang];
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch(process.env.CHROMIUM_EXECUTABLE ? { executablePath: process.env.CHROMIUM_EXECUTABLE } : { channel: "chromium" }));
      t.after(() => browser.close());

      for (const width of [1100, 420]) {
        await t.test(`${width} wide`, async () => {
          const errors = [], posts = [];
          const context = await browser.newContext({ viewport: { width, height: 560 }, reducedMotion: "reduce" });
          const page = await context.newPage();
          page.setDefaultTimeout(5000);
          page.on("pageerror", (e) => errors.push(e.message));
          await page.route("**/*", server(lang, posts, { antigravityAgent: true }, []));

          await page.goto("http://reroute.test/?view=usage");
          await page.locator("#prefs").click();
          await openPart(page, "usage");
          const pill = page.locator("#trayUsagePick button");
          await pill.waitFor();
          await reach(page, pill);
          const before = await page.locator("#view-settings").evaluate((v) => v.scrollTop);

          // Even with zero provider quotas, Antigravity appears and replaces "No subscriptions yet".
          await pill.click();
          const menu = page.locator(".proto-menu");
          await menu.waitFor();
          const names = (await menu.locator(".pm-name").allTextContents()).map((s) => s.trim());
          assert.equal(names.includes("Antigravity"), true, `expected Antigravity in ${names}`);
          assert.equal(names.includes("No subscriptions yet"), false, `unexpected empty placeholder in ${names}`);
          const agRow = menu.locator(".pm-item").filter({ hasText: "Antigravity" });
          assert.equal(await agRow.locator(".pm-note").textContent(), w.note);
          assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true, "no sideways scroll");

          await agRow.click();
          await page.keyboard.press("Escape");
          await page.waitForFunction(() => document.querySelector("#trayUsagePick button").textContent.trim() === "Antigravity");
          assert.deepEqual(posts.at(-1).trayUsages, ["agent:antigravity:gemini5h"]);

          // Persists across reload.
          await page.reload();
          await page.locator("#prefs").click();
          await openPart(page, "usage");
          await page.waitForFunction(() => document.querySelector("#trayUsagePick button").textContent.trim() === "Antigravity");
          assert.equal(await page.locator("#view-settings").evaluate((v) => v.scrollTop) >= 0, true);
          if (width === 1100) assert.equal(before >= 0, true);
          assert.deepEqual(errors, []);
          await context.close();
        });
      }

      // Mixed selection with a provider subscription & hidden when antigravityAgent is false.
      {
        const errors = [], posts = [];
        const context = await browser.newContext({ viewport: { width: 1100, height: 560 }, reducedMotion: "reduce" });
        const page = await context.newPage();
        page.setDefaultTimeout(5000);
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", server(lang, posts, { antigravityAgent: true }));

        await page.goto("http://reroute.test/?view=usage");
        await page.locator("#prefs").click();
        await openPart(page, "usage");
        const pill = page.locator("#trayUsagePick button");
        await pill.waitFor();
        await pill.evaluate((b) => b.click());
        const menu = page.locator(".proto-menu");
        await menu.waitFor();
        await menu.locator(".pm-item").filter({ hasText: "Codex" }).click();
        await menu.locator(".pm-item").filter({ hasText: "Antigravity" }).click();
        await page.keyboard.press("Escape");
        await page.waitForFunction((s) => document.querySelector("#trayUsagePick button").textContent.trim() === s, w.two);
        assert.deepEqual(posts.at(-1).trayUsages, ["codex|x@y.z", "agent:antigravity:gemini5h"]);
        assert.deepEqual(errors, []);
        await context.close();
      }
      {
        const errors = [], posts = [];
        const context = await browser.newContext({ viewport: { width: 1100, height: 560 }, reducedMotion: "reduce" });
        const page = await context.newPage();
        page.setDefaultTimeout(5000);
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", server(lang, posts, { antigravityAgent: false }));

        await page.goto("http://reroute.test/?view=usage");
        await page.locator("#prefs").click();
        await openPart(page, "usage");
        const pill = page.locator("#trayUsagePick button");
        await pill.waitFor();
        await pill.evaluate((b) => b.click());
        const menu = page.locator(".proto-menu");
        await menu.waitFor();
        const names = (await menu.locator(".pm-name").allTextContents()).map((s) => s.trim());
        assert.equal(names.includes("Antigravity"), false, `unexpected Antigravity when absent: ${names}`);
        assert.deepEqual(errors, []);
        await context.close();
      }
    });
  }
}
