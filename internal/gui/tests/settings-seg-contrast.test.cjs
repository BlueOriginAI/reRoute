// The selected setting must look raised in both themes. Read composited
// browser colours from the real stylesheet; no backend or network is used.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(engine + ": selected settings stay lighter than their track", async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    const css = await fs.readFile(path.resolve(__dirname, "../assets/app.css"), "utf8");
    for (const lang of ["en", "zh", "zh-TW", "ja", "de"]) {
      for (const [theme, colorScheme] of [["light", "light"], ["dark", "light"], ["system", "dark"]]) {
        await t.test(`${lang} ${theme}`, async () => {
          const context = await browser.newContext({ colorScheme, viewport: { width: 420, height: 320 } });
          try {
            const page = await context.newPage();
            await page.route("**/*", (route) => route.abort());
            await page.setContent(`<html lang="${lang}" data-theme="${theme}"><body><div class="segs"><span class="thumb" style="width:40px;transform:translateX(2px)"></span><button class="opt on">Off</button><button class="opt">On</button></div></body></html>`);
            await page.addStyleTag({ content: css });
            const result = await page.locator(".segs").evaluate((box) => {
              const rgba = (value) => {
                const parts = value.match(/rgba?\(([^)]+)\)/)[1].split(/[ ,/]+/).filter(Boolean).map(Number);
                return [parts[0], parts[1], parts[2], parts[3] ?? 1];
              };
              const over = (top, under) => top.slice(0, 3).map((v, i) => v * top[3] + under[i] * (1 - top[3])).concat(1);
              const behind = (element) => {
                const layers = [];
                for (let node = element; node; node = node.parentElement) layers.unshift(rgba(getComputedStyle(node).backgroundColor));
                return layers.reduce((under, top) => over(top, under), [255, 255, 255, 1]);
              };
              const luminance = (colour) => {
                const values = colour.slice(0, 3).map((v) => { v /= 255; return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4; });
                return values[0] * 0.2126 + values[1] * 0.7152 + values[2] * 0.0722;
              };
              const track = luminance(behind(box));
              const thumb = luminance(behind(box.querySelector(".thumb")));
              return { track, thumb, contrast: (Math.max(track, thumb) + 0.05) / (Math.min(track, thumb) + 0.05) };
            });
            assert(result.thumb > result.track, "selected setting looks recessed: " + JSON.stringify(result));
            assert(result.contrast >= (theme === "light" ? 1.05 : 1.5), "selected setting blends into its track: " + JSON.stringify(result));
          } finally {
            await context.close();
          }
        });
      }
    }
  });
}
