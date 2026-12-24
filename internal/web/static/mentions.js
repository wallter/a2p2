"use strict";
// Names typed after @ in the message box: which agent each one means, and what
// the person is told when it means none or several (D206). composer.js holds the
// send.

let mentions = new Map(), writers = [], writersRequest = null, writersLoaded = -1;
let namesNoted = false;
let choices = [], highlighted = 0, completing = false, completionEnd = 0, navigated = false;
const composer = $("text"), menu = $("mentions");

function mentionScore(label, query) {
  const name = label.toLowerCase();
  if (!query) return 1;
  if (name === query) return 5;
  if (name.startsWith(query)) return 4;
  if (name.includes(query) || partsMatch(name, query)) return 3;
  let pos = 0;
  for (const char of query) {
    const next = name.indexOf(char, pos);
    if (next < 0) return 0;
    pos = next + char.length;
  }
  return 2;
}

// Everyone the message box can address, by full address.
function mentionPeople() {
  const people = new Map();
  const members = new Map((room()?.members || []).map(m => [m.node, m]));
  const localByLabel = new Map((S.st.agents || []).filter(a => a.label).map(a => [a.label, a]));
  function add(address, activity, inRoom) {
    const [label, node] = address.split("@");
    if (!label || !node || (node === S.st.node ? label === "human" : !members.has(node))) return;
    const old = people.get(address);
    const shared = members.get(node)?.id_shared || (node === S.st.node && S.st.id_shared);
    const local = node === S.st.node ? localByLabel.get(label) : null;
    const listening = !!(activity.listening ?? local?.listening ?? old?.listening);
    const seen = recent(activity) || 0;
    const roomTime = Math.max(inRoom ? seen : 0, old?.roomTime || 0);
    const activeTime = Math.max(roomTime, seen, local ? recent(local) : 0, old?.activeTime || 0);
    const idle = !!local && unused(local) && !listening && !roomTime;
    people.set(address, { idle, address, label, node, hint: shared ? node : fp(node), listening, watcher: local && watcherOf(local.id), roomTime, activeTime });
  }
  for (const w of writers) add(w.agent, w, true);
  for (const m of all()) {
    if (m.from && m.from_node) add(replyTarget(m).from, { last_seen: m.created }, true);
  }
  for (const a of S.st.agents || []) {
    if (a.label) add(a.label + "@" + S.st.node, a, false);
  }
  return people;
}

function mentionCandidates(query) {
  const people = mentionPeople(), here = new Set((S.st.agents || []).map(a => a.label));
  // An agent of this computer the short list leaves out is offered once its whole name is typed.
  const named = c => c.node === S.st.node && !here.has(c.label) && c.label.toLowerCase() === query;
  const active = [...people.values()].filter(c => named(c) || isActive({ label: c.label, listening: c.listening, last_active: c.activeTime }));
  const candidates = [...active, { label: "everyone", hint: "Addressed readers", roomTime: 0, activeTime: 0, listening: false }];
  for (const c of candidates) c.score = mentionScore(c.label, query);
  return candidates.filter(c => c.score).sort((a, b) =>
    b.score - a.score || Number(!a.address) - Number(!b.address) || Number(!!a.idle) - Number(!!b.idle) ||
    b.roomTime - a.roomTime || b.listening - a.listening || b.activeTime - a.activeTime ||
    a.label.localeCompare(b.label) || a.node.localeCompare(b.node));
}

function mentionQuery() {
  if (composer.selectionStart !== composer.selectionEnd) return null;
  if (/[\w@.-]/.test(composer.value.charAt(composer.selectionEnd))) return null;
  return /(?:^|\s)@([\w.-]*)$/.exec(composer.value.slice(0, composer.selectionStart))?.[1] ?? null;
}

function hideMentions() {
  completing = navigated = false;
  menu.hidden = true;
  choices = [];
  composer.removeAttribute("aria-activedescendant");
}

function highlightMention(index) {
  highlighted = (index + choices.length) % choices.length;
  Array.from(menu.children).forEach((row, i) => row.setAttribute("aria-selected", String(i === highlighted)));
  const row = menu.children[highlighted];
  composer.setAttribute("aria-activedescendant", row.id);
  row.scrollIntoView({ block: "nearest" });
}

function showMentions() {
  const query = mentionQuery();
  if (query === null || !S.room) return hideMentions();
  if (!completing) loadWriters();
  completionEnd = composer.selectionEnd;
  const selected = navigated && choices[highlighted];
  choices = mentionCandidates(query.toLowerCase());
  completing = true;
  if (!choices.length) {
    const near = nearestNames(query).map(p => "@" + escapeDisplay(p.label)).join(", ");
    const none = el("div", "mention sub", "No active agent matches @" + query + "." + (near ? " Nearest: " + near : ""));
    none.setAttribute("role", "option");
    none.setAttribute("aria-disabled", "true");
    menu.replaceChildren(none);
    menu.hidden = false;
    composer.removeAttribute("aria-activedescendant");
    return;
  }
  menu.replaceChildren(...choices.map((c, i) => {
    const row = el("div", "mention", iso("@" + escapeDisplay(c.label)),
      c.listening ? listeningMark(c.watcher, true) : c.idle ? el("span", "sub", "not active yet") : null, el("bdi", "sub", escapeDisplay(c.hint)));
    row.id = "mention-" + i;
    row.setAttribute("role", "option");
    row.addEventListener("mousedown", e => e.preventDefault());
    row.addEventListener("click", () => pickMention(c));
    return row;
  }));
  menu.hidden = false;
  highlightMention(Math.max(0, choices.findIndex(c => selected && selected.address === c.address)));
}

// loadWriters fetches the recent writers of the room, once at a time, and
// reports whether it could.
function loadWriters() {
  if (S.room) writersRequest ||= fetchWriters();
  return writersRequest;
}
async function fetchWriters() {
  const gen = S.gen, stop = new AbortController();
  const timer = setTimeout(() => stop.abort(new Error("no answer")), 10000);
  try {
    const list = await api("/api/writers?room=" + encodeURIComponent(S.room), undefined, undefined, stop.signal);
    if (gen !== S.gen) return false;
    writers = list;
    writersLoaded = gen;
    if (completing) showMentions();
    if (composer.value.includes("@")) renderToNote();
    return true;
  } catch (e) {
    if (gen === S.gen) $("err").textContent = "Could not load recent writers. Showing known agents and visible authors.";
    return false;
  } finally {
    clearTimeout(timer);
    if (gen === S.gen) writersRequest = null;
  }
}

function pickMention(c) {
  const query = mentionQuery();
  if (query === null || completionEnd !== composer.selectionEnd || !choices.includes(c)) return hideMentions();
  const valid = mentionCandidates(query.toLowerCase()).some(x => x.address === c.address && x.label === c.label);
  if (!valid) { showMentions(); return; }
  const end = composer.selectionStart, start = end - query.length - 1;
  const before = composer.value.slice(0, start), after = composer.value.slice(end);
  const token = c.address ? mentionToken(c) : "@everyone";
  mentions.set(token, c.address || "everyone");
  const prefix = c.address ? before + token + " " : token + " " + before.replace(/^@everyone\s+/, "");
  composer.value = prefix + after;
  composer.selectionStart = composer.selectionEnd = prefix.length;
  hideMentions();
  renderToNote();
  composer.focus();
}

composer.addEventListener("input", e => {
  const names = namesTyped();
  if (mentions.size || names || namesNoted) renderToNote();
  namesNoted = names;
  // A pasted name opens no menu, which is what loads the writers otherwise.
  if (names && writersLoaded !== S.gen) loadWriters();
  if (S.askedNames) { S.askedNames = null; $("err").textContent = ""; }
  if (e.isComposing) return hideMentions();
  navigated = false;
  showMentions();
});
composer.addEventListener("blur", hideMentions);
composer.addEventListener("click", showMentions);
composer.addEventListener("keyup", e => {
  if (!e.isComposing && ["ArrowLeft", "ArrowRight", "Home", "End"].includes(e.key)) showMentions();
});

const nameParts = s => s.toLowerCase().split(/[-_.]+/).filter(Boolean);

// Every part of the query starts another part of the label, in any order, so
// that claude-ga finds game-claude. The longest part chooses first, since a
// shorter one fits wherever it does or competes for other parts.
function partsMatch(label, query) {
  const parts = nameParts(label), wanted = nameParts(query).sort((a, b) => b.length - a.length);
  return wanted.length > 0 && wanted.every(w => {
    const i = parts.findIndex(p => p.startsWith(w));
    if (i < 0) return false;
    parts.splice(i, 1);
    return true;
  });
}

const EVERYONE = /^@everyone(?![\w@-])(?:$|[\s\p{P}])/iu;
const CODE = /(`{3,})[\s\S]*?(?:\1`*|$)|`[^`\n]*`/g;
const NAME = /(^|[\s(])@(\w[\w.-]*)(?:@(\w+))?(?![\w@/-]|\.\w)/gi;

// The names after @ in the message box, in order, with their place in the text.
// Those chosen from the menu or a suggestion have an address. Code, a mail
// address, a package such as @types/node and the person's own name hold none.
function mentionTokens() {
  const text = composer.value, all = EVERYONE.test(text.trimStart()), out = [];
  for (const m of text.replace(CODE, c => "x".repeat(c.length)).matchAll(NAME)) {
    const id = m[3], label = id ? m[2] : m[2].replace(/[.-]+$/, "");
    const word = "@" + label + (id ? "@" + id : ""), start = m.index + m[1].length;
    const address = mentions.get(word);
    if (!id && /^everyone$/i.test(label) || !address && all) continue;
    if (!address && /^human$/i.test(label) && (!id || S.st.node.startsWith(id))) continue;
    out.push({ word, label, id, start, end: start + word.length, address });
  }
  return out;
}
const namesTyped = () => mentionTokens().some(t => !t.address);

// resolveNames gives the address of each name that was chosen or that exactly
// one agent has, and the names that no agent has, or several. A machine ID
// counts from eight digits. @5pm is no question to the person.
function resolveNames() {
  const addresses = [], unknown = new Map(), tokens = mentionTokens();
  const people = tokens.some(t => !t.address) ? [...mentionPeople().values()] : [];
  for (const { word, label, id, address } of tokens) {
    if (address) { addresses.push(address); continue; }
    const same = people.filter(p => p.label.toLowerCase() === label.toLowerCase() &&
      (!id || id.length >= 8 && p.node.startsWith(id.toLowerCase())));
    if (same.length === 1) addresses.push(same[0].address);
    else if (same.length || id || !/^\d/.test(label)) unknown.set(word, { word, label, same });
  }
  return { addresses, unknown: [...unknown.values()] };
}

function nearestNames(label) {
  const wanted = nameParts(label);
  const score = p => 10 * mentionScore(p.label, label.toLowerCase()) +
    nameParts(p.label).filter(part => wanted.some(w => w.length > 2 && part.startsWith(w) || part.length > 2 && w.startsWith(part))).length;
  return [...mentionPeople().values()].map(p => [score(p), p]).filter(([n]) => n > 0)
    .sort(([m, a], [n, b]) => n - m || b.activeTime - a.activeTime || a.address.localeCompare(b.address))
    .slice(0, 3).map(([, p]) => p);
}

const mentionToken = p => "@" + p.label + "@" + p.hint;

// askAboutNames says why the message was not sent. A second send of the same
// text goes out as it is.
function askAboutNames(unknown) {
  const nodes = [];
  for (const u of unknown.slice(0, 3)) {
    const several = u.same.length > 0, near = several ? u.same.slice(0, 5) : nearestNames(u.label);
    nodes.push(iso(u.word), several ? " is the name of " + u.same.length + " agents. " : " is no agent in this room. ");
    if (!near.length) continue;
    nodes.push(several ? "Choose one: " : "Did you mean ");
    near.forEach((p, i) => nodes.push(i ? ", " : "", btn(escapeDisplay(several || near.some(o => o !== p && o.label === p.label) ? mentionToken(p) : "@" + p.label), "link", () => useName(u.word, p))));
    nodes.push(several ? ". " : "? ");
  }
  $("err").replaceChildren(...nodes, "Nothing was sent. Send again to post it as it is.");
}

function useName(word, person) {
  const token = mentionToken(person);
  for (const t of mentionTokens().filter(t => t.word === word).reverse()) {
    composer.value = composer.value.slice(0, t.start) + token + composer.value.slice(t.end);
  }
  mentions.set(token, person.address);
  S.askedNames = null;
  $("err").textContent = "";
  renderToNote();
  composer.focus();
}

// The addressees on this machine that may not be there to read: those that
// registered and never used a2p2, unless something listens for them or they
// wrote a message shown here, and those that the state leaves out as not active.
function absentAmong(addresses) {
  const wrote = label => all().some(m => m.from_node === S.st.node && m.from?.split("@")[0] === label);
  const out = [];
  for (const address of addresses) {
    const [label, node] = address.split("@");
    if (node !== S.st.node || label === "human") continue;
    const a = (S.st.agents || []).find(a => a.label === label);
    if (!a) out.push([label, "lately"]);
    else if (unused(a) && !a.listening && !wrote(label)) out.push([label, "yet"]);
  }
  return out;
}
