"use strict";
// Names typed after @ in the message box: which agent each one means, and what
// the person is told when it means none or several (D206). app.js holds the
// completion menu and the send.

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
