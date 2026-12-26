"use strict";
// The page's fetch: every call goes to the real server at base, and a spec can
// hold, lose, refuse or change an answer on the way.

module.exports = ({ base, spec, net, calls, posts, errors, inPage, idle, sleep, stdinLine, tracked }) => {
  return async (p, o) => {
    const path = String(p);
    if (o && o.method === "POST") calls.push({ path, body: JSON.parse(o.body || "null") });
    if (spec && o && o.method === "POST" && path === "/api/send" && (net.holdSend || spec.failSend)) {
      if (net.holdSend) await net.holdSend;
      // The reply is refused by the daemon (a room it does not have).
      if (spec.failSend) o = { ...o, body: JSON.stringify({ ...JSON.parse(o.body), room: "zzzz" }) };
    }
    if (spec && o && o.method === "POST" && path === "/api/ack") {
      // Held once, so that the test can change the room while the press is under way.
      if (spec.pause && !net.paused) {
        net.paused = true;
        // The held reply ends (it fails) while the press waits for this report.
        if (spec.releaseOnPause && net.releaseSend) {
          // wait for the page's own event: the held reply has ended and its card is free again
          const busyBefore = inPage("answering.size");
          net.releaseSend();
          for (let n = 0; inPage("answering.size") >= busyBefore; n++) {
            if (n > 1000) { errors.push("the held reply did not end"); break; }
            await sleep(5);
          }
        }
        process.stdout.write("PAUSE\n"); await stdinLine();
        // refreshPaused: the page sees the change while the report is still held.
        if (spec.refreshPaused) { inPage("refresh(true)"); await idle("a refresh during the press"); }
        net.pauseEnded(); }
      // failId: the report of this message fails like a dropped connection.
      if (spec.failId && JSON.parse(o.body).id === spec.failId) throw new Error("network down");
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
    // loseSeen, loseAck: the daemon does it and the answer is lost.
    const lost = (spec?.loseSeen && path === "/api/seen") || (spec?.loseAck && path === "/api/ack");
    if (lost && !net.lost) {
      net.lost = true;
      await tracked(fetch(new URL(path, base), { ...o, headers: { ...o.headers, Origin: new URL(base).origin } }));
      throw new Error("network down");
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
    if (spec && spec.asksLater && net.paused && (path === "/api/state" || path.startsWith("/api/state?room="))) {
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
    if (net.dropHistory && path.startsWith("/api/state?room=")) {
      return tracked(fetch(new URL(path, base), o).then(async r => {
        const h = new Headers(r.headers);
        h.delete("content-length");
        return new Response(JSON.stringify({ ...await r.json(), room_versions: { [new URL(path, base).searchParams.get("room")]: "empty" } }), { status: r.status, headers: h });
      }));
    }
    // The daemon's own answer, emptied: its headers (the run) are kept.
    if (net.dropHistory && path.startsWith("/api/history")) {
      return tracked(fetch(new URL(path, base), o).then((r) => {
        const h = new Headers(r.headers);
        h.delete("content-length");
        return new Response(JSON.stringify({ entries: [] }), { status: r.status, headers: h });
      }));
    }
    if (net.inReadRoomScenario && spec && spec.switchDuringCheckRun && path === "/api/state?check=1" && !net.switchTriggered) {
      net.switchTriggered = true;
      return tracked(new Promise((resolve, reject) => {
        if (o && o.signal) {
          o.signal.addEventListener("abort", () => {
            net.abortedCheckRun = true;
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
      net.readRoomActive++;
      if (net.readRoomActive > net.readRoomMaxConcurrent) net.readRoomMaxConcurrent = net.readRoomActive;
      const delayFirst = !net.readRoomDelayed && path.startsWith("/api/state?room=");
      if (delayFirst) net.readRoomDelayed = true;
      return tracked((async () => {
        try {
          if (delayFirst) await new Promise((r) => setTimeout(r, 30));
          return await fetch(new URL(path, base), o);
        } finally {
          net.readRoomActive--;
        }
      })());
    }
    return tracked(fetch(new URL(path, base), o));
  };
};
