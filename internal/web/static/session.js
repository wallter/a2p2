"use strict";
// The connection to the daemon: the session of this tab, the calls to the API and
// what the person sees when the session is over.

let token = "", run = "", code = "", signedOut = "", verified = false;
const NOT_CONNECTED = "Not connected to this machine's a2p2 daemon, so nothing was sent. The page retries on its own.";
try { token = sessionStorage.getItem("a2p2.session") || ""; run = sessionStorage.getItem("a2p2.run") || ""; } catch (e) {  }
if (location.hash.length > 1) {
  try {
    const h = decodeURIComponent(location.hash.slice(1));
    if (h.startsWith("c=")) code = h.slice(2);
  } catch (e) {}
}
// A fresh link pasted into this tab changes only the part after #.
addEventListener("hashchange", () => { if (location.hash.startsWith("#c=")) location.reload(); });
history.replaceState(null, "", location.pathname + location.search);

const skipped = Symbol("view changed");
async function api(path, body, stillCurrent, signal) {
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
    const r = await fetch(path, opt);
    let j = null;
    try { j = await r.json(); } catch (e) { if (signal?.aborted) throw e; }
    if (signal?.aborted) throw signal.reason || new Error("aborted");
    if (r.status === 401) { showAuthFail(); throw new Error("unauthorized"); }
    if (!fromRun(r)) throw new Error(signedOut || "request failed (" + r.status + ")");
    if (!r.ok) throw Object.assign(new Error((j && j.error) || "request failed (" + r.status + ")"), { status: r.status });

    if (path === "/api/send" && (!j || !body?.room || j.room !== body.room ||
        typeof j.id !== "string" || !/^[0-9a-f]{64}$/.test(j.id))) {
      throw new Error("Missing or mismatched send receipt.");
    }
    if (isState && (!j || j.run !== run)) {
      showAuthFail("This page belongs to an earlier run of the a2p2 daemon, or something else answers on its port.");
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
    try { await api("/api/state?check=1", undefined, undefined, signal); } catch (e) { if (signal?.aborted) throw e; }
  }
  if (signal?.aborted) throw signal.reason || new Error("aborted");
  if (signedOut) throw new Error(signedOut);
  if (!verified) throw new Error(NOT_CONNECTED);
}

function fromRun(r) {
  const h = r.headers.get("A2P2-Run");
  if (h && h === run) return true;
  if (!h && !r.ok) return false;
  showAuthFail("This page belongs to an earlier run of the a2p2 daemon, or something else answers on its port.");
  return false;
}

function showAuthFail(why) {
  signedOut = "signed out";
  renderTitle(0);
  if ($("info").open) $("info").close();
  if ($("trace").open) $("trace").close();
  token = "";
  try { sessionStorage.removeItem("a2p2.session"); sessionStorage.removeItem("a2p2.run"); } catch (e) {  }
  if (why) $("authwhy").textContent = why;
  $("connection").hidden = true; $("app").hidden = true; $("authfail").hidden = false;
}

async function trade() {
  const r = await fetch("/api/session", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ code }) });
  let j = null;
  try { j = await r.json(); } catch (e) {  }
  if (!r.ok || !j || !j.session) { token = ""; showAuthFail((j && j.error) || "This link did not work (" + r.status + ")."); return; }
  token = j.session; run = j.run || "";
  try { sessionStorage.setItem("a2p2.session", token); sessionStorage.setItem("a2p2.run", run); } catch (e) {  }
}
