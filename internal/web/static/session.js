"use strict";
// The connection to the daemon: the session of this tab, the calls to the API and
// what the person sees when the session is over. A phone that signed in at the door
// (package door) has no link: it gets a session for its cookie, as often as it needs one.

let token = "", run = "", code = "", signedOut = "", verified = false;
const SIGNED_OUT = "This tab is signed out: a2p2 restarted, or its link was opened a second time.";
const OTHER_RUN = "This page belongs to an earlier run of the a2p2 daemon, or something else answers on its port.";
try { token = sessionStorage.getItem("a2p2.session") || ""; run = sessionStorage.getItem("a2p2.run") || ""; } catch (e) {  }
if (location.hash.length > 1) {
  try {
    const h = decodeURIComponent(location.hash.slice(1));
    if (h.startsWith("c=")) code = h.slice(2);
  } catch (e) {}
}
// The local page is never served over HTTPS, the door always is.
const door = location.protocol === "https:";
if (door) {
  code = token ? "" : "door";
  try { sessionStorage.removeItem("a2p2.opening"); } catch (e) {}
}
// To who holds a phone, "this computer" is not the one that serves the page.
const onPhone = (text) => door ? text.replaceAll("this computer", "the computer you signed in at") : text;
// A fresh link pasted into this tab changes only the part after #.
addEventListener("hashchange", () => { if (location.hash.startsWith("#c=")) location.reload(); });
history.replaceState(null, "", location.pathname + location.search);

let renewing = null; // the new session that is under way
const skipped = Symbol("view changed");
function api(...call) { return far ? farApi(...call) : localApi(...call); }
async function localApi(path, body, stillCurrent, signal, renewed) {
  if (signedOut) throw new Error(signedOut);
  const isState = path === "/api/state" || path.startsWith("/api/state?");
  if (!isState) await checkRun(body !== undefined, signal);
  if (signal?.aborted) throw signal.reason || new Error("aborted");
  if (stillCurrent && !stillCurrent()) return skipped;
  const opt = { headers: { Authorization: "Bearer " + token } };
  if (signal) opt.signal = signal;
  if (body !== undefined) {
    opt.method = "POST";
    opt.headers["Content-Type"] = "application/json";
    opt.body = JSON.stringify(body);
  }
  try {
    const r = await fetch(path, opt).catch((e) => {
      throw signal?.aborted ? e : Object.assign(new Error("a2p2 is not answering"), { offline: true });
    });
    let j = null;
    try { j = await r.json(); } catch (e) { if (signal?.aborted) throw e; }
    if (signal?.aborted) throw signal.reason || new Error("aborted");
    if (r.status === 401 && door && !renewed) {
      if (opt.headers.Authorization === "Bearer " + token) await (renewing ||= trade().finally(() => { renewing = null; }));
      return await localApi(path, body, stillCurrent, signal, true);
    }
    if (r.status === 401) { showAuthFail(SIGNED_OUT); throw new Error("unauthorized"); }
    if (!fromRun(r)) throw new Error(signedOut || "request failed (" + r.status + ")");
    if (!r.ok) throw Object.assign(new Error((j && j.error) || "request failed (" + r.status + ")"), { status: r.status, code: j?.code });

    if (path.endsWith("/send") && (!j || !body?.room || j.room !== body.room ||
        typeof j.id !== "string" || !/^[0-9a-f]{64}$/.test(j.id))) {
      throw new Error("Missing or mismatched send receipt.");
    }
    if (isState && (!j || j.run !== run)) {
      showAuthFail(OTHER_RUN);
      throw new Error(signedOut);
    }
    if (isState) verified = true;
    return j;
  } catch (e) {
    if (signal?.aborted) throw e;
    if (isState) verified = false;
    throw e;
  }
}

async function checkRun(post, signal) {
  if (post) {
    try { await localApi("/api/state?check=1", undefined, undefined, signal); } catch (e) { if (signal?.aborted) throw e; }
  }
  if (signal?.aborted) throw signal.reason || new Error("aborted");
  if (signedOut) throw new Error(signedOut);
  if (!verified) throw Object.assign(new Error(onPhone("a2p2 is not running on this computer")), { unsent: true });
}

function fromRun(r) {
  const h = r.headers.get("A2P2-Run");
  if (h && h === run) return true;
  if (!h && !r.ok) return false;
  showAuthFail(OTHER_RUN);
  return false;
}

// signOut ends the permission of this phone and leaves nothing of the page in it.
async function signOut() {
  if (!confirm("Sign this device out? To use it again, somebody has to allow it at the computer.")) return;
  try {
    await localApi("/api/door/out", {});
  } catch (e) {
    if (!signedOut) return alert("Not signed out: " + e.message);
  }
  try { sessionStorage.clear(); localStorage.clear(); } catch (e) {}
  location.replace("/?out");
}

function showAuthFail(why) {
  signedOut = "signed out";
  renderTitle(0);
  if ($("info").open) $("info").close();
  if ($("trace").open) $("trace").close();
  token = "";
  try { sessionStorage.removeItem("a2p2.session"); sessionStorage.removeItem("a2p2.run"); } catch (e) {  }
  if (why) $("authwhy").textContent = why;
  $("authkept").hidden = !keepDrafts();
  $("connection").hidden = $("where").hidden = $("app").hidden = true; $("authfail").hidden = door;
  if (door) location.replace("/"); // it shows the sign-in, or the page anew
}

const askSession = (body) => fetch("/api/session", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });

// A phone is often without a connection for a moment: only a plain no ends its session.
async function doorSession() {
  for (;;) {
    const r = await askSession({}).catch(() => null);
    if (r && (r.ok || r.status === 401)) return r;
    $("connection").textContent = "The computer does not answer. Trying again.";
    $("connection").hidden = false;
    await new Promise((done) => setTimeout(done, 2000));
  }
}

async function trade() {
  const r = await (door ? doorSession() : askSession({ code }));
  let j = null;
  try { j = await r.json(); } catch (e) {  }
  if (!r.ok || !j || !j.session) { token = ""; showAuthFail((j && j.error) || "This link did not work (" + r.status + ")."); return; }
  token = j.session; run = j.run || "";
  try { sessionStorage.setItem("a2p2.session", token); sessionStorage.setItem("a2p2.run", run); } catch (e) {  }
}
