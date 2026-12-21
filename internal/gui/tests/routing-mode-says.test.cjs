// Run with Node's test runner and Playwright on the module path; see README.md.
// The Routing page's chip said Smart for every request (xczzhh on X: "我的一直是smart，也改不了").
// The chip and the Accounts and keys heading name how a route routes where that can be
// changed: a group's routing, or a provider over two or more accounts or keys (a pool).
// A provider with only one on has nothing to route: the chip is hidden and the mode
// paragraph says how to get one, naming the Providers page's Several accounts or keys,
// which is where that routing is set. Neither is a way anywhere: the pools are on the
// Providers page, not this one. In every language, both engines, wide and narrow.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const now = new Date();
const ago = (minutes) => new Date(now.getTime() - minutes * 60e3).toISOString();
const key = (provider, who) => ({ id: provider + "#" + who, provider, name: provider === "relay" ? "Relay" : "Solo", who, kind: "key", model: "gpt-6-astra", routing: "" });

const scenes = {
  lone: { order: [key("solo", "solo-a")], pools: [], groups: [{ id: "g0", name: "Filler", routing: "", members: ["relay/gpt-6-astra"], ready: true, memberInfo: [{ id: "relay/gpt-6-astra", ready: true }], offers: [], shared: [] }] },
  pooled: {
    order: [key("relay", "relay-a"), key("relay", "relay-b")],
    pools: [{ provider: "relay", name: "Relay", icon: "generic", kind: "key", who: ["relay-a", "relay-b"], routing: "", affinity: "" }],
    groups: [],
  },
};

function serve(lang, scene) {
  const s = scenes[scene];
  const route = {
    id: 1, seq: 1, time: ago(1), agent: "codex", model: "gpt-6-astra", provider: s.order[0].provider, done: true, status: 200, ms: 900, tokens: 1200,
    order: s.order, tries: [{ id: s.order[0].id, model: "gpt-6-astra", start: ago(1), done: true, status: 200, ms: 900 }],
  };
  return async (request) => {
    const url = new URL(request.request().url());
    const json = (data) => request.fulfill({ json: data });
    if (url.pathname === "/boot.js") return request.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/wails/runtime.js") return request.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json({ agents: [{ id: "codex", name: "Codex", path: "/test/config.toml", fields: [] }], profiles: [], settings: { lang, theme: "light" } });
    if (url.pathname === "/api/gateway/trace") {
      if (url.searchParams.get("wait")) return new Promise(() => {}); // nothing more comes
      return json({ mine: true, now: now.toISOString(), seq: 1, totals: { requests: 1 }, routes: [route] });
    }
    if (url.pathname === "/api/gateway/history") return json({ cut: false, days: [], routes: [] });
    if (url.pathname === "/api/groups") return json({ models: [{ id: "relay/gpt-6-astra", name: "gpt-6-astra", providerName: "Relay", icon: "generic" }], groups: s.groups, pools: s.pools });
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true } });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await request.fulfill({ body: await fs.readFile(file), contentType });
  };
}

// the words, as each language says them
const lone = {
  en: "Only one account or key is on for this, so routing has nothing to choose between. Turn on a second in the provider's editor; how it routes is set under Several accounts or keys on the Providers page.",
  zh: "这里只开了一个账号或 Key，路由没有可选的。在供应商的编辑页再开一个，路由方式就在供应商页底部的「多账号 / 多 Key」里设置。",
  "zh-TW": "這裡只開了一個帳號或 Key，路由沒有可選的。在供應商的編輯頁再開一個，路由方式就在供應商頁底部的「多帳號 / 多 Key」裡設定。",
  ja: "有効なアカウントやキーが 1 つだけなので、ルーティングに選択肢はありません。プロバイダの編集画面で 2 つ目を有効にすると、ルーティングはプロバイダページ下部の「複数のアカウントやキー」で設定できます。",
  de: "Hier ist nur ein Konto oder Schlüssel aktiv, also hat die Weiterleitung keine Wahl. Aktiviere im Editor des Anbieters ein zweites; wie weitergeleitet wird, legst du dann auf der Anbieterseite unten unter „Mehrere Konten oder Schlüssel“ fest.",
};
const smart = { en: "Smart", zh: "智能", "zh-TW": "智慧", ja: "スマート", de: "Intelligent" };

async function open(engine, lang, scene, width, t) {
  const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
  t.after(() => browser.close());
  const page = await browser.newPage({ viewport: { width, height: 700 }, reducedMotion: "reduce" });
  page.setDefaultTimeout(5000);
  const errors = [];
  page.on("pageerror", (error) => errors.push(error.message));
  await page.route("**/*", serve(lang, scene));
  const groupsIn = page.waitForResponse((r) => new URL(r.url()).pathname === "/api/groups");
  await page.goto("http://reroute.test/?view=routing");
  const req = page.locator(".rt-req").first();
  await req.waitFor();
  if (await req.getAttribute("aria-pressed") !== "true") await req.click();
  await groupsIn;
  return { page, errors };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh", "zh-TW", "ja", "de"]) {
    for (const width of [1100, 420]) {
      test(`${engine} ${lang} ${width}px: one key on has no routing to name, and says where to set one`, async (t) => {
        const { page, errors } = await open(engine, lang, "lone", width, t);
        await page.waitForFunction((s) => document.querySelector(".rt-mode")?.textContent.trim() === s, lone[lang]);
        assert.equal(await page.locator(".rt-hub i").isHidden(), true, "the chip names no routing");
        assert.equal((await page.locator(".rt-mode").textContent()).trim(), lone[lang]);
        await page.locator(".rt-prov").first().waitFor();
        assert.equal((await page.locator(".rt-prov").first().innerText()).trim(), "Solo", "the heading names no routing");
        assert.equal(await page.locator(".rt-go").count(), 0, "nothing here leads to where routing is set");
        assert.deepEqual(errors, []);
      });

      test(`${engine} ${lang} ${width}px: a provider routing over several keys names its routing`, async (t) => {
        const { page, errors } = await open(engine, lang, "pooled", width, t);
        const chip = page.locator(".rt-hub i");
        await chip.waitFor();
        assert.equal((await chip.textContent()).trim(), smart[lang]);
        assert.equal(await chip.getAttribute("role"), null, "the chip is not a way anywhere");
        assert.notEqual((await page.locator(".rt-mode").textContent()).trim(), lone[lang]);
        // the heading names it too, as plain text
        const head = page.locator(".rt-prov > span:not(.ic)");
        await head.waitFor();
        assert.equal((await head.textContent()).trim(), smart[lang]);
        assert.equal(await head.getAttribute("data-go"), null);
        assert.equal(await page.locator(".rt-go").count(), 0);
        // nothing is drawn wider than the window
        assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
        assert.deepEqual(errors, []);
      });
    }
  }
}
