"use strict";
// The Needs you and For you lists, and a reply from the message box.

module.exports = ({ win, $, inPage, idle, sleep, stdinLine, calls, net, spec, errors, roomId, pauseDone }) => {
  // needsScenario presses "Mark all handled without replying" and writes what
  // the page drew before and after, and the calls it made. spec: draft (text
  // of a question whose input gets a draft), replying (text of a question
  // whose reply is held in flight, its input emptied), failId (an ack of this
  // message id fails), pause (hold the first ack and print PAUSE; the test
  // changes the room and writes a line to stdin). redraft (text of a question:
  // type in its box, then PAUSE for the test to edit it) and twice (text of a
  // question: answer it with states held back, then press again).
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
    if (spec.redraft) {
      card(spec.redraft).querySelector("textarea").value = "half an answer";
      process.stdout.write("PAUSE\n"); await stdinLine();
      inPage("refresh(true)");
      await idle("the edit");
      n.redraft = cards().map((c) => [c.querySelector("div.txt").textContent, c.querySelector("textarea").value]);
      return;
    }
    if (spec.twice) {
      const until = async (done) => { for (const end = Date.now() + 60000; !done() && Date.now() < end;) await sleep(10); };
      // Each state is fetched at once and delivered when its gate opens.
      const fetchPage = win.fetch, gates = [];
      let gated = true;
      win.fetch = async (path, opts) => {
        const r = await fetchPage(path, opts);
        if (gated && String(path).startsWith("/api/state") && !String(path).includes("check=")) await new Promise((open) => gates.push(open));
        return r;
      };
      inPage("refresh(true)"); // asked for before the answer
      await until(() => gates.length);
      const c = card(spec.twice), send = c.querySelectorAll("button").find((b) => b.textContent === "Send reply");
      c.querySelector("textarea").value = "yes";
      calls.length = 0;
      send.dispatch("click");
      await until(() => !card(spec.twice));
      n.twice = { listedAfterSend: !!card(spec.twice) };
      if (card(spec.twice)) send.dispatch("click");
      gates.shift()(); // the old state arrives
      await sleep(100);
      n.twice.listedByOldState = !!card(spec.twice);
      gated = false; // also for one that is still being fetched
      for (const open of gates) open();
      await idle("the answer");
      n.paths = calls.map((x) => x.path);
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
    $("mark-all").dispatch("click");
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
    inPage("S.sigs.n = ''");
    inPage("refresh(true)");
    await idle("a refresh after the press");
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
    calls.length = 0;
    $("text").value = "my answer";
    $("compose").dispatch("submit");
    await idle("the reply");
    const shown = () => ({ cards: $("questions").children.map((c) => c.querySelector("div.txt").textContent),
      outcome: $("outcome").textContent, draft: $("text").value, resend: $("send-status").textContent, notes: $("send-notes").textContent });
    out.replyBox = { after: shown(), calls: calls.filter((c) => c.path === "/api/send" || c.path === "/api/ack").map((c) => c.path) };
  }

  // foryouScenario reports the page's "For you" list. With spec.clear it
  // presses "Clear all" and reports what it drew and the calls it made.
  // spec.pause holds the first handled report, so the test can send another
  // reply while the press is under way. With spec.twice it presses twice, with
  // spec.row it presses that button of the newest row instead.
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
    inPage("S.sigs.fy = ''");
    inPage("refresh(true)");
    await idle("a refresh after the press");
    n.after = { title: $("foryou-title").textContent, hidden: $("foryou").hidden, rows: rows().length, texts: rows().map((r) => r.textContent),
      questions: $("questions").children.map((c) => c.textContent), outcome: $("outcome").textContent };
  }
  return { needsScenario, replyBoxScenario, foryouScenario };
};
