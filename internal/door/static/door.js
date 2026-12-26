"use strict";
// The sign-in of a phone: shows the code that a person types at the computer, and
// opens the page once they said yes. The secret is in a cookie that no script reads.

const $ = (id) => document.getElementById(id);
const dark = matchMedia("(prefers-color-scheme: dark)");
const theme = () => { document.body.dataset.theme = dark.matches ? "dark" : "light"; };
theme();
dark.addEventListener("change", theme);

const POLL = 2000;
let timer = 0;

function say(text, again, label) {
  if ($("state").textContent !== text) $("state").textContent = text;
  $("again").hidden = !again;
  $("again").textContent = label || "Show a code";
  $("ask").hidden = true;
}

async function ask(fresh) {
  clearTimeout(timer);
  let j;
  try {
    j = await within(15000, null, async (signal) => {
      const r = await fetch("/api/door", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ new: fresh }), signal });
      return r.ok ? r.json() : null;
    });
    if (!j) return say("The computer refused this. At the computer, a2p2 remote door says why.", true);
  } catch (e) {
    say("The computer does not answer. Trying again…");
    timer = setTimeout(() => ask(fresh), POLL);
    return;
  }
  switch (j.state) {
    case "in":
      // The page takes this mark away. If it is still here, the browser did not send
      // its cookie when the page opened by itself: a tap, and not round and round.
      if (!fresh || !sessionStorage.getItem("a2p2.opening")) {
        sessionStorage.setItem("a2p2.opening", "1");
        say("Signed in.");
        location.replace("/");
      } else say("This device is signed in.", true, "Open the page");
      return;
    case "waiting":
      say("Waiting for a yes at the computer. This page then goes on by itself.");
      $("ask").hidden = false;
      if ($("code").textContent !== j.code) $("code").textContent = j.code;
      $("left").textContent = j.seconds < 90 ? "It counts for one more minute." : "It counts for " + Math.round(j.seconds / 60) + " more minutes.";
      timer = setTimeout(() => ask(false), POLL);
      return;
    case "full":
      return say("Too many devices wait for a yes at the moment. Try again in a few minutes.", true);
  }
  say("The code is over.", true);
}

$("again").addEventListener("click", () => ask($("again").textContent !== "Open the page"));
// A page that comes back into view asks at once.
document.addEventListener("visibilitychange", () => { if (!document.hidden && !$("ask").hidden) ask(false); });
if (location.search === "?out") {
  history.replaceState(null, "", "/");
  say("This device is signed out.", true);
} else ask(true);
