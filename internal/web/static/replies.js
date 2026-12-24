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
  S.fyDrawn = new Map();

  for (const m of rs.slice().reverse()) {
    S.fyDrawn.set(m.key, m);
    const row = el("div", "frow");
    row.dataset.key = m.key;
    row.append(el("div", "sub", ...sentBy(m)),
      el("div", "row", el("span", "ftext", escapeDisplay(m.text || "")),
        btn("Show", "link", () => showMessage(m)),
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
    S.outcome = "Could not clear " + questionName(m) + ": " + e.message + retryNote(m);
    S.sigs.n = "";
    refresh(true);
  } finally {
    answering.delete(m.key);
  }
}

$("foryou-clear").addEventListener("click", async () => {
  if ($("foryou-clear").disabled) return;
  $("foryou-clear").disabled = true;
  const drawn = Array.from($("foryou-rows").children, (row) => ({ m: S.fyDrawn.get(row.dataset.key) }));
  try { await settle(drawn, "cleared", replyOnScreen); } finally { $("foryou-clear").disabled = false; }
});
