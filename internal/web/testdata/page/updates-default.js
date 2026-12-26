"use strict";
// The Updates panel opens when work arrives and closes when none is left.

module.exports = ({ ctx, document, $, errors }) => {
  async function run() {
    const assert = require("node:assert/strict");
    const toggle = $("toggle-updates");
    const close = $("close-updates");
    toggle.focus = () => { document.activeElement = toggle; };
    const roomA = "1".repeat(64);
    const baseStatus = { node: "a".repeat(64), local: roomA, human: "human@a", rooms: [{ id: roomA, label: "alpha" }], agents: [] };
    let questions = [];
    ctx.api = async (path) => {
      if (path.startsWith("/api/state")) return { status: baseStatus, room_versions: { [roomA]: 1 }, questions };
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
  }
  return run;
};
