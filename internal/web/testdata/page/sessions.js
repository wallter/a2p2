"use strict";
// The open sessions in the Agents tab: asked for only while in view, not too
// often, and drawn as text.

module.exports = ({ ctx, document, $, inPage }) => {
  async function run() {
    const assert = require("node:assert/strict");
    let asked = 0, now = 1e12, answer;
    ctx.api = async (path) => {
      assert.equal(path, "/api/sessions");
      asked++;
      if (answer instanceof Error) throw answer;
      return answer;
    };
    inPage("Date").now = () => now;
    const info = $("info"), look = () => inPage("refreshSessions()");
    info.showModal = () => { info.open = true; };
    inPage(`S.st = {agents: []}`);

    answer = { sessions: [
      { harness: "claude", id: "1", name: "<img src=x>\u202e", state: "waiting: permission", doing: "shell: rm a\u0007", folder: "/w/a", model: "m",
        started: new Date(now - 7200e3).toISOString(), agent: "fixer@1234abcd", can_write: true },
      { harness: "codex", id: "2", state: "idle", can_write: false, why_not: "it has not used a2p2" },
    ], notes: [{ harness: "opencode", text: "not running" }] };
    await look();
    assert.equal(asked, 0, "asked while Details is closed");
    inPage(`openDetails("room-tab")`);
    await look();
    assert.equal(asked, 0, "asked while another tab is open");
    inPage(`openDetails("agents-tab", "fixer")`);
    await look();
    assert.equal(asked, 0, "asked while one agent is shown");
    $("agents-tab").click();
    await new Promise(r => setTimeout(r, 0));
    assert.equal(asked, 1);

    const list = $("sessions"), [first, second] = list.children;
    assert.equal(list.children.length, 2);
    assert.equal(list.querySelector("img"), null);
    for (const part of ["<img src=x>\\u{202e}", "waiting: permission", "shell: rm a\\u{7}", "claude · m · started 2h ago", "/w/a", "Write to fixer@1234abcd"]) {
      assert.ok(first.textContent.includes(part), part + " is not in " + first.textContent);
    }
    assert.ok(second.textContent.includes("no name") && second.textContent.includes("Cannot be written to: it has not used a2p2"), second.textContent);
    assert.equal($("sessions-notes").textContent, "opencode: not running");
    assert.equal($("sessions-state").textContent, "");

    now += 9000;
    await look();
    assert.equal(asked, 1, "asked again within ten seconds");
    now += 1000;
    await look();
    assert.equal(asked, 2);
    assert.equal(list.children[0], first, "the same list was drawn again");
    document.hidden = true;
    now += 60000;
    await look();
    assert.equal(asked, 2, "asked for a hidden page");
    document.hidden = false;

    answer = new Error("a2p2 is not answering");
    await look();
    assert.equal($("sessions-state").textContent, "Could not list the sessions: a2p2 is not answering");
    assert.equal(list.children.length, 2, "a failure took the last list away");
    now += 60000;
    answer = { sessions: [] };
    await look();
    assert.equal(list.children.length, 0);
    assert.equal($("sessions-state").textContent, "None that a2p2 can see.");
  }
  return { run };
};
