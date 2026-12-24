"use strict";
// Names after @: the menu, names typed by hand and whom a send goes to.

module.exports = ({ fs, ctx, $, inPage, idle, stored }) => {
  // Names typed by hand, with the labels of the report that led to D206.
  async function typedNameScenario({ assert, st, node, remote, iso, now, input, sends, send }) {
    const ta = $("text"), menu = $("mentions"), err = $("err"), note = $("to-note");
    const saved = st.agents.slice(), before = sends.length;
    ["claude-A2P2", "claude-origin", "claude-dday-roblox", "claude-waketest", "game-claude"].forEach((label, i) =>
      st.agents.push({ label, id: label + "@self", last_seen: iso(now - i * 1000), last_active: iso(now - i * 1000 + 1) }));
    const names = () => menu.children.map(r => r.firstChild.textContent);
    for (const typed of ["@claude-g", "@claude-ga", "@claude-game", "@game-claude", "@game", "@CLAUDE.GAME"]) {
      input(typed);
      assert.equal(names()[0], "@game-claude", typed);
    }
    input("@claude-");
    assert.ok(names().includes("@game-claude") && names()[0] !== "@game-claude");
    input("@claude-claude");
    assert.ok(!names().includes("@game-claude"));

    // A name that one agent has is addressed as if it had been picked.
    const game = "game-claude@" + node;
    for (const text of ["@game-claude hi", "hi @Game-Claude.", "hi (@game-claude)", "@game-claude's test", "hi @game-claude@" + node.slice(0, 8)]) {
      input(text);
      assert.deepEqual(Array.from(ctx.recipients()), [game], text);
      assert.match(note.textContent, /^Addressed to game-claude/, text);
      await send([game]);
    }
    sends.length = before;

    // None of these is a name.
    for (const text of ["mail a@game-claude.org", "`@claude-game` and ```\n@claude-game\n```", "npm i @types/node", "npm i @game-claude.tools/node",
      "````\n```\n@claude-game\n````", "at @5pm", "tell @human", "@everyone ask @claude-game"]) {
      input(text);
      assert.deepEqual([ctx.recipients().length, ctx.resolveNames().unknown.length], [text.startsWith("@everyone ") ? 1 : 0, 0], text);
      assert.match(note.textContent, text.startsWith("@everyone ") ? /^Posting to everyone/ : /^Posting in/, text);
    }

    // An unknown name stops the first send, and the nearest name is one click away.
    input("@claude-game, please look");
    await ctx.submit();
    assert.equal(sends.length, before);
    assert.equal(ta.value, "@claude-game, please look");
    assert.match(err.textContent, /^@claude-game is no agent in this room\. Did you mean @game-claude, .*\? Nothing was sent\. Send again to post it as it is\.$/);
    err.querySelector("button").dispatch("click");
    assert.equal(ta.value, "@game-claude@" + node.slice(0, 8) + ", please look");
    assert.equal(err.textContent, "");
    await send([game]);
    input("@nobody-here hi");
    await ctx.submit();
    assert.match(err.textContent, /^@nobody-here is no agent in this room\. Nothing/);
    input("@nobody-here hi!"); // another text is asked about again
    assert.equal(err.textContent, "");
    await ctx.submit();
    assert.equal(sends.length, before + 1);
    await ctx.submit();
    assert.equal(sends.length, before + 2);
    assert.equal(sends.at(-1).to, undefined);

    // Two agents have the name.
    input("@alice hi");
    await ctx.submit();
    assert.equal(sends.length, before + 2);
    assert.match(err.textContent, /^@alice is the name of 2 agents\. Choose one: @alice@[a-f0-9]{8}, @alice@[a-f0-9]{8}\. /);
    input("@alice@" + remote.slice(0, 8) + " hi");
    await send(["alice@" + remote]);
    input("@game-claude@" + node.slice(0, 3) + " hi"); // too short for a machine ID
    await ctx.submit();
    assert.match(err.textContent, /is no agent in this room\. Did you mean @game-claude/);
    input("@game-claude@zz hi");
    await ctx.submit();
    assert.match(err.textContent, /^@game-claude@zz is no agent in this room\. Did you mean/);
    // The agent registers while the question is on screen.
    input("@new-hand hi");
    await ctx.submit();
    assert.match(err.textContent, /^@new-hand is no agent/);
    st.agents.push({ label: "new-hand", id: "new-hand@self", last_seen: iso(now), last_active: iso(now - 1) });
    await ctx.submit();
    assert.match(err.textContent, /^This is now addressed to new-hand@/);
    await send(["new-hand@" + node]);
    input("@the-alice hi"); // two machines have the nearest name
    await ctx.submit();
    assert.match(err.textContent, /Did you mean @alice@[a-f0-9]{8}, @alice@[a-f0-9]{8}/);
    st.agents.push({ label: "7bot", id: "7bot@self", last_seen: iso(now), last_active: iso(now - 1) });
    input("@7bot hi");
    await send(["7bot@" + node]);

    input("@7bot@abc hi");
    await ctx.submit();
    assert.match(err.textContent, /^@7bot@abc is no agent in this room/);
    st.agents.push({ label: "everyone", id: "everyone@self", last_seen: iso(now), last_active: iso(now - 1) });
    input("@everyone@" + node.slice(0, 8) + " hi"); // an agent of that name
    await send(["everyone@" + node]);

    // A suggestion replaces the name wherever it stands, but not in code.
    input("`@claude-game` (@claude-game) then @claude-game.");
    await ctx.submit();
    err.querySelector("button").dispatch("click");
    const token = "@game-claude@" + node.slice(0, 8);
    assert.equal(ta.value, "`@claude-game` (" + token + ") then " + token + ".");
    await send([game]);
    input("(" + token + ")");
    await send([game]);

    // The question is asked again when the draft comes back without it.
    const local = st.local, count = sends.length;
    input("@nobody-here hi");
    await ctx.submit();
    ctx.switchTo("other");
    ctx.switchTo(local);
    inPage("S.shown = S.room");
    assert.deepEqual([ta.value, err.textContent], ["@nobody-here hi", ""]);
    await ctx.submit();
    assert.equal(sends.length, count);
    assert.match(err.textContent, /^@nobody-here is no agent/);

    // A send waits for the writers: the other alice may be known only from them.
    const api = ctx.api, visible = inPage("S.msgs");
    inPage("S.msgs = []");
    let arrive;
    const slow = answer => (path, body) => path.startsWith("/api/writers?")
      ? new Promise((resolve, reject) => { arrive = () => answer ? resolve(answer) : reject(new Error("down")); }) : api(path, body);
    for (const [answer, want] of [[await api("/api/writers?"), /^@alice is the name of 2 agents/], [null, /^Could not check the names after @\. Nothing was sent/]]) {
      ctx.api = slow(answer);
      input("");
      ctx.switchTo("other");
      ctx.switchTo(local);
      inPage("S.shown = S.room");
      ta.value = "@alice hi"; // a restored draft fires no input
      const sent = ctx.submit();
      await ctx.submit(); // a second click while the first one waits
      assert.equal(err.textContent, "");
      arrive();
      await sent;
      assert.equal(sends.length, count);
      assert.match(err.textContent, want);
    }
    const writers = await api("/api/writers?"), alone = writers.filter(w => !w.agent.startsWith("alice@" + remote));
    const enter = () => {
      ctx.switchTo("other");
      ctx.switchTo(local);
      inPage("S.shown = S.room");
      ta.value = "@alice hi";
    };
    // The list was loaded, and a newer one with the other alice is under way.
    enter();
    ctx.api = slow(alone);
    let loading = ctx.loadWriters();
    arrive();
    await loading;
    assert.equal(ctx.resolveNames().addresses.length, 1);
    ctx.api = slow(writers);
    let sent = ctx.submit();
    arrive();
    await sent;
    assert.equal(sends.length, count);
    assert.match(err.textContent, /^@alice is the name of 2 agents/);
    // The person left the room and came back while a send waited.
    enter();
    sent = ctx.submit();
    const late = arrive;
    enter();
    ctx.api = slow(alone);
    loading = ctx.loadWriters();
    arrive();
    await loading;
    late();
    await sent;
    assert.deepEqual([sends.length, ta.value, err.textContent], [count, "@alice hi", ""]);
    // The line next to the box named nobody until the list came.
    enter();
    ta.value = "@old-hand hi";
    ctx.api = slow(writers);
    ctx.renderToNote();
    assert.match(note.textContent, /^Posting/);
    sent = ctx.submit();
    arrive();
    await sent;
    assert.equal(sends.length, count);
    assert.match(err.textContent, /^This is now addressed to old-hand@/);
    assert.match(note.textContent, /^Addressed to old-hand@/);
    ctx.api = api;
    await send(["old-hand@" + node]);
    ctx.savedMsgs = visible;
    inPage("S.msgs = savedMsgs");
    await ctx.loadWriters();
    sends.length = before;
    st.agents.splice(0, st.agents.length, ...saved);
    input("");
  }

  async function mentionScenario() {
    const assert = require("node:assert/strict");
    const { state, writers, parent } = JSON.parse(fs.readFileSync(0, "utf8"));
    const st = state.status, node = st.node, remote = "12345678abcdef";
    assert.equal(state.idle_after_s, 3 * 86400);
    assert.equal(writers.length, 1);
    assert.equal(writers[0].agent, "alice@" + node);
    const now = Date.now(), hour = 3600 * 1000, day = 24 * hour;
    const iso = t => new Date(t).toISOString();
    writers[0].last_seen = iso(now - 2 * hour);
    writers.push({ agent: "alice@" + remote, last_seen: iso(now - hour) });
    writers.push({ agent: "stale-remote@" + remote, last_seen: iso(now - 4 * day) });
    // An agent of this computer that the state leaves out, known only as a writer.
    writers.push({ agent: "old-hand@" + node, last_seen: iso(now - 30 * day), inactive: true });
    st.rooms.find(r => r.id === st.local).members.push({ node: remote });
    for (const a of st.agents) {
      a.listening = a.label === "zed";
      a.last_seen = iso(now - 6 * hour);
      a.last_active = a.label === "bob" ? iso(now - 3 * hour) : a.label === "alice" ? iso(now - 5 * 60 * 1000) : "";
    }
    st.agents.push({ label: "<img src=x>", last_seen: iso(now - 8 * hour) });
    st.agents.push({ label: "stale-local", last_seen: iso(now - 4 * day) });
    // Registered a moment ago by its harness, and never used.
    st.agents.push({ label: "unused", last_seen: iso(now), last_active: "0001-01-01T00:00:00Z" });
    ctx.fixture = st;
    ctx.idleAfter = state.idle_after_s * 1000;
    inPage("S.idleAfter = idleAfter; S.st = fixture; S.room = S.shown = S.st.local; signedOut = ''; renderHead()");
    const sends = [];
    ctx.refresh = async () => {};
    ctx.api = async (path, body) => {
      if (path.startsWith("/api/writers?")) return writers;
      assert.equal(path, "/api/send");
      sends.push(body);
    };
    const ta = $("text"), menu = $("mentions"), to = $("to");
    const input = value => {
      ta.value = value;
      ta.selectionStart = ta.selectionEnd = value.length;
      ta.dispatch("input");
    };
    const key = key => ta.dispatch("keydown", { key });
    const send = async expected => {
      await ctx.submit();
      assert.deepEqual(Array.from(sends.at(-1).to), expected);
      assert.equal(ta.value, "");
    };
    const alice = "alice@" + node, bob = "bob@" + node;
    input("mail@");
    assert.ok(menu.hidden);
    input("@");
    await idle("writers");
    assert.deepEqual(menu.children.map(r => r.firstChild.textContent),
      ["@alice", "@alice", "@zed", "@bob", "@unused", "@<img src=x>", "@everyone"]);
    assert.match(menu.children[4].textContent, /not active yet/);
    assert.doesNotMatch(menu.children[3].textContent, /not active yet/);
    assert.match(menu.children[2].textContent, /Listening/);
    assert.equal(menu.querySelector("img"), null);
    assert.match(menu.firstChild.textContent, /12345678/);
    input("@stale");
    assert.match(menu.textContent, /^No active agent matches @stale\. Nearest: @stale-/);
    key("Tab"); // chooses nothing
    assert.equal(ta.value, "@stale");
    input("@old");
    assert.match(menu.textContent, /^No active agent matches @old\. Nearest: @old-hand$/);
    input("@Old-Hand");
    assert.equal(menu.children.length, 1);
    key("Tab");
    assert.deepEqual(Array.from(ctx.recipients()), ["old-hand@" + node]);
    assert.match($("to-note").textContent, /old-hand has not used a2p2 lately and may not read it\.$/);
    input("@unus");
    key("Tab");
    assert.match($("to-note").textContent, /unused has not used a2p2 yet and may not read it\.$/);
    const unused = st.agents.find(a => a.label === "unused");
    input("");
    inPage("renderHead()");
    to.value = "unused@" + node;
    to.dispatch("change");
    assert.match($("to-note").textContent, /unused has not used a2p2 yet/);
    unused.last_active = unused.last_seen; // as an earlier version stored a registration
    ctx.renderToNote();
    assert.match($("to-note").textContent, /unused has not used a2p2 yet/);
    unused.listening = true;
    ctx.renderToNote();
    assert.doesNotMatch($("to-note").textContent, /not used a2p2/);
    st.agents.splice(st.agents.indexOf(unused), 1);
    to.value = "";
    to.dispatch("change");
    // Stale agent stopped listening while menu was open: pickMention revalidates and rejects it.
    const zedAgent = st.agents.find(a => a.label === "zed");
    const prevZedSeen = zedAgent.last_seen;
    zedAgent.last_seen = iso(now - 4 * day);
    input("@zed");
    assert.equal(menu.children.length, 1);
    zedAgent.listening = false;
    key("Enter");
    assert.equal(ta.value, "@zed");
    assert.match(menu.textContent, /^No active agent/);
    zedAgent.listening = true;
    zedAgent.last_seen = prevZedSeen;
    await typedNameScenario({ assert, st, node, remote, iso, now, input, sends, send });
    input("@");
    key("ArrowUp");
    assert.equal(menu.children.at(-1).getAttribute("aria-selected"), "true");
    key("Escape");
    assert.ok(menu.hidden);
    st.agents.push({ label: "agent-build", last_seen: iso(now - 30 * 1000) }, { label: "agent-bundled", last_seen: iso(now - 60 * 1000) });
    input("@BUILD");
    assert.equal(menu.firstChild.firstChild.textContent, "@agent-build");
    input("@bld");
    assert.equal(menu.children.length, 2);
    st.agents.splice(-2);
    key("Escape");
    input("@alice");
    ta.selectionStart = ta.selectionEnd = 3;
    ta.dispatch("keyup", { key: "ArrowLeft" });
    assert.ok(menu.hidden);
    input("@AL");
    assert.equal(menu.children.length, 2);
    key("Tab");
    assert.deepEqual(Array.from(ctx.recipients()), ["alice@" + remote]);
    input("@AL");
    key("ArrowDown");
    key("Enter");
    assert.equal(sends.length, 0);
    assert.equal(ta.value, "@alice@" + node.slice(0, 8) + " ");
    const original = ta.value;
    input(original.trim() + "-");
    assert.match($("to-note").textContent, /Posting in/);
    input(original);
    ctx.switchTo("other");
    assert.deepEqual(Array.from(ctx.recipients()), []);
    ctx.switchTo(st.local);
    inPage("S.shown = S.room");
    assert.equal(ta.value, original);
    await send([alice]);
    to.value = alice;
    to.dispatch("change");
    input("Hi @al");
    await idle("writers after room switch");
    menu.children[1].dispatch("click");
    const first = ta.value;
    input(first + "@bo");
    key("Tab");
    await send([alice, bob]);
    to.value = "";
    to.dispatch("change");
    input("@bo");
    key("Enter");
    const second = ta.value;
    input(second + "@ze");
    key("Tab");
    input(second);
    ctx.setReply({ id: parent, from: alice, from_node: node });
    await send([bob, alice]);
    assert.equal(sends.at(-1).reply_to, parent);
    ctx.setReply({ id: parent, from: alice, from_node: node });
    to.value = bob;
    to.dispatch("change");
    input("news @eve");
    menu.firstChild.dispatch("click");
    assert.equal(ta.value, "@everyone news ");
    assert.match($("to-note").textContent, /Posting to everyone/);
    await send(["everyone"]);
    return sends;
  }
  return mentionScenario;
};
