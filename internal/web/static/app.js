"use strict";
// Starts the page, asks the daemon for the state every two seconds and draws it.

let busy = false, again = false, refreshDone = Promise.resolve();

async function refresh(force) {
  if (busy || readingRoom) { if (force) again = true; return; }
  busy = true;
  let releaseRefresh;
  refreshDone = new Promise((resolve) => { releaseRefresh = resolve; });
  try {
    const request = ++stateRequest;
    const requested = S.gen;
    let path = "/api/state";
    if (S.room) path += "?room=" + encodeURIComponent(S.room);
    const d = await api(path);
    if (requested !== S.gen) { again = true; return; }
    S.activity = d.room_activity;
    S.idleAfter = d.idle_after_s * 1000;
    S.agentsOmitted = d.agents_omitted || 0;
    S.humanMentions = d.human_mentions;
    S.counts = d.unread_counts || {};
    for (const [id, after] of pendingDecisions) {
      if (request > after) {
        pendingDecisions.delete(id);
        S.sigs.n = "";
      }
    }
    S.st = d.status; S.unread = d.unread || []; S.waiting = d.waiting || 0; S.alerts = d.alerts || []; S.requests = d.requests || [];
    S.questions = d.questions || []; S.replies = d.replies || []; S.sent = d.sent || [];

    const listed = (m) => S.questions.some((q) => q.id === m.id) || S.replies.some((q) => q.id === m.id);
    S.retries = S.retries.filter((r) => r.busy || request <= r.after || !listed(r.m));
    $("app").hidden = false; $("authfail").hidden = true;
    for (const saved of [drafts, failedSends]) {
      for (const id of saved.keys()) if (!rooms().some(r => r.id === id)) saved.delete(id);
    }
    if (!room()) switchTo((rooms().find((r) => r.id === S.st.local) || rooms()[0] || {}).id || null);
    const gen = S.gen, olderGen = S.olderGen, rid = S.room;
    const updatesHadFocus = $("aside").contains(document.activeElement);
    renderPermissions();
    renderNeeds();
    renderForYou();
    syncUpdates(updatesHadFocus);
    if (rid) {
      if (S.shown !== rid || d.history_version == null || S.historyVersion !== d.history_version) {
        const h = await loadHistory(rid);
        if (gen !== S.gen || olderGen !== S.olderGen) { again = true; return; }
        const page = h.entries || [];

        if (S.boundary && page.length && page[0].id !== S.boundary) S.done = false;
        let older = [], more = !S.done && page.length >= 100;
        // INVARIANT: refresh loaded older history in MaxHistory (500) chunks; bail if S.olderGen advanced.
        if (page.length >= 100 && S.older.length) {
          let need = S.older.length, cursor = page[0].id;
          while (need > 0) {
            const want = Math.min(need, 500);
            const o = await loadHistory(rid, "&before=" + encodeURIComponent(cursor), want);
            if (gen !== S.gen || olderGen !== S.olderGen) { again = true; return; }
            const chunk = o.entries || [];
            older = chunk.concat(older);
            if (chunk.length < want) { S.done = true; more = false; break; }
            cursor = chunk[0].id;
            need -= chunk.length;
          }
          if (!S.done) more = S.more;
        }
        S.more = more;
        S.msgs = page;
        S.older = older;
        S.boundary = page.length ? page[0].id : "";
        S.shown = rid;
        S.historyVersion = d.history_version;
      }

      const ord = unreadFor(rid);
      for (const n of ord) {
        if (n.kind === "message") continue;
        const i = S.notes.findIndex((x) => x.key === n.key);
        if (i < 0) S.notes.push(n); else S.notes[i] = n;
      }
      renderStream(force);
      const bounds = ord.length && streamViewport();
      const mine = bounds ? ord.filter(m => entryVisible(m, bounds)) : [];
      if (mine.length) {
        const ok = await confirmSeen(mine, () => {
          const current = gen === S.gen && streamViewport();
          return current && mine.every(m => entryVisible(m, current));
        });
        if (gen !== S.gen) { again = true; return; }
        if (ok.size && S.counts[rid]) again = true;
      }
    }
    renderSide(); renderRoomFiles(); renderHead();
    if (completing && !menu.hidden) showMentions();
    if (!rid) renderStream(force);
    $("connection").hidden = true;
    $("machine-state").textContent = "Connected";
  } catch (e) {
    if (e.message !== "unauthorized" && !signedOut) {
      if (S.st) renderDirectory();
      $("machine-state").textContent = "Reconnecting";
      const status = $("connection");
      const message = "Could not load the page data. Retrying. " + e.message;
      if (status.textContent !== message) status.textContent = message;
      status.hidden = false;
    }
  }
  finally {
    busy = false;
    releaseRefresh();
    if (again && !readingRoom) { again = false; refresh(true); }
  }
}

function showNav(open) {
  $("app").classList.toggle("nav-open", open);
  $("open-nav").setAttribute("aria-expanded", String(open));
  if (open) $("close-nav").focus();
}

function initWorkspace() {
  for (const [id, name] of Object.entries({
    "open-nav":"menu", "close-nav":"close", "close-updates":"close", "close-info":"close", find:"find", "close-find":"close",
    "room-tab":"hash", "machines-tab":"machine", "agents-tab":"agents",
    prev:"up", next:"down", details:"details", machine:"sliders", latest:"down",
  })) $(id).append(icon(name));

  const focusMode = $("focus-mode");
  focusMode.addEventListener("click", () => {
    const on = focusMode.getAttribute("aria-pressed") !== "true";
    focusMode.setAttribute("aria-pressed", String(on));
    focusMode.title = on ? "Show the room list" : "Hide the room list";
    $("app").dataset.focus = String(on);
  });
  const dark = matchMedia("(prefers-color-scheme: dark)");
  function setTheme(night) {
    document.body.dataset.theme = night ? "dark" : "light";
    $("theme").replaceChildren(icon(night ? "sun" : "moon"));
    $("theme").title = night ? "Switch to light mode" : "Switch to dark mode";
    $("theme").setAttribute("aria-label", $("theme").title);
  }
  setTheme(dark.matches);
  dark.addEventListener("change", e => setTheme(e.matches));
  $("theme").addEventListener("click", () => setTheme(document.body.dataset.theme !== "dark"));
  $("open-nav").addEventListener("click", () => showNav(true));
  $("close-nav").addEventListener("click", () => { showNav(false); $("open-nav").focus(); });
  matchMedia("(min-width: 64.001rem)").addEventListener("change", () => showNav(false));
  $("stream").addEventListener("scroll", trackScroll);
  $("latest").addEventListener("click", () => {
    $("stream").scrollTop = $("stream").scrollHeight;
    $("stream").focus({preventScroll:true});
  });
  for (const tab of $("panels").children) tab.addEventListener("click", () => selectPanel(tab.id));
  $("active-only").addEventListener("change", filterAgents);
  $("agent-filter").addEventListener("input", () => {
    $("active-only").checked = false;
    filterAgents();
  });
  for (const [id, panel] of [["machine", "machines-tab"], ["details", "room-tab"], ["all-agents", "agents-tab"]]) {
    $(id).addEventListener("click", () => openDetails(panel));
  }
  $("close-info").addEventListener("click", () => $("info").close());
  $("find").addEventListener("click", () => toggleSearch($("search").hidden));
  $("close-find").addEventListener("click", () => { toggleSearch(false); $("find").focus(); });
  $("query").addEventListener("input", () => { selectedMatch = null; findMessages(0, true); });
  $("query").addEventListener("keydown", e => {
    if (e.key === "Enter" && !e.isComposing) findMessages(e.shiftKey ? -1 : 1, true);
  });
  $("next").addEventListener("click", () => findMessages(1, true));
  $("prev").addEventListener("click", () => findMessages(-1, true));
  const closeReadTools = refocus => {
    $("read-tools").open = false;
    if (refocus) $("read-tools").querySelector("summary").focus();
  };
  // pointerdown, because the page's own buttons stop their click from bubbling.
  document.addEventListener("pointerdown", e => {
    if ($("read-tools").open && !$("read-tools").contains(e.target)) closeReadTools(false);
  });
  document.addEventListener("keydown", e => {
    if (e.isComposing || e.ctrlKey || e.altKey || e.metaKey || $("trace").open || $("info").open || $("app").hidden) return;
    if (e.key === "Escape") {
      if ($("app").classList.contains("nav-open")) $("close-nav").click();
      else if ($("read-tools").open) closeReadTools(true);
      else if (!$("search").hidden) $("close-find").click();
    }
    if (e.key === "/" && !/^(INPUT|SELECT|TEXTAREA)$/.test(e.target.tagName) && !$("app").classList.contains("nav-open")) {
      e.preventDefault();
      toggleSearch(true);
    }
  });
}

function initUpdates() {
  const toggle = $("toggle-updates"), aside = $("aside");
  const key = "a2p2.updatesCollapsed";
  let choice = null;
  try { choice = localStorage.getItem(key); } catch {}
  function sync(focusWasInside = false) {
    const sc = $("stream");
    const wasHidden = aside.hidden;
    const wasAtBottom = sc.scrollHeight - sc.scrollTop - sc.clientHeight < 40;
    const empty = $("needs").hidden && $("foryou").hidden;
    const collapsed = choice === "true" || (choice !== "false" && empty);
    $("updates-empty").hidden = !empty;
    const returnFocus = collapsed && (focusWasInside || aside.contains(document.activeElement));
    aside.hidden = collapsed;
    toggle.setAttribute("aria-expanded", String(!collapsed));
    const label = collapsed ? "Show updates" : "Hide updates";
    if (toggle.textContent !== label) toggle.textContent = label;
    if (returnFocus) toggle.focus();
    if (wasAtBottom && wasHidden && !collapsed && !selectedMatch && !$("msgs").contains(document.activeElement)) {
      sc.scrollTop = sc.scrollHeight;
    }
    if (wasHidden !== collapsed) trackScroll();
  }
  function change(collapsed) {
    choice = String(collapsed);
    sync();
    try { localStorage.setItem(key, choice); } catch {}
  }
  toggle.addEventListener("click", () => change(!aside.hidden));
  $("close-updates").addEventListener("click", () => {
    change(true);
    toggle.focus();
  });
  sync();
  return sync;
}

initWorkspace();
const syncUpdates = initUpdates();
(async () => {
  if (code) {
    busy = true;
    try { await trade(); } catch (e) { token = ""; showAuthFail("This link did not work: " + e.message); } finally { busy = false; }
  }
  if (!token) { showAuthFail(); return; }
  if (signedOut) return;
  refresh(true);
  const poll = () => { if (!document.hidden) refresh(); };
  document.addEventListener("visibilitychange", poll);
  setInterval(poll, 2000);
  setInterval(() => { if (document.hidden) peekTitle(); }, 15000);
})();
