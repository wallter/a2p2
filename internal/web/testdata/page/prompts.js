"use strict";
// Permission prompts: where the cards stand, that the whole text is shown before an
// answer, what allows and what does not, and what is said of a late answer.

module.exports = ({ ctx, document, $, inPage }) => {
  async function run() {
    const assert = require("node:assert/strict");
    const far = "b".repeat(64), posts = [];
    let now = 1e12, outcome = "done", failure = null, version = "run/1";
    inPage("Date").now = () => now;
    const since = new Date(now).toISOString();
    const prompt = (id, more = {}) => ({ id, hash: "hash " + id, harness: "claude", session: "s" + id, name: "fix \u202e<b>", folder: "/w/app", tool: "Bash", text: "make\n  all \u202e", whole: true, since, ...more });
    const long = "x".repeat(30000) + "\nthe end";
    let here = [prompt("1")], there = [prompt("2", { text: long })];
    const session = (id, state) => ({ harness: "claude", id, name: "n" + id, state, folder: "/w", started: since });
    const answers = {
      "/api/sessions": () => ({ sessions: [session("s1", "waiting: permission")] }),
      "/api/remote": () => ({ computers: [{ id: far, name: "studio", state: "ready", may: ["see", "approve"] }] }),
      "/api/remote/FAR/sessions": () => ({ sessions: [session("s2", "waiting: permission")] }),
      "/api/remote/FAR/status": () => ({ changed: "1", waiting: 0, prompts: version }),
      "/api/remote/FAR/mail": () => ({ questions: [] }),
      "/api/remote/FAR/prompts": () => ({ prompts: there }),
    };
    const asked = [];
    ctx.localApi = async (path, body) => {
      path = path.replace(far, "FAR");
      asked.push(path);
      if (body) {
        posts.push([path, body]);
        if (failure) throw failure;
        return { outcome };
      }
      return answers[path]();
    };
    const settle = () => new Promise((r) => setTimeout(r, 5));
    ctx.refresh = () => {}; // the state is set by hand
    const state = () => { inPage("S").prompts = here; inPage("renderNeeds(); syncUpdates(); syncPrompt()"); };
    inPage(`signedOut = ""; S.st = {node: "${"a".repeat(64)}", name: "desk", agents: [], rooms: []}; showSessions(false)`);
    state();

    // It counts once: as the prompt and as the session that waits.
    inPage("refreshSessions()");
    await settle();
    assert.equal(document.title, "(1) a2p2 rooms");
    assert.equal($("toggle-updates").textContent, "Updates (1)");
    assert.equal($("needs").hidden, false);
    assert.ok($("prompts").textContent.includes("fix \\u{202e}<b> asks to use Bash"), $("prompts").textContent);
    $("show-sessions").click();
    await settle();
    now += 10000;
    inPage("refreshSessions()");
    await settle();
    const [desk, studio] = $("computers").children;
    assert.equal($("sessions-state").textContent, "2 wait for you: 1 on \u2068desk\u2069, 1 on \u2068studio\u2069.");
    assert.ok(desk.textContent.includes("Answer above, or in the session itself"), desk.textContent);
    assert.equal(asked.filter((p) => p.endsWith("/prompts")).length, 1, "asked for again without a change");
    const open = (box) => box.querySelectorAll("button").find((b) => b.textContent === "Look and answer").click();
    const answer = (label) => $("tracebody").querySelectorAll("button").find((b) => b.textContent === label);
    const said = () => $("tracebody").querySelector(".prompt-state").textContent;

    // A card never allows; the dialog shows all of it, and the answer stands below.
    assert.ok(!$("computers").querySelectorAll("button").concat($("prompts").querySelectorAll("button")).some((b) => /allow|deny/i.test(b.textContent)));
    open(studio);
    const all = $("tracebody").textContent;
    for (const part of ["Computerstudio", "Folder/w/app", "ToolBash", long]) assert.ok(all.includes(part), part.slice(0, 40));
    assert.ok(all.indexOf("the end") < all.indexOf("Deny") && all.indexOf("Deny") < all.indexOf("Allow once"));
    answer("Allow once").dispatch("click", { detail: 1 });
    assert.equal(posts.length, 0, "the second click of a double click allowed");
    now += 1000;
    answer("Allow once").dispatch("click", { detail: 2 });
    answer("Allow once").dispatch("focus", {});
    answer("Allow once").dispatch("click", { detail: 0 });
    assert.equal(posts.length, 0, "a key allowed as soon as the button was reached");
    assert.ok(said().includes("very quick"), said());
    answer("Allow once").dispatch("click", { detail: 1 });
    answer("Allow once").dispatch("click", { detail: 1 });
    await settle();
    assert.deepEqual(JSON.parse(JSON.stringify(posts)), [["/api/remote/FAR/answer", { id: "2", hash: "hash 2", verdict: "once" }]]);
    assert.equal(said(), "Allowed once.");
    assert.ok(answer("Deny").disabled && answer("Allow once").disabled);

    // Here, and too late.
    open($("prompts"));
    assert.ok($("tracebody").textContent.includes("make\n  all \\u{202e}"), $("tracebody").textContent);
    outcome = "already";
    answer("Deny").dispatch("click", { detail: 0 });
    await settle();
    assert.deepEqual(JSON.parse(JSON.stringify(posts[1])), ["/api/answer", { id: "1", hash: "hash 1", verdict: "deny" }]);
    assert.ok(said().includes("Already answered") && said().includes("did nothing"), said());
    open($("prompts"));
    outcome = "gone";
    answer("Deny").click();
    await settle();
    assert.ok(said().includes("is gone"), said());
    open($("prompts"));
    outcome = "given"; // the program has it, and nobody knows whether it was the first
    answer("Deny").click();
    await settle();
    assert.ok(said().includes("cannot tell whether it counted") && !said().includes("Denied"), said());

    // No answer from the daemon: the person may try again. A refusal ends it.
    open($("prompts"));
    failure = Object.assign(new Error("a2p2 is not answering"), { offline: true });
    answer("Deny").click();
    await settle();
    assert.ok(said().includes("Not answered") && !answer("Deny").disabled, said());
    failure = Object.assign(new Error("look at it again"), { status: 400 });
    answer("Deny").click();
    await settle();
    assert.ok(said().includes("look at it again") && answer("Deny").disabled, said());
    failure = null;

    // While it is open: the text changes, or it is answered at the computer.
    open($("prompts"));
    here = [prompt("1", { hash: "other", text: "rm" })];
    state();
    assert.ok(said().includes("has changed") && answer("Allow once").disabled, said());
    open($("prompts"));
    const shown = $("tracebody").children;
    here = [];
    state();
    assert.ok(said().includes("Already answered at the computer") && answer("Allow once").disabled && $("trace").open, said());
    assert.deepEqual($("tracebody").children, shown, "the dialog moved");
    assert.equal($("prompts").hidden, true);

    // A person without a mouse goes to the button and presses a key there.
    here = [prompt("6")];
    state();
    open($("prompts"));
    now += 1000;
    answer("Allow once").dispatch("focus", {});
    now += 1000;
    outcome = "done";
    answer("Allow once").dispatch("click", { detail: 0 });
    await settle();
    assert.equal(posts.at(-1)[1].verdict, "once");
    assert.equal(said(), "Allowed once.");

    // What cannot be shown whole can only be denied.
    here = [prompt("3", { whole: false })];
    state();
    open($("prompts"));
    assert.ok(!answer("Allow once") && answer("Deny") && $("tracebody").textContent.includes("only be denied"));

    // Under the pointer no card comes or goes.
    $("computers").dispatch("pointermove", { pointerType: "mouse" });
    there = [prompt("4"), prompt("5")];
    version = "run/2";
    now += 10000;
    $("computers").dispatch("pointermove", { pointerType: "mouse" });
    const cards = studio.querySelectorAll(".prompt");
    inPage("refreshSessions()");
    await settle();
    assert.deepEqual(studio.querySelectorAll(".prompt"), cards);
    open(studio); // the card that stayed: its prompt is gone
    assert.ok(said().includes("Already answered at the computer") && answer("Allow once").disabled, said());
    $("computers").dispatch("pointerleave", { pointerType: "mouse" });
    assert.equal(studio.querySelectorAll(".prompt").length, 2);
  }
  return { run };
};
