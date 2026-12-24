"use strict";
// Needs you: the title of the tab, the alerts, and the questions with their answers.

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
  $("questions-title").textContent = "Questions (" + qs.length + ")";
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
      prev.firstChild.replaceChildren(...askedBy(m));
      continue;
    }
    const input = el("textarea");
    input.rows = 1;
    input.placeholder = "Write a reply";
    input.value = keptAnswers.get(m.key) || "";
    keptAnswers.delete(m.key);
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
    row.append(btn("Open thread", "link", () => { openRoom(m.room); openThread(m.thread || m.id, m.id); }));
    const md = messageBody(m, m.text || "", "txt", "card");
    row.append(md.link);
    const card = el("div", "qcard ask", el("div", "sub", ...askedBy(m)), m.choices?.length ? el("div", "sub", ASK_NOTE) : null,
      md.body, md.expand, row, error);
    card.tabIndex = -1;
    card.md = md;
    card.dataset.key = m.key;
    card.dataset.version = m.version;
    if (prev) prev.replaceWith(card); else box.append(card);
  }
  // The card that held the focus is gone: go on with the one that takes its place.
  let lost = -1;
  for (const obsolete of existing.values()) {
    if (obsolete.contains(document.activeElement)) lost = Array.from(box.children).indexOf(obsolete);
    obsolete.remove();
  }
  if (lost >= 0) box.children[Math.min(lost, box.children.length - 1)]?.focus();
}
// tell says what an action did, for a while.
function tell(text) {
  S.outcome = text;
  setTimeout(() => { if (S.outcome === text) S.outcome = ""; }, 15000);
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
    tell("Replied to " + escapeDisplay(m.from) + " in " + roomLabel(m.room) + ".");
  } catch (e) {
    const message = e.unsent ? notSent(e) : sent ? "Reply sent. Could not mark the question handled. " + e.message
      : refused(e) ? "Reply refused. " + e.message
      : "Reply unconfirmed. " + e.message.replace(/\.?$/, ".") + " Check room history before resending.";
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
  try {
    await finishQuestion(m);
    tell("Marked handled: " + questionName(m) + ".");
  } catch (e) {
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
