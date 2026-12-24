"use strict";

const $ = (id) => document.getElementById(id);

const S = { st: null, counts: {}, unread: [], questions: [], replies: [], sent: [], waiting: 0, alerts: [], requests: [], room: null, msgs: [], older: [], notes: [], more: true, done: false, reply: null, sigs: {}, toSig: "", gen: 0, olderGen: 0, shown: null, historyVersion: null, outcome: "", risky: new Set(), qShown: new Map(), qDrawn: new Map(), fyShown: new Map(), fyDrawn: new Map(), raw: new Set(), bodies: new Map(), retries: [], notesShown: new Map(), boundary: "", toChosen: "" };

let token = "", run = "", code = "", signedOut = "", verified = false;
const NOT_CONNECTED = "Not connected to this machine's a2p2 daemon, so nothing was sent. The page retries on its own.";
try { token = sessionStorage.getItem("a2p2.session") || ""; run = sessionStorage.getItem("a2p2.run") || ""; } catch (e) {  }
if (location.hash.length > 1) {
  try {
    const h = decodeURIComponent(location.hash.slice(1));
    if (h.startsWith("c=")) code = h.slice(2);
  } catch (e) {}
}
history.replaceState(null, "", location.pathname + location.search);

function el(tag, cls, ...kids) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  for (const k of kids) if (k != null) e.append(k.nodeType ? k : document.createTextNode(String(k)));
  return e;
}
function btn(label, cls, fn, title) {
  const b = el("button", cls, label);
  b.type = "button";
  if (title) b.title = title;
  b.addEventListener("click", (ev) => { ev.stopPropagation(); fn(ev); });
  return b;
}
const fp = (id) => String(id || "").slice(0, 8);

function sizeText(n) {
  n = Number(n) || 0;
  if (n < 1024) return n + " bytes";
  const units = ["KiB", "MiB", "GiB"];
  let v = n / 1024, u = 0;
  while (v >= 1024 && u < units.length - 1) { v /= 1024; u++; }
  return v.toFixed(1) + " " + units[u] + " (" + n + " bytes)";
}
function fmt(t) {
  const d = new Date(t), now = new Date();
  if (isNaN(d)) return "";
  const hm = d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
  return d.toDateString() === now.toDateString() ? hm : d.toLocaleDateString([], { month: "short", day: "numeric" }) + " " + hm;
}
function ago(t) {
  const s = Math.max(0, (Date.now() - new Date(t).getTime()) / 1000);
  if (s < 60) return "just now";
  if (s < 3600) return Math.floor(s / 60) + "m ago";
  if (s < 86400) return Math.floor(s / 3600) + "h ago";
  return Math.floor(s / 86400) + "d ago";
}

const skipped = Symbol("view changed");
async function api(path, body, stillCurrent, signal) {
  if (signedOut) throw new Error(signedOut);
  const isState = path === "/api/state" || path.startsWith("/api/state?");
  if (!isState) await checkRun(body !== undefined, signal);
  if (signal?.aborted) throw signal.reason || new Error("aborted");
  if (stillCurrent && !stillCurrent()) return skipped;
  const opt = { headers: { Authorization: "Bearer " + token } };
  if (signal) opt.signal = signal;
  if (body !== undefined) {
    opt.method = "POST";
    opt.headers["Content-Type"] = "application/json";
    opt.body = JSON.stringify(body);
  }
  try {
    const r = await fetch(path, opt);
    let j = null;
    try { j = await r.json(); } catch (e) { if (signal?.aborted) throw e; }
    if (signal?.aborted) throw signal.reason || new Error("aborted");
    if (r.status === 401) { showAuthFail(); throw new Error("unauthorized"); }
    if (!fromRun(r)) throw new Error(signedOut || "request failed (" + r.status + ")");
    if (!r.ok) throw Object.assign(new Error((j && j.error) || "request failed (" + r.status + ")"), { status: r.status });

    if (path === "/api/send" && (!j || !body?.room || j.room !== body.room ||
        typeof j.id !== "string" || !/^[0-9a-f]{64}$/.test(j.id))) {
      throw new Error("Missing or mismatched send receipt.");
    }
    if (isState && (!j || j.run !== run)) {
      showAuthFail("This page belongs to an earlier run of the a2p2 daemon, or something else answers on its port.");
      throw new Error(signedOut);
    }
    if (isState) verified = true;
    return j;
  } catch (e) {
    if (signal?.aborted) throw e;
    if (isState) verified = false;
    throw e;
  }
}

async function checkRun(post, signal) {
  if (post) {
    try { await api("/api/state?check=1", undefined, undefined, signal); } catch (e) { if (signal?.aborted) throw e; }
  }
  if (signal?.aborted) throw signal.reason || new Error("aborted");
  if (signedOut) throw new Error(signedOut);
  if (!verified) throw new Error(NOT_CONNECTED);
}

function fromRun(r) {
  const h = r.headers.get("A2P2-Run");
  if (h && h === run) return true;
  if (!h && !r.ok) return false;
  showAuthFail("This page belongs to an earlier run of the a2p2 daemon, or something else answers on its port.");
  return false;
}

function showAuthFail(why) {
  signedOut = "signed out";
  renderTitle(0);
  if ($("info").open) $("info").close();
  $("read-tools").open = false;
  if ($("trace").open) $("trace").close();
  token = "";
  try { sessionStorage.removeItem("a2p2.session"); sessionStorage.removeItem("a2p2.run"); } catch (e) {  }
  if (why) $("authwhy").textContent = why;
  $("connection").hidden = true; $("app").hidden = true; $("authfail").hidden = false;
}

async function trade() {
  const r = await fetch("/api/session", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ code }) });
  let j = null;
  try { j = await r.json(); } catch (e) {  }
  if (!r.ok || !j || !j.session) { token = ""; showAuthFail((j && j.error) || "This link did not work (" + r.status + ")."); return; }
  token = j.session; run = j.run || "";
  try { sessionStorage.setItem("a2p2.session", token); sessionStorage.setItem("a2p2.run", run); } catch (e) {  }
}

const rooms = () => (S.st && S.st.rooms) || [];
const room = () => rooms().find((r) => r.id === S.room) || null;

const KEPT_INVISIBLE = /[\u200b\u200c\u200d\u200f\u061c\ufe0e\ufe0f\u{e0100}-\u{e01ef}]/gu;
const LABEL_BLANK = /[\t\n\v\f\r \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u2800\u3000]+/gu;
const drawnLabel = (l) => escapeDisplay(l).normalize("NFC").replace(KEPT_INVISIBLE, "")
  .replace(LABEL_BLANK, " ").replace(/^ | $/g, "").toLowerCase();
function roomParts(id) {
  const entries = rooms();
  const r = entries.find((r) => r.id === id);
  if (!r) return [escapeDisplay(id), ""];
  const same = entries.some((other) => other.id !== id && drawnLabel(other.label) === drawnLabel(r.label));
  return [escapeDisplay(r.label), same ? " (" + escapeDisplay(id) + ")" : ""];
}

const roomLabel = (id) => { const [l, idText] = roomParts(id); return "\u2068" + l + "\u2069" + idText; };

const roomNode = (id) => { const [l, idText] = roomParts(id); return [iso(l), idText]; };

function machineName(node, roomId) {
  if (S.st && node === S.st.node) return "this machine";
  const r = rooms().find((r) => r.id === roomId);
  const m = ((r && r.members) || []).find((m) => m.node === node);
  return m && m.name ? escapeDisplay(m.name) + " " + fp(node) : "machine " + fp(node);
}

const unreadFor = (id) => S.unread.filter((m) => m.room === id);
const all = () => S.older.concat(S.msgs);

const NETWORK_WORDS = {
  off: "off (this machine only)",
  outbound: "outbound only (this machine can reach others, others cannot reach it)",
  on: "on (accepts incoming connections)",
};

const hiddenRooms = new Set();
const archiveKey = "a2p2.hiddenRooms";
try {
  const ids = JSON.parse(localStorage.getItem(archiveKey));
  if (Array.isArray(ids)) for (const id of ids) hiddenRooms.add(id);
} catch {}

function saveHiddenRooms() {
  try { localStorage.setItem(archiveKey, JSON.stringify([...hiddenRooms])); } catch {}
}

function renderSide() {
  const ul = $("rooms"), archived = $("hidden-rooms"), archive = $("archive");
  const attention = {};
  for (const r of rooms()) {
    const n = waitingForPerson({
      questions: (S.questions || []).filter(m => m.room === r.id),
      requests: (S.requests || []).filter(q => q.room === r.id),
    }) + (S.replies || []).filter(m => m.room === r.id).length + (S.humanMentions?.[r.id] || 0);
    if (n) attention[r.id] = n;
  }
  let changed = false, restored = null;
  for (const id of hiddenRooms) {
    if (attention[id] || failedSends.has(id)) {
      hiddenRooms.delete(id);
      if (!restored) restored = id;
      changed = true;
    }
  }
  if (changed) saveHiddenRooms();
  const choices = rooms().slice().sort((a, b) =>
    (S.activity?.[b.id] || 0) - (S.activity?.[a.id] || 0))
    .map(r => [r.id, roomParts(r.id), attention[r.id] || 0,
      (r.members || []).length, !!r.may_be_removed, hiddenRooms.has(r.id)]);
  const sig = JSON.stringify([S.room, choices, [...drafts.keys()], [...failedSends.keys()]]);
  if (sig !== S.sigs.rooms) {
    S.sigs.rooms = sig;
    const focus = document.activeElement;
    const archiveFocused = focus === $("archive-title");
    const focused = ul.contains(focus) || archived.contains(focus) ? focus.dataset.room : null;
    ul.replaceChildren();
    archived.replaceChildren();
    const countHidden = choices.filter(c => c[5]).length;
    archive.hidden = !countHidden;
    $("archive-title").textContent = "Hidden rooms (" + countHidden + ")";
    let restoredBtn = null;
    for (const [id, label, unread, count, removed, hidden] of choices) {
      const b = btn("", "room-choice", () => openRoom(id));
      b.dataset.room = id;
      if (id === restored && !hidden) restoredBtn = b;
      if (id === S.room) b.setAttribute("aria-current", "true");
      b.append(icon(roomIcon(id)), el("span", "l", iso(label[0]), label[1], el("span", "sub" + (removed ? " warn" : ""),
        removed ? REMOVED : count === 1 ? "this machine only" : count + " machines")));
      if (failedSends.has(id)) b.append(el("span", "draft-tag", "Check send"));
      else if (drafts.has(id)) b.append(el("span", "draft-tag", "Draft"));
      if (unread) {
        const badge = el("span", "badge", unread);
        badge.setAttribute("aria-label", unread + " needing your attention");
        b.append(badge);
      }
      const action = (hidden ? "Restore " : "Hide ") + roomLabel(id);
      const toggle = btn("", "icon room-visibility", () => {
        if (hidden) hiddenRooms.delete(id);
        else hiddenRooms.add(id);
        saveHiddenRooms();
        renderSide();
        if (!hidden) $("archive-title").focus();
      }, action);
      toggle.append(icon(hidden ? "restore" : "close"));
      toggle.setAttribute("aria-label", action);
      toggle.dataset.room = id;
      toggle.disabled = !!unread || failedSends.has(id);
      if (toggle.disabled) toggle.title = "Resolve pending items before hiding this room";
      (hidden ? archived : ul).append(el("li", id === S.room ? "sel" : "", b, toggle));
      if (id === focused && (!hidden || archive.open)) {
        (focus.className === toggle.className && !toggle.disabled ? toggle : b).focus({ preventScroll: true });
      }
    }
    if (archiveFocused && archive.hidden && restoredBtn) restoredBtn.focus({ preventScroll: true });
  }
  renderDirectory();
  renderDetails();
}
function renderDetails() {
  const box = $("members");

  const {name, node, listen: addresses, network, reach, files, peers} = S.st;
  const detailsSig = JSON.stringify([room(), name, node, addresses, network, reach, files, peers,
    rooms().map(r => [r.id, r.label]), Math.floor(Date.now() / 60000)]);
  if (S.sigs.details === detailsSig) return;
  S.sigs.details = detailsSig;
  const limits = box.querySelector("details");
  const r = room();
  const keepOpen = limits && limits.open && box.dataset.room === S.room;
  const refocus = limits && limits.contains(document.activeElement);
  box.dataset.room = S.room;
  box.replaceChildren();
  if (r) {
    box.append(el("h2", "", "Members of ", ...roomNode(r.id)));
    for (const m of r.members || []) {
      const adm = m.admin || (r.admins || []).includes(m.node);

      const shared = (r.members || []).length > 1;
      box.append(el("div", "mem", m.name ? escapeDisplay(m.name) : fp(m.node), m.name ? " " : null, m.name ? el("span", "muted", fp(m.node)) : null,
        " ", adm && shared ? el("span", "mark adm", "admin") : null));
    }
    for (const p of r.pending || []) box.append(el("div", "sub", "pending " + p.kind + " " + p.state + (p.reason ? ": " + p.reason : "")));
    if (r.limits && r.limits.length && r.id !== S.st.local) {
      const details = el("details", "", el("summary", "", "Room limits"), ...r.limits.map((l) => el("p", "sub", l)));
      details.open = !!keepOpen;
      box.append(details);
      if (refocus) details.firstChild.focus({ preventScroll: true });
    }
  }
  const machines = $("machines-panel");
  machines.replaceChildren();
  const listen = S.st.listen || [];
  const net = S.st.network || { state: listen.length ? "on" : "off" };
  machines.append(el("h2", "", "This machine"),
    el("div", "", el("strong", "", S.st.name), " ", el("span", "muted", fp(S.st.node))),
    el("div", "", el("span", "dot " + (net.state === "off" ? "" : "ok")), "Network: " + (NETWORK_WORDS[net.state] || net.state)));
  if (net.state !== "off" && S.st.reach) {
    const rc = S.st.reach;
    machines.append(el("div", "sub", "Reachable by peers: " + rc.state + (rc.checked ? ", checked " + ago(rc.checked) : "") +
      (rc.why ? " (" + rc.why + ")" : "")));
  }
  if (S.st.files) machines.append(el("div", "sub", "Files: " + sizeText(S.st.files.held) + " of " + sizeText(S.st.files.budget) + " held"));
  for (const a of listen) {
    const loopback = /^(127\.|\[::1\]:|localhost:)/i.test(a);
    machines.append(el("div", "sub", a + (loopback ? " (this machine only)" : "")));
  }
  machines.append(el("h2", "", "Other machines"));
  if (!(S.st.peers || []).length) machines.append(el("div", "sub", "No other machines yet."));
  for (const p of S.st.peers || []) {
    machines.append(el("div", "", p.name ? escapeDisplay(p.name) : fp(p.node), p.name ? " " : null, p.name ? el("span", "muted", fp(p.node)) : null),
      el("div", "sub", p.last_heard ? "heard " + ago(p.last_heard) : "not heard from yet"));
  }
}
function renderAgents(agents, activeIds) {
  const {levels} = S.st;
  const labels = new Map(rooms().map(r => [r.id, r.label]));
  const byAgent = new Map();
  const defByAgent = new Map();
  for (const l of levels || []) {
    if (!l.room) {
      defByAgent.set(l.agent, l.level);
      continue;
    }
    if (!byAgent.has(l.agent)) byAgent.set(l.agent, []);
    byAgent.get(l.agent).push(escapeDisplay(labels.get(l.room) || l.room) + ": " + l.level);
  }
  const list = $("agent-list");
  const old = new Map(Array.from(list.children, row => [row.dataset.id, row]));
  let index = 0;
  for (const a of agents) {
    const person = a.label === "human";
    const words = byAgent.get(a.id) || [];
    const def = defByAgent.get(a.id) || "all";
    const name = escapeDisplay(a.label || a.id);
    const listening = !person && a.listening === true;
    const watcher = watcherOf(a.id);
    const prior = old.get(a.id);
    old.delete(a.id);
    const age = lastHere(a);

    const active = activeIds.has(a.id);
    const sig = JSON.stringify([name, age, a.harness, words, def, listening, watcher, active]);
    if (prior && prior.agentSignature === sig) {
      if (list.children[index] !== prior) list.insertBefore(prior, list.children[index]);
      index++;
      continue;
    }
    const row = el("div", "agent", avatar(a.id, person ? "self" : "local"),
      el("div", "", el("strong", "", name), " ", el("span", "sub", escapeDisplay(a.harness) + " · " + age),
        person ? null : el("div", "sub", "level " + (words.length ? words.join(", ") + "; other rooms: " + def : def + " in every room"))));
    row.activeAgent = active;
    row.agentSignature = sig;
    row.dataset.id = a.id;
    if (listening) row.children[1].append(listeningMark(watcher, true));
    row.dataset.label = name.toLowerCase();
    if (prior) prior.remove();
    list.insertBefore(row, list.children[index++] || null);
  }
  for (const row of old.values()) row.remove();
  filterAgents();
}

const FILE_MODES = {
  off: "off: does not fetch a file it lacks for a member who asks",
  carry: "carry: fetches a file a member asks it for from the author and holds it while the text lives (the default)",
  keep: "keep: fetches every file of the room",
};
let filesNote = "";
function renderRoomFiles() {
  const box = $("roomfiles"), r = room(), f = r && r.files;
  if (box.contains(document.activeElement) && box.dataset.room === S.room) return;
  const sig = JSON.stringify([S.room, f, filesNote]);
  if (sig === S.sigs.files) return;
  S.sigs.files = sig;
  box.dataset.room = S.room;
  box.replaceChildren();
  if (!f) return;
  box.append(el("h2", "", "Files in ", ...roomNode(r.id)),
    el("div", "", "Setting: " + (FILE_MODES[f.mode] || f.mode)),
    el("div", "sub", sizeText(f.held) + " of " + sizeText(f.budget) + " held for this room"));
  const sel = el("select");
  sel.id = "files-mode";
  for (const m of ["off", "carry", "keep"]) { const o = el("option", "", m); o.value = m; sel.append(o); }
  sel.value = f.mode;
  const label = el("label", "", "Change setting");
  label.htmlFor = "files-mode";
  const rid = r.id;
  box.append(el("div", "row", label, sel, btn("Set files setting", "", () => setRoomFiles(rid, sel.value))));
  const ask = el("input");
  ask.type = "checkbox"; ask.id = "files-ask"; ask.checked = !!f.ask;
  ask.addEventListener("change", () => setRoomFiles(rid, "", ask.checked));
  const askLabel = el("label", "", "Ask me before agents on this computer send files here");
  askLabel.htmlFor = "files-ask";
  box.append(el("div", "row", ask, askLabel),
    el("div", "sub file-caution", "A file that looks like a secret, such as a key, always asks first."));
  if (filesNote) box.append(el("div", "sub", filesNote));
}
async function setRoomFiles(rid, mode, ask) {
  const generation = S.gen;
  let note;
  try {
    const v = await api("/api/room-files", ask === undefined ? { room: rid, mode } : { room: rid, ask });
    note = ask === undefined ? "Files setting is now " + v.mode + "."
      : v.ask ? "Agents on this computer now ask you before they send files here." : "Agents on this computer now send files here without asking.";
  } catch (e) { note = "Could not change the files setting: " + e.message; }
  if (generation !== S.gen) return;
  filesNote = note;
  S.sigs.files = "";
  if ($("roomfiles").contains(document.activeElement)) document.activeElement.blur();
  await refresh(true);
}

function approvalLabel(r) {
  if (r.kind === "send_files") return "Approve send with files";
  switch (r.action) {
    case "admit": return "Approve member";
    case "admit_admin": return "Approve admin";
    case "remove": return "Approve removal";
    default: return "Approve request";
  }
}

function requestCreatedText(r) {
  const made = r.created && !String(r.created).startsWith("0001") ? fmt(r.created) : "";
  if (!made) return "";
  return (r.kind === "send_files" ? "Staged " : "Requested ") + ago(r.created) + " (" + made + ")";
}

function requestCard(r, row) {

  const c = el("div", "qcard", el("div", "sub", "Request " + fp(r.id)), el("div", "txt", ...isolated(r.text)));
  const created = requestCreatedText(r);
  const ageEl = created ? el("div", "sub", created) : null;
  const due = r.deadline && !String(r.deadline).startsWith("0001") ? (fmt(r.deadline) || r.deadline) : "";
  if (r.warning) c.append(el("div", "warnline", "Warning: ", ...isolated(r.warning)));
  if (r.kind === "send_files") {
    c.append(sendTerms(r));
    if (ageEl) c.append(ageEl);
    if (due) c.append(el("div", "sub", "Expires " + due + ", declined unless approved"));
  } else {
    if (r.name && r.kind !== "network") c.append(el("div", "sub", NAME_NOTES[r.name_from] || NAME_NOTES[""]));
    if (ageEl) c.append(ageEl);
    if (due) c.append(el("div", "sub", "Invite expires " + due));
  }
  c.append(row);
  c.ageEl = ageEl;
  c.decisionRow = row;
  return c;
}

function refreshRequestAges() {
  const box = $("requests");
  const byId = new Map(S.requests.map((r) => [r.id, r]));
  for (const card of Array.from(box.children)) {
    const r = byId.get(card.dataset.id);
    if (!r || !card.ageEl) continue;
    const text = requestCreatedText(r);
    if (text && card.ageEl.textContent !== text) card.ageEl.textContent = text;
  }
}

const NAME_NOTES = {
  machine: "The machine chose its own name. Check its fingerprint.",
  admin: "The admin who signed the first entry chose this name. Check the fingerprint against the room's members.",
  here: "The name was given on this machine. Check the fingerprint.",
  "": "Check the machine's fingerprint, not its name.",
};

function sendTerms(r) {
  const t = el("dl", "terms");
  const row = (k, ...v) => t.append(el("dt", "", k), el("dd", "", ...v));
  row("agent", r.agent || "");
  row("room", iso(escapeDisplay(r.room_label)), " (" + r.room + ")");
  const to = r.to || [];
  if (to.length === 1 && to[0] === "everyone") row("to", "everyone in the room (" + (r.members || 0) + " members)");
  else if (to.length) row("to", to.join(", "));
  else if (r.reply_to) row("to", (r.reply_author ? r.reply_author + ", " : "") + "the author of message " + r.reply_to);
  if (r.reply_to) row("reply to", r.reply_to);
  if (r.replaces) row("replaces", r.replaces.id + ": \"" + r.replaces.line + "\"",
    ...(r.replaces.version ? [el("div", "sub", "its version " + r.replaces.version)] : []),
    el("div", "sub", "the replacement keeps its recipients and has only the files listed here"));

  row("text", el("pre", "body", r.body || r.text_line || ""));
  (r.files || []).forEach((f, i) => row("file " + (i + 1), el("div", "path", f.path),
    el("div", "sub", f.name + ", " + sizeText(f.size) + ", sha384 " + f.sha384 + (f.kept ? ", kept from the message replaced" : ""))));
  row("terms", r.terms || "");
  return t;
}

const pendingDecisions = new Map();
function renderRequests() {
  const box = $("requests");
  if (!S.requests.length && !box.firstChild) return;
  const focused = document.activeElement;
  const live = new Set(S.requests.map(r => r.id));
  const cards = new Map();
  for (const card of Array.from(box.children)) {
    if (live.has(card.dataset.id)) cards.set(card.dataset.id, card);
    else card.remove();
  }
  S.requests.forEach((r, index) => {
    const signature = JSON.stringify([r, S.risky.has(r.id)]);
    let card = cards.get(r.id);
    if (card?.requestSignature !== signature) {
      card?.remove();
      card = requestCard(r, decisionRow(r));
      card.dataset.id = r.id;
      card.requestSignature = signature;
    } else if (card.ageEl) {
      const text = requestCreatedText(r);
      if (text && card.ageEl.textContent !== text) card.ageEl.textContent = text;
    }
    if (box.children[index] !== card) box.insertBefore(card, box.children[index] || null);
    const pending = pendingDecisions.has(r.id);
    for (const b of card.decisionRow.querySelectorAll("button")) {
      if (b.disabled !== pending) b.disabled = pending;
    }
  });

  if (focused && focused !== document.activeElement && box.contains(focused)) focused.focus({ preventScroll: true });
}

function decisionRow(r) {
  const row = el("div", "row");
  if (S.risky.has(r.id)) {

    row.append(el("div", "warnline", NOT_CAUGHT_UP),
      btn("Approve anyway, I accept this risk", "pri", () => decide(r, true, row, true), r.text),
      btn("Decline request", "", () => decide(r, false, row)));
  } else {
    const remove = r.action === "remove";
    row.append(
      btn(approvalLabel(r), remove ? "danger" : "pri", () => decide(r, true, row)),
      btn("Decline request", "", () => decide(r, false, row))
    );
  }
  return row;
}

const PAGE_TITLE = "a2p2 rooms"; // as in index.html
// waitingForPerson is what waits for the person in a state: open questions and
// pending requests, never unread mail.
const waitingForPerson = (d) => (d.questions || []).length + (d.requests || []).length;
function renderTitle(n) {
  const title = n ? "(" + n + ") " + PAGE_TITLE : PAGE_TITLE;
  if (document.title !== title) document.title = title;
}
// A hidden tab only keeps its title up to date: nothing is drawn, so nothing is
// marked shown or seen. A browser may run this about once a minute.
let peeking = false;
async function peekTitle() {
  if (peeking || signedOut) return;
  peeking = true;
  try {
    const d = await api("/api/state" + (S.room ? "?room=" + encodeURIComponent(S.room) : ""));
    if (document.hidden) renderTitle(waitingForPerson(d));
  } catch { /* the next one tries again; api signs out by itself */ }
  finally { peeking = false; }
}
function renderNeeds() {
  renderTitle(waitingForPerson(S));
  const qs = S.questions, retries = S.retries.filter((r) => !r.busy);
  const alerts = S.alerts.filter((a) => a.kind === "fork" || a.kind === "missing");
  const sig = JSON.stringify([
    S.requests, [...S.risky], alerts.map((a) => [a.id, roomLabel(a.room), a.text, a.since]),
    qs.map((m) => [m.key, m.version, roomLabel(m.room)]), S.outcome, retries.map((r) => [r.m.key, r.m.version, r.message]),
  ]);
  $("needs").hidden = !(qs.length || alerts.length || S.requests.length || S.outcome || retries.length);
  if (sig === S.sigs.n) {
    refreshRequestAges();
    return;
  }
  S.sigs.n = sig;
  renderRequests();
  const count = qs.length + alerts.length + S.requests.length;
  $("needs-title").textContent = count ? "Needs you (" + count + ")" : "Update";
  if ($("outcome").textContent !== S.outcome) $("outcome").textContent = S.outcome;
  $("retries").replaceChildren(...retries.map((r) => el("div", "warnline", "Not marked handled: " + questionName(r.m) + ": " + r.message + " ",
    btn("Retry marking handled", "", () => retryAck(r)))));
  const al = $("alerts");
  al.replaceChildren();
  for (const a of alerts) al.append(el("div", "warnline", a.kind + " in ", ...roomNode(a.room), ": " + escapeDisplay(a.text) + (a.since ? " (since " + fmt(a.since) + ")" : "")));
  $("questions-title").hidden = !qs.length;
  $("questions-note").hidden = !qs.length;
  $("mark-all").hidden = qs.length < 2;
  const box = $("questions");

  const existing = new Map(Array.from(box.children, (card) => [card.dataset.key, card]));
  S.qShown = new Map();
  S.qDrawn = new Map();
  for (const m of qs) {
    S.qShown.set(m.key, m.version);
    S.qDrawn.set(m.key, m);
    const prev = existing.get(m.key);
    existing.delete(m.key);
    if (prev && prev.dataset.version === m.version) {
      prev.firstChild.replaceChildren(...askedBy(m), " ", prev.md.link);
      continue;
    }
    const input = el("textarea");
    input.rows = 1;
    input.placeholder = "Write a reply";
    input.setAttribute("aria-label", "Reply to \u2068" + escapeDisplay(m.from) + "\u2069 in " + roomLabel(m.room));
    const error = el("div", "question-error");
    error.setAttribute("role", "alert");
    const answer = (t) => t.trim() && sendAnswer(m, t.trim(), error);

    input.addEventListener("keydown", (e) => { if (e.key === "Enter" && !e.shiftKey && !e.isComposing) { e.preventDefault(); answer(input.value); } });
    input.addEventListener("input", () => { input.style.height = "auto"; input.style.height = input.scrollHeight + "px"; });
    const row = el("div", "row");

    for (const c of m.choices || []) {
      row.append(btn(escapeChoice(c), "choice", () => choiceHidden(c)
        ? showQuestionError(m, error, HIDDEN_CHOICE) : answer(c)));
    }
    row.append(input, btn("Send reply", "", () => answer(input.value)), btn("Mark handled without replying", "link", () => dismissQuestion(m, error)));
    const md = messageBody(m, m.text || "", "txt", "card");
    const card = el("div", "qcard ask", el("div", "sub", ...askedBy(m), " ", md.link), el("div", "sub", ASK_NOTE),
      md.body, md.expand, row, error);
    card.md = md;
    card.dataset.key = m.key;
    card.dataset.version = m.version;
    if (prev) prev.replaceWith(card); else box.append(card);
  }
  for (const obsolete of existing.values()) obsolete.remove();
}

const askedBy = (m) => [...sentBy(m), (m.to || []).includes(S.st.human) ? ", asked of you" : ", asked of everyone in the room"];
function sentBy(m) {
  const marks = authorMarks(m, false);
  marks.push(...removedMark(m));
  return [iso(escapeDisplay(m.from)), marks.length ? " (" + marks.join(", ") + ")" : "", " on ",
    iso(machineName(m.from_node, m.room)), " in ", ...roomNode(m.room)];
}
const ASK_NOTE = "Choosing an answer sends it as your reply and approves nothing.";
const HIDDEN_CHOICE = "This choice holds characters that do not show, that change how text reads, or blanks that " +
  "would not be sent as shown (written \\u{...}). " +
  "It was not sent. Type your reply instead.";

const NOT_CAUGHT_UP = "This machine has not checked the room's log with another member since it started. " +
  "If it was restored from a backup, approving now can damage the room's admin record (two different entries " +
  "signed at one position, a fork). Approve again only if every other member is gone or you are sure this " +
  "machine holds the room's latest log.";
async function decide(r, approve, row, notCaughtUpOK) {
  if (pendingDecisions.has(r.id)) return;
  pendingDecisions.set(r.id, Infinity);
  for (const b of row.querySelectorAll("button")) b.disabled = true;
  try {

    const o = await api("/api/confirm", { id: r.id, approve, text: r.text, terms: r.terms || "", not_caught_up_ok: !!notCaughtUpOK });
    if (o.reason === "not_caught_up") {
      S.risky.add(r.id);
      S.outcome = "Request " + fp(r.id) + " is not decided: this machine has not caught up with the room. Read the warning below.";
    } else {
      S.risky.delete(r.id);
      S.outcome = "Request " + fp(r.id) + ": " + o.state + (o.reason ? " (" + o.reason + ")" : "");
    }
  } catch (e) { S.outcome = "Request " + fp(r.id) + " failed: " + e.message; }

  pendingDecisions.set(r.id, stateRequest);
  refresh(true);
}

async function confirmSeen(entries, stillCurrent, signal) {
  const ok = new Set();
  if (!entries.length) return ok;
  const room = entries[0].room;
  if (entries.some(m => m.room !== room)) throw new Error("Confirm one room at a time.");
  const r = await api("/api/seen", {
    room,
    entries: entries.map((m) => ({ key: m.key, version: m.version })),
  }, stillCurrent, signal);
  if (r === skipped) return ok;
  const asked = new Set(entries.map((m) => m.key));
  const unknown = new Error("The daemon did not say which messages it marked read.");
  if (!Array.isArray(r?.results) || r.results.length !== asked.size) throw unknown;
  for (const x of r.results) {
    if (typeof x?.ok !== "boolean" || !asked.delete(x.key)) throw unknown;
    if (x.ok) ok.add(x.key);
  }

  const versions = new Map(entries.map(m => [m.key, m.version]));
  const keep = m => !ok.has(m.key) || versions.get(m.key) !== m.version;
  S.unread = S.unread.filter(m => {
    if (keep(m)) return true;
    if (S.counts[m.room]) S.counts[m.room]--;
    return false;
  });
  S.questions = S.questions.filter(keep);
  S.replies = S.replies.filter(keep);
  return ok;
}

const questionOnScreen = (m) => S.qShown.get(m.key) === m.version;
const replyOnScreen = (m) => S.fyShown.get(m.key) === m.version;

let stateRequest = 0;
const dropRetry = (r) => { S.retries = S.retries.filter((x) => x !== r); };
async function reportHandled(r, needsSeen) {
  const m = r.m;
  r.busy = true;
  try {
    if (r.message) renderNeeds();
    if (needsSeen) {
      const ok = await confirmSeen([m]);
      if (!ok.has(m.key)) {
        dropRetry(r);
        throw new Error("could not confirm the question as read; it stays listed");
      }
    }
    needsSeen = false;
    await api("/api/ack", { id: m.id, version: m.version });
    dropRetry(r);
  } catch (e) {
    if (!needsSeen && e.status >= 400 && e.status < 500) {
      dropRetry(r);
      e.message += " (refused for good; not offered again)";
    }
    r.message = e.message;
    throw e;
  } finally {
    r.after = stateRequest;
    r.busy = false;
  }
}
async function finishQuestion(m, onScreen = questionOnScreen) {
  if (!onScreen(m)) throw new Error("the question changed; read the new version first");
  let r = S.retries.find((x) => x.m.key === m.key && x.m.version === m.version);
  if (!r) { r = { m }; S.retries.push(r); }
  if (r.busy) throw new Error("already marking this question handled");
  await reportHandled(r, true);
  S.sigs.n = "";
  refresh(true);
}

const answering = new Set();

const refused = e => e.status >= 400 && e.status < 500;
async function sendAnswer(m, text, error) {
  if (answering.has(m.key)) return;
  answering.add(m.key);
  let sent = false;
  try {
    if (!questionOnScreen(m)) return showQuestionError(m, error, "The question changed. Read the new version first.");
    await api("/api/send", { room: m.room, text, reply_to: m.id, reply_version: m.version });
    sent = true;
    await finishQuestion(m);
  } catch (e) {
    const message = sent ? "Reply sent. Could not mark the question handled. " + e.message
      : refused(e) ? "Reply refused. " + e.message
      : "Reply unconfirmed. " + e.message + " Check room history before resending.";
    showQuestionError(m, error, message);
  } finally { answering.delete(m.key); }
}
// A reply sent from the message box settles the open question it answers, as
// the card's button does. An edited question has another version and stays open.
async function settleReplied(reply) {
  const m = S.questions.find((q) => q.id === reply.id && q.version === reply.version);
  if (!m || answering.has(m.key)) return;
  answering.add(m.key);
  try { await finishQuestion(m, () => true); } catch (e) {
    const card = Array.from($("questions").children).find((c) => c.dataset.key === m.key);
    showQuestionError(m, card?.querySelector("div.question-error") || {}, "Reply sent. Could not mark the question handled. " + e.message);
  } finally { answering.delete(m.key); }
}
async function dismissQuestion(m, error) {
  if (answering.has(m.key)) return;
  answering.add(m.key);
  try { await finishQuestion(m); } catch (e) {
    showQuestionError(m, error, e.message);
  } finally { answering.delete(m.key); }
}

function questionName(m) {
  const cs = Array.from(m.text || "");
  return escapeDisplay(m.from) + ' "' + escapeDisplay(cs.slice(0, 40).join("")) + (cs.length > 40 ? "..." : "") + '"';
}
async function retryAck(r) {
  if (r.busy || !S.retries.includes(r)) return;
  try {
    await reportHandled(r, false);
    S.outcome = "Marked handled: " + questionName(r.m) + ".";
  } catch (e) {
    S.outcome = "Could not mark " + questionName(r.m) + " handled: " + e.message;
  }
  refresh(true);
}

async function dismissAll() {
  const drawn = [];
  for (const card of $("questions").children) {
    const m = S.qDrawn.get(card.dataset.key);
    if (!m || m.version !== card.dataset.version) continue;
    const draft = () => { const t = card.querySelector("textarea"); return !!t && !!t.value.trim(); };
    drawn.push({ m, card, draft, held: answering.has(m.key) ? "reply" : draft() ? "draft" : "" });
  }
  const left = { reply: 0, draft: 0, changed: 0 }, failures = [];
  let handled = 0;
  for (const { m, card, draft, held } of drawn) {
    const why = held || (answering.has(m.key) ? "reply" : draft() ? "draft" : !questionOnScreen(m) ? "changed" : "");
    if (why) { left[why]++; continue; }
    answering.add(m.key);
    try { await finishQuestion(m); handled++; } catch (e) {
      failures.push({ m, message: e.message });
      showQuestionError(m, card.querySelector("div.question-error"), e.message);
    } finally { answering.delete(m.key); }
  }
  const parts = [handled + " of " + drawn.length + " marked handled."];
  for (const f of failures) parts.push("Not handled: " + questionName(f.m) + ": " + f.message + (S.retries.some((r) => r.m.key === f.m.key && r.m.version === f.m.version) ? " (retry below)." : "."));
  if (left.draft) parts.push(left.draft + " left because a draft reply is typed in " + (left.draft === 1 ? "it" : "them") + ".");
  if (left.reply) parts.push(left.reply + " left because a reply is being sent.");
  if (left.changed) parts.push(left.changed + " left because it changed after the press.");
  S.outcome = parts.join(" ");
  S.sigs.n = "";
  refresh(true);
}
$("mark-all").addEventListener("click", dismissAll);
function showQuestionError(m, error, message) {

  if (error.isConnected && S.questions.some((q) => q.key === m.key && q.version === m.version)) error.textContent = message;
  else S.outcome = message;
  refresh(true);
}

function renderForYou() {
  const rs = S.replies;
  $("foryou").hidden = !rs.length;
  const sig = JSON.stringify(rs.map((m) => [m.key, m.version, m.thread, roomLabel(m.room), m.from, machineName(m.from_node, m.room), removedMark(m), ...authorMarks(m)]));
  if (sig === S.sigs.fy) return;
  S.sigs.fy = sig;
  $("foryou-title").textContent = "For you (" + rs.length + ")";
  const box = $("foryou-rows");
  box.replaceChildren();
  S.fyShown = new Map();
  S.fyDrawn = new Map();

  for (const m of rs.slice().reverse()) {
    S.fyShown.set(m.key, m.version);
    S.fyDrawn.set(m.key, m);
    const row = el("div", "frow");
    row.dataset.key = m.key;
    row.dataset.version = m.version;
    row.append(el("div", "sub", ...sentBy(m)),
      el("div", "row", el("span", "ftext", escapeDisplay(m.text || "")),
        btn("Show", "link", () => { openRoom(m.room); openThread(m.thread || m.id, m.id); }),
        btn("Clear", "link", () => clearReply(m))));
    box.append(row);
  }
}

async function clearReply(m) {
  if (answering.has(m.key)) return;
  answering.add(m.key);
  try {
    await finishQuestion(m, replyOnScreen);
  } catch (e) {
    S.outcome = "Could not clear " + questionName(m) + ": " + e.message +
      (S.retries.some((r) => r.m.key === m.key && r.m.version === m.version) ? " (retry below)." : ".");
    S.sigs.n = "";
    refresh(true);
  } finally {
    answering.delete(m.key);
  }
}

async function clearAllForYou() {
  if ($("foryou-clear").disabled) return;
  $("foryou-clear").disabled = true;
  try { await clearDrawnReplies(); } finally { $("foryou-clear").disabled = false; }
}
async function clearDrawnReplies() {
  const drawn = [];
  for (const row of $("foryou-rows").children) {
    const m = S.fyDrawn.get(row.dataset.key);
    if (m && m.version === row.dataset.version) drawn.push(m);
  }
  let handled = 0, changed = 0;
  const failures = [];
  for (const m of drawn) {
    if (answering.has(m.key)) continue;
    if (!replyOnScreen(m)) { changed++; continue; }
    answering.add(m.key);
    try { await finishQuestion(m, replyOnScreen); handled++; } catch (e) { failures.push({ m, message: e.message }); }
    finally { answering.delete(m.key); }
  }
  const parts = [handled + " of " + drawn.length + " cleared."];
  for (const f of failures) parts.push("Not cleared: " + questionName(f.m) + ": " + f.message + (S.retries.some((r) => r.m.key === f.m.key && r.m.version === f.m.version) ? " (retry below)." : "."));
  if (changed) parts.push(changed + " left because it changed after the press.");
  S.outcome = parts.join(" ");
  S.sigs.n = "";
  refresh(true);
}

$("foryou-clear").addEventListener("click", clearAllForYou);

const removedMark = (m) => m.author_removed ? ["removed machine"] : [];
function authorMarks(m, showLocal = true) {
  const from = String(m.from || "");
  const label = from.split("@")[0];
  const person = label.toLowerCase() === "human";
  const out = [];
  if (from && person && !m.from_this_machine) out.push("another machine's person, not you");
  else if (from && person && label === "human" && !m.changed_by) out.push("this machine's person");
  else if (from && person && label !== "human") out.push("this machine, not its person");
  else if (from && m.from_this_machine && showLocal) out.push("this machine");
  if (m.id_shared) out.push("id written in full: short id shared");
  if (m.edited) out.push("edited");

  if (m.changed_by) {
    const c = String(m.changed_by).split("@")[0];
    const who = c.toLowerCase() !== "human" ? "" : !m.from_this_machine ? ", another machine's person, not you"
      : c === "human" ? ", this machine's person" : ", this machine, not its person";
    out.push("changed by " + escapeDisplay(m.changed_by) + who);
  }
  return out;
}

function noteLine(n) {

  const what = { replaced: ": new text of message ", withdrawn: ": withdrawn, message ", expired: ": the text expired of message " }[n.kind] || " " + n.kind + " ";
  const line = el("div", "noteline", el("span", "from", escapeDisplay(n.from || "")));
  for (const k of authorMarks(n)) line.append(" ", el("span", "mark", k));
  line.append(what + fp(n.id) + " (" + fmt(n.created) + ")");
  if (n.kind === "replaced" && n.text) line.append(el("div", "body", escapeText(n.text)));
  return line;
}
function entryMeta(m) {
  const from = escapeDisplay(m.from), at = from.indexOf("@");
  const name = at < 0 ? [from] : [from.slice(0, at), el("span", "fingerprint", from.slice(at))];
  const meta = el("div", "meta", el("span", "from", ...name), el("span", "time", fmt(m.created)));
  for (const k of authorMarks(m)) meta.append(el("span", "mark", k));
  if (m.to && m.to.length) meta.append(el("span", "", "to " + m.to.map(escapeDisplay).join(", ")));
  if (m.parent) meta.append(el("span", "", "reply to " + fp(m.parent) + (m.parent_state && m.parent_state !== "here" ? " (" + m.parent_state + ")" : "")));
  for (const t of removedMark(m)) meta.append(el("span", "mark", t));
  if (m.late) meta.append(el("span", "mark", "late"));
  if (m.ask_handled) meta.append(el("span", "mark", "asks for handled reports"));
  return meta;
}

const FILE_STATES = {
  here: "on this machine", not_fetched: "not fetched yet", partial: "partially received",
  coming: "waiting for a copy", unavailable: "no copy available",
};
const FETCH_STATES = {
  partial: "only part of the file is here. Try again later.", coming: "waiting for a copy. Try again later.",
  fetching: "download in progress. Try again later.", unavailable: "no copy available. Check with the sender.",
  gone: "file no longer listed. Check the latest message.",
  too_large: "file exceeds a room or machine storage budget.",
  changed: "this machine's copy changed.",
};

const fileNotes = new Map();
const pendingFiles = new Set();
function syncFileRow(row) {
  const key = row.dataset.file;
  const busy = pendingFiles.has(key);
  const action = row.querySelector("button");

  if (action) action.setAttribute("aria-disabled", String(busy));
  row.querySelector(".file-note").textContent = busy ? "Getting the file…" : fileNotes.get(key) || "";
}

function syncFileViews(key) {
  for (const row of document.body.querySelectorAll("li.file-row")) {
    if (row.dataset.file === key) syncFileRow(row);
  }
}

function focusedFile(box) {
  const active = document.activeElement;
  return active && box.contains(active) && active.parentNode?.dataset?.file;
}
function restoreFileFocus(box, key) {
  if (!key || box.contains(document.activeElement)) return;
  for (const row of box.querySelectorAll("li.file-row")) {
    if (row.dataset.file === key) {
      row.querySelector("button")?.focus({ preventScroll: true });
      return;
    }
  }
}
function filesOf(m, redraw) {
  if (!(m.files || []).length && !m.files_pending && !m.files_note) return null;
  const box = el("ul", "files");
  box.setAttribute("aria-label", "Files");
  for (const f of m.files || []) {
    const key = m.id + "/" + f.sha384;
    const name = escapeDisplay(f.name);
    const li = el("li", "file-row", el("span", "fname", name), " ",
      el("span", "sub", sizeText(f.size) + ", " + (FILE_STATES[f.state] || f.state)));
    function addAction(label, title) {
      const action = btn(label, "link", () => download(m, f, redraw), title);
      action.setAttribute("aria-label", label + " " + name);
      li.append(" ", action);
    }
    if (f.state === "here") addAction("Download", "Save to this computer");
    else if (f.state === "partial" || f.state === "coming") addAction("Retry", "Check again and save if available");
    else if (f.state === "not_fetched" || f.state === "unavailable") addAction("Fetch", "Ask the room's members for this file");
    li.dataset.file = key;
    const note = el("div", "sub file-note");
    note.setAttribute("role", "status");
    li.append(note);
    syncFileRow(li);
    box.append(li);
  }
  if (m.files_pending) box.append(el("li", "sub", "The list of files is on its way."));
  if (m.files_note) box.append(el("li", "sub", "Files: " + m.files_note));
  return box;
}

async function download(m, f, redraw) {
  const key = m.id + "/" + f.sha384;
  if (pendingFiles.has(key)) return;
  pendingFiles.add(key);
  fileNotes.delete(key);
  try {
    syncFileViews(key);
    const q = "room=" + encodeURIComponent(m.room) + "&msg=" + encodeURIComponent(m.id) + "&sha=" + encodeURIComponent(f.sha384);
    await checkRun(true);
    const r = await fetch("/api/file?" + q, { headers: { Authorization: "Bearer " + token } });
    if (r.status === 401) { showAuthFail(); return; }
    if (!fromRun(r)) throw new Error(signedOut || "request failed (" + r.status + ")");
    const ct = r.headers.get("Content-Type") || "";
    if (!r.ok || !ct.startsWith("application/octet-stream")) {
      let j = null;
      try { j = await r.json(); } catch (e) {  }
      const state = j && j.state;
      fileNotes.set(key, state ? "Not saved: " + (FETCH_STATES[state] || state) + (j.reason ? " (" + j.reason + ")" : "")
        : "Not saved: " + ((j && j.error) || "request failed (" + r.status + ")"));
    } else {
      const blob = await r.blob();
      if (signedOut) return;
      const url = URL.createObjectURL(blob);
      const a = el("a");
      a.href = url;
      a.download = escapeDisplay(f.name).replace(/["'\/\\:*?<>|]/g, "_").replace(/^[. ]+|[. ]+$/g, "") || "file";
      a.hidden = true;
      document.body.append(a);
      a.click();
      a.remove();
      setTimeout(() => URL.revokeObjectURL(url), 60000);
      fileNotes.set(key, "Download sent to the browser.");
    }
  } catch (e) { fileNotes.set(key, "Not saved: " + e.message); }
  finally {
    pendingFiles.delete(key);
    syncFileViews(key);
  }
  if (signedOut) return;
  if (redraw) redraw();
  refresh(true);
}

const expandedMessages = new Set();
function messageBody(m, text, cls, view) {
  const escaped = escapeText(text), id = view + ":" + m.key;
  const body = el("div", cls);
  const expansionKey = view + ":" + m.id;
  let expand;
  function showFull(open) {
    body.classList.toggle("collapsed", !open);
    expand.textContent = open ? "Show less" : "Show full message";
    expand.setAttribute("aria-expanded", String(open));
  }
  if (text.length > 1500 || text.split(/\r\n?|\n/, 19).length > 18) {
    expand = btn("", "link expand", () => {
      if (expandedMessages.has(expansionKey)) expandedMessages.delete(expansionKey);
      else expandedMessages.add(expansionKey);
      showFull(expandedMessages.has(expansionKey));
    });
    expand.dataset.expandKey = m.key;
  }
  const link = btn("Show as written", "link", () => {
    if (S.raw.has(id)) S.raw.delete(id); else S.raw.add(id);
    draw();
    if (view === "stream") findMessages();
  });
  const draw = () => {
    const raw = S.raw.has(id);
    body.className = raw ? cls : cls + " md";
    if (expand) showFull(expandedMessages.has(expansionKey));
    body.replaceChildren(...(raw ? [escaped] : renderMarkdown(escaped)));
    link.textContent = raw ? "Show formatted" : "Show as written";
    if (view === "stream") {
      link.title = link.textContent;
      link.append(icon("code"));
    }
  };
  draw();
  return { body, link, expand };
}

function rowSignature({text, ...entry}) {
  return JSON.stringify(entry);
}
function actionKey(e) {
  if (e.target.parentNode !== e.currentTarget || e.isComposing) return;
  if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
  if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(e.key)) return;
  const bar = e.currentTarget, buttons = Array.from(bar.children);

  if (getComputedStyle(bar).flexDirection === "row-reverse") buttons.reverse();
  const step = e.key === "ArrowLeft" ? -1 : 1;
  const next = (buttons.indexOf(e.target) + step + buttons.length) % buttons.length;
  e.preventDefault();
  buttons[e.key === "Home" ? 0 : e.key === "End" ? buttons.length - 1 : next].focus();
}

function messageRow(m, b) {
  const actions = el("span", "actions");
  for (const [label, name, run] of [
    ["Reply", "reply", () => setReply(m)],
    ["Thread", "thread", () => openThread(m.thread || m.id)],
    ["Trace", "trace", () => openTrace(m.id)],
  ]) {
    const action = btn(label, "link", run, label);
    action.name = name;
    action.append(icon(name));
    actions.append(action);
  }
  b.link.name = "format";
  actions.append(b.link);
  actions.setAttribute("role", "toolbar");
  actions.setAttribute("aria-label", "Message from " + escapeDisplay(m.from) + " at " + fmt(m.created) + ", " + fp(m.id));
  actions.setAttribute("aria-describedby", "action-help");

  function selectAction(target) {
    if (target.parentNode !== actions) return;
    b.action = target;
    for (const button of actions.children) button.tabIndex = button === target ? 0 : -1;
  }
  selectAction(Array.from(actions.children).find(button => button.name === b.action?.name) || actions.firstChild);
  actions.addEventListener("focusin", e => selectAction(e.target));
  actions.addEventListener("keydown", actionKey);
  const mine = m.from === S.st.human && m.from_this_machine;
  const row = el("div", "msg" + (mine ? " mine" : ""), avatar(m.from, mine ? "self" : m.from_this_machine ? "local" : "remote"),
    el("div", "content", entryMeta(m), b.body, b.expand, filesOf(m)), actions);
  row.dataset.key = m.key;
  return row;
}

function forMe(m) {
  return m.to?.includes(S.st.human) || m.choices?.length || /^@everyone(?:$|[\p{White_Space}\p{P}])/iu.test(m.text);
}
function filterStream(enabled) {
  $("for-me").setAttribute("aria-pressed", String(enabled));
  renderStream(true);
}
$("for-me").addEventListener("click", () => filterStream($("for-me").getAttribute("aria-pressed") !== "true"));

function renderStream(force) {
  const filtered = $("for-me").getAttribute("aria-pressed") === "true";
  const list = all().filter(m => m.text && (!filtered || forMe(m)));
  const notes = filtered ? [] : S.notes;
  const signatures = list.map(rowSignature);
  const sig = JSON.stringify([S.room, S.st.human, signatures, notes.map(rowSignature), S.more, all().length]);
  if (sig === S.sigs.s && !force) return;
  S.sigs.s = sig;
  const sc = $("stream");
  const atBottom = sc.scrollHeight - sc.scrollTop - sc.clientHeight < 40;
  const box = $("msgs");
  const focus = focusedFile(box);
  const active = document.activeElement;
  const expandKey = box.contains(active) ? active.dataset.expandKey : null;
  let focusedMessage;
  const rows = [], drawn = new Map();
  for (const [i, m] of list.entries()) {
    const k = m.key + "@" + m.version;
    const b = S.bodies.get(k) || messageBody(m, m.text, "body", "stream");
    const actionFocused = active && b.action === active;
    if (b.signature !== signatures[i] || b.human !== S.st.human) {
      b.row = messageRow(m, b);
      b.signature = signatures[i];
      b.human = S.st.human;
    }
    if (actionFocused) focusedMessage = b.action;
    if (expandKey && expandKey === m.key) focusedMessage = b.expand || b.action;
    drawn.set(k, b);
    rows.push(b.row);
  }
  S.bodies = drawn;
  S.notesShown = new Map();
  for (const n of notes) {
    const row = noteLine(n);
    rows.push(row);
    S.notesShown.set(n.key + "@" + n.version, row);
  }

  const keep = new Set(rows);
  for (const child of Array.from(box.children)) if (!keep.has(child)) child.remove();
  for (const [i, row] of rows.entries()) {
    if (box.children[i] !== row) box.insertBefore(row, box.children[i] || null);
  }
  restoreFileFocus(box, focus);
  if (focusedMessage && !box.contains(document.activeElement)) {
    focusedMessage.focus({ preventScroll: true });
  }
  $("older").hidden = !S.more || !S.msgs.length;
  $("no-for-me").hidden = !filtered || list.length > 0;
  $("empty").hidden = filtered || !S.room || list.length > 0 || notes.length > 0 || all().length > 0;
  $("install-tip").hidden = S.agentsOmitted > 0 || (S.st.agents || []).some((a) => a.label !== "human");
  findMessages();
  if (atBottom && !selectedMatch && !box.contains(document.activeElement)) sc.scrollTop = sc.scrollHeight;
  trackScroll();
}
function updateCompose() {
  const r = room(), ready = !!r && S.shown === S.room;
  $("text").placeholder = r ? "Message " + roomLabel(r.id) : "Select a room";
  const b = $("compose").querySelector("button[type=submit]");
  const pending = sending.has(S.room);
  b.disabled = !ready || pending;
  b.setAttribute("aria-busy", String(pending));
}

let mentions = new Map(), writers = [], writersRequest = null, writersLoaded = -1;
let namesNoted = false;
let choices = [], highlighted = 0, completing = false, completionEnd = 0, navigated = false;
const composer = $("text"), menu = $("mentions");

function mentionScore(label, query) {
  const name = label.toLowerCase();
  if (!query) return 1;
  if (name === query) return 5;
  if (name.startsWith(query)) return 4;
  if (name.includes(query) || partsMatch(name, query)) return 3;
  let pos = 0;
  for (const char of query) {
    const next = name.indexOf(char, pos);
    if (next < 0) return 0;
    pos = next + char.length;
  }
  return 2;
}

// Everyone the message box can address, by full address.
function mentionPeople() {
  const people = new Map();
  const members = new Map((room()?.members || []).map(m => [m.node, m]));
  const localByLabel = new Map((S.st.agents || []).filter(a => a.label).map(a => [a.label, a]));
  function add(address, activity, inRoom) {
    const [label, node] = address.split("@");
    if (!label || !node || (node === S.st.node ? label === "human" : !members.has(node))) return;
    const old = people.get(address);
    const shared = members.get(node)?.id_shared || (node === S.st.node && S.st.id_shared);
    const local = node === S.st.node ? localByLabel.get(label) : null;
    const listening = !!(activity.listening ?? local?.listening ?? old?.listening);
    const seen = recent(activity) || 0;
    const roomTime = Math.max(inRoom ? seen : 0, old?.roomTime || 0);
    const activeTime = Math.max(roomTime, seen, local ? recent(local) : 0, old?.activeTime || 0);
    const idle = !!local && unused(local) && !listening && !roomTime;
    people.set(address, { idle, address, label, node, hint: shared ? node : fp(node), listening, watcher: local && watcherOf(local.id), roomTime, activeTime });
  }
  for (const w of writers) add(w.agent, w, true);
  for (const m of all()) {
    if (m.from && m.from_node) add(replyTarget(m).from, { last_seen: m.created }, true);
  }
  for (const a of S.st.agents || []) {
    if (a.label) add(a.label + "@" + S.st.node, a, false);
  }
  return people;
}

function mentionCandidates(query) {
  const people = mentionPeople(), here = new Set((S.st.agents || []).map(a => a.label));
  // An agent of this computer the short list leaves out is offered once its whole name is typed.
  const named = c => c.node === S.st.node && !here.has(c.label) && c.label.toLowerCase() === query;
  const active = [...people.values()].filter(c => named(c) || isActive({ label: c.label, listening: c.listening, last_active: c.activeTime }));
  const candidates = [...active, { label: "everyone", hint: "Addressed readers", roomTime: 0, activeTime: 0, listening: false }];
  for (const c of candidates) c.score = mentionScore(c.label, query);
  return candidates.filter(c => c.score).sort((a, b) =>
    b.score - a.score || Number(!a.address) - Number(!b.address) || Number(!!a.idle) - Number(!!b.idle) ||
    b.roomTime - a.roomTime || b.listening - a.listening || b.activeTime - a.activeTime ||
    a.label.localeCompare(b.label) || a.node.localeCompare(b.node));
}

function mentionQuery() {
  if (composer.selectionStart !== composer.selectionEnd) return null;
  if (/[\w@.-]/.test(composer.value.charAt(composer.selectionEnd))) return null;
  return /(?:^|\s)@([\w.-]*)$/.exec(composer.value.slice(0, composer.selectionStart))?.[1] ?? null;
}

function hideMentions() {
  completing = navigated = false;
  menu.hidden = true;
  choices = [];
  composer.removeAttribute("aria-activedescendant");
}

function highlightMention(index) {
  highlighted = (index + choices.length) % choices.length;
  Array.from(menu.children).forEach((row, i) => row.setAttribute("aria-selected", String(i === highlighted)));
  const row = menu.children[highlighted];
  composer.setAttribute("aria-activedescendant", row.id);
  row.scrollIntoView({ block: "nearest" });
}

function showMentions() {
  const query = mentionQuery();
  if (query === null || !S.room) return hideMentions();
  if (!completing) loadWriters();
  completionEnd = composer.selectionEnd;
  const selected = navigated && choices[highlighted];
  choices = mentionCandidates(query.toLowerCase());
  completing = true;
  if (!choices.length) {
    const near = nearestNames(query).map(p => "@" + escapeDisplay(p.label)).join(", ");
    const none = el("div", "mention sub", "No active agent matches @" + query + "." + (near ? " Nearest: " + near : ""));
    none.setAttribute("role", "option");
    none.setAttribute("aria-disabled", "true");
    menu.replaceChildren(none);
    menu.hidden = false;
    composer.removeAttribute("aria-activedescendant");
    return;
  }
  menu.replaceChildren(...choices.map((c, i) => {
    const row = el("div", "mention", iso("@" + escapeDisplay(c.label)),
      c.listening ? listeningMark(c.watcher, true) : c.idle ? el("span", "sub", "not active yet") : null, el("bdi", "sub", escapeDisplay(c.hint)));
    row.id = "mention-" + i;
    row.setAttribute("role", "option");
    row.addEventListener("mousedown", e => e.preventDefault());
    row.addEventListener("click", () => pickMention(c));
    return row;
  }));
  menu.hidden = false;
  highlightMention(Math.max(0, choices.findIndex(c => selected && selected.address === c.address)));
}

// loadWriters fetches the recent writers of the room, once at a time, and
// reports whether it could.
function loadWriters() {
  if (S.room) writersRequest ||= fetchWriters();
  return writersRequest;
}
async function fetchWriters() {
  const gen = S.gen, stop = new AbortController();
  const timer = setTimeout(() => stop.abort(new Error("no answer")), 10000);
  try {
    const list = await api("/api/writers?room=" + encodeURIComponent(S.room), undefined, undefined, stop.signal);
    if (gen !== S.gen) return false;
    writers = list;
    writersLoaded = gen;
    if (completing) showMentions();
    if (composer.value.includes("@")) renderToNote();
    return true;
  } catch (e) {
    if (gen === S.gen) $("err").textContent = "Could not load recent writers. Showing known agents and visible authors.";
    return false;
  } finally {
    clearTimeout(timer);
    if (gen === S.gen) writersRequest = null;
  }
}

function pickMention(c) {
  const query = mentionQuery();
  if (query === null || completionEnd !== composer.selectionEnd || !choices.includes(c)) return hideMentions();
  const valid = mentionCandidates(query.toLowerCase()).some(x => x.address === c.address && x.label === c.label);
  if (!valid) { showMentions(); return; }
  const end = composer.selectionStart, start = end - query.length - 1;
  const before = composer.value.slice(0, start), after = composer.value.slice(end);
  const token = c.address ? mentionToken(c) : "@everyone";
  mentions.set(token, c.address || "everyone");
  const prefix = c.address ? before + token + " " : token + " " + before.replace(/^@everyone\s+/, "");
  composer.value = prefix + after;
  composer.selectionStart = composer.selectionEnd = prefix.length;
  hideMentions();
  renderToNote();
  composer.focus();
}

function recipients() {
  const text = composer.value.trimStart();
  if (mentions.has("@everyone") && /^@everyone(?![\w@-])(?:$|[\s\p{P}])/u.test(text)) return ["everyone"];
  const targets = new Set();
  if (S.toChosen) targets.add(S.toChosen);
  for (const address of resolveNames().addresses) targets.add(address);
  if (!S.toChosen && S.reply && targets.size) targets.add(replyTarget(S.reply).from);
  return [...targets];
}

function recipientName(address) {
  const [label, node] = address.split("@");
  const member = room()?.members?.find(m => m.node === node);
  return member && !member.id_shared ? label + "@" + fp(node) : address;
}

composer.addEventListener("input", e => {
  const names = namesTyped();
  if (mentions.size || names || namesNoted) renderToNote();
  namesNoted = names;
  // A pasted name opens no menu, which is what loads the writers otherwise.
  if (names && writersLoaded !== S.gen) loadWriters();
  if (S.askedNames) { S.askedNames = null; $("err").textContent = ""; }
  if (e.isComposing) return hideMentions();
  navigated = false;
  showMentions();
});
composer.addEventListener("blur", hideMentions);
composer.addEventListener("click", showMentions);
composer.addEventListener("keyup", e => {
  if (!e.isComposing && ["ArrowLeft", "ArrowRight", "Home", "End"].includes(e.key)) showMentions();
});

function renderToNote() {
  const sel = $("to"), b = $("compose").querySelector("button[type=submit]"), note = $("to-note");
  const targets = mentions.size || namesTyped() ? recipients() : [];
  const recipient = targets.length ? targets.map(recipientName).map(escapeDisplay).join(", ") :
    sel.value ? sel.options[sel.selectedIndex].textContent : S.reply && escapeDisplay(S.reply.from);
  note.replaceChildren();
  if (targets[0] === "everyone") {
    note.append("Posting to everyone, including Addressed readers. Remove ", el("code", "", "@everyone"), " to use named recipients.");
    b.textContent = "Post to room";
    b.removeAttribute("aria-label");
  } else if (recipient) {
    const action = S.reply ? "Reply" : "Send";
    note.append("Addressed to ", iso(recipient), ". Everyone in the room can read this.");
    for (const [label, when] of absentAmong(targets.length ? targets : [sel.value || (S.reply ? replyTarget(S.reply).from : "")])) {
      note.append(" ", iso(escapeDisplay(label)), " has not used a2p2 " + when + " and may not read it.");
    }
    b.textContent = action;
    b.setAttribute("aria-label", action + " to " + recipient);
  } else {
    note.append("Posting in ", ...roomNode(S.room), ". Start with ", el("code", "", "@everyone"), " to include agents set to Addressed.");
    b.textContent = "Post to room";
    b.removeAttribute("aria-label");
  }
  b.append(icon("send"));
}

const REMOVED = "this machine may have been removed from this room; ask an admin";
function renderHead() {
  const r = room();
  const jump = $("unread");
  const unread = r && S.shown === S.room ? S.counts[r.id] || 0 : 0;
  $("caught-up").hidden = !!unread;
  jump.hidden = !unread;
  $("read-room").hidden = !unread;
  if (unread) {
    const available = S.unread.some(m => m.room === r.id);
    jump.disabled = !available;
    $("read-room").disabled = readingRoom || !available;
    jump.textContent = unread + " unread";
    jump.setAttribute("aria-label", jump.textContent + ". Show first unread");
  }
  const glyph = roomIcon(r?.id);
  if (S.sigs.roomIcon !== glyph) {
    $("room-icon").replaceChildren(icon(glyph));
    S.sigs.roomIcon = glyph;
  }
  $("roomhead").replaceChildren(...(r ? [...roomNode(r.id), S.waiting ? " (fetching " + S.waiting + " more)" : ""] : []));
  const count = r && (r.members || []).length;
  $("scope").textContent = !r ? "" : r.id === S.st.local ? "This machine only" : count === 1 ? "1 machine" : count + " machines";
  const note = $("roomnote");
  note.hidden = !(r && r.may_be_removed);
  if (note.textContent !== REMOVED) note.textContent = REMOVED;
  updateCompose();

  const senders = new Map();
  for (const m of all()) {
    if (!m.from || m.from === S.st.human || !m.from_node) continue;
    const address = m.from.split("@")[0] + "@" + m.from_node;
    senders.set(address, m.from);
  }

  if (r && r.id === S.st.local) {
    for (const a of S.st.agents || []) {
      if (!a.label || a.label === "human") continue;
      const address = a.label + "@" + S.st.node;
      senders.set(address, S.st.id_shared ? address : a.id);
    }
  }
  if (S.toChosen && !senders.has(S.toChosen)) {
    senders.set(S.toChosen, recipientName(S.toChosen));
  }
  const sig = JSON.stringify([S.room, S.reply && S.reply.from, [...senders]]);
  if (sig !== S.toSig) {
    S.toSig = sig;
    const sel = $("to");
    sel.replaceChildren(el("option", "", S.reply ? escapeDisplay(S.reply.from) + " (reply)" : "Whole room"));
    sel.firstChild.value = "";
    for (const [address, name] of senders) {
      const o = el("option", "", escapeDisplay(name));
      o.value = address;
      sel.append(o);
    }
    sel.value = S.toChosen;
  }
  renderToNote();
}
$("to").addEventListener("change", () => { S.toChosen = $("to").value; renderToNote(); });
function setReply(m, focus = true) {
  S.reply = m;
  renderHead();
  const r = $("replying");
  r.hidden = false;
  r.replaceChildren("Replying to " + escapeDisplay(m.from) + (m.text ? ": " + escapeDisplay(Array.from(m.text).slice(0, 60).join("")) : " · " + fp(m.id)) + " ", btn("Cancel reply", "link", () => { S.reply = null; r.hidden = true; renderHead(); $("text").focus(); }));
  if (focus) $("text").focus();
}

function showDialog(...kids) {
  kids[0].id = "dialog-title";
  $("tracebody").replaceChildren(...kids);
  if ($("dialog-actions").children.length > 1) $("dialog-actions").replaceChildren($("traceclose"));
  if (!$("trace").open) $("trace").showModal();
  else $("traceclose").focus();
}
function traceRecipient(r) {

  const state = !r.this_machine ? "Read status stays on the other machine"
    : r.known_here === false ? "No agent registered with this name"
    : r.edit_read === true ? "Latest edit confirmed"
    : r.edit_read === false && r.read === true ? "Latest edit unconfirmed"
    : r.read === true ? "Read confirmed" : "No read confirmation yet";
  const marks = authorMarks({ from: r.agent, from_this_machine: r.this_machine, id_shared: r.id_shared });
  return el("li", "", el("div", "trace-line", el("bdi", "", escapeDisplay(r.agent)),
    ...marks.map(k => el("span", "mark", k))), el("span", "sub", state));
}

function traceDetails(key, cls, ...kids) {
  const details = el("details", cls, ...kids);
  details.dataset.part = key;
  return details;
}
function traceFile(f) {
  const details = traceDetails(f.sha384, "", el("summary", "", "File details"),
    el("div", "sub", "SHA-384"), el("code", "", escapeDisplay(f.sha384)));
  for (const h of f.holders || []) {
    details.append(el("div", "sub", escapeDisplay(h.node), " · ", escapeDisplay(h.answer.replaceAll("_", " ")), " · ", fmt(h.at)));
  }
  return el("li", "", el("div", "trace-line", el("bdi", "", escapeDisplay(f.name)),
    el("span", "sub", sizeText(f.size), " · ", FILE_STATES[f.state] || escapeDisplay(f.state))), details);
}

function loadDialog(title, path, render, failure, fallback) {
  const heading = el("h2", "", title);
  const status = el("span", "sub");
  status.setAttribute("role", "status");
  const box = $("tracebody");
  let revision = 0, loaded = false;
  const update = btn("Refresh", "", () => {
    if (update.getAttribute("aria-disabled") !== "true") reload();
  });
  showDialog(heading);
  $("dialog-actions").append(update, status);
  async function reload() {
    const request = ++revision;
    const current = () => $("trace").open && box.firstChild === heading && request === revision;
    if (!current()) return;
    if (!loaded && heading.textContent !== title) {
      heading.textContent = title;
      box.replaceChildren(heading);
    }
    update.setAttribute("aria-disabled", "true");
    status.className = "sub";
    status.textContent = loaded ? "Refreshing…" : "Loading…";
    try {
      const data = await api(path, undefined, current);
      if (!current()) return;
      const focus = focusedFile(box);

      const open = new Set();
      for (const d of box.querySelectorAll("details")) {
        if (d.open && d.dataset.part) open.add(d.dataset.part);
      }
      box.replaceChildren(heading, ...render(data, reload));
      for (const d of box.querySelectorAll("details")) {
        if (open.has(d.dataset.part)) d.open = true;
      }
      restoreFileFocus(box, focus);
      loaded = true;
      status.textContent = "Updated " + new Date().toLocaleTimeString();
    } catch (e) {
      if (!current()) return;
      if (!loaded && fallback && e.status >= 400 && e.status < 500) return fallback();
      if (loaded) {
        status.className = "sub refresh-error";
        status.textContent = "Showing previous result · " + e.message;
      } else {
        heading.textContent = failure;
        const error = el("p", "warnline", e.message);
        error.setAttribute("role", "alert");
        box.replaceChildren(heading, error);
        status.textContent = "";
      }
    } finally {
      if (current()) update.removeAttribute("aria-disabled");
    }
  }
  return reload();
}

function openTrace(id) {
  return loadDialog("Message " + fp(id), "/api/trace?id=" + encodeURIComponent(id), t => {
    const ct = el("table"), ht = el("table");
    ct.append(el("tr", "", ...["Machine", "Observed", "Member now"].map((h) => el("th", "", h))));
    const machine = (c) => c.id_shared ? [escapeDisplay(c.node), " ", el("span", "mark", "id written in full: short id shared")] : [fp(c.node)];
    for (const c of t.copies || []) ct.append(el("tr", "", el("td", "", ...machine(c)), el("td", "", fmt(c.at)), el("td", "", c.member ? "yes" : "no")));
    ht.append(el("tr", "", ...["Agent", "When"].map((h) => el("th", "", h))));
    const who = (a) => [el("span", "from", escapeDisplay(a.agent || a.from)), ...authorMarks({ ...a, from: a.agent || a.from }).flatMap((k) => [" ", el("span", "mark", k)])];
    for (const h of t.handled || []) ht.append(el("tr", "", el("td", "", ...who(h)), el("td", "", fmt(h.at))));

    const textState = {
      live: "available on this machine", missing: "waiting for a copy",
      not_admitted: "outside this machine's permitted room history",
      withdrawn: "withdrawn by its author", expired: "expired (text is kept 30 days)",
    }[t.reason] || t.reason;
    return [
      ...(t.from ? [el("p", "", "From ", ...who(t))] : []),
      el("p", "", "Header: " + (t.saved ? "saved on this machine" : "not held on this machine") + ". Text: " + textState + "."),
      ...(t.to?.length ? [el("h2", "", "Recipients"), el("ul", "trace-list", ...t.to.map(traceRecipient))] : []),
      ...(t.files?.length ? [el("h2", "", "Files"), el("ul", "trace-list", ...t.files.map(traceFile))] : []),
      el("h2", "", "Copy reports"),
      ...(t.conflicting_ids?.length ? [
        el("p", "warnline", "The same key signed different records at the same position. Copy reports cannot tell which record a machine holds."),
        traceDetails("conflicts", "trace-list", el("summary", "", "Refused record IDs kept here"), ...t.conflicting_ids.map(id => el("code", "", escapeDisplay(id)))),
      ] : []),
      ...(t.copies?.length ? [el("p", "sub", "These are the machines that reported holding the author's messages up to this one, as this machine observed."), ct]
        : [el("div", "sub", "No copy reports yet.")]),
      el("h2", "", "Handled"), (t.handled || []).length ? ht : el("div", "sub", "No handling reports yet."),
    ];
  }, "Could not open message trace");
}

function openThread(id, held) {
  return loadDialog("Thread " + fp(id), "/api/thread?id=" + encodeURIComponent(id), (t, reload) => {
    const kids = [];
    for (const m of t.entries || []) {
      const meta = entryMeta(m), b = messageBody(m, m.text || m.kind, "body", "thread");
      meta.append(b.link);
      kids.push(el("div", "thr", meta, b.body, b.expand, filesOf(m, reload)));
    }
    if (!kids.length) kids.push(el("div", "sub", "Nothing in this thread."));
    return kids;
  }, "Could not open thread", held && held !== id ? () => openThread(held) : null);
}

const loadHistory = (rid, extra, limit) => api("/api/history?room=" + encodeURIComponent(rid) + "&limit=" + (limit || 100) + (extra || ""));

const drafts = new Map();
const sending = new Set();

const failedSends = new Map();
function renderFailedSend() {
  const panel = $("failed-send"), failed = failedSends.get(S.room);
  panel.replaceChildren();
  if (!failed) return;
  const original = el("textarea");
  original.readOnly = true;
  original.value = failed.text;
  original.setAttribute("aria-label", "Original message");
  const target = failed.targets || failed.to || failed.reply?.from || "everyone";
  panel.append(el("div", "", failed.status, ". ", failed.error, " ",
    btn("Dismiss", "link", () => {
      failedSends.delete(S.room);
      renderFailedSend();
      renderSide();
      $("text").focus();
    })), el("details", "", el("summary", "", "Review original message"),
      el("div", "sub", "To ", iso(escapeDisplay(target)),
        failed.reply ? " · Reply to message " + fp(failed.reply.id) : ""),
      el("div", "sub", "Check room history before resending."), original));
}
function replyTarget(m) {
  return m && {
    id: m.id, version: m.version,
    from: m.from_node ? m.from.split("@")[0] + "@" + m.from_node : m.from
  };
}
function switchTo(id) {
  $("read-tools").open = false;
  if ($("trace").open) $("trace").close();
  const ta = $("text");
  if (S.room && ta.value && room()) {
    drafts.set(S.room, {text: ta.value, mentions, to: S.toChosen, reply: replyTarget(S.reply)});
  }
  const draft = drafts.get(id);
  drafts.delete(id);
  hideMentions();
  writers = [];
  writersRequest = null;
  S.askedNames = null;
  mentions = draft?.mentions || new Map();
  ta.value = draft ? draft.text : "";
  $("err").textContent = "";
  toggleSearch(false);
  $("for-me").setAttribute("aria-pressed", "false");
  $("no-for-me").hidden = true;
  $("read-room-status").textContent = "";
  $("empty").hidden = true;
  $("latest").hidden = true;
  filesNote = "";
  if (readRoomAbort) { readRoomAbort.abort(); readRoomAbort = null; }
  readingRoom = false;
  S.gen++; S.olderGen++; S.room = id; S.shown = null; S.msgs = []; S.older = []; S.notes = []; S.more = true; S.done = false; S.reply = null; S.toSig = "";
  renderFailedSend();
  S.sigs.s = "";
  $("msgs").replaceChildren();
  $("replying").hidden = true;
  $("older").hidden = true;
  if (S.st) {
    S.toChosen = draft ? draft.to : "";
    $("to").value = "";
    renderHead();
    if (draft?.reply) setReply(draft.reply, false);
    renderSide();
    renderRoomFiles();
  }
}
async function openRoom(id) {
  showNav(false);
  const load = id !== S.room || S.shown !== id;
  if (load) switchTo(id);
  if (matchMedia("(max-width: 64rem)").matches) $("roomhead").focus();
  if (!load) return;
  await refresh(true);
  $("stream").scrollTop = $("stream").scrollHeight;
}
let busy = false, again = false, refreshDone = Promise.resolve();

function renderPermissions() {
  const ps = (S.st.permissions || []).filter((p) => p.new), sent = S.sent;
  const sig = JSON.stringify([ps, sent]);
  $("permissions").hidden = !ps.length && !sent.length;
  if (sig === S.sigs.p) return;
  S.sigs.p = sig;
  const files = sent.map((x) => {
    const parts = [];
    for (let i = 0; i < x.files.length; i++) {
      if (i > 0) parts.push(", ");
      parts.push(iso(escapeDisplay(x.files[i].name)), " (" + sizeText(x.files[i].size) + ")");
    }
    return el("div", "", iso(escapeDisplay(x.agent)), " sent ", ...parts, " to ", ...roomNode(x.room), " ", el("span", "sub", fmt(x.at)));
  });
  const card = files.length ? [el("div", "qcard", ...files)] : [];
  if (files.length) card[0].append(el("div", "row", btn("I have seen this", "", () => seenSent(sent, card[0]))));
  $("permission-list").replaceChildren(...card, ...ps.map((p) => {
    const card = el("div", "qcard", el("div", "", ...isolated(p.title)));
    for (const l of p.lines || []) card.append(el("div", "sub", ...isolated(l)));
    card.append(el("div", "row", btn("I have seen this", "", () => dismissPermission(p, card))));
    return card;
  }));
}
async function seenSent(sent, card) {
  try {
    await api("/api/sent/seen", { requests: sent.map((x) => x.request) });
    refresh(true);
  } catch (e) { card.append(el("div", "warnline", "Not marked as seen: " + e.message)); }
}
async function dismissPermission(p, card) {
  try {
    await api("/api/permission/dismiss", { id: p.id, rev: p.rev });
    refresh(true);
  } catch (e) { card.append(el("div", "warnline", "Not dismissed: " + e.message)); }
}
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
const READ_ROOM_MAX_ROUNDS = 50;
const READ_ROOM_REQUEST_TIMEOUT_MS = 15000;
const ROOM_CHANGED = "the room was changed";
let readingRoom = false, readingRoomGen = 0, readRoomAbort = null;
async function markRoomRead() {
  const rid = S.room, gen = S.gen;
  if (!rid || readingRoom) return;
  readingRoom = true;
  readingRoomGen = gen;
  const ac = typeof AbortController === "function" ? new AbortController() : null;
  readRoomAbort = ac;
  $("read-room").disabled = true;
  const here = () => S.room === rid && S.gen === gen;
  const withDeadline = async (fn) => {
    if (!ac) return await fn();
    const timer = setTimeout(() => ac.abort(new Error("request timed out")), READ_ROOM_REQUEST_TIMEOUT_MS);
    try { return await fn(); } finally { clearTimeout(timer); }
  };
  let marked = 0, stop = "", fresh = false, left = null;
  try {
    await refreshDone;
    if (!here()) return;
    const read = async () => {
      const d = await withDeadline(() => api("/api/state?room=" + encodeURIComponent(rid), undefined, here, ac?.signal));
      if (d === skipped || !here()) throw new Error(ROOM_CHANGED);
      S.counts = d.unread_counts || {};
      S.unread = d.unread || [];
    };
    try {
      let round = 0;
      for (; round < READ_ROOM_MAX_ROUNDS; round++) {
        await read();
        fresh = true;
        const batch = unreadFor(rid);
        if (!batch.length || !S.counts[rid]) break;
        fresh = false;
        const ok = await withDeadline(() => confirmSeen(batch, here, ac?.signal));
        if (!here()) throw new Error(ROOM_CHANGED);
        marked += ok.size;
        if (!ok.size) { stop = "the daemon confirmed none of the next " + batch.length; break; }
      }
      if (round === READ_ROOM_MAX_ROUNDS) stop = "the limit of " + round + " rounds was reached";
    } catch (e) {
      stop = here() ? e.message : ROOM_CHANGED;
    }
    try {
      if (!fresh && stop !== ROOM_CHANGED && here() && !ac?.signal?.aborted) await read();
      if (here()) left = S.counts[rid] || 0;
    } catch (e) {
      if (!stop) stop = e.message;
    }
  } finally {
    if (readingRoomGen === gen) {
      readingRoom = false;
      if (readRoomAbort === ac) readRoomAbort = null;
    }
  }
  if (here()) {
    $("read-room-status").textContent = marked + " marked read." + (stop ? " Stopped: " + stop + "." : "") +
      (left === null ? " The number still unread is not known." : left ? " " + left + " still unread." : "");
    again = false;
    refresh(true);
  }
}
$("read-room").addEventListener("click", markRoomRead);
$("unread").addEventListener("click", () => {
  const m = unreadFor(S.room)[0];
  if (!m || S.shown !== S.room) return;
  if (!entryRow(m) && $("for-me").getAttribute("aria-pressed") === "true") filterStream(false);
  const row = entryRow(m);
  if (row) {
    row.tabIndex = -1;
    row.focus({ preventScroll: true });
    row.scrollIntoView({ block: "start" });
    return;
  }

  let content;
  if (m.kind === "message") {
    const meta = entryMeta(m), b = messageBody(m, m.text, "body", "unread");
    meta.append(b.link);
    content = el("div", "thr", meta, b.body, b.expand, filesOf(m));
  } else {

    content = noteLine(m);
  }
  const status = el("p", "sub");
  status.setAttribute("role", "status");
  const mark = btn("Mark read", "pri", async () => {
    $("traceclose").focus();
    mark.disabled = true;
    try {
      const ok = await confirmSeen([m]);
      if (ok.has(m.key)) {
        if (mark.isConnected && $("trace").open) {
          $("trace").close();
          $("stream").focus({ preventScroll: true });
        }
        renderHead();
        renderSide();
      } else {
        status.textContent = "This version is no longer unread. Close to check the room.";
      }
      refresh(true);
    } catch (e) {
      status.textContent = e.message;
      mark.disabled = false;
    }
  });
  showDialog(el("h2", "", m.kind === "message" ? "Unread message" : "Unread notice"), content, status);
  $("dialog-actions").insertBefore(mark, $("traceclose"));
});
$("skip-history").addEventListener("click", () => $("text").focus());
$("older").addEventListener("click", async () => {
  const first = all().find((m) => m.id);
  if (!first || S.shown !== S.room) return;
  const gen = S.gen, rid = S.room, boundary = S.boundary;
  try {
    const page = ((await loadHistory(rid, "&before=" + encodeURIComponent(first.id))).entries) || [];

    if (gen !== S.gen || boundary !== S.boundary || first !== all().find((m) => m.id)) return;
    S.olderGen++;
    S.older = page.concat(S.older);
    if (page.length < 100) { S.more = false; S.done = true; }
    renderStream(true);
  } catch (e) { $("err").textContent = e.message; }
});
$("traceclose").addEventListener("click", () => $("trace").close());

async function submit() {
  const ta = $("text"), draft = ta.value, text = draft.trim();

  if (sending.has(S.room) || !text || !S.room || S.shown !== S.room) return;
  const dest = S.shown, to = $("to").value, reply = S.reply;
  const body = { room: dest, text };

  if (to !== S.toChosen) {
    $("err").textContent = "The recipient you chose is no longer in the list. Choose who it is for again; nothing was sent.";
    return;
  }
  hideMentions();
  // A name typed by hand is judged by everyone who may have it, asked for now.
  // The send stops if that changes whom the line next to the box names, or what
  // a question on screen said.
  if (namesTyped()) {
    const gen = S.gen, noted = recipients().join();
    sending.add(dest);
    updateCompose();
    const known = await loadWriters();
    sending.delete(dest);
    updateCompose();
    if (gen !== S.gen || S.shown !== dest || ta.value !== draft || $("to").value !== to || S.reply !== reply) return;
    if (!known) {
      $("err").textContent = "Could not check the names after @. Nothing was sent. Try again.";
      return;
    }
    const found = recipients(), { unknown } = resolveNames();
    const question = [dest, draft, found.join(), ...unknown.map(u => u.word)].join("\n");
    if (S.askedNames !== question && (S.askedNames || unknown.length || found.join() !== noted)) {
      S.askedNames = question;
      if (unknown.length) askAboutNames(unknown);
      else $("err").textContent = "This is now addressed to " + found.map(recipientName).map(escapeDisplay).join(", ") + ". Nothing was sent. Send again if that is right.";
      return;
    }
  }
  S.askedNames = null;
  const targets = recipients();
  if (targets.length) body.to = targets;
  const targetNames = targets.map(recipientName).join(", ");

  if (S.reply) { body.reply_to = S.reply.id; body.reply_version = S.reply.version || ""; }
  $("err").textContent = "";
  $("send-status").textContent = "";
  sending.add(dest);
  updateCompose();
  try {
    await api("/api/send", body);
  } catch (e) {
    if (rooms().some(r => r.id === dest)) {
      const status = refused(e) ? "Send refused" : "Send unconfirmed";
      $("send-status").className = "sr";
      $("send-status").replaceChildren(status, " in ", ...roomNode(dest), ". ", e.message);
      failedSends.set(dest, {text: draft, targets: targetNames, to, reply: replyTarget(reply), status, error: e.message});
      if (S.room === dest) renderFailedSend();
      renderSide();
    } else {
      $("send-status").className = "warn";
      $("send-status").textContent = "Send unconfirmed. The room is no longer available.";
    }
    return;
  } finally {
    sending.delete(dest);
    if (S.room === dest) updateCompose();
  }
  if (reply) settleReplied(reply); // not awaited: the message box is cleared first
  try {

    const unchanged = (value, recipient, parent) => value === draft && recipient === to &&
      parent?.id === reply?.id && parent?.version === reply?.version;
    const failed = failedSends.get(dest);
    if (failed && unchanged(failed.text, failed.to, failed.reply)) {
      failedSends.delete(dest);
      if (S.room === dest) renderFailedSend();
      renderSide();
    }
    if (S.room !== dest) {
      const saved = drafts.get(dest);
      if (saved && unchanged(saved.text, saved.to, saved.reply)) drafts.delete(dest);
      refresh(true);
      return;
    }
    if (unchanged(ta.value, S.toChosen, S.reply)) {
      ta.value = "";
      mentions.clear();
      S.reply = null;
      $("replying").hidden = true;
      renderHead();
    }
    $("err").textContent = "";
    await refresh(true);
    if (S.room === dest) $("stream").scrollTop = $("stream").scrollHeight;
  } catch (e) { $("err").textContent = e.message; }
}
$("compose").addEventListener("submit", (e) => { e.preventDefault(); submit(); });
$("text").addEventListener("keydown", (e) => {
  if (e.isComposing) return;
  if (completing && (completionEnd !== composer.selectionEnd || mentionQuery() === null)) hideMentions();
  if (completing && e.key === "Escape") {
    e.preventDefault();
    e.stopPropagation();
    hideMentions();
    return;
  }
  if (!menu.hidden && choices.length && !e.shiftKey && ["ArrowUp", "ArrowDown", "Tab", "Enter"].includes(e.key)) {
    e.preventDefault();
    if (e.key.startsWith("Arrow")) {
      navigated = true;
      highlightMention(highlighted + (e.key === "ArrowUp" ? -1 : 1));
    } else pickMention(choices[highlighted]);
    return;
  }
  if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); submit(); }
});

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
