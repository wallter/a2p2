"use strict";
// The dialog of one message: its trace, or its thread.

let dialogNo = 0;
function showDialog(title, ...kids) {
  $("dialog-title").textContent = title;
  $("tracebody").replaceChildren(...kids);
  $("dialog-actions").replaceChildren($("traceclose"));
  if (!$("trace").open) $("trace").showModal();
  else $("traceclose").focus();
  return ++dialogNo;
}
function traceRecipient(r) {

  const state = !r.this_machine ? "Read status stays on the other machine"
    : r.known_here === false ? "No agent registered with this name"
    : r.edit_read === true ? "Latest edit confirmed"
    : r.edit_read === false && r.read === true ? "Latest edit unconfirmed"
    : r.read === true ? "Read confirmed" : "No read confirmation yet";
  const marks = authorMarks({ from: r.agent, from_this_machine: r.this_machine, id_shared: r.id_shared });
  return el("li", "", el("div", "trace-line", el("bdi", "", escapeDisplay(r.agent)),
    ...marks.map(k => el("span", "mark", k))), el("span", "sub", state));
}

function traceDetails(key, cls, ...kids) {
  const details = el("details", cls, ...kids);
  details.dataset.part = key;
  return details;
}
function traceFile(f) {
  const details = traceDetails(f.sha384, "", el("summary", "", "File details"),
    el("div", "sub", "SHA-384"), el("code", "", escapeDisplay(f.sha384)));
  for (const h of f.holders || []) {
    details.append(el("div", "sub", escapeDisplay(h.node), " · ", escapeDisplay(h.answer.replaceAll("_", " ")), " · ", fmt(h.at)));
  }
  return el("li", "", el("div", "trace-line", el("bdi", "", escapeDisplay(f.name)),
    el("span", "sub", sizeText(f.size), " · ", FILE_STATES[f.state] || escapeDisplay(f.state))), details);
}

// loadDialog shows what path answers, drawn by render, with a button that asks
// again. first is called once, when the answer is drawn. A path the daemon refuses
// goes to fallback.
function loadDialog(title, path, render, failure, { first, fallback } = {}) {
  const status = el("span", "sub");
  status.setAttribute("role", "status");
  const box = $("tracebody"), heading = $("dialog-title");
  let revision = 0, loaded = false;
  const update = btn("Refresh", "", () => {
    if (update.getAttribute("aria-disabled") !== "true") reload();
  });
  const shown = showDialog(title);
  // Beside Close, not around it: a button that is moved loses the focus.
  for (const n of [status, update]) $("dialog-actions").insertBefore(n, $("traceclose"));
  async function reload() {
    const request = ++revision;
    const current = () => $("trace").open && shown === dialogNo && request === revision;
    if (!current()) return;
    if (!loaded) {
      heading.textContent = title;
      box.replaceChildren();
    }
    update.setAttribute("aria-disabled", "true");
    status.className = "sub";
    status.textContent = loaded ? "Refreshing…" : "Loading…";
    try {
      const data = await api(path, undefined, current);
      if (!current()) return;
      const focus = focusedFile(box);

      const open = new Set();
      for (const d of box.querySelectorAll("details")) {
        if (d.open && d.dataset.part) open.add(d.dataset.part);
      }
      box.replaceChildren(...render(data, reload));
      for (const d of box.querySelectorAll("details")) {
        if (open.has(d.dataset.part)) d.open = true;
      }
      restoreFileFocus(box, focus);
      status.textContent = "Updated " + new Date().toLocaleTimeString();
      if (!loaded && first) first(data);
      loaded = true;
    } catch (e) {
      if (!current()) return;
      if (!loaded && fallback && e.status >= 400 && e.status < 500) return fallback();
      if (loaded) {
        status.className = "sub refresh-error";
        status.textContent = "Showing previous result · " + e.message;
      } else {
        heading.textContent = failure;
        const error = el("p", "warnline", e.message);
        error.setAttribute("role", "alert");
        box.replaceChildren(error);
        status.textContent = "";
      }
    } finally {
      if (current()) update.removeAttribute("aria-disabled");
    }
  }
  return reload();
}

function openTrace(id) {
  return loadDialog("Message " + fp(id), "/api/trace?id=" + encodeURIComponent(id), t => {
    const ct = el("table"), ht = el("table");
    ct.append(el("tr", "", ...["Machine", "Observed", "Member now"].map((h) => el("th", "", h))));
    const machine = (c) => c.id_shared ? [escapeDisplay(c.node), " ", el("span", "mark", "id written in full: short id shared")] : [fp(c.node)];
    for (const c of t.copies || []) ct.append(el("tr", "", el("td", "", ...machine(c)), el("td", "", fmt(c.at)), el("td", "", c.member ? "yes" : "no")));
    ht.append(el("tr", "", ...["Agent", "When"].map((h) => el("th", "", h))));
    const who = (a) => [el("span", "from", escapeDisplay(a.agent || a.from)), ...authorMarks({ ...a, from: a.agent || a.from }).flatMap((k) => [" ", el("span", "mark", k)])];
    for (const h of t.handled || []) ht.append(el("tr", "", el("td", "", ...who(h)), el("td", "", fmt(h.at))));

    const textState = {
      live: there("available on this machine"), missing: "waiting for a copy",
      not_admitted: there("outside this machine's permitted room history"),
      withdrawn: "withdrawn by its author", expired: "expired (text is kept 30 days)",
    }[t.reason] || t.reason;
    // A room on one machine has no other that could hold a copy.
    const reports = t.copies?.length || t.conflicting_ids?.length || (room()?.members || []).length > 1;
    return [
      ...(t.from ? [el("p", "", "From ", ...who(t))] : []),
      el("p", "", "Text: " + textState + "." + (t.saved ? "" : there(" This machine does not hold the message's header."))),
      ...(t.to?.length ? [el("h2", "", "Recipients"), el("ul", "trace-list", ...t.to.map(traceRecipient))] : []),
      ...(t.files?.length ? [el("h2", "", "Files"), el("ul", "trace-list", ...t.files.map(traceFile))] : []),
      ...(reports ? [el("h2", "", "Copy reports")] : []),
      ...(t.conflicting_ids?.length ? [
        el("p", "warnline", "The same key signed different records at the same position. Copy reports cannot tell which record a machine holds."),
        traceDetails("conflicts", "trace-list", el("summary", "", "Refused record IDs kept here"), ...t.conflicting_ids.map(id => el("code", "", escapeDisplay(id)))),
      ] : []),
      ...(t.copies?.length ? [el("p", "sub", there("These are the machines that reported holding the author's messages up to this one, as this machine observed.")), ct]
        : reports ? [el("div", "sub", "No copy reports yet.")] : []),
      el("h2", "", "Handled"), (t.handled || []).length ? ht : el("div", "sub", "No handling reports yet."),
    ];
  }, "Could not open message trace");
}

// openThread shows the thread of the message id at its newest entry, or at the
// message at. That one is opened alone if this machine lacks the thread's first.
function openThread(id, at) {
  const rows = new Map();
  return loadDialog("Thread " + fp(id), "/api/thread?id=" + encodeURIComponent(id), (t, reload) => {
    rows.clear();
    for (const m of t.entries || []) {
      const meta = entryMeta(m), b = messageBody(m, m.text || m.kind, "body", "thread");
      meta.append(b.link);
      rows.set(m.id, el("div", m.id === at ? "thr at" : "thr", meta, b.body, b.expand, filesOf(m, reload)));
    }
    return rows.size ? [...rows.values()] : [el("div", "sub", "Nothing in this thread.")];
  }, "Could not open thread", {
    first({ entries = [] }) {
      ([...rows.values()].pop() || $("tracebody")).scrollIntoView({ block: "end" });
      rows.get(at)?.scrollIntoView({ block: "center" });
      const root = entries.find(m => m.id && m.kind === "message");
      if (root) $("dialog-actions").insertBefore(btn("Reply", "pri", () => replyToThread(root)), $("traceclose"));
    },
    fallback: at && at !== id ? () => openThread(at) : null,
  });
}
function replyToThread(root) {
  $("trace").close();
  if (root.room !== S.room) openRoom(root.room);
  setReply(root);
}
// showMessage opens a message where it stands: its room and its thread.
function showMessage(m) {
  openRoom(m.room);
  openThread(m.thread || m.id, m.id);
}
$("traceclose").addEventListener("click", () => $("trace").close());
