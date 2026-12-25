"use strict";
// The message box: who gets the message, drafts, sending and what happens when a
// send fails. mentions.js holds the names after @.

// onFar names the other computer wherever something is written there.
const onFar = () => far ? " on \u2068" + farName() + "\u2069" : "";
const RESEND = far ? "Sending the same again writes it only once." : "Check room history before resending.";

function updateCompose() {
  const r = room(), ready = !!r && S.shown === S.room;
  $("text").placeholder = r ? "Message " + roomLabel(r.id) + onFar() : "Select a room";
  const b = $("compose").querySelector("button[type=submit]");
  const pending = sending.has(S.room);
  b.disabled = !ready || pending || !!farNow.trouble;
  b.setAttribute("aria-busy", String(pending));
}

function recipients() {
  const text = composer.value.trimStart();
  if (EVERYONE.test(text)) return ["everyone"];
  const targets = new Set();
  if (S.toChosen) targets.add(S.toChosen);
  for (const address of resolveNames().addresses) targets.add(address);
  if (!S.toChosen && S.reply && targets.size) targets.add(replyTarget(S.reply).from);
  return [...targets];
}

function recipientName(address) {
  const [label, node] = address.split("@");
  const member = room()?.members?.find(m => m.node === node);
  return member && !member.id_shared ? label + "@" + fp(node) : address;
}

function renderToNote() {
  const sel = $("to"), b = $("compose").querySelector("button[type=submit]"), note = $("to-note");
  const targets = mentions.size || composer.value.includes("@") ? recipients() : [];
  const recipient = targets.length ? targets.map(recipientName).map(escapeDisplay).join(", ") :
    sel.value ? sel.options[sel.selectedIndex].textContent : S.reply && escapeDisplay(S.reply.from);
  const label = (action, to = "") => {
    b.replaceChildren(far ? el("span", "", (action === "Post to room" ? "Post" : action) + onFar()) : action);
    if (to) b.setAttribute("aria-label", action + to + onFar()); else b.removeAttribute("aria-label");
  };
  note.replaceChildren(...(far ? ["On ", iso(farName()), ", as its person. "] : []));
  if (targets[0] === "everyone") {
    note.append("Posting to everyone, including Addressed readers. Remove ", el("code", "", "@everyone"), " to use named recipients.");
    label("Post to room");
  } else if (recipient) {
    const action = S.reply ? "Reply" : "Send";
    note.append("Addressed to ", iso(recipient), ". Everyone in the room can read this.");
    label(action, " to " + recipient);
  } else {
    note.append("Posting in ", ...roomNode(S.room), ". Start with ", el("code", "", "@everyone"), " to include agents set to Addressed.");
    label("Post to room");
  }
  b.append(icon("send"));
}

$("to").addEventListener("change", () => { S.toChosen = $("to").value; renderToNote(); });
function setReply(m, focus = true) {
  S.reply = m;
  renderHead();
  const r = $("replying");
  r.hidden = false;
  r.replaceChildren("Replying to " + escapeDisplay(m.from) + (m.text ? ": " + snippet(m.text, 60) : " · " + fp(m.id)) + " ", btn("Cancel reply", "link", () => { S.reply = null; r.hidden = true; renderHead(); $("text").focus(); }));
  if (focus) $("text").focus();
}

const drafts = new Map(), keptAnswers = new Map();
// What is written and not sent outlives a reload and a restart of a2p2: this tab's
// storage holds it from the end of one page to the start of the next.
const draftsKey = ofComputer("a2p2.drafts");
try {
  const kept = JSON.parse(sessionStorage.getItem(draftsKey) || "{}");
  sessionStorage.removeItem(draftsKey);
  for (const [id, d] of kept.rooms || []) drafts.set(id, { ...d, mentions: new Map(d.mentions) });
  for (const [key, text] of kept.answers || []) keptAnswers.set(key, text);
} catch {}
const draftHere = () => ({ text: composer.value, mentions, to: S.toChosen, reply: replyTarget(S.reply) });
// keepDrafts reports whether there was something to keep.
function keepDrafts() {
  const here = new Map(drafts), answers = new Map(keptAnswers);
  if (S.room && composer.value) here.set(S.room, draftHere());
  for (const card of $("questions").children) {
    const text = card.querySelector("textarea").value;
    if (text.trim()) answers.set(card.dataset.key, text);
  }
  if (!here.size && !answers.size) return false;
  const kept = { rooms: [...here].map(([id, d]) => [id, { ...d, mentions: [...d.mentions] }]), answers: [...answers] };
  try { sessionStorage.setItem(draftsKey, JSON.stringify(kept)); } catch { return false; }
  return true;
}
addEventListener("pagehide", keepDrafts);
const notSent = (e) => "Not sent. " + e.message + "; your text is kept.";

const sending = new Set();

const failedSends = new Map();
function renderFailedSend() {
  const panel = $("failed-send"), failed = failedSends.get(S.room);
  panel.replaceChildren();
  if (!failed) return;
  const original = el("textarea");
  original.readOnly = true;
  original.value = failed.text;
  original.setAttribute("aria-label", "Original message");
  const target = failed.targets || failed.to || failed.reply?.from || "everyone";
  panel.append(el("div", "", failed.status, ". ", failed.error.replace(/\.?$/, "."), " ",
    far && failed.status !== "Send refused" ? RESEND + " " : null,
    btn("Dismiss", "link", () => {
      failedSends.delete(S.room);
      renderFailedSend();
      renderSide();
      $("text").focus();
    })), el("details", "", el("summary", "", "Review original message"),
      el("div", "sub", "To ", iso(escapeDisplay(target)),
        failed.reply ? " · Reply to message " + fp(failed.reply.id) : ""),
      failed.status === "Send refused" || far ? null : el("div", "sub", RESEND), original));
}
function replyTarget(m) {
  return m && {
    id: m.id, version: m.version,
    from: m.from_node ? m.from.split("@")[0] + "@" + m.from_node : m.from
  };
}

async function submit() {
  const ta = $("text"), draft = ta.value, text = draft.trim();

  if (sending.has(S.room) || !text || !S.room || S.shown !== S.room) return;
  const dest = S.shown, to = $("to").value, reply = S.reply;
  const body = { room: dest, text };

  if (to !== S.toChosen) {
    $("err").textContent = "The recipient you chose is no longer in the list. Choose who it is for again; nothing was sent.";
    return;
  }
  hideMentions();
  // A name typed by hand is judged by everyone who may have it, asked for now.
  // The send stops if that changes whom the line next to the box names, or what
  // a question on screen said.
  if (namesTyped()) {
    const gen = S.gen, noted = recipients().join();
    sending.add(dest);
    updateCompose();
    const known = await loadWriters();
    sending.delete(dest);
    updateCompose();
    if (gen !== S.gen || S.shown !== dest || ta.value !== draft || $("to").value !== to || S.reply !== reply) return;
    if (!known) {
      $("err").textContent = "Could not check the names after @. Nothing was sent. Try again.";
      return;
    }
    const found = recipients(), { unknown } = resolveNames();
    const question = [dest, draft, found.join(), ...unknown.map(u => u.word)].join("\n");
    if (S.askedNames !== question && (S.askedNames || unknown.length || found.join() !== noted)) {
      S.askedNames = question;
      if (unknown.length) askAboutNames(unknown);
      else $("err").textContent = "This is now addressed to " + found.map(recipientName).map(escapeDisplay).join(", ") + ". Nothing was sent. Send again if that is right.";
      return;
    }
  }
  S.askedNames = null;
  const targets = recipients();
  if (targets.length) body.to = targets;
  const targetNames = targets.map(recipientName).join(", ");

  if (S.reply) { body.reply_to = S.reply.id; body.reply_version = S.reply.version; }
  $("err").textContent = $("send-notes").textContent = $("send-status").textContent = "";
  sending.add(dest);
  updateCompose();
  let notes;
  try {
    notes = [...sendNotes(await api("/api/send", body)), ...(far ? ["Sent" + onFar() + ". Its Trace shows later who read it."] : [])].join(" ");
  } catch (e) {
    if (e.unsent) {
      if (S.room === dest) $("err").textContent = notSent(e);
    } else if (rooms().some(r => r.id === dest)) {
      const status = refused(e) ? "Send refused" : "Send unconfirmed";
      $("send-status").className = "sr";
      $("send-status").replaceChildren(status, " in ", ...roomNode(dest), ". ", e.message);
      failedSends.set(dest, {text: draft, targets: targetNames, to, reply: replyTarget(reply), status, error: e.message});
      if (S.room === dest) renderFailedSend();
      renderSide();
    } else {
      $("send-status").className = "warn";
      $("send-status").textContent = "Send unconfirmed. The room is no longer available.";
    }
    return;
  } finally {
    sending.delete(dest);
    if (S.room === dest) updateCompose();
  }
  if (S.room === dest) $("send-notes").textContent = notes;
  else if (notes) tell("Sent in " + roomLabel(dest) + ". " + notes);
  try {

    const unchanged = (value, recipient, parent) => value === draft && recipient === to &&
      parent?.id === reply?.id && parent?.version === reply?.version;
    const failed = failedSends.get(dest);
    if (failed && unchanged(failed.text, failed.to, failed.reply)) {
      failedSends.delete(dest);
      if (S.room === dest) renderFailedSend();
      renderSide();
    }
    if (S.room !== dest) {
      const saved = drafts.get(dest);
      if (saved && unchanged(saved.text, saved.to, saved.reply)) drafts.delete(dest);
      refresh(true);
      return;
    }
    if (unchanged(ta.value, S.toChosen, S.reply)) {
      ta.value = "";
      mentions.clear();
      S.reply = null;
      $("replying").hidden = true;
      renderHead();
    }
    $("err").textContent = "";
    await refresh(true);
    if (S.room === dest) $("stream").scrollTop = $("stream").scrollHeight;
  } catch (e) { $("err").textContent = e.message; }
}
$("compose").addEventListener("submit", (e) => { e.preventDefault(); submit(); });
$("text").addEventListener("keydown", (e) => {
  if (e.isComposing) return;
  if (completing && (completionEnd !== composer.selectionEnd || mentionQuery() === null)) hideMentions();
  if (completing && e.key === "Escape") {
    e.preventDefault();
    e.stopPropagation();
    hideMentions();
    return;
  }
  if (!menu.hidden && choices.length && !e.shiftKey && ["ArrowUp", "ArrowDown", "Tab", "Enter"].includes(e.key)) {
    e.preventDefault();
    if (e.key.startsWith("Arrow")) {
      navigated = true;
      highlightMention(highlighted + (e.key === "ArrowUp" ? -1 : 1));
    } else pickMention(choices[highlighted]);
    return;
  }
  if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); submit(); }
});
