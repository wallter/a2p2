"use strict";
// Another computer on this page. The address names it (?computer=ID), and a loaded
// page belongs to one computer for good: choosing another one loads the page anew,
// so that no draft, reply or call under way can end at the wrong one. The daemon
// here passes a closed list of operations on; this file makes of their answers
// what the rest of the page knows from /api.

const far = new URLSearchParams(location.search).get("computer") || "";
// What a tab or this browser keeps for a computer has that computer in its key.
const ofComputer = (key) => far ? key + "." + far : key;
// What the other computer says of itself, in the words of this page.
// A third computer's person may well be the one who reads this.
const there = (text) => !far ? text : text.replace("this machine", "that machine").replace("This machine", "That machine").replace(", not you", "");

const farNow = { name: "", may: ["see"], trouble: null, data: null, prompts: [], promptsAt: "" };
try { farNow.name = sessionStorage.getItem(ofComputer("a2p2.name")) || ""; } catch {}
const farName = () => escapeDisplay(farNow.name || "") || fp(far);

// How often everything is asked again although nothing seems to have changed, and
// how long after a trouble the computer is asked once more.
const FAR_ALL_AGAIN = 30000;
const FAR_RETRY = { not_reachable: 10000, busy: 10000, not_allowed: 60000, too_old: 60000 };

async function farApi(path, body, stillCurrent, signal) {
  const u = new URL(path, "http://page"), op = u.pathname.slice("/api/".length);
  const args = Object.fromEntries(u.searchParams);
  if (stillCurrent && !stillCurrent()) return skipped;
  if (body !== undefined) {
    if (op === "send" || op === "ack") return farWrite(op, body, signal);
  } else switch (op) {
    case "state": return farState(signal);
    case "history": return farHistory(args, signal);
    case "thread": return farThread(args, signal);
    case "writers": return (await askFar("rooms", args, signal)).rooms[0]?.agents || [];
    case "search": case "trace": case "sessions": return askFar(op, args, signal);
  }
  throw new Error("this works only at that computer");
}

const farPath = (op) => "/api/remote/" + encodeURIComponent(far) + "/" + op;
function askFar(op, args, signal) {
  const q = new URLSearchParams(args || {}).toString();
  return localApi(farPath(op) + (q ? "?" + q : ""), undefined, undefined, signal);
}

// farState asks one small question each time, and for the rest only after a change.
async function farState(signal) {
  await localApi("/api/state?check=1", undefined, undefined, signal);
  const t = farNow.trouble;
  if (t && Date.now() < t.next) throw t.error;
  try {
    const st = await askFar("status", null, signal);
    let d = farNow.data;
    if (!d || d.changed !== st.changed || Date.now() - d.at > FAR_ALL_AGAIN) {
      const [list, mail, who, waiting] = await Promise.all(
        [askFar("rooms", null, signal), askFar("mail", null, signal), askFar("agents", null, signal),
          st.waiting ? askFar("requests", null, signal) : { requests: [] }]);
      d = farNow.data = { changed: st.changed, at: Date.now(), list, mail, who, waiting };
    }
    if ((st.prompts || "") !== farNow.promptsAt) {
      farNow.prompts = st.prompts ? (await askFar("prompts", null, signal)).prompts : [];
      farNow.promptsAt = st.prompts || "";
    }
    farNow.trouble = null;
    farNow.may = st.may || ["see"];
    if (st.name !== farNow.name) {
      farNow.name = st.name;
      try { sessionStorage.setItem(ofComputer("a2p2.name"), st.name); } catch {}
    }
    renderWhere();
    return {
      status: { node: far, name: st.name, human: st.human, local: st.local, rooms: d.list.rooms, agents: d.who.agents || [], listeners: d.who.listeners },
      agents_omitted: d.who.agents_omitted, idle_after_s: d.who.idle_after_s, history_version: st.changed,
      room_activity: d.mail.activity, human_mentions: d.mail.mentions,
      questions: d.mail.questions, replies: d.mail.replies, requests: d.waiting.requests, prompts: farNow.prompts,
    };
  } catch (e) {
    if (FAR_RETRY[e.code]) {
      const since = t?.error.code === e.code ? t.since : new Date();
      farNow.trouble = { error: e, since, next: Date.now() + FAR_RETRY[e.code] };
      renderWhere();
    }
    throw e;
  }
}

// An answer holds at most so many bytes: go on until there is what was asked for.
async function farHistory({ limit, ...args }, signal) {
  let entries = [], more = true;
  while (more && entries.length < limit) {
    const p = await askFar("history", { ...args, limit: limit - entries.length }, signal);
    entries = p.entries.concat(entries);
    more = p.more && p.entries.length > 0;
    args.before = entries[0]?.id;
  }
  return { entries };
}
async function farThread({ id }, signal) {
  const entries = [];
  for (let more = true, after, round = 0; more && round < 40; round++) {
    const p = await askFar("thread", after ? { id, after } : { id }, signal);
    entries.push(...p.entries);
    after = p.entries[p.entries.length - 1]?.id;
    more = p.more && !!after;
  }
  return { entries };
}

// The key of a write stays the same until that write succeeds, also over a reload:
// the same words, sent again after an error, are written once.
const farKeys = new Map();
try { for (const [what, key] of JSON.parse(sessionStorage.getItem(ofComputer("a2p2.keys"))) || []) farKeys.set(what, key); } catch {}
const keepFarKeys = () => { try { sessionStorage.setItem(ofComputer("a2p2.keys"), JSON.stringify([...farKeys])); } catch {} };
async function farWrite(op, body, signal) {
  const what = op + " " + JSON.stringify(body);
  if (!farKeys.has(what)) {
    farKeys.set(what, Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, "0")).join(""));
    keepFarKeys();
  }
  const done = await localApi(farPath(op), { ...body, key: farKeys.get(what) }, undefined, signal);
  farKeys.delete(what);
  keepFarKeys();
  return done;
}

// farHint says that something is done only there.
const farHint = (what) => el("p", "sub", what + " at ", iso(farName()), " itself, on its own page or in its terminal.");
