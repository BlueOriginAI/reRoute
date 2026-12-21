// Menu bar dual-view Account Switcher (Accounts <-> Routing).
// Runs only in panel mode (body.panel) and keeps app.js within its core script budget.
(() => {
  if (!document.body.classList.contains("panel")) return;

  const $ = (s, r = document) => r.querySelector(s);
  const el = (tag, cls, text) => {
    const n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text != null) n.textContent = text;
    return n;
  };
  const tt = (k, vars) => (typeof window.t === "function" ? window.t(k, vars) : k);

  const PROVIDERS = [
    { id: "antigravity", title: "Gemini", sub: "Antigravity", client: "Antigravity" },
    { id: "codex", title: "ChatGPT", sub: "Codex", client: "Codex" },
    { id: "claude", title: "Claude", sub: "Claude Code", client: "Claude Code" },
  ];
  const AVATAR_COLORS = ["#7c3aed", "#2563eb", "#059669", "#d97706", "#dc2626", "#0891b2"];

  let panelView = "accounts";
  try {
    const saved = localStorage.getItem("reroute.panelView");
    if (saved === "accounts" || saved === "routing") panelView = saved;
  } catch {}

  let activeProvider = "antigravity";
  try {
    const savedP = localStorage.getItem("reroute.acctProvider");
    if (PROVIDERS.some((p) => p.id === savedP)) activeProvider = savedP;
  } catch {}

  let snapshot = null;
  let ready = false;
  let quotaTimer;
  let snapshotRequest;
  const quotaRequests = new Map();
  const quotaAttempts = new Map();
  const quotaFailures = new Map();

  function acceptSnapshot(next) {
    if (snapshot && Date.parse(next.updatedAt) < Date.parse(snapshot.updatedAt)) return;
    snapshot = next;
  }

  function viewingAccounts() {
    return ready && panelView === "accounts" && !document.hidden &&
      (window.reroutePanelVisible ?? document.hasFocus());
  }

  function updateQuotaSchedule() {
    if (!viewingAccounts()) {
      clearInterval(quotaTimer);
      quotaTimer = undefined;
      return;
    }
    if (!quotaTimer) quotaTimer = setInterval(() => {
      if (viewingAccounts()) refreshQuota(activeProvider);
      else updateQuotaSchedule();
    }, 60_000);
    refreshQuota(activeProvider);
  }

  function refreshQuota(provider, force = false) {
    if (quotaRequests.has(provider)) return quotaRequests.get(provider);
    const last = Math.max(quotaAttempts.get(provider) || 0,
      Date.parse(snapshot?.providers?.[provider]?.lastRefreshAt) || 0);
    if (!force && (Date.now() - last < 30_000 || loginActive || switching)) return;
    quotaAttempts.set(provider, Date.now());
    const task = req("POST", "refresh", { provider }).then(next => {
      acceptSnapshot(next);
      quotaFailures.delete(provider);
    }).catch(err => {
      quotaFailures.set(provider, err.message);
    }).finally(() => {
      quotaRequests.delete(provider);
      if (provider === activeProvider && panelView === "accounts") render();
    });
    quotaRequests.set(provider, task);
    updateHeaderAndFooter();
    return task;
  }
  let openMenuID = "";
  let pendingPreview = null;
  let loginActive = false;
  let switching = false;
  let bannerMsg = "";
  let bannerKind = "";

  let accountViewVisit = 0;
  function endSwitchNotice() {
    accountViewVisit++;
    if (bannerKind === "switched") {
      bannerMsg = "";
      bannerKind = "";
      render();
    }
  }

  async function req(method, path, body) {
    const init = { method, headers: {} };
    if (body !== undefined) {
      init.headers["Content-Type"] = "application/json";
      init.body = JSON.stringify(body);
    }
    const res = await fetch("/api/acctswitch/" + path, init);
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      const err = new Error(data.error || `HTTP ${res.status}`);
      err.code = data.code || "";
      err.rollbackFailed = !!data.rollbackFailed;
      throw err;
    }
    return data;
  }

  // Activate streamlined 2-view panel mode (Accounts <-> Routing).
  document.body.classList.add("as-mode");

  // 1. Enhance header brand with live client status subtitle (Image #1).
  const brand = $("header.top .brand");
  const statusLine = el("span", "as-status");
  const statusDot = el("i", "as-dot");
  const statusText = el("span");
  statusLine.append(statusDot, statusText);
  if (brand) {
    const nameSpan = brand.querySelector("span:last-child");
    const stack = el("div", "brand-stack");
    if (nameSpan) {
      nameSpan.replaceWith(stack);
      stack.append(nameSpan, statusLine);
    } else {
      brand.append(statusLine);
    }
  }

  // 2. Add "Routing / Accounts" toggle button immediately left of #sync (Image #2).
  const actions = $("header.top .actions");
  const syncBtn = $("#sync");
  const routeToggleBtn = el("button", "as-route-btn");
  routeToggleBtn.type = "button";
  routeToggleBtn.id = "asRouteToggle";
  if (actions && syncBtn) {
    actions.insertBefore(routeToggleBtn, syncBtn);
  }

  // 3. Create #panelAccounts section inside #view-agents.
  const viewAgents = $("#view-agents");
  const box = el("section", "panel-accounts");
  box.id = "panelAccounts";
  if (viewAgents) {
    const routingSec = $("#panelRouting");
    if (routingSec) viewAgents.insertBefore(box, routingSec);
    else viewAgents.append(box);
  }

  // 4. Add Accounts footer controls (+ Add account | Restart / Stop or Open Client).
  const foot = $("footer.foot");
  const addBtn = el("button", "as-foot-btn primary");
  addBtn.type = "button";
  addBtn.id = "asAddAccount";
  const restartBtn = el("button", "as-foot-btn");
  restartBtn.type = "button";
  restartBtn.id = "asRestartClient";
  const stopBtn = el("button", "as-foot-btn");
  stopBtn.type = "button";
  stopBtn.id = "asStopClient";
  const launchBtn = el("button", "as-foot-btn");
  launchBtn.type = "button";
  launchBtn.id = "asLaunchClient";
  if (foot) {
    const openMain = $("#openMain");
    const grow = foot.querySelector(".grow");
    if (grow) {
      foot.insertBefore(addBtn, grow);
      foot.insertBefore(restartBtn, openMain || null);
      foot.insertBefore(stopBtn, openMain || null);
      foot.insertBefore(launchBtn, openMain || null);
    } else {
      foot.prepend(addBtn);
      foot.append(restartBtn, stopBtn, launchBtn);
    }
  }

  function providerMeta(id) {
    return PROVIDERS.find((p) => p.id === id) || PROVIDERS[0];
  }

  function avatarColor(seed) {
    let h = 0;
    for (let i = 0; i < seed.length; i++) h = (h * 31 + seed.charCodeAt(i)) >>> 0;
    return AVATAR_COLORS[h % AVATAR_COLORS.length];
  }

  function formatReset(iso) {
    if (!iso) return "";
    const diff = new Date(iso).getTime() - Date.now();
    if (!Number.isFinite(diff) || diff <= 0) return "";
    const mins = Math.round(diff / 60e3);
    if (mins < 60) return `${mins}m`;
    const hours = Math.floor(mins / 60);
    if (hours < 24) return `${hours}h ${mins % 60}m`;
    const days = Math.floor(hours / 24);
    const remH = hours % 24;
    return remH > 0 ? `${days}d ${remH}h` : `${days}d`;
  }

  function updateHeaderAndFooter() {
    const isAccounts = panelView === "accounts";
    document.body.dataset.pview = panelView;
    if (isAccounts) {
      document.body.dataset.ptab = "accounts";
    } else {
      document.body.dataset.ptab = "routing";
    }
    routeToggleBtn.classList.toggle("on", !isAccounts);
    routeToggleBtn.textContent = isAccounts ? tt("Routing") : tt("Accounts");
    routeToggleBtn.title = isAccounts ? tt("Switch to routing view") : tt("Switch to accounts view");
    routeToggleBtn.setAttribute("aria-pressed", String(!isAccounts));

    statusLine.hidden = !isAccounts;
    addBtn.hidden = !isAccounts;
    const openMain = $("#openMain");
    const quitBtn = $("#quit");
    if (openMain) openMain.hidden = isAccounts;
    if (quitBtn) quitBtn.hidden = isAccounts;

    const meta = providerMeta(activeProvider);
    const ps = snapshot?.providers?.[activeProvider];
    const running = !!ps?.running;
    const installed = !!ps?.installed;
    const desktopInstalled = !!ps?.desktopInstalled;

    addBtn.innerHTML = `<svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true"><path d="M8 3.2v9.6M3.2 8h9.6" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"/></svg><span>${tt("Add account")}</span>`;
    restartBtn.innerHTML = `<svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true"><path d="M13.5 8a5.5 5.5 0 1 1-1.6-3.9M13.5 2v3h-3" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/></svg><span>${tt("Restart")}</span>`;
    stopBtn.innerHTML = `<svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true"><path d="M8 2.5v5M5 4.2a5 5 0 1 0 6 0" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"/></svg><span>${tt("Stop")}</span>`;
    launchBtn.innerHTML = `<svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true"><path d="M5 3.2 12.5 8 5 12.8z" fill="currentColor"/></svg><span>${tt("Open {client}", { client: meta.client })}</span>`;

    if (!isAccounts) {
      restartBtn.hidden = true;
      stopBtn.hidden = true;
      launchBtn.hidden = true;
    } else if (installed && running) {
      restartBtn.hidden = false;
      restartBtn.disabled = !desktopInstalled;
      stopBtn.hidden = false;
      launchBtn.hidden = true;
    } else if (desktopInstalled && !running) {
      restartBtn.hidden = true;
      stopBtn.hidden = true;
      launchBtn.hidden = false;
    } else {
      restartBtn.hidden = true;
      stopBtn.hidden = true;
      launchBtn.hidden = true;
    }
    if (ps) {
      statusDot.classList.toggle("on", !!ps.running);
      const runLabel = !ps.installed ? tt("Not installed") : ps.running ? tt("Running") : tt("Not running");
      statusText.textContent = `${meta.client} ${runLabel}`;
    } else {
      statusDot.classList.remove("on");
      statusText.textContent = meta.client;
    }

    if (syncBtn && isAccounts) {
      syncBtn.classList.toggle("spin", quotaRequests.has(activeProvider));
      syncBtn.title = tt("Refresh accounts and quotas");
      syncBtn.setAttribute("aria-label", syncBtn.title);
    }
  }

  let lastFitH = 0;
  function fitPanel() {
    const head = $("header.top");
    const footEl = $("footer.foot");
    const v = $("#view-agents");
    const active = panelView === "accounts" ? box : $("#panelRouting");
    if (!active || !v) return;
    const vs = getComputedStyle(v);
    const pad = parseFloat(vs.paddingTop) + parseFloat(vs.paddingBottom);
    const contentH = active.scrollHeight || active.offsetHeight;
    const h = Math.ceil((head?.offsetHeight || 0) + (footEl?.offsetHeight || 0) + pad + contentH + 6);
    if (h <= 0 || h === lastFitH) return;
    lastFitH = h;
    fetch("/api/window/fit?h=" + h, { method: "POST" }).catch(() => {});
  }

  function setPanelView(next) {
    if (next !== panelView) endSwitchNotice();
    panelView = next === "routing" ? "routing" : "accounts";
    try { localStorage.setItem("reroute.panelView", panelView); } catch {}
    openMenuID = "";
    lastFitH = 0;
    updateHeaderAndFooter();
    updateQuotaSchedule();
    if (panelView === "routing") {
      syncBtn?.classList.remove("spin");
      window.panelRoutingShown?.();
      requestAnimationFrame(fitPanel);
    } else {
      render();
    }
  }

  routeToggleBtn.onclick = () => {
    setPanelView(panelView === "accounts" ? "routing" : "accounts");
    routeToggleBtn.blur();
  };

  // Intercept #sync in accounts mode so refresh updates account quotas cleanly.
  if (syncBtn) {
    syncBtn.addEventListener("click", async (e) => {
      if (panelView !== "accounts") return;
      e.stopImmediatePropagation();
      await refreshQuota(activeProvider, true);
      syncBtn.blur();
    }, true);
  }

  addBtn.onclick = async () => {
    if (loginActive || switching) return;
    const provider = activeProvider;
    loginActive = true;
    pendingPreview = null;
    bannerMsg = "";
    render();
    try {
      await req("POST", "login", { provider });
      await quotaRequests.get(provider);
      await refreshQuota(provider, true);
      bannerMsg = tt("Account added");
      bannerKind = "ok";
    } catch (err) {
      if (err.code !== "cancelled") {
        bannerMsg = err.message;
        bannerKind = "err";
      }
    } finally {
      loginActive = false;
      render();
    }
  };

  function refreshSnapshotNow() {
    if (!snapshotRequest) snapshotRequest = req("GET", "snapshot").then(next => {
      acceptSnapshot(next);
      render();
    }).catch(() => {}).finally(() => { snapshotRequest = null; });
    return snapshotRequest;
  }

  launchBtn.onclick = async () => {
    bannerMsg = "";
    try {
      await req("POST", "launch", { provider: activeProvider });
      await refreshSnapshotNow();
      setTimeout(refreshSnapshotNow, 1500);
    } catch (err) {
      bannerMsg = err.message;
      bannerKind = "err";
      render();
    }
  };

  restartBtn.onclick = async () => {
    bannerMsg = "";
    try {
      await req("POST", "restart", { provider: activeProvider });
      await refreshSnapshotNow();
      setTimeout(refreshSnapshotNow, 1500);
    } catch (err) {
      bannerMsg = err.message;
      bannerKind = "err";
      render();
    }
  };

  stopBtn.onclick = async () => {
    bannerMsg = "";
    try {
      await req("POST", "stop", { provider: activeProvider });
      await refreshSnapshotNow();
    } catch (err) {
      bannerMsg = err.message;
      bannerKind = "err";
      render();
    }
  };

  async function openSwitchConfirm(acct) {
    openMenuID = "";
    bannerMsg = "";
    try {
      pendingPreview = await req("POST", "switch/preview", {
        provider: activeProvider,
        accountId: acct.id,
      });
      render();
    } catch (err) {
      bannerMsg = err.message;
      bannerKind = "err";
      render();
    }
  }

  async function executeSwitch(preview) {
    const visit = accountViewVisit;
    switching = true;
    bannerMsg = "";
    render();
    try {
      const res = await req("POST", "switch", {
        provider: preview.provider,
        accountId: preview.accountId,
      });
      pendingPreview = null;
      const meta = providerMeta(preview.provider);
      if (res.launchFailed) {
        bannerMsg = tt("Account switched, reopen {client}", { client: meta.client });
        bannerKind = "err";
      } else if (visit === accountViewVisit) {
        bannerMsg = tt("Account switched");
        bannerKind = "switched";
      }
      acceptSnapshot(await req("GET", "snapshot"));
    } catch (err) {
      bannerMsg = err.rollbackFailed
        ? tt("Rollback failed. The client was left closed to protect credentials.")
        : err.message;
      bannerKind = "err";
    } finally {
      switching = false;
      render();
    }
  }

  async function removeAccount(acct) {
    openMenuID = "";
    try {
      await req("POST", "remove", { provider: activeProvider, accountId: acct.id });
      bannerMsg = tt("Account removed");
      bannerKind = "ok";
      acceptSnapshot(await req("GET", "snapshot"));
      render();
    } catch (err) {
      bannerMsg = err.message;
      bannerKind = "err";
      render();
    }
  }

  function renderQuotaGroup(g) {
    const row = el("div", "as-qrow");
    if (g.id) row.dataset.groupId = g.id;
    row.append(el("span", "as-qlabel", g.label));
    const wins = el("div", "as-qwins");
    const order = { "5h": 0, weekly: 1 };
    const sorted = [...(g.windows || [])].sort((a, b) => (order[a.kind] ?? 2) - (order[b.kind] ?? 2));
    for (const w of sorted) {
      const pct = Math.round((w.remaining || 0) * 100);
      const cell = el("div", "as-qwin");
      if (w.kind) cell.dataset.windowKind = w.kind;
      const top = el("div", "as-qwin-top");
      const kLabel = w.kind === "5h" ? tt("5h") : w.kind === "weekly" ? tt("Weekly") : (w.label || w.kind);
      top.append(el("span", "as-qkind", kLabel));
      const bar = el("div", "as-bar");
      const fill = el("div", "as-bar-fill" + (pct <= 10 ? " low" : pct <= 30 ? " warn" : ""));
      fill.style.width = `${Math.max(0, Math.min(100, pct))}%`;
      bar.append(fill);
      top.append(bar);
      top.append(el("span", "as-qpct" + (pct <= 10 ? " low" : ""), `${pct}%`));
      cell.append(top);
      const rel = formatReset(w.resetAt);
      if (rel) {
        const item = el("span", "as-reset", tt("Resets in {time}", { time: rel }));
        item.title = new Date(w.resetAt).toLocaleString();
        cell.append(item);
      }
      wins.append(cell);
    }
    row.append(wins);
    return row;
  }

  function renderCard(acct) {
    const card = el("div", "as-card" + (!acct.active ? " switchable" : ""));
    card.dataset.accountId = acct.id;

    const head = el("div", "as-card-head");
    const initial = (acct.name || acct.email || "?").trim().charAt(0).toUpperCase() || "?";
    const av = el("div", "as-avatar", initial);
    av.style.background = avatarColor(acct.email || acct.id);

    const who = el("div", "as-who");
    const nameRow = el("div", "as-name-row");
    nameRow.append(el("span", "as-name", acct.name || acct.email || acct.id));
    if (acct.plan) nameRow.append(el("span", "as-badge", acct.plan));
    if (acct.active) nameRow.append(el("span", "as-badge active", tt("Current")));
    if (acct.needsReauth) nameRow.append(el("span", "as-badge warn", tt("Re-sign in")));
    who.append(nameRow);
    if (acct.email) who.append(el("span", "as-email", acct.email));

    const more = el("button", "as-more", "⋯");
    more.type = "button";
    more.setAttribute("aria-label", "Actions");
    more.onclick = (e) => {
      e.stopPropagation();
      openMenuID = openMenuID === acct.id ? "" : acct.id;
      render();
    };

    head.append(av, who, more);
    card.append(head);

    if (acct.quota && acct.quota.groups && acct.quota.groups.length) {
      const qBox = el("div", "as-quotas");
      for (const g of acct.quota.groups) {
        qBox.append(renderQuotaGroup(g));
      }
      card.append(qBox);
    }
    const fetched = Date.parse(acct.quota?.fetchedAt);
    const error = acct.quotaError || quotaFailures.get(acct.provider);
    if (Number.isFinite(fetched) || error) {
      const minutes = Math.max(0, Math.floor((Date.now() - fetched) / 60_000));
      const age = Number.isFinite(fetched)
        ? (minutes < 1 ? tt("Updated just now") : tt("Updated {n}m ago", { n: minutes }))
        : tt("No successful reading yet");
      if (error) {
        const note = el("div", "as-reset", tt("Refresh failed · {age}", { age }));
        note.title = error;
        card.append(note);
      } else {
        head.insertBefore(el("span", "as-updated", age), more);
      }
    }

    if (!acct.active) {
      card.onclick = () => openSwitchConfirm(acct);
    }

    if (openMenuID === acct.id) {
      const menu = el("div", "as-menu");
      if (!acct.active) {
        const sw = el("button", "", tt("Switch to this account"));
        sw.type = "button";
        sw.onclick = (e) => { e.stopPropagation(); openSwitchConfirm(acct); };
        menu.append(sw);
      }
      const rm = el("button", "danger", tt("Remove account"));
      rm.type = "button";
      rm.onclick = (e) => { e.stopPropagation(); removeAccount(acct); };
      menu.append(rm);
      card.append(menu);
    }
    return card;
  }

  function render() {
    updateHeaderAndFooter();
    if (panelView !== "accounts") return;

    box.replaceChildren();

    // Provider segmented tabs (Image #1)
    const tabs = el("div", "as-tabs");
    tabs.setAttribute("role", "tablist");
    for (const p of PROVIDERS) {
      const b = el("button", "as-tab" + (p.id === activeProvider ? " on" : ""));
      b.type = "button";
      b.dataset.provider = p.id;
      b.setAttribute("role", "tab");
      b.setAttribute("aria-selected", String(p.id === activeProvider));
      b.append(el("span", "as-tab-title", p.title), el("span", "as-tab-sub", p.sub));
      b.onclick = () => {
        if (activeProvider !== p.id) endSwitchNotice();
        activeProvider = p.id;
        openMenuID = "";
        pendingPreview = null;
        bannerMsg = "";
        try { localStorage.setItem("reroute.acctProvider", activeProvider); } catch {}
        render();
        updateQuotaSchedule();
      };
      tabs.append(b);
    }
    box.append(tabs);

    const meta = providerMeta(activeProvider);
    box.append(el("div", "as-caption", tt("{client} subscription · remaining", { client: meta.client })));

    if (bannerMsg) {
      const note = el("div", "as-sheet");
      note.append(el("p", "", bannerMsg));
      box.append(note);
    }

    // Active login waiting sheet
    if (loginActive) {
      const sh = el("div", "as-sheet");
      sh.append(el("h3", "", tt("Waiting for sign-in…")));
      sh.append(el("p", "", tt("Complete sign-in in your browser. Credentials are saved locally in your OS keychain.")));
      const row = el("div", "as-sheet-actions");
      if (activeProvider === "antigravity") {
        const cp = el("button", "as-btn", tt("Copy sign-in link"));
        cp.type = "button";
        cp.onclick = async () => {
          try {
            await req("POST", "login/copy");
            bannerMsg = tt("Sign-in link copied");
            render();
          } catch {}
        };
        row.append(cp);
      }
      const cancel = el("button", "as-btn", tt("Cancel"));
      cancel.type = "button";
      cancel.onclick = async () => {
        await req("POST", "login/cancel").catch(() => {});
        loginActive = false;
        render();
      };
      row.append(cancel);
      sh.append(row);
      box.append(sh);
    }

    // Switch confirmation sheet
    if (pendingPreview) {
      const sh = el("div", "as-sheet");
      sh.append(el("h3", "", tt("Confirm account switch")));
      sh.append(el("p", "", tt("Switch {client} to {account}?", { client: meta.client, account: pendingPreview.accountLabel })));
      if (pendingPreview.processes && pendingPreview.processes.length) {
        sh.append(el("p", "", tt("The following running processes will be closed before switching:") + " " + pendingPreview.processes.join(", ")));
      }
      if (pendingPreview.proxyActive) {
        sh.append(el("div", "as-warn-box", tt("This client currently points to reRoute's gateway proxy. Model requests will continue through the gateway unless you disconnect it in Agents.")));
      }
      const row = el("div", "as-sheet-actions");
      const cancel = el("button", "as-btn", tt("Cancel"));
      cancel.type = "button";
      cancel.disabled = switching;
      cancel.onclick = () => { pendingPreview = null; render(); };
      const go = el("button", "as-btn primary", switching ? tt("Switching…") : tt("Switch"));
      go.type = "button";
      go.disabled = switching;
      go.onclick = () => executeSwitch(pendingPreview);
      row.append(cancel, go);
      sh.append(row);
      box.append(sh);
    }

    // Saved accounts list
    const list = el("div", "as-list");
    const accounts = snapshot?.providers?.[activeProvider]?.accounts || [];
    if (accounts.length === 0 && quotaFailures.has(activeProvider)) list.append(el("div", "as-reset", quotaFailures.get(activeProvider)));
    if (accounts.length === 0) {
      const empty = el("div", "as-empty");
      empty.append(
        el("b", "", tt("No saved accounts yet")),
        el("p", "", tt("Sign in to save credentials in your OS keychain and switch the official client directly.")),
      );
      list.append(empty);
    } else {
      for (const acct of accounts) list.append(renderCard(acct));
    }
    box.append(list);

    requestAnimationFrame(fitPanel);
  }

  if (typeof ResizeObserver === "function") {
    const ro = new ResizeObserver(() => fitPanel());
    ro.observe(box);
    const routingSec = $("#panelRouting");
    if (routingSec) ro.observe(routingSec);
  }

  document.addEventListener("click", () => {
    if (openMenuID) {
      openMenuID = "";
      render();
    }
  });

  function panelOpened() {
    if (viewingAccounts()) refreshSnapshotNow();
    updateQuotaSchedule();
  }

  window.addEventListener("reroute-panel-shown", () => {
    endSwitchNotice();
    panelOpened();
  });
  window.addEventListener("reroute-panel-hidden", updateQuotaSchedule);
  document.addEventListener("visibilitychange", () => {
    if (document.hidden) endSwitchNotice();
    panelOpened();
  });
  window.addEventListener("focus", panelOpened);

  async function init() {
    setPanelView(panelView);
    await refreshSnapshotNow();
    ready = true;
    updateQuotaSchedule();
  }

  init();
})();
