"use strict";
// The files of a message, and saving one of them.

const FILE_STATES = {
  here: there("on this machine"), not_fetched: "not fetched yet", partial: "partially received",
  coming: "waiting for a copy", unavailable: "no copy available",
};
const FETCH_STATES = {
  partial: "only part of the file is here. Try again later.", coming: "waiting for a copy. Try again later.",
  fetching: "download in progress. Try again later.", unavailable: "no copy available. Check with the sender.",
  gone: "file no longer listed. Check the latest message.",
  changed: "this machine's copy changed.",
};

const fileNotes = new Map();
const pendingFiles = new Set();
function syncFileRow(row) {
  const key = row.dataset.file;
  const busy = pendingFiles.has(key);
  const action = row.querySelector("button");

  if (action) action.setAttribute("aria-disabled", String(busy));
  row.querySelector(".file-note").textContent = busy ? "Getting the file…" : fileNotes.get(key) || "";
}

function syncFileViews(key) {
  for (const row of document.body.querySelectorAll("li.file-row")) {
    if (row.dataset.file === key) syncFileRow(row);
  }
}

function focusedFile(box) {
  const active = document.activeElement;
  return active && box.contains(active) && active.parentNode?.dataset?.file;
}
function restoreFileFocus(box, key) {
  if (!key || box.contains(document.activeElement)) return;
  for (const row of box.querySelectorAll("li.file-row")) {
    if (row.dataset.file === key) {
      row.querySelector("button")?.focus({ preventScroll: true });
      return;
    }
  }
}
function filesOf(m, redraw) {
  if (!(m.files || []).length && !m.files_pending && !m.files_note) return null;
  const box = el("ul", "files");
  box.setAttribute("aria-label", "Files");
  for (const f of m.files || []) {
    const key = m.id + "/" + f.sha384;
    const name = escapeDisplay(f.name);
    const li = el("li", "file-row", el("span", "fname", name), " ",
      el("span", "sub", sizeText(f.size) + ", " + (FILE_STATES[f.state] || escapeDisplay(f.state))));
    function addAction(label, title) {
      const action = btn(label, "link", () => download(m, f, redraw), title);
      action.setAttribute("aria-label", label + " " + name);
      li.append(" ", action);
    }
    if (far) { /* its files are saved there */ }
    else if (f.state === "here") addAction("Download", "Save to this computer");
    else if (f.state === "partial" || f.state === "coming") addAction("Retry", "Check again and save if available");
    else if (f.state === "not_fetched" || f.state === "unavailable") addAction("Fetch", "Ask the room's members for this file");
    li.dataset.file = key;
    const note = el("div", "sub file-note");
    note.setAttribute("role", "status");
    li.append(note);
    syncFileRow(li);
    box.append(li);
  }
  if (far) box.append(el("li", "", farHint("Open and save files")));
  if (m.files_pending) box.append(el("li", "sub", "The list of files is on its way."));
  if (m.files_note) box.append(el("li", "sub", "Files: " + escapeDisplay(m.files_note)));
  return box;
}

const FILE_WAIT = 330000; // the daemon stops sending after 5 minutes
async function download(m, f, redraw) {
  const key = m.id + "/" + f.sha384;
  if (pendingFiles.has(key)) return;
  pendingFiles.add(key);
  fileNotes.delete(key);
  try {
    syncFileViews(key);
    const q = "room=" + encodeURIComponent(m.room) + "&msg=" + encodeURIComponent(m.id) + "&sha=" + encodeURIComponent(f.sha384);
    await checkRun(true);
    await within(FILE_WAIT, null, async (signal) => {
      const r = await fetch("/api/file?" + q, { headers: { Authorization: "Bearer " + token }, signal });
      if (r.status === 401) { showAuthFail(SIGNED_OUT); return; }
      if (!fromRun(r)) throw new Error(signedOut || "request failed (" + r.status + ")");
      const ct = r.headers.get("Content-Type") || "";
      if (!r.ok || !ct.startsWith("application/octet-stream")) {
        let j = null;
        try { j = await r.json(); } catch (e) {  }
        const state = j && j.state;
        if (state === "too_large") {
          const why = j.reason || "not enough file space here";
          fileNotes.set(key, "Not saved: " + why + ". Check the room and machine limits in Details.");
          return;
        }
        fileNotes.set(key, state ? "Not saved: " + (FETCH_STATES[state] || state) + (j.reason ? " (" + j.reason + ")" : "")
          : "Not saved: " + ((j && j.error) || "request failed (" + r.status + ")"));
      } else {
        const blob = await r.blob();
        if (signedOut) return;
        const url = URL.createObjectURL(blob);
        const a = el("a");
        a.href = url;
        a.download = escapeDisplay(f.name).replace(/["'\/\\:*?<>|]/g, "_").replace(/^[. ]+|[. ]+$/g, "") || "file";
        a.hidden = true;
        document.body.append(a);
        a.click();
        a.remove();
        setTimeout(() => URL.revokeObjectURL(url), 60000);
        fileNotes.set(key, "Download sent to the browser.");
      }
    });
  } catch (e) { fileNotes.set(key, "Not saved: " + e.message); }
  finally {
    pendingFiles.delete(key);
    syncFileViews(key);
  }
  if (signedOut) return;
  if (redraw) redraw();
  refresh(true);
}
