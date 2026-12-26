"use strict";
// Which polls read the history again.

module.exports = ({ ctx, $, inPage, idle, calls }) => {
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
      if (path.startsWith("/api/state")) return { status, room_versions: { local: version, other: version } };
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
  return historyScenario;
};
