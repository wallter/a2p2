"use strict";
// The sessions view: whom it asks and when, that one computer holds up no other,
// who comes first, and that nothing moves under the pointer.

module.exports = ({ ctx, document, $, inPage, stored, win }) => {
  async function run() {
    const assert = require("node:assert/strict");
    const far = "b".repeat(64), off = "c".repeat(64), asked = [], answers = {};
    let now = 1e12;
    inPage("Date").now = () => now;
    const started = new Date(now - 7200e3).toISOString();
    ctx.localApi = async (path) => {
      asked.push(path.replace(far, "FAR"));
      const answer = await answers[path.replace(far, "FAR")];
      if (answer instanceof Error) throw answer;
      return answer;
    };
    const settle = () => new Promise((r) => setTimeout(r, 5));
    const tick = async (ms = 0) => { now += ms; asked.length = 0; inPage("refreshSessions()"); await settle(); return asked.join(" "); };
    const waiting = { harness: "claude", id: "1", name: "<img src=x>\u202e", state: "waiting: permission", doing: "shell: rm a\u0007", folder: "/w/a/app", model: "m", started, agent: "fixer@aaaaaaaa", can_write: true };
    const idle = { harness: "codex", id: "2", state: "idle", folder: "/w/b/app", started, can_write: false, why_not: "it has not used a2p2" };
    const working = { harness: "codex", id: "3", name: "builds", state: "working", folder: "/w/lib", started, agent: "bob@aaaaaaaa", can_write: true };
    answers["/api/sessions"] = { sessions: [idle, working, waiting], notes: [{ harness: "opencode", text: "not running" }, { harness: "pi", text: "not installed" }] };
    answers["/api/remote"] = { computers: [{ id: far, name: "studio", state: "ready", may: ["see"] }, { id: off, name: "attic", state: "not_reachable", why: "it cannot be reached" }] };
    inPage(`signedOut = ""; S.st = {node: "${"a".repeat(64)}", name: "desk", agents: [], rooms: []}; showSessions(false)`);

    // In a room only this computer is asked, once a minute.
    assert.equal(await tick(), "/api/sessions");
    assert.equal($("sessions-waiting").textContent, "1");
    assert.equal(document.title, "(1) a2p2 rooms");
    assert.equal(await tick(59000), "");
    assert.equal($("computers").children.length, 0);

    // In the view all are asked. The slow one holds up nobody.
    let answerFar;
    answers["/api/remote/FAR/sessions"] = new Promise((r) => { answerFar = r; });
    $("show-sessions").click();
    await settle();
    assert.deepEqual([...asked].sort(), ["/api/remote", "/api/remote/FAR/sessions", "/api/sessions"]);
    const [desk, studio] = $("computers").children, rows = () => desk.querySelectorAll("li");
    assert.equal($("computers").children.length, 2);
    assert.ok(studio.textContent.includes("Asking…") && studio.textContent.includes(far), studio.textContent);
    assert.ok($("other-list").textContent.includes("it cannot be reached."));
    assert.deepEqual(rows().map((li) => li.querySelector(".state").textContent), ["waiting: permission", "working", "idle"]);
    const [first, second, third] = rows();
    assert.equal(desk.querySelector("img"), null);
    for (const part of ["<img src=x>\\u{202e}", "shell: rm a\\u{7}", "claude · m · started 2h ago", "a/app", "Answer in the session itself, at \u2068desk"]) {
      assert.ok(first.textContent.includes(part), part + " is not in " + first.textContent);
    }
    assert.ok(third.textContent.includes("no name") && third.textContent.includes("Cannot be written to: it has not used a2p2."), third.textContent);
    assert.ok(desk.textContent.includes("opencode: not running") && !desk.textContent.includes("pi:"));
    const folder = first.querySelectorAll("button")[0];
    folder.click();
    assert.equal(folder.textContent, "/w/a/app");
    assert.equal(second.querySelectorAll("button")[0].textContent, "lib");
    assert.equal($("sessions-state").textContent, "1 waits for you on \u2068desk\u2069.");

    assert.equal(await tick(9000), "", "asked again within ten seconds");
    assert.equal(await tick(1000), "/api/sessions", "a computer that has not answered is asked twice");
    answers["/api/remote/FAR/status"] = { changed: "1", waiting: 1 };
    answers["/api/remote/FAR/mail"] = { questions: [{ key: "q", from: "bob@bbbbbbbb", text: "Which one?" }] };
    answerFar({ sessions: [{ ...working, agent: "bob@bbbbbbbb" }] });
    await settle();
    assert.equal($("sessions-state").textContent, "3 wait for you: 1 on \u2068desk\u2069, 2 on \u2068studio\u2069.");
    assert.ok(studio.textContent.includes("asked you") && studio.textContent.includes("Which one?") && studio.textContent.includes("read only"), studio.textContent);
    assert.equal(await tick(10000), "/api/sessions /api/remote/FAR/sessions /api/remote/FAR/status", "the mail is asked for without a change");

    // A failure keeps what was known, says so, and is not asked about at once.
    answers["/api/remote/FAR/sessions"] = new Error("no answer");
    await tick(10000);
    assert.ok(studio.textContent.includes("Could not ask: no answer. This is what it said") && studio.querySelectorAll("li").length === 1, studio.textContent);
    assert.equal($("sessions-state").textContent, "1 waits for you on \u2068desk\u2069.");
    assert.equal(await tick(10000), "/api/sessions", "a computer that failed is asked again too soon");

    // Under the pointer the words change and nothing moves; then it is put in order.
    $("computers").dispatch("pointermove", { pointerType: "mouse" });
    answers["/api/sessions"] = { sessions: [{ ...working, state: "waiting: question" }, idle, { ...working, id: "4", name: "new" }] };
    await tick(10000);
    assert.deepEqual(rows(), [first, second, third]);
    assert.deepEqual(rows().map((li) => li.querySelector(".state").textContent), ["closed", "waiting: question", "idle"]);
    $("computers").dispatch("pointerleave", { pointerType: "mouse" });
    assert.equal(rows()[0], second);
    assert.deepEqual(rows().map((li) => li.querySelector(".state").textContent), ["waiting: question", "working", "idle"]);

    // Out of sight the others are left alone; a click leads to the other computer.
    document.hidden = true;
    assert.equal(await tick(50000), "");
    assert.equal(await tick(10000), "/api/sessions");
    document.hidden = false;
    assert.ok(!studio.querySelectorAll("button").some((b) => !b.hidden && b.textContent === "Answer"), "an answer is offered where only reading is allowed");
    answers["/api/remote/FAR/sessions"] = { sessions: [{ ...working, agent: "bob@bbbbbbbb" }] };
    answers["/api/remote"].computers[0].may = ["see", "write"];
    await tick(60000);
    studio.querySelectorAll("button").find((b) => b.textContent === "Answer").click();
    assert.equal(win.location.assigned, "/?computer=" + far);
    assert.deepEqual(JSON.parse(stored.get("a2p2.then")), { at: far, need: "q" });

    // With nothing open there is a sentence and no empty list.
    answers["/api/sessions"] = { sessions: [] };
    await tick(60000);
    assert.equal(rows().length, 0);
    assert.ok(desk.textContent.includes("No open session that a2p2 can see."));
    $("back-to-room").click();
    assert.equal(document.body.dataset.view, "room");
  }
  return { run };
};
