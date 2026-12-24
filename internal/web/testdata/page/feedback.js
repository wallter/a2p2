"use strict";
// Active agents, long messages and find.

module.exports = ({ ctx, document, Element, $, inPage, idle }) => {
  async function feedbackScenario() {
    const assert = require("node:assert/strict");
    // Not the daemon's own window, so that the page has to take it from the state.
    const now = Date.now(), idleAfter = 2 * 86400000;
    ctx.now = now;
    inPage("Date.now = () => now; signedOut = ''");
    const agent = (label, fields) => ({ label, id: label + "@self", ...fields });
    const status = { node: "self", human: "human@self", local: "local",
      rooms: [{ id: "local", label: "Local", members: [] }, { id: "other", label: "Other", members: [] }],
      agents: [agent("human", { last_seen: now }), agent("idle", { last_seen: now - idleAfter - 1 }),
        agent("never"), agent("waiting", { listening: true }), agent("edge", { last_active: now - idleAfter + 1 }),
        ...Array.from({ length: 8 }, (_, i) => agent("new" + i, { last_seen: now - i }))] };
    const msg = (id, text, fields) => ({ id, key: id, version: "1", kind: "message", room: "local",
      from: "alice@self", created: now, text, ...fields });
    const probe = msg("probe", "<img src=x>" + "x".repeat(12000) + "needle");
    const entries = [probe, msg("other", "@everyoneElse", { to: ["human@remote"] })];
    let unread = [], omitted = 0;
    const seenCalls = [];
    ctx.api = async (path, body) => {
      if (path.startsWith("/api/writers?")) return [];
      if (path.startsWith("/api/state")) return { status, unread: unread.slice(), agents_omitted: omitted, idle_after_s: idleAfter / 1000 };
      if (path === "/api/seen") {
        seenCalls.push(body);
        return { results: (body.entries || []).map(e => ({ key: e.key, ok: true })) };
      }
      assert.match(path, /^\/api\/history/);
      return { entries: entries.slice() };
    };
    const poll = async () => {
      await ctx.refresh(false);
      assert.ok($("connection").hidden, $("connection").textContent);
    };
    await poll();
    const check = $("active-only"), filter = $("agent-filter");
    const visible = label => !$("agent-list").children.find(row => row.dataset.label === label).hidden;
    assert.equal(check.checked, true);
    assert.equal($("agent-count").textContent, "10");
    assert.equal($("agents").children.length, 8);
    assert.equal($("agents").firstChild.firstChild.dataset.agent, "waiting@self");
    assert.equal($("all-agents").textContent, "View all 12 agents");
    assert.ok(visible("edge") && !visible("idle") && !visible("never"));
    const listed = $("agent-list").children.map(row => row.dataset.label);
    assert.ok(listed.indexOf("edge") < listed.indexOf("new0"), "an agent that only registered is listed before one that was used");
    // An open completion drops an agent that stops being active, at the next poll.
    const ta = $("text");
    ta.value = "@edge";
    ta.selectionStart = ta.selectionEnd = ta.value.length;
    ta.dispatch("input");
    assert.ok(!$("mentions").hidden && $("mentions").children.length === 1);
    ctx.now++;
    await poll();
    assert.match($("mentions").textContent, /^No active agent matches @edge\. Nearest: @edge$/);
    ta.value = "";
    ta.dispatch("input");
    assert.equal($("agent-count").textContent, "9");
    assert.ok(!visible("edge"));
    $("all-agents").dispatch("click");
    assert.ok(!check.checked && visible("never"));
    check.checked = true;
    check.dispatch("change");
    assert.ok(!visible("idle"));
    filter.value = "idl";
    filter.dispatch("input");
    assert.ok(!check.checked && visible("idle") && !visible("waiting"));
    $("info").close();
    check.checked = true;
    ctx.openDetails("agents-tab", "never");
    assert.ok(!check.checked && visible("never"));
    $("info").close();

    status.agents = [agent("idle", { last_seen: now - idleAfter - 1 })];
    await poll();
    assert.equal($("agent-count").textContent, "0");
    status.agents = [agent("waiting", { listening: true })];
    omitted = 240;
    await poll();
    assert.equal($("all-agents").hidden, false, "agents are left out and no button says so");
    omitted = 0;
    status.agents = [agent("idle", { last_seen: now - idleAfter - 1 })];
    await poll();
    assert.ok(!$("roster").hidden && !$("all-agents").hidden && !$("agents").children.length);
    const rows = () => $("msgs").children;
    const expand = () => rows()[0].querySelector(".expand");
    assert.equal(expand().textContent, "Show full message");
    assert.equal(expand().getAttribute("aria-expanded"), "false");
    assert.ok(rows()[0].querySelector(".body").classList.contains("collapsed"));
    assert.equal(rows()[0].querySelector(".body").querySelector("img"), null);
    assert.equal(rows()[1].querySelector(".expand"), null);
    expand().dispatch("click");
    assert.equal(expand().textContent, "Show less");
    const previous = expand();
    document.activeElement = previous;
    const focus = Element.prototype.focus;
    try {
      Element.prototype.focus = function () { document.activeElement = this; };
      entries[0] = { ...probe, version: "2", text: probe.text + " edited" };
      await poll();
      assert.notEqual(expand(), previous);
      assert.equal(document.activeElement, expand());
    } finally {
      Element.prototype.focus = focus;
      document.activeElement = null;
    }
    assert.equal(expand().getAttribute("aria-expanded"), "true");
    entries.push(msg("direct", "hello", { to: [status.human] }), msg("choice", "pick", { choices: ["a", "b"] }),
      msg("all", "@everyone " + "line\n".repeat(18)));
    unread = [entries[1], entries[2]];
    $("stream").clientHeight = 500;
    $("stream").getBoundingClientRect = () => ({ top: 0, bottom: 500, height: 500 });
    const oldRect = Element.prototype.getBoundingClientRect;
    Element.prototype.getBoundingClientRect = () => ({ top: 20, bottom: 60, height: 40 });
    try {
      await poll();
    } finally {
      Element.prototype.getBoundingClientRect = oldRect;
      unread = [];
    }
    assert.equal(seenCalls.length, 1);
    assert.equal(JSON.stringify(seenCalls[0].entries), JSON.stringify([{ key: "other", version: "1" }, { key: "direct", version: "1" }]));
    assert.ok(rows()[4].querySelector(".expand"));
    inPage("S.unread = [S.msgs[0]]");
    $("unread").dispatch("click");
    assert.equal(rows()[0].tabIndex, -1);
    assert.equal(expand().getAttribute("aria-expanded"), "true");
    expand().dispatch("click");
    assert.equal(expand().getAttribute("aria-expanded"), "false");
    $("find").dispatch("click");
    $("query").value = "needle";
    $("query").dispatch("input");
    assert.equal($("matches").textContent, "1 of 1");
    assert.equal(expand().getAttribute("aria-expanded"), "true");
    $("query").value = "absent";
    $("query").dispatch("input");
    assert.equal($("matches").textContent, "No matches");
  }
  return feedbackScenario;
};
