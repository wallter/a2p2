// Runs static/app.js in Node against a real a2p2 web handler.
//
//   node page_harness.js INDEX_HTML APP_JS BASE_URL TOKEN ROOM_ID [PROBE_JSON]
//
// With PROBE_JSON it also runs escapeScenario (below).
//
// Node has no DOM, so a small stand-in supplies the parts app.js uses. Its
// elements are built from INDEX_HTML: an id the HTML does not define is null
// from getElementById, as in a browser, and the page's script tag must name
// /app.js. It keeps what the script draws as text; it does not lay anything
// out, run CSS or fire events by itself. Every call to the server is real:
// fetch goes to BASE_URL with the token, so the data has the shape the daemon
// sends. After the first refresh it drives one scenario by calling the
// listeners the script registered: open ROOM_ID, choose an author as the
// recipient, reload with that author gone from the history, and submit.
// Prints one JSON object on stdout with what the test asserts on.
"use strict";
const fs = require("fs");
const vm = require("vm");
const [htmlPath, appPath, base, token, roomId, probePath] = process.argv.slice(2);
const errors = [];

class Text {
  constructor(s) { this.nodeType = 3; this.data = s; this.parentNode = null; }
  get textContent() { return this.data; }
}
class Element {
  constructor(tag) {
    this.nodeType = 1; this.tagName = String(tag).toUpperCase(); this.children = [];
    this.parentNode = null; this.dataset = {}; this.attrs = {}; this.listeners = {};
    this.className = ""; this.hidden = false; this.disabled = false; this.open = false;
    this.title = ""; this.type = ""; this.id = ""; this.scrollTop = 0; this.scrollHeight = 0;
    this.placeholder = ""; this.style = {};
    this._value = "";
    const flags = new Set();
    this.classList = { add: k => flags.add(k), remove: k => flags.delete(k),
      toggle: (k, on) => on ? flags.add(k) : flags.delete(k), contains: k => flags.has(k) };
  }
  getBoundingClientRect() {
    if (spec && spec.offscreen && this.id !== "stream") return {top: 5000, bottom: 5100, height: 100};
    return {top: 0, bottom: 100, height: 100};
  }
  get value() { return this._value; }
  set value(v) { this._value = v; }
  _adopt(k) {
    if (!k.nodeType) return new Text(String(k));
    if (k.parentNode) k.parentNode.children = k.parentNode.children.filter((c) => c !== k);
    k.parentNode = this;
    return k;
  }
  append(...kids) { for (const k of kids) { const a = this._adopt(k); this.children.push(a); } this._changed(); }
  insertBefore(k, ref) {
    if (!ref) return this.appendChild(k);
    const child = this._adopt(k);
    this.children.splice(this.children.indexOf(ref), 0, child);
    return child;
  }
  appendChild(k) { this.append(k); return k; }
  replaceChildren(...kids) {
    for (const child of this.children) child.parentNode = null;
    this.children = [];
    this.append(...kids);
  }
  _changed() {}
  remove() { if (this.parentNode) this.parentNode.children = this.parentNode.children.filter((c) => c !== this); this.parentNode = null; }
  replaceWith(n) {
    const p = this.parentNode;
    if (!p) return;
    const i = p.children.indexOf(this);
    const k = p._adopt(n); // adopting detaches n from where it was
    p.children.splice(p.children.indexOf(this), 1, k);
    this.parentNode = null;
  }
  get firstChild() { return this.children[0] || null; }
  get textContent() { return this.children.map((c) => c.textContent).join(""); }
  set textContent(s) { this.children = s === "" ? [] : [new Text(String(s))]; this._changed(); }
  contains(o) { for (let n = o; n; n = n.parentNode) if (n === this) return true; return false; }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; }
  removeAttribute(k) { delete this.attrs[k]; }
  addEventListener(ev, fn) { (this.listeners[ev] = this.listeners[ev] || []).push(fn); }
  removeEventListener() {}
  click() { this.dispatch("click"); }
  focus() {} blur() {} scrollIntoView() {} showModal() { this.open = true; } close() { this.open = false; }
  _all(f, out = []) { for (const c of this.children) if (c.nodeType === 1) { if (f(c)) out.push(c); c._all(f, out); } return out; }
  querySelectorAll(sel) {
    // tag, .class, tag.class or tag[attr=value]: all the script uses. Anything else is an error.
    const m = /^([a-z0-9]*)(?:\.([\w-]+))?(?:\[(\w+)=([^\]]+)\])?$/.exec(sel);
    if (!m) throw new Error("harness: unsupported selector " + sel);
    return this._all((c) => (!m[1] || c.tagName === m[1].toUpperCase()) &&
      (!m[2] || c.className.split(/\s+/).includes(m[2])) &&
      (!m[3] || (c.attrs[m[3]] ?? c[m[3]]) === m[4]));
  }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
  dispatch(ev, extra) {
    const e = Object.assign({ type: ev, preventDefault() {}, stopPropagation() {}, target: this }, extra);
    for (const fn of this.listeners[ev] || []) fn(e);
  }
}
class Option extends Element {
  constructor() { super("option"); this._v = null; }
  get value() { return this._v !== null ? this._v : this.textContent; }
  set value(v) { this._v = String(v); }
}
// A select as a browser has it: the first option is selected when there is
// none; setting a value no option has selects nothing, and value is then "".
class Select extends Element {
  constructor() { super("select"); this._idx = -1; this._cleared = false; }
  get options() { return this.children.filter((c) => c.tagName === "OPTION"); }
  _changed() { if (this._idx < 0 && !this._cleared && this.options.length) this._idx = 0; }
  replaceChildren(...kids) { this.children = []; this._idx = -1; this._cleared = false; this.append(...kids); }
  get value() { const o = this.options[this._idx]; return o ? o.value : ""; }
  set value(v) { this._idx = this.options.findIndex((o) => o.value === v); this._cleared = this._idx < 0; }
  get selectedIndex() { return this._idx; }
}
const make = (tag) => (tag === "select" ? new Select() : tag === "option" ? new Option() : new Element(tag));

// ---- the page's own structure, from index.html ----
const html = fs.readFileSync(htmlPath, "utf8");
const byId = new Map();
const root = new Element("html");
const scripts = [];
{
  const VOID = new Set(["meta", "link", "input", "br", "img", "hr"]);
  const tok = /<!--[\s\S]*?-->|<!doctype[^>]*>|<\/(\w+)\s*>|<(\w+)((?:\s+[^\s=>\/]+(?:=(?:"[^"]*"|'[^']*'|[^\s>]+))?)*)\s*\/?>|([^<]+)/gi;
  const stack = [root];
  let m;
  while ((m = tok.exec(html))) {
    if (m[1]) { const t = m[1].toLowerCase(); while (stack.length > 1 && stack.pop().tagName.toLowerCase() !== t); continue; }
    if (m[4] !== undefined) { if (m[4].trim()) stack[stack.length - 1].append(new Text(m[4].replace(/\s+/g, " "))); continue; }
    if (!m[2]) continue;
    const tag = m[2].toLowerCase(), e = make(tag);
    for (const a of m[3].matchAll(/([^\s=]+)(?:=(?:"([^"]*)"|'([^']*)'|([^\s>]+)))?/g)) {
      const v = a[2] ?? a[3] ?? a[4] ?? "";
      e.attrs[a[1]] = v;
      if (a[1] === "id") { e.id = v; byId.set(v, e); }
      if (a[1] === "class") e.className = v;
      if (a[1] === "checked") e.checked = true;
      if (a[1] === "hidden") e.hidden = true;
      if (a[1] === "type") e.type = v;
    }
    if (tag === "script" && e.attrs.src) scripts.push(e.attrs.src);
    stack[stack.length - 1].append(e);
    if (!VOID.has(tag) && !/\/>$/.test(m[0])) stack.push(e);
  }
}
if (!scripts.includes("/app.js") || !scripts.includes("/markdown.js")) errors.push("index.html has no <script src=\"/app.js\"> and <script src=\"/markdown.js\">");
const posts = [];
const calls = []; // every POST the page made: {path, body}
let dropHistory = false;
// NEEDS_SPEC (JSON) drives needsScenario: see there.
const spec = process.env.NEEDS_SPEC_FILE ? JSON.parse(fs.readFileSync(process.env.NEEDS_SPEC_FILE, "utf8")) :
  process.env.NEEDS_SPEC ? JSON.parse(process.env.NEEDS_SPEC) : null;
let paused = false, holdSend = null, releaseSend = null, pauseEnded = null;
const failures = new Map(); // id -> how many acks were failed
let seenLost = false;
let readRoomActive = 0, readRoomMaxConcurrent = 0, readRoomDelayed = false;
let inReadRoomScenario = false, abortedCheckRun = false, switchTriggered = false;
const pauseDone = new Promise((r) => { pauseEnded = r; });
const stdinLine = () => new Promise((r) => { process.stdin.once("data", r); });
const stored = new Map(); // sessionStorage
const intervals = []; // what the script registered with setInterval
const document = {
  activeElement: null,
  body: root.querySelector("body") || new Element("body"),
  getElementById: (id) => byId.get(id) || null,
  createElement: (t) => make(String(t).toLowerCase()),
  createElementNS: (_, t) => make(t),
  createTextNode: (s) => new Text(s),
  querySelector: (sel) => root.querySelector(sel),
  listeners: {},
  addEventListener: Element.prototype.addEventListener,
  dispatch: Element.prototype.dispatch,
};
const $ = (id) => { const e = document.getElementById(id); if (!e) throw new Error("index.html has no id " + id); return e; };

// Calls to the server in flight, to the end of their bodies. settle waits
// for none to be, so a step ends when the page has finished what it started,
// however slow the machine, and not after a time chosen for a fast one.
let inflight = 0;
function tracked(p) {
  inflight++;
  return p.then(async (r) => {
    // Read the body here so that the call ends only when the page can have it.
    const body = [101, 204, 205, 304].includes(r.status) ? null : await r.arrayBuffer();
    return new Response(body, { status: r.status, statusText: r.statusText, headers: r.headers });
  }).finally(() => { inflight--; });
}

const win = {
  innerHeight: 800,
  document,
  location: { hash: "#" + encodeURIComponent(token), pathname: "/", search: "" },
  history: { replaceState() {} },
  // The tab's storage starts empty, as a new tab's does.
  sessionStorage: { getItem: (k) => (stored.has(k) ? stored.get(k) : null), setItem: (k, v) => stored.set(k, String(v)), removeItem: (k) => stored.delete(k) },
  matchMedia: () => ({ matches: true, addEventListener() {} }),
  requestAnimationFrame: (f) => setTimeout(f, 0),
  fetch: async (p, o) => {
    const path = String(p);
    if (o && o.method === "POST") calls.push({ path, body: JSON.parse(o.body || "null") });
    if (spec && o && o.method === "POST" && path === "/api/send" && (holdSend || spec.failSend)) {
      if (holdSend) await holdSend;
      // The reply is refused by the daemon (a room it does not have).
      if (spec.failSend) o = { ...o, body: JSON.stringify({ ...JSON.parse(o.body), room: "zzzz" }) };
    }
    if (spec && o && o.method === "POST" && path === "/api/ack") {
      // Held once, so that the test can change the room while the press is under way.
      if (spec.pause && !paused) {
        paused = true;
        // The held reply ends (it fails) while the press waits for this report.
        if (spec.releaseOnPause && releaseSend) {
          // wait for the page's own event: the held reply has ended and its card is free again
          const busyBefore = inPage("answering.size");
          releaseSend();
          for (let n = 0; inPage("answering.size") >= busyBefore; n++) {
            if (n > 1000) { errors.push("the held reply did not end"); break; }
            await sleep(5);
          }
        }
        process.stdout.write("PAUSE\n"); await stdinLine();
        // refreshPaused: the page sees the change while the report is still held.
        if (spec.refreshPaused) { inPage("refresh(true)"); await idle("a refresh during the press"); }
        pauseEnded(); }
      // failId: the report of this message fails like a dropped connection, failTimes times (default 1).
      if (spec.failId && JSON.parse(o.body).id === spec.failId && (failures.get(spec.failId) || 0) < (spec.failTimes || 1)) {
        failures.set(spec.failId, (failures.get(spec.failId) || 0) + 1);
        throw new Error("network down");
      }
      // refuseId: the daemon refuses it for good (an id it does not know).
      if (spec.refuseId && JSON.parse(o.body).id === spec.refuseId) o = { ...o, body: JSON.stringify({ id: "zzzzzzzz" }) };
    }
    // A browser sends the page's Origin with every POST; Node does not.
    if (o && o.method === "POST") o = { ...o, headers: { ...o.headers, Origin: new URL(base).origin } };
    if (spec?.badReceipt && path === "/api/send") {
      const r = await tracked(fetch(new URL(path, base), o));
      const receipt = await r.json();
      if (!r.ok) throw new Error("expected a successful send");
      if (spec.badReceipt === "missing") delete receipt.id;
      if (spec.badReceipt === "short") receipt.id = receipt.id.slice(0, 12);
      if (spec.badReceipt === "invalid") receipt.id = "z".repeat(64);
      if (spec.badReceipt === "uppercase") receipt.id = "A".repeat(64);
      if (spec.badReceipt === "room") receipt.room = "r_" + "0".repeat(32);
      const body = spec.badReceipt === "truncated" ? '{"id":' : JSON.stringify(receipt);
      return new Response(body, { status: r.status, headers: { "A2P2-Run": r.headers.get("A2P2-Run") } });
    }
    if (spec && path === "/api/seen" && spec.failSeenAt && calls.filter((c) => c.path === "/api/seen").length === spec.failSeenAt) {
      const run = (await tracked(fetch(new URL("/api/state", base), { headers: o.headers }))).headers.get("A2P2-Run");
      return new Response(JSON.stringify({ error: "disk full" }), { status: 500, headers: { "A2P2-Run": run } });
    }
    if (spec && path === "/api/seen" && spec.refuseSeen) {
      const results = JSON.parse(o.body).entries.map((x) => ({ key: x.key, ok: false }));
      const run = (await tracked(fetch(new URL("/api/state", base), { headers: o.headers }))).headers.get("A2P2-Run");
      return new Response(JSON.stringify({ results }), { status: 200, headers: { "A2P2-Run": run } });
    }
    if (spec && path === "/api/seen" && spec.loseSeen && !seenLost) {
      seenLost = true;
      if (spec.loseSeen === "before") throw new Error("network down");
      const r = await tracked(fetch(new URL(path, base), o));
      if (spec.loseSeen === "after") throw new Error("network down");
      const { key } = JSON.parse(o.body).entries[0];
      const body = spec.loseSeen === "truncated" ? '{"results":[' : JSON.stringify({ results: [{ key }] });
      return new Response(body, { status: r.status, headers: r.headers });
    }
    if (o && o.method === "POST" && path.startsWith("/api/send")) posts.push(JSON.parse(o.body));
    // editBeforeAnswer: the message is sent, and before the page hears so the test edits what it replied to.
    // The send counts as in flight through the pause, or idle would end before the page hears.
    if (spec && spec.editBeforeAnswer && path === "/api/send") {
      return tracked(fetch(new URL(path, base), o).then(async (r) => {
        process.stdout.write("PAUSE\n"); await stdinLine();
        await inPage("refresh(true)");
        return r;
      }));
    }
    // asksLater: from the pause on, the daemon lists this reply as a question, at the same version.
    if (spec && spec.asksLater && paused && (path === "/api/state" || path.startsWith("/api/state?room="))) {
      return tracked(fetch(new URL(path, base), o).then(async (r) => {
        const d = await r.json(), h = new Headers(r.headers), is = (m) => m.id === spec.asksLater;
        h.delete("content-length");
        d.questions = d.questions.concat(d.replies.filter(is));
        d.replies = d.replies.filter((m) => !is(m));
        return new Response(JSON.stringify(d), { status: r.status, headers: h });
      }));
    }
    // missThread: this machine does not hold the first message of this thread.
    if (spec && spec.missThread && path === "/api/thread?id=" + spec.missThread) return tracked(fetch(new URL("/api/thread?id=" + "f".repeat(64), base), o));
    if (dropHistory && path.startsWith("/api/state?room=")) {
      return tracked(fetch(new URL(path, base), o).then(async r => {
        const h = new Headers(r.headers);
        h.delete("content-length");
        return new Response(JSON.stringify({ ...await r.json(), history_version: "empty" }), { status: r.status, headers: h });
      }));
    }
    // The daemon's own answer, emptied: its headers (the run) are kept.
    if (dropHistory && path.startsWith("/api/history")) {
      return tracked(fetch(new URL(path, base), o).then((r) => {
        const h = new Headers(r.headers);
        h.delete("content-length");
        return new Response(JSON.stringify({ entries: [] }), { status: r.status, headers: h });
      }));
    }
    if (inReadRoomScenario && spec && spec.switchDuringCheckRun && path === "/api/state?check=1" && !switchTriggered) {
      switchTriggered = true;
      return tracked(new Promise((resolve, reject) => {
        if (o && o.signal) {
          o.signal.addEventListener("abort", () => {
            abortedCheckRun = true;
            reject(o.signal.reason || new Error("aborted"));
          });
        } else {
          reject(new Error("missing abort signal on checkRun"));
          return;
        }
        queueMicrotask(() => {
          inPage("switchTo(" + JSON.stringify(spec.switchDuringCheckRun) + "); refresh(true);");
        });
      }));
    }
    if (spec && (spec.pollDuring || spec.clickDuringRefresh) && (path.startsWith("/api/state?room=") || path === "/api/seen")) {
      readRoomActive++;
      if (readRoomActive > readRoomMaxConcurrent) readRoomMaxConcurrent = readRoomActive;
      const delayFirst = !readRoomDelayed && path.startsWith("/api/state?room=");
      if (delayFirst) readRoomDelayed = true;
      return tracked((async () => {
        try {
          if (delayFirst) await new Promise((r) => setTimeout(r, 30));
          return await fetch(new URL(path, base), o);
        } finally {
          readRoomActive--;
        }
      })());
    }
    return tracked(fetch(new URL(path, base), o));
  },
  // the script's own polling is not started; the scenario calls refresh, or runs what was registered
  setInterval: (fn, ms) => { intervals.push({ fn, ms }); return 0; },
  setTimeout, clearTimeout, AbortController, console, Date, JSON, Promise, Set, Map, Math, URL,
  Error, String, Number, Array, Object, RegExp, Boolean, isNaN, parseInt,
  encodeURIComponent, decodeURIComponent,
};
win.window = win;
process.on("uncaughtException", (e) => errors.push("uncaught: " + e.message));
process.on("unhandledRejection", (e) => errors.push("unhandled: " + (e && e.message)));

const preferences = new Map(roomId === "updates-default" ? [] : [["a2p2.updatesCollapsed", "true"]]);
if (!base && (roomId === "updates" || roomId === "updates-default" || roomId === "sidebar")) win.localStorage = {
  getItem: (k) => preferences.has(k) ? preferences.get(k) : null,
  setItem: (k, v) => preferences.set(k, String(v)),
};
const ctx = vm.createContext(win);
const inPage = (src) => vm.runInContext(src, ctx);
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
// Waits for the page to finish what it started: no refresh running and no
// call to the server in flight, seen twice in a row (the work between two
// calls is microtasks, which end before a timer fires). The deadline is for
// a hang only: it is an error, never a normal end.
async function idle(what) {
  const deadline = Date.now() + 120000;
  await sleep(0);
  for (let quiet = 0; quiet < 2;) {
    if (Date.now() > deadline) { errors.push("deadline: " + what + " did not finish in 120 seconds"); return false; }
    await sleep(10);
    quiet = !inPage("busy") && inflight === 0 ? quiet + 1 : 0;
  }
  return true;
}

// escapeScenario runs with PROBE_JSON, a JSON object: strings, an array
// of strings, and sentences, an array of sentences the daemon wrote with
// node.Isolate. It writes the page's escapeDisplay, escapeText,
// displayHidden, escapeChoice, choiceHidden and drawnLabel of each
// string, and whether its escapeDisplay is in NFC; how the
// page draws each sentence (its text, and the text of each bdi element);
// the bdi elements of each request card's text and of the line that says
// who asked the first question;
// what the "Needs you" section shows for each question; and the posts
// made by clicking each choice, the ones the page shows escaped first.
async function escapeScenario(out) {
  const probe = JSON.parse(fs.readFileSync(probePath, "utf8"));
  const fns = ["escapeDisplay", "escapeText", "displayHidden", "escapeChoice", "choiceHidden", "drawnLabel"].map(inPage);
  // and whether the label as escaped is already in NFC, which drawnLabel
  // normalises to and display.LabelKey does not
  const nfc = (s) => { const e = fns[0](s); return e.normalize("NFC") === e; };
  out.probe = probe.strings.map((s) => fns.map((f) => f(s)).concat([nfc(s)]));
  const isolated = inPage("isolated");
  out.sentences = probe.sentences.map((s) => {
    const parts = isolated(s);
    return { text: parts.map((p) => (p.nodeType ? p.textContent : p)).join(""),
      bdi: parts.filter((p) => p.nodeType && p.tagName === "BDI").map((p) => p.textContent) };
  });
  out.bdi = $("rooms").querySelectorAll("bdi").map((b) => b.textContent);
  out.requestBDI = $("requests").querySelectorAll("div.txt").map((t) => t.querySelectorAll("bdi").map((b) => b.textContent));
  out.requestTexts = $("requests").children.map((card) => card.textContent);
  const asked = $("questions").children[0] && $("questions").children[0].querySelector("div.sub");
  out.questionBDI = asked ? asked.querySelectorAll("bdi").map((b) => b.textContent) : [];
  out.questionsTitleHidden = $("questions-title").hidden;
  out.nodeOpen = $("node").textContent; // the details of the room opened
  out.questions = $("questions").children.map((card) => ({
    cls: card.className, text: card.textContent,
    choices: card.querySelectorAll("button.choice").map((b) => b.textContent),
    primary: card.querySelectorAll("button.pri").length,
  }));
  out.clicks = [];
  const card = $("questions").children[0];
  if (!card) return;
  const buttons = card.querySelectorAll("button.choice");
  buttons.sort((a, b) => Number(!a.textContent.includes("\\u{")) - Number(!b.textContent.includes("\\u{")));
  for (const b of buttons) {
    posts.length = 0;
    b.dispatch("click");
    await idle("a choice");
    // The stand-in has no isConnected, so the page writes the error to the
    // outcome line instead of the card.
    out.clicks.push({ label: b.textContent, posts: posts.slice(),
      error: card.querySelector("div.question-error").textContent || $("outcome").textContent });
    // The outcome line is drawn again for the next click, even with the same text.
    inPage("S.outcome = ''; S.sigs.n = ''");
    $("outcome").textContent = "";
    if (posts.length) break;
  }
}

// needsScenario presses "Mark all handled without replying" and writes what
// the page drew before and after, and the calls it made. spec: draft (text
// of a question whose input gets a draft), replying (text of a question
// whose reply is held in flight, its input emptied), failId (an ack of this
// message id fails), pause (hold the first ack and print PAUSE; the test
// changes the room and writes a line to stdin).
async function needsScenario(out) {
  const cards = () => $("questions").children;
  const card = (t) => cards().find((c) => c.textContent.includes(t));
  const texts = () => cards().map((c) => c.querySelector("div.txt").textContent);
  const n = out.needs = { before: { title: $("questions-title").hidden, button: $("mark-all").hidden, label: $("mark-all").textContent,
    note: $("questions-note").hidden ? "" : $("questions-note").textContent, cards: texts(), requests: $("requests").children.length } };
  if (spec.keys) {
    // Enter sends, Shift+Enter and Enter during IME composition do not; the box grows with its text.
    const c = card(spec.keys), ta = c.querySelector("textarea");
    n.keys = { tag: ta.tagName, sent: [] };
    const press = async (extra) => {
      calls.length = 0;
      ta.dispatch("keydown", Object.assign({ key: "Enter", shiftKey: false, isComposing: false }, extra));
      await idle("a key");
      n.keys.sent.push(calls.filter((x) => x.path === "/api/send").map((x) => x.body.text));
    };
    ta.value = "line one\nline two";
    await press({ shiftKey: true });
    await press({ isComposing: true });
    ta.scrollHeight = 123;
    ta.dispatch("input");
    n.keys.height = ta.style.height;
    await press({});
    n.keys.after = texts();
    n.keys.draft = card(spec.keys)?.querySelector("textarea").value;
    n.paths = calls.map(x => x.path);
    n.outcomeAtEnd = $("outcome").textContent;
    return;
  }
  if (spec.draft) card(spec.draft).querySelector("textarea").value = "half a reply";
  if (spec.replying) {
    const c = card(spec.replying);
    holdSend = new Promise((r) => { n.release = r; releaseSend = r; });
    c.querySelector("textarea").value = "my reply";
    c.querySelectorAll("button").find((b) => b.textContent === "Send reply").dispatch("click");
    c.querySelector("textarea").value = "";
    await sleep(50);
  }
  calls.length = 0;
  if (spec.oldState) {
    // Take the snapshot now. Deliver it only after the report failed.
    const fetchPage = win.fetch;
    win.fetch = async (...args) => {
      win.fetch = fetchPage;
      const state = await fetchPage(...args);
      await inPage("dismissAll()");
      return state;
    };
    await inPage("refresh(true)");
  } else {
    if (spec.pauseSeen) {
      const fetchPage = win.fetch;
      win.fetch = async (path, opts) => {
        if (path === "/api/seen") {
          win.fetch = fetchPage;
          await inPage("refresh(true)");
          const rows = $("retries").children.length;
          await inPage("retryAck(S.retries[0])"); // even a stale click must do nothing
          n.duringSeen = { rows, acks: calls.filter((c) => c.path === "/api/ack").length };
        }
        return fetchPage(path, opts);
      };
    }
    $("mark-all").dispatch("click");
  }
  if (spec.pause) await pauseDone;
  await idle("mark all");
  n.acks = calls.filter((c) => c.path === "/api/ack").map((c) => c.body);
  n.paths = calls.map((c) => c.path);
  if (spec.replying) {
    n.acksBeforeRelease = n.acks.length;
    n.release();
    holdSend = null;
    await idle("the held reply");
  }
  n.outcomeAtEnd = $("outcome").textContent;
  if (spec.pauseBeforeRefresh) { process.stdout.write("PAUSE\n"); await stdinLine(); }
  n.retryRows = $("retries").children.map((c) => c.textContent);
  inPage("S.sigs.n = ''");
  inPage("refresh(true)");
  await idle("a refresh after the press");
  n.afterRefresh = { outcome: $("outcome").textContent, retries: $("retries").children.map((c) => c.textContent) };
  if (spec.retry && $("retries").children.length) {
    const b = $("retries").querySelectorAll("button")[0];
    // staleRetry: the version it reports is not the message's any more
    if (spec.staleRetry) inPage("S.retries[0].m = Object.assign({}, S.retries[0].m, { version: 'stale' })");
    calls.length = 0;
    b.dispatch("click");
    await idle("the retry");
    n.retried = { acks: calls.filter((c) => c.path === "/api/ack").map((c) => c.body), rows: $("retries").children.length, outcome: $("outcome").textContent };
  }
  n.after = { cards: texts(), outcome: $("outcome").textContent, button: $("mark-all").hidden, requests: $("requests").children.length,
    errors: cards().map((c) => c.querySelector("div.question-error").textContent) };
  n.calls = calls.map((c) => c.path + " " + JSON.stringify(c.body));
}

// replyBoxScenario replies to the message whose text is spec.replyTo with the
// message's Reply button and the page's own message box.
async function replyBoxScenario(out) {
  dropHistory = false; // the scenario before this one leaves the history off
  inPage("switchTo(" + JSON.stringify(roomId) + "); S.shown = null; refresh(true)");
  await idle("opening the room");
  const row = $("stream")._all((c) => c.className.split(" ").includes("msg")).find((c) => c.textContent.includes(spec.replyTo));
  row._all((c) => c.tagName === "BUTTON" && c.name === "reply")[0].dispatch("click");
  // answering: the card's button is already at work on this question.
  if (spec.answering) inPage("answering.add(S.questions.find((q) => q.text === " + JSON.stringify(spec.replyTo) + ").key)");
  calls.length = 0;
  $("text").value = "my answer";
  $("compose").dispatch("submit");
  await idle("the reply");
  const shown = () => ({ cards: $("questions").children.map((c) => c.querySelector("div.txt").textContent),
    outcome: $("outcome").textContent, retries: $("retries").children.map((c) => c.textContent),
    draft: $("text").value, resend: $("send-status").textContent });
  out.replyBox = { after: shown(), calls: calls.filter((c) => c.path === "/api/send" || c.path === "/api/ack").map((c) => c.path) };
  if ($("retries").children.length) {
    calls.length = 0;
    $("retries").querySelectorAll("button")[0].dispatch("click");
    await idle("the retry");
    out.replyBox.retried = shown();
    out.replyBox.retriedCalls = calls.filter((c) => c.path === "/api/send" || c.path === "/api/ack").map((c) => c.path);
  }
}

// foryouScenario reports the page's "For you" list. With spec.clear it
// presses "Clear all" and reports what it drew and the calls it made.
// spec.pause holds the first handled report, so the test can send another
// reply while the press is under way. With spec.twice it presses twice, with
// spec.row it presses that button of the newest row instead, and with
// spec.retry then the first button under "retries".
async function foryouScenario(out) {
  const rows = () => $("foryou-rows").children;
  const n = out.foryou = {
    sectionHidden: $("foryou").hidden, open: $("foryou-list").open,
    title: $("foryou-title").textContent, rows: rows().length, texts: rows().map((r) => r.textContent),
    questions: $("questions").children.map((c) => c.textContent), requests: $("requests").children.length,
  };
  if (!spec.clear && !spec.row) return;
  calls.length = 0;
  if (spec.row) {
    rows()[0].querySelectorAll("button").find((b) => b.textContent === spec.row).dispatch("click");
  } else {
    $("foryou-clear").dispatch("click");
    if (spec.twice) $("foryou-clear").dispatch("click");
  }
  if (spec.pause) await pauseDone;
  await idle("clear all");
  n.acks = calls.filter((c) => c.path === "/api/ack").map((c) => c.body);
  n.seen = calls.filter((c) => c.path === "/api/seen").length;
  n.paths = calls.map((c) => c.path);
  n.outcome = $("outcome").textContent;
  n.dialog = $("tracebody").textContent;
  if (spec.retry) {
    calls.length = 0;
    $("retries").querySelector("button").dispatch("click");
    await idle("the retry");
    n.retried = calls.map((c) => ({ path: c.path, ...c.body }));
  }
  inPage("S.sigs.fy = ''");
  inPage("refresh(true)");
  await idle("a refresh after the press");
  n.after = { title: $("foryou-title").textContent, hidden: $("foryou").hidden, rows: rows().length, texts: rows().map((r) => r.textContent),
    questions: $("questions").children.map((c) => c.textContent), outcome: $("outcome").textContent };
}

// readRoomScenario reports the "Mark room read" button of the open room,
// presses it, and reports the calls the press made and what the page then
// shows. spec.failSeenAt makes that call to /api/seen (counted from 1) fail, and
// spec.refuseSeen answers every call to it with no key confirmed.
async function readRoomScenario(out) {
  const b = $("read-room");
  const n = out.readRoom = { hiddenBefore: b.hidden, headBefore: $("unread").textContent, seenBefore: calls.filter((c) => c.path === "/api/seen").length };
  if (b.hidden) return;
  calls.length = 0;
  inReadRoomScenario = true;
  readRoomActive = 0;
  readRoomMaxConcurrent = 0;
  readRoomDelayed = false;
  abortedCheckRun = false;
  switchTriggered = false;
  if (spec.clickDuringRefresh) inPage("refresh(true)");
  b.dispatch("click");
  b.dispatch("click");
  if (spec.pollDuring) inPage("refresh(true)");
  n.disabledWhileRunning = b.disabled;
  await idle("mark room read");
  n.maxConcurrent = readRoomMaxConcurrent;
  n.abortedCheckRun = abortedCheckRun;
  n.shownAfter = inPage("S.shown") || "";
  n.signedOutAfter = inPage("signedOut") || "";
  n.seen = calls.filter((c) => c.path === "/api/seen").map((c) => c.body.entries.length);
  n.outcome = $("read-room-status").textContent;
  n.hiddenAfter = b.hidden;
  n.headAfter = $("unread").textContent;
  n.disabledAfter = b.disabled;
}

// markdownScenario (spec.md: {inputs, hostile}): the tree markdown.js builds
// for each input (escapeText first, as the page does), the time and size of
// the tree for each hostile input, and what the page draws: the stream, a
// question card, a request card, the toggle, and how often the renderer ran
// when the stream was drawn again.
function ser(n) {
  if (n.nodeType === 3) return { t: n.data };
  return { tag: n.tagName.toLowerCase(), cls: n.className, role: n.attrs.role || "", level: n.attrs["aria-level"] || "", value: n.attrs.value || "",
    attrs: Object.keys(n.attrs), kids: n.children.map(ser) };
}
async function markdownScenario(out) {
  const render = inPage("renderMarkdown"), esc = inPage("escapeText");
  const m = out.md = { trees: spec.md.inputs.map((s) => render(esc(s)).map(ser)), escaped: spec.md.inputs.map(esc), hostile: [] };
  for (const s of spec.md.hostile) {
    const t0 = Date.now(), nodes = render(esc(s));
    let count = 0, depth = 0;
    const walk = (n, d) => { count++; depth = Math.max(depth, d); for (const k of n.children || []) walk(k, d + 1); };
    for (const n of nodes) walk(n, 1);
    m.hostile.push({ ms: Date.now() - t0, count, depth, len: s.length });
  }
  const tags = (e) => e._all(() => true).map((c) => c.tagName.toLowerCase());
  const link = (root) => root.querySelectorAll("button").find((b) => /^Show (as written|formatted)$/.test(b.textContent));
  dropHistory = false; // the first scenario emptied the history; the room's messages are drawn again
  inPage("refresh(true)");
  await idle("the history again");
  let renders = 0;
  const orig = win.renderMarkdown;
  win.renderMarkdown = (t) => { renders++; return orig(t); };
  inPage("S.sigs.s = ''; S.sigs.n = ''");
  inPage("refresh(true)");
  await idle("the redraw");
  m.rendersOnRedraw = renders;
  const page = out.mdPage = {};
  const msg = $("msgs").children.find((d) => d.textContent.includes("Heading"));
  const body = (d) => d.querySelectorAll("div.body")[0];
  page.stream = { tags: tags(body(msg)), text: body(msg).textContent, link: link(msg).textContent, cls: body(msg).className };
  link(msg).dispatch("click");
  page.written = { tags: tags(body(msg)), text: body(msg).textContent, link: link(msg).textContent, cls: body(msg).className };
  inPage("S.sigs.s = ''");
  inPage("refresh(true)");
  await idle("the redraw as written");
  const again = $("msgs").children.find((d) => d.textContent.includes("Heading"));
  page.writtenKept = { tags: tags(body(again)), link: link(again).textContent };
  link(again).dispatch("click");
  page.formatted = { tags: tags(body(again)), link: link(again).textContent };
  checkActionRedraw(again);
  const q = $("questions").children[0];
  page.question = { tags: tags(q), text: q.querySelectorAll("div.txt")[0].textContent, link: link(q) ? link(q).textContent : "" };
  const r = $("requests").children[0];
  page.request = { tags: tags(r), text: r.textContent };
  page.choices = $("questions").querySelectorAll("button.choice").map((b) => b.textContent);
  page.alerts = $("alerts").textContent;
  // Each view keeps its own choice: the stream's copy is shown as written
  // (it is formatted now), then the thread and the card are opened.
  const streamMsg = () => $("msgs").children.find((d) => d.textContent.includes("Heading"));
  link(streamMsg()).dispatch("click");
  inPage("openThread(" + JSON.stringify(spec.md.thread) + ")");
  await idle("the thread");
  const dlg = $("tracebody");
  page.threadTags = dlg ? tags(dlg) : [];
  const entry = () => dlg.querySelectorAll("div.thr").find((d) => d.textContent.includes("Heading"));
  page.thread = { link: link(entry()).textContent, tags: tags(entry()) };
  link(entry()).dispatch("click");
  page.threadAfter = { link: link(entry()).textContent, tags: tags(entry()), cls: entry().querySelectorAll("div.body")[0].className };
  page.streamAfterThread = { link: link(streamMsg()).textContent, tags: tags(streamMsg()) };
  const askCopy = $("msgs").children.find((d) => d.textContent.includes("Ask"));
  link(askCopy).dispatch("click");
  inPage("S.sigs.n = ''");
  inPage("refresh(true)");
  await idle("the redraw after the toggles");
  const card = $("questions").children[0];
  page.cardAfterStreamToggle = { link: link(card).textContent, tags: tags(card), cls: card.querySelectorAll("div.txt")[0].className };
  link(card).dispatch("click");
  page.cardWritten = { link: link(card).textContent, tags: tags(card), cls: card.querySelectorAll("div.txt")[0].className, text: card.querySelectorAll("div.txt")[0].textContent };
}

function checkActionRedraw(row) {
  const previous = document.activeElement, focus = Element.prototype.focus;
  const bar = row.querySelector(".actions"), target = bar.children[2];
  const entry = inPage("all()").find(m => m.key === row.dataset.key);
  const late = entry.late;
  try {
    Element.prototype.focus = function () { document.activeElement = this; };
    target.focus();
    bar.dispatch("focusin", { target });
    entry.late = !late;
    ctx.renderStream(true);
    const replacement = $("msgs").children.find(r => r.dataset.key === row.dataset.key);
    const trace = replacement.querySelector(".actions").children[2];
    if (trace === target || trace !== document.activeElement || trace.tabIndex !== 0) throw new Error("lost Trace on metadata redraw");
    document.activeElement = $("text");
    entry.late = late;
    ctx.renderStream(true);
    if (document.activeElement !== $("text")) throw new Error("redraw took focus from editor");
    const current = $("msgs").children.find(r => r.dataset.key === row.dataset.key).querySelector(".actions");
    if (current.children[2].tabIndex !== 0) throw new Error("redraw forgot Trace while editing");
    current.dispatch("focusin", { target: current.firstChild });
  } finally {
    entry.late = late;
    Element.prototype.focus = focus;
    document.activeElement = previous;
  }
}

function checkMessageActions() {
  const editor = $("text"), focus = editor.focus;
  let skipped = false;
  try {
    editor.focus = () => { skipped = true; };
    $("skip-history").dispatch("click");
    if (!skipped) throw new Error("history skip missed editor");
  } finally {
    editor.focus = focus;
  }
  const previous = ctx.getComputedStyle;
  const m = { key: "sample", id: "12345678", from: "reviewer", created: 0 };
  const bar = ctx.messageRow(m, ctx.messageBody(m, "hello", "body", "stream")).querySelector(".actions");
  if (bar.attrs.role !== "toolbar" || !bar.attrs["aria-label"].includes(m.from)) throw new Error("unnamed message actions");
  if (bar.attrs["aria-describedby"] !== $("action-help").id) throw new Error("missing toolbar help");
  const buttons = bar.children;
  let target = buttons[0];
  for (const b of buttons) b.focus = () => { target = b; bar.dispatch("focusin", { target }); };
  function check(index) {
    if (target !== buttons[index] || buttons.some(b => b.tabIndex !== (b === target ? 0 : -1))) throw new Error("wrong action " + index);
  }
  function press(key, index, ctrlKey = false) {
    let handled = false;
    bar.dispatch("keydown", { currentTarget: bar, target, key, ctrlKey, preventDefault() { handled = true; } });
    if (handled === ctrlKey) throw new Error("unexpected key handling " + key);
    check(index);
  }
  try {
    ctx.getComputedStyle = () => ({ flexDirection: "row" });
    bar.dispatch("focusin", { target: buttons[0].firstChild });
    check(0);
    press("ArrowLeft", 3);
    press("ArrowRight", 0);
    press("End", 3);
    press("Home", 0);
    press("End", 0, true);
    ctx.getComputedStyle = () => ({ flexDirection: "row-reverse" });
    press("ArrowRight", 3);
    press("ArrowLeft", 0);
    press("ArrowLeft", 1);
    press("Home", 3);
    press("End", 0);
  } finally {
    ctx.getComputedStyle = previous;
  }
}

// A thread reload can replace the file buttons. Keep the choice the
// reader made while waiting, even when the attachment order changes.
function checkFileFocus() {
  const previous = document.activeElement;
  const box = document.createElement("div");
  const files = ["first", "second"].map(name => ({ name, sha384: name, state: "here", size: 10 }));
  try {
    box.append(ctx.filesOf({ id: "message", files }));
    document.activeElement = box.querySelectorAll("button")[1];
    const key = ctx.focusedFile(box);
    box.replaceChildren(ctx.filesOf({ id: "message", files: [...files].reverse() }));
    const buttons = box.querySelectorAll("button");
    for (const button of buttons) button.focus = () => { document.activeElement = button; };
    ctx.restoreFileFocus(box, key);
    if (document.activeElement !== buttons[0]) throw new Error("lost focus on reordered attachment");
    document.activeElement = buttons[1];
    ctx.restoreFileFocus(box, key);
    if (document.activeElement !== buttons[1]) throw new Error("stole focus from a different attachment");
  } finally {
    document.activeElement = previous;
  }
}

// Hold the response while the same attachment appears in another view.
// The daemon can share a transfer, but each browser response would save a copy.
async function checkConcurrentDownloads() {
  const file = { state: "here", sha384: "one", name: "build.log", size: 10 };
  const message = { room: "room", id: "message", files: [file, { ...file, sha384: "two" }] };
  const original = { checkRun: ctx.checkRun, fetch: ctx.fetch, refresh: ctx.refresh };
  const priorSignOut = inPage("signedOut");
  const host = document.createElement("div");
  document.body.append(host);
  let requests = 0, release;
  const gate = new Promise(resolve => { release = resolve; });
  try {
    ctx.checkRun = async () => {};
    ctx.refresh = () => {};
    ctx.fetch = async () => {
      requests++;
      if (requests === 2) throw new Error("connection lost");
      await gate;
      return new Response('{"state":"coming"}', { status: 409, headers: { "A2P2-Run": inPage("run") } });
    };
    const row = ctx.filesOf(message);
    host.append(row);
    const first = ctx.download(message, file, () => {});
    const second = ctx.download(message, file, () => {});
    const other = ctx.filesOf(message);
    host.append(other);
    const busy = [row, other].every(view => {
      const [current, sibling] = view.querySelectorAll("button");
      return !current.disabled && current.getAttribute("aria-disabled") === "true" &&
        sibling.getAttribute("aria-disabled") === "false";
    });
    release();
    await Promise.all([first, second]);
    if (requests !== 1) throw new Error("duplicate file requests: " + requests);
    if (!busy) throw new Error("wrong attachment disabled during download");
    for (const view of [row, other]) {
      if (view.querySelector("button").getAttribute("aria-disabled") !== "false" || !view.textContent.includes("waiting for a copy"))
        throw new Error("attachment did not recover after pending response");
    }
    await ctx.download(message, file, () => {});
    if (requests !== 2 || row.querySelector("button").getAttribute("aria-disabled") !== "false" || !row.textContent.includes("connection lost"))
      throw new Error("attachment did not recover after a failed retry");
    await ctx.download(message, file, () => {});
    if (requests !== 3 || other.textContent.includes("connection lost")) throw new Error("retry after failure was ignored");
    // A sign-out elsewhere in the tab can occur while a successful
    // response is still streaming. Do not hand off the file or redraw.
    let lateUpdates = 0;
    ctx.refresh = () => lateUpdates++;
    ctx.fetch = async () => {
      const r = new Response("data", { headers: { "Content-Type": "application/octet-stream", "A2P2-Run": inPage("run") } });
      r.blob = async () => { inPage("signedOut = 'signed out'"); return new Blob(["data"]); };
      return r;
    };
    await ctx.download(message, file, ctx.refresh);
    if (!inPage("signedOut") || lateUpdates || row.querySelector("button").getAttribute("aria-disabled") !== "false" ||
        inPage("fileNotes.has('message/one')")) throw new Error("late file response after sign-out");
  } finally {
    inPage("signedOut = " + JSON.stringify(priorSignOut) + "; fileNotes.delete('message/one')");
    release();
    host.remove();
    Object.assign(ctx, original);
  }
}

async function historyScenario() {
  const assert = require("node:assert/strict");
  inPage("signedOut = ''");
  const rooms = ["local", "other"].map(id => ({ id, label: id, members: [] }));
  const status = { node: "self", human: "human@self", local: "local", rooms, agents: [] };
  const message = id => ({ id, key: id, version: id, kind: "message", room: "local",
    from: "alice@self", created: Date.now(), text: id });
  const entries = Array.from({ length: 100 }, (_, n) => message("msg-" + n));
  let version = 0, older = message("earlier");
  const calls = [];
  ctx.api = async path => {
    if (path.startsWith("/api/state")) return { status, history_version: version };
    assert.match(path, /^\/api\/history/);
    const q = new URL(path, "http://localhost").searchParams;
    calls.push(q.get("before") || q.get("room"));
    return { entries: q.has("before") ? [older] : entries.slice() };
  };
  async function poll(...expected) {
    await ctx.refresh(false);
    assert.ok($("connection").hidden, $("connection").textContent);
    assert.deepEqual(calls.splice(0), expected);
  }
  await poll("local");
  $("older").dispatch("click");
  await idle("loading older history");
  assert.deepEqual(calls.splice(0), ["msg-0"]);
  await poll();
  await poll();
  version++;
  entries[99] = message("new arrival");
  older = message("edited earlier");
  await poll("local", "msg-0");
  assert.match($("msgs").textContent, /new arrival/);
  assert.match($("msgs").textContent, /edited earlier/);
  await poll();
  ctx.switchTo("other");
  await poll("other");
  version = undefined;
  await poll("other");
  await poll("other");
}

async function feedbackScenario() {
  const assert = require("node:assert/strict");
  // Not the daemon's own window, so that the page has to take it from the state.
  const now = Date.now(), idleAfter = 2 * 86400000;
  ctx.now = now;
  inPage("Date.now = () => now; signedOut = ''");
  const agent = (label, fields) => ({ label, id: label + "@self", ...fields });
  const status = { node: "self", human: "human@self", local: "local",
    rooms: [{ id: "local", label: "Local", members: [] }, { id: "other", label: "Other", members: [] }],
    agents: [agent("human", { last_seen: now }), agent("idle", { last_seen: now - idleAfter - 1 }),
      agent("never"), agent("waiting", { listening: true }), agent("edge", { last_active: now - idleAfter + 1 }),
      ...Array.from({ length: 8 }, (_, i) => agent("new" + i, { last_seen: now - i }))] };
  const msg = (id, text, fields) => ({ id, key: id, version: "1", kind: "message", room: "local",
    from: "alice@self", created: now, text, ...fields });
  const probe = msg("probe", "<img src=x>" + "x".repeat(12000) + "needle");
  const entries = [probe, msg("other", "@everyoneElse", { to: ["human@remote"] })];
  let unread = [];
  const seenCalls = [];
  ctx.api = async (path, body) => {
    if (path.startsWith("/api/writers?")) return [];
    if (path.startsWith("/api/state")) return { status, unread: unread.slice(), idle_after_s: idleAfter / 1000 };
    if (path === "/api/seen") {
      seenCalls.push(body);
      return { results: (body.entries || []).map(e => ({ key: e.key, ok: true })) };
    }
    assert.match(path, /^\/api\/history/);
    return { entries: entries.slice() };
  };
  const poll = async () => {
    await ctx.refresh(false);
    assert.ok($("connection").hidden, $("connection").textContent);
  };
  await poll();
  const check = $("active-only"), filter = $("agent-filter");
  const visible = label => !$("agent-list").children.find(row => row.dataset.label === label).hidden;
  assert.equal(check.checked, true);
  assert.equal($("agent-count").textContent, "10");
  assert.equal($("agents").children.length, 8);
  assert.equal($("agents").firstChild.firstChild.dataset.agent, "waiting@self");
  assert.equal($("all-agents").textContent, "View all 12 agents");
  assert.ok(visible("edge") && !visible("idle") && !visible("never"));
  const listed = $("agent-list").children.map(row => row.dataset.label);
  assert.ok(listed.indexOf("edge") < listed.indexOf("new0"), "an agent that only registered is listed before one that was used");
  // An open completion drops an agent that stops being active, at the next poll.
  const ta = $("text");
  ta.value = "@edge";
  ta.selectionStart = ta.selectionEnd = ta.value.length;
  ta.dispatch("input");
  assert.ok(!$("mentions").hidden && $("mentions").children.length === 1);
  ctx.now++;
  await poll();
  assert.match($("mentions").textContent, /^No active agent matches @edge\. Nearest: @edge$/);
  ta.value = "";
  ta.dispatch("input");
  assert.equal($("agent-count").textContent, "9");
  assert.ok(!visible("edge"));
  $("all-agents").dispatch("click");
  assert.ok(!check.checked && visible("never"));
  check.checked = true;
  check.dispatch("change");
  assert.ok(!visible("idle"));
  filter.value = "idl";
  filter.dispatch("input");
  assert.ok(!check.checked && visible("idle") && !visible("waiting"));
  $("info").close();
  check.checked = true;
  ctx.openDetails("agents-tab", "never");
  assert.ok(!check.checked && visible("never"));
  $("info").close();

  status.agents = [agent("idle", { last_seen: now - idleAfter - 1 })];
  await poll();
  assert.equal($("agent-count").textContent, "0");
  assert.ok(!$("roster").hidden && !$("all-agents").hidden && !$("agents").children.length);
  for (const suffix of ["", " ", ":", "_", "。"]) assert.ok(ctx.forMe({ text: "@EVERYONE" + suffix }));
  for (const suffix of ["é", "+1", "Else"]) assert.ok(!ctx.forMe({ text: "@everyone" + suffix }));

  const toggle = $("for-me"), rows = () => $("msgs").children;
  const expand = () => rows()[0].querySelector(".expand");
  assert.equal(expand().textContent, "Show full message");
  assert.equal(expand().getAttribute("aria-expanded"), "false");
  assert.ok(rows()[0].querySelector(".body").classList.contains("collapsed"));
  assert.equal(rows()[0].querySelector(".body").querySelector("img"), null);
  assert.equal(rows()[1].querySelector(".expand"), null);
  expand().dispatch("click");
  assert.equal(expand().textContent, "Show less");
  const previous = expand();
  document.activeElement = previous;
  const focus = Element.prototype.focus;
  try {
    Element.prototype.focus = function () { document.activeElement = this; };
    entries[0] = { ...probe, version: "2", text: probe.text + " edited" };
    await poll();
    assert.notEqual(expand(), previous);
    assert.equal(document.activeElement, expand());
  } finally {
    Element.prototype.focus = focus;
    document.activeElement = null;
  }
  assert.equal(expand().getAttribute("aria-expanded"), "true");
  toggle.dispatch("click");
  assert.equal(toggle.getAttribute("aria-pressed"), "true");
  assert.ok(!$("no-for-me").hidden && !rows().length);
  assert.ok(!ctx.entryRow(entries[0]));
  entries.push(msg("direct", "hello", { to: [status.human] }), msg("choice", "pick", { choices: ["a", "b"] }),
    msg("all", "@everyone " + "line\n".repeat(18)));
  unread = [entries[1], entries[2]];
  $("stream").clientHeight = 500;
  $("stream").getBoundingClientRect = () => ({ top: 0, bottom: 500, height: 500 });
  const oldRect = Element.prototype.getBoundingClientRect;
  Element.prototype.getBoundingClientRect = () => ({ top: 20, bottom: 60, height: 40 });
  try {
    await poll();
  } finally {
    Element.prototype.getBoundingClientRect = oldRect;
    unread = [];
  }
  assert.deepEqual(rows().map(r => r.dataset.key), ["direct", "choice", "all"]);
  assert.equal(seenCalls.length, 1);
  assert.equal(JSON.stringify(seenCalls[0].entries), JSON.stringify([{ key: "direct", version: "1" }]));
  assert.ok($("no-for-me").hidden && rows()[2].querySelector(".expand"));
  inPage("S.unread = [S.msgs[0]]");
  $("unread").dispatch("click");
  assert.equal(toggle.getAttribute("aria-pressed"), "false");
  assert.equal(rows()[0].tabIndex, -1);
  assert.equal(expand().getAttribute("aria-expanded"), "true");
  expand().dispatch("click");
  assert.equal(expand().getAttribute("aria-expanded"), "false");
  $("find").dispatch("click");
  $("query").value = "needle";
  $("query").dispatch("input");
  assert.equal($("matches").textContent, "1 of 1");
  assert.equal(expand().getAttribute("aria-expanded"), "true");
  toggle.dispatch("click");
  assert.equal($("matches").textContent, "No matches");
  ctx.switchTo("other");
  assert.equal(toggle.getAttribute("aria-pressed"), "false");
}

// Names typed by hand, with the labels of the report that led to D206.
async function typedNameScenario({ assert, st, node, remote, iso, now, input, sends, send }) {
  const ta = $("text"), menu = $("mentions"), err = $("err"), note = $("to-note");
  const saved = st.agents.slice(), before = sends.length;
  ["claude-A2P2", "claude-origin", "claude-dday-roblox", "claude-waketest", "game-claude"].forEach((label, i) =>
    st.agents.push({ label, id: label + "@self", last_seen: iso(now - i * 1000), last_active: iso(now - i * 1000 + 1) }));
  const names = () => menu.children.map(r => r.firstChild.textContent);
  for (const typed of ["@claude-g", "@claude-ga", "@claude-game", "@game-claude", "@game", "@CLAUDE.GAME"]) {
    input(typed);
    assert.equal(names()[0], "@game-claude", typed);
  }
  input("@claude-");
  assert.ok(names().includes("@game-claude") && names()[0] !== "@game-claude");
  input("@claude-claude");
  assert.ok(!names().includes("@game-claude"));

  // A name that one agent has is addressed as if it had been picked.
  const game = "game-claude@" + node;
  for (const text of ["@game-claude hi", "hi @Game-Claude.", "hi (@game-claude)", "@game-claude's test", "hi @game-claude@" + node.slice(0, 8)]) {
    input(text);
    assert.deepEqual(Array.from(ctx.recipients()), [game], text);
    assert.match(note.textContent, /^Addressed to game-claude/, text);
    await send([game]);
  }
  sends.length = before;

  // None of these is a name.
  for (const text of ["mail a@game-claude.org", "`@claude-game` and ```\n@claude-game\n```", "npm i @types/node", "npm i @game-claude.tools/node",
    "````\n```\n@claude-game\n````", "at @5pm", "tell @human", "@everyone ask @claude-game"]) {
    input(text);
    assert.deepEqual([ctx.recipients().length, ctx.resolveNames().unknown.length], [0, 0], text);
    assert.match(note.textContent, /^Posting/, text);
  }

  // An unknown name stops the first send, and the nearest name is one click away.
  input("@claude-game, please look");
  await ctx.submit();
  assert.equal(sends.length, before);
  assert.equal(ta.value, "@claude-game, please look");
  assert.match(err.textContent, /^@claude-game is no agent in this room\. Did you mean @game-claude, .*\? Nothing was sent\. Send again to post it as it is\.$/);
  err.querySelector("button").dispatch("click");
  assert.equal(ta.value, "@game-claude@" + node.slice(0, 8) + ", please look");
  assert.equal(err.textContent, "");
  await send([game]);
  input("@nobody-here hi");
  await ctx.submit();
  assert.match(err.textContent, /^@nobody-here is no agent in this room\. Nothing/);
  input("@nobody-here hi!"); // another text is asked about again
  assert.equal(err.textContent, "");
  await ctx.submit();
  assert.equal(sends.length, before + 1);
  await ctx.submit();
  assert.equal(sends.length, before + 2);
  assert.equal(sends.at(-1).to, undefined);

  // Two agents have the name.
  input("@alice hi");
  await ctx.submit();
  assert.equal(sends.length, before + 2);
  assert.match(err.textContent, /^@alice is the name of 2 agents\. Choose one: @alice@[a-f0-9]{8}, @alice@[a-f0-9]{8}\. /);
  input("@alice@" + remote.slice(0, 8) + " hi");
  await send(["alice@" + remote]);
  input("@game-claude@" + node.slice(0, 3) + " hi"); // too short for a machine ID
  await ctx.submit();
  assert.match(err.textContent, /is no agent in this room\. Did you mean @game-claude/);
  input("@game-claude@zz hi");
  await ctx.submit();
  assert.match(err.textContent, /^@game-claude@zz is no agent in this room\. Did you mean/);
  // The agent registers while the question is on screen.
  input("@new-hand hi");
  await ctx.submit();
  assert.match(err.textContent, /^@new-hand is no agent/);
  st.agents.push({ label: "new-hand", id: "new-hand@self", last_seen: iso(now), last_active: iso(now - 1) });
  await ctx.submit();
  assert.match(err.textContent, /^This is now addressed to new-hand@/);
  await send(["new-hand@" + node]);
  input("@the-alice hi"); // two machines have the nearest name
  await ctx.submit();
  assert.match(err.textContent, /Did you mean @alice@[a-f0-9]{8}, @alice@[a-f0-9]{8}/);
  st.agents.push({ label: "7bot", id: "7bot@self", last_seen: iso(now), last_active: iso(now - 1) });
  input("@7bot hi");
  await send(["7bot@" + node]);

  input("@7bot@abc hi");
  await ctx.submit();
  assert.match(err.textContent, /^@7bot@abc is no agent in this room/);
  st.agents.push({ label: "everyone", id: "everyone@self", last_seen: iso(now), last_active: iso(now - 1) });
  input("@everyone@" + node.slice(0, 8) + " hi"); // an agent of that name
  await send(["everyone@" + node]);

  // A suggestion replaces the name wherever it stands, but not in code.
  input("`@claude-game` (@claude-game) then @claude-game.");
  await ctx.submit();
  err.querySelector("button").dispatch("click");
  const token = "@game-claude@" + node.slice(0, 8);
  assert.equal(ta.value, "`@claude-game` (" + token + ") then " + token + ".");
  await send([game]);
  input("(" + token + ")");
  await send([game]);

  // The question is asked again when the draft comes back without it.
  const local = st.local, count = sends.length;
  input("@nobody-here hi");
  await ctx.submit();
  ctx.switchTo("other");
  ctx.switchTo(local);
  inPage("S.shown = S.room");
  assert.deepEqual([ta.value, err.textContent], ["@nobody-here hi", ""]);
  await ctx.submit();
  assert.equal(sends.length, count);
  assert.match(err.textContent, /^@nobody-here is no agent/);

  // A send waits for the writers: the other alice may be known only from them.
  const api = ctx.api, visible = inPage("S.msgs");
  inPage("S.msgs = []");
  let arrive;
  const slow = answer => (path, body) => path.startsWith("/api/writers?")
    ? new Promise((resolve, reject) => { arrive = () => answer ? resolve(answer) : reject(new Error("down")); }) : api(path, body);
  for (const [answer, want] of [[await api("/api/writers?"), /^@alice is the name of 2 agents/], [null, /^Could not check the names after @\. Nothing was sent/]]) {
    ctx.api = slow(answer);
    input("");
    ctx.switchTo("other");
    ctx.switchTo(local);
    inPage("S.shown = S.room");
    ta.value = "@alice hi"; // a restored draft fires no input
    const sent = ctx.submit();
    await ctx.submit(); // a second click while the first one waits
    assert.equal(err.textContent, "");
    arrive();
    await sent;
    assert.equal(sends.length, count);
    assert.match(err.textContent, want);
  }
  const writers = await api("/api/writers?"), alone = writers.filter(w => !w.agent.startsWith("alice@" + remote));
  const enter = () => {
    ctx.switchTo("other");
    ctx.switchTo(local);
    inPage("S.shown = S.room");
    ta.value = "@alice hi";
  };
  // The list was loaded, and a newer one with the other alice is under way.
  enter();
  ctx.api = slow(alone);
  let loading = ctx.loadWriters();
  arrive();
  await loading;
  assert.equal(ctx.resolveNames().addresses.length, 1);
  ctx.api = slow(writers);
  let sent = ctx.submit();
  arrive();
  await sent;
  assert.equal(sends.length, count);
  assert.match(err.textContent, /^@alice is the name of 2 agents/);
  // The person left the room and came back while a send waited.
  enter();
  sent = ctx.submit();
  const late = arrive;
  enter();
  ctx.api = slow(alone);
  loading = ctx.loadWriters();
  arrive();
  await loading;
  late();
  await sent;
  assert.deepEqual([sends.length, ta.value, err.textContent], [count, "@alice hi", ""]);
  // The line next to the box named nobody until the list came.
  enter();
  ta.value = "@old-hand hi";
  ctx.api = slow(writers);
  ctx.renderToNote();
  assert.match(note.textContent, /^Posting/);
  sent = ctx.submit();
  arrive();
  await sent;
  assert.equal(sends.length, count);
  assert.match(err.textContent, /^This is now addressed to old-hand@/);
  assert.match(note.textContent, /^Addressed to old-hand@/);
  ctx.api = api;
  await send(["old-hand@" + node]);
  ctx.savedMsgs = visible;
  inPage("S.msgs = savedMsgs");
  await ctx.loadWriters();
  sends.length = before;
  st.agents.splice(0, st.agents.length, ...saved);
  input("");
}

async function mentionScenario() {
  const assert = require("node:assert/strict");
  const { state, writers, parent } = JSON.parse(fs.readFileSync(0, "utf8"));
  const st = state.status, node = st.node, remote = "12345678abcdef";
  assert.equal(state.idle_after_s, 3 * 86400);
  assert.equal(writers.length, 1);
  assert.equal(writers[0].agent, "alice@" + node);
  const now = Date.now(), hour = 3600 * 1000, day = 24 * hour;
  const iso = t => new Date(t).toISOString();
  writers[0].last_seen = iso(now - 2 * hour);
  writers.push({ agent: "alice@" + remote, last_seen: iso(now - hour) });
  writers.push({ agent: "stale-remote@" + remote, last_seen: iso(now - 4 * day) });
  // An agent of this computer that the state leaves out, known only as a writer.
  writers.push({ agent: "old-hand@" + node, last_seen: iso(now - 30 * day), inactive: true });
  st.rooms.find(r => r.id === st.local).members.push({ node: remote });
  for (const a of st.agents) {
    a.listening = a.label === "zed";
    a.last_seen = iso(now - 6 * hour);
    a.last_active = a.label === "bob" ? iso(now - 3 * hour) : a.label === "alice" ? iso(now - 5 * 60 * 1000) : "";
  }
  st.agents.push({ label: "<img src=x>", last_seen: iso(now - 8 * hour) });
  st.agents.push({ label: "stale-local", last_seen: iso(now - 4 * day) });
  // Registered a moment ago by its harness, and never used.
  st.agents.push({ label: "unused", last_seen: iso(now), last_active: "0001-01-01T00:00:00Z" });
  ctx.fixture = st;
  ctx.idleAfter = state.idle_after_s * 1000;
  inPage("S.idleAfter = idleAfter; S.st = fixture; S.room = S.shown = S.st.local; signedOut = ''; renderHead()");
  const sends = [];
  ctx.refresh = async () => {};
  ctx.api = async (path, body) => {
    if (path.startsWith("/api/writers?")) return writers;
    assert.equal(path, "/api/send");
    sends.push(body);
  };
  const ta = $("text"), menu = $("mentions"), to = $("to");
  const input = value => {
    ta.value = value;
    ta.selectionStart = ta.selectionEnd = value.length;
    ta.dispatch("input");
  };
  const key = key => ta.dispatch("keydown", { key });
  const send = async expected => {
    await ctx.submit();
    assert.deepEqual(Array.from(sends.at(-1).to), expected);
    assert.equal(ta.value, "");
  };
  const alice = "alice@" + node, bob = "bob@" + node;
  input("mail@");
  assert.ok(menu.hidden);
  input("@");
  await idle("writers");
  assert.deepEqual(menu.children.map(r => r.firstChild.textContent),
    ["@alice", "@alice", "@zed", "@bob", "@unused", "@<img src=x>", "@everyone"]);
  assert.match(menu.children[4].textContent, /not active yet/);
  assert.doesNotMatch(menu.children[3].textContent, /not active yet/);
  assert.match(menu.children[2].textContent, /Listening/);
  assert.equal(menu.querySelector("img"), null);
  assert.match(menu.firstChild.textContent, /12345678/);
  input("@stale");
  assert.match(menu.textContent, /^No active agent matches @stale\. Nearest: @stale-/);
  key("Tab"); // chooses nothing
  assert.equal(ta.value, "@stale");
  input("@old");
  assert.match(menu.textContent, /^No active agent matches @old\. Nearest: @old-hand$/);
  input("@Old-Hand");
  assert.equal(menu.children.length, 1);
  key("Tab");
  assert.deepEqual(Array.from(ctx.recipients()), ["old-hand@" + node]);
  assert.match($("to-note").textContent, /old-hand has not used a2p2 lately and may not read it\.$/);
  input("@unus");
  key("Tab");
  assert.match($("to-note").textContent, /unused has not used a2p2 yet and may not read it\.$/);
  const unused = st.agents.find(a => a.label === "unused");
  input("");
  inPage("renderHead()");
  to.value = "unused@" + node;
  to.dispatch("change");
  assert.match($("to-note").textContent, /unused has not used a2p2 yet/);
  unused.last_active = unused.last_seen; // as an earlier version stored a registration
  ctx.renderToNote();
  assert.match($("to-note").textContent, /unused has not used a2p2 yet/);
  unused.listening = true;
  ctx.renderToNote();
  assert.doesNotMatch($("to-note").textContent, /not used a2p2/);
  st.agents.splice(st.agents.indexOf(unused), 1);
  to.value = "";
  to.dispatch("change");
  // Stale agent stopped listening while menu was open: pickMention revalidates and rejects it.
  const zedAgent = st.agents.find(a => a.label === "zed");
  const prevZedSeen = zedAgent.last_seen;
  zedAgent.last_seen = iso(now - 4 * day);
  input("@zed");
  assert.equal(menu.children.length, 1);
  zedAgent.listening = false;
  key("Enter");
  assert.equal(ta.value, "@zed");
  assert.match(menu.textContent, /^No active agent/);
  zedAgent.listening = true;
  zedAgent.last_seen = prevZedSeen;
  await typedNameScenario({ assert, st, node, remote, iso, now, input, sends, send });
  input("@");
  key("ArrowUp");
  assert.equal(menu.children.at(-1).getAttribute("aria-selected"), "true");
  key("Escape");
  assert.ok(menu.hidden);
  st.agents.push({ label: "agent-build", last_seen: iso(now - 30 * 1000) }, { label: "agent-bundled", last_seen: iso(now - 60 * 1000) });
  input("@BUILD");
  assert.equal(menu.firstChild.firstChild.textContent, "@agent-build");
  input("@bld");
  assert.equal(menu.children.length, 2);
  st.agents.splice(-2);
  key("Escape");
  input("@alice");
  ta.selectionStart = ta.selectionEnd = 3;
  ta.dispatch("keyup", { key: "ArrowLeft" });
  assert.ok(menu.hidden);
  input("@AL");
  assert.equal(menu.children.length, 2);
  key("Tab");
  assert.deepEqual(Array.from(ctx.recipients()), ["alice@" + remote]);
  input("@AL");
  key("ArrowDown");
  key("Enter");
  assert.equal(sends.length, 0);
  assert.equal(ta.value, "@alice@" + node.slice(0, 8) + " ");
  const original = ta.value;
  input(original.trim() + "-");
  assert.match($("to-note").textContent, /Posting in/);
  input(original);
  ctx.switchTo("other");
  assert.deepEqual(Array.from(ctx.recipients()), []);
  ctx.switchTo(st.local);
  inPage("S.shown = S.room");
  assert.equal(ta.value, original);
  await send([alice]);
  to.value = alice;
  to.dispatch("change");
  input("Hi @al");
  await idle("writers after room switch");
  menu.children[1].dispatch("click");
  const first = ta.value;
  input(first + "@bo");
  key("Tab");
  await send([alice, bob]);
  to.value = "";
  to.dispatch("change");
  input("@bo");
  key("Enter");
  const second = ta.value;
  input(second + "@ze");
  key("Tab");
  input(second);
  ctx.setReply({ id: parent, from: alice, from_node: node });
  await send([bob, alice]);
  assert.equal(sends.at(-1).reply_to, parent);
  ctx.setReply({ id: parent, from: alice, from_node: node });
  to.value = bob;
  to.dispatch("change");
  input("news @eve");
  menu.firstChild.dispatch("click");
  assert.equal(ta.value, "@everyone news ");
  assert.match($("to-note").textContent, /Posting to everyone/);
  await send(["everyone"]);
  return sends;
}

// titleServer stands in for the daemon: a signed-in tab whose state the test
// sets. It records every request the page makes.
function titleServer() {
  const roomA = "1".repeat(64);
  const server = { calls: [], status: 200, state: {
    run: "r", history_version: 1, alerts: [], questions: [], requests: [], unread: [], unread_counts: {},
    status: { node: "a".repeat(64), local: roomA, human: "human@a", rooms: [{ id: roomA, label: "team" }], agents: [] },
  } };
  stored.set("a2p2.session", "t");
  stored.set("a2p2.run", "r");
  win.location.hash = "";
  document.title = /<title>([^<]*)<\/title>/.exec(html)[1];
  ctx.fetch = async (path, o) => {
    server.calls.push((o && o.method === "POST" ? "POST " : "") + String(path).split("?")[0]);
    const body = String(path).startsWith("/api/history") ? { entries: [] } : server.state;
    return new Response(JSON.stringify(body), { status: server.status, headers: { "A2P2-Run": "r" } });
  };
  return server;
}

// titleScenario: the title of the tab counts what waits for the person, and a
// hidden tab keeps it up to date with a slow poll that only reads the state.
async function titleScenario(server) {
  const assert = require("node:assert/strict");
  const plain = /<title>([^<]*)<\/title>/.exec(html)[1];
  const room = server.state.status.local;
  const settle = async () => { for (let i = 0; i < 20; i++) await sleep(1); };
  const every = async (pick) => { for (const t of intervals.filter(pick)) t.fn(); await settle(); };
  const fast = () => every((t) => t.ms === 2000), slow = () => every((t) => t.ms > 2000);
  const question = (id, text) => ({ id, key: id, version: id, kind: "message", from: "alice@a", room, text, at: "2026-12-21T00:00:00Z" });
  await idle("the first load");
  assert.equal(document.title, plain);
  assert.deepEqual(intervals.map((t) => t.ms).sort((a, b) => a - b), [2000, 15000]);

  // Unread mail and alerts are not counted.
  server.state.unread = [question("m1", "news for an agent")];
  server.state.unread_counts = { [room]: 7 };
  server.state.alerts = [{ kind: "missing", id: "a1", room, text: "a stream is missing" }];
  await fast();
  assert.equal(document.title, plain);

  server.state.questions = [question("q1", "SECRET: ship it?")];
  server.state.requests = [{ id: "q_11111111111111111111111111111111", kind: "add", action: "admit", room, text: "add a machine" }];
  await fast();
  assert.equal(document.title, "(2) " + plain);
  server.state.questions = []; server.state.requests = [];
  await fast();
  assert.equal(document.title, plain);

  // A visible tab is not polled more often than before.
  server.calls.length = 0;
  await slow();
  assert.deepEqual(server.calls, []);

  document.hidden = true;
  server.state.questions = [question("q2", "SECRET: deploy?")];
  server.calls.length = 0;
  await fast();
  assert.deepEqual(server.calls, []);
  await slow();
  assert.equal(document.title, "(1) " + plain);
  // It only asks for the state: nothing is drawn, shown or marked.
  assert.deepEqual(server.calls, ["/api/state"]);
  assert.ok(!$("questions").textContent.includes("deploy?"));

  server.state.questions = [];
  await slow();
  assert.equal(document.title, plain);

  server.state.questions = [question("q3", "again?")];
  await slow();
  assert.equal(document.title, "(1) " + plain);
  server.status = 401;
  await slow();
  assert.equal(document.title, plain);
}

(async () => {
  const out = { errors, scenario: {} };
  try {
    out.appHiddenBefore = $("app").hidden;
    const title = !base && roomId === "title" ? titleServer() : null;
    // every script index.html names, in order, from the directory of APP_JS
    for (const src of scripts) {
      const file = require("path").join(require("path").dirname(appPath), require("path").basename(src));
      vm.runInContext(fs.readFileSync(file, "utf8"), ctx, { filename: src });
    }
    if (title) {
      await titleScenario(title);
      process.stdout.write("ok", () => process.exit(0));
      return;
    }
    if (!base && roomId === "request-age") {
      const assert = require("node:assert/strict");
      const RealDate = Date;
      let nowMs = RealDate.parse("2026-12-21T10:00:00.000Z");
      class FakeDate extends RealDate {
        constructor(...a) {
          super(...(a.length ? a : [nowMs]));
        }
        static now() {
          return nowMs;
        }
      }
      ctx.Date = FakeDate;
      const roomA = "1".repeat(64);
      const created = new RealDate(nowMs).toISOString();
      const deadline = new RealDate(nowMs + 86400 * 1000).toISOString();
      const baseStatus = { node: "a".repeat(64), local: roomA, human: "human@a", rooms: [{ id: roomA, label: "team" }], agents: [] };
      const reqs = [
        {
          id: "q_11111111111111111111111111111111",
          kind: "send_files",
          room: roomA,
          room_label: "team",
          created,
          deadline,
          text: "send a message by agent bot@aaaa to everyone in room team",
          agent: "bot@aaaa",
          to: ["everyone"],
          members: 1,
          body: "report attached",
          terms: "ab".repeat(48),
          files: [{ path: "/tmp/report.txt", name: "report.txt", size: 42, sha384: "cd".repeat(48) }],
        },
        {
          id: "q_22222222222222222222222222222222",
          kind: "add",
          action: "admit",
          room: roomA,
          room_label: "team",
          node: "b".repeat(64),
          fingerprint: "bbbb bbbb",
          created,
          deadline,
          text: "add machine bbbb to room team",
        },
      ];
      ctx.api = async (path) => {
        if (path.startsWith("/api/state")) return { status: baseStatus, history_version: 1, requests: reqs, alerts: [], questions: [] };
        if (path.startsWith("/api/history")) return { entries: [] };
        return {};
      };
      await ctx.refresh(true);
      const box = $("requests");
      assert.equal(box.children.length, 2);
      const sendCard = box.children[0];
      const addCard = box.children[1];
      const sendBtn = sendCard.querySelector("button");
      const addBtn = addCard.querySelector("button");
      assert.match(sendCard.textContent, /Staged just now \(/);
      assert.match(addCard.textContent, /Requested just now \(/);

      nowMs += 3600 * 1000;
      await ctx.refresh(true);
      assert.equal(box.children[0], sendCard);
      assert.equal(box.children[1], addCard);
      assert.equal(sendCard.querySelector("button"), sendBtn);
      assert.equal(addCard.querySelector("button"), addBtn);
      assert.match(sendCard.textContent, /Staged 1h ago \(/);
      assert.doesNotMatch(sendCard.textContent, /Staged just now/);
      assert.match(addCard.textContent, /Requested 1h ago \(/);

      nowMs += 2 * 3600 * 1000;
      inPage('S.outcome = "refreshed"');
      await ctx.refresh(true);
      assert.equal(box.children[0], sendCard);
      assert.equal(sendCard.querySelector("button"), sendBtn);
      assert.match(sendCard.textContent, /Staged 3h ago \(/);
      assert.match(addCard.textContent, /Requested 3h ago \(/);

      process.stdout.write("ok", () => process.exit(0));
      return;
    }
    if (!base && roomId === "sidebar") {
      const assert = require("node:assert/strict");
      inPage(`
        S.st = {node:"n", local:"a", rooms:[{id:"a", label:"alpha"}, {id:"b", label:"beta"}]};
        S.room = S.shown = "a";
        S.counts = {a:30,b:10};
        S.activity = {a:10,b:20};
        renderSide(); renderHead();
      `);
      const visible = $("rooms"), hidden = $("hidden-rooms");
      assert.equal(visible.firstChild.firstChild.dataset.room, "b");
      assert.equal(visible.querySelector(".badge"), null);
      assert.ok(!$("read-tools").open);
      assert.equal(visible.children[1].firstChild.getAttribute("aria-current"), "true");
      visible.firstChild.children[1].click();
      assert.equal(preferences.get("a2p2.hiddenRooms"), '["b"]');
      assert.equal(hidden.children.length, 1);
      hidden.firstChild.children[1].click();
      assert.equal(visible.children.length, 2);
      visible.firstChild.children[1].click();
      const proto = Object.getPrototypeOf($("archive-title"));
      const prevFocus = proto.focus;
      proto.focus = function() { inPage("document").activeElement = this; };
      try {
        $("archive-title").focus();
        inPage('S.questions = [{room:"b"}]; S.requests = [{room:"b"}]; S.replies = [{room:"a"}]; S.humanMentions = {a:1}; renderSide()');
        assert.ok($("archive").hidden);
        assert.equal(inPage("document.activeElement"), visible.firstChild.firstChild);
      } finally {
        proto.focus = prevFocus;
      }
      assert.equal(preferences.get("a2p2.hiddenRooms"), "[]");
      assert.deepEqual(visible.querySelectorAll(".badge").map(b => b.textContent), ["2","2"]);
      assert.ok(visible.firstChild.children[1].disabled);
      assert.equal($("details").querySelector("path").getAttribute("d"), inPage("paths.details"));
      assert.equal($("toggle-updates").getAttribute("aria-controls"), "aside");
      process.stdout.write("ok", () => process.exit(0));
      return;
    }
    if (!base && roomId === "readtools") {
      const assert = require("node:assert/strict");
      const tools = $("read-tools"), summary = tools.querySelector("summary");
      $("app").hidden = false;
      summary.focus = () => { document.activeElement = summary; };
      const press = () => document.dispatch("keydown", { key: "Escape", target: document.body });
      tools.open = true;
      $("search").hidden = false;
      document.dispatch("pointerdown", { target: $("read-room") });
      document.dispatch("pointerdown", { target: summary });
      assert.ok(tools.open, "a press inside closed the panel");
      press();
      assert.ok(!tools.open);
      assert.equal(document.activeElement, summary);
      assert.ok(!$("search").hidden, "one Escape closed two things");
      tools.open = true;
      document.activeElement = null;
      document.dispatch("pointerdown", { target: $("text") });
      assert.ok(!tools.open, "a press outside left the panel open");
      assert.equal(document.activeElement, null, "a press outside moved focus");
      process.stdout.write("ok", () => process.exit(0));
      return;
    }
    if (!base && roomId === "updates-default") {
      const assert = require("node:assert/strict");
      const toggle = $("toggle-updates");
      const close = $("close-updates");
      toggle.focus = () => { document.activeElement = toggle; };
      const roomA = "1".repeat(64);
      const baseStatus = { node: "a".repeat(64), local: roomA, human: "human@a", rooms: [{ id: roomA, label: "alpha" }], agents: [] };
      let questions = [];
      ctx.api = async (path) => {
        if (path.startsWith("/api/state")) return { status: baseStatus, history_version: 1, questions };
        if (path.startsWith("/api/history")) return { entries: [] };
        return {};
      };
      const sc = $("stream");
      sc.scrollHeight = 1000;
      sc.clientHeight = 500;
      sc.scrollTop = 500;
      Object.defineProperty($("aside"), "hidden", {
        configurable: true,
        get() { return this._hidden ?? false; },
        set(v) {
          this._hidden = Boolean(v);
          if (!this._hidden) sc.clientHeight = 300;
        },
      });
      $("aside").hidden = true;
      await ctx.refresh(true);
      assert.equal($("aside").hidden, true);
      assert.equal(toggle.getAttribute("aria-expanded"), "false");
      questions = [{ id: "q1", from: "alice@a", room: roomA, text: "Need input?", at: "2026-12-21T00:00:00Z" }];
      await ctx.refresh(true);
      assert.equal($("aside").hidden, false);
      assert.equal(toggle.getAttribute("aria-expanded"), "true");
      assert.equal(sc.scrollTop, 1000);
      document.activeElement = $("foryou");
      questions = [];
      await ctx.refresh(true);
      assert.equal($("aside").hidden, true);
      assert.equal(document.activeElement, toggle);
      questions = [{ id: "q2", from: "alice@a", room: roomA, text: "Check again?", at: "2026-12-21T00:01:00Z" }];
      await ctx.refresh(true);
      assert.equal($("aside").hidden, false);
      document.activeElement = $("text");
      close.dispatch("click");
      assert.equal($("aside").hidden, true);
      assert.equal(document.activeElement, toggle);
      assert.deepEqual(errors, []);
      process.stdout.write("ok", () => process.exit(0));
      return;
    }
    if (!base && roomId === "updates") {
      const assert = require("node:assert/strict");
      const toggle = $("toggle-updates");
      assert.equal(toggle.tagName, "BUTTON");
      assert.equal(toggle.getAttribute("aria-controls"), "aside");
      function check(collapsed) {
        assert.equal($("aside").hidden, collapsed);
        assert.equal(toggle.getAttribute("aria-expanded"), String(!collapsed));
        assert.equal(toggle.textContent, collapsed ? "Show updates" : "Hide updates");
      }
      check(true);
      toggle.dispatch("click");
      check(false);
      assert.equal(preferences.get("a2p2.updatesCollapsed"), "false");
      const close = $("close-updates");
      assert.equal(close.getAttribute("aria-controls"), "aside");
      assert.equal($("updates-empty").hidden, false);
      document.activeElement = close;
      toggle.focus = () => { document.activeElement = toggle; };
      close.dispatch("click");
      check(true);
      assert.equal(document.activeElement, toggle);
      assert.equal(preferences.get("a2p2.updatesCollapsed"), "true");
      delete ctx.localStorage;
      toggle.dispatch("click");
      check(false);
      $("needs").hidden = false;
      inPage("syncUpdates()");
      assert.equal($("updates-empty").hidden, true);
      toggle.dispatch("click");
      check(true);
      const roomA = "1".repeat(64), roomB = "2".repeat(64);
      inPage(`S.st = { node: "a".repeat(64), local: "${roomA}", rooms: [
        { id: "${roomA}", label: "alpha", files: { mode: "carry", ask: false, held: 0, budget: 1024 } },
        { id: "${roomB}", label: "beta", files: { mode: "off", ask: true, held: 0, budget: 1024 } }
      ] }; S.room = "${roomA}"; S.shown = "${roomA}"; renderRoomFiles();`);
      let resolveRoomFiles;
      const roomFilesDone = new Promise(resolve => { resolveRoomFiles = resolve; });
      ctx.refresh = async () => {};
      ctx.api = (path) => {
        if (path === "/api/room-files") return roomFilesDone;
        return Promise.resolve({});
      };
      inPage(`filesNote = "Files setting is now carry."; renderRoomFiles();`);
      assert.match($("roomfiles").textContent, /Files setting is now carry/);
      const pendingFiles = inPage(`setRoomFiles("${roomA}", "keep")`);
      ctx.switchTo(roomB);
      inPage("renderRoomFiles()");
      assert.doesNotMatch($("roomfiles").textContent, /Files setting is now/);
      resolveRoomFiles({ mode: "keep", ask: false });
      await pendingFiles;
      inPage("renderRoomFiles()");
      assert.doesNotMatch($("roomfiles").textContent, /Files setting is now/);
      assert.deepEqual(errors, []);
      process.stdout.write("ok", () => process.exit(0));
      return;
    }
    if ((roomId === "feedback" || roomId === "history") && !base) {
      if (roomId === "history") await historyScenario(); else await feedbackScenario();
      process.stdout.write("ok", () => process.exit(0));
      return;
    }
    if (roomId === "mentions" && !base) {
      process.stdout.write(JSON.stringify(await mentionScenario()), () => process.exit(0));
      return;
    }
    await idle("the first refresh");
    out.connectionHidden = $("connection").hidden;
    out.connection = $("connection").hidden ? "" : $("connection").textContent;
    out.appHidden = $("app").hidden;
    out.authfailHidden = $("authfail").hidden;
    out.authwhy = $("authwhy").textContent;
    if (out.appHidden && !out.authfailHidden) throw new Error("signed out: " + out.authwhy);
    // A pending download can outlast the request. The reader must be
    // able to check again even if the message still shows the old state.
    for (const [state, label] of Object.entries({ here: "Download", partial: "Retry", coming: "Retry",
      not_fetched: "Fetch", unavailable: "Fetch", unknown: "" })) {
      const file = { state, sha384: "sha", name: "build.log", size: 10 };
      const message = { id: "msg", files: [file] };
      const row = ctx.filesOf(message);
      const action = row.querySelector("button");
      if ((action ? action.textContent : "") !== label) throw new Error("wrong file action for " + state);
      if (!action) continue;
      if (action.getAttribute("aria-label") !== label + " " + file.name) throw new Error("missing filename for " + state);
      const original = ctx.download;
      let calls = 0;
      try {
        ctx.download = (m, f) => {
          if (m !== message || f !== file) throw new Error("wrong attachment for " + state);
          calls++;
        };
        action.dispatch("click");
        if (calls !== 1) throw new Error("expected one download request for " + state);
      } finally {
        ctx.download = original;
      }
    }
    checkMessageActions();
    checkFileFocus();
    await checkConcurrentDownloads();
    out.roomIds = $("rooms").children.map((li) => li.firstChild.dataset.room);
    out.rooms = $("rooms").children.map((li) => li.textContent);
    out.node = $("node").textContent;

    // The scenario: open the room, address its author, lose the author from the history, send.
    const button = $("rooms").children.map((li) => li.firstChild).find((b) => b.dataset.room === roomId);
    if (!button) throw new Error("no sidebar button for room " + roomId);
    button.dispatch("click");
    await idle("opening the room");
    out.roomhead = $("roomhead").textContent;
    out.permissions = $("permissions").hidden ? "" : $("permission-list").textContent;
    out.stream = $("msgs").textContent;
    // Each message and notice drawn: its author, marks and body, each read from its own element.
    out.drawn = $("msgs").children.map((d) => ({ cls: d.className, from: (d.querySelector("span.from") || { textContent: "" }).textContent,
      marks: d.querySelectorAll("span.mark").map((x) => x.textContent), body: d.querySelectorAll("div.body").map((b) => b.textContent) }));
    const sel = $("to");
    out.toOptions = sel.options.map((o) => o.value);
    const author = out.toOptions.find((v) => v !== "");
    // What the line below the message box and the Send button say, for the
    // tests of who is told (page_script_test.go).
    const toState = () => {
      const action = $("compose").querySelector("button[type=submit]");
      return { note: $("to-note").textContent, button: action.textContent, label: action.getAttribute("aria-label") };
    };
    if (spec && spec.history) {
      const steps = [];
      const snap = (tag) => {
        const first = inPage("all().find(m => m.id)");
        return { tag, oldest: first ? first.text : "", count: inPage("all().length"), olderHidden: $("older").hidden };
      };
      steps.push(snap("init"));
      for (let k = 1; k <= (spec.clicks || 10); k++) {
        if ($("older").hidden) break;
        $("older").dispatch("click");
        await idle("older click " + k);
        steps.push(snap("click-" + k));
        inPage("refresh()");
        await idle("poll after click " + k);
        steps.push(snap("poll-" + k));
      }
      inPage("refresh()");
      await idle("final poll");
      steps.push(snap("final-poll"));
      out.historySteps = steps;
    } else if (author) {
      // Nobody chosen: everyone in the room is told.
      out.scenario.everyoneNote = toState();
      // While a reply is written: the page sends the reply without
      // addressees, and the daemon tells the author of the message it
      // answers (machine.Send, D10).
      if (inPage("all().some((m) => m.id)")) {
        inPage("setReply(all().find((m) => m.id))");
        out.scenario.replyNote = Object.assign({ to: sel.value }, toState());
        $("replying").querySelectorAll("button").find((b) => b.textContent === "Cancel reply").dispatch("click");
        await idle("cancelling the reply");
      }
      sel.value = author;
      sel.dispatch("change");
      out.scenario.agentNote = toState();
      // Changing the desktop reading layout must not redraw a message.
      const firstMessage = $("msgs").firstChild;
      $("focus-mode").dispatch("click");
      if ($("app").dataset.focus !== "true" || $("focus-mode").getAttribute("aria-pressed") !== "true") errors.push("focus mode not enabled");
      $("focus-mode").dispatch("click");
      if ($("app").dataset.focus !== "false" || $("msgs").firstChild !== firstMessage) errors.push("focus mode did not preserve messages");
      // Choosing an agent and then changing the room: the choice does not
      // carry over, and the line names the new room. A room with the same
      // label is preferred, so a test with two alike rooms switches to the
      // other one. Only with
      // SWITCH_ROOM: it asks the daemon, and a test of a listener that
      // changes under the page needs the send below to ask first.
      const roomIds = $("rooms").children.map((li) => li.firstChild.dataset.room);
      const labelOf = (id) => inPage("roomParts(" + JSON.stringify(id) + ")[0]");
      const other = roomIds.find((r) => r !== roomId && labelOf(r) === labelOf(roomId)) || roomIds.find((r) => r !== roomId);
      const clickRoom = (id) => $("rooms").children.map((li) => li.firstChild).find((b) => b.dataset.room === id).dispatch("click");
      if (process.env.SWITCH_ROOM) {
        // Closing the conversation during the last session check must
        // prevent the automatic receipt, even if the check succeeds.
        const seenBefore = calls.filter(c => c.path === "/api/seen").length;
        const checking = inPage("confirmSeen([all()[0]], streamViewport)");
        $("open-nav").dispatch("click");
        await checking;
        if (calls.filter(c => c.path === "/api/seen").length !== seenBefore) errors.push("confirmed behind navigation");
        $("close-nav").dispatch("click");
        const background = inPage("confirmSeen([all()[0]], streamViewport)");
        document.hidden = true;
        await background;
        if (calls.filter(c => c.path === "/api/seen").length !== seenBefore) errors.push("confirmed in hidden tab");
        document.hidden = false;
        $("info").showModal();
        if (inPage("streamViewport()")) errors.push("stream visible behind Details");
        $("info").close();
        if (!inPage("streamViewport()")) errors.push("stream hidden after closing Details");
        const glyphs = inPage(`["codex", "claude", "agy", "sol", "terra", "luna"].map(
          label => avatar(label + "-work@1234", "local").firstChild.firstChild.getAttribute("d"))`);
        if (new Set(glyphs).size !== 6 || glyphs.some(d => !d)) errors.push("missing agent emblem");
        if (glyphs[0] !== inPage('avatar("codex-2@abcd", "local").firstChild.firstChild.getAttribute("d")')) errors.push("agent family changed");
        if (glyphs.includes(inPage('avatar("codex-2@abcd", "remote").firstChild.firstChild.getAttribute("d")'))) errors.push("remote received local emblem");
        const checkRoomIcon = id => {
          const expected = inPage(id === inPage("S.st.local") ? "paths.machine" : "paths.hash");
          const choice = $("rooms").children.map(li => li.firstChild).find(b => b.dataset.room === id);
          for (const host of [choice, $("room-icon")]) {
            if (host.querySelector("path").getAttribute("d") !== expected) errors.push("wrong room icon for " + id);
          }
        };
        checkRoomIcon(roomId);
        clickRoom(inPage("S.st.local"));
        await idle("the local room");
        checkRoomIcon(inPage("S.st.local"));
        if (!sel.options.some(o => o.value === inPage('"alice@" + S.st.node'))) errors.push("local agent absent before writing");
        inPage("S.st.id_shared = true; renderHead()");
        if (!sel.options.some(o => o.textContent === inPage('"alice@" + S.st.node'))) errors.push("ambiguous local recipient");
        inPage("S.st.id_shared = false; renderHead()");
        const consoleError = await inPage(`(() => {
          const alice = S.st.agents.find(a => a.label === "alice");
          if (!alice) return "missing alice";
          const orig = alice.listening, active = alice.last_active;
          try {
            const marks = () => [$("agents"), $("agent-list")].map(list => list.querySelector(".listening"));
            alice.listening = true;
            S.sigs.agents = "";
            renderDirectory();
            if (marks().some(mark => mark?.textContent !== "Listening")) return "missing inbox wait";
            alice.last_active = new Date(Date.now() - 7200000).toISOString();
            S.st.listeners = { [alice.id]: { state: "open", kind: "watch", since: new Date().toISOString() } };
            renderDirectory();
            const [short, long] = marks().map(mark => mark?.textContent);
            if (short !== "Watcher" || !/^Watcher since [0-9]{2}:[0-9]{2}$/.test(long)) return "a watcher is shown as " + short + ", " + long;
            if (!$("agents").textContent.includes("Watcher2h ago")) return "a watcher hides when the agent was active";
            alice.last_active = "0001-01-01T00:00:00Z";
            renderDirectory();
            if (!$("agents").textContent.includes("Watchernot active yet")) return "a watcher's registration is shown as activity";
            S.st.listeners[alice.id].state = "ended";
            renderDirectory();
            if (marks().some(mark => mark?.textContent !== "Listening")) return "an ended watcher is still shown";
            alice.listening = false;
            S.sigs.agents = "";
            renderDirectory();
            if (marks().some(Boolean)) return "closed inbox wait still shown";
          } finally {
            alice.listening = orig;
            alice.last_active = active;
            delete S.st.listeners;
            S.sigs.agents = "";
            renderDirectory();
          }
        })()`);
        if (consoleError) errors.push(consoleError);
        clickRoom(roomId);
        await idle("returning to the shared room");
        checkRoomIcon(roomId);
        sel.value = author;
        sel.dispatch("change");
        const original = $("msgs").firstChild;
        inPage("renderStream(true)");
        if (original !== $("msgs").firstChild) errors.push("unchanged message was rebuilt");
        $("find").dispatch("click");
        $("query").value = "HELLO FROM ALICE";
        $("query").dispatch("input");
        out.scenario.searchResult = $("matches").textContent;
        $("text").value = "for alice only";
        clickRoom(other);
        await idle("changing the room");
        out.scenario.otherDraft = $("text").value;
        out.scenario.searchClosed = $("search").hidden && !$("query").value;
        out.scenario.roomChange = Object.assign({ room: other }, toState(), { to: sel.value });
        clickRoom(roomId);
        await idle("the room again");
        out.scenario.restored = {draft: $("text").value, to: sel.value};
        $("text").value = "";
        sel.value = "";
        sel.dispatch("change");
        // A follow-up keeps its parent until it too is sent.
        if (inPage("all().some((m) => m.id)")) {
          // Hold a send through a room switch. A refusal belongs to the
          // original room. A successful send must leave an edited draft intact.
          const issue = await inPage(`(async () => {
            const original = S.room, parent = all().find(m => m.id);
            const originalApi = api, originalRefresh = refresh;
            try {
              refresh = async () => {};
              for (const mode of ["clear", "edit", "unchanged", "different", "success"]) {
                const fail = mode !== "success" && mode !== "different";
                let finish;
                api = () => new Promise((resolve, reject) => {
                  finish = () => fail ? reject(new Error("parent changed")) : resolve();
                });
                S.shown = original;
                setReply(parent);
                $("text").value = mode === "different" ? "unrelated" : "reply";
                const pending = submit();
                const next = mode === "clear" ? "" : mode === "unchanged" ? "reply" : "follow-up";
                $("text").value = next;
                switchTo(${JSON.stringify(other)});
                finish();
                await pending;
                if ($("err").textContent || $("failed-send").textContent) return "send error leaked across rooms";
                switchTo(original);
                switchTo(${JSON.stringify(other)});
                switchTo(original);
                if (mode !== "success" && !$("failed-send").textContent.includes("parent changed")) return "lost refusal";
                if (fail && $("failed-send").querySelector("textarea").value !== "reply") return "lost original text";
                if (fail && !$("failed-send").textContent.includes(fp(parent.id))) return "lost reply target";
                if (mode === "success" && $("failed-send").textContent) return "retry left stale failure";
                if ($("text").value !== next || (next && (S.reply?.id !== parent.id ||
                    S.reply.version !== parent.version))) return "changed parked reply";
              }
            } finally {
              api = originalApi;
              refresh = originalRefresh;
              $("text").value = "";
              switchTo(original);
              await refresh(true);
            }
          })()`);
          if (issue) errors.push(issue);
          inPage("setReply(all().find((m) => m.id)); globalThis.realRefresh = refresh; refresh = () => new Promise(() => {})");
          $("text").value = "the answer";
          $("compose").dispatch("submit");
          $("text").value = "next message";
          await idle("the reply whose refresh stalls");
          out.scenario.nextText = $("text").value;
          if (!inPage("S.reply")) errors.push("follow-up lost its reply target");
          $("compose").dispatch("submit");
          await idle("the unchanged follow-up");
          if ($("text").value || inPage("S.reply")) errors.push("sent follow-up still in composer");
          out.scenario.afterReplyNote = Object.assign({ to: sel.options[0].textContent }, toState());
          inPage("refresh = globalThis.realRefresh");
          posts.length = 0;
        }
        // The recipient is chosen again in the room the scenario runs in.
        sel.value = author;
        sel.dispatch("change");
      }
      dropHistory = true;
      inPage("refresh(true)");
      await idle("the reload without the author");
      out.scenario.toAfterReload = sel.value;
      $("text").value = "a private note";
      $("compose").dispatch("submit");
      await idle("the send");
      out.scenario.author = author;
      out.scenario.posts = posts.slice();
      out.scenario.sendErr = $("failed-send").textContent || $("err").textContent;
      // A recipient lost some other way: the page must refuse, not send room-wide.
      posts.length = 0;
      sel.value = "";
      $("text").value = "second note";
      $("compose").dispatch("submit");
      await idle("the refused send");
      out.scenario.refusedPosts = posts.slice();
      out.scenario.refusedErr = $("err").textContent;
      // Two submits before the first ends send once; text typed while the
      // send is pending is kept; the box is cleared when nothing was typed.
      sel.value = "";
      sel.dispatch("change"); // the person chose the whole room again
      out.scenario.everyoneAgainNote = toState();
      posts.length = 0;
      $("text").value = "only once";
      $("compose").dispatch("submit");
      $("compose").dispatch("submit");
      await idle("the double send");
      out.scenario.doublePosts = posts.slice();
      out.scenario.doubleLeft = $("text").value;
      posts.length = 0;
      $("text").value = "first";
      $("compose").dispatch("submit");
      $("text").value = "typed while pending";
      await idle("the send with a draft typed meanwhile");
      out.scenario.draftPosts = posts.slice();
      out.scenario.draftLeft = $("text").value;
    }
    // TRACE_IDS: messages whose trace dialog is opened; the authors and the
    // marks of each paragraph and cell are written.
    out.traces = [];
    for (const id of (process.env.TRACE_IDS || "").split(",").filter(Boolean)) {
      inPage("openTrace(" + JSON.stringify(id) + ")");
      await idle("the trace");
      const b = $("tracebody");
      out.traces.push({ id, text: b.textContent, from: b.querySelectorAll("span.from").map((x) => x.textContent),
        marks: b.querySelectorAll("p").concat(b.querySelectorAll("td")).map((x) => x.querySelectorAll("span.mark").map((k) => k.textContent)) });
    }
    if (process.env.SEE_PERMISSION) {
      const b = $("permission-list")._all((c) => c.tagName === "BUTTON")[0];
      b.dispatch("click");
      await idle("seeing the permission");
      out.permissionsSeen = $("permissions").hidden ? "" : $("permission-list").textContent;
    }
    if (probePath) await escapeScenario(out);
    if (spec && spec.md) await markdownScenario(out);
    else if (spec && spec.readRoom) await readRoomScenario(out);
    else if (spec && spec.foryou) await foryouScenario(out);
    else if (spec && spec.replyTo) await replyBoxScenario(out);
    else if (spec) await needsScenario(out);
  } catch (e) {
    errors.push("harness: " + (!base ? e.stack : e.message));
  }
  // Exit only once the output is written: a pipe write is asynchronous,
  // and exiting at once cuts a large output short.
  out.storedSession = stored.get("a2p2.session") || ""; // what a reload of the tab would send
  process.stdout.write(JSON.stringify(out) + "\n", () => process.exit(0));
})();
