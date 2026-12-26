// Runs the scripts of ../static in Node with a small stand-in for the DOM
// (page/dom.js).
//
//   node page_harness.js SCENARIO                          page/SCENARIO.js, no server
//   node page_harness.js visit BASE_URL TOKEN ROOM_ID [PROBE_JSON]
//
// A visit makes real calls: fetch goes to BASE_URL with the token, so the data
// has the shape the daemon sends. It opens ROOM_ID (page/visit.js), then does
// what NEEDS_SPEC, TRACE_IDS and SEE_PERMISSION ask for, and prints one JSON
// object with what the test asserts on.
"use strict";
const fs = require("fs"), path = require("path"), vm = require("vm");
const [scenario, base, token = "", roomId, probePath] = process.argv.slice(2);
const statics = path.join(__dirname, "..", "static");
const html = fs.readFileSync(path.join(statics, "index.html"), "utf8");
const errors = [], posts = [];
const calls = []; // every POST the page made: {path, body}
// NEEDS_SPEC (JSON) drives needsScenario: see there.
const spec = process.env.NEEDS_SPEC_FILE ? JSON.parse(fs.readFileSync(process.env.NEEDS_SPEC_FILE, "utf8")) :
  process.env.NEEDS_SPEC ? JSON.parse(process.env.NEEDS_SPEC) : null;
// What a scenario and the page's fetch (page/server.js) tell each other.
const net = { paused: false, holdSend: null, releaseSend: null, dropHistory: false, seenLost: false };
const pauseDone = new Promise((r) => { net.pauseEnded = r; });
const stdinLine = () => new Promise((r) => { process.stdin.once("data", r); });
const stored = new Map(); // sessionStorage
const intervals = []; // what the script registered with setInterval
const { Element, document, root, scripts } = require("./page/dom.js")(html, spec && spec.offscreen);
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

// The page of another computer in the scenario "remote".
// A narrow window in the scenario "narrow", else a wide one.
const narrow = scenario === "narrow";
const win = {
  innerHeight: 800,
  document,
  location: { hash: "#" + encodeURIComponent(token), pathname: "/", search: scenario === "remote" ? "?computer=" + "b".repeat(64) : "", assign(to) { this.assigned = to; }, reload() { this.reloaded = true; } },
  history: { replaceState() {} },
  // The tab's storage starts empty, as a new tab's does.
  sessionStorage: { getItem: (k) => (stored.has(k) ? stored.get(k) : null), setItem: (k, v) => stored.set(k, String(v)), removeItem: (k) => stored.delete(k) },
  matchMedia: (q) => ({ matches: narrow || !q.includes("max-width"), addEventListener() {} }),
  requestAnimationFrame: (f) => setTimeout(f, 0),
  // the script's own polling is not started; the scenario calls refresh, or runs what was registered
  listeners: {}, addEventListener: (ev, fn) => { win.listeners[ev] = fn; },
  setInterval: (fn, ms) => { intervals.push({ fn, ms }); return 0; },
  // Without AbortSignal, whose timeout and any the oldest browsers do not have.
  setTimeout, clearTimeout, AbortController, console, Date, JSON, Promise, Set, Map, Math, URL, URLSearchParams, Uint8Array, crypto,
  Error, String, Number, Array, Object, RegExp, Boolean, isNaN, parseInt,
  encodeURIComponent, decodeURIComponent,
};
win.window = win;
process.on("uncaughtException", (e) => errors.push("uncaught: " + e.message));
process.on("unhandledRejection", (e) => errors.push("unhandled: " + (e && e.message)));
const preferences = new Map(/^(updates-default|narrow)$/.test(scenario) ? [] : [["a2p2.updatesCollapsed", "true"]]);
if (!base) win.localStorage = {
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
const page = { fs, html, win, ctx, document, root, Element, $, inPage, idle, sleep, stdinLine, calls, posts, net, spec, stored, intervals,
  preferences, errors, roomId, base, probePath, pauseDone, tracked };
const load = (name) => require("./page/" + name + ".js")(page);
win.fetch = load("server");

(async () => {
  const out = { errors, scenario: {} };
  try {
    out.appHiddenBefore = $("app").hidden;
    const offline = base ? null : load(scenario);
    offline?.before?.();
    // every script index.html names, in order
    for (const src of scripts) vm.runInContext(fs.readFileSync(path.join(statics, src), "utf8"), ctx, { filename: src });
    if (offline) {
      const result = await (offline.run || offline)();
      process.stdout.write(result ? JSON.stringify(result) : "ok", () => process.exit(0));
      return;
    }
    await idle("the first refresh");
    out.connectionHidden = $("connection").hidden;
    out.connection = $("connection").hidden ? "" : $("connection").textContent;
    out.appHidden = $("app").hidden;
    out.authfailHidden = $("authfail").hidden;
    out.authwhy = $("authwhy").textContent;
    if (out.appHidden && !out.authfailHidden) throw new Error("signed out: " + out.authwhy);
    await load("checks")();
    await load("visit")(out);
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
    if (probePath) await load("text").escapeScenario(out);
    if (spec && spec.md) await load("text").markdownScenario(out);
    else if (spec && spec.readRoom) await load("readroom")(out);
    else if (spec && spec.foryou) await load("needs").foryouScenario(out);
    else if (spec && spec.replyTo) await load("needs").replyBoxScenario(out);
    else if (spec) await load("needs").needsScenario(out);
  } catch (e) {
    errors.push("harness: " + (!base ? e.stack : e.message));
  }
  // Exit only once the output is written: a pipe write is asynchronous,
  // and exiting at once cuts a large output short.
  out.storedSession = stored.get("a2p2.session") || ""; // what a reload of the tab would send
  process.stdout.write(JSON.stringify(out) + "\n", () => process.exit(0));
})();
