"use strict";
// The page of another computer: what it asks and how often, that a write is made
// once, that a draft stays with its computer, and what it says when it cannot go on.

module.exports = ({ ctx, document, $, inPage, stored, preferences, win }) => {
  async function run() {
    const assert = require("node:assert/strict");
    const id = "b".repeat(64), room = "r_1", asked = [];
    let now = 1e12, fail = {}, here = null, may = ["see", "write"], changed = "1", prompts, versions, alerts;
    inPage("Date").now = () => now;
    inPage(`signedOut = ""`);
    const entry = (n, more = {}) => ({ key: "k" + n, id: String(n).repeat(64), version: "v" + n, kind: "message", room, from: "bob@bbbbbbbb", from_node: id,
      from_this_machine: true, text: "text " + n, created: new Date(now).toISOString(), ...more });
    const answers = {
      status: () => ({ node: "of no weight", name: "at\u202ework", human: "human@bbbbbbbb", local: room, waiting: 1, changed, may, prompts }),
      prompts: () => ({ prompts: [{ id: "p1", hash: "h", harness: "claude", session: "s", name: "fix", folder: "/w", tool: "Bash", text: "make", whole: true, since: new Date(now).toISOString() }] }),
      rooms: () => ({ rooms: [{ id: room, label: "local", members: [{ node: id }] }], versions }),
      mail: () => ({ questions: [entry(7, { text: "which?", to: ["human@bbbbbbbb"], choices: ["left"] })], replies: [], activity: { [room]: now }, alerts }),
      agents: () => ({ agents: [{ id: "bob@bbbbbbbb", label: "bob", harness: "claude" }], idle_after_s: 600 }),
      requests: () => ({ requests: [{ id: "q_1", kind: "room", action: "admit", text: "Let it in?" }] }),
      history: (q) => q.before ? { entries: [entry(1)], more: false } : { entries: [entry(2)], more: true },
      thread: (q) => q.after ? { entries: [entry(4)] } : { entries: [entry(3)], more: true },
      send: (body) => ({ id: "c".repeat(64), room: body.room }),
      ack: () => ({ handled: "x" }),
    };
    const keys = [];
    ctx.localApi = async (path, body) => {
      if (path === "/api/state?check=1") {
        if (here) throw here;
        return {};
      }
      const u = new URL(path, "http://page"), [, , , computer, op] = u.pathname.split("/");
      assert.equal(computer, id, path);
      asked.push(op);
      if (body) keys.push(body.key);
      if (fail[op]) throw Object.assign(new Error(fail[op].text), fail[op]);
      return answers[op](body || Object.fromEntries(u.searchParams));
    };
    const poll = async () => { asked.length = 0; await inPage("refresh()"); return asked.join(" "); };

    assert.equal(await poll(), "status rooms mail agents requests history history");
    assert.deepEqual([...inPage("S.msgs")].map((m) => m.text), ["text 1", "text 2"], "an answer that was cut is completed");
    assert.equal(inPage("S.st.node"), id, "the computer is the one that was asked, not the one it says it is");
    now += 4000;
    assert.equal(await poll(), "status", "asked for more although nothing changed");
    changed = "2";
    assert.equal(await poll(), "status rooms mail agents requests history history");
    // It says which room changed: the open one is loaded again only when it is that one.
    versions = { [room]: "s/1" };
    changed = "3";
    assert.equal(await poll(), "status rooms mail agents requests history history");
    changed = "4";
    alerts = [{ kind: "new kind", id: "", room: "", text: "this machine: the disk is full\u202e" }];
    assert.equal(await poll(), "status rooms mail agents requests", "a change elsewhere loads the open room again");
    assert.equal($("alerts").textContent, "that machine: the disk is full\\u{202e}");
    versions = { [room]: "s/2" };
    changed = "5";
    assert.equal(await poll(), "status rooms mail agents requests history history");
    // The sessions view asks through the same memory.
    asked.length = 0;
    await inPage("askComputer")(id, ["mail"]);
    assert.equal(asked.join(" "), "status");
    assert.deepEqual([...(await inPage(`api("/api/thread?id=x")`)).entries].map((m) => m.text), ["text 3", "text 4"]);
    prompts = "run/1";
    assert.equal(await poll(), "status prompts");
    assert.ok($("prompts").textContent.includes("fix asks to use Bash") && !$("needs").hidden, $("prompts").textContent);
    assert.equal(await poll(), "status", "the prompts are asked for again without a change");
    prompts = undefined;
    assert.equal(await poll(), "status");
    assert.equal($("prompts").children.length, 0);
    for (const path of ["/api/confirm", "/api/room-files", "/api/seen", "/api/permission/dismiss"]) {
      await assert.rejects(inPage(`api(${JSON.stringify(path)}, {})`), /only at that computer/);
    }

    // Which computer it is stands at the top, at the box and at the button.
    const send = $("compose").querySelector("button[type=submit]"), name = "at\\u{202e}work";
    for (const [what, text] of Object.entries({ "the top": $("where").textContent, "the box": $("text").placeholder, "the note": $("to-note").textContent,
      "the button": send.textContent, "the title": document.title })) assert.ok(text.includes(name), what + ": " + text);
    assert.equal($("where").hidden, false);
    assert.equal($("requests").querySelectorAll("button").length, 0, "a decision is offered that only that computer takes");
    assert.ok($("requests").textContent.includes("Decide this at"), $("requests").textContent);

    // The same words are written once, however often they are sent.
    keys.length = 0;
    $("text").value = "hello";
    fail = { send: { text: "gone", code: "not_reachable", status: 502 } };
    await inPage("submit()");
    assert.ok($("failed-send").textContent.includes("writes it only once"), $("failed-send").textContent);
    assert.equal($("text").value, "hello");
    fail = {};
    await inPage("submit()");
    assert.equal($("text").value, "");
    assert.ok($("send-notes").textContent.includes("Trace"), $("send-notes").textContent);
    $("text").value = "hello";
    await inPage("submit()");
    assert.equal(keys.length, 3);
    assert.ok(keys[0] && keys[0] === keys[1] && keys[1] !== keys[2], keys.join());

    // A draft is kept for this computer only.
    $("text").value = "for them";
    inPage("keepDrafts()");
    assert.ok(stored.get("a2p2.drafts." + id).includes("for them"));
    assert.ok(![...stored.keys(), ...preferences.keys()].some((k) => k === "a2p2.drafts" || k === "a2p2.room" || k === "a2p2.keys"),
      [...stored.keys(), ...preferences.keys()].join());

    // A computer that only claims to be an a2p2 turns no text of the page round.
    const evil = "\u202e\u009bx", all = (o) => Object.fromEntries(Object.entries(o).map(([k, v]) => [k, v === "" ? evil : v]));
    const message = all({ ...entry(5), kind: "", from: "", parent: "", parent_state: "", files: [all({ name: "", state: "", sha384: "" })], files_note: "" });
    const ask = all({ id: "", kind: "send_files", action: "", agent: "", room: "", room_label: "", reply_to: "", reply_author: "", body: "", text: "", terms: "",
      deadline: "", to: [evil], replaces: all({ id: "", version: "", line: "" }), files: [all({ path: "", name: "", sha384: "", size: 1 })] });
    const drawn = { note: ctx.noteLine(message), meta: ctx.entryMeta(message), files: ctx.filesOf(message), "a send with files": ctx.requestCard(ask, ctx.el("div")),
      "the author asked": ctx.requestCard({ ...ask, to: [] }, ctx.el("div")), request: ctx.requestCard({ ...ask, kind: "" }, ctx.el("div")) };
    for (const [what, node] of Object.entries(drawn)) {
      assert.ok(node.textContent.includes("\\u{202e}") && !/[\u202e\u009b]/.test(node.textContent), what + ": " + JSON.stringify(node.textContent));
    }
    assert.equal(inPage("escapedText")(inPage("escapeText")(evil + "\n\\u{41}")), inPage("escapeText")(evil + "\n\\u{41}"), "escaped twice");

    // A refusal is said once and not asked about every few seconds.
    fail = { status: { text: "at work does not allow this computer", code: "not_allowed", status: 403 } };
    assert.equal(await poll(), "status");
    assert.ok($("where-state").textContent.includes("no longer allows"), $("where-state").textContent);
    assert.equal(send.disabled, true);
    now += 30000;
    assert.equal(await poll(), "");
    assert.ok($("connection").hidden);
    // A daemon that ended here is said, whatever is wrong with the other computer.
    here = inPage("silent()");
    assert.equal(await poll(), "");
    assert.deepEqual([$("connection").hidden, $("connection").textContent], [false, "a2p2 is not answering. Retrying."]);
    here = null;
    assert.equal(await poll(), "");
    assert.ok($("connection").hidden, "said although it answers again");
    fail = {};
    may = ["see"];
    $("where-retry").click();
    await new Promise((r) => setTimeout(r, 20));
    assert.equal($("where-retry").hidden, true);
    assert.equal(document.body.dataset.may, "see");
    assert.equal($("see-only").hidden, false);

    // Leaving waits for a message under way.
    win.location.assigned = "";
    inPage("sending").add(room);
    $("where-back").click();
    assert.equal(win.location.assigned, "", "left while a message was being sent");
    inPage("sending").clear();
    $("where-back").click();
    assert.equal(win.location.assigned, "/");
  }
  return { run };
};
