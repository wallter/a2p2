"use strict";
// The Updates panel: what needs the person, replies to them and what was done
// while they were away. It opens when something arrives and closes when nothing is
// left, unless the person chose; on a narrow screen the person opens it.

const updatesKey = "a2p2.updatesCollapsed", narrow = matchMedia("(max-width: 48rem)");
let updatesChoice = recall(updatesKey);

function syncUpdates(focusWasInside = false) {
  const aside = $("aside"), toggle = $("toggle-updates"), sc = $("stream");
  const wasHidden = aside.hidden;
  const wasAtBottom = sc.scrollHeight - sc.scrollTop - sc.clientHeight < 40;
  const empty = $("needs").hidden && $("foryou").hidden && $("permissions").hidden;
  const collapsed = updatesChoice === "true" || (updatesChoice !== "false" && (empty || narrow.matches));
  $("updates-empty").hidden = !empty;
  const returnFocus = collapsed && (focusWasInside || aside.contains(document.activeElement));
  aside.hidden = collapsed;
  toggle.setAttribute("aria-expanded", String(!collapsed));
  const n = waitingForPerson(S) + S.prompts.length + S.alerts.length, label = "Updates" + (n ? " (" + n + ")" : "");
  if (toggle.textContent !== label) toggle.textContent = label;
  if (returnFocus) toggle.focus();
  if (wasAtBottom && wasHidden && !collapsed && !selectedMatch && !$("msgs").contains(document.activeElement)) {
    sc.scrollTop = sc.scrollHeight;
  }
  if (wasHidden !== collapsed) trackScroll();
}
function collapseUpdates(collapsed) {
  updatesChoice = String(collapsed);
  syncUpdates();
  remember(updatesKey, updatesChoice);
}
// showNeed goes to the card of a question, or to the first thing that waits.
function showNeed(key) {
  if ($("aside").hidden) collapseUpdates(false);
  const cards = [...$("prompts").children, ...$("questions").children, ...$("requests").children];
  (cards.find(c => key && c.dataset.key === key) || cards[0] || $("updates-title")).focus();
}

$("skip-needs").addEventListener("click", () => showNeed());
$("toggle-updates").addEventListener("click", () => collapseUpdates(!$("aside").hidden));
$("close-updates").addEventListener("click", () => {
  collapseUpdates(true);
  $("toggle-updates").focus();
});
