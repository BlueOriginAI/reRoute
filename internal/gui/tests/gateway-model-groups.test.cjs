// Run with Node's test runner and Playwright on the module path; see README.md.
// The Gateway page's top is the user's model groups (renderModelGroups in
// app.js): each a row with its name, how many models, their names and the id
// the gateway serves it as (group/<id>), over the gateway's status card. A
// user with none sees one example row made of models reRoute serves, whose
// Use these models opens the editor with them ticked; nothing is saved until
// Save. A saved row opens the same editor, which deletes it. The Providers
// page's foot holds the pools (Several accounts or keys), not the Gateway
// page. English and Chinese, both engines, wide and narrow; no backend.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");

const MODELS = [
  { id: "relay/m1", name: "m1", providerName: "Relay", icon: "generic" },
  { id: "relay/m2", name: "m2", providerName: "Relay", icon: "generic" },
  { id: "alt/m3", name: "m3", providerName: "Alt", icon: "generic" },
];
const POOLS = [{ provider: "relay", name: "Relay", icon: "generic", kind: "key", who: ["relay-a", "relay-b"], routing: "", affinity: "" }];

// server answers the shell's boot, the gateway page's draws and the group
// editor's saves, keeping the groups it was given and the ones written
function server(lang, posts, { groups = [], pools = [] } = {}) {
  let gs = groups;
  let models = MODELS.map((m) => ({ ...m }));
  const state = () => ({ groups: gs, models, pools });
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true,gateway:true};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" } });
    if (url.pathname === "/api/providers") return json({ providers: [{ id: "relay", name: "Relay", on: true, models: ["m1", "m2"], agents: [] }], agents: [], presets: [], excluded: [],
      gateway: { url: "http://127.0.0.1:3425", lan: false, running: true, mine: true, window: true, models: 0, calls: [], groups: [], archive: {} } });
    if (url.pathname === "/api/groups") return json(state());
    if (url.pathname === "/api/groups/save") {
      const body = req.postDataJSON();
      posts.push(["save", body]);
      const id = body.id || "mine";
      const was = gs.find((g) => g.id === id);
      gs = [...gs.filter((g) => g.id !== id), { id, name: body.name, members: body.members, ref: "group/" + id, routing: was ? was.routing : "order", exposed: was ? was.exposed : true,
        memberInfo: body.members.map((m) => ({ id: m, model: MODELS.find((x) => x.id === m)?.name || m, ready: true })) }];
      return json(state());
    }
    if (url.pathname === "/api/groups/route") {
      const { id, routing } = req.postDataJSON();
      posts.push(["route", { id, routing }]);
      gs = gs.map((g) => (g.id === id ? { ...g, routing } : g));
      return json(state());
    }
    if (url.pathname === "/api/groups/expose") {
      const { kind, id, on } = req.postDataJSON();
      posts.push(["expose", { kind, id, on }]);
      if (kind === "group") gs = gs.map((g) => (g.id === id ? { ...g, exposed: on } : g));
      else models = models.map((m) => (m.id === id ? { ...m, exposed: on } : m));
      return json(state());
    }
    if (url.pathname === "/api/groups/delete") {
      const { id } = req.postDataJSON();
      posts.push(["delete", id]);
      gs = gs.filter((g) => g.id !== id);
      return json(state());
    }
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/window/fit") return route.fulfill({ status: 204 });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); }
    catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

const W = {
  en: { head: "Model groups", example: "Example group", use: "Use these models", save: "Save", del: "Delete", cancel: "Cancel", name: "Group name", pools: "Several accounts or keys", models3: "3 models", smart: "Smart", inOrder: "In order" },
  zh: { head: "模型分组", example: "示例分组", use: "用这些模型", save: "保存", del: "删除", cancel: "取消", name: "分组名称", pools: "多账号 / 多 Key", models3: "3 个模型", smart: "智能", inOrder: "按顺序" },
};

async function open(engine, lang, view, opts, t) {
  const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
  t.after(() => browser.close());
  const page = await browser.newPage({ viewport: { width: opts.width, height: 760 }, reducedMotion: "reduce" });
  page.setDefaultTimeout(5000);
  const errors = [], posts = [];
  page.on("pageerror", (error) => errors.push(error.message));
  await page.route("**/*", server(lang, posts, opts));
  await page.goto(`http://reroute.test/?view=${view}`);
  return { page, errors, posts };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh"]) {
    for (const width of [1100, 420]) {
      test(`${engine} ${lang} ${width}px: no group yet is one example row, whose models the editor opens with`, async (t) => {
        const { page, errors, posts } = await open(engine, lang, "gateway", { width }, t);
        const box = page.locator("#pvGroups");
        await box.waitFor();
        assert.equal((await box.locator(".pv-gh .label").textContent()).trim(), W[lang].head);
        const example = box.locator(".pv-group.example");
        await example.waitFor();
        assert.equal((await example.locator(".name").textContent()).includes(W[lang].example), true);
        assert.equal(await box.locator(".pv-gref").count(), 0, "nothing is served yet");
        // the editor opens with the example's three models ticked, and
        // writes nothing until Save
        await example.locator(".pv-guse").click();
        const ed = page.locator(".pv-geditor");
        await ed.waitFor();
        assert.equal(await ed.locator(".pv-gmodel input:checked").count(), 3);
        assert.equal(posts.length, 0);
        await ed.locator(".pv-grow input").fill("Mine");
        await ed.getByRole("button", { name: W[lang].save }).click();
        await page.waitForFunction(() => document.querySelector(".pv-group.example") === null);
        assert.equal(posts.length, 1);
        assert.equal(posts[0][0], "save");
        assert.deepEqual(posts[0][1], { id: "", name: "Mine", members: ["relay/m1", "relay/m2", "alt/m3"] });
        // the saved group is a row with its id the gateway serves, and
        // defaults to In order
        const row = page.locator('.pv-group[data-id="mine"]');
        await row.waitFor();
        assert.equal((await row.locator(".pv-gref").textContent()).trim(), "group/mine");
        assert.equal((await row.locator(".badge").first().textContent()).trim(), W[lang].models3);
        await row.click();
        assert.equal(await page.locator('.pv-gitem[data-id="mine"] .pv-groute .opt.on').textContent(), W[lang].inOrder);
        assert.deepEqual(errors, []);
      });

      test(`${engine} ${lang} ${width}px: a group's row opens its models, which move, and + opens the editor`, async (t) => {
        const groups = [{ id: "mine", name: "Mine", ref: "group/mine", routing: "order", exposed: true, members: ["relay/m1", "relay/m2", "alt/m3"],
          memberInfo: MODELS.map((m) => ({ id: m.id, model: m.name, ready: true })) }];
        const { page, errors, posts } = await open(engine, lang, "gateway", { width, groups }, t);
        const row = page.locator('.pv-group[data-id="mine"]');
        await row.waitFor();
        assert.equal(await page.locator(".pv-group.example").count(), 0, "an example only stands where there is none");
        // the row opens the group's models in place, not the editor
        await row.click();
        assert.equal(await page.locator(".pv-geditor").count(), 0, "a row opens its models, not the editor");
        const panel = page.locator('.pv-gitem[data-id="mine"] .pv-gmembers');
        await panel.waitFor();
        const names = () => panel.locator(".pv-gm .name").allTextContents().then((a) => a.map((s) => s.trim()));
        assert.deepEqual(await names(), ["m1", "m2", "m3"]);
        // the group routes In order by default until Smart is picked, and
        // the choice survives reload
        const route = page.locator('.pv-gitem[data-id="mine"] .pv-groute');
        await route.waitFor();
        assert.equal(await route.locator(".opt.on").textContent(), W[lang].inOrder);
        await route.getByRole("button", { name: W[lang].smart, exact: true }).click();
        await page.waitForFunction(() => document.querySelector('.pv-gitem[data-id="mine"] .pv-groute .opt.on')?.textContent === '智能' || document.querySelector('.pv-gitem[data-id="mine"] .pv-groute .opt.on')?.textContent === 'Smart');
        assert.deepEqual(posts.at(-1), ["route", { id: "mine", routing: "" }]);
        await page.reload();
        await page.locator('.pv-group[data-id="mine"]').click();
        await page.locator('.pv-gitem[data-id="mine"] .pv-groute').waitFor();
        assert.equal(await page.locator('.pv-gitem[data-id="mine"] .pv-groute .opt.on').textContent(), W[lang].smart);
        // the switches: the group is served to other computers, its models
        // are not until switched on
        const gsw = page.locator('.pv-gitem[data-id="mine"] .pv-group .pv-gex');
        assert.equal(await gsw.evaluate((b) => b.classList.contains("on")), true);
        const msw = page.locator('.pv-gitem[data-id="mine"] .pv-gm .pv-gex').first();
        assert.equal(await msw.evaluate((b) => b.classList.contains("on")), false);
        await msw.click();
        await page.waitForFunction(() => document.querySelector('.pv-gitem[data-id="mine"] .pv-gm .pv-gex')?.classList.contains("on"));
        assert.deepEqual(posts.at(-1), ["expose", { kind: "model", id: "relay/m1", on: true }]);
        await page.locator('.pv-gitem[data-id="mine"] .pv-group .pv-gex').click();
        await page.waitForFunction(() => !document.querySelector('.pv-gitem[data-id="mine"] .pv-group .pv-gex')?.classList.contains("on"));
        assert.deepEqual(posts.at(-1), ["expose", { kind: "group", id: "mine", on: false }]);
        // down moves the first under the second and saves that order; the
        // group's routing stays Smart, and In order switches it back
        await panel.locator(".pv-gm").first().locator(".pv-gmove").nth(1).click();
        await page.waitForFunction(() => [...document.querySelectorAll('.pv-gitem[data-id="mine"] .pv-gm .name')].map((n) => n.textContent.trim()).join() === "m2,m1,m3");
        assert.deepEqual(posts.at(-1), ["save", { id: "mine", name: "Mine", members: ["relay/m2", "relay/m1", "alt/m3"] }]);
        assert.equal(await page.locator('.pv-gitem[data-id="mine"] .pv-groute .opt.on').textContent(), W[lang].smart);
        await page.locator('.pv-gitem[data-id="mine"] .pv-groute').getByRole("button", { name: W[lang].inOrder, exact: true }).click();
        await page.waitForFunction(() => document.querySelector('.pv-gitem[data-id="mine"] .pv-groute .opt.on')?.textContent === '按顺序' || document.querySelector('.pv-gitem[data-id="mine"] .pv-groute .opt.on')?.textContent === 'In order');
        assert.deepEqual(posts.at(-1), ["route", { id: "mine", routing: "order" }]);
        // up moves the last back above the one before it
        await panel.locator(".pv-gm").nth(2).locator(".pv-gmove").first().click();
        await page.waitForFunction(() => [...document.querySelectorAll('.pv-gitem[data-id="mine"] .pv-gm .name')].map((n) => n.textContent.trim()).join() === "m2,m3,m1");
        // + opens the editor with the group's models ticked
        await panel.locator(".pv-gadd").click();
        const ed = page.locator(".pv-geditor");
        await ed.waitFor();
        assert.equal(await ed.locator(".pv-gmodel input:checked").count(), 3);
        await ed.getByRole("button", { name: W[lang].cancel }).click();
        await ed.waitFor({ state: "detached" });
        // the row removes it itself, after asking: cancel keeps it
        await page.locator('.pv-group[data-id="mine"] .pv-gdel').click();
        const ask = page.locator("dialog.action-confirm");
        await ask.waitFor();
        assert.equal((await ask.locator("h2").textContent()).includes("Mine"), true);
        await ask.getByRole("button", { name: W[lang].cancel }).click();
        await ask.waitFor({ state: "detached" });
        assert.equal(await page.locator('.pv-group[data-id="mine"]').count(), 1);
        await page.locator('.pv-group[data-id="mine"] .pv-gdel').click();
        await ask.waitFor();
        await ask.getByRole("button", { name: W[lang].del }).click();
        await page.waitForFunction(() => document.querySelector('.pv-group[data-id="mine"]') === null);
        assert.deepEqual(posts.at(-1), ["delete", "mine"]);
        // the example takes its place again, and its + opens the editor
        await page.locator(".pv-group.example").waitFor();
        await page.locator(".pv-group.example .pv-guse").click();
        await page.locator(".pv-geditor").waitFor();
        await page.locator(".pv-geditor").getByRole("button", { name: W[lang].cancel }).click();
        assert.deepEqual(errors, []);
      });

      test(`${engine} ${lang} ${width}px: the pools are at the Providers page's foot, not on the Gateway page`, async (t) => {
        const { page, errors } = await open(engine, lang, "providers", { width, pools: POOLS }, t);
        const pools = page.locator("#pvPools");
        await pools.waitFor();
        assert.equal((await pools.locator(".pv-ph .label").textContent()).trim(), W[lang].pools);
        assert.equal(await pools.locator(".pv-pool").count(), 1);
        await page.goto("http://reroute.test/?view=gateway");
        const groups = page.locator("#pvGroups");
        await groups.waitFor();
        assert.equal(await page.locator("#view-gateway #pvPools").count(), 0);
        assert.deepEqual(errors, []);
      });
    }
  }
}
