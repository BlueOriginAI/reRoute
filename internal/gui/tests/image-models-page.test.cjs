// 使用 Node 测试运行器与 Playwright，配置见 README.md。
// 在 Models 后显示带 Pro 标记的 Draw 分组，包含 Text to image 与 Gallery。
// 文生图承接 Settings › Models 原有的识图、生图、超时和两个图像 MCP 服务器行；
// 设置页及其搜索不再包含这些行。有效试用或付费订阅还需代理许可与未过期的订阅和租约。
// 未开启时按钮进入账户订阅卡片；状态读取失败时不显示卡片。设置行、识图和历史内容不锁定。
// 覆盖各语言、宽屏与手机宽度，全部 API 使用本地 fixture。
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { openPart, reach } = require("./reader.cjs");

const assets = path.resolve(__dirname, "../assets");
const NOW = () => Math.floor(Date.now() / 1000);
const EXPIRES = NOW() + 9 * 86400;
const SIGNED_IN = { ready: true, state: "signedIn", accountId: "account-a", installationId: "installation-fixture", canSignOut: true, account: { displayName: "Remocode", email: "hello@example.com" } };

function settingsFor(lang) {
  return {
    theme: "light", lang, tray: "panel", textSize: 100, currency: "usd", redact: true,
    version: "0.1.400", dir: "~/.config/reroute", gateway: "http://127.0.0.1:3425",
    vision: "", visionEffort: "", imageGen: "", imageTimeout: 0, searcher: "", searchFirst: "",
    visionAuto: "codex/gpt-6.1-sol",
    imageGenAuto: "codex/gpt-image-2",
    visionModels: [{ id: "codex/gpt-6.1-sol", name: "GPT-6.1-Sol", provider: "codex", providerName: "Codex", icon: "openai" }],
    imageGenModels: [{ id: "codex/gpt-image-2", name: "GPT Image", provider: "codex", providerName: "Codex", icon: "openai", vendorPicks: true }],
    workbuddyCheckins: [], lanURLs: [], claudeWarmAts: [], codexWarmAts: [],
    fx: { rate: 7.2, at: new Date().toISOString(), stale: false },
  };
}

// sub: the subscription the page reads — a status, or "forbidden" for a
// read only the desktop may make (reroute web)
function server(lang, sub, legacyCalls = [], options = {}) {
  const theme = options.theme || "light";
  const state = { agents: [], profiles: [], settings: { lang, theme, textSize: 100 } };
  let account = options.account || { ...SIGNED_IN };
  let signedOut = false;
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:${JSON.stringify(lang)},theme:${JSON.stringify(theme)},textSize:100,web:${!!options.web}};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json(state);
    if (url.pathname === "/api/settings") return json({ ...settingsFor(lang), theme });
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true, url: "http://127.0.0.1:3425" } });
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/window/fit") return route.fulfill({ status: 204 });
    if (url.pathname === "/api/reroute/subscription") {
      if (sub === "forbidden") return route.fulfill({ status: 403, body: "This feature is available only in the reRoute desktop app" });
      const subscription = signedOut || (account.state !== "signedIn" && !options.staleBilling && !options.accountError)
        ? { state: "signedOut", canUseProxy: false }
        : { deviceId: "fixture", accountId: "account-a", ...sub };
      return json({ subscription, message: options.billingMessage || "" });
    }
    if (url.pathname === "/api/reroute/account") {
      if (options.accountError) return route.fulfill({ status: 503, json: { error: "Account read failed" } });
      return json(account);
    }
    if (url.pathname.startsWith("/api/reroute/images/") || /^\/api\/reroute\/subscription\/(?:recovery(?:-[^/]+)?|transfer)(?:\/|$)/.test(url.pathname)) {
      legacyCalls.push(url.pathname);
      return route.fulfill({ status: 404, body: "Legacy API is unavailable" });
    }
    if (route.request().method() === "POST" && (url.pathname.startsWith("/api/reroute/") || url.pathname === "/api/copy")) {
      const body = route.request().postDataJSON();
      options.calls?.push({ path: url.pathname, body });
      if (url.pathname === "/api/reroute/account/logout") { account = { ready: true, state: "signedOut" }; signedOut = true; }
      if (url.pathname === "/api/reroute/account/start") { account = { ready: true, state: "authorizing" }; return json({ opened: true }); }
      if (url.pathname === "/api/reroute/account/cancel") account = { ready: true, state: "signedOut" };
      if (url.pathname === "/api/reroute/subscription/trial") Object.assign(sub, { state: "trialActive", canUseProxy: true, expiresAt: EXPIRES, leaseExpiresAt: EXPIRES });
      if (url.pathname.endsWith("/portal")) return json({ url: "https://remocode.cc/me?product=reroute&action=portal#reroute-subscription" });
      if (url.pathname.endsWith("/checkout")) return json({ url: "https://remocode.cc/me?product=reroute&action=checkout#reroute-subscription" });
      return json({ ok: true });
    }
    if (url.pathname === "/api/reroute/gallery") return json({ images: options.images || [], total: options.images?.length || 0, next: -1 });
    if (url.pathname === "/api/reroute/gallery/image") {
      const height = [160, 320, 240, 400, 180, 280][Number(url.searchParams.get("name").split(".")[0])] ?? 240;
      return route.fulfill({ contentType: "image/svg+xml", body: `<svg xmlns="http://www.w3.org/2000/svg" width="240" height="${height}"><rect width="100%" height="100%" fill="#f76b36"/></svg>` });
    }
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    const body = await fs.readFile(file).catch(() => null);
    await (body ? route.fulfill({ body, contentType }) : route.fulfill({ status: 404, body: "" }));
  };
}

const words = {
  en: { draw: "Draw", page: "Text to image", gallery: "Gallery", notOn: "Not on", cta: "Turn on drawing", account: "Account center", trial: "Trial · until ", sub: "Subscribed · until ", head: "Images", vision: "Image recognition", gen: "Image generation", timeout: "Image generation timeout", vMcp: "Image recognition MCP server", iMcp: "Image generation MCP server", line: /^The gateway is free\. Generating and editing images/ },
  zh: { draw: "画图", page: "文生图", gallery: "画廊", notOn: "未开启", cta: "开启画图", account: "账户", trial: "试用中 · 至 ", sub: "已订阅 · 至 ", head: "图像", vision: "识图模型", gen: "生图模型", timeout: "生图超时", vMcp: "识图 MCP 服务器", iMcp: "生图 MCP 服务器", line: /^网关本身免费。生成与编辑图片/ },
  "zh-TW": { draw: "畫圖", page: "文生圖", gallery: "圖庫", notOn: "未開啟", cta: "開啟畫圖", account: "帳戶", trial: "試用中 · 至 ", sub: "已訂閱 · 至 ", head: "影像", vision: "識圖模型", gen: "生圖模型", timeout: "生圖逾時", vMcp: "識圖 MCP 伺服器", iMcp: "生圖 MCP 伺服器", line: /^閘道本身免費。生成與編輯圖片/ },
  ja: { draw: "描画", page: "テキストから画像", gallery: "ギャラリー", notOn: "未有効", cta: "描画を有効にする", account: "アカウント", trial: "トライアル中 · ", sub: "契約中 · ", head: "画像", vision: "画像の認識", gen: "画像生成", timeout: "画像生成のタイムアウト", vMcp: "画像認識 MCP サーバー", iMcp: "画像生成 MCP サーバー", line: /^ゲートウェイ自体は無料です。画像の生成/ },
  de: { draw: "Zeichnen", page: "Text zu Bild", gallery: "Galerie", notOn: "Nicht an", cta: "Zeichnen aktivieren", account: "Konto", trial: "Testphase · bis ", sub: "Abo · bis ", head: "Bilder", vision: "Bilderkennung", gen: "Bilderzeugung", timeout: "Zeitlimit für Bilderzeugung", vMcp: "Bilderkennung als MCP-Server", iMcp: "Bilderzeugung als MCP-Server", line: /^Das Gateway selbst ist kostenlos\. Bilder/ },
};

// settingsReady: Settings has been read and drawn — its Web search rows
// come from renderSettings
const settingsReady = (page) => page.locator("#view-settings #searchList .row").first().waitFor();

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(`${engine}: borderless gallery masonry`, async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    const images = Array.from({ length: 6 }, (_, i) => ({ name: `${i}.png`, modifiedAt: "2026-10-21T08:44:43Z", bytes: 2048 }));
    for (const lang of Object.keys(words)) for (const width of [420, 1100]) {
      await t.test(`${lang} at ${width}px`, async (st) => {
        const context = await browser.newContext({ viewport: { width, height: 780 }, reducedMotion: "reduce" });
        st.after(() => context.close());
        const page = await context.newPage();
        page.setDefaultTimeout(15000);
        await page.route("**/*", server(lang, { state: "unavailable" }, [], { images, theme: width === 420 ? "light" : "dark" }));
        await page.goto("http://reroute.test/?view=gallery");
        await page.locator(".reroute-image").last().waitFor({ state: "attached" });
        await page.locator(".reroute-image img").evaluateAll((all) => all.forEach((img) => { img.loading = "eager"; }));
        await page.waitForFunction(() => [...document.querySelectorAll(".reroute-image img")].every((img) => img.complete && img.naturalWidth > 0));
        assert.equal(await page.locator("#view-gallery h1").count(), 0, "the breadcrumb replaces the redundant title");
        const layout = await page.locator("#view-gallery").evaluate((view) => {
          const tiles = [...view.querySelectorAll(".reroute-image")].map((tile) => {
            const rect = tile.getBoundingClientRect(), style = getComputedStyle(tile), image = tile.querySelector("img");
            return { x: rect.x, top: rect.top, bottom: rect.bottom, width: rect.width, border: style.borderTopWidth, padding: style.paddingLeft,
              fragments: tile.getClientRects().length, ratio: image.clientHeight / image.clientWidth, natural: image.naturalHeight / image.naturalWidth };
          });
          return { overflow: view.scrollWidth - view.clientWidth, width: view.querySelector(".reroute-gallery").clientWidth, tiles };
        });
        assert.equal(layout.overflow, 0, "the gallery never scrolls sideways");
        const first = page.locator(".reroute-image").first();
        const overlay = first.locator(".reroute-image-overlay");
        await page.mouse.move(0, 0);
        assert.equal(await overlay.evaluate(e => getComputedStyle(e).opacity), "0");
        await first.hover();
        assert.equal(await overlay.evaluate(e => getComputedStyle(e).opacity), "1");
        await page.mouse.move(0, 0);
        await first.locator("a").focus();
        assert.equal(await overlay.evaluate(e => getComputedStyle(e).opacity), "1");
        assert.equal(await first.evaluate(e => e.clientHeight === e.querySelector("img").clientHeight), true, "controls take no space below the image");
        const columns = new Map();
        for (const tile of layout.tiles) {
          assert.equal(tile.border, "0px", "images have no enclosing border");
          assert.equal(tile.padding, "0px", "images fill each column without a card inset");
          assert.equal(tile.fragments, 1, "a photo and its actions stay together");
          assert.ok(Math.abs(tile.ratio - tile.natural) < .02, "photos retain their natural aspect ratio");
          const above = columns.get(tile.x);
          if (above) assert.ok(tile.top - above.bottom >= 3 && tile.top - above.bottom <= 5, "the next photo follows the previous tile without a row-sized gap");
          columns.set(tile.x, tile);
        }
        assert.ok(columns.size >= (layout.width >= 292 ? 2 : 1), "photos form multiple columns when the sidebar leaves enough room");
        assert.ok(layout.tiles.every((tile) => tile.width >= 100), "columns remain usable at narrow widths");
        if (lang === "zh" && width === 1100) {
          images.push({ name: "newly-generated.png", modifiedAt: Date.now(), bytes: 2048 });
          await page.locator("#sync").click();
          await page.waitForFunction(n => document.querySelectorAll(".reroute-image").length === n, images.length);
          await page.locator(".reroute-image").first().hover();
          await page.locator(".reroute-image").first().locator("button").first().click();
          await page.locator("dialog.reroute-prompt pre").waitFor();
          await page.locator("dialog.reroute-prompt button").first().click();
          assert.equal(await page.locator("dialog.reroute-prompt").count(), 0);
        }

        await context.close();
      });
    }
  });
  test(`${engine}: the Draw group, its Text to image page, and the subscription that turns drawing on`, async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    const shots = [];
    const contexts = new Set();
    t.afterEach(async () => {
      await Promise.all([...contexts].map((context) => context.close()));
      contexts.clear();
    });
    t.after(async () => {
      if (process.env.ARTIFACT_DIR) {
        await fs.mkdir(process.env.ARTIFACT_DIR, { recursive: true });
        for (const [name, buf] of shots) await fs.writeFile(path.join(process.env.ARTIFACT_DIR, `${engine}-image-models-${name}.png`), buf);
      }
      await browser.close();
    });
    const open = async (lang, sub, url, width = 1100, legacyCalls, options) => {
      const context = await browser.newContext({ viewport: { width, height: 780 }, reducedMotion: "reduce" });
      contexts.add(context);
      const page = await context.newPage();
      page.setDefaultTimeout(15000);
      page.errors = [];
      page.on("pageerror", (e) => page.errors.push(e.message));
      if (options?.clock) {
        const now = new Date();
        await page.clock.install({ time: now });
        await page.clock.pauseAt(new Date(now.getTime() + 1000));
      }
      await page.route("**/*", server(lang, sub, legacyCalls, options));
      await page.goto("http://reroute.test/" + url);
      return page;
    };

    // ---- the group, in every language ----
    for (const lang of Object.keys(words)) {
      await t.test(`${lang}: a Draw group marked Pro, after Models`, async () => {
        const w = words[lang];
        const page = await open(lang, { state: "unavailable" }, "");
        await page.waitForSelector("#nav button.on");
        // the group and its two pages, in that order under it
        const order = await page.locator("#nav").evaluate((nav) => [...nav.children]
          .filter((e) => e.matches(".nav-gl, button[data-view]"))
          .map((e) => e.matches(".nav-gl") ? "g:" + (e.querySelector("span[data-t]") || e).textContent.trim() : e.dataset.view));
        const at = order.indexOf("g:" + w.draw);
        assert.ok(at > 0, `the Draw group is in the sidebar: ${order.join(" | ")}`);
        assert.deepEqual(order.slice(at, at + 3), ["g:" + w.draw, "image-models", "gallery"], order.join(" | "));
        assert.ok(order[at + 3].startsWith("g:"), "the next group comes after Gallery");
        assert.equal(await page.locator("#nav .nav-pro").count(), 0);
        assert.equal((await page.locator('#nav button[data-view="image-models"] span').textContent()).trim(), w.page);
        assert.equal((await page.locator('#nav button[data-view="gallery"] span').textContent()).trim(), w.gallery);
        // the Pro mark is the group's, not part of its name
        await page.locator('#nav button[data-view="image-models"]').click();
        await page.locator("#view-image-models #imageTimeoutRow").waitFor();
        const crumb = await page.locator("#crumb").evaluate((c) => [...c.querySelectorAll("span, b")].map((e) => e.textContent.trim()));
        assert.deepEqual(crumb, [w.draw, w.page], "the breadcrumb says where the reader is, without the mark");
        // and Gallery still has its own page
        await page.locator('#nav button[data-view="gallery"]').click();
        await page.locator("#view-gallery .reroute-gallery").waitFor();
        assert.equal(await page.locator("#view-gallery h1").count(), 0, "the breadcrumb already names the gallery");
        assert.equal(await page.locator("#view-image-models").isVisible(), false);
        assert.deepEqual(page.errors, []);
        await page.context().close();
      });
    }

    // ---- the rows Settings › Models had, moved, not copied ----
    for (const lang of ["en", "zh"]) {
      const w = words[lang];
      for (const width of [1100, 420]) {
        await t.test(`${lang} at ${width}px: the image settings are this page's, and gone from Settings`, async () => {
          const page = await open(lang, { state: "unavailable" }, "?view=image-models", width);
          await page.locator("#imagesList #imageTimeoutRow").waitFor();
          // the heading and the five rows, as Settings had them
          assert.equal(await page.locator("#imagesList").evaluate((l) => l.previousElementSibling.textContent.trim()), w.head);
          assert.deepEqual(await page.locator("#imagesList .row .name").allTextContents(), [w.vision, w.gen, w.timeout, w.vMcp, w.iMcp]);
          assert.equal(await page.locator("#imagesList #imageMcpRow code").evaluate((c) => c.textContent.endsWith("/mcp/reroute/image")), true);
          assert.equal(await page.locator("#imagesList #visionMcpRow code").evaluate((c) => c.textContent.endsWith("/mcp/reroute/vision")), true);
          // the page keeps its width and never scrolls sideways
          const fit = await page.evaluate(() => ({
            page: document.documentElement.scrollWidth - document.documentElement.clientWidth,
            view: (() => { const v = document.querySelector("#view-image-models"); return v.scrollWidth - v.clientWidth; })(),
          }));
          assert.deepEqual(fit, { page: 0, view: 0 });
          shots.push([`${lang}-${width}-off`, await page.locator("#view-image-models").screenshot()]);
          // Settings no longer draws them, and its search doesn't find them
          await page.locator("#prefs").click();
          await openPart(page, "models");
          await settingsReady(page);
          assert.equal(await page.locator("#view-settings #imagesList, #view-settings #imageTimeoutRow").count(), 0, "not left behind in Settings");
          await page.locator("#setQ").fill(w.timeout);
          await page.waitForTimeout(150);
          assert.equal(await page.locator("#setNone").isVisible(), true, "Settings' search finds no image setting");
          assert.deepEqual(page.errors, []);
          await page.context().close();
        });
      }
    }

    // Account and Draw no longer depend on a second image MCP setup.
    for (const lang of ["en", "zh"]) {
      for (const width of [1100, 420]) {
        await t.test(`${lang} at ${width}px: no duplicate image MCP setup or legacy API calls`, async () => {
          const legacyCalls = [];
          const page = await open(lang, { state: "trialAvailable" }, "?view=reroute", width, legacyCalls);
          await page.locator("#rerouteSubCard").waitFor();
          assert.equal(await page.locator("#view-reroute .reroute-card").count(), 1, "subscription has one card");
          assert.equal(await page.locator("#view-reroute .reroute-identity").count(), 1);
          assert.equal(await page.locator("#view-reroute .reroute-product").count(), 2);
          assert.equal(await page.locator("#view-reroute pre, #view-reroute input[type=checkbox]").count(), 0);
          await page.locator('#nav button[data-view="image-models"]').click();
          await page.locator("#imagesList #imageMcpRow").waitFor();
          assert.equal(await page.locator("#view-image-models .row").count(), 5);
          assert.equal(await page.locator("#imageMcpLocal").count(), 0, "duplicate setup is removed");
          assert.equal(await page.locator("#view-image-models input, #view-image-models pre, #view-image-models [role=switch]").count(), 0);
          assert.equal(await page.locator("#imageMcpRow code").textContent(), "http://127.0.0.1:3425/mcp/reroute/image");
          assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), true);
          await page.locator("#prefs").click();
          await page.locator("#rerouteSubCard").waitFor();
          await page.locator('#nav button[data-view="image-models"]').click();
          await page.locator("#imagesList #imageMcpRow").waitFor();
          assert.deepEqual(legacyCalls, [], "neither page calls the legacy setup API");
          assert.deepEqual(page.errors, []);
          await page.context().close();
        });
      }
    }

    // The account page uses native-style groups without inventing account or billing fields.
    const signedIn = SIGNED_IN;
    const active = () => ({ state: "paidActive", canUseProxy: true, expiresAt: EXPIRES, leaseExpiresAt: EXPIRES });
    const accountWords = {
      en: { active: "Subscription active", trial: "Trial active", expired: "Subscription expired", unknown: "Subscription status unavailable", verify: "Subscription needs verification", try: "Trial", subscribe: "Subscribe", manage: "Manage subscription", refresh: "Refresh subscription", signout: "Sign out", signIn: "Sign in", cancel: "Cancel", confirm: "Confirm", refreshAccount: "Refresh account" },
      zh: { active: "已订阅", trial: "试用中", expired: "订阅已到期", unknown: "尚未获取订阅状态", verify: "订阅待验证", try: "试用", subscribe: "订阅", manage: "管理订阅", refresh: "刷新订阅", signout: "退出账户", signIn: "登录", cancel: "取消", confirm: "确认", refreshAccount: "刷新账户信息" },
      "zh-TW": { active: "已訂閱" }, ja: { active: "契約中" }, de: { active: "Abo aktiv" },
    };
    const removedAccountEntries = ["Restore subscription", "Recovery code", "Send recovery code", "Transfer subscription", "Device information", "Target device ID", "恢复订阅", "恢复验证码", "发送恢复验证码", "转移订阅", "设备信息", "目标设备 ID"];
    for (const lang of Object.keys(accountWords)) for (const [theme, width] of [["dark", 1200], ["light", 420]]) {
      await t.test(`${lang} at ${width}px: account identity, valid capabilities and real products in ${theme}`, async () => {
        const calls = [], page = await open(lang, active(), "?view=reroute", width, [], { account: signedIn, calls, theme });
        await page.locator("#reroutePlanAction").waitFor();
        assert.equal(await page.locator(".reroute-identity h1").textContent(), "Remocode");
        assert.equal(await page.locator(".reroute-identity-meta").textContent(), "hello@example.com");
        const identityLayout = await page.locator(".reroute-identity").evaluate((hero) => {
          const avatar = hero.querySelector(".reroute-avatar").getBoundingClientRect();
          const name = hero.querySelector("h1").getBoundingClientRect();
          const email = hero.querySelector(".reroute-identity-meta").getBoundingClientRect();
          return { height: hero.getBoundingClientRect().height, avatarWidth: avatar.width, textRight: name.left >= avatar.right && email.left >= avatar.right, textAligned: Math.abs(name.left - email.left) < 1 };
        });
        assert.ok(identityLayout.height <= (width < 600 ? 160 : 110), "身份卡片紧凑，窄窗口为操作按钮留出一行");
        assert.ok(identityLayout.avatarWidth <= 44, "已登录头像保持紧凑");
        assert.equal(identityLayout.textRight && identityLayout.textAligned, true, "姓名邮箱在头像右侧左对齐");
        assert.equal(await page.locator(".reroute-account-badge").textContent(), accountWords[lang].active);
        assert.equal(await page.locator(".reroute-avatar-pro").textContent(), "Pro");
        assert.equal(await page.locator(".reroute-feature-state.active").count(), 1);
        assert.equal(await page.locator(".reroute-plan-until").evaluate((e) => /\d/.test(e.textContent)), true);
        await page.waitForFunction(() => [...document.querySelectorAll(".reroute-products img")].every((i) => i.complete && i.naturalWidth > 0));
        assert.equal(await page.locator(".reroute-products img").count(), 2);
        assert.equal(await page.locator("#view-reroute").evaluate((v) => v.scrollWidth <= v.clientWidth), true);
        assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
        assert.equal(await page.locator("#view-reroute .reroute-card").count(), 1, "subscription has one card");
        assert.equal(await page.locator("#view-reroute details, #view-reroute input, #view-reroute code").count(), 0);
        assert.equal(await page.locator("#rerouteAccountCard button").count(), 2, "账户卡只保留刷新账户与退出");
        assert.equal(await page.locator(".reroute-subscription-note").count(), 0);
        assert.equal(await page.locator(".reroute-identity #rerouteAccountCard button").count(), 2, "账户操作都在顶部身份卡片内");
        assert.equal(await page.locator(".reroute-works").evaluate((e) => e.nextElementSibling === null), true, "底部不再显示账户管理分组");
        const actionLayout = await page.locator("#rerouteAccountCard").evaluate((actions) => {
          const hero = actions.closest("header").getBoundingClientRect(), rect = actions.getBoundingClientRect();
          const [refresh, logout] = [...actions.children].map((button) => button.getBoundingClientRect());
          return { contained: rect.left >= hero.left && rect.right <= hero.right && rect.bottom <= hero.bottom, aligned: Math.abs(refresh.top - logout.top) < 1 };
        });
        assert.equal(actionLayout.contained && actionLayout.aligned, true, "刷新和退出并排且不超出顶部卡片");
        assert.equal(await page.locator(".reroute-plan .reroute-plan-tools").count(), 1, "次要订阅操作位于套餐头部");
        assert.equal(await page.locator("#rerouteSubCard > .reroute-plan-tools").count(), 0, "不保留底部按钮栏");
        const accountText = await page.locator("#view-reroute").textContent();
        for (const label of removedAccountEntries) assert.equal(accountText.includes(label), false, `已移除旧入口：${label}`);
        assert.doesNotMatch(accountText, /paidActive|trialAvailable|User ID|USD|\$\d|installation-fixture/);
        await reach(page, page.locator(".reroute-product").first());
        await Promise.all([
          page.waitForResponse((r) => r.url().endsWith("/api/reroute/open") && r.request().postDataJSON()?.url === "https://remocode.cc/products/remocode-ide/"),
          page.locator(".reroute-product").first().click(),
        ]);
        assert.deepEqual(calls.at(-1), { path: "/api/reroute/open", body: { url: "https://remocode.cc/products/remocode-ide/" } });
        await reach(page, page.locator(".reroute-product").last());
        await Promise.all([
          page.waitForResponse((r) => r.url().endsWith("/api/reroute/open") && r.request().postDataJSON()?.url === "https://remocode.cc/products/rebrowser/"),
          page.locator(".reroute-product").last().click(),
        ]);
        assert.deepEqual(calls.at(-1), { path: "/api/reroute/open", body: { url: "https://remocode.cc/products/rebrowser/" } });
        if (lang === "zh") shots.push([`account-${theme}-${width}`, await page.locator("#view-reroute").screenshot()]);
        assert.deepEqual(page.errors, []);
        await page.context().close();
      });
    }
    await t.test("Chinese avatar uses the first two characters with a light ring", async () => {
      const page = await open("zh", active(), "?view=reroute", 1100, [], { account: { ...signedIn, account: { ...signedIn.account, displayName: "天易 罗" } } });
      await page.locator(".reroute-avatar > span").first().waitFor();
      assert.equal(await page.locator(".reroute-avatar > span").first().textContent(), "天易");
      const avatar = await page.locator(".reroute-avatar").evaluate((el) => {
        const style = getComputedStyle(el);
        return { background: style.backgroundColor, color: style.color, outline: style.outlineWidth, border: style.borderTopWidth };
      });
      assert.equal(avatar.background, "rgb(92, 107, 192)");
      assert.equal(avatar.color, "rgb(255, 255, 255)");
      assert.equal(avatar.outline, "1px");
      assert.equal(avatar.border, "3px");
      await page.context().close();
    });
    for (const lang of ["en", "zh"]) {
      const w = accountWords[lang];
      for (const [sub, label, action] of [
        [{ state: "trialAvailable" }, "Trial available", w.try],
        [{ ...active(), state: "trialActive" }, w.trial, w.subscribe],
        [{ state: "expired" }, w.expired, w.subscribe],
        [{ state: "unavailable" }, w.unknown, w.refresh],
        [{ ...active(), leaseExpiresAt: NOW() - 60 }, w.verify, w.refresh],
        [{ ...active(), expiresAt: NOW() - 60 }, w.verify, w.refresh],
        [{ ...active(), canUseProxy: "true" }, w.verify, w.refresh],
      ]) {
        await t.test(`${lang}: account action and capability follow ${sub.state} / ${sub.canUseProxy}`, async () => {
          const page = await open(lang, sub, "?view=reroute", 900, [], { account: signedIn });
          await page.locator("#reroutePlanAction").waitFor();
          assert.equal(await page.locator("#reroutePlanAction").textContent(), action);
          assert.equal(await page.locator("#rerouteSubCard button:not(#rerouteTray button)").evaluateAll((buttons) => buttons.every((b) => !!b.closest(".reroute-plan"))), true, "所有订阅按钮在套餐头部");
          if (label !== "Trial available") assert.equal(await page.locator(".reroute-account-badge").textContent(), label);
          const enabled = sub.state === "trialActive";
          assert.equal(await page.locator(".reroute-feature-state.active").count(), Number(enabled));
          assert.equal(await page.locator(".reroute-avatar-pro").count(), Number(enabled));
          assert.deepEqual(page.errors, []);
          await page.context().close();
        });
      }
      await t.test(`${lang}: trial confirmation, billing links and sign-out revoke subscription on this device`, async () => {
        const calls = [], page = await open(lang, { state: "trialAvailable" }, "?view=reroute", lang === "zh" ? 1200 : 1100, [], { account: signedIn, calls });
        await page.locator("#reroutePlanAction").click();
        await page.getByRole("alertdialog").getByRole("button", { name: w.cancel, exact: true }).click();
        assert.deepEqual(calls, [], "cancel does not activate a trial");
        await page.locator("#reroutePlanAction").click();
        await page.getByRole("alertdialog").getByRole("button", { name: w.confirm, exact: true }).click();
        await page.waitForFunction((label) => document.querySelector(".reroute-account-badge")?.textContent === label, w.trial);
        assert.deepEqual(calls[0], { path: "/api/reroute/subscription/trial", body: { confirm: true } });
        await Promise.all([
          page.waitForResponse((r) => r.url().endsWith("/api/reroute/open") && r.request().postDataJSON()?.url === "https://remocode.cc/me?product=reroute&action=checkout#reroute-subscription"),
          page.locator("#reroutePlanAction").click(),
        ]);
        assert.equal(calls.at(-1).body.url, "https://remocode.cc/me?product=reroute&action=checkout#reroute-subscription");
        await Promise.all([
          page.waitForResponse((r) => r.url().endsWith("/api/reroute/open") && r.request().postDataJSON()?.url === "https://remocode.cc/me?product=reroute&action=portal#reroute-subscription"),
          page.locator(".reroute-plan-tools").getByRole("button", { name: w.manage, exact: true }).click(),
        ]);
        assert.equal(calls.at(-1).body.url, "https://remocode.cc/me?product=reroute&action=portal#reroute-subscription");
        assert.equal(calls.some((call) => /\/subscription\/(checkout|portal)$/.test(call.path)), false, "订阅跳转不读取本机计费凭据");
        await page.getByRole("button", { name: w.signout, exact: true }).click();
        await page.getByRole("button", { name: w.signIn, exact: true }).waitFor();
        assert.equal(await page.locator(".reroute-avatar-pro, .reroute-feature-state.active, .reroute-account-badge.active").count(), 0);
        assert.equal(await page.locator("#reroutePlanAction").isDisabled(), true);
        for (const label of [w.try, w.subscribe, w.manage]) assert.equal(await page.getByRole("button", { name: label, exact: true }).count(), 0);
        assert.equal(await page.locator("#view-reroute details, #view-reroute input, #view-reroute code").count(), 0);
        for (const label of removedAccountEntries) assert.equal((await page.locator("#view-reroute").textContent()).includes(label), false, `退出后无旧入口：${label}`);
        if (lang === "zh") shots.push(["account-signed-out-1200", await page.locator("#view-reroute").screenshot()]);
        const billing = await page.evaluate(() => api("reroute/subscription"));
        assert.deepEqual(billing.subscription, { state: "signedOut", canUseProxy: false });
        await page.locator('#nav button[data-view="image-models"]').click();
        await page.locator("#imagesList #imageTimeoutRow").waitFor();
        assert.equal(await page.locator("#drawPro").count(), 0);
        await page.locator("#prefs").click();
        await page.getByRole("button", { name: w.signIn, exact: true }).waitFor();
        await Promise.all([
          page.waitForResponse((r) => r.url().endsWith("/api/reroute/account/start")),
          page.getByRole("button", { name: w.signIn, exact: true }).click(),
        ]);
        await page.locator(".reroute-identity").getByRole("button", { name: w.cancel, exact: true }).waitFor();
        assert.deepEqual(calls.at(-1), {path: "/api/reroute/account/start", body: {}});
        await page.locator(".reroute-identity").getByRole("button", { name: w.cancel, exact: true }).click();
        await page.getByRole("button", { name: w.signIn, exact: true }).waitFor();
        assert.deepEqual(page.errors, []);
        await page.context().close();
      });
      await t.test(`${lang}: account refresh preserves the view and scroll without exposing device IDs or calling legacy APIs`, async () => {
        const calls = [], legacyCalls = [];
        const page = await open(lang, { ...active(), deviceId: "private-device-a" }, "?view=reroute", 420, legacyCalls, { account: signedIn, calls });
        await page.locator("#rerouteAccountCard").waitFor();
        await page.setViewportSize({ width: 420, height: 400 });
        const view = page.locator("#view-reroute");
        const scroller = page.locator("#view-settings");
        const refresh = page.locator("#rerouteAccountCard").getByRole("button", { name: w.refreshAccount, exact: true });
        await reach(page, refresh);
        const position = await scroller.evaluate((v) => ({ top: v.scrollTop, left: v.scrollLeft }));
        assert.equal(position.top, 0, "账户操作在顶部，不再需要滚动到底部");
        const reads = [];
        page.on("request", (request) => {
          const pathname = new URL(request.url()).pathname;
          if (pathname === "/api/reroute/account" || pathname === "/api/reroute/subscription") reads.push(pathname);
        });
        await Promise.all([
          page.waitForResponse((r) => new URL(r.url()).pathname === "/api/reroute/account"),
          page.waitForResponse((r) => new URL(r.url()).pathname === "/api/reroute/subscription"),
          refresh.click(),
        ]);
        await page.waitForFunction(() => !document.querySelector("#view-reroute").hasAttribute("aria-busy"));
        assert.deepEqual(reads.sort(), ["/api/reroute/account", "/api/reroute/subscription"], "刷新重新读取账户及订阅");
        assert.equal(await view.isVisible(), true);
        assert.equal(await page.locator("#prefs").evaluate((b) => b.classList.contains("on")), true);
        assert.equal(await page.locator("#setTab-account").getAttribute("aria-selected"), "true");
        assert.deepEqual(await scroller.evaluate((v) => ({ top: v.scrollTop, left: v.scrollLeft })), position);
        assert.equal(await page.locator(".reroute-account-badge").textContent(), w.active);
        assert.equal(await page.locator(".reroute-feature-state.active, .reroute-avatar-pro").count(), 2);
        assert.equal(await page.locator("#rerouteAccountCard button").count(), 2);
        assert.equal(await view.locator("details, input, code").count(), 0);
        const accountText = await view.textContent();
        assert.doesNotMatch(accountText, /private-device-a|installation-fixture/);
        for (const label of removedAccountEntries) assert.equal(accountText.includes(label), false, `已移除旧入口：${label}`);
        assert.deepEqual(calls, [], "刷新无需提交操作或复制设备标识");
        assert.deepEqual(legacyCalls, [], "刷新不调用旧恢复、转移或图像兼容 API");
        assert.deepEqual(page.errors, []);
        await page.context().close();
      });
      await t.test(`${lang}: account failure keeps billing visible; billing failure never says expired`, async () => {
        const page = await open(lang, active(), "?view=reroute", 900, [], { accountError: true });
        await page.locator("#reroutePlanAction").waitFor();
        assert.equal(await page.locator(".reroute-account-badge").textContent(), w.unknown);
        assert.equal(await page.locator(".reroute-avatar-pro, .reroute-feature-state.active, .reroute-account-badge.active").count(), 0);
        assert.equal(await page.locator("#view-reroute details").count(), 0);
        assert.match(await page.locator(".reroute-identity").textContent(), /Account read failed/);
        await page.context().close();
        const failed = await open(lang, "forbidden", "?view=reroute", 900, [], { account: signedIn });
        await failed.locator("#reroutePlanAction").waitFor();
        assert.equal(await failed.locator(".reroute-identity h1").textContent(), "Remocode");
        assert.equal(await failed.locator(".reroute-account-badge").textContent(), w.unknown);
        assert.equal(await failed.locator(".reroute-feature-state.active").count(), 0);
        await failed.context().close();
        const stale = await open(lang, active(), "?view=reroute", 900, [], { account: signedIn, billingMessage: "Subscription read failed" });
        await stale.locator("#reroutePlanAction").waitFor();
        assert.equal(await stale.locator(".reroute-avatar-pro, .reroute-feature-state.active, .reroute-account-badge.active").count(), 0);
        assert.equal(await stale.locator(".reroute-account-badge").textContent(), w.unknown);
        assert.match(await stale.locator(".reroute-billing-error").textContent(), /Subscription read failed/);
        await stale.context().close();
      });
    }

    for (const lang of Object.keys(words)) {
      await t.test(`${lang}: browser sign-in automatically updates the account and stops polling`, async () => {
        const account = { ready: true, state: "signedOut" };
        const page = await open(lang, active(), "?view=reroute", 420, [], { account, clock: true });
        await page.locator("#rerouteAccount-sign-in").waitFor();
        let reads = 0;
        page.on("request", (r) => { if (new URL(r.url()).pathname === "/api/reroute/account") reads++; });
        await page.locator("#rerouteAccount-sign-in").click();
        await page.getByRole("dialog").getByRole("button", {name: /Google/}).click();
        await page.locator("#rerouteAccount-cancel").waitFor();
        // The browser callback changes backend state after the initial read.
        await page.route("**/api/reroute/account", (route) => route.fulfill({ json: signedIn }));
        const completed = page.waitForResponse((r) => r.url().endsWith("/api/reroute/account"));
        await page.clock.runFor(1500);
        await completed;
        await page.locator("#rerouteAccount-sign-out").waitFor();
        assert.equal(await page.locator(".reroute-identity h1").textContent(), "Remocode");
        assert.equal(await page.locator("#reroutePlanAction").isEnabled(), true);
        const finished = reads;
        await page.clock.runFor(5000);
        assert.equal(reads, finished, "signed-in accounts do not keep polling");
        assert.deepEqual(page.errors, []);
        await page.context().close();
      });
      await t.test(`${lang}: the account header refresh reads account and subscription instead of models`, async () => {
        const page = await open(lang, active(), "?view=reroute", 900, [], { account: { ready: true, state: "signedOut" } });
        await page.locator("#rerouteAccount-sign-in").waitFor();
        await page.route("**/api/reroute/account", (route) => route.fulfill({ json: signedIn }));
        const reads = [];
        page.on("request", (r) => { if (new URL(r.url()).pathname.startsWith("/api/")) reads.push(new URL(r.url()).pathname); });
        await page.locator("#sync").click();
        await page.locator("#rerouteAccount-sign-out").waitFor();
        assert.equal(reads.filter((p) => p === "/api/reroute/account").length, 1);
        assert.equal(reads.filter((p) => p === "/api/reroute/subscription").length, 1);
        assert.equal(reads.includes("/api/sync"), false);
        assert.equal(await page.locator("#sync").getAttribute("title"), await page.locator("#rerouteAccount-refresh-account").textContent().then((s) => s.trim()));
        assert.deepEqual(page.errors, []);
        await page.context().close();
      });
    }

    await t.test("pending sign-in survives a temporary account read failure without overlapping polls", async () => {
      const page = await open("en", active(), "?view=reroute", 900, [], { account: { ready: true, state: "authorizing" }, clock: true });
      await page.locator("#rerouteAccount-cancel").waitFor();
      let reads = 0, release;
      const held = new Promise((resolve) => { release = resolve; });
      await page.route("**/api/reroute/account", async (route) => {
        if (++reads === 1) {
          await held;
          return route.fulfill({ status: 503, json: { error: "Temporary account failure" } });
        }
        return route.fulfill({ json: signedIn });
      });
      try {
        const requested = page.waitForRequest((r) => r.url().endsWith("/api/reroute/account"));
        await page.clock.runFor(1500);
        await requested;
        await page.clock.runFor(5000);
        assert.equal(reads, 1, "a slow request does not start overlapping polls");
      } finally { release(); }
      await page.locator(".reroute-account-error").waitFor();
      await page.waitForFunction(() => !document.querySelector("#view-reroute").hasAttribute("aria-busy"));
      const recovered = page.waitForResponse((r) => r.url().endsWith("/api/reroute/account"));
      await page.clock.runFor(1500);
      await recovered;
      await page.locator("#rerouteAccount-sign-out").waitFor();
      assert.equal(reads, 2);
      assert.deepEqual(page.errors, []);
      await page.context().close();
    });

    await t.test("pending sign-in pauses outside the account page and stops after cancel", async () => {
      const page = await open("en", active(), "?view=reroute", 900, [], { account: { ready: true, state: "authorizing" }, clock: true });
      await page.locator("#rerouteAccount-cancel").waitFor();
      let reads = 0;
      page.on("request", (r) => { if (new URL(r.url()).pathname === "/api/reroute/account") reads++; });
      const polled = page.waitForResponse((r) => r.url().endsWith("/api/reroute/account"));
      await page.clock.runFor(1500);
      await polled;
      await page.waitForFunction(() => !document.querySelector("#view-reroute").hasAttribute("aria-busy"));
      assert.equal(reads, 1, "pending authorization is polled before leaving");
      reads = 0;
      await page.locator('#nav button[data-view="providers"]').click();
      await page.clock.runFor(5000);
      assert.equal(reads, 0, "leaving Account stops its polling");
      await page.locator("#prefs").click();
      await page.locator("#rerouteAccount-cancel").waitFor();
      await page.waitForFunction(() => !document.querySelector("#view-reroute").hasAttribute("aria-busy"));
      reads = 0;
      await openPart(page, "general");
      await page.clock.runFor(5000);
      assert.equal(reads, 0, "switching to another Settings tab stops polling");
      await openPart(page, "account");
      await page.locator("#rerouteAccount-cancel").waitFor();
      await page.locator("#rerouteAccount-cancel").click();
      await page.locator("#rerouteAccount-sign-in").waitFor();
      const canceled = reads;
      await page.clock.runFor(5000);
      assert.equal(reads, canceled, "canceling stops polling");
      assert.deepEqual(page.errors, []);
      await page.context().close();
    });

    for (const [lang, required, prompt, note] of [
      ["en", "Sign in required", "Sign in to view your subscription.", "Signing out also signs out of your subscription on this device."],
      ["zh", "需要登录", "登录后查看你的订阅。", "退出账户也会退出本设备上的订阅授权。"],
      ["zh-TW", "需要登入", "登入後查看你的訂閱。", "登出帳戶也會登出此裝置上的訂閱授權。"],
      ["ja", "ログインが必要です", "ログインして契約を確認してください。", "ログアウトすると、このデバイスの契約認証からもログアウトします。"],
      ["de", "Anmeldung erforderlich", "Melde dich an, um dein Abonnement anzuzeigen.", "Beim Abmelden wird auch dein Abonnement auf diesem Gerät abgemeldet."],
    ]) {
      await t.test(`${lang}: signed-out stale active billing never grants Pro`, async () => {
        const page = await open(lang, { ...active(), deviceId: "private-device-a" }, "?view=reroute", 420, [], { account: { ready: true, state: "signedOut" }, staleBilling: true });
        await page.locator("#reroutePlanAction").waitFor();
        assert.equal(await page.locator(".reroute-account-badge").textContent(), required);
        assert.equal(await page.locator(".reroute-plan-until").textContent(), prompt);
        assert.equal(await page.locator(".reroute-subscription-note").count(), 0);
        assert.equal((await page.locator("#view-reroute").textContent()).includes(note), false);
        assert.equal(await page.locator(".reroute-avatar-pro, .reroute-feature-state.active, .reroute-account-badge.active, #view-reroute details").count(), 0);
        assert.equal(await page.locator(".reroute-plan-tools button").count(), 0);
        assert.equal(await page.locator(".reroute-identity button").count(), 2);
        assert.equal(await page.locator("#reroutePlanAction").isDisabled(), true);
        assert.equal(await page.locator(".reroute-card").count(), 1, "subscription has one card");
        assert.doesNotMatch(await page.locator("#view-reroute").textContent(), /private-device-a|Valid until|有效期至|独立订阅|Independent|does not cancel/);
        assert.equal(await page.locator("#view-reroute").evaluate((v) => v.scrollWidth <= v.clientWidth), true);
        assert.deepEqual(page.errors, []);
        await page.context().close();
      });
    }
    for (const [name, account] of [
      ["account B", { ...signedIn, accountId: "account-b" }],
      ["missing account ID", { ...signedIn, accountId: undefined }],
      ["authorizing", { ready: true, state: "authorizing" }],
      ["notConfigured", { ready: false, state: "notConfigured" }],
      ["unavailable", { ready: true, state: "unavailable", message: "Account read failed" }],
    ]) {
      await t.test(`${name}: account A billing cannot expose Pro, expiry or device`, async () => {
        const page = await open("en", { ...active(), deviceId: "private-device-a" }, "?view=reroute", 900, [], { account, staleBilling: true });
        await page.locator("#reroutePlanAction").waitFor();
        assert.equal(await page.locator(".reroute-avatar-pro, .reroute-feature-state.active, .reroute-account-badge.active").count(), 0);
        assert.doesNotMatch(await page.locator("#view-reroute").textContent(), /private-device-a|Valid until/);
        if (account.state === "signedIn") assert.equal(await page.locator(".reroute-account-badge").textContent(), "Subscription needs verification");
        else assert.equal(await page.locator("#view-reroute details").count(), 0);
        assert.equal(await page.locator(".reroute-card").count(), 1, "subscription has one card");
        assert.deepEqual(page.errors, []);
        await page.context().close();
      });
    }
    await t.test("concurrent account loads discard late signed-in account A billing after sign-out", async () => {
      const page = await open("en", active(), "?view=reroute", 900, [], { account: signedIn });
      await page.locator(".reroute-avatar-pro").waitFor();
      let releaseAccount, releaseBilling;
      const heldAccount = new Promise((resolve) => { releaseAccount = resolve; });
      const heldBilling = new Promise((resolve) => { releaseBilling = resolve; });
      let accountReads = 0, billingReads = 0;
      await page.route("**/api/reroute/account", async (route) => {
        if (++accountReads === 1) { await heldAccount; return route.fulfill({ json: signedIn }); }
        return route.fulfill({ json: { ready: true, state: "signedOut" } });
      });
      await page.route("**/api/reroute/subscription", async (route) => {
        if (++billingReads === 1) { await heldBilling; return route.fulfill({ json: { subscription: { ...active(), accountId: "account-a", deviceId: "private-device-a" } } }); }
        return route.fulfill({ json: { subscription: { state: "signedOut", canUseProxy: false } } });
      });
      try {
        const requests = Promise.all([
          page.waitForRequest((r) => r.url().endsWith("/api/reroute/account")),
          page.waitForRequest((r) => r.url().endsWith("/api/reroute/subscription")),
        ]);
        await page.evaluate(() => { window.pendingAccountRead = window.loadRerouteAccount(); });
        await requests;
        await page.waitForFunction(() => document.querySelector("#view-reroute").getAttribute("aria-busy") === "true");
        await page.evaluate(() => window.loadRerouteAccount());
        assert.equal(await page.locator(".reroute-account-badge").textContent(), "Sign in required");
      } finally { releaseAccount(); releaseBilling(); }
      await page.evaluate(() => window.pendingAccountRead);
      assert.equal(await page.locator(".reroute-avatar-pro, .reroute-feature-state.active, .reroute-account-badge.active").count(), 0);
      assert.doesNotMatch(await page.locator("#view-reroute").textContent(), /private-device-a|Valid until/);
      assert.deepEqual(page.errors, []);
      await page.context().close();
    });

    // ---- Draw page remains freely usable with no Pro banner ----
    for (const lang of Object.keys(words)) {
      await t.test(`${lang}: Draw page stays free without any Pro card`, async () => {
        const page = await open(lang, { state: "unavailable" }, "?view=image-models");
        await page.locator("#imagesList #imageTimeoutRow").waitFor();
        assert.equal(await page.locator("#drawPro").count(), 0);
        assert.equal(await page.locator("#imagesList button.rt-cond").first().isEnabled(), true);
        assert.equal(await page.locator("#imagesList").evaluate((l) => l.hasAttribute("inert")), false);
        assert.deepEqual(page.errors, []);
        await page.context().close();
      });
    }

    await t.test("web mode renders Account center and opens authorize/billing URLs in browser", async () => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      t.after(() => browser.close());
      const context = await browser.newContext({ viewport: { width: 960, height: 780 }, reducedMotion: "reduce" });
      t.after(() => context.close());
      const page = await context.newPage();
      page.setDefaultTimeout(15000);
      const openedURLs = [];
      await page.addInitScript(() => {
        window.__openedURLs = [];
        window.open = (u) => { window.__openedURLs.push(String(u)); return { closed: false }; };
      });
      const calls = [];
      await page.route("**/*", async (route) => {
        const url = new URL(route.request().url());
        if (url.pathname === "/api/reroute/account/start") {
          calls.push({ path: url.pathname, body: route.request().postDataJSON() });
          return route.fulfill({ json: { opened: true, url: "https://remocode.cc/authorize/?app=reroute&callback_url=https%3A%2F%2Freroute.test%2F_reroute%2Faccount%2Fcallback" } });
        }
        return server("zh", { state: "signedOut", canUseProxy: false }, [], {
          web: true,
          account: { ready: true, state: "signedOut" },
          calls,
        })(route);
      });
      await page.goto("http://reroute.test/?view=reroute");
      await page.locator("#rerouteAccount-sign-in").waitFor();
      await page.locator("#rerouteAccount-sign-in").click();
      await page.waitForFunction(() => window.__openedURLs.length === 1);
      const urls = await page.evaluate(() => window.__openedURLs);
      assert.match(urls[0], /^https:\/\/remocode\.cc\/authorize\/\?app=reroute/);
      await page.context().close();
    });
  });
}
