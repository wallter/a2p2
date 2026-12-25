"use strict";
// Which computer this page is on: the line at the top and the list to choose from.

const RIGHTS = (may) => (may || []).includes("write") ? "You can read and write there." : "You can read there, not write.";
// The computers opened in this browser. Any member of a shared room can offer
// itself, under any name, so one never opened here is marked.
const openedKey = "a2p2.computers", opened = new Set();
try { for (const id of JSON.parse(recall(openedKey)) || []) opened.add(id); } catch {}

// Short words beside a page that is filled; the whole sentence stands in the list.
const TROUBLES = { not_reachable: "Not reachable.", not_allowed: "It no longer allows this computer.", too_old: "Its a2p2 is too old." };

// The line at the top. Who never opened another computer does not see it.
function renderWhere() {
  const t = farNow.trouble, line = $("where");
  line.hidden = !!signedOut || !far && !opened.size;
  document.body.dataset.may = far && !farNow.may.includes("write") ? "see" : "write";
  $("see-only").hidden = document.body.dataset.may !== "see";
  $("where-back").hidden = !far;
  $("where-retry").hidden = $("where-choose").hidden = !t; // the sidebar has the list too
  const name = far ? farName() : S.st ? escapeDisplay(S.st.name || fp(S.st.node)) : "";
  const sig = JSON.stringify([name, t?.error.message, +t?.since, farNow.may]);
  if (sig === S.sigs.where) return;
  S.sigs.where = sig;
  $("where-name").replaceChildren(...(far ? ["You are on ", el("strong", "", iso(name)), farNow.name ? " " + fp(far) : ""]
    : ["This computer", ...(name ? [": ", iso(name)] : [])]));
  $("where-state").textContent = !far ? "" : !t ? (document.body.dataset.may === "see" ? RIGHTS(farNow.may) : "")
    : (S.st && TROUBLES[t.error.code] || t.error.message.replace(/\.?$/, ".")) + " Since " + fmt(t.since) + ".";
  $("where-state").title = t ? t.error.message : "";
  updateCompose();
}

async function chooseComputer(id) {
  if (sending.size || answering.size) {
    $("computers-state").textContent = "A message is being sent. Wait a moment.";
    return;
  }
  if (id) remember(openedKey, JSON.stringify([...opened.add(id)]));
  location.assign(location.pathname + (id ? "?computer=" + encodeURIComponent(id) : ""));
}

// The daemon asks the other computers only while this list is open.
let computersNo = 0;
async function loadComputers(again) {
  const no = ++computersNo, state = $("computers-state");
  const current = () => $("computers").open && no === computersNo;
  $("computers-again").disabled = true;
  if (again || !$("computer-list").firstChild) state.textContent = "Asking your computers…";
  try {
    for (;;) {
      const { computers } = await localApi("/api/remote" + (again ? "?again=1" : ""));
      if (!current()) return;
      renderComputers(computers);
      again = false;
      if (!computers.some((c) => c.state === "asking")) break;
      await new Promise((done) => setTimeout(done, 1000));
      if (!current()) return;
    }
    state.textContent = "";
  } catch (e) {
    if (current()) state.textContent = "Could not ask: " + e.message;
  } finally {
    if (no === computersNo) $("computers-again").disabled = false;
  }
}

function renderComputers(computers) {
  const ready = computers.filter((c) => c.state === "ready"), others = computers.filter((c) => c.state !== "ready");
  const focused = document.activeElement?.dataset.computer;
  $("computer-list").replaceChildren(...[null, ...ready].map((c) => computerRow(c)));
  $("other-computers").hidden = !others.length;
  $("other-title").textContent = "Cannot be opened (" + others.length + ")";
  $("other-computers").open ||= !ready.length;
  $("other-list").replaceChildren(...others.map((c) => computerRow(c)));
  for (const b of $("computer-list").querySelectorAll("button")) if (b.dataset.computer === focused) b.focus();
}
function computerRow(c) {
  const id = c ? c.id : "", name = c && (escapeDisplay(c.name || "") || fp(c.id));
  const since = c?.since && c.state === "not_reachable" ? " Since " + fmt(c.since) + "." : "";
  const isNew = c?.state === "ready" && !opened.has(id) && id !== far;
  const row = el("li", "", el("div", "", el("strong", "", c ? iso(name) : "This computer"), c?.name ? el("span", "sub", " " + fp(c.id)) : null,
    isNew ? el("span", "mark", "new here") : null,
    c ? el("div", "sub", c.state === "ready" ? RIGHTS(c.may) : c.state === "asking" ? "No answer yet." : c.why.replace(/\.?$/, ".") + since) : null,
    isNew ? el("div", "sub path", "Is it yours? Its id: " + c.id) : null));
  if (id === far) row.append(el("span", "mark", "You are here"));
  else if (!c || c.state === "ready") {
    const open = btn("Open", "", () => chooseComputer(id));
    open.setAttribute("aria-label", "Open " + (name || "this computer"));
    open.dataset.computer = id;
    row.append(open);
  }
  return row;
}

function openComputers() {
  showNav(false);
  $("computers").showModal();
  loadComputers(false);
}
$("computers-again").addEventListener("click", () => loadComputers(true));
$("close-computers").addEventListener("click", () => $("computers").close());
for (const id of ["choose-computer", "where-choose"]) $(id).addEventListener("click", openComputers);
$("where-back").addEventListener("click", () => {
  if (sending.size || answering.size) openComputers();
  chooseComputer("");
});
$("where-retry").addEventListener("click", () => {
  if (farNow.trouble) farNow.trouble.next = 0;
  $("where-state").textContent = "Asking again…";
  S.sigs.where = "";
  refresh(true);
});
if (far) document.body.dataset.far = "";
