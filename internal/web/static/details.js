"use strict";
// The Details dialog: members of the room, its files setting and the machines.

const NETWORK_WORDS = {
  off: "off (this machine only)",
  outbound: "outbound only (this machine can reach others, others cannot reach it)",
  on: "on (accepts incoming connections)",
};

function fileSpaceLine({ held, budget }, where) {
  const low = budget > 0 && held >= budget - Math.floor(budget / 10);
  const line = "Files: " + sizeText(held) + " of " + sizeText(budget) + " held " + where;
  if (!low) return el("div", "sub", line);
  return el("div", "file-caution", "Low file space " + where + ". " +
    sizeText(Math.max(0, budget - held)) + " free of " + sizeText(budget) + ".");
}

function renderDetails() {
  const box = $("members");

  const {name, node, listen: addresses, network, reach, files, peers} = S.st;
  const detailsSig = JSON.stringify([room(), name, node, addresses, network, reach, files, peers,
    rooms().map(r => [r.id, r.label]), Math.floor(Date.now() / 60000)]);
  if (S.sigs.details === detailsSig) return;
  S.sigs.details = detailsSig;
  const limits = box.querySelector("details");
  const r = room();
  const keepOpen = limits && limits.open && box.dataset.room === S.room;
  const refocus = limits && limits.contains(document.activeElement);
  box.dataset.room = S.room;
  box.replaceChildren();
  if (r) {
    box.append(el("h2", "", "Members of ", ...roomNode(r.id)));
    for (const m of r.members || []) {
      const adm = m.admin || (r.admins || []).includes(m.node);

      const shared = (r.members || []).length > 1;
      box.append(el("div", "mem", m.name ? escapeDisplay(m.name) : fp(m.node), m.name ? " " : null, m.name ? el("span", "muted", fp(m.node)) : null,
        " ", adm && shared ? el("span", "mark adm", "admin") : null));
    }
    for (const p of r.pending || []) box.append(el("div", "sub", escapedText("pending " + p.kind + " " + p.state + (p.reason ? ": " + p.reason : ""))));
    if (r.limits && r.limits.length && r.id !== S.st.local) {
      const details = el("details", "", el("summary", "", "Room limits"), ...r.limits.map((l) => el("p", "sub", escapedText(l))));
      details.open = !!keepOpen;
      box.append(details);
      if (refocus) details.firstChild.focus({ preventScroll: true });
    }
  }
  const machines = $("machines-panel");
  machines.replaceChildren();
  if (far) {
    machines.append(el("h2", "", iso(farName())), el("div", "muted", fp(far)), farHint("Change its network, members and permissions"));
    return;
  }
  const listen = S.st.listen || [];
  const net = S.st.network || { state: listen.length ? "on" : "off" };
  machines.append(el("h2", "", "This machine"),
    el("div", "", el("strong", "", S.st.name), " ", el("span", "muted", fp(S.st.node))),
    el("div", "", el("span", "dot " + (net.state === "off" ? "" : "ok")), "Network: " + (NETWORK_WORDS[net.state] || net.state)));
  if (net.state !== "off" && S.st.reach) {
    const rc = S.st.reach;
    machines.append(el("div", "sub", "Reachable by peers: " + rc.state + (rc.checked ? ", checked " + ago(rc.checked) : "") +
      (rc.why ? " (" + rc.why + ")" : "")));
  }
  if (S.st.files) machines.append(fileSpaceLine(S.st.files, "on this machine"));
  for (const a of listen) {
    const loopback = /^(127\.|\[::1\]:|localhost:)/i.test(a);
    machines.append(el("div", "sub", a + (loopback ? " (this machine only)" : "")));
  }
  machines.append(el("h2", "", "Other machines"));
  for (const p of S.st.peers || []) {
    machines.append(el("div", "", p.name ? escapeDisplay(p.name) : fp(p.node), p.name ? " " : null, p.name ? el("span", "muted", fp(p.node)) : null),
      el("div", "sub", p.last_heard ? "heard " + ago(p.last_heard) : "not heard from yet"));
  }
  machines.append(el("h2", "", "Add a computer"), el("ol", "steps",
    el("li", "", "Here: ", el("code", "", "a2p2 invite ROOM")),
    el("li", "", "On the other computer: ", el("code", "", "a2p2 join"), " with the invitation it printed"),
    el("li", "", "Here: ", el("code", "", "a2p2 confirm"), ", or approve the request on this page")));
}

const FILE_MODES = {
  off: "off: does not fetch a file it lacks for a member who asks",
  carry: "carry: fetches a file a member asks it for from the author and holds it while the text lives (the default)",
  keep: "keep: fetches every file of the room",
};
let filesNote = "";
function renderRoomFiles() {
  const box = $("roomfiles"), r = room(), f = r && r.files;
  if (box.contains(document.activeElement) && box.dataset.room === S.room) return;
  const sig = JSON.stringify([S.room, f, filesNote]);
  if (sig === S.sigs.files) return;
  S.sigs.files = sig;
  box.dataset.room = S.room;
  box.replaceChildren();
  if (!f) return;
  box.append(el("h2", "", "Files in ", ...roomNode(r.id)),
    el("div", "", "Set to " + (FILE_MODES[f.mode] || f.mode)),
    fileSpaceLine(f, "in this room"));
  if (far) return box.append(farHint("Change this"));
  const sel = el("select");
  sel.id = "files-mode";
  for (const m of ["off", "carry", "keep"]) { const o = el("option", "", m); o.value = m; sel.append(o); }
  sel.value = f.mode;
  const label = el("label", "", "Change setting");
  label.htmlFor = "files-mode";
  const rid = r.id;
  box.append(el("div", "row", label, sel, btn("Set files setting", "", () => setRoomFiles(rid, sel.value))));
  const ask = el("input");
  ask.type = "checkbox"; ask.id = "files-ask"; ask.checked = !!f.ask;
  ask.addEventListener("change", () => setRoomFiles(rid, "", ask.checked));
  const askLabel = el("label", "", "Ask me before agents on this computer send files here");
  askLabel.htmlFor = "files-ask";
  box.append(el("div", "row", ask, askLabel),
    el("div", "sub file-caution", "A file that looks like a secret, such as a key, always asks first."));
  if (filesNote) box.append(el("div", "sub", filesNote));
}
async function setRoomFiles(rid, mode, ask) {
  const generation = S.gen;
  let note;
  try {
    const v = await api("/api/room-files", ask === undefined ? { room: rid, mode } : { room: rid, ask });
    note = ask === undefined ? "Files setting is now " + v.mode + "."
      : v.ask ? "Agents on this computer now ask you before they send files here." : "Agents on this computer now send files here without asking.";
  } catch (e) { note = "Could not change the files setting: " + e.message; }
  if (generation !== S.gen) return;
  filesNote = note;
  S.sigs.files = "";
  if ($("roomfiles").contains(document.activeElement)) document.activeElement.blur();
  await refresh(true);
}

function openDetails(panel, label = "") {
  if (panel === "agents-tab" && (!label || Array.from($("agent-list").children).some(
    row => row.dataset.label === label.toLowerCase() && !row.activeAgent))) {
    $("active-only").checked = false;
  }
  $("agent-filter").value = label;
  filterAgents();
  selectPanel(panel);
  $("info").showModal();
}
function selectPanel(id) {
  for (const tab of $("panels").children) {
    const active = tab.id === id;
    tab.setAttribute("aria-pressed", String(active));
    $(tab.getAttribute("aria-controls")).hidden = !active;
  }
  $("node").scrollTop = 0;
}
