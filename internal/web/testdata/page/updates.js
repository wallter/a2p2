"use strict";
// The Updates panel's buttons and the remembered choice.

module.exports = ({ ctx, document, $, inPage, preferences, errors }) => {
  async function run() {
    const assert = require("node:assert/strict");
    const toggle = $("toggle-updates");
    assert.equal(toggle.tagName, "BUTTON");
    assert.equal(toggle.getAttribute("aria-controls"), "aside");
    function check(collapsed) {
      assert.equal($("aside").hidden, collapsed);
      assert.equal(toggle.getAttribute("aria-expanded"), String(!collapsed));
      assert.equal(toggle.textContent, "Updates");
    }
    check(true);
    toggle.dispatch("click");
    check(false);
    assert.equal(preferences.get("a2p2.updatesCollapsed"), "false");
    const close = $("close-updates");
    assert.equal(close.getAttribute("aria-controls"), "aside");
    assert.equal($("updates-empty").hidden, false);
    document.activeElement = close;
    toggle.focus = () => { document.activeElement = toggle; };
    close.dispatch("click");
    check(true);
    assert.equal(document.activeElement, toggle);
    assert.equal(preferences.get("a2p2.updatesCollapsed"), "true");
    delete ctx.localStorage;
    toggle.dispatch("click");
    check(false);
    $("needs").hidden = false;
    inPage("syncUpdates()");
    assert.equal($("updates-empty").hidden, true);
    toggle.dispatch("click");
    check(true);
    const roomA = "1".repeat(64), roomB = "2".repeat(64);
    inPage(`S.st = { node: "a".repeat(64), local: "${roomA}", rooms: [
      { id: "${roomA}", label: "alpha", files: { mode: "carry", ask: false, held: 0, budget: 1024 } },
      { id: "${roomB}", label: "beta", files: { mode: "off", ask: true, held: 0, budget: 1024 } }
    ] }; S.room = "${roomA}"; S.shown = "${roomA}"; renderRoomFiles();`);
    inPage("room().files.held = 921; renderRoomFiles()");
    assert.doesNotMatch($("roomfiles").textContent, /Low file space/);
    inPage("room().files.held = 922; renderRoomFiles()");
    assert.match($("roomfiles").textContent, /Low file space in this room. 102 bytes free/);
    inPage("room().files.held = 0; renderRoomFiles()");
    inPage("S.st.files = {held: 1000, budget: 1000}; renderDetails()");
    assert.match($("machines-panel").textContent, /Low file space on this machine. 0 bytes free/);
    let resolveRoomFiles;
    const roomFilesDone = new Promise(resolve => { resolveRoomFiles = resolve; });
    ctx.refresh = async () => {};
    ctx.api = (path) => {
      if (path === "/api/room-files") return roomFilesDone;
      return Promise.resolve({});
    };
    inPage(`filesNote = "Files setting is now carry."; renderRoomFiles();`);
    assert.match($("roomfiles").textContent, /Files setting is now carry/);
    const pendingFiles = inPage(`setRoomFiles("${roomA}", "keep")`);
    ctx.switchTo(roomB);
    inPage("renderRoomFiles()");
    assert.doesNotMatch($("roomfiles").textContent, /Files setting is now/);
    resolveRoomFiles({ mode: "keep", ask: false });
    await pendingFiles;
    inPage("renderRoomFiles()");
    assert.doesNotMatch($("roomfiles").textContent, /Files setting is now/);
    assert.deepEqual(errors, []);
  }
  return run;
};
