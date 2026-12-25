"use strict";
// Permission prompts of the sessions: a card where the person looks, and a dialog
// that shows the whole text before it can be answered. What a card says comes from
// the programs: it is escaped, and only the dialog allows.

const PROMPT_REST = 700; // ms after the dialog opened, and for a key after the button was reached, in which nothing is allowed
const openPrompts = (c) => c.id === far ? S.prompts : c.prompts;
const promptOf = (s, c) => reachable(c) ? openPrompts(c).find((p) => p.harness === s.harness && p.session === s.id) : undefined;
const promptPath = (c, op) => c.id ? "/api/remote/" + encodeURIComponent(c.id) + "/" + op : "/api/" + op;

function promptCard(c, p) {
  const card = el("div", "qcard prompt",
    el("div", "sub", iso(escapeDisplay(p.name || "no name")), " asks to use ", iso(escapeDisplay(p.tool)), " · " + fmt(p.since)),
    el("div", "txt", snippet(p.text, 160)),
    el("div", "row", btn("Look and answer", "", () => showPrompt(c, p))));
  card.tabIndex = -1;
  card.dataset.key = p.id;
  return card;
}
// drawPrompts leaves the cards that stay as they are, so that no button moves
// between the press and the release.
function drawPrompts(box, c) {
  const ps = reachable(c) ? openPrompts(c) : [], old = new Map(Array.from(box.children, (n) => [n.dataset.sig, n]));
  place(box, ps.map((p) => {
    const sig = p.id + " " + p.hash, card = old.get(sig) || promptCard(c, p);
    card.dataset.sig = sig;
    return card;
  }));
  box.hidden = !ps.length;
}

let promptShown = null; // {c, p, no, state, buttons, busy}
function showPrompt(c, p) {
  const state = el("p", "prompt-state"), openedAt = Date.now();
  state.setAttribute("role", "status");
  const term = (name, text, cls) => [el("dt", "", name), el("dd", cls || "", iso(escapeDisplay(text)))];
  const deny = btn("Deny", "", () => answerPrompt("deny"));
  let reachedAt = openedAt;
  const allow = btn("Allow once", "pri", (e) => {
    // The second click of a double click, or a key meant for something else, must not allow.
    const from = e.detail === 0 ? reachedAt : openedAt;
    if (e.detail > 1 || Date.now() - from < PROMPT_REST) state.textContent = "That was very quick. Read it, then press once.";
    else answerPrompt("once");
  });
  // The dialog opens with the focus on Close: a key gets here only if the person moved here.
  allow.addEventListener("focus", () => { reachedAt = Date.now(); });
  allow.addEventListener("keydown", (e) => { if (e.repeat) e.preventDefault(); });
  const buttons = p.whole ? [deny, allow] : [deny];
  const text = el("pre", "body", escapeText(p.text));
  const no = showDialog("Permission asked",
    el("dl", "terms", ...term("Computer", boardName(c)), ...term("Session", (p.name || "no name") + " (" + p.harness + ")"),
      ...term("Folder", p.folder, "path"), ...term("Tool", p.tool), ...term("Asked", fmt(p.since))),
    text,
    ...(p.whole ? [] : [el("p", "warnline", "a2p2 cannot show all of what this would do, so here it can only be denied. To allow it, answer in the session itself.")]),
    el("p", "sub", "It is asked at the computer too; the first answer counts."
      + (p.harness === "opencode" ? " In OpenCode, Deny also ends the other open prompts of this session." : "")),
    el("div", "row prompt-row", ...buttons), state);
  promptShown = { c, p, no, state, buttons, busy: false };
  syncPrompt(); // a card under the pointer stays when its prompt has gone
}
function endPrompt(text) {
  promptShown.state.textContent = text;
  for (const b of promptShown.buttons) b.disabled = true;
  $("traceclose").focus();
  promptShown = null;
}
// syncPrompt says in the open dialog when its prompt can no longer be answered.
function syncPrompt() {
  const s = promptShown;
  if (!s) return;
  if (!$("trace").open || s.no !== dialogNo) promptShown = null;
  else if (!s.busy && reachable(s.c)) {
    const now = openPrompts(s.c).find((p) => p.id === s.p.id);
    if (!now) endPrompt("Already answered at the computer, or gone. There is nothing to answer any more.");
    else if (now.hash !== s.p.hash) endPrompt("What it asks for has changed. Close this and look again.");
  }
}
async function answerPrompt(verdict) {
  const s = promptShown;
  if (!s || s.busy) return;
  s.busy = true;
  for (const b of s.buttons) b.disabled = true;
  s.state.textContent = "Answering…";
  let text = "", again = false;
  try {
    const { outcome } = await localApi(promptPath(s.c, "answer"), { id: s.p.id, hash: s.p.hash, verdict });
    text = outcome === "done" ? (verdict === "once" ? "Allowed once." : "Denied.")
      : outcome === "given" ? "The session has your answer, but a2p2 cannot tell whether it counted: it may have been answered there first."
      : outcome === "already" ? "Already answered. This answer did nothing."
      : "The prompt is gone. This answer did nothing.";
  } catch (e) {
    again = !!e.offline || !e.status || e.status >= 500;
    text = "Not answered: " + e.message;
  }
  s.busy = false;
  if (s.c.id !== far) s.c.at = 0;
  boardOf(far).at = 0;
  if (promptShown === s && $("trace").open && s.no === dialogNo) {
    if (again) {
      s.state.textContent = text;
      for (const b of s.buttons) b.disabled = false;
    } else endPrompt(text);
  }
  refresh(true);
  refreshSessions();
}
