"use strict";
// What needs the person: a question says where it comes from and hands the focus on
// when it is answered, a request folds what a person cannot judge, and the roster
// marks the agent that asked.

module.exports = ({ ctx, document, Element, $, inPage }) => async () => {
  const assert = require("node:assert/strict");
  const room = "1".repeat(64), sha = "cd".repeat(48), terms = "ab".repeat(48);
  const status = { node: "a".repeat(64), local: room, human: "human@a", rooms: [{ id: room, label: "team" }],
    agents: [{ id: "bob@a", label: "bob", last_seen: new Date().toISOString() }, { id: "eve@a", label: "eve", last_seen: new Date().toISOString() }] };
  const ask = (id, choices) => ({ id: id.repeat(64), key: id, version: id, kind: "message", from: "bob@a", from_this_machine: true,
    to: ["human@a"], room, text: "Which?", choices });
  let questions = [ask("1", ["A", "B"]), ask("2")], opened;
  const requests = [{ id: "q_" + "3".repeat(32), kind: "send_files", room, room_label: "team", agent: "bob@a", to: ["everyone"], members: 1,
    text: "THE SENTENCE", body: "report", terms, files: [{ path: "/tmp/r.txt", name: "r.txt", size: 1, sha384: sha, links: 2 }] }];
  ctx.api = async (path, body) => {
    if (path.startsWith("/api/state")) return { status, room_versions: { [room]: 1 }, questions, requests, idle_after_s: 1000 };
    if (path === "/api/seen") return { results: body.entries.map(e => ({ key: e.key, ok: true })) };
    if (path === "/api/send") questions = questions.slice(1);
    return { entries: [] };
  };
  ctx.openThread = (id, held) => { opened = [id, held]; };
  Element.prototype.focus = function () { document.activeElement = this; };
  inPage("signedOut = ''");
  await ctx.refresh(true);

  // Questions first, then requests.
  const cards = $("needs").querySelectorAll("div.qcard");
  assert.equal(cards.length, 3);
  assert.equal(cards[2].dataset.id, requests[0].id);
  assert.equal($("questions-title").textContent + $("requests-title").textContent, "Questions (2)Requests (1)");

  // Who asks, what is sent and to whom shows; the digests and the ids are folded.
  const folded = cards[2].querySelector("details"), all = cards[2].textContent, shown = all.replace(folded.textContent, "");
  for (const want of ["Send 1 file?", "bob@a", "everyone in the room (1 member)", "report", "/tmp/r.txt", "1 byte", "2 names on disk"]) assert.ok(shown.includes(want), want);
  for (const want of [sha, terms, room, "THE SENTENCE"]) assert.ok(!shown.includes(want) && folded.textContent.includes(want), want);
  assert.ok(!folded.open);

  // The roster marks bob, and leads to his question.
  const row = label => $("agents").querySelectorAll("button").find(b => b.textContent.includes(label));
  assert.ok(row("bob").textContent.includes("asked you") && !row("eve").textContent.includes("asked you"));
  row("bob").click();
  assert.equal(document.activeElement.dataset.key, "1");
  ctx.showNeed();
  assert.equal(document.activeElement, cards[0], "the skip link does not lead to the first question");
  assert.equal($("aside").hidden, false);

  const button = (card, text) => card.querySelectorAll("button").find(b => b.textContent === text);
  button(cards[0], "Open thread").click();
  assert.deepEqual(opened, ["1".repeat(64), "1".repeat(64)]);
  button(cards[0], "A").focus();
  await ctx.sendAnswer(questions[0], "A", cards[0].querySelector("div.question-error"));
  await ctx.refresh(true);
  assert.match($("outcome").textContent, /^Replied to bob@a in .team.\.$/);
  assert.equal(document.activeElement, $("questions").children[0], "the focus was lost with the answered card");
};
