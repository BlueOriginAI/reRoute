// The window's start, loaded last: app.js, the plugins' pages and the
// scripts after app.js are all there, so the first page shown has its
// code (the Usage page's is a plugin's, run after app.js).
// the plugins' pages wired up (kernel.js), before the first is shown
reroute.start();
navHides(); // the pages built-in plugins switched off have, from boot.js
// The window opens on the page the reader last left, as a Mac app comes back
// as it was (molvqingtai, lc on Discord): a page asked for (?view=, a link
// from the tray or a reload) first, then the one kept; a page gateway mode
// leaves out, or one there is no longer, gives way to the first page.
// the pages the window can open on
const OPEN_VIEWS = ["agents", "providers", "plugins", "settings", "reroute", "gallery", "image-models", "mcp", "skills", ...reroute.pages()];
function keptView() {
  const asked = params.get("view");
  if (OPEN_VIEWS.includes(asked)) return asked;
  let v = "";
  try { v = localStorage.getItem("reroute.lastView") || ""; } catch { /* none kept */ }
  return OPEN_VIEWS.includes(v) ? v : homeView();
}
const firstView = mode === "window" ? keptView() : "";
if (OPEN_VIEWS.includes(firstView)) show(firstView);
else if (mode === "window" && !gatewayMode && !sideNav()) slide($("#nav"), "nav");
// in gateway mode Agents' tab is gone; a page left out gives way to Gateway
if (gatewayMode) setGatewayMode(true);
load();
