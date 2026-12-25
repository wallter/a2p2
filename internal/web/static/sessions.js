"use strict";
// The agent sessions open on the computer, in the Agents tab of Details. The
// daemon has to ask each harness, so the page asks only while the list is in view.

const SESSIONS_EVERY = 10000;
let sessionsAt = 0, sessionsBusy = false;

async function refreshSessions() {
  const inView = $("info").open && !$("agents-panel").hidden && !$("open-sessions").hidden && !document.hidden;
  if (!inView || sessionsBusy || Date.now() - sessionsAt < SESSIONS_EVERY) return;
  sessionsBusy = true;
  if (!sessionsAt) $("sessions-state").textContent = "Asking the harnesses…";
  try {
    renderSessions(await api("/api/sessions"));
  } catch (e) {
    sayOfSessions("Could not list the sessions: " + e.message);
  }
  sessionsAt = Date.now();
  sessionsBusy = false;
}

// A status is read aloud when it changes, so the same words are not set again.
function sayOfSessions(text) {
  if ($("sessions-state").textContent !== text) $("sessions-state").textContent = text;
}

function renderSessions({sessions, notes}) {
  sayOfSessions(sessions.length ? "" : "None that a2p2 can see.");
  const sig = JSON.stringify([sessions, notes, Math.floor(Date.now() / 60000)]);
  if (sig === S.sigs.sessions) return;
  S.sigs.sessions = sig;
  $("sessions").replaceChildren(...sessions.map(s => el("li", "",
    el("div", "", el("strong", "", iso(escapeDisplay(s.name || "no name"))), " ",
      el("span", s.state.startsWith("waiting") ? "waits" : "sub", escapeDisplay(s.state))),
    s.doing ? el("div", "sub", escapeDisplay(s.doing)) : null,
    el("div", "sub", [escapeDisplay(s.harness), s.model && escapeDisplay(s.model), s.started && "started " + ago(s.started)].filter(Boolean).join(" · ")),
    s.folder ? el("div", "sub path", escapeDisplay(s.folder)) : null,
    s.can_write ? btn("Write to " + escapeDisplay(s.agent), "link writes", () => writeToSession(s.agent))
      : el("div", "sub", "Cannot be written to: " + escapeDisplay(s.why_not || "")))));
  $("sessions-notes").replaceChildren(...(notes || []).map(n => el("p", "", escapeDisplay(n.harness + ": " + n.text))));
}

// writeToSession opens the room that every agent of the computer is in, with the
// message box addressed to this one.
async function writeToSession(agent) {
  $("info").close();
  await openRoom(S.st.local);
  if (S.room !== S.st.local) return;
  S.toChosen = agent.split("@")[0] + "@" + S.st.node;
  renderHead();
  $("text").focus();
}
