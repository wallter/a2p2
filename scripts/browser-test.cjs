// Optional A3 and T3 checks. All messages and decisions belong to temporary
// daemons. Drive the human console through real browser controls only.
const assert = require("node:assert/strict");
const { createHash } = require("node:crypto");
const { execFile, execFileSync } = require("node:child_process");
const { mkdirSync, mkdtempSync, rmSync, writeFileSync } = require("node:fs");
const { resolve, join } = require("node:path");
const { promisify } = require("node:util");
const { setTimeout: delay } = require("node:timers/promises");
const { chromium } = require("playwright-core");

const binary = resolve(__dirname, "../bin/a2p2");

function machine(name) {
  const home = mkdtempSync("/tmp/a2p2-browser-");
  const env = { HOME: home, A2P2_HOME: join(home, "state"), PATH: "/usr/bin:/bin" };
  try {
    mkdirSync(env.A2P2_HOME, { mode: 0o700 });
    writeFileSync(join(env.A2P2_HOME, "config.json"), JSON.stringify({ name, ui: "127.0.0.1:0" }));
  } catch (error) {
    rmSync(home, { recursive: true, force: true });
    throw error;
  }
  const cli = (...args) => execFileSync(binary, args, {
    cwd: home, env, encoding: "utf8", timeout: 15000, stdio: ["ignore", "pipe", "pipe"],
  }).trim();
  const json = (...args) => JSON.parse(cli(...args, "--json"));
  function close() {
    try {
      cli("stop");
    } catch {
      console.error("browser-test: could not stop the temporary daemon");
      process.exitCode = 1;
    }
    rmSync(home, { recursive: true, force: true });
  }
  return { home, env, cli, json, close };
}

async function openConsole(page, cli) {
  const address = cli("ui", "--print", "--person");
  // Never include the one-time address in a test failure.
  await page.goto(address).catch(() => { throw new Error("Could not open the test console"); });
}

// The button that opens a room. The sidebar also has a "Hide <room>" button
// for each one, so match the room button by its exact name.
const roomButton = (page, name) => page.locator("#rooms button.room-choice")
  .filter({ has: page.locator(".l > bdi").getByText(name, { exact: true }) });

// Reserve a loopback address until the test is ready to start its listener.
async function loopbackAddress() {
  const server = require("node:net").createServer();
  await new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", resolve);
  });
  const address = "127.0.0.1:" + server.address().port;
  await new Promise(resolve => server.close(resolve));
  return address;
}

async function holdNext(page, pattern, resume = route => route.continue()) {
  let release;
  const paused = new Promise(resolve => { release = resolve; });
  await page.route(pattern, async route => {
    await paused;
    await resume(route);
  }, { times: 1 });
  return { pending: page.waitForRequest(pattern), release };
}

// The CLI handles the invite and join. Only Chrome approves admission.
async function pairing(browser, width, height, role, history) {
  const page = await browser.newPage({ viewport: { width, height }, colorScheme: "dark" });
  page.setDefaultTimeout(15000);
  const errors = [];
  page.on("pageerror", error => errors.push(error.message));
  const controller = new AbortController();
  const terminal = (host, ...args) => promisify(execFile)("python3",
    ["-I", join(__dirname, "demo_pty.py"), "yes", binary, ...args],
    { cwd: host.home, env: host.env, timeout: 30000, signal: controller.signal });
  let admin, joiner;
  try {
    admin = machine("alpha");
    joiner = machine("beta");
    await terminal(admin, "net", "on", await loopbackAddress());
    await terminal(joiner, "net", "on", "--outbound-only");
    const id = joiner.json("status").node;
    assert.match(id, /^[0-9a-f]{64}$/);
    admin.cli("room", "create", "design-review");
    const invitation = admin.cli("invite", "design-review", "--" + role, ...(history ? ["--history"] : []));
    const token = invitation.match(/^a2p2:\S+$/m)?.[0];
    assert.ok(token, "no invite generated");
    await openConsole(page, admin.cli);
    // A child-process error includes its command line. Keep the invite out
    // of diagnostics, including when the console check fails first.
    const joining = terminal(joiner, "join", token).then(
      ({ stdout }) => stdout.includes("joined room") && stdout.includes(" as " + role + "."), () => false);
    const card = page.locator("#requests .qcard").filter({ hasText: "design-review" });
    await card.waitFor();
    const terms = await card.locator(".txt").innerText();
    assert.ok(terms.includes("add machine " + id.match(/.{4}/g).join(" ")), "wrong joiner fingerprint");
    const membership = role === "admin" ? "an admin" : "a member";
    assert.ok(terms.includes("as " + membership + ", " + (history ? "with" : "without") + " earlier history"));
    assert.ok(await card.evaluate(c => c.scrollWidth <= c.clientWidth), "approval card scrolls horizontally");
    const decline = card.getByRole("button", { name: "Decline request" });
    const approve = card.getByRole("button", { name: "Approve " + role, exact: true });
    assert.ok(await decline.isVisible());
    // Polling must not replace a focused decision or enable a second
    // decision while the first one is on its way to the daemon.
    async function ask(text) {
      admin.cli("send", "--as", "planner", "--to", "human", text);
      await page.locator("#questions").getByText(text, { exact: true }).waitFor();
    }
    await approve.focus();
    await ask("Review the plan?");
    assert.ok(await approve.evaluate(b => b === document.activeElement), "approval lost focus");
    const decision = await holdNext(page, "**/api/confirm");
    try {
      await approve.press("Enter");
      await decision.pending;
      await ask("Review the schedule?");
      assert.ok(await approve.isDisabled() && await decline.isDisabled(), "pending decision became clickable");
    } finally {
      decision.release();
    }
    await card.waitFor({ state: "detached" });
    assert.ok(await joining, "join did not complete with the invited role");
    joiner.cli("send", "--as", "reviewer", "--room", "design-review", "Joined from the second machine.");
    const nav = page.getByRole("button", { name: "Rooms and agents" });
    if (await nav.isVisible()) await nav.click();
    await roomButton(page, "design-review").click();
    await page.getByRole("region", { name: "Room history" }).getByText("Joined from the second machine.").waitFor();
    assert.deepEqual(errors, []);
    console.log("browser-test: approved " + role + " at " + width + "x" + height + ", history=" + history);
  } finally {
    controller.abort();
    try {
      await page.close();
    } finally {
      try {
        joiner?.close();
      } finally {
        admin?.close();
      }
    }
  }
}

async function findInHistory(browser, width, height) {
  const page = await browser.newPage({ viewport: { width, height }, colorScheme: "dark" });
  const host = machine("find");
  try {
    host.cli("send", "--as", "reviewer", "İstanbul **target** phrase.");
    host.cli("send", "--as", "reviewer", "```text\n" + "prefix ".repeat(55) + "target phrase\n" + "line\n".repeat(90) + "```");
    await openConsole(page, host.cli);
    const pre = page.locator("pre.md-pre");
    await pre.waitFor();
    await page.locator("#find").click();
    const query = page.locator("#query");
    await query.fill("Target phrase");
    assert.equal(await page.locator("#matches").innerText(), "2 of 2");
    assert.ok(await pre.evaluate(box => {
      const text = box.querySelector("code").firstChild;
      const range = document.createRange();
      range.setStart(text, text.data.indexOf("target"));
      range.setEnd(text, range.startOffset + "target phrase".length);
      const hit = range.getBoundingClientRect();
      const bounds = box.getBoundingClientRect();
      const stream = document.getElementById("stream").getBoundingClientRect();
      return hit.left >= bounds.left && hit.right <= bounds.right &&
        hit.top >= stream.top && hit.bottom <= stream.bottom;
    }), "Find reveals the matching code on both axes");
    await pre.evaluate(box => { box.scrollLeft = 0; });
    host.cli("send", "--as", "reviewer", "Another target phrase.");
    await page.getByText("Another target phrase.", { exact: true }).first().waitFor();
    assert.equal(await page.locator("#matches").innerText(), "2 of 3");
    assert.equal(await pre.evaluate(box => box.scrollLeft), 0, "Polling respects manual scrolling");
    await page.keyboard.press("Shift+Enter");
    assert.equal(await page.locator("#matches").innerText(), "1 of 3");
    assert.equal(await query.evaluate(input => input === document.activeElement), true);
    assert.equal(await page.evaluate(() => [...CSS.highlights.get("found")][0].toString()), "target phrase");
    await page.keyboard.press("Escape");
    assert.equal(await page.evaluate(() => CSS.highlights.has("found")), false);
  } finally {
    await page.close();
    host.close();
  }
}

async function updates(browser, width, height, axis) {
  const page = await browser.newPage({ viewport: { width, height } });
  const host = machine("updates");
  page.setDefaultTimeout(12000);
  try {
    host.cli("send", "--as", "reviewer", "--to", "human", "Ready to review?");
    const first = host.json("send", "--as", "reviewer", "First update");
    host.cli("send", "--as", "reviewer", "--reply-to", first.id, "--to", "human", "Review notes attached");
    host.cli("send", "--as", "reviewer", "Second update");

    // Keep both ordinary messages outside loaded history so scrolling cannot
    // confirm them. Limit the unread page to one entry to force two rounds.
    await page.route("**/api/history?*", async route => {
      const response = await route.fetch();
      await route.fulfill({ response, json: { ...await response.json(), entries: [] } });
    });
    let cleared = false;
    await page.route("**/api/state*", async route => {
      const response = await route.fetch();
      const state = await response.json();
      if (state.unread) state.unread = state.unread.slice(0, 1);
      if (cleared) state.questions = [];
      await route.fulfill({ response, json: state });
    });
    await openConsole(page, host.cli);
    const question = page.locator("#questions").getByText("Ready to review?");
    const conversation = page.locator("#conversation");
    const hide = page.getByRole("button", { name: "Hide updates" });
    const show = page.getByRole("button", { name: "Show updates" });
    await question.waitFor();
    const forYou = page.locator("#foryou-title");
    const reply = page.locator("#foryou-rows").getByText("Review notes attached");
    await forYou.click();
    await reply.waitFor();
    const expanded = await conversation.boundingBox();
    await hide.click();
    await show.waitFor();
    assert.ok(await reply.isHidden());
    assert.ok(await page.locator("#aside").isHidden());
    assert.ok((await conversation.boundingBox())[axis] > expanded[axis]);

    await page.reload();
    await question.waitFor({ state: "attached" });
    await show.waitFor();
    assert.ok(await page.locator("#aside").isHidden());
    await show.click();
    await question.waitFor();
    await forYou.click();
    await reply.waitFor();
    assert.equal((await conversation.boundingBox())[axis], expanded[axis]);
    await hide.click();

    let rounds = 0;
    await page.route("**/api/seen", route => ++rounds === 1
      ? route.continue() : route.fulfill({ status: 503 }), { times: 2 });
    const readTools = page.locator("#read-tools");
    const openReadTools = async () => {
      if (!(await readTools.evaluate(el => el.open))) await readTools.locator("summary").click();
    };
    // The panel floats: the header keeps its height, it fits the window,
    // and Escape or a press outside closes it.
    const header = page.locator("#conversation .bar");
    const closed = await header.boundingBox();
    await openReadTools();
    assert.equal((await header.boundingBox()).height, closed.height, "Read tools moved the page");
    const panel = await page.locator(".read-panel").boundingBox();
    assert.ok(panel.x >= 0 && panel.x + panel.width <= width, "Read tools panel is cut off");
    await page.keyboard.press("Escape");
    assert.equal(await readTools.evaluate(el => el.open), false);
    assert.ok(await readTools.locator("summary").evaluate(el => el === document.activeElement));
    await openReadTools();
    await page.locator("#roomhead").click();
    assert.equal(await readTools.evaluate(el => el.open), false);
    await openReadTools();
    await page.getByRole("button", { name: "Mark room read" }).click();
    const status = conversation.getByRole("status").filter({
      hasText: "1 marked read. Stopped: request failed (503). 1 still unread.",
    });
    await status.waitFor();
    const box = await status.boundingBox();
    assert.ok(box.y >= 0 && box.y + box.height <= height, "room read result outside viewport");
    assert.ok(await page.locator("#aside").isHidden());

    // Simulate another tab clearing the last question before the next poll.
    await show.focus();
    cleared = true;
    await question.waitFor({ state: "detached" });
    await page.locator("#needs[hidden]").waitFor({ state: "attached" });
    assert.ok(await show.evaluate(button => button === document.activeElement));

    // Leave an unread message in the new room so its button becomes
    // enabled only after the previous room's confirmation finishes.
    host.cli("room", "create", "other");
    host.cli("send", "--as", "reviewer", "--room", "other", "Other update");
    const nav = page.getByRole("button", { name: "Rooms and agents" });
    if (await nav.isVisible()) await nav.click();
    const otherBtn = roomButton(page, "other");
    await otherBtn.waitFor();
    const closeNav = page.locator("#close-nav");
    if (await closeNav.isVisible()) await closeNav.click();
    const seen = await holdNext(page, "**/api/seen");
    let seenSettled;
    try {
      await openReadTools();
      await page.locator("#read-room").click();
      const seenReq = await seen.pending;
      seenSettled = Promise.race([
        page.waitForEvent("requestfailed", req => req === seenReq),
        page.waitForEvent("requestfinished", req => req === seenReq),
      ]);
      if (await nav.isVisible()) await nav.click();
      await otherBtn.click();
      await page.locator("#roomhead").filter({ hasText: "other" }).waitFor();
      await openReadTools();
      await page.locator("#read-room:enabled").waitFor();
    } finally {
      seen.release();
    }
    if (seenSettled) await seenSettled;
    await page.waitForResponse(res => res.url().includes("/api/state") && res.status() === 200);
    assert.equal(await page.locator("#read-room-status").textContent(), "");
  } finally {
    await page.close();
    host.close();
  }
}

async function exercise(browser, width, height) {
  const page = await browser.newPage({ viewport: { width, height }, colorScheme: "dark" });
  const host = machine("console");
  const { home, env, cli, json } = host;
  const send = (...args) => json("send", "--as", "reviewer", ...args);
  const inbox = (label = "reviewer") => json("inbox", "--as", label, "--peek").entries;
  page.setDefaultTimeout(12000);
  const errors = [];
  page.on("pageerror", error => errors.push(error.message));
  try {
    const recipient = "r".repeat(56);
    cli("inbox", "--as", recipient, "--peek");
    cli("level", "--as", "reviewer", "--room", "local", "all");
    send("The **review** is ready.");
    await openConsole(page, cli);
    const stream = page.getByRole("region", { name: "Room history" });
    await stream.locator("strong").filter({ hasText: "review" }).waitFor();
    const message = page.getByRole("textbox", { name: "Message", exact: true });
    // A long address stays readable below the editor without pushing
    // the action onto a second row or making the button several lines tall.
    const to = page.getByRole("combobox", { name: "To", exact: true });
    const option = to.locator("option").filter({ hasText: recipient });
    const address = await option.textContent();
    await to.selectOption({ label: address });
    const direct = page.getByRole("button", { name: "Send to " + address, exact: true });
    const [selectBox, buttonBox] = await Promise.all([to.boundingBox(), direct.boundingBox()]);
    assert.ok(selectBox && buttonBox && selectBox.y < buttonBox.y + buttonBox.height &&
      buttonBox.y < selectBox.y + selectBox.height, "long recipient pushed send off its row");
    const shown = page.locator("#to-note bdi");
    assert.equal(await shown.textContent(), address);
    assert.ok(await shown.isVisible());
    assert.ok(await shown.evaluate(el => {
      const box = el.closest("form").getBoundingClientRect();
      return Array.from(el.getClientRects()).every(r =>
        r.left >= box.left && r.right <= box.right && r.top >= box.top && r.bottom <= box.bottom);
    }), "recipient is clipped");
    await to.selectOption({ value: "" });
    await message.fill("Start the second pass.");
    const [check] = await Promise.all([
      page.waitForResponse(r => new URL(r.url()).pathname === "/api/state" && new URL(r.url()).searchParams.get("check") === "1"),
      page.getByRole("button", { name: "Post to room", exact: true }).click(),
    ]);
    assert.deepEqual(Object.keys(await check.json()), ["run"]);
    await stream.getByText("Start the second pass.", { exact: true }).waitFor();

    // Ordinary mail in another room sorts it by activity without adding a
    // human-attention badge; only opening that room issues its receipt.
    cli("room", "create", "quiet");
    cli("level", "--as", "reviewer", "--room", "quiet", "all");
    const remote = send("--room", "quiet", "Quiet room update");
    const waitingInQuiet = () => json("inbox", "--person", "--room", "quiet", "--peek").entries.some(m => m.id === remote.id);
    const nav = page.getByRole("button", { name: "Rooms and agents" });
    if (await nav.isVisible()) await nav.click();
    const quiet = roomButton(page, "quiet");
    await quiet.waitFor();
    assert.equal(await quiet.locator(".badge").count(), 0);
    assert.ok(waitingInQuiet());
    await quiet.click();
    await stream.getByText("Quiet room update", { exact: true }).waitFor();
    for (let i = 0; i < 40 && waitingInQuiet(); i++) await delay(150);
    assert.equal(waitingInQuiet(), false);
    if (await nav.isVisible()) await nav.click();
    await roomButton(page, "local").click();
    await stream.getByText("Start the second pass.", { exact: true }).waitFor();

    // Ask after the first render so the page must pick it up by polling.
    const draft = "Keep my draft";
    await message.fill(draft);
    const question = send("--to", "human", "--choice", "Run tests", "--choice", "Skip tests", "What next?");
    const choice = page.getByRole("button", { name: "Run tests", exact: true });
    await choice.waitFor();
    assert.equal(await message.inputValue(), draft);
    const box = await message.boundingBox();
    assert.ok(box && box.y >= 0 && box.y + box.height <= height, "question pushed composer off screen");
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
    await choice.click();
    await choice.waitFor({ state: "hidden" });
    assert.equal(await message.inputValue(), draft);
    const mail = inbox().filter(m => m.kind === "message");
    assert.deepEqual(mail.map(m => m.text), ["Start the second pass.", "Run tests"]);
    assert.equal(mail[1].parent, question.id);
    assert.ok(mail.every(m => m.from_this_machine && m.from.startsWith("human@")));

    // Hold a reply across two room switches. The next draft still belongs
    // to the same thread, even if Enter was pressed before the first POST finished.
    async function selectRoom(name, marker) {
      if (await nav.isVisible()) await nav.click();
      await roomButton(page, name).click();
      await stream.getByText(marker, { exact: true }).waitFor();
    }
    await selectRoom("quiet", "Quiet room update");
    await stream.locator(".msg").filter({ hasText: "Quiet room update" }).getByRole("button", { name: "Reply" }).click();
    await message.fill("First quiet reply");
    const post = await holdNext(page, "**/api/send");
    await message.press("Enter");
    await post.pending;
    try {
      await message.fill("Quiet follow-up");
      await message.press("Enter");
      await selectRoom("local", "Start the second pass.");
      assert.equal(await message.inputValue(), draft);
      await message.fill("Local update during reply");
      await message.press("Enter");
      await stream.getByText("Local update during reply", { exact: true }).waitFor();
      await selectRoom("quiet", "Quiet room update");
      const submit = page.locator("#compose button[type=submit]");
      assert.equal(await submit.getAttribute("aria-busy"), "true");
      assert.ok(await submit.isDisabled());
    } finally { post.release(); }
    await stream.getByText("First quiet reply", { exact: true }).waitFor();
    await page.locator('#compose button[type=submit][aria-busy="false"]:enabled').waitFor();
    assert.equal(await message.inputValue(), "Quiet follow-up");
    assert.ok(await page.getByRole("button", { name: "Cancel reply" }).isVisible());
    await message.press("Enter");
    await stream.getByText("Quiet follow-up", { exact: true }).waitFor();
    const replies = json("inbox", "--as", "reviewer", "--room", "quiet", "--peek").entries.filter(m => m.kind === "message");
    assert.deepEqual(replies.map(m => m.parent), [remote.id, remote.id]);
    // The daemon commits but Chrome never receives the response. Even with
    // an empty editor in a background room, the person can check the send.
    const lost = await holdNext(page, "**/api/send", async route => {
      await route.fetch();
      await route.abort();
    });
    await message.fill("Did this arrive?");
    await message.press("Enter");
    await lost.pending;
    try {
      await message.fill("");
      await selectRoom("local", "Local update during reply");
    } finally { lost.release(); }
    await message.fill(draft);
    if (await nav.isVisible()) await nav.click();
    const uncertain = roomButton(page, "quiet").filter({ hasText: "Check send" });
    await uncertain.waitFor();
    assert.equal(await page.locator("#failed-send").textContent(), "");
    await uncertain.click();
    await stream.getByText("Did this arrive?", { exact: true }).waitFor();
    const failure = page.locator("#failed-send");
    await failure.getByText("Review original message").click();
    const original = failure.getByRole("textbox", { name: "Original message" });
    assert.equal(await original.inputValue(), "Did this arrive?");
    assert.equal(await original.isEditable(), false);
    assert.equal(await message.inputValue(), "");
    await failure.getByRole("button", { name: "Dismiss" }).click();
    assert.ok(await message.evaluate(el => el === document.activeElement));
    assert.equal(json("inbox", "--as", "reviewer", "--room", "quiet", "--peek").entries.filter(m => m.text === "Did this arrive?").length, 1);
    await selectRoom("local", "Local update during reply");
    assert.equal(await message.inputValue(), draft);

    // Chrome can receive HTTP 200 and lose the rest of the JSON body.
    await page.route("**/api/send", async route => {
      const response = await route.fetch();
      await route.fulfill({ response, body: '{"id":' });
    }, { times: 1 });
    await message.fill("Incomplete receipt");
    await message.press("Enter");
    await failure.getByText(/missing or mismatched send receipt/i).waitFor();
    assert.equal(await message.inputValue(), "Incomplete receipt");
    await stream.getByText("Incomplete receipt", { exact: true }).waitFor();
    assert.equal(inbox().filter(m => m.text === "Incomplete receipt").length, 1);
    await failure.getByRole("button", { name: "Dismiss" }).click();
    await message.fill(draft);

    // The filename triggers file review. Its contents are synthetic.
    inbox("observer"); // Register a separate recipient before the send.
    const sample = "SAMPLE=blue\n";
    writeFileSync(join(home, ".env"), sample);
    const request = send("--to", "observer", "--file", join(home, ".env"), "Test attachment");
    assert.equal(request.state, "waiting");
    const approveFile = page.getByRole("button", { name: "Approve send with files" });
    await approveFile.waitFor();
    // A failed decision can be retried after a fresh poll still lists it.
    await page.route("**/api/confirm", route => route.fulfill({ status: 503 }), { times: 1 });
    const fullPoll = /\/api\/state(?:\?(?!check=).*)?$/;
    const stale = Promise.withResolvers(), fresh = Promise.withResolvers();
    let polls = 0;
    await page.route(fullPoll, async route => {
      await (++polls === 1 ? stale : fresh).promise;
      await route.continue();
    }, { times: 2 });
    try {
      await page.waitForRequest(fullPoll);
      const [failure] = await Promise.all([page.waitForResponse("**/api/confirm"), approveFile.click()]);
      await failure.finished();
      const next = page.waitForRequest(fullPoll);
      stale.resolve();
      await next;
      await page.locator("#outcome").getByText(/failed/).waitFor();
      assert.ok(await approveFile.isDisabled(), "old poll allowed a retry");
    } finally {
      stale.resolve();
      fresh.resolve();
    }
    await approveFile.click();
    await stream.getByText("Test attachment", { exact: true }).waitFor();
    assert.ok(inbox().some(m => m.request === request.request && m.state === "sent"));
    const received = inbox("observer").find(m => m.text === "Test attachment");
    assert.equal(received?.files?.[0]?.sha384, createHash("sha384").update(sample).digest("hex"));

    const trace = stream.locator(".msg").filter({ hasText: "Test attachment" }).getByRole("button", { name: "Trace" });
    const report = page.getByRole("dialog", { name: /^Message / });
    // Close a slow trace and open its thread. The late response must
    // leave the thread in place, including focus on its Close button.
    const traceRequest = await holdNext(page, "**/api/trace?*");
    await trace.click();
    await traceRequest.pending;
    assert.ok(await report.getByRole("status").isVisible(), "trace should open before the response");
    await page.keyboard.press("Escape");
    const thread = page.getByRole("dialog", { name: /^Thread / });
    await stream.locator(".msg").filter({ hasText: "Test attachment" }).getByRole("button", { name: "Thread" }).click();
    await thread.getByText("Test attachment", { exact: true }).waitFor();
    const late = page.waitForResponse("**/api/trace?*");
    traceRequest.release();
    await (await late).finished();
    await page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))));
    assert.ok(await thread.isVisible(), "late trace replaced the thread");
    assert.ok(await thread.getByRole("button", { name: "Close" }).evaluate(b => b === document.activeElement));

    const threadRefresh = thread.getByRole("button", { name: "Refresh" });
    const threadResponse = page.waitForResponse("**/api/thread?*");
    await threadRefresh.click();
    assert.ok((await threadResponse).ok());
    await thread.getByRole("status").filter({ hasText: /^Updated / }).waitFor();
    assert.ok(await threadRefresh.evaluate(b => b === document.activeElement));

    // An in-flight download can finish after the reader closes the thread.
    // Its progress callback must not reopen the dialog.
    const fileRequest = await holdNext(page, "**/api/file?*");
    await thread.getByRole("button", { name: "Download" }).click();
    await fileRequest.pending;
    await page.keyboard.press("Escape");
    const saved = page.waitForEvent("download");
    fileRequest.release();
    const download = await saved;
    assert.equal(await download.failure(), null);
    await download.delete();
    await stream.getByText("Download sent to the browser.", { exact: true }).waitFor();
    assert.equal(await thread.isVisible(), false, "download reopened a closed thread");

    await page.route("**/api/trace?*", route => route.fulfill({ status: 503 }), { times: 1 });
    await trace.click();
    const failedTrace = page.getByRole("dialog", { name: "Could not open message trace" });
    await failedTrace.getByRole("alert").waitFor();
    await failedTrace.getByRole("button", { name: "Refresh" }).click();
    await report.getByText("No read confirmation yet", { exact: true }).waitFor();
    await report.getByText("File details", { exact: true }).click();
    await report.getByText(received.files[0].sha384, { exact: true }).waitFor();
    const update = report.getByRole("button", { name: "Refresh" });
    const updateStatus = report.getByRole("status");
    await page.route("**/api/trace?*", route => route.fulfill({ status: 503 }), { times: 1 });
    await update.click();
    await updateStatus.filter({ hasText: "Showing previous result" }).waitFor();
    await report.getByText(received.files[0].sha384, { exact: true }).waitFor();
    await update.press("Enter");
    await updateStatus.filter({ hasText: /^Updated / }).waitFor();
    await report.getByText(received.files[0].sha384, { exact: true }).waitFor();
    assert.ok(await report.evaluate(el => el.scrollWidth <= el.clientWidth), "trace overflow");
    await report.getByRole("button", { name: "Close" }).click();
    assert.ok(json("inbox", "--as", "observer").entries.some(m => m.id === received.id));
    // Exercise the longest conflict list at both viewport widths.
    // The signed records behind this field are covered by the Go page test.
    const conflicts = ["a", "b", "c"].map(c => c.repeat(64));
    await page.route("**/api/trace?*", async route => {
      const response = await route.fetch();
      await route.fulfill({ response, json: { ...await response.json(), conflicting_ids: conflicts } });
    }, { times: 1 });
    await trace.click();
    await report.getByText("Read confirmed", { exact: true }).waitFor();
    await report.getByText(/Copy reports cannot tell/).waitFor();
    await report.getByText("Refused record IDs kept here", { exact: true }).click();
    for (const id of conflicts) await report.getByText(id, { exact: true }).waitFor();
    assert.ok(await report.evaluate(el => el.scrollWidth <= el.clientWidth), "conflicting IDs overflow");
    await report.getByRole("button", { name: "Close" }).click();

    send("--replaces", received.id, "Test attachment updated");
    await stream.getByText("Test attachment updated", { exact: true }).waitFor();
    await trace.click();
    await report.getByText("Latest edit unconfirmed", { exact: true }).waitFor();
    json("inbox", "--as", "observer");
    let refreshCount = 0;
    const countTrace = req => { if (new URL(req.url()).pathname === "/api/trace") refreshCount++; };
    page.on("request", countTrace);
    const refreshRequest = await holdNext(page, "**/api/trace?*");
    await update.click();
    try {
      await refreshRequest.pending;
      assert.ok(await update.isDisabled(), "duplicate refresh allowed");
      await update.press("Enter");
      await updateStatus.filter({ hasText: "Refreshing" }).waitFor();
      assert.ok(await report.getByText("Latest edit unconfirmed", { exact: true }).isVisible());
    } finally {
      refreshRequest.release();
    }
    await report.getByText("Latest edit confirmed", { exact: true }).waitFor();
    page.off("request", countTrace);
    assert.equal(refreshCount, 1, "duplicate refresh request");
    assert.ok(await update.evaluate(b => b === document.activeElement), "refresh lost focus");
    await report.getByRole("button", { name: "Close" }).click();

    await message.press("Enter");
    await stream.getByText(draft, { exact: true }).waitFor();
    assert.equal(inbox().filter(m => m.text === draft).length, 1);
    // A burst should neither move a keyboard reader nor consume unseen mail.
    const reply = stream.locator(".msg").filter({ hasText: draft }).getByRole("button", { name: "Reply" });
    await reply.focus();
    const burstLoaded = page.waitForResponse(r => new URL(r.url()).pathname === "/api/history");
    send("First update\n\n" + "Another paragraph.\n\n".repeat(80));
    const buried = send("Earlier update");
    send("Long update\n\n" + "Another paragraph.\n\n".repeat(80));
    const tail = send("Last item in burst.");
    const unread = (item = tail) => json("inbox", "--person", "--peek").entries.some(m => m.id === item.id);
    await stream.getByText("Last item in burst.", { exact: true }).waitFor();
    await burstLoaded;
    const inView = await reply.evaluate(button => {
      const bounds = button.closest("#stream").getBoundingClientRect();
      const rect = button.getBoundingClientRect();
      return document.activeElement === button && rect.top >= bounds.top && rect.bottom <= bounds.bottom;
    });
    assert.deepEqual({ inView, unread: unread() }, { inView: true, unread: true });
    await page.getByRole("button", { name: "Jump to latest" }).click();
    for (let i = 0; i < 40 && unread(); i++) await delay(150);
    assert.equal(unread(), false, "visible message stayed unread");
    const readTools = page.locator("#read-tools");
    const openReadTools = async () => {
      if (!(await readTools.evaluate(el => el.open))) await readTools.locator("summary").click();
    };
    await openReadTools();
    const jump = page.getByRole("button", { name: /Show first unread/ });
    // The first tall message may itself still be unread on a small screen.
    for (let i = 0; i < 6 && await jump.isVisible(); i++) {
      const previous = await jump.textContent();
      await jump.click();
      await page.waitForFunction(text => {
        const button = document.getElementById("unread");
        return button.hidden || button.textContent !== text;
      }, previous);
    }
    assert.equal(unread(buried), false, "jump skipped the earlier update");
    await jump.waitFor({ state: "hidden" });

    // Ask the real daemon for a one-message history window to exercise
    // inbox mail outside that window without posting 100 filler messages.
    await page.route("**/api/history?*", route => {
      const url = new URL(route.request().url());
      url.searchParams.set("limit", "1");
      return route.continue({ url: url.href });
    });
    const outside = send("Outside **history**");
    send("Newest update");
    await stream.getByText("Newest update", { exact: true }).waitFor();
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    await openReadTools();
    await jump.click();
    const dialog = page.getByRole("dialog", { name: "Unread message" });
    await dialog.locator("strong").filter({ hasText: "history" }).waitFor();
    await dialog.getByRole("button", { name: "Close" }).click();
    assert.ok(unread(outside), "opening a preview cleared unread mail");
    await openReadTools();
    await jump.click();
    await dialog.getByRole("button", { name: "Mark read" }).click();
    await dialog.waitFor({ state: "hidden" });
    assert.ok(await stream.evaluate(el => el === document.activeElement), "focus lost after reading the last item");
    assert.equal(unread(outside), false);
    await jump.waitFor({ state: "hidden" });

    const changing = send("Original wording");
    send("Later update");
    await stream.getByText("Later update", { exact: true }).waitFor();
    await openReadTools();
    await jump.click();
    await dialog.getByText("Original wording", { exact: true }).waitFor();
    send("--replaces", changing.id, "Updated wording");
    await dialog.getByRole("button", { name: "Mark read" }).click();
    await dialog.getByRole("status").filter({ hasText: "no longer unread" }).waitFor();
    assert.ok(await dialog.getByRole("button", { name: "Close" }).evaluate(b => b === document.activeElement));
    assert.ok(json("inbox", "--person", "--peek").entries.some(m => m.text === "Updated wording"),
      "an old preview cleared the replacement");
    await dialog.getByRole("button", { name: "Close" }).click();

    // A session can expire while the dialog is loading. Its error must
    // leave the sign-in instructions visible and keyboard accessible.
    await page.route("**/api/trace?*", route => route.fulfill({ status: 401, json: {} }), { times: 1 });
    await stream.locator(".msg").filter({ hasText: "Later update" }).getByRole("button", { name: "Trace" }).click();
    await page.locator("#authfail").waitFor();
    assert.equal(await page.getByRole("dialog").count(), 0, "dialog obscured sign-in instructions");
    assert.deepEqual(errors, []);
    // The CLI must also wake a person who closed the page.
    await page.close();
    const asked = checks => checks.filter(c => c.name.startsWith("waiting: "));
    assert.equal(asked(json("doctor", "--wait", "0")).length, 0);
    const waiting = promisify(execFile)(binary, ["doctor", "--wait", "10", "--json"], {
      cwd: home, env, timeout: 15000,
    });
    const [result, next] = await Promise.all([
      waiting,
      delay(250).then(() => send("--to", "human", "Which test should run next?")),
    ]);
    assert.ok(asked(JSON.parse(result.stdout)).some(c => c.name === "waiting: question" && c.info.includes(next.id)));
    console.log("browser-test: passed at " + width + "x" + height);
  } finally {
    try {
      await page.close();
    } finally {
      host.close();
    }
  }
}

async function main() {
  const browser = await chromium.launch({ channel: "chrome", chromiumSandbox: true });
  try {
    console.log("browser-test: Chrome " + browser.version());
    await updates(browser, 1440, 900, "width");
    await updates(browser, 390, 844, "height");
    await findInHistory(browser, 390, 844);
    await findInHistory(browser, 1440, 900);
    await pairing(browser, 1440, 900, "member", false);
    await pairing(browser, 390, 844, "admin", true);
    await exercise(browser, 1440, 900);
    await exercise(browser, 390, 844);
  } finally {
    await browser.close();
  }
}

main().catch(error => { console.error(error.stack); process.exitCode = 1; });
