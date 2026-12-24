"use strict";

const paths = {
  listen: "M14 12a2 2 0 1 1-4 0 2 2 0 1 1 4 0M8 8a6 6 0 0 0 0 8m8-8a6 6 0 0 1 0 8M5 5a10 10 0 0 0 0 14M19 5a10 10 0 0 1 0 14",
  hash: "M10 3 6 21M18 3l-4 18M4 9h17M3 15h17",
  machine: "M3 5h18v12H3zM8 21h8M12 17v4M7 9l2 2-2 2m5 0h3",
  agents: "M4 7h16v12H4zM12 7V3m-2 0h4M2 12v3m20-3v3M9 12v2m6-2v2",
  find: "M17 10a7 7 0 1 1-14 0 7 7 0 1 1 14 0m-2 5 6 6",
  menu: "M3 5h18M3 12h18M3 19h18",
  close: "M6 6l12 12M18 6 6 18",
  details: "M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0M12 11v6M12 7v.5",
  restore: "M4 4v6h6M4 10a9 9 0 1 1 1 7",
  sliders: "M3 7h4m6 0h8M3 17h8m6 0h4M7 7a3 3 0 1 0 6 0 3 3 0 1 0-6 0m4 10a3 3 0 1 0 6 0 3 3 0 1 0-6 0",
  moon: "M21 13A9 9 0 0 1 11 3a9 9 0 1 0 10 10Z",
  sun: "M16 12a4 4 0 1 0-8 0 4 4 0 1 0 8 0M12 2v2m0 16v2M2 12h2m16 0h2M5 5l1 1m12 12 1 1M5 19l1-1M18 6l1-1",
  down: "M6 9l6 6 6-6", up: "M6 15l6-6 6 6",
  reply: "M9 5 3 11l6 6M3 11h11q7 0 7 8",
  thread: "M10 17H8l-5 4V6a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v8a3 3 0 0 1-3 3h-8M8 9h8m-8 4h5",
  trace: "M5 9a3 3 0 1 0 0-6 3 3 0 0 0 0 6Zm14 12a3 3 0 1 0 0-6 3 3 0 0 0 0 6ZM8 6h10a3 3 0 1 1 0 6H6a3 3 0 1 0 0 6h10",
  code: "m7 7-5 5 5 5m10-10 5 5-5 5M14 4l-4 16",
  person: "M16 8a4 4 0 1 0-8 0 4 4 0 0 0 8 0ZM5 21v-1a7 5 0 0 1 14 0v1",
  send: "M4 12h16m-7-7 7 7-7 7",
};
const roomIcon = id => id === S.st.local ? "machine" : "hash";
function icon(name) {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("aria-hidden", "true");
  svg.setAttribute("viewBox", "0 0 24 24");
  const path = document.createElementNS("http://www.w3.org/2000/svg", "path");
  path.setAttribute("d", paths[name]);
  svg.append(path);
  return svg;
}

const sprites = [
  "M5 3h2v3h10V3h2v3h-2v2h3v3h2v7h-3v-4h-2v5h-4v-2h-2v2H7v-5H5v4H2v-7h2V8h3V6H5z M7 10v3h3v-3z M14 10v3h3v-3z",
  "M7 3h10v2h3v4h2v8h-2v3h-3v-3h-3v3h-4v-3H7v3H4v-3H2V9h2V5h3z M6 9v5h4V9z M14 9v5h4V9z",
  "M3 4h4v3h10V4h4v14h-3v2H6v-2H3z M6 10v4h3v-4z M15 10v4h3v-4z M10 15v2h4v-2z",
  "M10 2h4v4h5v3h3v8h-3v3H5v-3H2V9h3V6h5z M5 10v5h14v-5z M8 11h2v3H8z M14 11h2v3h-2z",
  "M2 5h3v3h3V5h8v3h3V5h3v7h-3v4h2v4h-4v-3H7v3H3v-4h2v-4H2z M7 10v3h3v-3z M14 10v3h3v-3z",
  "M9 2h6v3h3v3h3v10h-3v3h-3v-4H9v4H6v-3H3V8h3V5h3z M7 8v5h3V8z M14 8v5h3V8z",
];

const emblems = new Map([
  ["codex", "M2 5H22V19H2ZM5 7V17H19V7ZM7 8H9V10H11V14H9V16H7V14H9V10H7ZM12 14H17V16H12Z"],
  ["claude", "M10 2H14V7L18 3L21 6L17 10H22V14H17L21 18L18 21L14 17V22H10V17L6 21L3 18L7 14H2V10H7L3 6L6 3L10 7Z"],
  ["agy", "M12 2L23 21L12 16L1 21ZM12 8L8 15L12 13L16 15Z"],
  ["sol", "M10 1H14V5H10ZM10 19H14V23H10ZM1 10H5V14H1ZM19 10H23V14H19ZM4 4H7V7H4ZM17 4H20V7H17ZM4 17H7V20H4ZM17 17H20V20H17ZM9 7H15V9H17V15H15V17H9V15H7V9H9Z"],
  ["terra", "M12 2a10 10 0 1 0 0 20a10 10 0 1 0 0-20M4 11Q5 6 9 5L8 11ZM4 13H8L9 19Q5 18 4 13M10 11L11 5H13L14 11ZM10 13H14L13 19H11ZM16 11L15 5Q19 6 20 11ZM16 13H20Q19 18 15 19Z"],
  ["luna", "M12 2A10 10 0 1 0 22 14A8 8 0 0 1 12 2ZM18 2L19 5L22 6L19 7L18 10L17 7L14 6L17 5Z"],
]);
function avatar(id, kind) {
  const mine = kind === "self";
  const label = String(id).split("@")[0];
  let hash = 0;
  for (const c of label) hash = (hash * 31 + c.charCodeAt(0)) >>> 0;
  const face = el("span", mine ? "avatar self" : "avatar tone" + ((hash >>> 3) % 7));
  face.setAttribute("aria-hidden", "true");
  const svg = icon("person");
  if (!mine) {
    const family = label.toLowerCase().split(/[-_.]/, 1)[0];
    const emblem = kind === "local" && emblems.get(family);
    svg.firstChild.setAttribute("d", emblem || sprites[(hash >>> 5) % sprites.length]);
  }
  face.append(svg);
  return face;
}

// An earlier version stored a registration as activity, with both times equal.
const used = a => a.last_active === a.last_seen ? 0 : +new Date(a.last_active || 0);
const recent = a => used(a) > 0 ? used(a) : +new Date(a.last_seen || 0);
// An agent that registered and never made a call. A harness registers a name for
// every session, also for one whose agent works under another name.
const unused = a => a.label !== "human" && !(used(a) > 0);
// The daemon's rule (node.AgentActive), with its window from /api/state.
function isActive(a) {
  const last = recent(a);
  return a.label === "human" || a.listening === true || (last > 0 && Date.now() - last < S.idleAfter);
}
function orderedAgents() {
  return (S.st.agents || []).slice().sort((a, b) => (b.listening ? 1 : 0) - (a.listening ? 1 : 0) || unused(a) - unused(b) || recent(b) - recent(a));
}
// The open a2p2 wait --watch of an agent of this machine. It may run with no
// agent behind it, so it is not shown as one that listens (D205).
function watcherOf(id) {
  const l = S.st.listeners?.[id];
  return l?.state === "open" && l.kind === "watch" ? l : null;
}
const lastHere = a => unused(a) ? "not active yet" : ago(recent(a));
// In the narrow list of the sidebar a watcher is an icon, so that the name fits.
function listeningMark(watcher, long) {
  const text = !watcher ? "Listening" : long ? "Watcher since " + fmt(watcher.since) : "Watcher";
  const mark = el("span", watcher ? "listening watcher" : "listening", icon("listen"), el("span", watcher && !long ? "sr" : "", text));
  mark.title = watcher ? "a2p2 wait --watch has run since " + fmt(watcher.since) + ". The agent itself may not be running."
    : "An inbox wait is open. Room and message filters may apply.";
  return mark;
}
function renderDirectory() {
  $("room-count").textContent = $("rooms").children.length;

  const activeIds = new Set((S.st.agents || []).filter(isActive).map(a => a.id));
  $("agents-omitted").hidden = !S.agentsOmitted;
  $("agents-omitted").textContent = S.agentsOmitted + " more, not active lately, not listed. a2p2 status --all lists every agent.";
  const snapshot = JSON.stringify([[...activeIds], S.agentsOmitted, S.st.agents, S.st.listeners, S.st.levels, S.st.name, S.st.node, rooms().map(r => [r.id, r.label]),
    Math.floor(Date.now() / 60000)]);
  if (snapshot === S.sigs.agents) return;
  S.sigs.agents = snapshot;
  const ordered = orderedAgents();
  renderAgents(ordered, activeIds);
  const agents = ordered.filter(a => a.label !== "human");
  const active = agents.filter(a => activeIds.has(a.id));
  const rows = active.slice(0, 8).map(a => [a.id, escapeDisplay(a.label || a.id), lastHere(a), a.listening === true, watcherOf(a.id)]);
  const sig = JSON.stringify([rows, active.length, agents.length, S.agentsOmitted, S.st.name, S.st.node]);
  if (sig === S.sigs.directory) return;
  S.sigs.directory = sig;
  $("machine-name").textContent = escapeDisplay(S.st.name || fp(S.st.node));
  $("agent-count").textContent = active.length;
  $("agent-count").classList.remove("attention");
  $("roster").hidden = !agents.length;
  const list = $("agents");
  const focused = list.contains(document.activeElement) ? document.activeElement.dataset.agent : null;
  const old = new Map(Array.from(list.children, li => [li.firstChild.dataset.agent, li]));
  rows.forEach(([id, label, age, listening, watcher], index) => {
    const li = old.get(id) || el("li", "", btn("", "worker", () => openDetails("agents-tab", label)));
    old.delete(id);
    const button = li.firstChild;
    button.dataset.agent = id;
    button.setAttribute("aria-haspopup", "dialog");
    const tag = el("span", "age", age);
    button.replaceChildren(avatar(id, "local"), iso(label), tag);
    if (watcher) tag.replaceChildren(listeningMark(watcher), age);
    else if (listening) tag.replaceChildren(listeningMark());
    if (list.children[index] !== li) list.insertBefore(li, list.children[index] || null);
  });
  for (const li of old.values()) li.remove();
  $("all-agents").hidden = agents.length <= rows.length;
  $("all-agents").textContent = "View " + (S.agentsOmitted ? "" : "all ") + agents.length + " agents";
  if (focused) {
    const item = Array.from(list.children).find(li => li.firstChild.dataset.agent === focused);
    (item?.firstChild || $("all-agents")).focus({preventScroll:true});
  }
}

function matchRange(row, query) {
  if (!document.createTreeWalker) return null;
  for (const block of row.querySelectorAll(".from, .body:not(.md), .body.md :is(p, li, pre, td, th, .md-info, .md-h)")) {
    const text = block.textContent, folded = text.toLowerCase();
    let start = folded.indexOf(query);
    if (start < 0 || text !== block.innerText) continue;
    let end = start + query.length;

    if (folded.length !== text.length) {
      let offset = 0, lower = 0;
      const first = start;
      for (const char of text) {
        const next = lower + char.toLowerCase().length;
        if (lower <= first && first < next) start = offset;
        offset += char.length;
        if (next >= end) {
          end = offset;
          break;
        }
        lower = next;
      }
    }
    const walker = document.createTreeWalker(block, NodeFilter.SHOW_TEXT);
    const range = document.createRange();
    for (let node; (node = walker.nextNode()); ) {
      if (start >= 0 && start < node.length) range.setStart(node, start);
      if (end <= node.length) {
        range.setEnd(node, end);
        return range;
      }
      start -= node.length;
      end -= node.length;
    }
  }
  return null;
}

function revealMatch(row, range) {
  const rect = range?.getClientRects()[0];
  if (!rect) return row.scrollIntoView({block: "center"});
  const stream = $("stream");
  stream.scrollTop += rect.top + rect.height / 2 - stream.getBoundingClientRect().top - stream.clientHeight / 2;
  const box = range.startContainer.parentElement.closest(".md-pre, .md-table");
  if (!box) return;
  const bounds = box.getBoundingClientRect();
  if (rect.left < bounds.left || rect.right > bounds.right) {
    box.scrollLeft += rect.left - bounds.left - Math.max(0, (box.clientWidth - rect.width) / 2);
  }
}

let selectedMatch = null;
function findMessages(step = 0, reveal = false) {
  if ($("search").hidden) return;
  const query = $("query").value.trim().toLowerCase();
  const rows = Array.from($("msgs").querySelectorAll(".msg"));
  const hits = [];
  for (const row of rows) {
    row.classList.remove("hit");
    if (query && [".from", ".body"].some(s => {
      const part = row.querySelector(s);

      return (part.innerText ?? part.textContent).toLowerCase().includes(query);
    })) hits.push(row);
  }
  let i = hits.findIndex(row => row.dataset.key === selectedMatch);
  if (i < 0) i = hits.length - 1;
  const highlights = globalThis.CSS?.highlights;
  highlights?.delete("found");
  if (hits.length) {
    i = (i + step + hits.length) % hits.length;
    hits[i].classList.add("hit");
    const range = matchRange(hits[i], query);
    if (range && highlights && typeof Highlight === "function") highlights.set("found", new Highlight(range));
    if (reveal) {
      const toggle = hits[i].querySelector(".expand");
      if (toggle?.getAttribute("aria-expanded") === "false") toggle.click();
      revealMatch(hits[i], range);
    }
  }
  selectedMatch = hits.length ? hits[i].dataset.key : null;
  $("matches").textContent = !query ? "" : hits.length ? (i + 1) + " of " + hits.length : "No matches";
  $("next").disabled = $("prev").disabled = hits.length < 2;
}
function toggleSearch(open) {
  $("find").setAttribute("aria-expanded", String(open));
  if (!open) {
    $("query").value = "";
    findMessages();
  }
  $("search").hidden = !open;
  if (open) $("query").focus();
}

function streamViewport() {
  if (document.hidden || $("info").open || $("trace").open || $("app").classList.contains("nav-open")) return null;
  const rect = $("stream").getBoundingClientRect();
  const top = Math.max(0, rect.top), bottom = Math.min(window.innerHeight, rect.bottom);
  return bottom > top ? { top, bottom } : null;
}
function entryRow(m) {
  const id = m.key + "@" + m.version;
  return m.kind === "message" ? S.bodies.get(id)?.row : S.notesShown.get(id);
}
function entryVisible(m, bounds) {
  const row = entryRow(m);
  if (!row) return false;
  const rect = row.getBoundingClientRect();

  const overlap = Math.min(rect.bottom, bounds.bottom) - Math.max(rect.top, bounds.top);
  return rect.height > 0 && overlap >= Math.min(24, rect.height);
}
function trackScroll() {
  const sc = $("stream");
  $("latest").hidden = sc.scrollHeight - sc.scrollTop - sc.clientHeight < 100;
}
function showNav(open) {
  $("app").classList.toggle("nav-open", open);
  $("open-nav").setAttribute("aria-expanded", String(open));
  if (open) $("close-nav").focus();
}
function filterAgents() {
  const query = $("agent-filter").value.trim().toLowerCase();
  let shown = 0;
  for (const item of $("agent-list").children) {
    item.hidden = ($("active-only").checked && !item.activeAgent) || !item.dataset.label.includes(query);
    if (!item.hidden) shown++;
  }
  $("no-agents").hidden = shown > 0;
}
function openDetails(panel, label = "") {
  if (panel === "agents-tab" && (!label || Array.from($("agent-list").children).some(
    row => row.dataset.label === label.toLowerCase() && !row.activeAgent))) {
    $("active-only").checked = false;
  }
  $("agent-filter").value = label;
  filterAgents();
  selectPanel(panel);
  $("info").showModal();
}
function selectPanel(id) {
  for (const tab of $("panels").children) {
    const active = tab.id === id;
    tab.setAttribute("aria-pressed", String(active));
    $(tab.getAttribute("aria-controls")).hidden = !active;
  }
  $("node").scrollTop = 0;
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
