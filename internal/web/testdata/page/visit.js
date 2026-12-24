"use strict";
// A visit of one room: open it, choose an author as the recipient, change rooms,
// reload with that author gone from the history, and send.

module.exports = ({ document, $, inPage, idle, calls, posts, net, spec, errors, roomId }) => {
  async function visit(out) {
    out.roomIds = $("rooms").children.map((li) => li.firstChild.dataset.room);
    out.rooms = $("rooms").children.map((li) => li.textContent);
    out.node = $("node").textContent;

    // The scenario: open the room, address its author, lose the author from the history, send.
    const button = $("rooms").children.map((li) => li.firstChild).find((b) => b.dataset.room === roomId);
    if (!button) throw new Error("no sidebar button for room " + roomId);
    button.dispatch("click");
    await idle("opening the room");
    out.roomhead = $("roomhead").textContent;
    out.permissions = $("permissions").hidden ? "" : $("permission-list").textContent;
    out.stream = $("msgs").textContent;
    // Each message and notice drawn: its author, marks and body, each read from its own element.
    out.drawn = $("msgs").children.map((d) => ({ cls: d.className, from: (d.querySelector("span.from") || { textContent: "" }).textContent,
      marks: d.querySelectorAll("span.mark").map((x) => x.textContent), body: d.querySelectorAll("div.body").map((b) => b.textContent) }));
    const sel = $("to");
    out.toOptions = sel.options.map((o) => o.value);
    const author = out.toOptions.find((v) => v !== "");
    // What the line below the message box and the Send button say, for the
    // tests of who is told (page_script_test.go).
    const toState = () => {
      const action = $("compose").querySelector("button[type=submit]");
      return { note: $("to-note").textContent, button: action.textContent, label: action.getAttribute("aria-label") };
    };
    if (spec && spec.history) {
      const steps = [];
      const snap = (tag) => {
        const first = inPage("all().find(m => m.id)");
        return { tag, oldest: first ? first.text : "", count: inPage("all().length"), olderHidden: $("older").hidden };
      };
      steps.push(snap("init"));
      for (let k = 1; k <= (spec.clicks || 10); k++) {
        if ($("older").hidden) break;
        $("older").dispatch("click");
        await idle("older click " + k);
        steps.push(snap("click-" + k));
        inPage("refresh()");
        await idle("poll after click " + k);
        steps.push(snap("poll-" + k));
      }
      inPage("refresh()");
      await idle("final poll");
      steps.push(snap("final-poll"));
      out.historySteps = steps;
    } else if (author) {
      // Nobody chosen: everyone in the room is told.
      out.scenario.everyoneNote = toState();
      // While a reply is written: the page sends the reply without
      // addressees, and the daemon tells the author of the message it
      // answers (machine.Send, D10).
      if (inPage("all().some((m) => m.id)")) {
        inPage("setReply(all().find((m) => m.id))");
        out.scenario.replyNote = Object.assign({ to: sel.value }, toState());
        $("replying").querySelectorAll("button").find((b) => b.textContent === "Cancel reply").dispatch("click");
        await idle("cancelling the reply");
      }
      sel.value = author;
      sel.dispatch("change");
      out.scenario.agentNote = toState();
      // Changing the desktop reading layout must not redraw a message.
      const firstMessage = $("msgs").firstChild;
      $("focus-mode").dispatch("click");
      if ($("app").dataset.focus !== "true" || $("focus-mode").getAttribute("aria-pressed") !== "true") errors.push("focus mode not enabled");
      $("focus-mode").dispatch("click");
      if ($("app").dataset.focus !== "false" || $("msgs").firstChild !== firstMessage) errors.push("focus mode did not preserve messages");
      // Choosing an agent and then changing the room: the choice does not
      // carry over, and the line names the new room. A room with the same
      // label is preferred, so a test with two alike rooms switches to the
      // other one. Only with
      // SWITCH_ROOM: it asks the daemon, and a test of a listener that
      // changes under the page needs the send below to ask first.
      const roomIds = $("rooms").children.map((li) => li.firstChild.dataset.room);
      const labelOf = (id) => inPage("roomParts(" + JSON.stringify(id) + ")[0]");
      const other = roomIds.find((r) => r !== roomId && labelOf(r) === labelOf(roomId)) || roomIds.find((r) => r !== roomId);
      const clickRoom = (id) => $("rooms").children.map((li) => li.firstChild).find((b) => b.dataset.room === id).dispatch("click");
      if (process.env.SWITCH_ROOM) {
        // Closing the conversation during the last session check must
        // prevent the automatic receipt, even if the check succeeds.
        const seenBefore = calls.filter(c => c.path === "/api/seen").length;
        const checking = inPage("confirmSeen([all()[0]], streamViewport)");
        $("open-nav").dispatch("click");
        await checking;
        if (calls.filter(c => c.path === "/api/seen").length !== seenBefore) errors.push("confirmed behind navigation");
        $("close-nav").dispatch("click");
        const background = inPage("confirmSeen([all()[0]], streamViewport)");
        document.hidden = true;
        await background;
        if (calls.filter(c => c.path === "/api/seen").length !== seenBefore) errors.push("confirmed in hidden tab");
        document.hidden = false;
        $("info").showModal();
        if (inPage("streamViewport()")) errors.push("stream visible behind Details");
        $("info").close();
        if (!inPage("streamViewport()")) errors.push("stream hidden after closing Details");
        const glyphs = inPage(`["codex", "claude", "agy", "sol", "terra", "luna"].map(
          label => avatar(label + "-work@1234", "local").firstChild.firstChild.getAttribute("d"))`);
        if (new Set(glyphs).size !== 6 || glyphs.some(d => !d)) errors.push("missing agent emblem");
        if (glyphs[0] !== inPage('avatar("codex-2@abcd", "local").firstChild.firstChild.getAttribute("d")')) errors.push("agent family changed");
        if (glyphs.includes(inPage('avatar("codex-2@abcd", "remote").firstChild.firstChild.getAttribute("d")'))) errors.push("remote received local emblem");
        const checkRoomIcon = id => {
          const expected = inPage(id === inPage("S.st.local") ? "paths.machine" : "paths.hash");
          const choice = $("rooms").children.map(li => li.firstChild).find(b => b.dataset.room === id);
          for (const host of [choice, $("room-icon")]) {
            if (host.querySelector("path").getAttribute("d") !== expected) errors.push("wrong room icon for " + id);
          }
        };
        checkRoomIcon(roomId);
        clickRoom(inPage("S.st.local"));
        await idle("the local room");
        checkRoomIcon(inPage("S.st.local"));
        if (!sel.options.some(o => o.value === inPage('"alice@" + S.st.node'))) errors.push("local agent absent before writing");
        inPage("S.st.id_shared = true; renderHead()");
        if (!sel.options.some(o => o.textContent === inPage('"alice@" + S.st.node'))) errors.push("ambiguous local recipient");
        inPage("S.st.id_shared = false; renderHead()");
        const consoleError = await inPage(`(() => {
          const alice = S.st.agents.find(a => a.label === "alice");
          if (!alice) return "missing alice";
          const orig = alice.listening, active = alice.last_active;
          try {
            const marks = () => [$("agents"), $("agent-list")].map(list => list.querySelector(".listening"));
            alice.listening = true;
            S.sigs.agents = "";
            renderDirectory();
            if (marks().some(mark => mark?.textContent !== "Listening")) return "missing inbox wait";
            alice.last_active = new Date(Date.now() - 7200000).toISOString();
            S.st.listeners = { [alice.id]: { state: "open", kind: "watch", since: new Date().toISOString() } };
            renderDirectory();
            const [short, long] = marks().map(mark => mark?.textContent);
            if (short !== "Watcher" || !/^Watcher since [0-9]{2}:[0-9]{2}$/.test(long)) return "a watcher is shown as " + short + ", " + long;
            if (!$("agents").textContent.includes("Watcher2h ago")) return "a watcher hides when the agent was active";
            alice.last_active = "0001-01-01T00:00:00Z";
            renderDirectory();
            if (!$("agents").textContent.includes("Watchernot active yet")) return "a watcher's registration is shown as activity";
            S.st.listeners[alice.id].state = "ended";
            renderDirectory();
            if (marks().some(mark => mark?.textContent !== "Listening")) return "an ended watcher is still shown";
            alice.listening = false;
            S.sigs.agents = "";
            renderDirectory();
            if (marks().some(Boolean)) return "closed inbox wait still shown";
          } finally {
            alice.listening = orig;
            alice.last_active = active;
            delete S.st.listeners;
            S.sigs.agents = "";
            renderDirectory();
          }
        })()`);
        if (consoleError) errors.push(consoleError);
        clickRoom(roomId);
        await idle("returning to the shared room");
        checkRoomIcon(roomId);
        sel.value = author;
        sel.dispatch("change");
        const original = $("msgs").firstChild;
        inPage("renderStream(true)");
        if (original !== $("msgs").firstChild) errors.push("unchanged message was rebuilt");
        $("find").dispatch("click");
        $("query").value = "HELLO FROM ALICE";
        $("query").dispatch("input");
        out.scenario.searchResult = $("matches").textContent;
        $("text").value = "for alice only";
        clickRoom(other);
        await idle("changing the room");
        out.scenario.otherDraft = $("text").value;
        out.scenario.searchClosed = $("search").hidden && !$("query").value;
        out.scenario.roomChange = Object.assign({ room: other }, toState(), { to: sel.value });
        clickRoom(roomId);
        await idle("the room again");
        out.scenario.restored = {draft: $("text").value, to: sel.value};
        $("text").value = "";
        sel.value = "";
        sel.dispatch("change");
        // A follow-up keeps its parent until it too is sent.
        if (inPage("all().some((m) => m.id)")) {
          // Hold a send through a room switch. A refusal belongs to the
          // original room. A successful send must leave an edited draft intact.
          const issue = await inPage(`(async () => {
            const original = S.room, parent = all().find(m => m.id);
            const originalApi = api, originalRefresh = refresh;
            try {
              refresh = async () => {};
              for (const mode of ["clear", "edit", "unchanged", "different", "success"]) {
                const fail = mode !== "success" && mode !== "different";
                let finish;
                api = () => new Promise((resolve, reject) => {
                  finish = () => fail ? reject(new Error("parent changed")) : resolve();
                });
                S.shown = original;
                setReply(parent);
                $("text").value = mode === "different" ? "unrelated" : "reply";
                const pending = submit();
                const next = mode === "clear" ? "" : mode === "unchanged" ? "reply" : "follow-up";
                $("text").value = next;
                switchTo(${JSON.stringify(other)});
                finish();
                await pending;
                if ($("err").textContent || $("failed-send").textContent) return "send error leaked across rooms";
                switchTo(original);
                switchTo(${JSON.stringify(other)});
                switchTo(original);
                if (mode !== "success" && !$("failed-send").textContent.includes("parent changed")) return "lost refusal";
                if (fail && $("failed-send").querySelector("textarea").value !== "reply") return "lost original text";
                if (fail && !$("failed-send").textContent.includes(fp(parent.id))) return "lost reply target";
                if (mode === "success" && $("failed-send").textContent) return "retry left stale failure";
                if ($("text").value !== next || (next && (S.reply?.id !== parent.id ||
                    S.reply.version !== parent.version))) return "changed parked reply";
              }
            } finally {
              api = originalApi;
              refresh = originalRefresh;
              $("text").value = "";
              switchTo(original);
              await refresh(true);
            }
          })()`);
          if (issue) errors.push(issue);
          inPage("setReply(all().find((m) => m.id)); globalThis.realRefresh = refresh; refresh = () => new Promise(() => {})");
          $("text").value = "the answer";
          $("compose").dispatch("submit");
          $("text").value = "next message";
          await idle("the reply whose refresh stalls");
          out.scenario.nextText = $("text").value;
          if (!inPage("S.reply")) errors.push("follow-up lost its reply target");
          $("compose").dispatch("submit");
          await idle("the unchanged follow-up");
          if ($("text").value || inPage("S.reply")) errors.push("sent follow-up still in composer");
          out.scenario.afterReplyNote = Object.assign({ to: sel.options[0].textContent }, toState());
          inPage("refresh = globalThis.realRefresh");
          posts.length = 0;
        }
        // The recipient is chosen again in the room the scenario runs in.
        sel.value = author;
        sel.dispatch("change");
      }
      net.dropHistory = true;
      inPage("refresh(true)");
      await idle("the reload without the author");
      out.scenario.toAfterReload = sel.value;
      $("text").value = "a private note";
      $("compose").dispatch("submit");
      await idle("the send");
      out.scenario.author = author;
      out.scenario.posts = posts.slice();
      out.scenario.sendErr = $("failed-send").textContent || $("err").textContent;
      // A recipient lost some other way: the page must refuse, not send room-wide.
      posts.length = 0;
      sel.value = "";
      $("text").value = "second note";
      $("compose").dispatch("submit");
      await idle("the refused send");
      out.scenario.refusedPosts = posts.slice();
      out.scenario.refusedErr = $("err").textContent;
      // Two submits before the first ends send once; text typed while the
      // send is pending is kept; the box is cleared when nothing was typed.
      sel.value = "";
      sel.dispatch("change"); // the person chose the whole room again
      out.scenario.everyoneAgainNote = toState();
      posts.length = 0;
      $("text").value = "only once";
      $("compose").dispatch("submit");
      $("compose").dispatch("submit");
      await idle("the double send");
      out.scenario.doublePosts = posts.slice();
      out.scenario.doubleLeft = $("text").value;
      posts.length = 0;
      $("text").value = "first";
      $("compose").dispatch("submit");
      $("text").value = "typed while pending";
      await idle("the send with a draft typed meanwhile");
      out.scenario.draftPosts = posts.slice();
      out.scenario.draftLeft = $("text").value;
    }
  }
  return visit;
};
