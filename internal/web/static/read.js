"use strict";
// What counts as read: entries seen on the screen, the unread list, and marking
// a whole room read.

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

const READ_ROOM_MAX_ROUNDS = 50;
const READ_ROOM_REQUEST_TIMEOUT_MS = 15000;
const ROOM_CHANGED = "the room was changed";
let readingRoom = false, readingRoomGen = 0, readRoomAbort = null;
async function markRoomRead() {
  const rid = S.room, gen = S.gen;
  if (!rid || readingRoom) return;
  readingRoom = true;
  readingRoomGen = gen;
  const ac = new AbortController();
  readRoomAbort = ac;
  $("read-room").disabled = true;
  $("unread").disabled = true;
  const here = () => S.room === rid && S.gen === gen;
  const withDeadline = async (fn) => {
    const timer = setTimeout(() => ac.abort(new Error("request timed out")), READ_ROOM_REQUEST_TIMEOUT_MS);
    try { return await fn(); } finally { clearTimeout(timer); }
  };
  let marked = 0, stop = "", fresh = false, left = null;
  try {
    await refreshDone;
    if (!here()) return;
    const read = async () => {
      const d = await withDeadline(() => api("/api/state?room=" + encodeURIComponent(rid), undefined, here, ac.signal));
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
        const ok = await withDeadline(() => confirmSeen(batch, here, ac.signal));
        if (!here()) throw new Error(ROOM_CHANGED);
        marked += ok.size;
        if (!ok.size) { stop = "the daemon confirmed none of the next " + batch.length; break; }
      }
      if (round === READ_ROOM_MAX_ROUNDS) stop = "the limit of " + round + " rounds was reached";
    } catch (e) {
      stop = here() ? e.message : ROOM_CHANGED;
    }
    try {
      if (!fresh && stop !== ROOM_CHANGED && here() && !ac.signal.aborted) await read();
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
    $("read-room-status").classList.toggle("warn", !!stop || left === null);
    $("read-room-status").textContent = marked + " marked read." + (stop ? " Stopped: " + stop + "." : "") +
      (left === null ? " The number still unread is not known." : left ? " " + left + " still unread." : "");
    again = false;
    refresh(true);
  }
}
$("read-room").addEventListener("click", markRoomRead);
function unreadCard(m) {
  if (m.kind !== "message") return el("div", "thr", noteLine(m));
  const meta = entryMeta(m), b = messageBody(m, m.text, "body", "unread");
  meta.append(b.link);
  return el("div", "thr", meta, b.body, b.expand, filesOf(m));
}

$("unread").addEventListener("click", () => {
  const room = S.room, gen = S.gen, batch = unreadFor(room);
  if (readingRoom || !batch.length || S.shown !== room) return;
  const row = batch.length === 1 && entryRow(batch[0]);
  if (row) {
    row.tabIndex = -1;
    row.focus({ preventScroll: true });
    row.scrollIntoView({ block: "start" });
    return;
  }

  const list = el("div", "unread-list", ...batch.map(unreadCard));
  list.tabIndex = 0;
  const status = el("p", "sub");
  status.setAttribute("role", "status");
  const count = S.counts[room] || batch.length;
  status.textContent = batch.length < count ? "Showing the oldest " + batch.length + " of " + count + ". Mark these read to see more." : "";
  const shown = showDialog(count + " unread", status, list);
  const here = () => dialogNo === shown && $("trace").open && S.room === room && S.gen === gen;
  const mark = btn("Mark " + batch.length + " read", "pri", async () => {
    if (!here() || mark.disabled) return;
    $("traceclose").focus();
    mark.disabled = true;
    try {
      const ok = await confirmSeen(batch, here);
      if (here()) {
        if (ok.size === batch.length) {
          $("trace").close();
          $("stream").focus({ preventScroll: true });
        } else {
          status.classList.add("warnline");
          status.textContent = ok.size + " marked read. Some entries changed. Close to check the room.";
        }
        renderHead();
        renderSide();
      }
      refresh(true);
    } catch (e) {
      status.classList.add("warnline");
      status.textContent = e.message;
      mark.disabled = false;
    }
  });
  $("dialog-actions").insertBefore(mark, $("traceclose"));
});
