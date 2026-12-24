"use strict";
// Who works on this computer: which agent counts as active, the roster in the
// sidebar and the list in Details.

// An earlier version stored a registration as activity, with both times equal.
const used = a => a.last_active === a.last_seen ? 0 : +new Date(a.last_active || 0);
const recent = a => used(a) > 0 ? used(a) : +new Date(a.last_seen || 0);
// An agent that registered and never made a call. A harness registers a name for
// every session, also for one whose agent works under another name.
const unused = a => a.label !== "human" && !(used(a) > 0);
// The daemon's rule (node.AgentActive), with its window from /api/state.
function isActive(a) {
  const last = recent(a);
  return a.label === "human" || a.listening === true || (last > 0 && Date.now() - last < S.idleAfter);
}
function orderedAgents() {
  return (S.st.agents || []).slice().sort((a, b) => (b.listening ? 1 : 0) - (a.listening ? 1 : 0) || unused(a) - unused(b) || recent(b) - recent(a));
}
// The open a2p2 wait --watch of an agent of this machine. It may run with no
// agent behind it, so it is not shown as one that listens (D205).
function watcherOf(id) {
  const l = S.st.listeners?.[id];
  return l?.state === "open" && l.kind === "watch" ? l : null;
}
const lastHere = a => unused(a) ? "not active yet" : ago(recent(a));
// In the narrow list of the sidebar a watcher is an icon, so that the name fits.
function listeningMark(watcher, long) {
  const text = !watcher ? "Listening" : long ? "Watcher since " + fmt(watcher.since) : "Watcher";
  const mark = el("span", watcher ? "listening watcher" : "listening", icon("listen"), el("span", watcher && !long ? "sr" : "", text));
  mark.title = watcher ? "a2p2 wait --watch has run since " + fmt(watcher.since) + ". The agent itself may not be running."
    : "An inbox wait is open. Room and message filters may apply.";
  return mark;
}
function renderDirectory() {
  $("room-count").textContent = $("rooms").children.length;

  const activeIds = new Set((S.st.agents || []).filter(isActive).map(a => a.id));
  $("agents-omitted").hidden = !S.agentsOmitted;
  $("agents-omitted").textContent = S.agentsOmitted + " more, not active lately, not listed. a2p2 status --all lists every agent.";
  const asked = new Map(S.questions.filter(q => q.from_this_machine).map(q => [q.from.split("@")[0], q.key]).reverse());
  const snapshot = JSON.stringify([[...activeIds], [...asked], S.agentsOmitted, S.st.agents, S.st.listeners, S.st.levels, S.st.name, S.st.node, rooms().map(r => [r.id, r.label]),
    Math.floor(Date.now() / 60000)]);
  if (snapshot === S.sigs.agents) return;
  S.sigs.agents = snapshot;
  const ordered = orderedAgents();
  renderAgents(ordered, activeIds);
  const agents = ordered.filter(a => a.label !== "human");
  const active = agents.filter(a => activeIds.has(a.id));
  const rows = active.slice(0, 8).map(a => [a.id, escapeDisplay(a.label || a.id), lastHere(a), a.listening === true, watcherOf(a.id), asked.get(a.label)]);
  const sig = JSON.stringify([rows, active.length, agents.length, S.agentsOmitted, S.st.name, S.st.node]);
  if (sig === S.sigs.directory) return;
  S.sigs.directory = sig;
  $("machine-name").textContent = escapeDisplay(S.st.name || fp(S.st.node));
  $("agent-count").textContent = active.length;
  $("roster").hidden = !agents.length;
  const list = $("agents");
  const focused = list.contains(document.activeElement) ? document.activeElement.dataset.agent : null;
  const old = new Map(Array.from(list.children, li => [li.firstChild.dataset.agent, li]));
  rows.forEach(([id, label, age, listening, watcher, question], index) => {
    const li = old.get(id) || el("li", "", btn("", "worker", () => {
      const key = li.firstChild.dataset.question;
      if (!key) return openDetails("agents-tab", label);
      showNav(false);
      showNeed(key);
    }));
    old.delete(id);
    const button = li.firstChild;
    button.title = label; // a long name is cut in the list
    button.dataset.agent = id;
    if (question) button.dataset.question = question; else delete button.dataset.question;
    button.setAttribute("aria-haspopup", question ? "false" : "dialog");
    const tag = el("span", "age", age);
    button.replaceChildren(avatar(id, "local"), iso(label), tag);
    if (question) tag.replaceChildren(el("span", "asked", "asked you"));
    else if (watcher) tag.replaceChildren(listeningMark(watcher), age);
    else if (listening) tag.replaceChildren(listeningMark());
    if (list.children[index] !== li) list.insertBefore(li, list.children[index] || null);
  });
  for (const li of old.values()) li.remove();
  $("all-agents").hidden = agents.length <= rows.length && !S.agentsOmitted;
  $("all-agents").textContent = "View " + (S.agentsOmitted ? "" : "all ") + agents.length + " agents";
  if (focused) {
    const item = Array.from(list.children).find(li => li.firstChild.dataset.agent === focused);
    (item?.firstChild || $("all-agents")).focus({preventScroll:true});
  }
}

function renderAgents(agents, activeIds) {
  const {levels} = S.st;
  const labels = new Map(rooms().map(r => [r.id, r.label]));
  const byAgent = new Map();
  const defByAgent = new Map();
  for (const l of levels || []) {
    if (!l.room) {
      defByAgent.set(l.agent, l.level);
      continue;
    }
    if (!byAgent.has(l.agent)) byAgent.set(l.agent, []);
    byAgent.get(l.agent).push(escapeDisplay(labels.get(l.room) || l.room) + ": " + l.level);
  }
  const list = $("agent-list");
  const old = new Map(Array.from(list.children, row => [row.dataset.id, row]));
  let index = 0;
  for (const a of agents) {
    const person = a.label === "human";
    const words = byAgent.get(a.id) || [];
    const def = defByAgent.get(a.id) || "all";
    const name = escapeDisplay(a.label || a.id);
    const listening = !person && a.listening === true;
    const watcher = watcherOf(a.id);
    const prior = old.get(a.id);
    old.delete(a.id);
    const age = lastHere(a);

    const active = activeIds.has(a.id);
    const sig = JSON.stringify([name, age, a.harness, words, def, listening, watcher, active]);
    if (prior && prior.agentSignature === sig) {
      if (list.children[index] !== prior) list.insertBefore(prior, list.children[index]);
      index++;
      continue;
    }
    const row = el("div", "agent", avatar(a.id, person ? "self" : "local"),
      el("div", "", el("strong", "", name), " ", el("span", "sub", escapeDisplay(a.harness) + " · " + age),
        person || !levels || (!words.length && def === "addressed") ? null : el("div", "sub", "level " + (words.length ? words.join(", ") + "; other rooms: " + def : def + " in every room"))));
    row.activeAgent = active;
    row.agentSignature = sig;
    row.dataset.id = a.id;
    if (listening) row.children[1].append(listeningMark(watcher, true));
    row.dataset.label = name.toLowerCase();
    if (prior) prior.remove();
    list.insertBefore(row, list.children[index++] || null);
  }
  for (const row of old.values()) row.remove();
  filterAgents();
}

function filterAgents() {
  const query = $("agent-filter").value.trim().toLowerCase();
  let shown = 0;
  for (const item of $("agent-list").children) {
    item.hidden = ($("active-only").checked && !item.activeAgent) || !item.dataset.label.includes(query);
    if (!item.hidden) shown++;
  }
  $("no-agents").hidden = shown > 0;
}
