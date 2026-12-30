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
    S.delivery = d.delivery || {};
    for (const [id, after] of pendingDecisions) {
      if (request > after) {
        pendingDecisions.delete(id);
        S.sigs.n = "";
      }
    }
    S.st = d.status; S.unread = d.unread || []; S.alerts = d.alerts || []; S.requests = d.requests || [];
    S.prompts = d.prompts || [];
    S.questions = (d.questions || []).filter(stillOpen); S.replies = (d.replies || []).filter(stillOpen); S.sent = d.sent || [];

    $("app").hidden = false; $("authfail").hidden = true;
    for (const saved of [drafts, failedSends]) {
      for (const id of saved.keys()) if (!rooms().some(r => r.id === id)) saved.delete(id);
    }
    if (!room()) {
      const start = [recall(lastRoomKey), S.st.local].find((id) => rooms().some((r) => r.id === id));
      switchTo(start || rooms()[0]?.id || null);
    }
    if (!document.body.dataset.view) firstView();
    const gen = S.gen, olderGen = S.olderGen, rid = S.room;
    const updatesHadFocus = $("aside").contains(document.activeElement);
    renderPermissions();
    renderNeeds();
    renderForYou();
    syncUpdates(updatesHadFocus);
    syncPrompt();
    if (rid) {
      const version = d.room_versions?.[rid];
      if (S.shown !== rid || version == null || S.roomVersion !== version) {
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
        S.roomVersion = version;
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
    renderWhere();
    renderSide(); renderRoomFiles(); renderHead();
    if (completing && !menu.hidden) showMentions();
    if (!rid) renderStream(force);
    $("connection").hidden = true;
    $("machine-state").textContent = "Connected";
  } catch (e) {
    if (farNow.trouble && !e.offline && !signedOut) { // the line at the top says it
      $("connection").hidden = true;
      $("machine-state").textContent = "Not connected";
      renderWhere();
    } else if (e.message !== "unauthorized" && !signedOut) {
      if (S.st) renderDirectory();
      $("machine-state").textContent = "Reconnecting";
      const status = $("connection");
      const message = e.offline ? e.message + ". Retrying." : "Could not load the page data. Retrying. " + e.message;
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
    "open-nav":"menu", "close-nav":"close", "close-updates":"close", "close-info":"close", "show-sessions":"agents", "back-to-room":"hash", find:"find", "close-find":"close",
    "room-tab":"hash", "machines-tab":"machine", "agents-tab":"agents",
    prev:"up", next:"down", details:"details", machine:"sliders", latest:"down",
  })) $(id).append(icon(name));

  const dark = matchMedia("(prefers-color-scheme: dark)"), themeKey = "a2p2.theme";
  function setTheme(night) {
    document.body.dataset.theme = night ? "dark" : "light";
    $("theme").replaceChildren(icon(night ? "sun" : "moon"));
    $("theme").title = night ? "Switch to light mode" : "Switch to dark mode";
    $("theme").setAttribute("aria-label", $("theme").title);
  }
  // The system's choice, until the person makes one.
  const chosen = recall(themeKey);
  setTheme(chosen ? chosen === "dark" : dark.matches);
  dark.addEventListener("change", e => { if (!recall(themeKey)) setTheme(e.matches); });
  $("theme").addEventListener("click", () => {
    setTheme(document.body.dataset.theme !== "dark");
    remember(themeKey, document.body.dataset.theme);
  });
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
    if (e.key !== "Enter" || e.isComposing) return;
    if (selectedMatch) findMessages(e.shiftKey ? -1 : 1, true);
    else searchAll();
  });
  $("find-all").addEventListener("click", searchAll);
  $("next").addEventListener("click", () => findMessages(1, true));
  $("prev").addEventListener("click", () => findMessages(-1, true));
  document.addEventListener("keydown", e => {
    if (e.isComposing || e.ctrlKey || e.altKey || e.metaKey || $("trace").open || $("info").open || $("app").hidden) return;
    if (e.key === "Escape") {
      if ($("app").classList.contains("nav-open")) $("close-nav").click();
      else if (!$("search").hidden) $("close-find").click();
    }
    if (e.key === "/" && !/^(INPUT|SELECT|TEXTAREA)$/.test(e.target.tagName) && !$("app").classList.contains("nav-open") && !sessionsShown()) {
      e.preventDefault();
      toggleSearch(true);
    }
  });
}

initWorkspace();
syncUpdates();
(async () => {
  if (code) {
    busy = true;
    try { await trade(); } catch (e) { token = ""; showAuthFail("This link did not work: " + e.message); } finally { busy = false; }
  }
  if (!token) { showAuthFail(); return; }
  if (signedOut) return;
  refresh(true);
  const poll = () => { if (!document.hidden) { refresh(); refreshSessions(); } };
  document.addEventListener("visibilitychange", poll);
  setInterval(poll, far ? 4000 : 2000);
  // Another computer is asked nothing while nobody looks.
  if (!far) setInterval(() => { if (document.hidden) peekTitle(); }, 15000);
})();
