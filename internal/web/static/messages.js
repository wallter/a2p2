"use strict";
// One message as it is drawn: author, marks, text and its buttons.

const removedMark = (m) => m.author_removed ? ["removed machine"] : [];
function authorMarks(m, showLocal = true) {
  const from = String(m.from || "");
  const label = from.split("@")[0];
  const person = label.toLowerCase() === "human";
  const out = [];
  if (from && person && !m.from_this_machine) out.push(there("another machine's person, not you"));
  else if (from && person && label === "human" && !m.changed_by) out.push(there("this machine's person"));
  else if (from && person && label !== "human") out.push(there("this machine, not its person"));
  else if (from && m.from_this_machine && showLocal) out.push(there("this machine"));
  if (m.id_shared) out.push("id written in full: short id shared");
  if (m.edited) out.push("edited");

  if (m.changed_by) {
    const c = String(m.changed_by).split("@")[0];
    const who = c.toLowerCase() !== "human" ? "" : !m.from_this_machine ? there(", another machine's person, not you")
      : c === "human" ? there(", this machine's person") : there(", this machine, not its person");
    out.push("changed by " + escapeDisplay(m.changed_by) + who);
  }
  return out;
}

function noteLine(n) {

  const what = { replaced: ": new text of message ", withdrawn: ": withdrawn, message ", expired: ": the text expired of message " }[n.kind] || " " + escapeDisplay(n.kind) + " ";
  const line = el("div", "noteline", el("span", "from", escapeDisplay(n.from || "")));
  for (const k of authorMarks(n)) line.append(" ", el("span", "mark", k));
  line.append(what + fp(n.id) + " (" + fmt(n.created) + ")");
  if (n.kind === "replaced" && n.text) line.append(el("div", "body", escapeText(n.text)));
  return line;
}
function entryMeta(m, delivery) {
  const from = escapeDisplay(m.from), at = from.indexOf("@");
  const name = at < 0 ? [from] : [from.slice(0, at), el("span", "fingerprint", from.slice(at))];
  const time = el("span", "time", fmt(m.created));
  const stamp = delivery ? el("span", "message-stamp", delivery, time) : time;
  const meta = el("div", "meta", el("span", "from", ...name), stamp);
  for (const k of authorMarks(m)) meta.append(el("span", "mark", k));
  if (m.to && m.to.length) meta.append(el("span", "", "to " + m.to.map(escapeDisplay).join(", ")));
  if (m.parent) meta.append(el("span", "", "reply to " + fp(m.parent) + (m.parent_state && m.parent_state !== "here" ? " (" + escapeDisplay(m.parent_state) + ")" : "")));
  for (const t of removedMark(m)) meta.append(el("span", "mark", t));
  if (m.late) meta.append(el("span", "mark", "late"));
  return meta;
}

const expandedMessages = new Set();
function messageBody(m, text, cls, view) {
  const escaped = escapeText(text), id = view + ":" + m.key;
  const body = el("div", cls);
  const expansionKey = view + ":" + m.id;
  let expand;
  function showFull(open) {
    body.classList.toggle("collapsed", !open);
    expand.textContent = open ? "Show less" : "Show full message";
    expand.setAttribute("aria-expanded", String(open));
  }
  if (text.length > 1500 || text.split(/\r\n?|\n/, 19).length > 18) {
    expand = btn("", "link expand", () => {
      if (expandedMessages.has(expansionKey)) expandedMessages.delete(expansionKey);
      else expandedMessages.add(expansionKey);
      showFull(expandedMessages.has(expansionKey));
    });
    expand.dataset.expandKey = m.key;
  }
  const link = btn("Show as written", "link", () => {
    if (S.raw.has(id)) S.raw.delete(id); else S.raw.add(id);
    draw();
    if (view === "stream") findMessages();
  });
  const draw = () => {
    const raw = S.raw.has(id);
    body.className = raw ? cls : cls + " md";
    if (expand) showFull(expandedMessages.has(expansionKey));
    body.replaceChildren(...(raw ? [escaped] : renderMarkdown(escaped)));
    link.textContent = raw ? "Show formatted" : "Show as written";
    if (view === "stream") {
      link.title = link.textContent;
      link.append(icon("code"));
    }
  };
  draw();
  return { body, link, expand };
}

function rowSignature({text, ...entry}) {
  return JSON.stringify(entry);
}
function actionKey(e) {
  if (e.target.parentNode !== e.currentTarget || e.isComposing) return;
  if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
  if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(e.key)) return;
  const bar = e.currentTarget, buttons = Array.from(bar.children);

  if (getComputedStyle(bar).flexDirection === "row-reverse") buttons.reverse();
  const step = e.key === "ArrowLeft" ? -1 : 1;
  const next = (buttons.indexOf(e.target) + step + buttons.length) % buttons.length;
  e.preventDefault();
  buttons[e.key === "Home" ? 0 : e.key === "End" ? buttons.length - 1 : next].focus();
}

const choicesOf = (m) => m.choices?.length ? el("div", "sub", "Choices: " + m.choices.map(escapeDisplay).join(", ")) : null;

const deliveryStates = new Map([
  ["saved", ["Saved", "Saved on this machine"]],
  ["copied", ["Copied", "At least one other machine reported holding a copy"]],
  ["read", ["Read", "At least one local recipient mailbox is marked read"]],
  ["handled", ["Handled", "At least one recipient reported handling the message"]],
]);

function messageRow(m, b, deliveryState) {
  const actions = el("span", "actions");
  for (const [label, name, run] of [
    ["Reply", "reply", () => setReply(m)],
    ["Thread", "thread", () => openThread(m.thread || m.id)],
    ["Trace", "trace", () => openTrace(m.id)],
  ]) {
    const action = btn(label, "link", run, label);
    action.name = name;
    action.append(icon(name));
    if (name !== "reply" || document.body.dataset.may !== "see") actions.append(action);
  }
  b.link.name = "format";
  actions.append(b.link);
  actions.setAttribute("role", "toolbar");
  actions.setAttribute("aria-label", "Message from " + escapeDisplay(m.from) + " at " + fmt(m.created) + ", " + fp(m.id));
  actions.setAttribute("aria-describedby", "action-help");

  function selectAction(target) {
    if (target.parentNode !== actions) return;
    b.action = target;
    for (const button of actions.children) button.tabIndex = button === target ? 0 : -1;
  }
  selectAction(Array.from(actions.children).find(button => button.name === b.action?.name) || actions.firstChild);
  actions.addEventListener("focusin", e => selectAction(e.target));
  actions.addEventListener("keydown", actionKey);
  const [label, detail] = deliveryStates.get(deliveryState) || ["", ""];
  const deliveryLabel = (label ? label + ". " + detail + ". " : "") + "Check delivery and handled reports";
  b.delivery = btn(label, "link message-delivery", () => openTrace(m.id), deliveryLabel);
  b.delivery.setAttribute("aria-label", deliveryLabel);
  if (!label) {
    b.delivery.classList.add("delivery-icon");
    b.delivery.append(icon("trace"));
  }
  const mine = m.from === S.st.human && m.from_this_machine;
  const row = el("div", "msg" + (mine ? " mine" : ""), avatar(m.from, mine ? "self" : m.from_this_machine ? "local" : "remote"),
    el("div", "content", entryMeta(m, b.delivery), b.body, b.expand, choicesOf(m), filesOf(m)), actions);
  row.dataset.key = m.key;
  return row;
}
