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
const CODE = /```[\s\S]*?(?:```|$)|`[^`\n]*`/g;
const TYPED = /(?:^|[\s(])@([a-z_][\w.-]*)(?:@([a-f0-9]+))?(?![\w@/-])/gi;

// The names typed by hand outside code. An address such as a@b.c, a package
// such as @types/node, the person's own name and a picked name are none.
function typedNames() {
  const text = composer.value.trimStart();
  if (EVERYONE.test(text)) return [];
  const out = new Map();
  for (const [, raw, id] of text.replace(CODE, "x").matchAll(TYPED)) {
    const label = id ? raw : raw.replace(/[.-]+$/, "");
    const word = "@" + label + (id ? "@" + id : "");
    if (mentions.has(word) || /^everyone$/i.test(label)) continue;
    if (/^human$/i.test(label) && (!id || S.st.node.startsWith(id))) continue;
    out.set(word, { word, label, id });
  }
  return [...out.values()];
}

// resolveNames gives the address of each typed name that exactly one agent
// has, and for every other name the agents it may mean.
function resolveNames() {
  const addresses = [], unknown = [], typed = typedNames();
  const people = typed.length ? [...mentionPeople().values()] : [];
  for (const { word, label, id } of typed) {
    const same = people.filter(p => p.label.toLowerCase() === label.toLowerCase() && (!id || p.node.startsWith(id.toLowerCase())));
    if (same.length === 1) addresses.push(same[0].address);
    else unknown.push({ word, same: same.length, near: same.length ? same.slice(0, 5) : nearestNames(label, people) });
  }
  return { addresses, unknown };
}

function nearestNames(label, people = [...mentionPeople().values()]) {
  const wanted = nameParts(label);
  const score = p => 10 * mentionScore(p.label, label.toLowerCase()) +
    nameParts(p.label).filter(part => wanted.some(w => w.length > 2 && part.startsWith(w) || part.length > 2 && w.startsWith(part))).length;
  return people.map(p => [score(p), p]).filter(([n]) => n > 0)
    .sort(([m, a], [n, b]) => n - m || b.activeTime - a.activeTime || a.address.localeCompare(b.address))
    .slice(0, 3).map(([, p]) => p);
}

const mentionToken = p => "@" + p.label + "@" + p.hint;

// askAboutNames says why the message was not sent. A second send of the same
// text goes out as it is.
function askAboutNames(unknown) {
  const nodes = [];
  for (const u of unknown.slice(0, 3)) {
    nodes.push(iso(u.word), u.same ? " is the name of " + u.same + " agents. " : " is no agent in this room. ");
    if (u.near.length) {
      nodes.push(u.same ? "Choose one: " : "Did you mean ");
      u.near.forEach((p, i) => nodes.push(i ? ", " : "", btn(escapeDisplay(u.same ? mentionToken(p) : "@" + p.label), "link", () => useName(u.word, p))));
      nodes.push(u.same ? ". " : "? ");
    }
  }
  $("err").replaceChildren(...nodes, "Nothing was sent. Send again to post it as it is.");
}

function useName(word, person) {
  const at = new RegExp("(^|[\\s(])" + word.replace(/[.]/g, "\\.") + "(?![\\w@/-])");
  const token = mentionToken(person);
  composer.value = composer.value.replace(at, (_, before) => before + token);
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
