// Verifies the menu bar dual-view Account Switcher (Accounts <-> Routing),
// header Routing toggle button (left of refresh), remembered default view,
// and Settings gear button (opening main window Settings).
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = process.env.REROUTE_PANEL_ASSETS || path.resolve(__dirname, "../assets");

function makeSnapshot() {
  const now = new Date().toISOString();
  const reset5h = new Date(Date.now() + (4 * 60 + 59) * 60e3 + 30e3).toISOString();
  const resetWeekly = new Date(Date.now() + (3 * 24 + 4) * 3600e3 + 30e3).toISOString();
  const reset = new Date(Date.now() + 6 * 86400e3).toISOString();
  return {
    updatedAt: now,
    providers: {
      antigravity: {
        provider: "antigravity",
        installed: true,
        running: false,
        version: "2.32.2",
        activeId: "g-1",
        lastRefreshAt: now,
        accounts: [
          {
            id: "g-1",
            provider: "antigravity",
            name: "Sukdash Singh",
            email: "sukdashsingh@gmail.com",
            plan: "PRO",
            active: true,
            quota: {
              fetchedAt: now,
              groups: [
                { id: "gemini", label: "Gemini", windows: [{ kind: "5h", remaining: 0.84, resetAt: reset5h }, { kind: "weekly", remaining: 0.68, resetAt: resetWeekly }] },
                { id: "claude", label: "Claude", windows: [{ kind: "5h", remaining: 0.03 }, { kind: "weekly", remaining: 0.0, resetAt: reset }] },
                { id: "argon", label: "Argon", windows: [{ kind: "weekly", remaining: 0.35 }] },
              ],
            },
          },
          {
            id: "g-2",
            provider: "antigravity",
            name: "Work Account",
            email: "work@example.com",
            plan: "ULTRA",
            active: false,
            quota: { fetchedAt: now, groups: [] },
          },
        ],
      },
      codex: { provider: "codex", installed: true, running: true, activeId: "", accounts: [] },
      claude: { provider: "claude", installed: true, running: false, activeId: "", accounts: [] },
    },
  };
}

function serve(lang, calls) {
  const state = {
    agents: [{ id: "codex", name: "Codex", path: "/test/config.toml", fields: [] }],
    profiles: [],
    settings: { lang, theme: "light", gateway: "http://127.0.0.1:8787" },
  };
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json(state);
    if (url.pathname === "/api/acctswitch/snapshot") return json(makeSnapshot());
    if (url.pathname === "/api/acctswitch/refresh") { calls.refreshed++; return json(makeSnapshot()); }
    if (url.pathname === "/api/acctswitch/switch/preview") {
      return json({ provider: "antigravity", accountId: "g-2", accountLabel: "Work Account", processes: ["Antigravity"], proxyActive: true, clientRunning: true });
    }
    if (url.pathname === "/api/acctswitch/switch") {
      calls.switched.push(req.postDataJSON());
      return json({ switched: true });
    }
    if (url.pathname === "/api/gateway/trace") return json({ mine: true, now: new Date().toISOString(), seq: 1, totals: { requests: 0, rerouted: 0, errors: 0 }, routes: [] });
    if (url.pathname === "/api/gateway/history") return json({ cut: false, days: [], routes: [] });
    if (url.pathname === "/api/usage") return json({ calls: 33, input: 364000, output: 0, cache_read: 0, cache_write: 0, reasoning: 0, cost: 0, series: [] });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/groups") return json({ groups: [] });
    if (url.pathname === "/api/providers") return json({ providers: [], gateway: { running: true, window: true, url: "http://127.0.0.1:8787" } });
    if (url.pathname === "/api/window/main") { calls.opened.push(url.search); return route.fulfill({ status: 204 }); }
    if (url.pathname === "/api/window/fit") return route.fulfill({ status: 204 });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    test(`${engine} ${lang}: menu bar dual-view account switcher and settings gear`, async () => {
      const browser = await ({ chromium, webkit }[engine]).launch();
      try {
        const ctx = await browser.newContext({ viewport: { width: 420, height: 640 } });
        const page = await ctx.newPage();
        const calls = { opened: [], refreshed: 0, switched: [] };
        await page.route("http://127.0.0.1:18787/**", serve(lang, calls));
        await page.goto("http://127.0.0.1:18787/?mode=panel");

        // 1. Default view is Accounts with 3 provider tabs & account cards.
        await page.waitForSelector("#panelAccounts .as-card");
        assert.equal(await page.isVisible("#panelAccounts"), true);
        assert.equal(await page.isVisible("#panelRouting"), false);
        assert.equal(await page.locator("#panelAccounts .as-tab").count(), 3);
        assert.equal(await page.locator("#panelAccounts .as-card").count(), 2);
        for (const card of await page.locator("#panelAccounts .as-card").all()) {
          const age = card.getByText(lang === "zh" ? "刚刚更新" : "Updated just now", { exact: true });
          const stamp = await age.boundingBox();
          const menu = await card.getByRole("button", { name: "Actions" }).boundingBox();
          assert.ok(stamp && menu && stamp.x + stamp.width <= menu.x &&
            Math.abs((stamp.y + stamp.height / 2) - (menu.y + menu.height / 2)) < 2,
            "Each account's update time sits immediately left of its actions button");
        }
        const card1 = page.locator('.as-card[data-account-id="g-1"]');
        assert.equal(await card1.locator(".as-resets").count(), 0);
        const geminiRow = card1.locator('.as-qrow[data-group-id="gemini"]');
        const claudeRow = card1.locator('.as-qrow[data-group-id="claude"]');
        const argonRow = card1.locator('.as-qrow[data-group-id="argon"]');

        const g5h = geminiRow.locator('.as-qwin[data-window-kind="5h"]');
        const gWk = geminiRow.locator('.as-qwin[data-window-kind="weekly"]');
        const c5h = claudeRow.locator('.as-qwin[data-window-kind="5h"]');
        const cWk = claudeRow.locator('.as-qwin[data-window-kind="weekly"]');

        assert.equal(await g5h.locator(".as-reset").textContent(), lang === "zh" ? "4h 59m后重置" : "Resets in 4h 59m");
        assert.equal(await gWk.locator(".as-reset").textContent(), lang === "zh" ? "3d 4h后重置" : "Resets in 3d 4h");
        assert.equal(await c5h.locator(".as-reset").count(), 0);
        assert.equal(await cWk.locator(".as-reset").textContent(), lang === "zh" ? "6d后重置" : "Resets in 6d");
        assert.equal(await argonRow.locator(".as-reset").count(), 0);

        const g5hTop = await g5h.locator(".as-qwin-top").boundingBox();
        const g5hReset = await g5h.locator(".as-reset").boundingBox();
        const gWkTop = await gWk.locator(".as-qwin-top").boundingBox();
        const gWkReset = await gWk.locator(".as-reset").boundingBox();
        const claudeBox = await claudeRow.boundingBox();
        const cWkTop = await cWk.locator(".as-qwin-top").boundingBox();
        const cWkReset = await cWk.locator(".as-reset").boundingBox();

        assert.ok(g5hTop && g5hReset && Math.abs(g5hReset.x - g5hTop.x) < 2 && g5hReset.y >= g5hTop.y + g5hTop.height,
          "Gemini 5h reset sits directly beneath its 5h meter");
        assert.ok(gWkTop && gWkReset && Math.abs(gWkReset.x - gWkTop.x) < 2 && gWkReset.y >= gWkTop.y + gWkTop.height,
          "Gemini weekly reset sits directly beneath its weekly meter");
        assert.ok(Math.abs(g5hReset.y - gWkReset.y) < 2 && gWkReset.x >= g5hReset.x + g5hReset.width + 6,
          "Gemini 5h and weekly reset texts sit side by side under their respective meters");
        assert.ok(claudeBox && g5hReset.y + g5hReset.height < claudeBox.y,
          "Gemini resets appear above the Claude quota block");
        assert.ok(cWkTop && cWkReset && Math.abs(cWkReset.x - cWkTop.x) < 2 && cWkReset.y >= cWkTop.y + cWkTop.height,
          "Claude weekly reset sits directly beneath Claude weekly meter");
        assert.ok(Math.abs(cWkTop.x - gWkTop.x) < 2,
          "Claude weekly column aligns vertically with Gemini weekly column");

        // 2. Routing toggle button sits immediately before #sync in header actions.
        const orderOK = await page.evaluate(() => {
          const btn = document.getElementById("asRouteToggle");
          const sync = document.getElementById("sync");
          return btn && sync && btn.nextElementSibling === sync;
        });
        assert.equal(orderOK, true);

        // 3. Clicking non-active card opens confirmation sheet and submits switch.
        await page.click('.as-card[data-account-id="g-2"]');
        await page.waitForSelector(".as-sheet .as-btn.primary");
        await page.click(".as-sheet .as-btn.primary");
        await page.waitForFunction(() => !document.querySelector(".as-sheet .as-btn.primary"));
        assert.equal(calls.switched.length, 1);
        assert.equal(calls.switched[0].accountId, "g-2");

        const success = page.getByText(lang === "zh" ? "账号已切换" : "Account switched", { exact: true });
        await success.waitFor();
        await page.evaluate(() => window.dispatchEvent(new Event("reroute-panel-shown")));
        assert.equal(await success.count(), 0);

        // 4. Clicking Routing toggle switches to #panelRouting and remembers view.
        await page.click("#asRouteToggle");
        assert.equal(await page.isVisible("#panelRouting"), true);
        assert.equal(await page.isVisible("#panelAccounts"), false);
        assert.equal(await page.evaluate(() => localStorage.getItem("reroute.panelView")), "routing");

        // 5. Settings gear (#prefs) opens main window Settings in both views.
        await page.click("#prefs");
        await page.click("#asRouteToggle");
        assert.equal(await page.isVisible("#panelAccounts"), true);
        await page.click("#prefs");
        assert.deepEqual(calls.opened, ["?view=settings", "?view=settings"]);
      } finally {
        await browser.close();
      }
    });
  }
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(`${engine}: visible account quotas refresh by provider and preserve failed readings`, async () => {
    const browser = await ({ chromium, webkit }[engine]).launch();
    try {
      const page = await browser.newPage();
      const now = Date.now(), old = new Date(now - 10 * 60_000).toISOString();
      await page.clock.install({ time: now });
      await page.addInitScript(() => { window.reroutePanelVisible = true; });
      const snap = makeSnapshot(), providers = [];
      const gemini = snap.providers.antigravity;
      gemini.lastRefreshAt = old;
      gemini.accounts[0].quota.fetchedAt = old;
      const origin = "http://127.0.0.1:18787";
      await page.route(origin + "/**", serve("en", { opened: [], refreshed: 0, switched: [] }));
      await page.route("**/api/acctswitch/snapshot", r => r.fulfill({ json: snap }));
      let release;
      const held = new Promise(resolve => { release = resolve; });
      await page.route("**/api/acctswitch/refresh", async r => {
        providers.push(r.request().postDataJSON().provider);
        await held;
        gemini.accounts[0].quotaError = "Meter unavailable";
        gemini.lastRefreshAt = new Date(now).toISOString();
        await r.fulfill({ json: snap });
      });
      const visibility = visible => page.evaluate(v => {
        window.reroutePanelVisible = v;
        window.dispatchEvent(new Event(v ? "reroute-panel-shown" : "reroute-panel-hidden"));
      }, visible);
      await page.goto(origin + "/?mode=panel");
      await page.getByText("84%", { exact: true }).waitFor();
      await visibility(true);
      await page.locator("#sync").click();
      assert.deepEqual(providers, ["antigravity"]);
      release();
      await page.getByText(/Refresh failed · Updated 10m ago/).waitFor();
      assert.equal(await page.getByText("84%", { exact: true }).count(), 1);
      await page.locator(".as-tab[data-provider=codex]").click();
      await page.waitForFunction(() => !document.querySelector("#sync.spin"));
      await page.locator(".as-tab[data-provider=antigravity]").click();
      await visibility(false);
      await page.clock.fastForward(65_000);
      assert.deepEqual(providers, ["antigravity", "codex"]);
      const nextRefresh = () => page.waitForResponse(r => r.url().endsWith("/acctswitch/refresh"));
      await Promise.all([nextRefresh(), visibility(true)]);
      await page.waitForFunction(() => !document.querySelector("#sync.spin"));
      await Promise.all([nextRefresh(), page.clock.fastForward(60_000)]);
      await page.waitForFunction(() => !document.querySelector("#sync.spin"));
      await Promise.all([nextRefresh(), page.locator("#sync").click()]);
      await page.locator("#asRouteToggle").click();
      await page.clock.fastForward(65_000);
      assert.deepEqual(providers, ["antigravity", "codex", "antigravity", "antigravity", "antigravity"]);
    } finally {
      await browser.close();
    }
  });
}

const RESET_TEXT = {
  en: (t) => `Resets in ${t}`,
  zh: (t) => `${t}后重置`,
  "zh-TW": (t) => `${t}後重設`,
  ja: (t) => `${t}後にリセット`,
  de: (t) => `Zurücksetzung in ${t}`,
};

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(`${engine}: per-group 5h and weekly resets across all languages and narrow width`, async () => {
    const browser = await ({ chromium, webkit }[engine]).launch();
    try {
      for (const lang of ["en", "zh", "zh-TW", "ja", "de"]) {
        for (const width of [420, 360]) {
          const ctx = await browser.newContext({ viewport: { width, height: 640 } });
          const page = await ctx.newPage();
          const snap = makeSnapshot();
          const claude5h = new Date(Date.now() + (4 * 60 + 45) * 60e3 + 30e3).toISOString();
          const claudeWeekly = new Date(Date.now() + (20 * 60 + 13) * 60e3 + 30e3).toISOString();
          snap.providers.antigravity.accounts[0].quota.groups[1].windows = [
            { kind: "5h", remaining: 1.0, resetAt: claude5h },
            { kind: "weekly", remaining: 0.0, resetAt: claudeWeekly },
          ];
          await page.route("http://127.0.0.1:18787/**", serve(lang, { opened: [], refreshed: 0, switched: [] }));
          await page.route("**/api/acctswitch/snapshot", r => r.fulfill({ json: snap }));
          await page.goto("http://127.0.0.1:18787/?mode=panel");
          await page.waitForSelector('.as-card[data-account-id="g-1"] .as-qrow[data-group-id="claude"] .as-reset');

          const card = page.locator('.as-card[data-account-id="g-1"]');
          const gRow = card.locator('.as-qrow[data-group-id="gemini"]');
          const cRow = card.locator('.as-qrow[data-group-id="claude"]');
          assert.equal(await gRow.locator('.as-qwin[data-window-kind="5h"] .as-reset').textContent(), RESET_TEXT[lang]("4h 59m"));
          assert.equal(await gRow.locator('.as-qwin[data-window-kind="weekly"] .as-reset').textContent(), RESET_TEXT[lang]("3d 4h"));
          assert.equal(await cRow.locator('.as-qwin[data-window-kind="5h"] .as-reset').textContent(), RESET_TEXT[lang]("4h 45m"));
          assert.equal(await cRow.locator('.as-qwin[data-window-kind="weekly"] .as-reset').textContent(), RESET_TEXT[lang]("20h 13m"));

          const gResetBox = await gRow.locator('.as-qwin[data-window-kind="5h"] .as-reset').boundingBox();
          const cTopBox = await cRow.locator('.as-qwin[data-window-kind="5h"] .as-qwin-top').boundingBox();
          const cResetBox = await cRow.locator('.as-qwin[data-window-kind="5h"] .as-reset').boundingBox();
          assert.ok(gResetBox && cTopBox && cResetBox &&
            gResetBox.y + gResetBox.height < cTopBox.y &&
            cResetBox.y >= cTopBox.y + cTopBox.height,
            `${lang}@${width}: Gemini resets stay above Claude bars and Claude resets stay below Claude bars`);

          const overflow = await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth);
          assert.equal(overflow, false, `${lang}@${width}: no horizontal overflow`);
          await ctx.close();
        }
      }
    } finally {
      await browser.close();
    }
  });
}
