"use strict";
// The Needs you and For you lists, and a reply from the message box.

module.exports = ({ win, $, inPage, idle, sleep, stdinLine, calls, net, spec, errors, roomId, pauseDone }) => {
  // needsScenario presses "Mark all handled without replying" and writes what
  // the page drew before and after, and the calls it made. spec: draft (text
  // of a question whose input gets a draft), replying (text of a question
  // whose reply is held in flight, its input emptied), failId (an ack of this
  // message id fails), pause (hold the first ack and print PAUSE; the test
  // changes the room and writes a line to stdin).
  async function needsScenario(out) {
    const cards = () => $("questions").children;
    const card = (t) => cards().find((c) => c.textContent.includes(t));
    const texts = () => cards().map((c) => c.querySelector("div.txt").textContent);
    const n = out.needs = { before: { title: $("questions-title").hidden, button: $("mark-all").hidden, label: $("mark-all").textContent,
      note: $("questions-note").hidden ? "" : $("questions-note").textContent, cards: texts(), requests: $("requests").children.length } };
    if (spec.keys) {
      // Enter sends, Shift+Enter and Enter during IME composition do not; the box grows with its text.
      const c = card(spec.keys), ta = c.querySelector("textarea");
      n.keys = { tag: ta.tagName, sent: [] };
      const press = async (extra) => {
        calls.length = 0;
        ta.dispatch("keydown", Object.assign({ key: "Enter", shiftKey: false, isComposing: false }, extra));
        await idle("a key");
        n.keys.sent.push(calls.filter((x) => x.path === "/api/send").map((x) => x.body.text));
      };
      ta.value = "line one\nline two";
      await press({ shiftKey: true });
      await press({ isComposing: true });
      ta.scrollHeight = 123;
      ta.dispatch("input");
      n.keys.height = ta.style.height;
      await press({});
      n.keys.after = texts();
      n.keys.draft = card(spec.keys)?.querySelector("textarea").value;
      n.paths = calls.map(x => x.path);
      n.outcomeAtEnd = $("outcome").textContent;
      return;
    }
    if (spec.draft) card(spec.draft).querySelector("textarea").value = "half a reply";
    if (spec.replying) {
      const c = card(spec.replying);
      net.holdSend = new Promise((r) => { n.release = r; net.releaseSend = r; });
      c.querySelector("textarea").value = "my reply";
      c.querySelectorAll("button").find((b) => b.textContent === "Send reply").dispatch("click");
      c.querySelector("textarea").value = "";
      await sleep(50);
    }
    calls.length = 0;
    if (spec.oldState) {
      // Take the snapshot now. Deliver it only after the report failed.
      const fetchPage = win.fetch;
      win.fetch = async (...args) => {
        win.fetch = fetchPage;
        const state = await fetchPage(...args);
        await inPage("dismissAll()");
        return state;
      };
      await inPage("refresh(true)");
    } else {
      if (spec.pauseSeen) {
        const fetchPage = win.fetch;
        win.fetch = async (path, opts) => {
          if (path === "/api/seen") {
            win.fetch = fetchPage;
            await inPage("refresh(true)");
            const rows = $("retries").children.length;
            await inPage("retryAck(S.retries[0])"); // even a stale click must do nothing
            n.duringSeen = { rows, acks: calls.filter((c) => c.path === "/api/ack").length };
          }
          return fetchPage(path, opts);
        };
      }
      $("mark-all").dispatch("click");
    }
    if (spec.pause) await pauseDone;
    await idle("mark all");
    n.acks = calls.filter((c) => c.path === "/api/ack").map((c) => c.body);
    n.paths = calls.map((c) => c.path);
    if (spec.replying) {
      n.acksBeforeRelease = n.acks.length;
      n.outcomeBeforeRelease = $("outcome").textContent;
      n.release();
      net.holdSend = null;
      await idle("the held reply");
    }
    n.outcomeAtEnd = $("outcome").textContent;
    if (spec.pauseBeforeRefresh) { process.stdout.write("PAUSE\n"); await stdinLine(); }
    n.retryRows = $("retries").children.map((c) => c.textContent);
    inPage("S.sigs.n = ''");
    inPage("refresh(true)");
    await idle("a refresh after the press");
    n.afterRefresh = { outcome: $("outcome").textContent, retries: $("retries").children.map((c) => c.textContent) };
    if (spec.retry && $("retries").children.length) {
      const b = $("retries").querySelectorAll("button")[0];
      // staleRetry: the version it reports is not the message's any more
      if (spec.staleRetry) inPage("S.retries[0].m = Object.assign({}, S.retries[0].m, { version: 'stale' })");
      calls.length = 0;
      b.dispatch("click");
      await idle("the retry");
      n.retried = { acks: calls.filter((c) => c.path === "/api/ack").map((c) => c.body), rows: $("retries").children.length, outcome: $("outcome").textContent };
    }
    n.after = { cards: texts(), outcome: $("outcome").textContent, button: $("mark-all").hidden, requests: $("requests").children.length,
      errors: cards().map((c) => c.querySelector("div.question-error").textContent) };
    n.calls = calls.map((c) => c.path + " " + JSON.stringify(c.body));
  }

  // replyBoxScenario replies to the message whose text is spec.replyTo with the
  // message's Reply button and the page's own message box.
  async function replyBoxScenario(out) {
    net.dropHistory = false; // the scenario before this one leaves the history off
    inPage("switchTo(" + JSON.stringify(roomId) + "); S.shown = null; refresh(true)");
    await idle("opening the room");
    const row = $("stream")._all((c) => c.className.split(" ").includes("msg")).find((c) => c.textContent.includes(spec.replyTo));
    row._all((c) => c.tagName === "BUTTON" && c.name === "reply")[0].dispatch("click");
    // answering: the card's button is already at work on this question.
    if (spec.answering) inPage("answering.add(S.questions.find((q) => q.text === " + JSON.stringify(spec.replyTo) + ").key)");
    calls.length = 0;
    $("text").value = "my answer";
    $("compose").dispatch("submit");
    await idle("the reply");
    const shown = () => ({ cards: $("questions").children.map((c) => c.querySelector("div.txt").textContent),
      outcome: $("outcome").textContent, retries: $("retries").children.map((c) => c.textContent),
      draft: $("text").value, resend: $("send-status").textContent });
    out.replyBox = { after: shown(), calls: calls.filter((c) => c.path === "/api/send" || c.path === "/api/ack").map((c) => c.path) };
    if ($("retries").children.length) {
      calls.length = 0;
      $("retries").querySelectorAll("button")[0].dispatch("click");
      await idle("the retry");
      out.replyBox.retried = shown();
      out.replyBox.retriedCalls = calls.filter((c) => c.path === "/api/send" || c.path === "/api/ack").map((c) => c.path);
    }
  }

  // foryouScenario reports the page's "For you" list. With spec.clear it
  // presses "Clear all" and reports what it drew and the calls it made.
  // spec.pause holds the first handled report, so the test can send another
  // reply while the press is under way. With spec.twice it presses twice, with
  // spec.row it presses that button of the newest row instead, and with
  // spec.retry then the first button under "retries".
  async function foryouScenario(out) {
    const rows = () => $("foryou-rows").children;
    const n = out.foryou = {
      sectionHidden: $("foryou").hidden, open: $("foryou-list").open,
      title: $("foryou-title").textContent, rows: rows().length, texts: rows().map((r) => r.textContent),
      questions: $("questions").children.map((c) => c.textContent), requests: $("requests").children.length,
    };
    if (!spec.clear && !spec.row) return;
    calls.length = 0;
    if (spec.row) {
      rows()[0].querySelectorAll("button").find((b) => b.textContent === spec.row).dispatch("click");
    } else {
      $("foryou-clear").dispatch("click");
      if (spec.twice) $("foryou-clear").dispatch("click");
    }
    if (spec.pause) await pauseDone;
    await idle("clear all");
    n.acks = calls.filter((c) => c.path === "/api/ack").map((c) => c.body);
    n.seen = calls.filter((c) => c.path === "/api/seen").length;
    n.paths = calls.map((c) => c.path);
    n.outcome = $("outcome").textContent;
    n.dialog = $("tracebody").textContent;
    if (spec.retry) {
      calls.length = 0;
      $("retries").querySelector("button").dispatch("click");
      await idle("the retry");
      n.retried = calls.map((c) => ({ path: c.path, ...c.body }));
    }
    inPage("S.sigs.fy = ''");
    inPage("refresh(true)");
    await idle("a refresh after the press");
    n.after = { title: $("foryou-title").textContent, hidden: $("foryou").hidden, rows: rows().length, texts: rows().map((r) => r.textContent),
      questions: $("questions").children.map((c) => c.textContent), outcome: $("outcome").textContent };
  }
  return { needsScenario, replyBoxScenario, foryouScenario };
};
