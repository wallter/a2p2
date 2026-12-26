"use strict";
// The sessions view: what the agents do on this computer and on those that let it
// read, and who waits for the person. Each computer is asked on its own, so that a
// slow one holds up nobody, and all of them only while the view is on the screen.
// Else only the computer of this page is asked, once a minute, for the number in the
// title and on the button.

const SESSIONS_EVERY = 10000, SESSIONS_AWAY = 60000, SESSIONS_RETRY = 30000;
const COMPUTERS_EVERY = 30000;
const ASK_AT_ONCE = 4; // a browser opens about six connections; the page needs some
// So long after the pointer moved over the list nothing moves under it.
const STAY_PUT = (pointer) => pointer === "mouse" ? 30000 : 5000;

// What is known of each computer, by ID; "" is the one that serves this page. The
// door names that one like the others.
const boards = new Map();
function boardOf(id) {
  if (!boards.has(id)) boards.set(id, { id, name: "", state: "ready", may: ["see", "write"], at: 0, sessions: null, notes: [], prompts: [], questions: [], requests: 0, error: "" });
  return boards.get(id);
}
let others = [], othersAt = 0, othersBusy = false, othersError = "", asking = 0, stayUntil = 0;

const sessionsShown = () => document.body.dataset.view === "sessions" && !document.hidden;
const sessionWaits = (s) => s.state.startsWith("waiting");
const openQuestions = (c) => c.id === far ? S.questions : c.questions;
const openRequests = (c) => c.id === far ? S.requests.length : c.requests;
const reachable = (c) => c.state === "ready" && !c.error;
// A prompt can be known before its session is seen waiting.
const waitingSessions = (c) => !reachable(c) ? 0 : new Set([...(c.sessions || []).filter(sessionWaits).map((s) => s.id), ...openPrompts(c).map((p) => p.session)]).size;
const waitsAt = (c) => reachable(c) ? waitingSessions(c) + openQuestions(c).length + openRequests(c) : 0;

async function refreshSessions() {
  if (signedOut || !S.st) return;
  const own = boardOf(far);
  if (!sessionsShown()) return far && document.hidden ? undefined : askSessions(own, SESSIONS_AWAY);
  renderSessions();
  askComputers();
  askSessions(own, SESSIONS_EVERY);
  const due = [...(far && !door ? [boardOf("")] : []), ...others.filter((c) => c.state === "ready" && c.id !== far)];
  for (const c of due.sort((a, b) => a.at - b.at)) if (asking < ASK_AT_ONCE) askSessions(c, SESSIONS_EVERY);
}

async function askSessions(c, every) {
  if (c.busy || Date.now() - c.at < every) return;
  c.busy = true;
  asking++;
  try {
    const { sessions, notes } = await (c.id ? askAt(c.id, "sessions") : localApi("/api/sessions"));
    if (c.id !== far && !c.id) {
      const d = await localApi("/api/state");
      Object.assign(c, { name: d.status.name, prompts: d.prompts || [], questions: d.questions || [], requests: (d.requests || []).length });
    } else if (c.id !== far) {
      const { status, mail, prompts } = await askComputer(c.id, ["mail"]);
      Object.assign(c, { questions: mail.questions || [], prompts: prompts.prompts, requests: status.waiting || 0 });
    }
    Object.assign(c, { sessions, notes: notes || [], error: "", at: Date.now(), answered: Date.now() });
  } catch (e) {
    Object.assign(c, { error: e.message, at: Date.now() + SESSIONS_RETRY - every });
  }
  c.busy = false;
  asking--;
  if (signedOut || document.hidden) return;
  renderTitle(waitingForPerson(S));
  renderSessions();
  syncPrompt();
}

// The daemon asks the other computers when this is called, and remembers the answers.
async function askComputers(again) {
  if (othersBusy || !again && Date.now() < othersAt) return;
  othersBusy = $("computers-again").disabled = true;
  try {
    const { computers } = await localApi("/api/remote" + (again ? "?again=1" : ""));
    others = computers.map(({ id, name, state, why, may, since }) => Object.assign(boardOf(id), id === far ? {} : { name, state, why, may: may || [], since }));
    othersAt = Date.now() + (others.some((c) => c.state === "asking") ? 0 : COMPUTERS_EVERY);
    othersError = "";
  } catch (e) {
    othersError = "Could not look for other computers: " + e.message;
    othersAt = Date.now() + COMPUTERS_EVERY;
  }
  othersBusy = $("computers-again").disabled = false;
  if (!signedOut) refreshSessions();
}

// put changes a text only when it differs: a status is read aloud again otherwise,
// and a button that is replaced while it is pressed loses the click.
function put(node, text) {
  if (node.textContent !== text) node.textContent = text;
  node.hidden = !text;
}
// place brings rows into order and keeps the focus of the one that moves.
function place(box, rows) {
  const focus = document.activeElement;
  for (const child of Array.from(box.children)) if (!rows.includes(child)) child.remove();
  rows.forEach((row, i) => { if (box.children[i] !== row) box.insertBefore(row, box.children[i] || null); });
  if (focus !== document.activeElement && box.contains(focus)) focus.focus({ preventScroll: true });
}

// The first page is empty: say what is missing, and how it gets there.
for (const id of ["install-tip", "sessions-help"]) {
  $(id).append(el("p", "", "A session is a coding agent at work, such as Claude Code or Codex in a terminal."),
    el("p", "", "To connect one, run ", el("code", "", "a2p2 install claude"), " (or codex, agy, opencode) at the computer, then start a new session there."));
}

function renderSessions() {
  const own = boardOf(far), n = waitingSessions(own);
  put($("sessions-waiting"), n ? String(n) : "");
  $("show-sessions").setAttribute("aria-label", "Sessions" + (n ? ", " + n + " waiting" : ""));
  if (!sessionsShown()) return;
  if (far) Object.assign(own, { name: farNow.name, may: farNow.may });
  else own.name = S.st.name;
  // A computer opened before stays in the list also while it cannot be asked.
  const shown = [own, ...(far && !door ? [boardOf("")] : []), ...others.filter((c) => c.id !== far && (c.state === "ready" || opened.has(c.id)))];
  const total = shown.reduce((sum, c) => sum + waitsAt(c), 0);
  const where = shown.filter(waitsAt);
  put($("sessions-state"), total ? total + (total === 1 ? " waits" : " wait") + " for you" + (shown.length === 1 ? "" :
    where.length === 1 ? " on " + boardText(where[0]) : ": " + where.map((c) => waitsAt(c) + " on " + boardText(c)).join(", ")) + "."
    : shown.some((c) => c.state === "ready" && !c.sessions && !c.error) ? "Asking…"
    : shown.every(reachable) ? "Nothing waits for you." : "Nothing waits for you on the computers that answered.");
  $("sessions-help").hidden = !shown.every((c) => reachable(c) && c.sessions && !c.sessions.length);
  const still = Date.now() < stayUntil;
  for (const c of shown) if (c.box || !still) drawGroup(c, still, shown.length > 1);
  if (still) return;
  place($("computers"), shown.map((c) => c.box.root));
  const rest = others.filter((c) => !shown.includes(c) && c.id !== far);
  $("other-computers").hidden = !rest.length;
  put($("other-title"), "Other computers (" + rest.length + ")");
  const sig = JSON.stringify(rest.map((c) => [c.id, c.name, c.state, c.why, c.since]));
  $("computers-again").hidden = !others.length;
  if (sig !== S.sigs.others) {
    S.sigs.others = sig;
    $("other-list").replaceChildren(...rest.map((c) => el("li", "", el("strong", "", iso(boardName(c))), c.name ? el("span", "sub", " " + fp(c.id)) : null,
      el("div", "sub", troubleOf(c)))));
  }
  put($("others-error"), othersError);
}

const boardName = (c) => escapeDisplay(c.name || "") || (c.id ? fp(c.id) : "this computer");
const boardText = (c) => "\u2068" + boardName(c) + "\u2069";
const troubleOf = (c) => c.state === "asking" ? "No answer yet."
  : onPhone(c.why || "").replace(/\.?$/, ".") + (c.since && c.state === "not_reachable" ? " Since " + fmt(c.since) + "." : "");

function lineOf(c) {
  if (c.state !== "ready") return troubleOf(c);
  if (c.error) return "Could not ask: " + onPhone(c.error).replace(/\.?$/, ".") + (c.sessions?.length ? " This is what it said " + ago(c.answered) + "." : "");
  if (!c.sessions) return "Asking…";
  if (!c.sessions.length) return "No open session that a2p2 can see.";
  const count = [0, 0, 0, 0];
  for (const s of c.sessions) count[rankOf(s, c)]++;
  return ["waiting", "working", "idle", "unknown"].map((word, i) => count[i] && count[i] + " " + word).filter(Boolean).join(", ");
}

// Who waits for the person comes first, then who works.
const askedIn = (s, c) => s.agent && reachable(c) ? openQuestions(c).find((q) => q.from === s.agent) : undefined;
const rankOf = (s, c) => sessionWaits(s) || askedIn(s, c) || promptOf(s, c) ? 0 : ["working", "idle"].indexOf(s.state) + 1 || 3;

function drawGroup(c, still, several) {
  if (!c.box) {
    const b = c.box = { rows: new Map(), name: iso(""), id: el("span", "sub"), mark: el("span", "mark"), line: el("span"), prompts: el("div"), list: el("ul", "list"),
      whole: el("p", "sub path"), notes: el("p", "sub") };
    b.open = btn("Open", "", () => goTo(c));
    b.need = btn("", "link", () => goTo(c, { need: "" }));
    const head = el("h3", "", b.name, " ", b.id);
    head.id = "computer-" + (c.id || "here");
    b.root = el("section", "computer", el("header", "", head, b.mark, b.open), b.whole, el("p", "sub", b.line, " ", b.need), b.prompts, b.list, b.notes);
    b.root.setAttribute("aria-labelledby", head.id);
  }
  const b = c.box, sessions = c.state === "ready" && c.sessions || [];
  const keyOf = (s) => s.harness + ":" + s.id;
  if (still) {
    const now = new Map(sessions.map((s) => [keyOf(s), s]));
    for (const [key, row] of b.rows) drawSession(row, c, now.get(key) || { ...row.session, state: "closed" }, null);
    return;
  }
  drawPrompts(b.prompts, c);
  const q = openQuestions(c).length, r = openRequests(c), isNew = c.id && c.id !== far && c.state === "ready" && !opened.has(c.id) &&
    !(door && c === others[0]); // the door lists its own computer first
  put(b.name, boardName(c));
  put(b.id, c.id && c.name ? fp(c.id) : "");
  put(b.mark, [!c.id && "this computer", several && c.id === far && "you are here", isNew && "new here", !c.may.includes("write") && c.state === "ready" && "read only"].filter(Boolean).join(", "));
  put(b.whole, isNew ? "Is it yours? Its id: " + c.id : "");
  put(b.line, lineOf(c));
  put(b.need, reachable(c) && q + r ? [q && plural(q, "question"), r && plural(r, "request")].filter(Boolean).join(" and ") + " in Updates" : "");
  put(b.notes, c.state === "ready" ? c.notes.filter((n) => n.text !== "not installed").map((n) => escapeDisplay(n.harness + ": " + n.text)).join(" · ") : "");
  b.open.hidden = c.id === far || c.state !== "ready";
  b.open.setAttribute("aria-label", "Open " + boardName(c));
  const short = shortFolders(sessions.map((s) => s.folder || ""));
  const ordered = sessions.slice().sort((x, y) => rankOf(x, c) - rankOf(y, c) || +new Date(y.started || 0) - +new Date(x.started || 0) || (keyOf(x) < keyOf(y) ? -1 : 1));
  const old = b.rows;
  b.rows = new Map(ordered.map((s) => [keyOf(s), old.get(keyOf(s)) || newSession(c)]));
  for (const s of ordered) drawSession(b.rows.get(keyOf(s)), c, s, short);
  place(b.list, [...b.rows.values()]);
}

function newSession(c) {
  const row = el("li"), p = row.parts = { state: el("span", "state"), name: iso(""), about: el("span", "sub"), doing: el("p", "doing"), why: el("p", "sub") };
  p.folder = btn("", "link path", () => { row.whole = !row.whole; drawFolder(row); });
  p.act = btn("", "", () => goTo(c, row.asked ? { need: row.asked.key } : { write: row.session.agent }));
  row.append(p.state, el("div", "", el("strong", "", p.name), el("p", "sub", p.folder, " ", p.about), p.doing, p.why), p.act);
  return row;
}
// Without short only the state is written: nothing in the row changes its place.
function drawSession(row, c, s, short) {
  const p = row.parts, asked = askedIn(s, c), rank = rankOf(s, c);
  put(p.state, asked && !sessionWaits(s) ? "asked you" : escapeDisplay(s.state));
  p.state.className = "state " + ["waits", "works", "", ""][rank];
  if (!short) return;
  const may = c.may.includes("write");
  Object.assign(row, { session: s, asked, short: short(s.folder || "") });
  put(p.name, escapeDisplay(s.name || "no name"));
  p.name.title = p.name.textContent; // a long one is cut
  put(p.about, [escapeDisplay(s.harness), s.model && escapeDisplay(s.model), s.started && "started " + ago(s.started)].filter(Boolean).join(" · "));
  put(p.doing, sessionWaits(s) ? (s.doing ? escapeDisplay(s.doing) + ". " : "") + (promptOf(s, c) ? "Answer above, or in the session itself, at " : "Answer in the session itself, at ") + boardText(c) + "."
    : asked ? snippet(asked.text || "", 160) : escapeDisplay(s.doing || ""));
  put(p.why, may && !s.can_write && s.why_not ? "Cannot be written to: " + escapeDisplay(s.why_not) + "." : "");
  put(p.act, !may ? "" : asked ? "Answer" : s.can_write ? "Write" : "");
  p.act.setAttribute("aria-label", p.act.textContent + " to " + escapeDisplay(s.agent || ""));
  drawFolder(row);
}
function drawFolder(row) {
  const whole = row.session.folder || "", b = row.parts.folder;
  put(b, escapeDisplay(row.whole ? whole : row.short));
  b.title = escapeDisplay(whole);
  b.setAttribute("aria-label", "Folder " + b.textContent);
  b.setAttribute("aria-expanded", String(!!row.whole));
}
// The last names of a path, as many as it takes to tell it from the others.
function shortFolders(paths) {
  const names = new Map(paths.map((p) => [p, p.split(/[\\/]+/).filter(Boolean)]));
  return (path) => {
    const own = names.get(path);
    for (let n = 1; n < own.length; n++) {
      const end = own.slice(-n).join("/");
      if ([...names].every(([p, o]) => p === path || o.slice(-n).join("/") !== end)) return end;
    }
    return path;
  };
}

// goTo opens a computer and does there what was asked for: write to a session, or
// show what waits. On the page's own computer it is done at once.
function goTo(c, then) {
  if (c.id !== far) return chooseComputer(c.id, then);
  if (then) doThen(then);
}
function doThen({ write, need }) {
  if (write) return writeToSession(write);
  showNeed(need);
}
// writeToSession opens the room that every agent of the computer is in, with the
// message box addressed to this one.
async function writeToSession(agent) {
  await openRoom(S.st.local);
  if (S.room !== S.st.local) return;
  S.toChosen = agent.split("@")[0] + "@" + S.st.node;
  S.toSig = "";
  renderHead();
  $("text").focus();
}

// The view stands where the conversation stands. The tab remembers which one it had.
const viewKey = ofComputer("a2p2.view");
let streamAt = null; // where the conversation was scrolled to; null is its end
function showSessions(on) {
  const sc = $("stream");
  if (on === (document.body.dataset.view === "sessions")) return;
  if (on) streamAt = sc.scrollHeight - sc.scrollTop - sc.clientHeight < 40 ? null : sc.scrollTop;
  document.body.dataset.view = on ? "sessions" : "room";
  try { sessionStorage.setItem(viewKey, document.body.dataset.view); } catch {}
  if (on) return refreshSessions();
  sc.scrollTop = streamAt ?? sc.scrollHeight;
  trackScroll();
}
// On a phone the sessions come first, unless this tab was in a room and nothing waits.
function firstView() {
  let last = "", then = null;
  try {
    last = sessionStorage.getItem(viewKey);
    then = JSON.parse(sessionStorage.getItem("a2p2.then"));
    sessionStorage.removeItem("a2p2.then");
  } catch {}
  document.body.dataset.view = "room";
  if (narrow.matches ? last !== "room" || waitingForPerson(S) + S.prompts.length > 0 : last === "sessions") showSessions(true);
  if (then?.at === far) refreshDone.then(() => doThen(then));
}

$("show-sessions").addEventListener("click", () => { showSessions(true); $("back-to-room").focus(); });
$("back-to-room").addEventListener("click", () => { showSessions(false); $("show-sessions").focus(); });
$("computers-again").addEventListener("click", () => askComputers(true));
for (const move of ["pointerover", "pointermove", "pointerdown"]) $("computers").addEventListener(move, (e) => { stayUntil = Date.now() + STAY_PUT(e.pointerType); });
$("computers").addEventListener("pointerleave", (e) => {
  if (e.pointerType !== "mouse") return;
  stayUntil = 0;
  renderSessions();
});
