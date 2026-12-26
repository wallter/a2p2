"use strict";
// Needs you: the title of the tab, the alerts, and the questions with their answers.

const PAGE_TITLE = "a2p2 rooms"; // as in index.html
// waitingForPerson is what waits for the person in a state: open questions and
// pending requests, never unread mail.
const waitingForPerson = (d) => (d.questions || []).length + (d.requests || []).length;
// The sessions of this page's computer that wait count too.
function renderTitle(n) {
  if (!signedOut) n += waitingSessions(boardOf(far));
  const title = (n ? "(" + n + ") " : "") + PAGE_TITLE + onFar();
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
    await refreshSessions();
    if (document.hidden) renderTitle(waitingForPerson(d));
  } catch { /* the next one tries again; api signs out by itself */ }
  finally { peeking = false; }
}
function renderNeeds() {
  renderTitle(waitingForPerson(S));
  const qs = S.questions;
  const alerts = S.alerts;
  const sig = JSON.stringify([
    S.requests, [...S.risky], alerts.map((a) => [a.id, roomLabel(a.room), a.text, a.since]),
    qs.map((m) => [m.key, m.version, roomLabel(m.room)]), S.outcome, S.prompts.map((p) => p.id),
  ]);
  drawPrompts($("prompts"), boardOf(far));
  $("needs").hidden = !(S.prompts.length || qs.length || alerts.length || S.requests.length || S.outcome);
  if (sig === S.sigs.n) {
    refreshRequestAges();
    return;
  }
  S.sigs.n = sig;
  renderRequests();
  const count = S.prompts.length + qs.length + alerts.length + S.requests.length;
  $("needs-title").textContent = count ? "Needs you (" + count + ")" : "Last action";
  if ($("outcome").textContent !== S.outcome) $("outcome").textContent = S.outcome;
  const al = $("alerts");
  al.replaceChildren();
  for (const a of alerts) {
    const text = there(onPhone(a.text)), inText = !a.room || escapeDisplay(text).includes(roomParts(a.room)[0]);
    al.append(el("div", "warnline", ...(inText ? [] : ["In ", ...roomNode(a.room), ": "]), ...isolated(text), a.since ? " (since " + fmt(a.since) + ")" : ""));
  }
  $("questions-title").hidden = !qs.length;
  $("questions-title").textContent = "Questions (" + qs.length + ")";
  $("questions-note").hidden = !qs.length;
  $("mark-all").hidden = qs.length < 2;
  const box = $("questions");

  const existing = new Map(Array.from(box.children, (card) => [card.dataset.key, card]));
  S.qDrawn = new Map();
  for (const m of qs) {
    S.qDrawn.set(m.key, m);
    const prev = existing.get(m.key);
    existing.delete(m.key);
    if (prev && prev.dataset.version === m.version) {
      prev.firstChild.replaceChildren(...askedBy(m));
      continue;
    }
    const input = el("textarea");
    input.rows = 1;
    input.placeholder = "Write a reply" + onFar();
    input.className = "writes";
    // What is typed outlives an edit of the question.
    input.value = keptAnswers.get(m.key) || prev?.querySelector("textarea").value || "";
    keptAnswers.delete(m.key);
    input.setAttribute("aria-label", "Reply to \u2068" + escapeDisplay(m.from) + "\u2069 in " + roomLabel(m.room));
    const error = el("div", "question-error");
    error.setAttribute("role", "alert");
    const answer = (t) => t.trim() && sendAnswer(m, t.trim(), error);

    input.addEventListener("keydown", (e) => { if (e.key === "Enter" && !e.shiftKey && !e.isComposing) { e.preventDefault(); answer(input.value); } });
    input.addEventListener("input", () => { input.style.height = "auto"; input.style.height = input.scrollHeight + "px"; });
    const row = el("div", "row");

    for (const c of m.choices || []) {
      row.append(btn(escapeChoice(c), "choice writes", () => choiceHidden(c)
        ? showQuestionError(m, error, HIDDEN_CHOICE) : answer(c)));
    }
    row.append(input, btn("Send reply", "writes", () => answer(input.value)), btn("Mark handled", "link writes", () => dismissQuestion(m, error), "Without replying. It approves nothing."));
    row.append(btn("Open thread", "link", () => showMessage(m)));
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

const questionOnScreen = (m) => S.qDrawn.get(m.key)?.version === m.version;
const replyOnScreen = (m) => S.fyDrawn.get(m.key)?.version === m.version;

let stateRequest = 0;
// What this page answered or marked handled: a state asked for before may still list it.
const gone = new Set();
const stillOpen = (m) => !gone.has(m.key + "@" + m.version);
// settled takes m off the lists at once, so that it cannot be answered twice.
function settled(m) {
  gone.add(m.key + "@" + m.version);
  S.questions = S.questions.filter(stillOpen);
  S.replies = S.replies.filter(stillOpen);
  S.sigs.n = "";
  renderNeeds();
  renderForYou();
  refresh(true);
}
async function markHandled(m, onScreen = questionOnScreen) {
  if (!onScreen(m)) throw new Error("the question changed; read the new version first");
  await api("/api/ack", { id: m.id, version: m.version });
  settled(m);
}

const answering = new Set();
// sendNotes is what the daemon says about a message sent: who may not read it
// soon, who is not told.
const sendNotes = (sent) => (sent.notes || []).map(escapeDisplay);

const refused = e => e.status >= 400 && e.status < 500;
// The buttons of a card stay disabled from the press until the card is gone.
function disable(error, on) {
  const card = error.parentNode;
  if (on && card.contains(document.activeElement) && document.activeElement.tagName === "BUTTON") card.focus();
  for (const b of card.querySelectorAll("button")) b.disabled = on;
}
async function sendAnswer(m, text, error) {
  if (answering.has(m.key)) return;
  answering.add(m.key);
  try {
    if (!questionOnScreen(m)) return showQuestionError(m, error, "The question changed. Read the new version first.");
    disable(error, true);
    const sent = await api("/api/send", { room: m.room, text, reply_to: m.id, reply_version: m.version });
    tell(["Replied to " + escapeDisplay(m.from) + " in " + roomLabel(m.room) + ".", ...sendNotes(sent)].join(" "));
    settled(m);
  } catch (e) {
    disable(error, false);
    const message = e.unsent ? notSent(e) : refused(e) ? "Reply refused. " + e.message
      : "Reply unconfirmed. " + e.message.replace(/\.?$/, ".") + " " + RESEND;
    showQuestionError(m, error, message);
  } finally { answering.delete(m.key); }
}
async function dismissQuestion(m, error) {
  if (answering.has(m.key)) return;
  answering.add(m.key);
  try {
    await markHandled(m);
    tell("Marked handled: " + questionName(m) + ".");
  } catch (e) {
    showQuestionError(m, error, e.message);
  } finally { answering.delete(m.key); }
}

const questionName = (m) => escapeDisplay(m.from) + ' "' + snippet(m.text || "", 40) + '"';
// settle reports each drawn message handled, one after another, and says how it
// went. held says why one stays, as it was at the press; draft looks again.
async function settle(drawn, done, onScreen) {
  const left = new Map(), failures = [];
  let handled = 0;
  for (const { m, held, draft, error } of drawn) {
    const why = held || (answering.has(m.key) ? "a reply is being sent" : draft?.() || (onScreen(m) ? "" : "it changed after the press"));
    if (why) { left.set(why, (left.get(why) || 0) + 1); continue; }
    answering.add(m.key);
    try { await markHandled(m, onScreen); handled++; } catch (e) {
      failures.push("Not " + done + ": " + questionName(m) + ": " + e.message.replace(/\.?$/, "."));
      if (error) showQuestionError(m, error, e.message);
    } finally { answering.delete(m.key); }
  }
  S.outcome = [handled + " of " + drawn.length + " " + done + ".", ...failures,
    ...[...left].map(([why, n]) => n + " left because " + why + ".")].join(" ");
  S.sigs.n = "";
  refresh(true);
}
function dismissAll() {
  const drawn = [];
  for (const card of $("questions").children) {
    const m = S.qDrawn.get(card.dataset.key);
    if (m?.version !== card.dataset.version) continue;
    const draft = () => card.querySelector("textarea").value.trim() ? "a draft reply is typed in its card" : "";
    drawn.push({ m, draft, held: answering.has(m.key) ? "a reply is being sent" : draft(), error: card.querySelector("div.question-error") });
  }
  return settle(drawn, "marked handled", questionOnScreen);
}
$("mark-all").addEventListener("click", dismissAll);
function showQuestionError(m, error, message) {

  if (error.isConnected && S.questions.some((q) => q.key === m.key && q.version === m.version)) error.textContent = message;
  else S.outcome = message;
  refresh(true);
}
