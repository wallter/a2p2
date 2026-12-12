"use strict";
// A display aid for message text, which comes from other machines and is
// untrusted. renderMarkdown(text) takes text that escapeText has already
// written (hidden and bidirectional characters are visible escapes) and
// returns DOM nodes built with el() and textContent only: never markup,
// never a clickable link, never an image. HTML in a message is shown as the
// characters it is. Anything not understood, malformed or unclosed shows as
// typed. The text a person reads stays recoverable: the page offers "Show as
// written", the escaped text unchanged, and reply and copy use the raw text.
//
// Subset: paragraphs (line breaks kept), # to ###### headings, - * and 1.
// lists with one level of nesting, > quotes, fenced and inline code, **bold**,
// *italic*, ---, simple pipe tables, and [label](url) written as the label
// and the whole url in brackets.
//
// Bounds: every scan spends from one budget of stepsPerChar per character of
// the text (plus a floor); when it is spent the rest shows as typed. Quotes
// nest to maxQuoteDepth and inline marks to maxInlineDepth, so recursion has
// a limit and the work is linear in the length of the text.
const MD = {
  stepsPerChar: 8,
  stepsFloor: 2000,
  maxQuoteDepth: 4,
  maxInlineDepth: 2,
  // aria-level of "#" is headingBase + 1: below the page's h1 to h3.
  headingBase: 3,
  maxAriaLevel: 6,
};
const MD_HEADING = /^(#{1,6}) +(\S.*)$/;
// A number is an item's only as the browser writes it: no leading zero, and small.
const MD_ITEM = /^( *)([-*]|(?:0|[1-9]\d{0,8})\.) +(\S.*)$/;
// An opening fence is three or more backticks and an info string with none;
// it is closed by a line of at least as many and nothing else but blanks.
const MD_FENCE = /^(`{3,})([^`]*)$/;
const MD_RULE = /^-{3,}$/;
const MD_DASHES = /^:?-+:?$/;

// mdFind is s.indexOf(t, from) that spends the budget; -1 when none or spent.
function mdFind(s, t, from, ctx) {
  const j = s.indexOf(t, from);
  ctx.steps -= (j < 0 ? s.length - from : j - from) + 1;
  return ctx.steps < 0 ? -1 : j;
}
// mdFindSingle is the next "*" with no "*" beside it.
function mdFindSingle(s, from, ctx) {
  let j = mdFind(s, "*", from, ctx);
  while (j >= 0 && (s[j - 1] === "*" || s[j + 1] === "*")) j = mdFind(s, "*", j + 1, ctx);
  return j;
}
// mdUrlEnd is the index of the ")" that closes the "(" before from, parentheses
// inside the url balanced, or -1: a blank before it, or no such ")".
function mdUrlEnd(s, from, ctx) {
  let depth = 0;
  for (let k = from; k < s.length && ctx.steps >= 0; k++) {
    ctx.steps--;
    const ch = s[k];
    if (/\s/.test(ch)) return -1;
    if (ch === "(") depth++;
    else if (ch === ")" && depth-- === 0) return k;
  }
  return -1;
}
const mdCloses = (l, n) => { const t = l.trimEnd(); return t.length >= n && /^`+$/.test(t); };
// mdSpan reads the mark at s[i] and returns {nodes, end}, or null: typed.
function mdSpan(s, i, ctx, depth) {
  const c = s[i];
  if (c === "`") {
    const j = mdFind(s, "`", i + 1, ctx);
    return j > i + 1 ? { nodes: [el("code", "", s.slice(i + 1, j))], end: j + 1 } : null;
  }
  if (c === "[") {
    const mid = mdFind(s, "](", i + 1, ctx);
    const end = mid < 0 ? -1 : mdUrlEnd(s, mid + 2, ctx);
    if (end < 0) return null;
    const label = s.slice(i + 1, mid), url = s.slice(mid + 2, end);
    ctx.steps -= label.length;
    if (!label || !url || /[[\]]/.test(url) || label.includes("[") || label.includes("\n")) return null;
    return { nodes: [label + " [" + url + "]"], end: end + 1 };
  }
  const bold = s[i + 1] === "*", mark = bold ? "**" : "*", from = i + mark.length;
  const j = bold ? mdFind(s, "**", from, ctx) : mdFindSingle(s, from, ctx);
  if (j <= from) return null;
  const inner = s.slice(from, j);
  if (inner.trim() !== inner) return null;
  const nodes = depth >= MD.maxInlineDepth ? [inner] : [el(bold ? "strong" : "em", "", ...mdInline(inner, ctx, depth + 1))];
  return { nodes, end: j + mark.length };
}
function mdInline(s, ctx, depth) {
  const out = [];
  let text = "", i = 0;
  const mark = (ch) => ch === "`" || ch === "*" || ch === "[";
  while (i < s.length) {
    const hit = mark(s[i]) && ctx.steps >= 0 ? mdSpan(s, i, ctx, depth) : null;
    if (hit) {
      if (text) out.push(text);
      text = "";
      out.push(...hit.nodes);
      i = hit.end;
      continue;
    }
    let j = i + 1;
    while (j < s.length && !mark(s[j])) j++;
    text += s.slice(i, j);
    i = j;
  }
  if (text) out.push(text);
  return out;
}
const mdStarts = (l) => l.startsWith("```") || l.startsWith(">") || MD_HEADING.test(l) || MD_ITEM.test(l) || MD_RULE.test(l.trim());
const mdCells = (l) => {
  const t = l.trim(), cells = t.split("|");
  if (t.startsWith("|")) cells.shift();
  if (t.endsWith("|")) cells.pop();
  return cells.map((c) => c.trim());
};
const mdIsSeparator = (l) => l.includes("-") && mdCells(l).length > 0 && mdCells(l).every((c) => MD_DASHES.test(c));
function mdTable(lines, i, ctx) {
  const rows = [i];
  let j = i + 2;
  while (j < lines.length && lines[j].includes("|") && lines[j].trim()) rows.push(j++);
  const t = el("table", "md-table");
  let next = j;
  for (const [k, at] of rows.entries()) {
    if (k > 0 && ctx.steps < 0) { next = at; break; } // budget spent: the other rows as typed
    const tr = el("tr");
    for (const c of mdCells(lines[at])) tr.append(el(k === 0 ? "th" : "td", "", ...mdInline(c, ctx, 0)));
    t.append(tr);
  }
  return { node: t, next };
}
const mdNumbered = (m) => m[2].endsWith(".");
// mdItems draws items (MD_ITEM matches and the matches nested in each) as
// one list per run of one kind; a numbered item keeps its number as typed.
function mdItems(items, ctx) {
  const lists = [];
  let kind = null, stop = -1;
  for (const { m, sub, at } of items) {
    if (ctx.steps < 0) { stop = at; break; } // budget spent: this line and the rest as typed
    if (mdNumbered(m) !== kind) { kind = mdNumbered(m); lists.push(el(kind ? "ol" : "ul")); }
    const li = el("li", "", ...mdInline(m[3], ctx, 0));
    if (kind) li.setAttribute("value", String(parseInt(m[2], 10)));
    lists[lists.length - 1].append(li);
    if (sub.length) {
      const r = mdItems(sub, ctx);
      li.append(...r.lists);
      if (r.stop >= 0) { stop = r.stop; break; }
    }
  }
  return { lists, stop };
}
function mdList(lines, i, ctx) {
  const top = [];
  let j = i;
  for (; j < lines.length; j++) {
    const m = MD_ITEM.exec(lines[j]);
    if (!m) break;
    if (m[1].length >= 2 && top.length) top[top.length - 1].sub.push({ m, sub: [], at: j });
    else top.push({ m, sub: [], at: j });
  }
  const r = mdItems(top, ctx);
  return { nodes: r.lists, next: r.stop >= 0 ? r.stop : j };
}
function mdBlocks(lines, ctx, depth) {
  const out = [];
  let i = 0;
  while (i < lines.length) {
    const line = lines[i];
    let m, j;
    if (ctx.steps < 0) { out.push(el("p", "", lines.slice(i).join("\n"))); break; } // budget spent: the rest as typed
    if (!line.trim()) { i++; continue; }
    if ((m = MD_FENCE.exec(line))) {
      for (j = i + 1; j < lines.length && !mdCloses(lines[j], m[1].length); j++);
      ctx.steps -= j - i;
      const info = m[2].trim();
      if (j < lines.length) {
        out.push(el("div", "md-code", info ? el("div", "md-info", info) : null, el("pre", "md-pre", el("code", "", lines.slice(i + 1, j).join("\n")))));
        i = j + 1; continue;
      }
      // Unclosed: this line and the rest of the block are shown as typed.
      out.push(el("p", "", lines.slice(i).join("\n")));
      break;
    }
    if ((m = MD_HEADING.exec(line))) {
      const h = el("div", "md-h", ...mdInline(m[2], ctx, 0));
      h.setAttribute("role", "heading");
      h.setAttribute("aria-level", String(Math.min(MD.headingBase + m[1].length, MD.maxAriaLevel)));
      out.push(h); i++; continue;
    }
    if (MD_RULE.test(line.trim())) { out.push(el("hr")); i++; continue; }
    if (line.startsWith(">")) {
      for (j = i; j < lines.length && lines[j].startsWith(">"); j++);
      const inner = lines.slice(i, j).map((l) => l.replace(/^> ?/, ""));
      out.push(depth >= MD.maxQuoteDepth ? el("p", "", lines.slice(i, j).join("\n")) : el("blockquote", "", ...mdBlocks(inner, ctx, depth + 1)));
      i = j; continue;
    }
    if (MD_ITEM.test(line)) { const r = mdList(lines, i, ctx); out.push(...r.nodes); i = r.next; continue; }
    if (line.includes("|") && i + 1 < lines.length && mdIsSeparator(lines[i + 1])) { const r = mdTable(lines, i, ctx); out.push(r.node); i = r.next; continue; }
    for (j = i + 1; j < lines.length && lines[j].trim() && !mdStarts(lines[j]); j++);
    out.push(el("p", "", ...mdInline(lines.slice(i, j).join("\n"), ctx, 0)));
    i = j;
  }
  return out;
}
// renderMarkdown returns the nodes for text; text must be escapeText output.
function renderMarkdown(text) {
  return mdBlocks(String(text).split("\n"), { steps: MD.stepsFloor + MD.stepsPerChar * text.length }, 0);
}
