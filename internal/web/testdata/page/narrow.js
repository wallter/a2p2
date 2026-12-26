"use strict";
// A phone: it starts at the sessions, Updates is closed and its button says how much
// waits. A fresh link pasted into the tab is taken.

module.exports = ({ win, ctx, $, inPage, preferences }) => async () => {
  const assert = require("node:assert/strict");
  const room = "1".repeat(64), last = "2".repeat(64);
  preferences.set("a2p2.room", last);
  const status = { node: "a".repeat(64), local: room, human: "human@a", rooms: [{ id: room, label: "alpha" }, { id: last, label: "beta" }], agents: [] };
  const questions = [{ id: "q1", key: "q1", version: "1", from: "alice@a", room, text: "Which one?" }];
  let sent = [];
  ctx.api = async (path) => path.startsWith("/api/state") ? { status, room_versions: { [room]: 1, [last]: 1 }, questions, sent } : { entries: [] };
  inPage("signedOut = ''");
  await ctx.refresh(true);
  assert.equal(inPage("S.room"), last, "the page does not open the last room");
  assert.equal(inPage("document.body.dataset.view"), "sessions");
  assert.equal($("aside").hidden, true);
  assert.equal($("toggle-updates").textContent, "Updates (1)");
  $("toggle-updates").click();
  assert.equal($("aside").hidden, false);
  assert.equal($("toggle-updates").textContent, "Updates (1)");
  // What agents did while the person was away is one more section of Updates.
  sent = [{ request: "r", agent: "alice@a", room, at: "2026-12-24T10:00:00Z", files: [{ name: "log.txt", size: 3 }] }];
  await ctx.refresh(true);
  assert.ok($("aside").contains($("permissions")) && !$("permissions").hidden);

  win.location.hash = "#x=1";
  win.listeners.hashchange();
  assert.ok(!win.location.reloaded);
  win.location.hash = "#c=fresh";
  win.listeners.hashchange();
  assert.ok(win.location.reloaded);
};
