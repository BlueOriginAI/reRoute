// A stale reply may still include custom groups and templates. Even then the
// Routing page exposes only aggregates of the same model and their provider priorities.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const automatic = { id: "auto-big", ref: "auto/big", name: "Big", auto: true };
const catalogModels = [
  { id: "a/big", name: "Big", provider: "a", providerName: "First", icon: "generic", context: 922000, images: true, efforts: ["low", "high", "ultra"] },
  { id: "b/big", name: "Big", provider: "b", providerName: "Second", icon: "openai", context: 872000 },
  { id: "a/big-fast", name: "Big Fast", provider: "a", providerName: "First", icon: "generic", context: 512000 },
  { id: "c/big-alt", name: "Big Alt", provider: "c", providerName: "Third", icon: "anthropic", context: 1000000, images: true },
];
const infoFor = (id) => {
  const m = catalogModels.find((x) => x.id === id);
  return { id, name: m.providerName, model: m.id.slice(m.id.indexOf("/") + 1), icon: m.icon, context: m.context, images: m.images, efforts: m.efforts };
};
function serve(lang, posts, options = {}) {
  let found = true, priority = [], added = [];
  const baseOrder = () => ["a/big", "b/big", ...added];
  const currentMembers = () => (priority.length ? priority : baseOrder());
  const groups = () => ({
    found,
    models: catalogModels,
    groups: [
      ...(found ? [{
        ...automatic,
        priority: priority.length > 0,
        members: currentMembers(),
        added: [...added],
        memberInfo: currentMembers().map(infoFor),
      }] : []),
      { id: "old-strategy", members: ["a/big", "b/small"], routing: "manual" },
    ],
    templates: [{ kind: "smart", group: { id: "template", members: ["a/big", "b/small"] } }],
    pools: [],
  });
  const state = { agents: [{ id: "claude", name: "Claude Code", path: "/test/claude", fields: [] }], profiles: [], settings: { lang, theme: "light" } };
  return async (r) => {
    const url = new URL(r.request().url());
    const json = (data) => r.fulfill({ json: data });
    if (url.pathname === "/boot.js") return r.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/wails/runtime.js") return r.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json(state);
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/gateway/trace") {
      if (url.searchParams.get("wait")) return new Promise(() => {});
      return json({ mine: true, now: new Date().toISOString(), seq: 1, totals: { requests: 0, rerouted: 0, errors: 0 }, routes: [] });
    }
    if (url.pathname === "/api/gateway/history") return json({ cut: false, days: [], routes: [] });
    if (url.pathname === "/api/groups") return json(groups());
    if (url.pathname === "/api/groups/priority") {
      const change = r.request().postDataJSON();
      posts.push(change);
      if (options.beforeSave && !(await options.beforeSave(change))) return r.fulfill({ status: 409, json: { error: "Priority save failed" } });
      assert.equal(change.id, automatic.id);
      priority = [...(change.members ?? change.providers)];
      return json(groups());
    }
    if (url.pathname === "/api/groups/members") {
      const change = r.request().postDataJSON();
      posts.push(change);
      if (options.beforeMemberSave && !(await options.beforeMemberSave(change))) return r.fulfill({ status: 409, json: { error: "Member save failed" } });
      assert.equal(change.id, automatic.id);
      if (change.add) {
        if (!added.includes(change.add)) added.push(change.add);
        if (priority.length) priority.push(change.add);
      } else if (change.remove) {
        added = added.filter((id) => id !== change.remove);
        priority = priority.filter((id) => id !== change.remove);
      }
      return json(groups());
    }
    if (url.pathname.startsWith("/api/groups/")) {
      posts.push(url.pathname);
      assert.equal(url.pathname, "/api/groups/found");
      found = r.request().postDataJSON().on;
      return json(groups());
    }
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true, url: "http://127.0.0.1:3999" } });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await r.fulfill({ body: await fs.readFile(file), contentType });
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh", "zh-TW", "ja", "de"]) {
    test(`${engine} ${lang}: routing groups show only automatic same-model aggregates`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch(process.env.CHROMIUM_EXECUTABLE ? { executablePath: process.env.CHROMIUM_EXECUTABLE } : { channel: "chromium" }));
      t.after(() => browser.close());
      const page = await browser.newPage({ viewport: { width: 420, height: 900 }, reducedMotion: "reduce" });
      const posts = [];
      await page.route("**/*", serve(lang, posts));
      await page.goto("http://reroute.test/?view=routing&newgroup=a%2Fbig");
      const row = page.locator(".rt-group[data-id=auto-big]");
      await row.waitFor();
      assert.match(await row.textContent(), /auto\/big/);
      assert.match(await row.textContent(), /First · Second/);
      assert.equal(await page.locator(".rt-group").count(), 1);
      assert.equal(await page.locator(".rt-gnames, .suffix-segs, #plainNamesSegs").count(), 0);
      await row.click();
      assert.equal(await page.locator("#rtNewGroup, .rt-gnew, .rt-gedit, .rt-gimportbtn, .rt-gtpl-card, .rt-gtplbtn").count(), 0);
      assert.deepEqual(posts, []);
      const toggle = row.locator(".rt-priority-toggle");
      const priority = row.locator(".rt-priority");
      const members = priority.locator(".rt-priority-provider").locator(".rt-priority-name");
      await toggle.click();
      assert.equal(await toggle.getAttribute("aria-expanded"), "true");
      assert.deepEqual(await members.allTextContents(), ["First", "Second"]);
      const ranks = priority.locator(".rt-priority-rank");
      assert.deepEqual(await ranks.allTextContents(), ["1", "2"]);
      assert.deepEqual(await priority.locator(".rt-priority-model").allTextContents(), ["big", "big"]);
      assert.deepEqual(await priority.locator(".mi-ctx").allTextContents(), ["922K", "872K"]);
      assert.equal(await priority.locator(".mi-img").count(), 1);
      assert.equal(await priority.locator(".mi-effort").count(), 1);
      const bounds = () => priority.locator(".rt-priority-provider").first().evaluate((item) => {
        const rect = item.getBoundingClientRect();
        const children = [...item.children].map((el) => el.getBoundingClientRect());
        return {
          fits: children.every((c) => c.left >= rect.left - 1 && c.right <= rect.right + 1),
          wrapped: children[2].top >= children[1].bottom,
        };
      });
      assert.deepEqual(await bounds(), { fits: true, wrapped: true });
      await page.setViewportSize({ width: 1120, height: 900 });
      assert.deepEqual(await bounds(), { fits: true, wrapped: false });
      await page.setViewportSize({ width: 420, height: 900 });
      assert.equal(await priority.locator("[data-provider=a][data-control=up]").isDisabled(), true);
      assert.equal(await priority.locator(".rt-priority-remove").count(), 0);
      await priority.locator("[data-provider=b][data-control=up]").click();
      await page.waitForFunction(() => document.querySelector(".rt-priority-provider").dataset.member === "b/big");
      assert.deepEqual(posts[0], { id: "auto-big", members: ["b/big", "a/big"] });
      assert.deepEqual(await members.allTextContents(), ["Second", "First"]);
      assert.deepEqual(await ranks.allTextContents(), ["1", "2"]);
      assert.equal(await page.evaluate(() => document.activeElement.dataset.control), "down");
      assert.equal(await page.evaluate(() => document.activeElement.dataset.member), "b/big");

      // Add a differently-named model from a third provider and a second model from First.
      const addBtn = priority.locator(".rt-priority-add");
      await addBtn.click();
      await page.locator("#pop.model-picker").waitFor();
      await page.locator("#q").fill("big-alt");
      await page.locator("#list li", { hasText: "Big Alt" }).click();
      await page.waitForFunction(() => document.querySelectorAll(".rt-priority-provider").length === 3);
      assert.deepEqual(posts[1], { id: "auto-big", add: "c/big-alt" });

      await addBtn.click();
      await page.locator("#pop.model-picker").waitFor();
      await page.locator("#q").fill("big-fast");
      await page.locator("#list li", { hasText: "Big Fast" }).click();
      await page.waitForFunction(() => document.querySelectorAll(".rt-priority-provider").length === 4);
      assert.deepEqual(posts[2], { id: "auto-big", add: "a/big-fast" });
      assert.equal(await addBtn.isDisabled(), true);
      assert.equal(await priority.locator(".rt-priority-remove").count(), 2);

      // Reorder the second model from First above Second; focus stays on that member.
      const moveFastUp = priority.locator('[data-member="a/big-fast"][data-control="up"]');
      await moveFastUp.click();
      await page.waitForFunction(() => document.querySelectorAll(".rt-priority-provider")[2]?.dataset.member === "a/big-fast");
      assert.deepEqual(posts[3], { id: "auto-big", members: ["b/big", "a/big", "a/big-fast", "c/big-alt"] });
      assert.equal(await page.evaluate(() => document.activeElement.dataset.member), "a/big-fast");

      // Narrow and wide rows with Remove still fit within the item bounds.
      for (const width of [420, 1120]) {
        await page.setViewportSize({ width, height: 900 });
        const fitsAll = await priority.locator(".rt-priority-provider").evaluateAll((items) => items.every((item) => {
          const rect = item.getBoundingClientRect();
          return [...item.children].every((c) => c.getBoundingClientRect().left >= rect.left - 1 && c.getBoundingClientRect().right <= rect.right + 1);
        }));
        assert.equal(fitsAll, true, `width ${width} overflowed`);
      }
      await page.setViewportSize({ width: 420, height: 900 });

      await page.reload();
      await row.waitFor();
      await toggle.click();
      assert.deepEqual(await members.allTextContents(), ["Second", "First", "First", "Third"]);
      await page.mouse.move(210, 450);
      await page.mouse.wheel(0, 500);
      await page.waitForTimeout(100);
      await priority.locator(".rt-priority-reset").click();
      await page.waitForFunction(() => document.querySelector(".rt-priority-provider").dataset.member === "a/big");
      assert.deepEqual(posts[4], { id: "auto-big", members: [] });
      assert.deepEqual(await members.allTextContents(), ["First", "Second", "Third", "First"]);
      assert.equal(await toggle.evaluate((el) => el === document.activeElement), true);

      // Remove one added model; it leaves the group and focus lands on Add model.
      await priority.locator('[data-member="c/big-alt"][data-control="remove"]').click();
      await page.waitForFunction(() => document.querySelectorAll(".rt-priority-provider").length === 3);
      assert.deepEqual(posts[5], { id: "auto-big", remove: "c/big-alt" });
      assert.equal(await addBtn.isDisabled(), false);
      assert.equal(await page.evaluate(() => document.activeElement.dataset.control), "add");

      await priority.locator('[data-member="a/big-fast"][data-control="remove"]').click();
      await page.waitForFunction(() => document.querySelectorAll(".rt-priority-provider").length === 2);
      assert.deepEqual(posts[6], { id: "auto-big", remove: "a/big-fast" });

      await page.locator(".rt-gfound [role=switch]").click();
      await page.waitForSelector(".rt-gnone");
      assert.equal(await page.locator(".rt-group").count(), 0);
      assert.deepEqual(posts, [
        { id: "auto-big", members: ["b/big", "a/big"] },
        { id: "auto-big", add: "c/big-alt" },
        { id: "auto-big", add: "a/big-fast" },
        { id: "auto-big", members: ["b/big", "a/big", "a/big-fast", "c/big-alt"] },
        { id: "auto-big", members: [] },
        { id: "auto-big", remove: "c/big-alt" },
        { id: "auto-big", remove: "a/big-fast" },
        "/api/groups/found",
      ]);
    });
  }

  test(`${engine}: a rejected priority save keeps the displayed order`, async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch(process.env.CHROMIUM_EXECUTABLE ? { executablePath: process.env.CHROMIUM_EXECUTABLE } : { channel: "chromium" }));
    t.after(() => browser.close());
    const page = await browser.newPage({ viewport: { width: 420, height: 900 }, reducedMotion: "reduce" });
    const posts = [];
    let reject;
    const pending = new Promise((resolve) => { reject = () => resolve(false); });
    await page.route("**/*", serve("en", posts, { beforeSave: () => pending }));
    await page.goto("http://reroute.test/?view=routing");
    const row = page.locator(".rt-group[data-id=auto-big]");
    await row.locator(".rt-priority-toggle").click();
    await page.mouse.move(210, 450);
    await page.mouse.wheel(0, 500);
    await page.waitForTimeout(100);
    const priority = row.locator(".rt-priority");
    const move = priority.getByRole("button", { name: "Move Second up" });
    await move.click();
    await page.waitForSelector(".rt-priority[aria-busy=true]");
    // A repeated action during a save must not start another request.
    await move.dispatchEvent("click");
    reject();
    await page.waitForFunction(() => document.querySelector("#status").textContent === "Priority save failed");
    assert.deepEqual(await priority.locator(".rt-priority-name").allTextContents(), ["First", "Second"]);
    assert.deepEqual(posts, [{ id: "auto-big", members: ["b/big", "a/big"] }]);
    assert.equal(await move.evaluate((el) => el === document.activeElement), true);
  });

  test(`${engine}: a rejected member add keeps the displayed members`, async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch(process.env.CHROMIUM_EXECUTABLE ? { executablePath: process.env.CHROMIUM_EXECUTABLE } : { channel: "chromium" }));
    t.after(() => browser.close());
    const page = await browser.newPage({ viewport: { width: 420, height: 900 }, reducedMotion: "reduce" });
    const posts = [];
    let reject;
    const pending = new Promise((resolve) => { reject = () => resolve(false); });
    await page.route("**/*", serve("en", posts, { beforeMemberSave: () => pending }));
    await page.goto("http://reroute.test/?view=routing");
    const row = page.locator(".rt-group[data-id=auto-big]");
    await row.locator(".rt-priority-toggle").click();
    await page.mouse.move(210, 450);
    await page.mouse.wheel(0, 500);
    await page.waitForTimeout(100);
    const priority = row.locator(".rt-priority");
    await priority.locator(".rt-priority-add").click();
    await page.locator("#pop.model-picker").waitFor();
    await page.locator("#q").fill("big-alt");
    await page.locator("#list li", { hasText: "Big Alt" }).click();
    await page.waitForSelector(".rt-priority[aria-busy=true]");
    reject();
    await page.waitForFunction(() => document.querySelector("#status").textContent === "Member save failed");
    assert.deepEqual(await priority.locator(".rt-priority-name").allTextContents(), ["First", "Second"]);
    assert.deepEqual(posts, [{ id: "auto-big", add: "c/big-alt" }]);
  });
}
