"use strict";
// The title of the tab counts what waits, also while the tab is hidden.

module.exports = ({ html, win, ctx, document, $, idle, sleep, calls, stored, intervals }) => {
  // titleServer stands in for the daemon: a signed-in tab whose state the test
  // sets. It records every request the page makes.
  function titleServer() {
    const roomA = "1".repeat(64);
    const server = { calls: [], status: 200, state: {
      run: "r", room_versions: { [roomA]: 1 }, alerts: [], questions: [], requests: [], unread: [], unread_counts: {},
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
  let server;
  return { before() { server = titleServer(); }, run: () => titleScenario(server) };
};
