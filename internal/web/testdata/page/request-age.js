"use strict";
// The age on a request card moves on without drawing the card again.

module.exports = ({ ctx, $, inPage }) => {
  async function run() {
    const assert = require("node:assert/strict");
    const RealDate = Date;
    let nowMs = RealDate.parse("2026-12-21T10:00:00.000Z");
    class FakeDate extends RealDate {
      constructor(...a) {
        super(...(a.length ? a : [nowMs]));
      }
      static now() {
        return nowMs;
      }
    }
    ctx.Date = FakeDate;
    const roomA = "1".repeat(64);
    const created = new RealDate(nowMs).toISOString();
    const deadline = new RealDate(nowMs + 86400 * 1000).toISOString();
    const baseStatus = { node: "a".repeat(64), local: roomA, human: "human@a", rooms: [{ id: roomA, label: "team" }], agents: [] };
    const reqs = [
      {
        id: "q_11111111111111111111111111111111",
        kind: "send_files",
        room: roomA,
        room_label: "team",
        created,
        deadline,
        text: "send a message by agent bot@aaaa to everyone in room team",
        agent: "bot@aaaa",
        to: ["everyone"],
        members: 1,
        body: "report attached",
        terms: "ab".repeat(48),
        files: [{ path: "/tmp/report.txt", name: "report.txt", size: 42, sha384: "cd".repeat(48) }],
      },
      {
        id: "q_22222222222222222222222222222222",
        kind: "add",
        action: "admit",
        room: roomA,
        room_label: "team",
        node: "b".repeat(64),
        fingerprint: "bbbb bbbb",
        created,
        deadline,
        text: "add machine bbbb to room team",
      },
    ];
    ctx.api = async (path) => {
      if (path.startsWith("/api/state")) return { status: baseStatus, room_versions: { [roomA]: 1 }, requests: reqs, alerts: [], questions: [] };
      if (path.startsWith("/api/history")) return { entries: [] };
      return {};
    };
    await ctx.refresh(true);
    const box = $("requests");
    assert.equal(box.children.length, 2);
    const sendCard = box.children[0];
    const addCard = box.children[1];
    const sendBtn = sendCard.querySelector("button");
    const addBtn = addCard.querySelector("button");
    assert.match(sendCard.textContent, /Staged just now \(/);
    assert.match(addCard.textContent, /Requested just now \(/);

    nowMs += 3600 * 1000;
    await ctx.refresh(true);
    assert.equal(box.children[0], sendCard);
    assert.equal(box.children[1], addCard);
    assert.equal(sendCard.querySelector("button"), sendBtn);
    assert.equal(addCard.querySelector("button"), addBtn);
    assert.match(sendCard.textContent, /Staged 1h ago \(/);
    assert.doesNotMatch(sendCard.textContent, /Staged just now/);
    assert.match(addCard.textContent, /Requested 1h ago \(/);

    nowMs += 2 * 3600 * 1000;
    inPage('S.outcome = "refreshed"');
    await ctx.refresh(true);
    assert.equal(box.children[0], sendCard);
    assert.equal(sendCard.querySelector("button"), sendBtn);
    assert.match(sendCard.textContent, /Staged 3h ago \(/);
    assert.match(addCard.textContent, /Requested 3h ago \(/);

  }
  return run;
};
