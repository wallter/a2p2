"use strict";
// The Read tools panel closes with Escape and a press outside.

module.exports = ({ document, $ }) => {
  async function run() {
    const assert = require("node:assert/strict");
    const tools = $("read-tools"), summary = tools.querySelector("summary");
    $("app").hidden = false;
    summary.focus = () => { document.activeElement = summary; };
    const press = () => document.dispatch("keydown", { key: "Escape", target: document.body });
    tools.open = true;
    $("search").hidden = false;
    document.dispatch("pointerdown", { target: $("read-room") });
    document.dispatch("pointerdown", { target: summary });
    assert.ok(tools.open, "a press inside closed the panel");
    press();
    assert.ok(!tools.open);
    assert.equal(document.activeElement, summary);
    assert.ok(!$("search").hidden, "one Escape closed two things");
    tools.open = true;
    document.activeElement = null;
    document.dispatch("pointerdown", { target: $("text") });
    assert.ok(!tools.open, "a press outside left the panel open");
    assert.equal(document.activeElement, null, "a press outside moved focus");
  }
  return run;
};
