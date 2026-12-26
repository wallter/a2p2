"use strict";
// a2p2 stops and starts again while something is written: the page says that nothing
// was sent, and the next page of this tab has the text back.

module.exports = ({ win, stored, $, inPage, posts, idle, preferences }) => {
  const room = "1".repeat(64), other = "2".repeat(64);
  const status = { node: "a".repeat(64), local: room, human: "human@a", rooms: [{ id: room, label: "team" }, { id: other, label: "ops" }], agents: [] };
  const question = { id: "q1", key: "q1", version: "1", kind: "message", from: "alice@a", to: ["human@a"], room, text: "Which?" };
  let mode = "up";
  function before() {
    stored.set("a2p2.session", "t");
    stored.set("a2p2.run", "r");
    stored.set("a2p2.drafts", JSON.stringify({
      rooms: [[room, { text: "@bob kept", mentions: [["@bob", "bob@" + status.node]], to: "", reply: null }]], answers: [["q1", "kept answer"]] }));
    preferences.set("a2p2.room", room);
    win.location.hash = "";
    win.fetch = async (path, o) => {
      if (mode === "down") throw new TypeError("Failed to fetch");
      if (mode === "restarted") return new Response("{}", { status: 401 });
      if (o?.method === "POST") posts.push(path);
      const body = path.startsWith("/api/state") ? { run: "r", status, room_versions: { [room]: 1, [other]: 1 }, questions: [question] } : { entries: [] };
      return new Response(JSON.stringify(body), { headers: { "A2P2-Run": "r" } });
    };
  }
  async function run() {
    const assert = require("node:assert/strict");
    const card = () => $("questions").children[0], answer = () => card().querySelector("textarea");
    await idle("the first load");
    assert.deepEqual([$("text").value, answer().value], ["@bob kept", "kept answer"]);
    assert.equal(inPage("recipients()")[0], "bob@" + status.node, "the chosen name lost its agent");
    assert.ok(!stored.has("a2p2.drafts"), "a sent draft would come back after a crash");

    mode = "down";
    await inPage("refresh(true)");
    assert.equal($("connection").textContent, "a2p2 is not answering. Retrying.");
    const said = "Not sent. a2p2 is not running on this computer; your text is kept.";
    inPage("mentions.clear()");
    $("text").value = "a draft";
    $("compose").dispatch("submit");
    await idle("the send while a2p2 is down");
    assert.deepEqual([$("err").textContent, $("failed-send").textContent, $("text").value], [said, "", "a draft"]);
    card().querySelectorAll("button").find(b => b.textContent === "Send reply").click();
    await idle("the answer while a2p2 is down");
    assert.ok([card().querySelector("div.question-error").textContent, inPage("S.outcome")].includes(said));

    mode = "restarted";
    await inPage("refresh(true)");
    assert.ok(!$("authfail").hidden && !$("authkept").hidden);
    assert.equal($("authwhy").textContent, "This tab is signed out: a2p2 restarted, or its link was opened a second time.");
    const kept = JSON.parse(stored.get("a2p2.drafts"));
    assert.deepEqual([kept.rooms[0][0], kept.rooms[0][1].text, kept.answers], [room, "a draft", [["q1", "kept answer"]]]);
    assert.ok(!stored.has("a2p2.session"));
    assert.deepEqual(posts, []);

    // A reload with nothing written keeps nothing.
    stored.delete("a2p2.drafts");
    $("text").value = answer().value = "";
    win.listeners.pagehide();
    assert.ok(!stored.has("a2p2.drafts"));
  }
  return { before, run };
};
