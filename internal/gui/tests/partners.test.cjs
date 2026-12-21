// Run with Node's test runner and Playwright on the module path; see README.md.
// A partner (yetone: 合作伙伴) is a preset that pays to be listed: first in
// the add sheet's list it belongs to — its kind's (Vendors, Relays), or the
// Subscriptions for one that sells a plan (Kimi Code) — with the badge that
// says it is sponsored, and no list of its own. Who they are comes from
// remocode.cc through /api/providers (internal/provider/partners.go); one
// that names its languages is listed in those only, and its tagline, in the
// row's title and the editor, is its own in the page's language, else its
// English one. Searching finds one by its tagline, and one new is not
// marked: there is no add button dot. English, Simplified and Traditional
// Chinese, Japanese and German at 900px and 440px. The Kimi case uses the
// local feed's real regions; every request is handled by API fixtures.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { pathToFileURL } = require("node:url");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");

const partner = (id, name, kind, extra = {}) => ({ id, name, icon: "generic", kind, sponsored: true, partner: true, chat: `https://api.${id}.example.com/v1`, ...extra });
const partners = [
  partner("kimi", "Kimi Code", "vendor", { section: "subscriptions",
    notes: { en: "One plan, every agent", zh: "一份套餐，所有 agent", ja: "1 つのプランで全 agent" } }),
  partner("acme", "Acme AI", "relay", { notes: { en: "Fast relay", zh: "快速中转", ja: "高速な中継" },
    // its pages are /go links, named by the host they send the browser to
    website: "https://remocode.cc/go/acme/site", siteHost: "www.acme.example",
    regions: [
      { id: "cn", name: "China", chat: "https://api.acme.example.com/v1", website: "https://remocode.cc/go/acme/site/cn", siteHost: "cn.acme.example" },
      { id: "global", name: "Global", chat: "https://global.acme.example.com/v1", website: "https://remocode.cc/go/acme/site/global", siteHost: "global.acme.example" },
    ] }),
  partner("zhonly", "China Only", "relay", { langs: ["zh"], notes: { en: "Mainland relay", zh: "国内中转" } }),
  partner("taken", "Taken", "vendor", { added: true }),
];
const presets = [
  { id: "openai", name: "OpenAI", icon: "openai", kind: "vendor", chat: "https://api.openai.example.com/v1" },
  { id: "openrouter", name: "OpenRouter", icon: "openai", kind: "relay", chat: "https://openrouter.example.com/v1", sponsored: true },
  // a preset a listed partner serves (its hosts are the partner's): the
  // partner's row alone is listed
  { id: "acme-builtin", name: "Acme Built-in", icon: "openai", kind: "relay", chat: "https://api.acme.example.com/v1", coveredBy: "acme" },
  // one covered by a partner listed in Chinese only: the other languages
  // keep the preset
  { id: "zhonly-builtin", name: "China Only Vendor", icon: "openai", kind: "relay", chat: "https://api.zhonly.example.com/v1", coveredBy: "zhonly" },
];
const providers = [{ id: "taken", name: "Taken", icon: "generic", preset: "taken", models: [], agents: [], key: { set: true, masked: "sk…ab12" } }];

function server(lang, list, counted, stored = providers, builtins = presets) {
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/api/partner") { counted?.push(route.request().postDataJSON()); return route.fulfill({ status: 204, body: "" }); }
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:false};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" } });
    if (url.pathname === "/api/providers") return json({ providers: stored, presets: [...list, ...builtins], excluded: [], gateway: { running: true, window: true } });
    if (url.pathname === "/api/groups") return json({ groups: [], pools: [] });
    if (url.pathname === "/api/gateway/trace") return json({ routes: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

const L = {
  en: {
    subs: ["Subscriptions", "sign in, or a plan's key"],
    plan: "One plan, every agent", relay: "Fast relay",
    sections: [["Vendors", "the makers' own APIs"], ["Relays", "one key, many vendors"]],
    vendors: ["Taken", "OpenAI"], relays: ["Acme AI", "OpenRouter", "China Only Vendor"], sponsored: "sponsored",
  },
  zh: {
    subs: ["订阅", "登录，或填入套餐密钥"],
    plan: "一份套餐，所有 agent", relay: "快速中转",
    sections: [["供应商", "模型厂商的 API"], ["中转", "一个密钥，多家模型"]],
    vendors: ["Taken", "OpenAI"], relays: ["Acme AI", "China Only", "OpenRouter"], sponsored: "赞助",
  },
  "zh-TW": {
    subs: ["訂閱", "登入，或填入方案金鑰"],
    plan: "一份套餐，所有 agent", relay: "快速中转",
    sections: [["供應商", "模型廠商的 API"], ["中轉", "一個金鑰，多家模型"]],
    vendors: ["Taken", "OpenAI"], relays: ["Acme AI", "China Only", "OpenRouter"], sponsored: "贊助",
  },
  ja: {
    subs: ["サブスクリプション", "サインイン、またはプランのキー"],
    plan: "1 つのプランで全 agent", relay: "高速な中継",
    sections: [["ベンダー", "メーカー自身の API"], ["中継サービス", "1 つのキーで複数のベンダー"]],
    vendors: ["Taken", "OpenAI"], relays: ["Acme AI", "OpenRouter", "China Only Vendor"], sponsored: "スポンサー",
  },
  de: {
    subs: ["Abos", "anmelden oder der Schlüssel eines Tarifs"],
    plan: "One plan, every agent", relay: "Fast relay",
    sections: [["Anbieter", "die eigenen APIs der Hersteller"], ["Relays", "ein Schlüssel, viele Anbieter"]],
    vendors: ["Taken", "OpenAI"], relays: ["Acme AI", "OpenRouter", "China Only Vendor"], sponsored: "gesponsert",
  },
};

async function openSheet(page) {
  await page.goto("http://reroute.test/?view=providers");
  await page.locator("#addProvider").click();
  const sheet = page.locator("#addSheet");
  await sheet.locator(".tile").first().waitFor();
  await sheet.evaluate((el) => Promise.all(el.getAnimations().map((a) => a.finished)));
  return sheet;
}

// the rows of the section a heading names, and nothing else
const rowsOf = (page, heading) => page.locator("#addSheet .kind")
  .filter({ has: page.locator(`b:text-is(${JSON.stringify(heading)})`) })
  .locator("xpath=following-sibling::div[1]").locator(".tile");

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(engine + ": a partner is listed in its section, marked as sponsored", async (t) => {
    assert(["chromium", "webkit"].includes(engine), "BROWSER must be chromium or webkit");
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    for (const lang of Object.keys(L)) for (const width of [900, 440]) {
      await t.test(lang + " " + width, async () => {
        const w = L[lang];
        const page = await (await browser.newContext({ viewport: { width, height: 800 } })).newPage();
        const errors = [];
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", server(lang, partners));
        const sheet = await openSheet(page);

        // no list of partners: the sections are the presets', their own
        const kinds = await sheet.locator(".kind").evaluateAll((ks) => ks.map((k) => [k.querySelector("b").textContent, k.querySelector("span")?.textContent || ""]));
        assert.deepEqual(kinds[0], w.subs);
        assert.deepEqual(kinds.slice(1), w.sections);

        // a plan is the subscriptions' first row, a vendor's the vendors'
        const subs = rowsOf(page, w.subs[0]);
        assert.equal(await subs.first().locator(".n").textContent(), "Kimi Code");
        assert.deepEqual(await rowsOf(page, w.sections[0][0]).locator(".n").allTextContents(), w.vendors);
        assert.deepEqual(await rowsOf(page, w.sections[1][0]).locator(".n").allTextContents(), w.relays);

        // each partner's row says it is sponsored, one quiet line with the
        // tagline in its title
        const marked = await sheet.locator(".tile").filter({ has: page.locator(".badge") }).evaluateAll((rs) => rs.map((r) => [r.querySelector(".n").textContent, r.querySelector(".badge").textContent, r.scrollWidth > r.clientWidth + 1, Math.round(r.getBoundingClientRect().height)]));
        const want = [["Kimi Code", w.sponsored], ["Taken", w.sponsored], ["Acme AI", w.sponsored], ["OpenRouter", w.sponsored]];
        if (lang.startsWith("zh")) want.splice(3, 0, ["China Only", w.sponsored]);
        assert.deepEqual(marked.map((m) => m.slice(0, 2)), want);
        for (const m of marked) {
          assert.equal(m[2], false);
          assert(m[3] <= 40, "row " + m[3] + "px tall");
        }
        assert.match(await subs.first().getAttribute("title"), new RegExp("Kimi Code · " + w.plan));
        const acme = rowsOf(page, w.sections[1][0]).filter({ hasText: "Acme AI" });
        assert.match(await acme.getAttribute("title"), new RegExp("Acme AI · " + w.relay));
        assert.match(await acme.getAttribute("title"), /api\.acme\.example\.com/);
        // a sponsored built-in preset keeps its badge where it is
        assert.equal(await rowsOf(page, w.sections[1][0]).filter({ hasText: "OpenRouter" }).locator(".badge").count(), 1);
        // nothing says anything is new
        assert.equal(await page.locator("#addProvider").evaluate((b) => b.className.includes("has-new")), false);
        assert.equal(await sheet.locator(".new-dot").count(), 0);

        // the tagline finds it
        await page.locator("#addSheet input").first().fill(w.relay.toLowerCase());
        await sheet.locator(".tile").first().waitFor();
        assert.deepEqual(await sheet.locator(".tile .n").allTextContents(), ["Acme AI"]);
        await page.locator("#addSheet input").first().fill("");

        // its editor shows the tagline
        const acmeAgain = rowsOf(page, w.sections[1][0]).filter({ hasText: "Acme AI" });
        await acmeAgain.waitFor();
        await acmeAgain.click();
        await page.locator("#modal .editor .ehead").waitFor();
        assert.equal(await page.locator("#modal .editor .ehead .note").textContent(), w.relay);
        // and its site by the partner's own host, not remocode.cc's,
        // following the region picked
        const site = page.locator("#modal .editor .ehead .link.site");
        assert.equal(await site.textContent(), "cn.acme.example ↗");
        await page.locator("#modal .editor .segs.regions .opt").nth(1).click();
        assert.equal(await site.textContent(), "global.acme.example ↗");
        assert.equal(await site.getAttribute("data-url"), "https://remocode.cc/go/acme/site/global");
        assert.deepEqual(errors, []);
        await page.context().close();
      });
    }
    // how often each partner is shown, opened and its key page opened is
    // counted (provider.CountPartner): shown once per opening of the sheet,
    // not again as it is redrawn or searched
    await t.test("counted", async () => {
      const page = await (await browser.newContext({ viewport: { width: 900, height: 800 } })).newPage();
      const counted = [];
      const list = partners.map((p) => (p.id === "acme" ? { ...p, keysUrl: "https://acme.example/keys" } : p));
      await page.route("**/*", server("en", list, counted));
      const sheet = await openSheet(page);
      const input = page.locator("#addSheet input").first();
      await input.fill("acme");
      await sheet.locator(".tile").first().waitFor();
      await input.fill("");
      await sheet.locator(".tile", { hasText: "Taken" }).waitFor();
      await page.waitForTimeout(100);
      // the plan first, then the vendors' and the relays'
      assert.deepEqual(counted, [{ what: "shown", ids: ["kimi", "taken", "acme"] }]);

      await rowsOf(page, "Relays").filter({ hasText: "Acme AI" }).click();
      await page.locator("#modal .editor").getByRole("button", { name: "Get a key ↗" }).click();
      await page.waitForTimeout(100);
      assert.deepEqual(counted.slice(1), [{ what: "opened", ids: ["acme"] }, { what: "keys", ids: ["acme"] }]);
      await page.context().close();
    });
    await t.test("Kimi has one entry with all plans and its old search names", async () => {
      const { PARTNERS } = await import(pathToFileURL(path.resolve(__dirname, "../../../site/partners.js")).href);
      const feed = PARTNERS.find((p) => p.id === "kimi");
      const kimi = { ...feed, chat: feed.regions[0].chat, anthropic: feed.regions[0].anthropic, icon: "generic", partner: true, sponsored: true };
      const builtins = [
        { id: "kimi-code", name: "Kimi Code", chat: "https://api.kimi.ai/coding/v1", note: "Membership" },
        { id: "kimi-code-cn", name: "Kimi Code (China)", chat: "https://api.kimi.com/coding/v1", note: "Membership" },
        { id: "moonshot", name: "Kimi", chat: "https://api.moonshot.ai/v1" },
        { id: "moonshot-cn", name: "Kimi (China)", chat: "https://api.moonshot.cn/v1" },
      ].map((p) => ({ ...p, kind: "vendor", icon: "kimi", coveredBy: "kimi" }));
      for (const lang of ["en", "zh"]) for (const width of [900, 440]) {
        const page = await browser.newPage({ viewport: { width, height: 800 } });
        await page.route("**/*", server(lang, [kimi], null, providers, builtins));
        const sheet = await openSheet(page);
        const names = sheet.locator(".tile .n");
        assert.equal((await names.allTextContents()).filter((n) => n.startsWith("Kimi")).length, 1, lang + " has one Kimi entry");
        const input = sheet.locator(".find");
        for (const q of ["kimi", "kimi-code", "kimi-code-cn", "moonshot", "moonshot-cn", "Membership", "api.moonshot.ai", "api.kimi.com"]) {
          await input.fill(q);
          assert.deepEqual(await names.allTextContents(), ["Kimi Code"], "search " + q);
        }
        await sheet.locator(".tile").click();
        const editor = page.locator("#modal .editor");
        await editor.locator(".segs.regions .opt").nth(3).waitFor();
        assert.equal(await editor.locator(".segs.regions .opt").count(), 4);
        await page.close();
      }
      // A saved provider keeps its own id, key and preset after the add
      // sheet hides that preset's duplicate row.
      for (const pr of builtins) {
        const page = await browser.newPage({ viewport: { width: 900, height: 800 } });
        const saved = { id: "saved-" + pr.id, name: "Saved " + pr.id, preset: pr.id, icon: "kimi", chat: pr.chat, models: [], agents: [], key: { set: true, masked: "sk…ab12" } };
        await page.route("**/*", server("en", [kimi], null, [...providers, saved], builtins));
        await page.goto("http://reroute.test/?view=providers");
        await page.locator(`#providers .row[data-id="${saved.id}"]`).click();
        const editor = page.locator("#modal .editor");
        await editor.locator(".ehead b").waitFor();
        assert.equal(await editor.locator(".ehead b").textContent(), saved.name);
        assert.match(await editor.locator("input[type=password]").first().getAttribute("placeholder"), /sk…ab12/);
        await page.close();
      }
      // Without the partner, both built-in global/China pairs return.
      const page = await browser.newPage({ viewport: { width: 900, height: 800 } });
      await page.route("**/*", server("en", [], null, providers, builtins.map(({ coveredBy, ...p }) => p)));
      const sheet = await openSheet(page);
      assert.deepEqual(await rowsOf(page, "Vendors").locator(".n").allTextContents(), ["Kimi Code", "Kimi"]);
      await page.close();
    });
    await t.test("regional pairing keeps only the endpoints not covered", async () => {
      const pair = [
        { id: "regional", name: "Regional", kind: "vendor", chat: "https://global.regional.example/v1" },
        { id: "regional-cn", name: "Regional (China)", kind: "vendor", chat: "https://cn.regional.example/v1" },
      ];
      for (const covered of ["regional", "regional-cn"]) {
        const listed = partner("regional-plan", "Regional Plan", "vendor", { section: "subscriptions", chat: pair.find((p) => p.id === covered).chat });
        const builtins = pair.map((p) => p.id === covered ? { ...p, coveredBy: listed.id } : p);
        const page = await browser.newPage({ viewport: { width: 900, height: 800 } });
        await page.route("**/*", server("en", [listed], null, providers, builtins));
        const sheet = await openSheet(page);
        const row = rowsOf(page, "Vendors");
        const kept = pair.find((p) => p.id !== covered);
        assert.deepEqual(await row.locator(".n").allTextContents(), [kept.name]);
        assert.match(await row.getAttribute("title"), new RegExp(new URL(kept.chat).host.replaceAll(".", "\\.")));
        assert.equal((await row.getAttribute("title")).includes(new URL(listed.chat).host), false, "a covered endpoint isn't paired back in");
        await page.close();
      }
    });
    await t.test("no partners, the subscriptions ask for a sign-in alone", async () => {
      const page = await (await browser.newContext({ viewport: { width: 900, height: 800 } })).newPage();
      await page.route("**/*", server("en", []));
      const sheet = await openSheet(page);
      const heads = await sheet.locator(".kind").evaluateAll((ks) => ks.map((k) => [k.querySelector("b").textContent, k.querySelector("span")?.textContent || ""]));
      assert.deepEqual(heads[0], ["Subscriptions", "sign in, no key"]);
      assert(!heads.some(([h]) => h === "Partners"), heads.map(([h]) => h).join(","));
      await page.context().close();
    });
  });
}
