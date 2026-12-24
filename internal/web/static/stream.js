"use strict";
// The conversation: the messages of the open room and loading older ones.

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

const loadHistory = (rid, extra, limit) => api("/api/history?room=" + encodeURIComponent(rid) + "&limit=" + (limit || 100) + (extra || ""));

function trackScroll() {
  const sc = $("stream");
  $("latest").hidden = sc.scrollHeight - sc.scrollTop - sc.clientHeight < 100;
}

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
