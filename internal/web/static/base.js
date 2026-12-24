"use strict";
// Shared by every file of the page: its state S and the helpers that make elements
// and write sizes and times. The files are plain scripts in one scope, loaded in
// the order of index.html; app.js is the last and starts the page.

const $ = (id) => document.getElementById(id);

const S = { st: null, counts: {}, unread: [], questions: [], replies: [], sent: [], waiting: 0, alerts: [], requests: [], room: null, msgs: [], older: [], notes: [], more: true, done: false, reply: null, sigs: {}, toSig: "", gen: 0, olderGen: 0, shown: null, historyVersion: null, outcome: "", risky: new Set(), qShown: new Map(), qDrawn: new Map(), fyShown: new Map(), fyDrawn: new Map(), raw: new Set(), bodies: new Map(), retries: [], notesShown: new Map(), boundary: "", toChosen: "" };

function el(tag, cls, ...kids) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  for (const k of kids) if (k != null) e.append(k.nodeType ? k : document.createTextNode(String(k)));
  return e;
}
function btn(label, cls, fn, title) {
  const b = el("button", cls, label);
  b.type = "button";
  if (title) b.title = title;
  b.addEventListener("click", (ev) => { ev.stopPropagation(); fn(ev); });
  return b;
}
// snippet is the start of a text on one line.
function snippet(text, n) {
  const cs = Array.from(text.trim().replace(/\s+/g, " "));
  return escapeDisplay(cs.slice(0, n).join("")) + (cs.length > n ? "..." : "");
}
const fp = (id) => String(id || "").slice(0, 8);

const plural = (n, word) => n + " " + word + (n === 1 ? "" : "s");

function sizeText(n) {
  n = Number(n) || 0;
  if (n < 1024) return plural(n, "byte");
  const units = ["KiB", "MiB", "GiB"];
  let v = n / 1024, u = 0;
  while (v >= 1024 && u < units.length - 1) { v /= 1024; u++; }
  return v.toFixed(1) + " " + units[u] + " (" + n + " bytes)";
}
function fmt(t) {
  const d = new Date(t), now = new Date();
  if (isNaN(d)) return "";
  const hm = d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
  return d.toDateString() === now.toDateString() ? hm : d.toLocaleDateString([], { month: "short", day: "numeric" }) + " " + hm;
}
function ago(t) {
  const s = Math.max(0, (Date.now() - new Date(t).getTime()) / 1000);
  if (s < 60) return "just now";
  if (s < 3600) return Math.floor(s / 60) + "m ago";
  if (s < 86400) return Math.floor(s / 3600) + "h ago";
  return Math.floor(s / 86400) + "d ago";
}

// What this browser remembers of the page: hidden rooms, the theme, the last room.
// Storage can be missing or refuse; the choice then lasts for this page only.
function recall(key) {
  try { return localStorage.getItem(key); } catch { return null; }
}
function remember(key, value) {
  try { localStorage.setItem(key, value); } catch {}
}
