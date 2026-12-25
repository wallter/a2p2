"use strict";
// Which computer this page is on: the line at the top, and going to another one.

// The computers opened in this browser. Any member of a shared room can offer
// itself, under any name, so one never opened here is marked.
const openedKey = "a2p2.computers", opened = new Set();
try { for (const id of JSON.parse(recall(openedKey)) || []) opened.add(id); } catch {}

// Short words beside a page that is filled; the whole sentence stands in the sessions view.
const TROUBLES = { not_reachable: "Not reachable.", not_allowed: onPhone("It no longer allows this computer."), too_old: "Its a2p2 is too old." };

// The line at the top. Who never opened another computer does not see it.
function renderWhere() {
  const t = farNow.trouble, line = $("where");
  line.hidden = !!signedOut || !far && !opened.size;
  document.body.dataset.may = far && !farNow.may.includes("write") ? "see" : "write";
  $("see-only").hidden = document.body.dataset.may !== "see";
  // A phone has the sessions view for this, once there is a page to show it.
  $("where-back").hidden = !far || door && !!S.st;
  $("where-retry").hidden = !t;
  const name = far ? farName() : S.st ? escapeDisplay(S.st.name || fp(S.st.node)) : "";
  const sig = JSON.stringify([name, t?.error.message, +t?.since, farNow.may]);
  if (sig === S.sigs.where) return;
  S.sigs.where = sig;
  $("where-name").replaceChildren(...(far ? [el("span", "roomy", "You are "), "on ", el("strong", "", iso(name)), farNow.name ? el("span", "id", fp(far)) : ""]
    : ["This computer", ...(name ? [": ", el("strong", "", iso(name))] : [])]));
  $("where-name").title = name;
  $("where-state").textContent = !far ? "" : !t ? (document.body.dataset.may === "see" ? "Read only" : "")
    : (S.st && TROUBLES[t.error.code] || onPhone(t.error.message).replace(/\.?$/, ".")) + " Since " + fmt(t.since) + ".";
  $("where-state").title = t ? onPhone(t.error.message) : "";
  updateCompose();
}

// chooseComputer loads the page of another computer; then says what to do there.
function chooseComputer(id, then) {
  if (sending.size || answering.size) {
    $(sessionsShown() ? "sessions-state" : "where-state").textContent = "A message is being sent. Wait a moment.";
    S.sigs.where = "";
    return;
  }
  try {
    sessionStorage.removeItem("a2p2.view" + (id ? "." + id : ""));
    if (then) sessionStorage.setItem("a2p2.then", JSON.stringify({ at: id, ...then }));
  } catch {}
  if (id) remember(openedKey, JSON.stringify([...opened.add(id)]));
  location.assign(location.pathname + (id ? "?computer=" + encodeURIComponent(id) : ""));
}

$("where-back").addEventListener("click", () => chooseComputer(""));
$("where-retry").addEventListener("click", () => {
  if (farNow.trouble) farNow.trouble.next = 0;
  $("where-state").textContent = "Asking again…";
  S.sigs.where = "";
  refresh(true);
});
if (far) document.body.dataset.far = "";
$("sign-out").hidden = !door;
$("sign-out").addEventListener("click", signOut);
if (door) {
  $("where-back").replaceChildren("Back to the start");
  $("where-back").removeAttribute("aria-label");
}
