"use strict";
// The list of rooms: their names, the hidden ones, changing the room and its header.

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
  if (S.st && node === S.st.node) return there("this machine");
  const r = rooms().find((r) => r.id === roomId);
  const m = ((r && r.members) || []).find((m) => m.node === node);
  return m && m.name ? escapeDisplay(m.name) + " " + fp(node) : "machine " + fp(node);
}

const unreadFor = (id) => S.unread.filter((m) => m.room === id);
const all = () => S.older.concat(S.msgs);

const hiddenRooms = new Set();
const archiveKey = ofComputer("a2p2.hiddenRooms");
try { for (const id of JSON.parse(recall(archiveKey)) || []) hiddenRooms.add(id); } catch {}

const saveHiddenRooms = () => remember(archiveKey, JSON.stringify([...hiddenRooms]));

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
  // Rooms that need the person come first, then the newest message.
  const choices = rooms().slice().sort((a, b) => !!attention[b.id] - !!attention[a.id] ||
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
      b.title = roomLabel(id);
      if (id === restored && !hidden) restoredBtn = b;
      if (id === S.room) b.setAttribute("aria-current", "true");
      const about = removed ? REMOVED : count > 1 ? plural(count, "machine") : "";
      b.append(icon(roomIcon(id)), el("span", "l", iso(label[0]), label[1], about ? el("span", "sub" + (removed ? " warn" : ""), about) : null));
      if (failedSends.has(id)) b.append(el("span", "draft-tag warn", "Check send"));
      else if (drafts.has(id)) b.append(el("span", "draft-tag", "Draft"));
      if (unread) {
        const badge = el("span", "badge", unread);
        badge.setAttribute("aria-label", unread + " needing your attention");
        b.append(badge);
      }
      const row = el("li", id === S.room ? "sel" : "", b);
      (hidden ? archived : ul).append(row);
      if (id === focused && (!hidden || archive.open)) b.focus({ preventScroll: true });
      if (unread || failedSends.has(id)) continue;
      // Not a stop of the Tab key: the right arrow reaches it from the room.
      const toggle = btn(icon(hidden ? "showRoom" : "hideRoom"), "icon room-visibility", () => {
        if (hidden) hiddenRooms.delete(id);
        else hiddenRooms.add(id);
        saveHiddenRooms();
        renderSide();
        if (!hidden) $("archive-title").focus();
      }, hidden ? "Show this room in the list." : "Hide this room in this browser. Agents still get the mail.");
      toggle.setAttribute("aria-label", (hidden ? "Show " : "Hide ") + roomLabel(id));
      toggle.dataset.room = id;
      toggle.tabIndex = -1;
      toggle.setAttribute("aria-keyshortcuts", "ArrowRight");
      row.append(toggle);
      row.addEventListener("keydown", e => {
        if (e.key === "ArrowRight") toggle.focus();
        if (e.key === "ArrowLeft") b.focus();
      });
      if (id === focused && focus.className === toggle.className) toggle.focus({ preventScroll: true });
    }
    filterRooms();
    if (archiveFocused && archive.hidden && restoredBtn) restoredBtn.focus({ preventScroll: true });
  }
  renderDirectory();
  renderDetails();
}

// The box over a long list keeps the rooms whose name holds its text.
function filterRooms() {
  const box = $("room-filter"), query = box.value.trim().toLowerCase();
  box.hidden = !query && rooms().length <= 8;
  for (const row of [...$("rooms").children, ...$("hidden-rooms").children]) {
    row.hidden = !row.querySelector("bdi").textContent.toLowerCase().includes(query);
  }
}
$("room-filter").addEventListener("input", filterRooms);
$("room-filter").addEventListener("keydown", e => {
  const first = Array.from($("rooms").children).find(row => !row.hidden);
  if (e.isComposing || !e.target.value || !(e.key === "Escape" || (e.key === "Enter" && first))) return;
  e.preventDefault();
  e.stopPropagation();
  $("room-filter").value = "";
  filterRooms();
  if (e.key === "Enter") openRoom(first.firstChild.dataset.room);
});

const REMOVED = there("this machine may have been removed from this room; ask an admin");
function renderHead() {
  const r = room();
  const jump = $("unread");
  const unread = r && S.shown === S.room ? S.counts[r.id] || 0 : 0;
  jump.hidden = !unread;
  $("read-room").hidden = !unread;
  if (unread) {
    const available = S.unread.some(m => m.room === r.id);
    jump.disabled = readingRoom || !available;
    $("read-room").disabled = readingRoom || !available;
    jump.textContent = unread + " unread";
    jump.setAttribute("aria-label", jump.textContent + ". Review unread messages");
  }
  const glyph = roomIcon(r?.id);
  if (S.sigs.roomIcon !== glyph) {
    $("room-icon").replaceChildren(icon(glyph));
    S.sigs.roomIcon = glyph;
  }
  $("roomhead").replaceChildren(...(r ? [...roomNode(r.id), S.waiting ? " (fetching " + S.waiting + " more)" : ""] : []));
  const count = r && (r.members || []).length;
  $("scope").textContent = !r ? "" : r.id === S.st.local ? there("This machine only") : plural(count, "machine");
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

const lastRoomKey = ofComputer("a2p2.room");
function switchTo(id) {
  if (id) remember(lastRoomKey, id);
  if ($("trace").open) $("trace").close();
  const ta = $("text");
  if (S.room && ta.value && room()) {
    drafts.set(S.room, draftHere());
  }
  const draft = drafts.get(id);
  drafts.delete(id);
  hideMentions();
  writers = [];
  writersRequest = null;
  S.askedNames = null;
  mentions = draft?.mentions || new Map();
  ta.value = draft ? draft.text : "";
  $("err").textContent = $("send-notes").textContent = "";
  toggleSearch(false);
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
  showSessions(false);
  const load = id !== S.room || S.shown !== id;
  if (load) switchTo(id);
  if (matchMedia("(max-width: 64rem)").matches) $("roomhead").focus();
  if (!load) return;
  await refresh(true);
  $("stream").scrollTop = $("stream").scrollHeight;
}
