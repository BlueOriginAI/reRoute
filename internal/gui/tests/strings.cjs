// 窗口的词典包括 core、商业页运行时补充和插件的 reroute.strings。
// files 记录 core 与插件的归属；supplemental 记录商业页对 core 的补充和覆盖。
const fs = require("node:fs");
const path = require("node:path");

const assets = path.resolve(__dirname, "../assets");

function strings() {
  const src = fs.readFileSync(path.join(assets, "i18n.js"), "utf8");
  const I18N = new Function(src.slice(0, src.indexOf("\n};") + 3) + "; return I18N;")();
  const files = [{ file: "i18n.js", src, dict: structuredClone(I18N) }];
  const twice = [];
  const pageFile = "plugins/reroute/page.js";
  const page = fs.readFileSync(path.join(assets, pageFile), "utf8");
  const start = page.indexOf("  const words =");
  const end = page.indexOf("  for (const [key");
  if (start < 0 || end <= start) throw new Error(`${pageFile}: 未找到运行时 words 字典`);
  const body = page.slice(start, end);
  const words = new Function(body + "; return words;")();
  const dict = Object.fromEntries(["zh", "zh-TW", "ja", "de"].map((lang, i) => [
    lang, Object.fromEntries(Object.entries(words).map(([key, values]) => [key, values[i]])),
  ]));
  // 商业页直接写入 I18N，覆盖 core 的已有译文；插件仍不能重复这些键。
  for (const [lang, words] of Object.entries(dict)) Object.assign(I18N[lang], words);
  const supplemental = [{ file: pageFile, src: body, dict }];
  const dir = path.join(assets, "plugins");
  for (const id of fs.readdirSync(dir).sort()) {
    const file = path.join(dir, id, "i18n.js");
    if (!fs.existsSync(file)) continue;
    const src = fs.readFileSync(file, "utf8");
    let dict;
    new Function("reroute", src)({ strings: (d) => { dict = d; } });
    files.push({ file: path.relative(assets, file), src, dict });
    for (const [lang, words] of Object.entries(dict)) {
      const to = (I18N[lang] ||= {});
      for (const [k, v] of Object.entries(words)) {
        if (k in to) twice.push(`${lang} ${JSON.stringify(k)} in ${path.relative(assets, file)}`);
        else to[k] = v;
      }
    }
  }
  return { I18N, files, supplemental, twice };
}

module.exports = { strings };
