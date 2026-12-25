"use strict";
// What needs a decision or a look: requests to approve, the permissions the person
// gave, and what was done under them.

function approvalLabel(r) {
  if (r.kind === "send_files") return "Approve send with files";
  switch (r.action) {
    case "admit": return "Approve member";
    case "admit_admin": return "Approve admin";
    case "remove": return "Approve removal";
    default: return "Approve request";
  }
}

function requestCreatedText(r) {
  const made = r.created && !String(r.created).startsWith("0001") ? fmt(r.created) : "";
  if (!made) return "";
  return (r.kind === "send_files" ? "Staged " : "Requested ") + ago(r.created) + " (" + made + ")";
}

function requestCard(r, row) {
  const files = r.kind === "send_files";
  const c = el("div", "qcard", el("div", "sub", "Request " + fp(r.id)),
    files ? el("div", "txt send", "Send " + plural((r.files || []).length, "file") + "?") : el("div", "txt", ...isolated(r.text)));
  c.tabIndex = -1;
  const created = requestCreatedText(r);
  const ageEl = created ? el("div", "sub", created) : null;
  const due = r.deadline && !String(r.deadline).startsWith("0001") ? (fmt(r.deadline) || escapedText(r.deadline)) : "";
  if (r.warning) c.append(el("div", "warnline", "Warning: ", ...isolated(r.warning)));
  if (files) {
    c.append(...sendTerms(r));
    if (ageEl) c.append(ageEl);
    if (due) c.append(el("div", "sub", "Expires " + due + ", declined unless approved"));
  } else {
    if (r.name && r.kind !== "network") c.append(el("div", "sub", NAME_NOTES[r.name_from] || NAME_NOTES[""]));
    if (ageEl) c.append(ageEl);
    if (due) c.append(el("div", "sub", "Invite expires " + due));
  }
  c.append(row);
  c.ageEl = ageEl;
  c.decisionRow = row;
  return c;
}

function refreshRequestAges() {
  const box = $("requests");
  const byId = new Map(S.requests.map((r) => [r.id, r]));
  for (const card of Array.from(box.children)) {
    const r = byId.get(card.dataset.id);
    if (!r || !card.ageEl) continue;
    const text = requestCreatedText(r);
    if (text && card.ageEl.textContent !== text) card.ageEl.textContent = text;
  }
}

const NAME_NOTES = {
  machine: "The machine chose its own name. Check its fingerprint.",
  admin: "The admin who signed the first entry chose this name. Check the fingerprint against the room's members.",
  here: there("The name was given on this machine. Check the fingerprint."),
  "": "Check the machine's fingerprint, not its name.",
};

// What a send with files sends, for whom and to whom. What a person cannot judge
// is under Details; the approval sends all of it back as it came.
function sendTerms(r) {
  const shown = el("dl", "terms"), more = el("dl", "terms");
  const row = (list, k, ...v) => list.append(el("dt", "", k), el("dd", "", ...v.map((x) => typeof x === "string" ? escapedText(x) : x)));
  const to = r.to || [];
  row(shown, "agent", r.agent || "");
  row(shown, "room", iso(escapeDisplay(r.room_label)));
  if (to.length === 1 && to[0] === "everyone") row(shown, "to", "everyone in the room (" + plural(r.members || 0, "member") + ")");
  else if (to.length) row(shown, "to", to.join(", "));
  else if (r.reply_to) row(shown, "to", r.reply_author || "the author of message " + fp(r.reply_to));
  if (r.reply_to) row(shown, "reply to", "message " + fp(r.reply_to));
  if (r.replaces) row(shown, "replaces", "message " + fp(r.replaces.id) + ": \"" + r.replaces.line + "\"",
    el("div", "sub", "the replacement keeps its recipients and has only the files listed here"));
  row(shown, "text", el("pre", "body", escapedText(r.body || r.text_line)));

  row(more, "request", ...isolated(r.text));
  row(more, "room id", r.room);
  if (r.reply_to) row(more, "reply to", r.reply_to);
  if (r.replaces) row(more, "replaces", r.replaces.id, r.replaces.version ? ", version " + r.replaces.version : "");
  (r.files || []).forEach((f, i) => {
    row(shown, "file " + (i + 1), el("div", "path", escapedText(f.path)),
      el("div", "sub", escapedText(f.name) + ", " + sizeText(f.size) + (f.kept ? ", kept from the message replaced" : "")),
      f.links > 1 && !f.kept ? el("div", "warnline", "It has " + f.links + " names on disk, so you may know it by another path.") : "");
    row(more, "file " + (i + 1) + " sha384", f.sha384);
  });
  row(more, "terms", r.terms || "");
  return [shown, el("details", "", el("summary", "", "Details"), more)];
}

const pendingDecisions = new Map();
function renderRequests() {
  const box = $("requests"), title = $("requests-title");
  title.hidden = !S.requests.length;
  title.textContent = "Requests (" + S.requests.length + ")";
  if (!S.requests.length && !box.firstChild) return;
  const focused = document.activeElement;
  const live = new Set(S.requests.map(r => r.id));
  const cards = new Map();
  for (const card of Array.from(box.children)) {
    if (live.has(card.dataset.id)) cards.set(card.dataset.id, card);
    else card.remove();
  }
  S.requests.forEach((r, index) => {
    const signature = JSON.stringify([r, S.risky.has(r.id)]);
    let card = cards.get(r.id);
    if (card?.requestSignature !== signature) {
      card?.remove();
      card = requestCard(r, decisionRow(r));
      card.dataset.id = r.id;
      card.requestSignature = signature;
    } else if (card.ageEl) {
      const text = requestCreatedText(r);
      if (text && card.ageEl.textContent !== text) card.ageEl.textContent = text;
    }
    if (box.children[index] !== card) box.insertBefore(card, box.children[index] || null);
    const pending = pendingDecisions.has(r.id);
    for (const b of card.decisionRow.querySelectorAll("button")) {
      if (b.disabled !== pending) b.disabled = pending;
    }
  });

  if (focused && focused !== document.activeElement && box.contains(focused)) focused.focus({ preventScroll: true });
}

function decisionRow(r) {
  const row = el("div", "row");
  if (far) {
    row.append(farHint("Decide this"));
    return row;
  }
  if (S.risky.has(r.id)) {

    row.append(el("div", "warnline", NOT_CAUGHT_UP),
      btn("Approve anyway, I accept this risk", "pri", () => decide(r, true, row, true), r.text),
      btn("Decline request", "", () => decide(r, false, row)));
  } else {
    const remove = r.action === "remove";
    row.append(
      btn(approvalLabel(r), remove ? "danger" : "pri", () => decide(r, true, row)),
      btn("Decline request", "", () => decide(r, false, row))
    );
  }
  return row;
}

const NOT_CAUGHT_UP = "This machine has not checked the room's log with another member since it started. " +
  "If it was restored from a backup, approving now can damage the room's admin record (two different entries " +
  "signed at one position, a fork). Approve again only if every other member is gone or you are sure this " +
  "machine holds the room's latest log.";
async function decide(r, approve, row, notCaughtUpOK) {
  if (pendingDecisions.has(r.id)) return;
  pendingDecisions.set(r.id, Infinity);
  for (const b of row.querySelectorAll("button")) b.disabled = true;
  try {

    const o = await api("/api/confirm", { id: r.id, approve, text: r.text, terms: r.terms || "", not_caught_up_ok: !!notCaughtUpOK });
    if (o.reason === "not_caught_up") {
      S.risky.add(r.id);
      S.outcome = "Request " + fp(r.id) + " is not decided: this machine has not caught up with the room. Read the warning below.";
    } else {
      S.risky.delete(r.id);
      S.outcome = "Request " + fp(r.id) + ": " + o.state + (o.reason ? " (" + o.reason + ")" : "");
    }
  } catch (e) { S.outcome = "Request " + fp(r.id) + " failed: " + e.message; }

  pendingDecisions.set(r.id, stateRequest);
  refresh(true);
}

function renderPermissions() {
  const ps = (S.st.permissions || []).filter((p) => p.new), sent = S.sent;
  const sig = JSON.stringify([ps, sent]);
  $("permissions").hidden = !ps.length && !sent.length;
  if (sig === S.sigs.p) return;
  S.sigs.p = sig;
  const files = sent.map((x) => {
    const parts = [];
    for (let i = 0; i < x.files.length; i++) {
      if (i > 0) parts.push(", ");
      parts.push(iso(escapeDisplay(x.files[i].name)), " (" + sizeText(x.files[i].size) + ")");
    }
    return el("div", "", iso(escapeDisplay(x.agent)), " sent ", ...parts, " to ", ...roomNode(x.room), " ", el("span", "sub", fmt(x.at)));
  });
  const card = files.length ? [el("div", "qcard", ...files)] : [];
  if (files.length) card[0].append(el("div", "row", btn("I have seen this", "", () => seenSent(sent, card[0]))));
  $("permission-list").replaceChildren(...card, ...ps.map((p) => {
    const card = el("div", "qcard", el("div", "", ...isolated(p.title)));
    for (const l of p.lines || []) card.append(el("div", "sub", ...isolated(l)));
    card.append(el("div", "row", btn("I have seen this", "", () => dismissPermission(p, card))));
    return card;
  }));
}
async function seenSent(sent, card) {
  try {
    await api("/api/sent/seen", { requests: sent.map((x) => x.request) });
    refresh(true);
  } catch (e) { card.append(el("div", "warnline", "Not marked as seen: " + e.message)); }
}
async function dismissPermission(p, card) {
  try {
    await api("/api/permission/dismiss", { id: p.id, rev: p.rev });
    refresh(true);
  } catch (e) { card.append(el("div", "warnline", "Not dismissed: " + e.message)); }
}
