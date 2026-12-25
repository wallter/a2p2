"use strict";

const HIDDEN = [
  [0x0000, 0x001f], [0x007f, 0x009f], [0x00ad, 0x00ad], [0x034f, 0x034f], [0x0600, 0x0605],
  [0x061c, 0x061c], [0x06dd, 0x06dd], [0x070f, 0x070f], [0x0890, 0x0891], [0x08e2, 0x08e2],
  [0x115f, 0x1160], [0x17b4, 0x17b5], [0x180b, 0x180f], [0x200b, 0x200f], [0x2028, 0x202e],
  [0x2060, 0x206f], [0x3164, 0x3164], [0xd800, 0xdfff], [0xfe00, 0xfe0f], [0xfeff, 0xfeff],
  [0xffa0, 0xffa0], [0xfff0, 0xfffb], [0x110bd, 0x110bd], [0x110cd, 0x110cd], [0x13430, 0x1343f],
  [0x1bca0, 0x1bca3], [0x1d173, 0x1d17a], [0xe0000, 0xe0fff],
];

const EMOJI = [
  [0x00a9, 0x00a9], [0x00ae, 0x00ae], [0x203c, 0x203c], [0x2049, 0x2049],
  [0x2122, 0x2122], [0x2139, 0x2139], [0x2194, 0x21aa], [0x231a, 0x23ff],
  [0x24c2, 0x24c2], [0x25aa, 0x27bf], [0x2934, 0x2935], [0x2b05, 0x2b55],
  [0x3030, 0x3030], [0x303d, 0x303d], [0x3297, 0x3297], [0x3299, 0x3299],
  [0x1f000, 0x1faff],
];

const JOINING = [
  [0x0600, 0x08ff], [0x0900, 0x0dff], [0x1000, 0x109f], [0x1780, 0x18af],
  [0xfb50, 0xfdff], [0xfe70, 0xfefe],
];

const RTL_LETTERS = [
  [0x05d0, 0x05ea], [0x05ef, 0x05f2], [0x0620, 0x064a], [0x066e, 0x066f], [0x0671, 0x06d3],
  [0x06d5, 0x06d5], [0x06ee, 0x06ef], [0x06fa, 0x06fc], [0x06ff, 0x06ff], [0x0710, 0x0710],
  [0x0712, 0x072f], [0x074d, 0x07a5], [0x07b1, 0x07b1], [0x07ca, 0x07ea], [0x0800, 0x0815],
  [0x0840, 0x0858], [0x0860, 0x086a], [0x0870, 0x0887], [0x0889, 0x088e], [0x08a0, 0x08c9],
  [0xfb1d, 0xfb1d], [0xfb1f, 0xfb28], [0xfb2a, 0xfb36], [0xfb38, 0xfb3c], [0xfb3e, 0xfb3e],
  [0xfb40, 0xfb41], [0xfb43, 0xfb44], [0xfb46, 0xfbb1], [0xfbd3, 0xfd3d], [0xfd50, 0xfd8f],
  [0xfd92, 0xfdc7], [0xfdf0, 0xfdfb], [0xfe70, 0xfe74], [0xfe76, 0xfefc],
];

const SPACELESS = [
  [0x0e00, 0x0fff], [0x1000, 0x109f], [0x1780, 0x17ff],
];

const HAN = [
  [0x3400, 0x4dbf], [0x4e00, 0x9fff], [0xf900, 0xfaff], [0x20000, 0x3ffff],
];

const FLAGS = ["gbeng", "gbsct", "gbwls"].map((s) => Array.from(s, (ch) => 0xe0000 + ch.codePointAt(0)).concat([0xe007f]));
function inRanges(tab, c) {
  let lo = 0, hi = tab.length - 1;
  while (lo <= hi) {
    const mid = (lo + hi) >> 1, r = tab[mid];
    if (c < r[0]) hi = mid - 1; else if (c > r[1]) lo = mid + 1; else return true;
  }
  return false;
}
const hidden = (c) => inRanges(HIDDEN, c);
const esc = (c) => "\\u{" + c.toString(16) + "}";
const str = (s) => String(s == null ? "" : s);

const EMOJI_C = 1, SEL_C = 2, JOIN_C = 4, KEYCAP_C = 8, RTL_C = 16, SPACELESS_C = 32, HAN_C = 64;
function textClass(c) {
  if (c === undefined || hidden(c)) return 0;
  let k = 0;
  if ((c >= 0x30 && c <= 0x39) || c === 0x23 || c === 0x2a) k |= KEYCAP_C;
  if (inRanges(EMOJI, c)) k |= EMOJI_C;
  if (inRanges(JOINING, c)) k |= JOIN_C;
  if (inRanges(RTL_LETTERS, c)) k |= RTL_C;
  if (inRanges(SPACELESS, c)) k |= SPACELESS_C;
  if (inRanges(HAN, c)) k |= HAN_C;
  return k;
}

function flagTail(cs, i) {
  for (const t of FLAGS) if (t.every((c, k) => cs[i + k] === c)) return t.length;
  return 0;
}

function escapeRules(s, lines, literal = true) {
  const cs = Array.from(str(s), (ch) => ch.codePointAt(0));
  let out = "", prev = 0;
  for (let i = 0; i < cs.length; i++) {
    const c = cs[i];
    const tail = c === 0x1f3f4 ? flagTail(cs, i + 1) : 0;
    if (tail) {
      out += String.fromCodePoint(...cs.slice(i, i + 1 + tail));
      i += tail; prev = EMOJI_C;
      continue;
    }
    if (lines && c === 0x0d && cs[i + 1] === 0x0a) { out += "\n"; i++; prev = 0; continue; }
    const nc = textClass(cs[i + 1]);
    let hide = hidden(c), next = 0;
    if (c === 0x0a || c === 0x09) hide = !lines;
    else if (c === 0x5c && literal && (cs[i + 1] === 0x75 || cs[i + 1] === 0x78) && cs[i + 2] === 0x7b) hide = true;
    else if ((c === 0x200d && (prev & (EMOJI_C | SEL_C)) && (nc & EMOJI_C)) ||
      ((c === 0x200c || c === 0x200d) && (prev & JOIN_C) && (nc & JOIN_C)) ||
      ((c === 0x200f || c === 0x061c) && (prev & RTL_C) && (nc & RTL_C)) ||
      (c === 0x200b && (prev & SPACELESS_C) && (nc & SPACELESS_C)) ||
      (c >= 0xe0100 && c <= 0xe01ef && (prev & HAN_C))) hide = false;
    else if ((c === 0xfe0e || c === 0xfe0f) && (prev & EMOJI_C)) { hide = false; next = SEL_C; }
    else if ((c === 0xfe0e || c === 0xfe0f) && (prev & KEYCAP_C)) hide = false;
    else if (!hide) next = textClass(c);
    out += hide ? esc(c) : String.fromCodePoint(c);
    prev = next;
  }
  return out;
}

const escapeDisplay = (s) => escapeRules(s, false);

const escapeText = (s) => escapeRules(s, true);

// escapedText is for what a daemon escaped already, and changes nothing in that.
// Another computer may only claim to have done so.
const escapedText = (s) => escapeRules(s, true, false);

const blankChoice = (c) => c === 0x2800 || c === 0xa0 || c === 0x1680 || (c >= 0x2000 && c <= 0x200a) ||
  c === 0x202f || c === 0x205f || c === 0x3000;

function escapeChoice(s) {
  const cs = Array.from(escapeRules(s, false), (ch) => ch.codePointAt(0));
  let out = "";
  for (let i = 0; i < cs.length; i++) {
    const c = cs[i];
    if (blankChoice(c)) out += esc(c);
    else if (c === 0x20 && (i === 0 || i === cs.length - 1 || cs[i - 1] === 0x20 || cs[i + 1] === 0x20)) out += esc(c);
    else out += String.fromCodePoint(c);
  }
  return out;
}

const choiceHidden = (s) => escapeChoice(s) !== str(s);

const iso = (s) => el("bdi", "", s);

function isolated(text) {
  const out = [];
  let rest = str(text);
  while (rest) {
    const open = rest.indexOf("\u2068");
    const before = open < 0 ? rest : rest.slice(0, open);
    if (before) out.push(escapeRules(before, false, false));
    if (open < 0) break;
    rest = rest.slice(open + 1);
    const close = rest.indexOf("\u2069");
    out.push(iso(escapeRules(close < 0 ? rest : rest.slice(0, close), false, false)));
    rest = close < 0 ? "" : rest.slice(close + 1);
  }
  return out;
}
