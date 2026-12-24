"use strict";
// Finding text in the conversation.

function matchRange(row, query) {
  if (!document.createTreeWalker) return null;
  for (const block of row.querySelectorAll(".from, .body:not(.md), .body.md :is(p, li, pre, td, th, .md-info, .md-h)")) {
    const text = block.textContent, folded = text.toLowerCase();
    let start = folded.indexOf(query);
    if (start < 0 || text !== block.innerText) continue;
    let end = start + query.length;

    if (folded.length !== text.length) {
      let offset = 0, lower = 0;
      const first = start;
      for (const char of text) {
        const next = lower + char.toLowerCase().length;
        if (lower <= first && first < next) start = offset;
        offset += char.length;
        if (next >= end) {
          end = offset;
          break;
        }
        lower = next;
      }
    }
    const walker = document.createTreeWalker(block, NodeFilter.SHOW_TEXT);
    const range = document.createRange();
    for (let node; (node = walker.nextNode()); ) {
      if (start >= 0 && start < node.length) range.setStart(node, start);
      if (end <= node.length) {
        range.setEnd(node, end);
        return range;
      }
      start -= node.length;
      end -= node.length;
    }
  }
  return null;
}

function revealMatch(row, range) {
  const rect = range?.getClientRects()[0];
  if (!rect) return row.scrollIntoView({block: "center"});
  const stream = $("stream");
  stream.scrollTop += rect.top + rect.height / 2 - stream.getBoundingClientRect().top - stream.clientHeight / 2;
  const box = range.startContainer.parentElement.closest(".md-pre, .md-table");
  if (!box) return;
  const bounds = box.getBoundingClientRect();
  if (rect.left < bounds.left || rect.right > bounds.right) {
    box.scrollLeft += rect.left - bounds.left - Math.max(0, (box.clientWidth - rect.width) / 2);
  }
}

let selectedMatch = null;
function findMessages(step = 0, reveal = false) {
  if ($("search").hidden) return;
  const query = $("query").value.trim().toLowerCase();
  const rows = Array.from($("msgs").querySelectorAll(".msg"));
  const hits = [];
  for (const row of rows) {
    row.classList.remove("hit");
    if (query && [".from", ".body"].some(s => {
      const part = row.querySelector(s);

      return (part.innerText ?? part.textContent).toLowerCase().includes(query);
    })) hits.push(row);
  }
  let i = hits.findIndex(row => row.dataset.key === selectedMatch);
  if (i < 0) i = hits.length - 1;
  const highlights = globalThis.CSS?.highlights;
  highlights?.delete("found");
  if (hits.length) {
    i = (i + step + hits.length) % hits.length;
    hits[i].classList.add("hit");
    const range = matchRange(hits[i], query);
    if (range && highlights && typeof Highlight === "function") highlights.set("found", new Highlight(range));
    if (reveal) {
      const toggle = hits[i].querySelector(".expand");
      if (toggle?.getAttribute("aria-expanded") === "false") toggle.click();
      revealMatch(hits[i], range);
    }
  }
  selectedMatch = hits.length ? hits[i].dataset.key : null;
  $("matches").textContent = !query ? "" : hits.length ? (i + 1) + " of " + hits.length : "No matches";
  $("find-all").hidden = !query;
  $("next").disabled = $("prev").disabled = hits.length < 2;
}
// searchAll lists the newest messages of every room that hold the text.
function searchAll() {
  const query = $("query").value.trim(), limit = 50;
  if (!query) return;
  loadDialog("Messages with \u201c" + escapeDisplay(query) + "\u201d", "/api/history?limit=" + limit + "&q=" + encodeURIComponent(query), ({ entries }) => {
    const rows = entries.reverse().map(m => {
      const at = Math.max(0, m.text.toLowerCase().indexOf(query.toLowerCase()) - 30);
      const line = (at ? "\u2026" : "") + m.text.slice(at, at + 160);
      return el("div", "frow", el("div", "sub", iso(escapeDisplay(m.from)), " in ", ...roomNode(m.room), " \u00b7 ", fmt(m.created)),
        el("div", "row", el("span", "ftext", escapeDisplay(line)), btn("Open thread", "link", () => showMessage(m))));
    });
    return [el("p", "sub", !rows.length ? "No message in any room holds this text." :
      rows.length < limit ? plural(rows.length, "message") + ", newest first." : "The " + limit + " newest."), ...rows];
  }, "Could not search");
}
function toggleSearch(open) {
  $("find").setAttribute("aria-expanded", String(open));
  if (!open) {
    $("query").value = "";
    findMessages();
  }
  $("search").hidden = !open;
  if (open) $("query").focus();
}
