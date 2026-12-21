const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const assets = path.resolve(__dirname, "../assets");

function fixture(lang, signedIn) {
  const settings = { lang, theme: "light", tray: "panel", currency: "usd", textSize: 100, visionModels: [], imageGenModels: [], workbuddyCheckins: [], lanURLs: [] };
  return async (route) => {
    const url = new URL(route.request().url()), json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs=${JSON.stringify({ lang, theme: "light" })};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings });
    if (url.pathname === "/api/settings") return json(settings);
    if (url.pathname === "/api/reroute/account") return json({ ready: true, state: signedIn ? "signedIn" : "signedOut", account: signedIn ? { id: "account-a", name: "Example", email: "example@example.com" } : undefined });
    if (url.pathname === "/api/reroute/subscription") return json({ subscription: { state: signedIn ? "unavailable" : "signedOut", accountId: signedIn ? "account-a" : "" }, message: "" });
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: {} });
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const body = await fs.readFile(file).catch(() => null);
    return route.fulfill(body ? { body, contentType: { ".js": "text/javascript", ".css": "text/css", ".html": "text/html", ".png": "image/png", ".svg": "image/svg+xml" }[path.extname(file)] } : { status: 404 });
  };
}
for (const engine of process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"]) {
  test(`${engine}: device refresh keeps the card and updates its rows in place`, async (t) => {
    const browser = await (engine === "webkit" ? webkit : chromium).launch();
    t.after(() => browser.close());
    const page = await browser.newPage();
    page.setDefaultTimeout(7000);
    await page.route("**/*", fixture("zh", true));
    const snapshot = { signedIn: true, deviceName: "Host Mac", usedDevices: 2, maxDevices: 2, peers: [{ name: "Office Mac", online: false }] };
    let release;
    const pending = new Promise(resolve => { release = resolve; });
    await page.route("**/api/reroute/tunnel*", async route => {
      const refresh = new URL(route.request().url()).searchParams.has("refresh");
      if (refresh) await pending;
      await route.fulfill({ json: refresh ? { ...snapshot, peers: [{ name: "Office Mac", online: true }] } : snapshot });
    });
    await page.goto("http://reroute.test/?view=reroute");
    const card = page.locator("#rerouteTunnelCard");
    await card.getByText("离线", { exact: true }).waitFor();
    const original = await card.elementHandle();
    const button = page.getByRole("button", { name: "刷新设备" });
    try {
      await button.click();
      assert.equal(await card.getAttribute("aria-busy"), "true");
      assert.equal(await button.isDisabled(), true);
      assert.equal(await card.getByText("Office Mac").isVisible(), true);
    } finally {
      release();
    }
    await card.getByText("可连接", { exact: true }).waitFor();
    assert.equal(await original.evaluate(el => el === document.querySelector("#rerouteTunnelCard")), true);
    assert.equal(await button.isEnabled(), true);
  });
  test(`${engine}: host controls update only the selected peer`, async (t) => {
    const browser = await (engine === "webkit" ? webkit : chromium).launch();
    t.after(() => browser.close());
    const page = await browser.newPage();
    const changes = [];
    const peer = { deviceId: "a".repeat(64), name: "Office Mac", concurrency: 16, outgoing: { calls: 7, tokens: 211, active: 2 } };
    const second = { deviceId: "b".repeat(64), name: "Laptop", outgoing: { calls: 0, tokens: 0, active: 0 } };
    const snapshot = () => ({ signedIn: true, deviceName: "Host", incoming: { devices: 2, calls: 12, tokens: 415, active: 3 }, usedDevices: 3, maxDevices: 4, peers: [peer, second] });
    await page.route("**/*", fixture("zh", true));
    await page.route("**/api/reroute/tunnel", route => route.fulfill({ json: snapshot() }));
    await page.route("**/api/reroute/tunnel/peer-access", route => {
      const change = route.request().postDataJSON();
      changes.push(change);
      Object.assign(peer, change);
      return route.fulfill({ json: snapshot() });
    });
    await page.goto("http://reroute.test/?view=reroute");
    const row = page.locator(".reroute-data-row").filter({ has: page.getByRole("heading", {name: "Office Mac"}) });
    await row.getByText("今日 7 次调用 · 211 Token").waitFor();
    const host = page.locator(".reroute-data-row").filter({ has: page.getByRole("heading", {name: "Host"}) });
    await host.getByText("2 台设备访问本机", {exact: true}).waitFor();
    await host.getByText("今日 12 次调用 · 415 Token").waitFor();
    await host.getByText("3 个进行中").waitFor();
    await row.getByText("本机调用该设备").waitFor();
    await row.getByText("2 个进行中").waitFor();
    assert.equal(await page.getByText(/并发上限/).count(), 0);
    assert.equal(await row.getByRole("spinbutton").count(), 0);
    assert.equal(await row.getByRole("button", { name: "保存" }).count(), 0);
    await row.getByRole("button", { name: "撤销访问" }).click();
    await page.getByRole("button", { name: "确认", exact: true }).click();
    await row.getByRole("button", { name: "恢复访问" }).waitFor();
    await row.getByRole("button", { name: "恢复访问" }).click();
    await row.getByRole("button", { name: "撤销访问" }).waitFor();
    assert.deepEqual(changes, [{ deviceId: peer.deviceId, revoked: true }, { deviceId: peer.deviceId, revoked: false }]);
    assert.equal(await page.locator(".reroute-data-row").filter({ has: page.getByRole("heading", {name: "Laptop"}) }).getByText("今日 0 次调用 · 0 Token", { exact: true }).isVisible(), true);
  });
  test(`${engine}: device presence and tunnel recovery expose the correct actions`, async (t) => {
    const browser = await (engine === "webkit" ? webkit : chromium).launch();
    t.after(() => browser.close());
    const page = await browser.newPage();
    await page.route("**/*", fixture("zh", true));
    await page.route("**/api/reroute/tunnel", route => route.fulfill({ json: {
      signedIn: true, peers: [
        { name: "Laptop", deviceOnline: true, online: false },
        { name: "Office Mac", online: true, reconnecting: true },
      ],
    } }));
    await page.goto("http://reroute.test/?view=reroute");
    const card = page.locator("#rerouteTunnelCard");
    await card.getByText("在线 · 未开启远程调用", { exact: true }).waitFor();
    const fixing = card.locator(".reroute-data-row").filter({ hasText: "Office Mac" });
    await fixing.getByText("正在重新连接", { exact: true }).first().waitFor();
    const fixingSwitch = fixing.getByRole("switch", { name: "连接" });
    assert.equal(await fixingSwitch.getAttribute("aria-checked"), "true");
    assert.equal(await fixingSwitch.isEnabled(), true);
    const laptopSwitch = card.locator(".reroute-data-row").filter({ hasText: "Laptop" }).getByRole("switch", { name: "连接" });
    assert.equal(await laptopSwitch.getAttribute("aria-checked"), "false");
    assert.equal(await laptopSwitch.isDisabled(), true);
  });
  test(`${engine}: peer connection switch separates desired state from link state and auto-recovers`, async (t) => {
    const browser = await (engine === "webkit" ? webkit : chromium).launch();
    t.after(() => browser.close());
    const page = await browser.newPage();
    page.setDefaultTimeout(7000);
    const nowSec = Math.floor(Date.now() / 1000);
    await page.clock.install({ time: nowSec * 1000 });
    await page.route("**/*", fixture("zh", true));
    await page.route("**/api/reroute/account*", route => route.fulfill({
      json: { ready: true, state: "signedIn", canSignOut: true, accountId: "account-a", account: { displayName: "Example", email: "example@example.com" } },
    }));
    await page.route("**/api/reroute/subscription*", route => route.fulfill({
      json: { subscription: { state: "paidActive", accountId: "account-a", canUseProxy: true, expiresAt: nowSec + 30 * 86400, leaseExpiresAt: nowSec + 86400 }, message: "" },
    }));
    let phase = "initial";
    await page.route("**/api/reroute/tunnel", route => {
      if (phase === "failed") {
        return route.fulfill({ json: { signedIn: true, proActive: true, deviceName: "Host", usedDevices: 2, maxDevices: 2, peers: [{ deviceId: "p-1", name: "Office Mac", online: true, desired: true, connected: true, connectState: "connected", mode: "relay", latencyMs: 18 }] } });
      }
      return route.fulfill({ json: { signedIn: true, proActive: true, deviceName: "Host", usedDevices: 2, maxDevices: 2, peers: [{ deviceId: "p-1", name: "Office Mac", online: true }] } });
    });
    await page.route("**/api/reroute/tunnel/connect", route => {
      phase = "failed";
      return route.fulfill({ json: { signedIn: true, proActive: true, deviceName: "Host", usedDevices: 2, maxDevices: 2, peers: [{ deviceId: "p-1", name: "Office Mac", online: false, desired: true, connected: false, connectState: "failed", connectError: "Tunnel relay temporarily unavailable." }] } });
    });
    await page.route("**/api/reroute/tunnel/disconnect", route => {
      phase = "disconnected";
      return route.fulfill({ json: { signedIn: true, proActive: true, deviceName: "Host", usedDevices: 2, maxDevices: 2, peers: [{ deviceId: "p-1", name: "Office Mac", online: true, desired: false, connected: false }] } });
    });

    await page.goto("http://reroute.test/?view=reroute");
    const row = page.locator("#rerouteTunnelCard .reroute-data-row").filter({ hasText: "Office Mac" });
    const sw = row.getByRole("switch", { name: "连接" });
    await sw.waitFor();
    assert.equal(await sw.isEnabled(), true);
    assert.equal(await sw.getAttribute("aria-checked"), "false");

    await sw.click();
    await row.getByText("连接失败", { exact: true }).waitFor();
    await row.getByText(/自动重试中/).waitFor();
    assert.equal(await sw.getAttribute("aria-checked"), "true");
    assert.equal(await sw.isEnabled(), true);

    const pollDone = page.waitForResponse(r => r.url().endsWith("/api/reroute/tunnel"));
    await page.clock.fastForward(3100);
    await pollDone;
    await row.getByText("已连接", { exact: true }).waitFor();
    await row.getByText("加密中继 · 18 ms", { exact: true }).waitFor();
    assert.equal(await sw.getAttribute("aria-checked"), "true");

    await sw.click();
    await row.getByText("可连接", { exact: true }).waitFor();
    assert.equal(await sw.getAttribute("aria-checked"), "false");
  });
  test(`${engine}: peer connection switch disables enabling offline or hosting-off peers while allowing disconnect`, async (t) => {
    const browser = await (engine === "webkit" ? webkit : chromium).launch();
    t.after(() => browser.close());
    const page = await browser.newPage();
    page.setDefaultTimeout(7000);
    const nowSec = Math.floor(Date.now() / 1000);
    await page.route("**/*", fixture("zh", true));
    await page.route("**/api/reroute/account*", route => route.fulfill({
      json: { ready: true, state: "signedIn", canSignOut: true, accountId: "account-a", account: { displayName: "Example", email: "example@example.com" } },
    }));
    await page.route("**/api/reroute/subscription*", route => route.fulfill({
      json: { subscription: { state: "paidActive", accountId: "account-a", canUseProxy: true, expiresAt: nowSec + 30 * 86400, leaseExpiresAt: nowSec + 86400 }, message: "" },
    }));
    const connectedIds = [];
    const disconnectedIds = [];
    let studioDesired = true;
    const basePeers = [
      { deviceId: "p-ready", name: "Ready Mac", deviceOnline: true, online: true },
      { deviceId: "p-hosting-off", name: "MacBook Air", deviceOnline: true, online: false },
      { deviceId: "p-offline", name: "Home PC", deviceOnline: false, online: false },
    ];
    await page.route("**/api/reroute/tunnel", route => route.fulfill({
      json: {
        signedIn: true,
        proActive: true,
        deviceName: "Host",
        usedDevices: 4,
        maxDevices: 4,
        peers: [
          ...basePeers,
          studioDesired
            ? { deviceId: "p-wanted-off", name: "Studio Mac", deviceOnline: true, online: false, desired: true, connected: false, connectState: "failed", connectError: "Remote connections are currently disabled on this host device." }
            : { deviceId: "p-wanted-off", name: "Studio Mac", deviceOnline: true, online: false, desired: false, connected: false },
        ],
      },
    }));
    await page.route("**/api/reroute/tunnel/connect", route => {
      const payload = route.request().postDataJSON();
      connectedIds.push(payload?.deviceId);
      return route.fulfill({ status: 400, json: { error: "unexpected connect call" } });
    });
    await page.route("**/api/reroute/tunnel/disconnect", route => {
      const payload = route.request().postDataJSON();
      disconnectedIds.push(payload?.deviceId);
      studioDesired = false;
      return route.fulfill({
        json: {
          signedIn: true,
          proActive: true,
          deviceName: "Host",
          usedDevices: 4,
          maxDevices: 4,
          peers: [
            ...basePeers,
            { deviceId: "p-wanted-off", name: "Studio Mac", deviceOnline: true, online: false, desired: false, connected: false },
          ],
        },
      });
    });

    await page.goto("http://reroute.test/?view=reroute");
    const card = page.locator("#rerouteTunnelCard");

    const readySwitch = card.locator(".reroute-data-row").filter({ hasText: "Ready Mac" }).getByRole("switch", { name: "连接" });
    await readySwitch.waitFor();
    assert.equal(await readySwitch.getAttribute("aria-checked"), "false");
    assert.equal(await readySwitch.getAttribute("aria-disabled"), null);
    assert.equal(await readySwitch.isEnabled(), true);

    const hostingOffRow = card.locator(".reroute-data-row").filter({ hasText: "MacBook Air" });
    await hostingOffRow.getByText("在线 · 未开启远程调用", { exact: true }).waitFor();
    const hostingOffSwitch = hostingOffRow.getByRole("switch", { name: "连接" });
    assert.equal(await hostingOffSwitch.getAttribute("aria-checked"), "false");
    assert.equal(await hostingOffSwitch.getAttribute("aria-disabled"), "true");
    assert.equal(await hostingOffSwitch.isEnabled(), true);
    assert.equal(await hostingOffSwitch.getAttribute("title"), "在线 · 未开启远程调用");

    await hostingOffSwitch.click();
    const hostingDialog = page.getByRole("alertdialog");
    await hostingDialog.waitFor();
    await hostingDialog.getByRole("heading", { name: "对方未开启远程调用" }).waitFor();
    await hostingDialog.getByText("请先在「MacBook Air」上开启「允许远程连接」，再从本机连接。", { exact: true }).waitFor();
    assert.equal(await hostingOffSwitch.getAttribute("aria-checked"), "false");
    assert.deepEqual(connectedIds, []);
    await hostingDialog.getByRole("button", { name: "知道了" }).click();
    await hostingDialog.waitFor({ state: "detached" });

    const offlineRow = card.locator(".reroute-data-row").filter({ hasText: "Home PC" });
    await offlineRow.getByText("离线", { exact: true }).waitFor();
    const offlineSwitch = offlineRow.getByRole("switch", { name: "连接" });
    assert.equal(await offlineSwitch.getAttribute("aria-checked"), "false");
    assert.equal(await offlineSwitch.getAttribute("aria-disabled"), "true");
    assert.equal(await offlineSwitch.getAttribute("title"), "离线");

    await offlineSwitch.click();
    const offlineDialog = page.getByRole("alertdialog");
    await offlineDialog.waitFor();
    await offlineDialog.getByRole("heading", { name: "设备已离线" }).waitFor();
    await offlineDialog.getByText("「Home PC」当前离线。请先在该设备上打开 reRoute 并开启「允许远程连接」。", { exact: true }).waitFor();
    assert.equal(await offlineSwitch.getAttribute("aria-checked"), "false");
    assert.deepEqual(connectedIds, []);
    await page.keyboard.press("Escape");
    await offlineDialog.waitFor({ state: "detached" });

    const studioRow = card.locator(".reroute-data-row").filter({ hasText: "Studio Mac" });
    const studioSwitch = studioRow.getByRole("switch", { name: "连接" });
    assert.equal(await studioSwitch.getAttribute("aria-checked"), "true");
    assert.equal(await studioSwitch.getAttribute("aria-disabled"), null);
    assert.equal(await studioSwitch.isEnabled(), true);

    await studioSwitch.click();
    await studioRow.getByText("在线 · 未开启远程调用", { exact: true }).waitFor();
    assert.deepEqual(disconnectedIds, ["p-wanted-off"]);
    assert.equal(await studioSwitch.getAttribute("aria-checked"), "false");
    assert.equal(await studioSwitch.getAttribute("aria-disabled"), "true");

    await studioSwitch.click();
    const secondDialog = page.getByRole("alertdialog");
    await secondDialog.waitFor();
    await secondDialog.getByRole("heading", { name: "对方未开启远程调用" }).waitFor();
    await secondDialog.getByRole("button", { name: "知道了" }).click();
    await secondDialog.waitFor({ state: "detached" });
    assert.deepEqual(connectedIds, []);
  });
  test(`${engine}: tunnel guide opens from the subscription row without Pro`, async (t) => {
    const browser = await (engine === "webkit" ? webkit : chromium).launch();
    t.after(() => browser.close());
    const page = await browser.newPage({ viewport: { width: 420, height: 620 } });
    await page.route("**/*", fixture("zh", false));
    await page.goto("http://reroute.test/?view=reroute");
    const row = page.locator("#rerouteSubCard .reroute-feature").first();
    await row.waitFor();
    const trigger = page.getByRole("button", { name: "跨设备安全远程穿透" });
    assert.equal(await trigger.count(), 1, "the tunnel feature opens its guide");
    await row.getByText("需要 Pro").click();
    const guide = page.getByRole("dialog", { name: "跨设备安全远程穿透" });
    await guide.waitFor();
    assert.equal(await guide.locator("figure").getByText("加密中继").isVisible(), true);
    assert.equal(await guide.locator("ol > li").count(), 3);
    assert.equal(await guide.evaluate(e => e.scrollWidth <= e.clientWidth), true);
    await page.keyboard.press("Escape");
    await guide.waitFor({ state: "detached" });
    assert.equal(await trigger.evaluate(e => document.activeElement === e), true);
    await page.keyboard.press("Enter");
    await guide.getByRole("button", { name: "关闭" }).click();
    await guide.waitFor({ state: "detached" });
  });
  test(`${engine}: account card omits the status bar shortcut`, async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    for (const lang of ["en", "zh", "zh-TW", "ja", "de"]) for (const width of [420, 1100]) for (const signedIn of [false, true]) await t.test(`${lang} ${width}px ${signedIn ? "signed in" : "signed out"}`, async (st) => {
      const context = await browser.newContext({ viewport: { width, height: 1000 }, reducedMotion: "reduce" }); st.after(() => context.close());
      const page = await context.newPage(), errors = []; page.setDefaultTimeout(7000);
      page.on("pageerror", (e) => errors.push(e.message));
      await page.route("**/*", fixture(lang, signedIn));
      await page.goto("http://reroute.test/?view=reroute");
      await page.locator("#rerouteSubCard .reroute-feature").first().waitFor();
      assert.equal(await page.locator("#prefs.on").count(), 1, "Account routes into Settings");
      assert.equal(await page.locator("#setTab-account").getAttribute("aria-selected"), "true");
      assert.equal(await page.locator("#rerouteSubCard .reroute-feature").count(), 2, "remote tunnel and core gateway & creative tools remain");
      assert.equal(await page.locator("#rerouteTray, #rerouteTrayConfigure, #rerouteTrayControls").count(), 0);
      assert.equal(await page.locator(".reroute-account-error").count(), 0, "missing cache is a refresh prompt");
      assert.equal(await page.locator("#reroutePlanAction").isEnabled(), signedIn);
      assert.equal(await page.locator(".reroute-account-page").evaluate((e) => e.scrollWidth <= e.clientWidth), true);
      assert.deepEqual(errors, []);
    });
  });
  test(`${engine}: tunnel card shows at once while devices load`, async (t) => {
    const browser = await (engine === "webkit" ? webkit : chromium).launch();
    t.after(() => browser.close());
    const page = await browser.newPage();
    page.setDefaultTimeout(7000);
    await page.route("**/*", fixture("zh", true));
    const nowSec = Math.floor(Date.now() / 1000);
    await page.route("**/api/reroute/account*", route => route.fulfill({
      json: { ready: true, state: "signedIn", canSignOut: true, accountId: "account-a", account: { displayName: "Example", email: "example@example.com" } },
    }));
    await page.route("**/api/reroute/subscription*", route => route.fulfill({
      json: { subscription: { state: "paidActive", accountId: "account-a", canUseProxy: true, expiresAt: nowSec + 30 * 86400, leaseExpiresAt: nowSec + 86400 }, message: "" },
    }));
    let release;
    const pending = new Promise(resolve => { release = resolve; });
    await page.route("**/api/reroute/tunnel*", async route => {
      await pending;
      await route.fulfill({ json: { signedIn: true, proActive: true, deviceName: "Host Mac", usedDevices: 1, maxDevices: 2, peers: [] } });
    });
    try {
      await page.goto("http://reroute.test/?view=reroute");
      const card = page.locator("#rerouteTunnelCard");
      await card.getByText("正在读取设备…").waitFor();
      assert.equal(await page.locator("#rerouteTunnelUpsell").count(), 0);
    } finally {
      release();
    }
    const card = page.locator("#rerouteTunnelCard");
    await card.getByRole("heading", { name: "Host Mac" }).waitFor();
    assert.equal(await card.getAttribute("data-state"), "devices");
  });
  test(`${engine}: non-member tunnel card opens the subscription page`, async (t) => {
    const browser = await (engine === "webkit" ? webkit : chromium).launch();
    t.after(() => browser.close());
    for (const kind of ["signedOut", "expired"]) {
      const page = await browser.newPage();
      page.setDefaultTimeout(7000);
      await page.route("**/*", fixture("zh", kind === "expired"));
      if (kind === "expired") {
        await page.route("**/api/reroute/account*", route => route.fulfill({
          json: { ready: true, state: "signedIn", canSignOut: true, accountId: "account-a", account: { displayName: "Example", email: "example@example.com" } },
        }));
        await page.route("**/api/reroute/subscription*", route => route.fulfill({
          json: { subscription: { state: "expired", accountId: "account-a" }, message: "" },
        }));
        await page.route("**/api/reroute/tunnel*", route => route.fulfill({
          json: { signedIn: true, proActive: false, peers: [] },
        }));
      }
      const opened = [];
      await page.route("**/api/reroute/open", route => {
        opened.push(route.request().postDataJSON());
        return route.fulfill({ json: { opened: true } });
      });
      await page.goto("http://reroute.test/?view=reroute");
      const upsell = page.locator("#rerouteTunnelUpsell");
      await upsell.waitFor();
      const text = await upsell.textContent();
      assert.equal(text.includes("跨设备安全远程穿透"), false);
      await upsell.click();
      assert.deepEqual(opened, [{ url: "https://remocode.cc/me?product=reroute&action=checkout#reroute-subscription" }]);
      await page.close();
    }
  });
}
