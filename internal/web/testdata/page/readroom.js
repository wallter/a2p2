"use strict";
// Mark room read.

module.exports = ({ $, inPage, idle, calls, net, spec }) => {
  // readRoomScenario reports the "Mark room read" button of the open room,
  // presses it, and reports the calls the press made and what the page then
  // shows. spec.failSeenAt makes that call to /api/seen (counted from 1) fail, and
  // spec.refuseSeen answers every call to it with no key confirmed.
  async function readRoomScenario(out) {
    const b = $("read-room");
    const n = out.readRoom = { hiddenBefore: b.hidden, headBefore: $("unread").textContent, seenBefore: calls.filter((c) => c.path === "/api/seen").length };
    if (b.hidden) return;
    calls.length = 0;
    net.inReadRoomScenario = true;
    net.readRoomActive = 0;
    net.readRoomMaxConcurrent = 0;
    net.readRoomDelayed = false;
    net.abortedCheckRun = false;
    net.switchTriggered = false;
    if (spec.clickDuringRefresh) inPage("refresh(true)");
    b.dispatch("click");
    b.dispatch("click");
    if (spec.pollDuring) inPage("refresh(true)");
    n.disabledWhileRunning = b.disabled;
    await idle("mark room read");
    n.maxConcurrent = net.readRoomMaxConcurrent;
    n.abortedCheckRun = net.abortedCheckRun;
    n.shownAfter = inPage("S.shown") || "";
    n.signedOutAfter = inPage("signedOut") || "";
    n.seen = calls.filter((c) => c.path === "/api/seen").map((c) => c.body.entries.length);
    n.outcome = $("read-room-status").textContent;
    n.hiddenAfter = b.hidden;
    n.headAfter = $("unread").textContent;
    n.disabledAfter = b.disabled;
  }
  return readRoomScenario;
};
