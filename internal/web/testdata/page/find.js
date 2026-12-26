"use strict";
// An old message is found from the find bar, and its thread is a place to answer.

module.exports = ({ ctx, document, Element, $, inPage, idle }) => async () => {
  const assert = require("node:assert/strict");
  const a = "1".repeat(64), b = "2".repeat(64);
  const status = { node: "a".repeat(64), local: a, human: "human@a", rooms: [{ id: a, label: "team" }, { id: b, label: "ops" }], agents: [] };
  const msg = (id, room, text) => ({ id, key: id, version: id, kind: "message", room, from: "alice@a", from_node: status.node, created: "2026-12-24T10:00:00Z", text });
  const root = msg("r".repeat(64), b, "the root"), hit = { ...msg("h".repeat(64), b, "x".repeat(200) + " PELICAN found"), thread: root.id, parent: root.id };
  const last = { ...msg("l".repeat(64), b, "newest"), thread: root.id };
  const asked = [];
  ctx.api = async (path) => {
    if (path.startsWith("/api/state")) return { status, room_versions: { [a]: 1, [b]: 1 } };
    if (path.startsWith("/api/thread")) return { entries: [root, hit, last] };
    if (path.startsWith("/api/search")) { asked.push(path); return { entries: path.includes("none") ? [] : [root, hit] }; }
    return { entries: [msg("m1", a, "only this is loaded")] };
  };
  const scrolled = [];
  Element.prototype.scrollIntoView = function () { scrolled.push(this.textContent); };
  inPage("signedOut = ''");
  await ctx.refresh(true);
  $("find").click();
  const type = (text) => { $("query").value = text; $("query").dispatch("input"); };
  const button = (box, text) => box.querySelectorAll("button").find(x => x.textContent === text);
  assert.ok($("find-all").hidden);
  type("loaded");
  $("query").dispatch("keydown", { key: "Enter" });
  assert.deepEqual([$("matches").textContent, asked.length, $("find-all").hidden], ["1 of 1", 0, false]);
  type("pelican");
  assert.equal($("matches").textContent, "No matches");
  $("query").dispatch("keydown", { key: "Enter" });
  await idle("the search");
  assert.deepEqual(asked, ["/api/search?limit=50&match=pelican"]);
  assert.match($("tracebody").textContent, /^2 messages, newest first\.alice@a in ops · .*PELICAN found/);

  // Its thread opens at the message, in its room, and takes an answer.
  scrolled.length = 0;
  button($("tracebody"), "Open thread").click();
  await idle("the thread");
  assert.equal(inPage("S.room"), b);
  assert.match(scrolled.at(-1), /PELICAN/);
  // A browser puts the focus on Close when the dialog opens; it stays there.
  $("trace").close();
  $("dialog-actions").replaceChildren($("traceclose"));
  $("trace").showModal = () => { $("trace").open = true; document.activeElement = $("traceclose"); };
  scrolled.length = 0;
  ctx.openThread(root.id);
  assert.equal(document.activeElement, $("traceclose"), "the dialog lost the focus");
  await idle("the thread alone");
  assert.match(scrolled.at(-1), /newest/);
  button($("dialog-actions"), "Reply").click();
  assert.deepEqual([$("trace").open, inPage("S.reply.id")], [false, root.id]);

  type("none");
  $("find-all").click();
  await idle("the search without a result");
  assert.equal($("tracebody").textContent, "No message in any room holds this text.");
};
