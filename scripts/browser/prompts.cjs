// Permission prompts: the card, the window with the whole text, allowing with the
// mouse and with the keyboard and what must not allow, another computer, and an
// answer in the session while the window is open.
const assert = require("node:assert/strict");
const { spawn } = require("node:child_process");
const { appendFileSync } = require("node:fs");
const { join } = require("node:path");
const { machine, fits, reachable, shot, until, focused, openSessions, loopback } = require("./lib.cjs");

const REST = 750; // a little more than PROMPT_REST of the page

// Claude Code asks in the session "1" of m: the hook that a2p2 installs, and what
// Claude Code writes down of the call and of the answer.
function ask(m, id, command) {
  const transcript = join(m.home, "session.jsonl"), input = { command };
  const note = more => appendFileSync(transcript, JSON.stringify({ timestamp: new Date().toISOString(), ...more }) + "\n");
  note({ message: { content: [{ type: "tool_use", id, name: "Bash", input }] } });
  const hook = spawn(m.binary, ["hook", "--harness", "claude", "--event", "PermissionRequest"],
    { cwd: m.home, env: { ...m.env, CLAUDE_CODE_ENTRYPOINT: "cli" }, stdio: ["pipe", "pipe", "inherit"] });
  const o = { said: null };
  let out = "";
  hook.stdout.on("data", b => { out += b; });
  const ended = new Promise(done => hook.on("close", () => {
    o.said = out && JSON.parse(out).hookSpecificOutput.decision.behavior;
    if (o.said) note({ permissionDecision: { source: "hook" }, message: { content: [{ type: "tool_result", tool_use_id: id }] } });
    done(o.said);
  }));
  hook.stdin.end(JSON.stringify({ session_id: "1", cwd: "/srv/app", transcript_path: transcript, tool_name: "Bash", tool_input: input }));
  o.ends = async want => {
    await until(`the end of the hook for "${id}"`, () => o.said !== null);
    assert.equal(await ended, want);
  };
  o.kill = () => hook.kill();
  return o;
}

// Nothing on the way holds the focus, such as the long text.
async function tabTo(page, target) {
  const way = [];
  while (!await target.evaluate(el => el === document.activeElement)) {
    assert.ok(way.length < 4, `Tab does not reach the button: ${way}`);
    await page.keyboard.press("Tab");
    way.push(await page.evaluate(() => document.activeElement.textContent.trim().slice(0, 20)));
  }
}

// In one room, and there may be seen and answered from host.
async function pair(host, there) {
  await there.terminal("net", "on", "--outbound-only");
  host.cli("room", "create", "design-review");
  const token = host.cli("invite", "design-review", "--member").match(/^a2p2:\S+$/m)?.[0];
  const joining = there.terminal("join", token).then(() => true, () => false);
  await until("the request to join", () => host.json("confirm").requests?.length === 1);
  await host.terminal("confirm", host.json("confirm").requests[0].id);
  assert.ok(await joining, "the join failed");
  await there.terminal("allow", "remote", "--machine", host.json("status").node, "--may", "see,approve");
  await new Promise(r => setTimeout(r, 500)); // for its link: asked too early, "not reachable" is remembered for 5 s
}

module.exports = async function prompts(s) {
  const { page, host, ui, size } = s;
  const there = machine("studio"), hooks = [];
  const asks = (...args) => { const h = ask(...args); hooks.push(h); return h; };
  try {
    const here = openSessions(host.home), far = openSessions(there.home);
    await host.terminal("net", "on", await loopback()); // starts the daemon again
    const paired = pair(host, there);
    paired.catch(() => {}); // it is awaited below
    await page.clock.install();
    await page.route("**/api/remote", r => r.abort()); // until they are paired: a refusal is remembered for a while
    await s.open(false);
    if (size === "wide") await ui.button(/^Sessions/).click();
    const list = page.getByRole("region", { name: "Sessions" });
    const at = who => list.getByRole("region", { name: new RegExp("^.?" + who) });
    const look = (who, text) => at(who).locator(".prompt").filter({ hasText: text }).getByRole("button", { name: "Look and answer" });
    const window = ui.dialog("Permission asked");
    const allow = ui.button("Allow once", window), deny = ui.button("Deny", window), close = ui.button("Close", window);
    const state = window.getByRole("status");
    const quick = () => state.getByText(/very quick/).waitFor();
    const leave = () => page.mouse.move(1, 1); // under the pointer no card comes or goes
    // The page asks every few seconds: its clock goes on until it shows this.
    const shows = async (locator) => {
      await until("the page shows " + locator, async () => {
        if (await locator.isVisible()) return true;
        await page.clock.fastForward(10000);
        await page.waitForTimeout(150);
        return false;
      });
      return locator;
    };
    const rest = () => page.clock.fastForward(REST);
    await at("alpha").getByText("fix-login").waitFor(); // from here on somebody can answer

    // The whole of a long text, read with the keyboard, and the answers below it.
    const long = "set -e\n" + Array.from({ length: 40 }, (_, i) => `echo step ${i} ${"without-a-break".repeat(6)}`).join("\n") + "\ntouch the-last-line";
    const first = asks(host, "t1", long);
    await shows(look("alpha", "set -e"));
    await fits(page, "a card");
    await shot(s, "50-prompt-card");
    await look("alpha", "set -e").click();
    const text = window.locator("pre");
    assert.equal(await text.textContent(), long);
    assert.equal(await text.evaluate(e => e.scrollHeight <= e.clientHeight && e.scrollWidth <= e.clientWidth), true, "the text is cut off");
    await fits(page, "a prompt");
    await shot(s, "51-prompt-window");
    await page.keyboard.press("End");
    await until("the end of the window", () => window.evaluate(d => d.scrollTop > 0 && d.scrollTop + d.clientHeight >= d.scrollHeight - 2));
    await reachable(deny, "Deny");
    await reachable(allow, "Allow once");
    assert.equal(await window.evaluate(d => d.scrollWidth <= d.clientWidth), true, "the window scrolls sideways");
    await shot(s, "52-prompt-answers");
    await rest();
    await allow.click();
    await first.ends("allow");
    await state.getByText("Allowed once.").waitFor();
    await shot(s, "53-prompt-allowed");
    await close.click();
    await leave();

    // A double click on the card, and one where "Allow once" comes to stand.
    const second = asks(host, "t2", "make two");
    await (await shows(look("alpha", "make two"))).click();
    const { x, y, width, height } = await allow.boundingBox();
    await close.click();
    await look("alpha", "make two").dblclick();
    await page.mouse.dblclick(x + width / 2, y + height / 2);
    await quick();
    await page.keyboard.press("Escape");
    await leave();

    // The keyboard: Enter held down opens and closes the window, and answers nothing.
    await focused(look("alpha", "make two"), "the button of the card after the window closed");
    const held = async () => { for (let i = 0; i < 4; i++) await page.keyboard.down("Enter"); await page.keyboard.up("Enter"); };
    await held();
    await page.keyboard.press("Enter");
    if (!await window.isVisible()) await page.keyboard.press("Enter");
    await focused(close, "Close when the window opens");
    await tabTo(page, allow);
    await held();
    await quick();
    await reachable(allow, "the button that Tab reached");
    await shot(s, "54-prompt-keyboard");
    await rest();
    assert.equal(second.said, null, "answered without a decision");
    await page.keyboard.press("Enter");
    await second.ends("allow");
    await state.getByText("Allowed once.").waitFor();
    await focused(close, "Close after the answer");
    await page.keyboard.press("Enter");
    await window.waitFor({ state: "hidden" });

    // Space, and after another tab: coming back is as if the button was just reached.
    const third = asks(host, "t3", "make three");
    await (await shows(look("alpha", "make three"))).focus();
    await page.keyboard.press("Space");
    await focused(close, "Close when the window opens");
    await tabTo(page, allow);
    const cdp = await page.context().newCDPSession(page);
    await cdp.send("Emulation.setFocusEmulationEnabled", { enabled: false });
    const other = await page.context().newPage();
    await other.bringToFront();
    await until("the page is away", () => page.evaluate(() => !document.hasFocus()));
    await rest();
    await page.bringToFront();
    await until("the page is back", () => page.evaluate(() => document.hasFocus()));
    await page.keyboard.press("Space");
    await quick();
    await cdp.send("Emulation.setFocusEmulationEnabled", { enabled: true });
    await other.close();
    await rest();
    await page.keyboard.press("Space");
    await third.ends("allow");
    await close.click();
    await leave();
    here("1", "busy");

    // The other computer: denied from here, and answered there first.
    await paired;
    await page.unroute("**/api/remote");
    const again = ui.button("Look for computers again");
    // Discovery and fetching sessions are separate requests. A group can
    // appear while discovery is still in flight. Keep the pointer off the
    // list (otherwise rows stay put), advance the page's retry clock and
    // let the daemon's real five-second discovery backoff elapse.
    const remoteSession = at("studio").getByText("fix-login");
    let nextLook = 0;
    await until("the studio lists its waiting session", async () => {
      if (await remoteSession.isVisible()) return true;
      if (Date.now() >= nextLook && !await at("studio").isVisible() &&
          await again.isVisible() && await again.isEnabled()) {
        await again.click();
        nextLook = Date.now() + 5100;
      }
      await leave();
      await page.clock.fastForward(30000);
      await page.waitForTimeout(150);
      return remoteSession.isVisible();
    });
    const fourth = asks(there, "t4", "make four");
    await (await shows(look("studio", "make four"))).click();
    await window.getByText("studio").first().waitFor();
    await deny.click();
    await fourth.ends("deny");
    await state.getByText("Denied.").waitFor();
    await close.click();
    await leave();

    const fifth = asks(there, "t5", "make five");
    await (await shows(look("studio", "make five"))).click();
    far("1", "busy");
    await shows(state.getByText(/Already answered at the computer/));
    assert.equal(await allow.isDisabled() && await deny.isDisabled(), true);
    await fifth.ends("");
    await fits(page, "a prompt that was answered there");
    await shot(s, "55-prompt-late");
  } finally {
    hooks.forEach(h => h.kill());
    there.close();
  }
};
