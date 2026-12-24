"use strict";
// How text is drawn: escaping, markdown and choices.

module.exports = ({ fs, win, ctx, document, root, Element, $, inPage, idle, posts, net, spec, probePath }) => {
  // escapeScenario runs with PROBE_JSON, a JSON object: strings, an array
  // of strings, and sentences, an array of sentences the daemon wrote with
  // node.Isolate. It writes the page's escapeDisplay, escapeText,
  // displayHidden, escapeChoice, choiceHidden and drawnLabel of each
  // string, and whether its escapeDisplay is in NFC; how the
  // page draws each sentence (its text, and the text of each bdi element);
  // the bdi elements of each request card's text and of the line that says
  // who asked the first question;
  // what the "Needs you" section shows for each question; and the posts
  // made by clicking each choice, the ones the page shows escaped first.
  async function escapeScenario(out) {
    const probe = JSON.parse(fs.readFileSync(probePath, "utf8"));
    const fns = ["escapeDisplay", "escapeText", "displayHidden", "escapeChoice", "choiceHidden", "drawnLabel"].map(inPage);
    // and whether the label as escaped is already in NFC, which drawnLabel
    // normalises to and display.LabelKey does not
    const nfc = (s) => { const e = fns[0](s); return e.normalize("NFC") === e; };
    out.probe = probe.strings.map((s) => fns.map((f) => f(s)).concat([nfc(s)]));
    const isolated = inPage("isolated");
    out.sentences = probe.sentences.map((s) => {
      const parts = isolated(s);
      return { text: parts.map((p) => (p.nodeType ? p.textContent : p)).join(""),
        bdi: parts.filter((p) => p.nodeType && p.tagName === "BDI").map((p) => p.textContent) };
    });
    out.bdi = $("rooms").querySelectorAll("bdi").map((b) => b.textContent);
    out.requestBDI = $("requests").querySelectorAll("div.txt").map((t) => t.querySelectorAll("bdi").map((b) => b.textContent));
    out.requestTexts = $("requests").children.map((card) => card.textContent);
    const asked = $("questions").children[0] && $("questions").children[0].querySelector("div.sub");
    out.questionBDI = asked ? asked.querySelectorAll("bdi").map((b) => b.textContent) : [];
    out.questionsTitleHidden = $("questions-title").hidden;
    out.nodeOpen = $("node").textContent; // the details of the room opened
    out.questions = $("questions").children.map((card) => ({
      cls: card.className, text: card.textContent,
      choices: card.querySelectorAll("button.choice").map((b) => b.textContent),
      primary: card.querySelectorAll("button.pri").length,
    }));
    out.clicks = [];
    const card = $("questions").children[0];
    if (!card) return;
    const buttons = card.querySelectorAll("button.choice");
    buttons.sort((a, b) => Number(!a.textContent.includes("\\u{")) - Number(!b.textContent.includes("\\u{")));
    for (const b of buttons) {
      posts.length = 0;
      b.dispatch("click");
      await idle("a choice");
      // The stand-in has no isConnected, so the page writes the error to the
      // outcome line instead of the card.
      out.clicks.push({ label: b.textContent, posts: posts.slice(),
        error: card.querySelector("div.question-error").textContent || $("outcome").textContent });
      // The outcome line is drawn again for the next click, even with the same text.
      inPage("S.outcome = ''; S.sigs.n = ''");
      $("outcome").textContent = "";
      if (posts.length) break;
    }
  }

  // markdownScenario (spec.md: {inputs, hostile}): the tree markdown.js builds
  // for each input (escapeText first, as the page does), the time and size of
  // the tree for each hostile input, and what the page draws: the stream, a
  // question card, a request card, the toggle, and how often the renderer ran
  // when the stream was drawn again.
  function ser(n) {
    if (n.nodeType === 3) return { t: n.data };
    return { tag: n.tagName.toLowerCase(), cls: n.className, role: n.attrs.role || "", level: n.attrs["aria-level"] || "", value: n.attrs.value || "",
      attrs: Object.keys(n.attrs), kids: n.children.map(ser) };
  }

  async function markdownScenario(out) {
    const render = inPage("renderMarkdown"), esc = inPage("escapeText");
    const m = out.md = { trees: spec.md.inputs.map((s) => render(esc(s)).map(ser)), escaped: spec.md.inputs.map(esc), hostile: [] };
    for (const s of spec.md.hostile) {
      const t0 = Date.now(), nodes = render(esc(s));
      let count = 0, depth = 0;
      const walk = (n, d) => { count++; depth = Math.max(depth, d); for (const k of n.children || []) walk(k, d + 1); };
      for (const n of nodes) walk(n, 1);
      m.hostile.push({ ms: Date.now() - t0, count, depth, len: s.length });
    }
    const tags = (e) => e._all(() => true).map((c) => c.tagName.toLowerCase());
    const link = (root) => root.querySelectorAll("button").find((b) => /^Show (as written|formatted)$/.test(b.textContent));
    net.dropHistory = false; // the first scenario emptied the history; the room's messages are drawn again
    inPage("refresh(true)");
    await idle("the history again");
    let renders = 0;
    const orig = win.renderMarkdown;
    win.renderMarkdown = (t) => { renders++; return orig(t); };
    inPage("S.sigs.s = ''; S.sigs.n = ''");
    inPage("refresh(true)");
    await idle("the redraw");
    m.rendersOnRedraw = renders;
    const page = out.mdPage = {};
    const msg = $("msgs").children.find((d) => d.textContent.includes("Heading"));
    const body = (d) => d.querySelectorAll("div.body")[0];
    page.stream = { tags: tags(body(msg)), text: body(msg).textContent, link: link(msg).textContent, cls: body(msg).className };
    link(msg).dispatch("click");
    page.written = { tags: tags(body(msg)), text: body(msg).textContent, link: link(msg).textContent, cls: body(msg).className };
    inPage("S.sigs.s = ''");
    inPage("refresh(true)");
    await idle("the redraw as written");
    const again = $("msgs").children.find((d) => d.textContent.includes("Heading"));
    page.writtenKept = { tags: tags(body(again)), link: link(again).textContent };
    link(again).dispatch("click");
    page.formatted = { tags: tags(body(again)), link: link(again).textContent };
    checkActionRedraw(again);
    const q = $("questions").children[0];
    page.question = { tags: tags(q), text: q.querySelectorAll("div.txt")[0].textContent, link: link(q) ? link(q).textContent : "" };
    const r = $("requests").children[0];
    page.request = { tags: tags(r), text: r.textContent };
    page.choices = $("questions").querySelectorAll("button.choice").map((b) => b.textContent);
    page.alerts = $("alerts").textContent;
    // Each view keeps its own choice: the stream's copy is shown as written
    // (it is formatted now), then the thread and the card are opened.
    const streamMsg = () => $("msgs").children.find((d) => d.textContent.includes("Heading"));
    link(streamMsg()).dispatch("click");
    inPage("openThread(" + JSON.stringify(spec.md.thread) + ")");
    await idle("the thread");
    const dlg = $("tracebody");
    page.threadTags = dlg ? tags(dlg) : [];
    const entry = () => dlg.querySelectorAll("div.thr").find((d) => d.textContent.includes("Heading"));
    page.thread = { link: link(entry()).textContent, tags: tags(entry()) };
    link(entry()).dispatch("click");
    page.threadAfter = { link: link(entry()).textContent, tags: tags(entry()), cls: entry().querySelectorAll("div.body")[0].className };
    page.streamAfterThread = { link: link(streamMsg()).textContent, tags: tags(streamMsg()) };
    const askCopy = $("msgs").children.find((d) => d.textContent.includes("Ask"));
    link(askCopy).dispatch("click");
    inPage("S.sigs.n = ''");
    inPage("refresh(true)");
    await idle("the redraw after the toggles");
    const card = $("questions").children[0];
    page.cardAfterStreamToggle = { link: link(card).textContent, tags: tags(card), cls: card.querySelectorAll("div.txt")[0].className };
    link(card).dispatch("click");
    page.cardWritten = { link: link(card).textContent, tags: tags(card), cls: card.querySelectorAll("div.txt")[0].className, text: card.querySelectorAll("div.txt")[0].textContent };
  }

  function checkActionRedraw(row) {
    const previous = document.activeElement, focus = Element.prototype.focus;
    const bar = row.querySelector(".actions"), target = bar.children[2];
    const entry = inPage("all()").find(m => m.key === row.dataset.key);
    const late = entry.late;
    try {
      Element.prototype.focus = function () { document.activeElement = this; };
      target.focus();
      bar.dispatch("focusin", { target });
      entry.late = !late;
      ctx.renderStream(true);
      const replacement = $("msgs").children.find(r => r.dataset.key === row.dataset.key);
      const trace = replacement.querySelector(".actions").children[2];
      if (trace === target || trace !== document.activeElement || trace.tabIndex !== 0) throw new Error("lost Trace on metadata redraw");
      document.activeElement = $("text");
      entry.late = late;
      ctx.renderStream(true);
      if (document.activeElement !== $("text")) throw new Error("redraw took focus from editor");
      const current = $("msgs").children.find(r => r.dataset.key === row.dataset.key).querySelector(".actions");
      if (current.children[2].tabIndex !== 0) throw new Error("redraw forgot Trace while editing");
      current.dispatch("focusin", { target: current.firstChild });
    } finally {
      entry.late = late;
      Element.prototype.focus = focus;
      document.activeElement = previous;
    }
  }
  return { escapeScenario, markdownScenario };
};
