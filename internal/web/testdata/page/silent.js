"use strict";
// Calls that get no answer end, and the page says so; what the page draws of an alert.

module.exports = ({ win, stored, $, inPage, preferences, idle }) => {
  const room = "1".repeat(64), limits = [], asked = [], open = new Map();
  const status = { node: "a".repeat(64), local: room, human: "human@a", rooms: [{ id: room, label: "team" }], agents: [] };
  let alerts = [], mode = "up";
  const answer = (body, more = {}) => new Response(JSON.stringify(body), { headers: { "A2P2-Run": "r" }, ...more });
  const never = (signal) => new Promise((_, no) => signal.addEventListener("abort", () => no(signal.reason)));
  function before() {
    stored.set("a2p2.session", "t");
    stored.set("a2p2.run", "r");
    preferences.set("a2p2.room", room);
    win.location.hash = "";
    // The clock of the limits: a test ends them, not the time.
    win.setTimeout = (end, ms) => {
      if (ms < 10000) return setTimeout(end, ms);
      limits.push(ms);
      open.set(limits.length, end);
      return limits.length;
    };
    win.clearTimeout = (id) => { if (!open.delete(id)) clearTimeout(id); };
    win.fetch = async (path, o) => {
      asked.push(path);
      if (mode === "held" || mode === "send held" && path === "/api/send") return never(o.signal);
      if (mode === "cut") return { status: 200, ok: true, headers: new Headers({ "A2P2-Run": "r" }), json: () => never(o.signal) };
      if (mode === "refused") return answer({ error: "off", code: "not_reachable" }, { status: 502 });
      if (mode === "stranger") return new Response("{}", { status: 502 });
      return answer(path.startsWith("/api/state") ? { run: "r", status, room_versions: { [room]: 1 }, alerts } : { entries: [], sessions: [] });
    };
  }
  const endAll = () => { for (const end of [...open.values()]) end(); };
  const settle = () => new Promise((r) => setTimeout(r, 5));
  async function run() {
    const assert = require("node:assert/strict");
    await idle("the first load");
    for (mode of ["held", "cut"]) {
      assert.equal(open.size, 0, "the limit of a call that has ended runs on");
      limits.length = 0;
      const refresh = inPage("refresh()");
      await settle();
      assert.deepEqual(limits, [15000]);
      assert.ok(inPage("busy"));
      endAll();
      await refresh;
      assert.deepEqual([$("connection").hidden, $("connection").textContent], [false, "a2p2 is not answering. Retrying."], mode);
    }
    mode = "up";
    await inPage("refresh()");
    assert.ok($("connection").hidden);

    // Nobody knows whether a write that got no answer was done.
    mode = "send held";
    $("text").value = "hello";
    $("compose").dispatch("submit");
    await settle();
    endAll();
    await settle();
    assert.match($("failed-send").textContent, /Send unconfirmed/);
    assert.equal($("text").value, "hello");

    // Who asked can end a call too, before it begins and later, and is let go of after it.
    for (const early of [true, false]) {
      const asker = new AbortController(), s = asker.signal, why = new Error("room switched");
      let listeners = 0;
      const add = s.addEventListener.bind(s), remove = s.removeEventListener.bind(s);
      s.addEventListener = (...a) => { listeners++; add(...a); };
      s.removeEventListener = (...a) => { listeners--; remove(...a); };
      if (early) asker.abort(why);
      const call = inPage("within")(20000, s, (ends) => ends.aborted ? Promise.reject(ends.reason) : never(ends));
      if (!early) asker.abort(why);
      await assert.rejects(call, why);
      assert.deepEqual([listeners, open.size], [0, 0]);
    }

    // Another computer has longer, but for the status that is asked first.
    assert.deepEqual(["status", "history", "send"].map((op) => inPage("waitFor")("/api/remote/b/" + op)), [15000, 35000, 35000]);

    // An answer to the status proves the run: nothing is asked before it, and what follows a read needs no more.
    const call = (path, body) => inPage("localApi")(path, body);
    for (mode of ["up", "refused"]) {
      inPage("verified = false");
      asked.length = 0;
      await call("/api/remote/b/status").catch(() => {});
      mode = "up";
      await call("/api/remote/b/history");
      assert.deepEqual(asked.splice(0), ["/api/remote/b/status", "/api/remote/b/history"]);
    }
    await call("/api/remote/b/ack", {});
    assert.deepEqual(asked.splice(0), ["/api/state?check=1", "/api/remote/b/ack"], "a write goes out without a check");
    mode = "stranger";
    await call("/api/remote/b/status").catch(() => {});
    mode = "up";
    await assert.rejects(call("/api/remote/b/history"), /not running/);

    // Every alert is drawn, whatever its kind, and escaped.
    alerts = [{ kind: "new kind", id: "", room: "", text: "the disk is full\u202e" }, { kind: "fork", id: "f", room, text: "two entries" },
      { kind: "removed", id: "", room, text: "room team: ask an admin" }];
    await inPage("refresh()");
    assert.deepEqual($("alerts").children.map((a) => a.textContent),
      ["the disk is full\\u{202e}", "In \u2068team\u2069: two entries".replace(/[\u2068\u2069]/g, ""), "room team: ask an admin"]);
    assert.equal($("needs-title").textContent, "Needs you (3)");

    // The first page has no session: it says what one is and how to connect it.
    inPage("boardOf(far)").at = 0;
    inPage("showSessions(true)");
    await idle("the sessions");
    await settle();
    assert.ok(!$("sessions-help").hidden && $("sessions-help").textContent.includes("a2p2 install claude"), $("sessions-state").textContent);
    assert.equal($("install-tip").hidden, false);
  }
  return { before, run };
};
