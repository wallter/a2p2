"use strict";
// For you: replies to the person that ask nothing.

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
