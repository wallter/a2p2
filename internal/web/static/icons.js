"use strict";
// The icons, and the picture next to an author.

const paths = {
  listen: "M14 12a2 2 0 1 1-4 0 2 2 0 1 1 4 0M8 8a6 6 0 0 0 0 8m8-8a6 6 0 0 1 0 8M5 5a10 10 0 0 0 0 14M19 5a10 10 0 0 1 0 14",
  showRoom: "M2 12Q6 5 12 5 18 5 22 12 18 19 12 19 6 19 2 12ZM15 12a3 3 0 1 1-6 0 3 3 0 1 1 6 0",
  hideRoom: "M3 3l18 18M9 5.5Q10.5 5 12 5 18 5 22 12q-1 2-3.5 4M6 7Q3.5 9 2 12q4 7 10 7 2 0 4-.8M10 10a3 3 0 0 0 4 4",
  hash: "M10 3 6 21M18 3l-4 18M4 9h17M3 15h17",
  machine: "M3 5h18v12H3zM8 21h8M12 17v4M7 9l2 2-2 2m5 0h3",
  agents: "M4 7h16v12H4zM12 7V3m-2 0h4M2 12v3m20-3v3M9 12v2m6-2v2",
  find: "M17 10a7 7 0 1 1-14 0 7 7 0 1 1 14 0m-2 5 6 6",
  menu: "M3 5h18M3 12h18M3 19h18",
  close: "M6 6l12 12M18 6 6 18",
  details: "M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0M12 11v6M12 7v.5",
  sliders: "M3 7h4m6 0h8M3 17h8m6 0h4M7 7a3 3 0 1 0 6 0 3 3 0 1 0-6 0m4 10a3 3 0 1 0 6 0 3 3 0 1 0-6 0",
  moon: "M21 13A9 9 0 0 1 11 3a9 9 0 1 0 10 10Z",
  sun: "M16 12a4 4 0 1 0-8 0 4 4 0 1 0 8 0M12 2v2m0 16v2M2 12h2m16 0h2M5 5l1 1m12 12 1 1M5 19l1-1M18 6l1-1",
  down: "M6 9l6 6 6-6", up: "M6 15l6-6 6 6",
  reply: "M9 5 3 11l6 6M3 11h11q7 0 7 8",
  thread: "M10 17H8l-5 4V6a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v8a3 3 0 0 1-3 3h-8M8 9h8m-8 4h5",
  trace: "M5 9a3 3 0 1 0 0-6 3 3 0 0 0 0 6Zm14 12a3 3 0 1 0 0-6 3 3 0 0 0 0 6ZM8 6h10a3 3 0 1 1 0 6H6a3 3 0 1 0 0 6h10",
  code: "m7 7-5 5 5 5m10-10 5 5-5 5M14 4l-4 16",
  person: "M16 8a4 4 0 1 0-8 0 4 4 0 0 0 8 0ZM5 21v-1a7 5 0 0 1 14 0v1",
  send: "M4 12h16m-7-7 7 7-7 7",
};
const roomIcon = id => id === S.st.local ? "machine" : "hash";
function icon(name) {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("aria-hidden", "true");
  svg.setAttribute("viewBox", "0 0 24 24");
  const path = document.createElementNS("http://www.w3.org/2000/svg", "path");
  path.setAttribute("d", paths[name]);
  svg.append(path);
  return svg;
}

const sprites = [
  "M5 3h2v3h10V3h2v3h-2v2h3v3h2v7h-3v-4h-2v5h-4v-2h-2v2H7v-5H5v4H2v-7h2V8h3V6H5z M7 10v3h3v-3z M14 10v3h3v-3z",
  "M7 3h10v2h3v4h2v8h-2v3h-3v-3h-3v3h-4v-3H7v3H4v-3H2V9h2V5h3z M6 9v5h4V9z M14 9v5h4V9z",
  "M3 4h4v3h10V4h4v14h-3v2H6v-2H3z M6 10v4h3v-4z M15 10v4h3v-4z M10 15v2h4v-2z",
  "M10 2h4v4h5v3h3v8h-3v3H5v-3H2V9h3V6h5z M5 10v5h14v-5z M8 11h2v3H8z M14 11h2v3h-2z",
  "M2 5h3v3h3V5h8v3h3V5h3v7h-3v4h2v4h-4v-3H7v3H3v-4h2v-4H2z M7 10v3h3v-3z M14 10v3h3v-3z",
  "M9 2h6v3h3v3h3v10h-3v3h-3v-4H9v4H6v-3H3V8h3V5h3z M7 8v5h3V8z M14 8v5h3V8z",
];

const emblems = new Map([
  ["codex", "M2 5H22V19H2ZM5 7V17H19V7ZM7 8H9V10H11V14H9V16H7V14H9V10H7ZM12 14H17V16H12Z"],
  ["claude", "M10 2H14V7L18 3L21 6L17 10H22V14H17L21 18L18 21L14 17V22H10V17L6 21L3 18L7 14H2V10H7L3 6L6 3L10 7Z"],
  ["agy", "M12 2L23 21L12 16L1 21ZM12 8L8 15L12 13L16 15Z"],
  ["sol", "M10 1H14V5H10ZM10 19H14V23H10ZM1 10H5V14H1ZM19 10H23V14H19ZM4 4H7V7H4ZM17 4H20V7H17ZM4 17H7V20H4ZM17 17H20V20H17ZM9 7H15V9H17V15H15V17H9V15H7V9H9Z"],
  ["terra", "M12 2a10 10 0 1 0 0 20a10 10 0 1 0 0-20M4 11Q5 6 9 5L8 11ZM4 13H8L9 19Q5 18 4 13M10 11L11 5H13L14 11ZM10 13H14L13 19H11ZM16 11L15 5Q19 6 20 11ZM16 13H20Q19 18 15 19Z"],
  ["astra", "M12 1L15 9L23 12L15 15L12 23L9 15L1 12L9 9Z M12 8L16 12L12 16L8 12Z M19 2H22V5H19Z M2 19H5V22H2Z"],
  ["luna", "M12 2A10 10 0 1 0 22 14A8 8 0 0 1 12 2ZM18 2L19 5L22 6L19 7L18 10L17 7L14 6L17 5Z"],
]);
function avatar(id, kind) {
  const mine = kind === "self";
  const label = String(id).split("@")[0];
  let hash = 0;
  for (const c of label) hash = (hash * 31 + c.charCodeAt(0)) >>> 0;
  // Keep the low bits so worker-1 and worker-2 have different colours.
  const tones = 7;
  const face = el("span", mine ? "avatar self" : "avatar tone" + (hash % tones));
  face.setAttribute("aria-hidden", "true");
  const svg = icon("person");
  if (!mine) {
    const family = label.toLowerCase().split(/[-_.]/, 1)[0];
    const emblem = kind === "local" && emblems.get(family);
    svg.firstChild.setAttribute("d", emblem || sprites[Math.floor(hash / tones) % sprites.length]);
  }
  face.append(svg);
  return face;
}
