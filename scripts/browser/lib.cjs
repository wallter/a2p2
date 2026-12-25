// Shared by the stages of scripts/browser-test.cjs: temporary daemons, the page
// found by role and visible name, checks of the layout, and screenshots.
const assert = require("node:assert/strict");
const { execFile, execFileSync } = require("node:child_process");
const { mkdirSync, mkdtempSync, rmSync, writeFileSync } = require("node:fs");
const { createServer } = require("node:net");
const { resolve, join } = require("node:path");
const { promisify } = require("node:util");

const root = resolve(__dirname, "../..");
const binary = process.env.A2P2_BROWSER_BINARY || join(root, "bin/a2p2");
const WIDTHS = { wide: { width: 1440, height: 900 }, phone: { width: 390, height: 844 } };

// A daemon with its own home. cli runs as the person or an agent would.
function machine(name) {
  const home = mkdtempSync("/tmp/a2p2-browser-");
  const env = { HOME: home, A2P2_HOME: join(home, "state"), PATH: "/usr/bin:/bin" };
  mkdirSync(env.A2P2_HOME, { mode: 0o700 });
  writeFileSync(join(env.A2P2_HOME, "config.json"), JSON.stringify({ name, ui: "127.0.0.1:0" }));
  const run = (more, args) => execFileSync(binary, args,
    { cwd: home, env: { ...env, ...more }, encoding: "utf8", timeout: 60000, stdio: ["ignore", "pipe", "pipe"] }).trim();
  const cli = (...args) => run({}, args);
  const json = (...args) => JSON.parse(cli(...args, "--json"));
  return {
    home, env, binary, cli, json,
    // A command in the shell of one session of Claude Code.
    within: (session, ...args) => run({ CLAUDECODE: "1", CLAUDE_CODE_SESSION_ID: session }, args),
    // A command that asks for a person's answer, at a terminal that says yes.
    terminal: (...args) => promisify(execFile)("python3", ["-I", join(root, "scripts/demo_pty.py"), "yes", binary, ...args],
      { cwd: home, env, timeout: 60000 }),
    // a2p2 allow device, by a person who types the code that the phone shows.
    allowDevice: (code, ...args) => promisify(execFile)("python3", ["-I", join(root, "scripts/demo_pty.py"), "yes", binary, "allow", "device", ...args],
      { cwd: home, env: { ...env, DEMO_PTY_CODE: code }, timeout: 60000 }),
    send: (from, ...args) => json("send", "--as", from, ...args),
    inbox: (who, ...args) => json("inbox", ...(who === "human" ? ["--person"] : ["--as", who]), "--peek", ...args).entries,
    close() {
      try {
        cli("stop");
      } catch {
        console.error("browser-test: could not stop a temporary daemon");
        process.exitCode = 1;
      }
      rmSync(home, { recursive: true, force: true });
    },
  };
}

// A daemon and a page signed in to it. Every page error fails the stage.
async function session(browser, size, name = "desk") {
  const host = machine(name);
  const context = await browser.newContext({ viewport: WIDTHS[size], colorScheme: "light", acceptDownloads: true });
  const page = await context.newPage();
  page.setDefaultTimeout(20000);
  const errors = [];
  page.on("pageerror", e => errors.push(e.message));
  return {
    page, host, size, errors, ui: ui(page, size),
    // The address holds a one-time code: it is never part of a failure.
    async open(room = true) {
      await page.goto(host.cli("ui", "--print", "--person"))
        .catch(() => { throw new Error("could not open the test page"); });
      if (room) await ui(page, size).toRoom();
    },
    async close() {
      try {
        await context.close();
      } finally {
        host.close();
      }
    },
  };
}

// The parts of the page, by role and visible name.
function ui(page, size) {
  const button = (name, scope = page) => scope.getByRole("button", { name, exact: true });
  const nav = button("Rooms and agents");
  const updates = button(/^Updates( \(\d+\))?$/);
  const o = {
    button,
    updates,
    message: page.getByRole("textbox", { name: "Message", exact: true }),
    to: page.getByRole("combobox", { name: "To", exact: true }),
    stream: page.getByRole("region", { name: "Room history" }),
    panel: page.getByRole("region", { name: /^Updates/ }),
    dialog: name => page.getByRole("dialog", { name }),
    said: text => o.stream.getByText(text, { exact: true }),
    row: text => o.stream.locator(".msg").filter({ hasText: text }),
    // A phone shows the sessions first.
    toRoom: async () => { if (size === "phone") await button("Back to room").click(); },
    // The sidebar is a drawer on a phone; it has a "Hide <room>" button too.
    async room(name) {
      if (size === "phone" && await nav.isVisible()) await nav.click();
      await page.getByRole("navigation", { name: /^Rooms/ }).getByRole("button")
        .filter({ has: page.locator("bdi").getByText(name, { exact: true }) }).click();
    },
    async openUpdates() {
      if (await updates.getAttribute("aria-expanded") === "false") await updates.click();
    },
    async closeUpdates() {
      if (await updates.getAttribute("aria-expanded") === "true") await updates.click();
    },
  };
  return o;
}

// Polls what the daemon or the page holds; the only waiting besides locators.
async function until(what, check, ms = 20000) {
  for (const end = Date.now() + ms; ; await new Promise(r => setTimeout(r, 100))) {
    if (await check()) return;
    assert.ok(Date.now() < end, "timed out: " + what);
  }
}

const focused = (locator, what) => until("focus on " + what,
  () => locator.evaluate(el => el === document.activeElement));

// In the window, not under something else: a person can reach it.
async function reachable(locator, what) {
  await locator.scrollIntoViewIfNeeded();
  await until(what + " is covered or outside the window", () => locator.evaluate(el => {
    const r = el.getBoundingClientRect(), x = r.left + r.width / 2, y = r.top + r.height / 2;
    const top = document.elementFromPoint(x, y);
    return r.width > 0 && r.left >= 0 && r.right <= innerWidth + .5 && r.top >= -.5 && r.bottom <= innerHeight + .5 &&
      !!top && (el.contains(top) || top.contains(el));
  }), 5000);
}

// Nothing scrolls sideways, and no box cuts off its text without "...".
async function fits(page, what) {
  const cut = await page.evaluate(() => {
    const out = [];
    if (document.documentElement.scrollWidth > innerWidth) out.push("the page scrolls sideways");
    for (const el of document.querySelectorAll("button, h1, h2, h3, label, .sub, .meta, .qcard, dialog[open]")) {
      const s = getComputedStyle(el);
      if (!el.getClientRects().length || el.closest(".sr, .skip") || s.textOverflow === "ellipsis") continue;
      if (el.scrollWidth > el.clientWidth + 1 && el.clientWidth > 1) {
        out.push((el.id || el.className || el.tagName) + ": " + el.textContent.trim().slice(0, 40));
      }
    }
    return out;
  });
  assert.deepEqual(cut, [], what + ": cut off");
}

// With A2P2_BROWSER_SHOTS=DIR, the page as it is now, light and dark.
async function shot(s, name) {
  const dir = process.env.A2P2_BROWSER_SHOTS;
  if (!dir) return;
  mkdirSync(dir, { recursive: true });
  for (const scheme of ["light", "dark"]) {
    await s.page.emulateMedia({ colorScheme: scheme });
    // The page changes theme after the system does, and its colours fade.
    await s.page.waitForFunction(theme => document.body.dataset.theme === theme &&
      !document.getAnimations().some(a => a.playState === "running"), scheme);
    await s.page.screenshot({ path: join(dir, `${name}-${s.size}-${scheme}.png`) });
  }
  await s.page.emulateMedia({ colorScheme: "light" });
}

// Holds the next request that matches until release is called.
async function hold(page, pattern) {
  let release;
  const gate = new Promise(done => { release = done; });
  await page.route(pattern, async route => { await gate; await route.continue(); }, { times: 1 });
  return { sent: page.waitForRequest(pattern), release };
}

// A stand-in for Claude Code with two open sessions, where its installer puts it.
// What it returns changes the state of one of them.
function openSessions(home) {
  const at = { kind: "interactive", startedAt: Date.now() - 7200e3 };
  const list = [
    { ...at, sessionId: "1", name: "fix-login", cwd: "/home/someone/projects/" + "a-long-folder-name/".repeat(5), status: "waiting", waitingFor: "permission prompt" },
    { ...at, sessionId: "2", name: "a-session-name-without-any-place-to-break-".repeat(3), cwd: "/srv/app", status: "busy" },
  ];
  const file = join(home, "sessions.json");
  const save = () => writeFileSync(file, JSON.stringify(list));
  save();
  mkdirSync(join(home, ".claude"));
  mkdirSync(join(home, ".local/bin"), { recursive: true });
  writeFileSync(join(home, ".local/bin/claude"), `#!/bin/sh\ncat '${file}'\n`, { mode: 0o700 });
  return (id, status, waitingFor) => { Object.assign(list.find(s => s.sessionId === id), { status, waitingFor }); save(); };
}

// A free loopback address for the listener.
async function loopback() {
  const server = createServer();
  await new Promise((ok, fail) => { server.once("error", fail); server.listen(0, "127.0.0.1", ok); });
  const address = "127.0.0.1:" + server.address().port;
  await new Promise(done => server.close(done));
  return address;
}

module.exports = { WIDTHS, machine, session, until, focused, reachable, fits, shot, hold, openSessions, loopback };
