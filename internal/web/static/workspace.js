"use strict";
// Local view controls. This file has no access to the network or session storage.
// Icons use fixed paths only. Labels, keys and peer text never become SVG.
const paths = {
  hash: "M10 3 6 21M18 3l-4 18M4 9h17M3 15h17",
  find: "M17 10a7 7 0 1 1-14 0 7 7 0 1 1 14 0m-2 5 6 6",
  menu: "M3 5h18M3 12h18M3 19h18",
  close: "M6 6l12 12M18 6 6 18",
  details: "M5 3h14q2 0 2 2v14q0 2-2 2H5q-2 0-2-2V5q0-2 2-2M14 3v18",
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
function icon(name) {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("aria-hidden", "true");
  svg.setAttribute("viewBox", "0 0 24 24");
  const path = document.createElementNS("http://www.w3.org/2000/svg", "path");
  path.setAttribute("d", paths[name]);
  svg.append(path);
  return svg;
}

// Original pixel silhouettes. Their colors and shapes help scanning but
// never substitute for the visible address or local origin marks.
const sprites = [
  "M5 3h2v3h10V3h2v3h-2v2h3v3h2v7h-3v-4h-2v5h-4v-2h-2v2H7v-5H5v4H2v-7h2V8h3V6H5z M7 10v3h3v-3z M14 10v3h3v-3z",
  "M7 3h10v2h3v4h2v8h-2v3h-3v-3h-3v3h-4v-3H7v3H4v-3H2V9h2V5h3z M6 9v5h4V9z M14 9v5h4V9z",
  "M3 4h4v3h10V4h4v14h-3v2H6v-2H3z M6 10v4h3v-4z M15 10v4h3v-4z M10 15v2h4v-2z",
  "M10 2h4v4h5v3h3v8h-3v3H5v-3H2V9h3V6h5z M5 10v5h14v-5z M8 11h2v3H8z M14 11h2v3h-2z",
  "M2 5h3v3h3V5h8v3h3V5h3v7h-3v4h2v4h-4v-3H7v3H3v-4h2v-4H2z M7 10v3h3v-3z M14 10v3h3v-3z",
  "M9 2h6v3h3v3h3v10h-3v3h-3v-4H9v4H6v-3H3V8h3V5h3z M7 8v5h3V8z M14 8v5h3V8z",
];
function avatar(id, mine) {
  let hash = 0;
  for (const c of String(id).split("@")[0]) hash = (hash * 31 + c.charCodeAt(0)) >>> 0;
  const face = el("span", mine ? "avatar self" : "avatar tone" + ((hash >>> 3) % 7));
  face.setAttribute("aria-hidden", "true");
  const svg = icon("person");
  if (!mine) svg.firstChild.setAttribute("d", sprites[(hash >>> 5) % sprites.length]);
  face.append(svg);
  return face;
}

const recent = a => Math.max(+new Date(a.last_active || 0), +new Date(a.last_seen || 0));
function renderDirectory() {
  $("room-count").textContent = rooms().length;
  const agents = (S.st.agents || []).filter(a => a.label !== "human");
  agents.sort((a, b) => recent(b) - recent(a));
  const rows = agents.slice(0, 8).map(a => [a.id, a.label || a.id, ago(recent(a))]);
  const sig = JSON.stringify([rows, agents.length, S.st.name, S.st.node]);
  if (sig === S.sigs.directory) return;
  S.sigs.directory = sig;
  $("machine-name").textContent = escapeDisplay(S.st.name || fp(S.st.node));
  $("agent-count").textContent = agents.length;
  $("roster").hidden = !rows.length;
  $("agents").replaceChildren(...rows.map(([id, label, age]) =>
    el("li", "", avatar(id), iso(escapeDisplay(label)), el("span", "age", age))));
  $("all-agents").hidden = agents.length <= rows.length;
  $("all-agents").textContent = "View all " + agents.length + " agents";
}

// Search the rendered messages without filtering the stream or changing
// receipts. Keep the same result when a refresh appends another match.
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
      // innerText keeps adjacent paragraphs and table cells separate.
      return (part.innerText ?? part.textContent).toLowerCase().includes(query);
    })) hits.push(row);
  }
  let i = hits.findIndex(row => row.dataset.key === selectedMatch);
  if (i < 0) i = hits.length - 1;
  if (hits.length) {
    i = (i + step + hits.length) % hits.length;
    hits[i].classList.add("hit");
    if (reveal) hits[i].scrollIntoView({block: "center"});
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
// A narrow layout can put the entire stream behind navigation or below
// pending work. Recheck after the asynchronous session check as well.
function streamVisible() {
  if ($("info").open || $("trace").open || $("app").classList.contains("nav-open")) return false;
  const rect = $("stream").getBoundingClientRect();
  return rect.height > 0 && rect.bottom > 0 && rect.top < window.innerHeight;
}
function trackScroll() {
  const sc = $("stream");
  $("latest").hidden = sc.scrollHeight - sc.scrollTop - sc.clientHeight < 100;
}
function showNav(open) {
  $("app").classList.toggle("nav-open", open);
  if (open) $("close-nav").focus();
}
function filterAgents() {
  const query = $("agent-filter").value.trim().toLowerCase();
  let shown = 0;
  for (const item of $("agent-list").children) {
    item.hidden = !item.dataset.label.includes(query);
    if (!item.hidden) shown++;
  }
  $("no-agents").hidden = shown > 0;
}
function selectPanel(id) {
  for (const tab of $("panels").children) {
    const active = tab.id === id;
    tab.setAttribute("aria-pressed", String(active));
    $(tab.getAttribute("aria-controls")).hidden = !active;
  }
  $("info").scrollTop = 0;
}
function initWorkspace() {
  for (const [id, name] of Object.entries({
    "open-nav":"menu", "close-nav":"close", "close-info":"close", find:"find", "close-find":"close",
    prev:"up", next:"down", details:"details", machine:"sliders", latest:"down",
  })) $(id).append(icon(name));
  document.querySelector(".room-title").append(icon("hash"));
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
  $("agent-filter").addEventListener("input", filterAgents);
  for (const [id, panel] of [["machine", "machines-tab"], ["details", "room-tab"], ["all-agents", "agents-tab"]]) {
    $(id).addEventListener("click", () => {
      $("agent-filter").value = "";
      filterAgents();
      selectPanel(panel);
      $("info").showModal();
    });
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
  document.addEventListener("keydown", e => {
    if (e.isComposing || e.ctrlKey || e.altKey || e.metaKey || $("trace").open || $("info").open || $("app").hidden) return;
    if (e.key === "Escape") {
      if ($("app").classList.contains("nav-open")) $("close-nav").click();
      else if (!$("search").hidden) $("close-find").click();
    }
    if (e.key === "/" && !/^(INPUT|SELECT|TEXTAREA)$/.test(e.target.tagName) && !$("app").classList.contains("nav-open")) {
      e.preventDefault();
      toggleSearch(true);
    }
  });
}
