"use strict";
// The room list: order, badges, hiding a room; the theme is remembered.

module.exports = ({ ctx, document, $, inPage, preferences }) => {
  async function run() {
    const assert = require("node:assert/strict");
    inPage(`
      S.st = {node:"n", local:"a", rooms:[{id:"a", label:"alpha"}, {id:"b", label:"beta"}]};
      S.room = S.shown = "a";
      S.counts = {a:30,b:10};
      S.activity = {a:10,b:20};
      renderSide(); renderHead();
    `);
    const visible = $("rooms"), hidden = $("hidden-rooms");
    assert.equal(visible.firstChild.firstChild.dataset.room, "b");
    assert.equal(visible.querySelector(".badge"), null);
    assert.equal(visible.children[1].firstChild.getAttribute("aria-current"), "true");
    visible.firstChild.children[1].click();
    assert.equal(preferences.get("a2p2.hiddenRooms"), '["b"]');
    assert.equal(hidden.children.length, 1);
    hidden.firstChild.children[1].click();
    assert.equal(visible.children.length, 2);
    visible.firstChild.children[1].click();
    const proto = Object.getPrototypeOf($("archive-title"));
    const prevFocus = proto.focus;
    proto.focus = function() { inPage("document").activeElement = this; };
    try {
      $("archive-title").focus();
      inPage('S.questions = [{room:"b"}]; S.requests = [{room:"b"}]; S.replies = [{room:"a"}]; S.humanMentions = {a:1}; renderSide()');
      assert.ok($("archive").hidden);
      assert.equal(inPage("document.activeElement"), visible.firstChild.firstChild);
    } finally {
      proto.focus = prevFocus;
    }
    assert.equal(preferences.get("a2p2.hiddenRooms"), "[]");
    assert.deepEqual(visible.querySelectorAll(".badge").map(b => b.textContent), ["2","2"]);
    assert.equal(visible.firstChild.children.length, 1, "a room that waits for the person can be hidden");

    // Rooms that need the person come before busier ones; one machine is not worth a line.
    inPage("S.questions = [{room:'a'}]; S.requests = S.replies = []; S.humanMentions = {}; renderSide()");
    assert.deepEqual(visible.children.map(li => li.firstChild.dataset.room), ["a", "b"]);
    assert.equal(visible.children[1].textContent, "beta");
    const hide = visible.children[1].children[1];
    assert.match(hide.getAttribute("aria-label"), /^Hide .*beta/);
    assert.equal(hide.querySelector("path").getAttribute("d"), inPage("paths.hideRoom"));
    assert.equal(hide.tabIndex, -1);
    let reached = false;
    hide.focus = () => { reached = true; };
    visible.children[1].dispatch("keydown", { key: "ArrowRight" });
    assert.ok(reached, "the right arrow does not reach Hide");

    // A long list gets a box that narrows it; Enter opens the first room left.
    const filter = $("room-filter");
    assert.ok(filter.hidden);
    inPage("for (let i = 0; i < 9; i++) S.st.rooms.push({id: 'r' + i, label: 'room ' + i}); renderSide()");
    assert.ok(!filter.hidden);
    filter.value = "M 7";
    filter.dispatch("input");
    assert.deepEqual(visible.children.filter(li => !li.hidden).map(li => li.firstChild.dataset.room), ["r7"]);
    let opened;
    ctx.openRoom = id => { opened = id; };
    filter.dispatch("keydown", { key: "Enter" });
    assert.deepEqual([opened, filter.value, visible.children.some(li => li.hidden)], ["r7", "", false]);
    ctx.switchTo("b");
    assert.equal(preferences.get("a2p2.room"), "b");
    assert.equal($("details").querySelector("path").getAttribute("d"), inPage("paths.details"));
    // The harness says the system prefers dark.
    const theme = () => inPage("document.body.dataset.theme");
    assert.equal(theme(), "dark");
    $("theme").click();
    assert.deepEqual([theme(), preferences.get("a2p2.theme")], ["light", "light"]);
    assert.equal($("toggle-updates").getAttribute("aria-controls"), "aside");
  }
  return run;
};
