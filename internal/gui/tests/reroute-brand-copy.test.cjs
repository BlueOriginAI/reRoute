const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const { test } = require("node:test");

const assets = path.resolve(__dirname, "../assets");
function translations(lang) {
  const ctx = vm.createContext({ navigator: { language: "en" } });
  vm.runInContext(fs.readFileSync(path.join(assets, "i18n.js"), "utf8"), ctx);
  vm.runInContext(`locale = ${JSON.stringify(lang)}`, ctx);
  return (s, vars) => { ctx.input = s; ctx.vars = vars; return vm.runInContext("t(input, vars)", ctx); };
}

for (const lang of ["en", "zh", "zh-TW", "ja", "de"]) {
  test(`${lang}: product copy has no upstream brand, including sentence endings`, () => {
    const t = translations(lang);
    for (const s of ["Open reroute", "Add a server once and switch it on for the agents that should have it — reroute writes it into each one's config in the shape that agent reads.", "Already in reroute", "Plugins extend reroute", "Reroute.", "reroute: ready", "{reroute}"]) {
      const out = t(s, { reroute: "reRoute" });
      assert.doesNotMatch(out, /\brebar\b/i, `${s}: ${out}`);
      assert.match(out, /reRoute/, `${s}: ${out}`);
    }
  });
  test(`${lang}: interpolation and technical identifiers are unchanged`, () => {
    const t = translations(lang);
    const user = "reroute /Users/me/reroute.txt https://reroute.example @magpie-community/plugin";
    assert.equal(t("{name}", { name: user }), user);
    for (const id of ["/mcp/reroute/image", "reroute/provider/model", "@magpie-community/plugin", "REROUTE_ADDR", "reroute.lastView", "https://github.com/remocode/reroute", "X-Reroute-Model", "reroute://import?key=value", "reroute.reroute-backup"]) assert.equal(t(id), id);
    assert.equal(t("{reroute}", { reroute: user }), user);
  });
}

test("known notifications are branded without changing substituted values", () => {
  const ctx = vm.createContext({ navigator: { language: "en" } });
  vm.runInContext(fs.readFileSync(path.join(assets, "i18n.js"), "utf8"), ctx);
  for (const lang of ["en", "zh", "zh-TW", "ja", "de"]) {
    vm.runInContext(`locale = ${JSON.stringify(lang)}`, ctx);
    assert.doesNotMatch(vm.runInContext('tNotice("reroute doesn\'t restart Codex on this computer.")', ctx), /\b(?:rebar|Rebar)\b/);
    ctx.input = "reroute doesn't restart /Users/me/reroute on this computer.";
    assert.match(vm.runInContext("tNotice(input)", ctx), /\/Users\/me\/reroute/);
    ctx.input = "User's unknown reroute message";
    assert.equal(vm.runInContext("tNotice(input)", ctx), ctx.input);
  }
});

test("account page and Settings do not advertise the upstream product", () => {
  const account = fs.readFileSync(path.join(assets, "plugins/reroute/page.js"), "utf8");
  assert.doesNotMatch(account, /Based on Reroute/);
  const app = fs.readFileSync(path.join(assets, "app.js"), "utf8");
  assert.doesNotMatch(app, /repo\.title = "github\.com\/yetone\/reroute"/);
  assert.match(account, /"reRoute Pro"/);
  assert.match(fs.readFileSync(path.join(assets, "index.html"), "utf8"), /<title>reRoute<\/title>/);
});

test("original MIT copyright and permission text remain", () => {
  const license = fs.readFileSync(path.resolve(__dirname, "../../../third_party/licenses/reroute/LICENSE"), "utf8");
  assert.match(license, /Copyright \(c\) 2026 yetone/);
  assert.match(license, /Permission is hereby granted, free of charge/);
  assert.match(license, /The above copyright notice and this permission notice shall be included/);
});
