"use strict";
// Checks that every run against the server makes: message buttons and files.

module.exports = ({ ctx, document, $, inPage }) => {
  function checkFileActions() {
    // A pending download can outlast the request. The reader must be
    // able to check again even if the message still shows the old state.
    for (const [state, label] of Object.entries({ here: "Download", partial: "Retry", coming: "Retry",
      not_fetched: "Fetch", unavailable: "Fetch", unknown: "" })) {
      const file = { state, sha384: "sha", name: "build.log", size: 10 };
      const message = { id: "msg", files: [file] };
      const row = ctx.filesOf(message);
      const action = row.querySelector("button");
      if ((action ? action.textContent : "") !== label) throw new Error("wrong file action for " + state);
      if (!action) continue;
      if (action.getAttribute("aria-label") !== label + " " + file.name) throw new Error("missing filename for " + state);
      const original = ctx.download;
      let calls = 0;
      try {
        ctx.download = (m, f) => {
          if (m !== message || f !== file) throw new Error("wrong attachment for " + state);
          calls++;
        };
        action.dispatch("click");
        if (calls !== 1) throw new Error("expected one download request for " + state);
      } finally {
        ctx.download = original;
      }
    }
  }

  function checkMessageActions() {
    const editor = $("text"), focus = editor.focus;
    let skipped = false;
    try {
      editor.focus = () => { skipped = true; };
      $("skip-history").dispatch("click");
      if (!skipped) throw new Error("history skip missed editor");
    } finally {
      editor.focus = focus;
    }
    const previous = ctx.getComputedStyle;
    const m = { key: "sample", id: "12345678", from: "reviewer", created: 0 };
    const bar = ctx.messageRow(m, ctx.messageBody(m, "hello", "body", "stream")).querySelector(".actions");
    if (bar.attrs.role !== "toolbar" || !bar.attrs["aria-label"].includes(m.from)) throw new Error("unnamed message actions");
    if (bar.attrs["aria-describedby"] !== $("action-help").id) throw new Error("missing toolbar help");
    const buttons = bar.children;
    let target = buttons[0];
    for (const b of buttons) b.focus = () => { target = b; bar.dispatch("focusin", { target }); };
    function check(index) {
      if (target !== buttons[index] || buttons.some(b => b.tabIndex !== (b === target ? 0 : -1))) throw new Error("wrong action " + index);
    }
    function press(key, index, ctrlKey = false) {
      let handled = false;
      bar.dispatch("keydown", { currentTarget: bar, target, key, ctrlKey, preventDefault() { handled = true; } });
      if (handled === ctrlKey) throw new Error("unexpected key handling " + key);
      check(index);
    }
    try {
      ctx.getComputedStyle = () => ({ flexDirection: "row" });
      bar.dispatch("focusin", { target: buttons[0].firstChild });
      check(0);
      press("ArrowLeft", 3);
      press("ArrowRight", 0);
      press("End", 3);
      press("Home", 0);
      press("End", 0, true);
      ctx.getComputedStyle = () => ({ flexDirection: "row-reverse" });
      press("ArrowRight", 3);
      press("ArrowLeft", 0);
      press("ArrowLeft", 1);
      press("Home", 3);
      press("End", 0);
    } finally {
      ctx.getComputedStyle = previous;
    }
  }

  // A thread reload can replace the file buttons. Keep the choice the
  // reader made while waiting, even when the attachment order changes.
  function checkFileFocus() {
    const previous = document.activeElement;
    const box = document.createElement("div");
    const files = ["first", "second"].map(name => ({ name, sha384: name, state: "here", size: 10 }));
    try {
      box.append(ctx.filesOf({ id: "message", files }));
      document.activeElement = box.querySelectorAll("button")[1];
      const key = ctx.focusedFile(box);
      box.replaceChildren(ctx.filesOf({ id: "message", files: [...files].reverse() }));
      const buttons = box.querySelectorAll("button");
      for (const button of buttons) button.focus = () => { document.activeElement = button; };
      ctx.restoreFileFocus(box, key);
      if (document.activeElement !== buttons[0]) throw new Error("lost focus on reordered attachment");
      document.activeElement = buttons[1];
      ctx.restoreFileFocus(box, key);
      if (document.activeElement !== buttons[1]) throw new Error("stole focus from a different attachment");
    } finally {
      document.activeElement = previous;
    }
  }

  // Hold the response while the same attachment appears in another view.
  // The daemon can share a transfer, but each browser response would save a copy.
  async function checkConcurrentDownloads() {
    const file = { state: "here", sha384: "one", name: "build.log", size: 10 };
    const message = { room: "room", id: "message", files: [file, { ...file, sha384: "two" }] };
    const original = { checkRun: ctx.checkRun, fetch: ctx.fetch, refresh: ctx.refresh };
    const priorSignOut = inPage("signedOut");
    const host = document.createElement("div");
    document.body.append(host);
    let requests = 0, release;
    const gate = new Promise(resolve => { release = resolve; });
    try {
      ctx.checkRun = async () => {};
      ctx.refresh = () => {};
      ctx.fetch = async () => {
        requests++;
        if (requests === 2) throw new Error("connection lost");
        await gate;
        return new Response('{"state":"coming"}', { status: 409, headers: { "A2P2-Run": inPage("run") } });
      };
      const row = ctx.filesOf(message);
      host.append(row);
      const first = ctx.download(message, file, () => {});
      const second = ctx.download(message, file, () => {});
      const other = ctx.filesOf(message);
      host.append(other);
      const busy = [row, other].every(view => {
        const [current, sibling] = view.querySelectorAll("button");
        return !current.disabled && current.getAttribute("aria-disabled") === "true" &&
          sibling.getAttribute("aria-disabled") === "false";
      });
      release();
      await Promise.all([first, second]);
      if (requests !== 1) throw new Error("duplicate file requests: " + requests);
      if (!busy) throw new Error("wrong attachment disabled during download");
      for (const view of [row, other]) {
        if (view.querySelector("button").getAttribute("aria-disabled") !== "false" || !view.textContent.includes("waiting for a copy"))
          throw new Error("attachment did not recover after pending response");
      }
      await ctx.download(message, file, () => {});
      if (requests !== 2 || row.querySelector("button").getAttribute("aria-disabled") !== "false" || !row.textContent.includes("connection lost"))
        throw new Error("attachment did not recover after a failed retry");
      await ctx.download(message, file, () => {});
      if (requests !== 3 || other.textContent.includes("connection lost")) throw new Error("retry after failure was ignored");
      const reason = "the local copy needs 7 bytes, and this room has 3 bytes free of 10 bytes";
      ctx.fetch = async () => new Response(JSON.stringify({ state: "too_large", reason }),
        { status: 409, headers: { "A2P2-Run": inPage("run") } });
      await ctx.download(message, file, () => {});
      for (const view of [row, other]) {
        if (!view.textContent.includes(reason) || !view.textContent.includes("Details"))
          throw new Error("missing file space and recovery instructions");
      }
      // A sign-out elsewhere in the tab can occur while a successful
      // response is still streaming. Do not hand off the file or redraw.
      let lateUpdates = 0;
      ctx.refresh = () => lateUpdates++;
      ctx.fetch = async () => {
        const r = new Response("data", { headers: { "Content-Type": "application/octet-stream", "A2P2-Run": inPage("run") } });
        r.blob = async () => { inPage("signedOut = 'signed out'"); return new Blob(["data"]); };
        return r;
      };
      await ctx.download(message, file, ctx.refresh);
      if (!inPage("signedOut") || lateUpdates || row.querySelector("button").getAttribute("aria-disabled") !== "false" ||
          inPage("fileNotes.has('message/one')")) throw new Error("late file response after sign-out");
    } finally {
      inPage("signedOut = " + JSON.stringify(priorSignOut) + "; fileNotes.delete('message/one')");
      release();
      host.remove();
      Object.assign(ctx, original);
    }
  }
  return async () => {
    checkFileActions();
    checkMessageActions();
    checkFileFocus();
    await checkConcurrentDownloads();
  };
};
