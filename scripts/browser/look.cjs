// What a first look shows: every section filled, at this width, light and dark.
const assert = require("node:assert/strict");
const { WIDTHS, fits, reachable, shot, focused, until, openSessions } = require("./lib.cjs");

const LONG = "Release notes\n\n" + "A paragraph of the plan.\n\n".repeat(20) +
  "```text\n" + "prefix ".repeat(40) + "target phrase\n```";

module.exports = async function look(s) {
  const { page, host, ui, size } = s;
  const sessionIs = openSessions(host.home);
  host.within("2", "whoami", "--name", "worker");
  host.cli("room", "create", "a-room-with-a-rather-long-name-for-the-sidebar");
  host.send("reviewer", "The **build** is ready.\n\n| step | time |\n| --- | --- |\n| test | 3 s |");
  host.send("builder-with-a-very-long-agent-label-that-goes-on", LONG);
  const first = host.send("reviewer", "Started the second pass.");
  host.send("reviewer", "--reply-to", first.id, "--to", "human", "Review notes are attached.");
  host.send("reviewer", "--to", "human", "--choice", "Run tests", "--choice", "Skip them", "What should happen next?");
  await s.open(false);
  await sessions(s, sessionIs);
  await ui.said("Started the second pass.").waitFor();
  await ui.row("What should happen next?").getByText("Choices: Run tests, Skip them").waitFor();
  await ui.openUpdates();
  const choice = ui.button("Run tests");
  await reachable(choice, "a choice of the question");
  await reachable(ui.message, "the message box beside an open question");
  await reachable(ui.button("Post to room"), "the send button");
  await ui.panel.getByText(/^For you/).click();
  await ui.panel.getByText("Review notes are attached.").waitFor();
  await fits(page, "Updates open");
  await shot(s, "1-updates");
  if (size === "wide") {
    for (const width of [768, 1024]) {
      await page.setViewportSize({ width, height: 900 });
      await fits(page, "Updates at " + width);
      await shot({ page, size: width }, "1-updates");
    }
    await page.setViewportSize(WIDTHS.wide);
  }

  await ui.button("Collapse updates").click();
  await focused(ui.updates, "the Updates button");
  assert.equal(await ui.panel.isVisible(), false);
  for (const [what, control] of Object.entries({
    "Updates": ui.updates, "Find": ui.button("Find messages"), "Sessions": ui.button(/^Sessions/),
    "Details": ui.button("Room and machine details"), "message box": ui.message,
  })) await reachable(control, what);
  await fits(page, "conversation");
  await shot(s, "2-conversation");

  if (size === "wide") {
    for (const width of [768, 1024, 1920]) {
      await page.setViewportSize({ width, height: 900 });
      await fits(page, "conversation at " + width);
      await reachable(ui.message, "message box at " + width);
      await shot({ page, size: width }, "2-conversation");
    }
    await page.setViewportSize(WIDTHS.wide);
  }

  // Find shows the match, also far to the right inside a code block.
  await ui.button("Find messages").click();
  const query = page.getByRole("searchbox", { name: "Find in this room" });
  await query.pressSequentially("target phrase");
  await page.getByRole("status").filter({ hasText: "1 of 1" }).waitFor();
  await until("the match is scrolled into view", () => page.evaluate(() => {
    const range = [...CSS.highlights.get("found")][0], hit = range.getBoundingClientRect();
    const box = range.startContainer.parentElement.closest("pre").getBoundingClientRect();
    return hit.left >= box.left - 1 && hit.right <= box.right + 1 && hit.top >= 0 && hit.bottom <= innerHeight;
  }));
  await fits(page, "find");
  await shot(s, "3-find");
  await page.keyboard.press("Escape");
  assert.equal(await query.isVisible(), false);

  await ui.button("Room and machine details").click();
  const details = ui.dialog("Room and machine details");
  for (const tab of ["Machines", "Agents", "Room"]) {
    await details.getByRole("button", { name: tab, exact: true }).click();
    await fits(page, "details, " + tab);
    await shot(s, "4-details-" + tab.toLowerCase());
  }
  await page.keyboard.press("Escape");
  await focused(ui.button("Room and machine details"), "Details after its dialog");

  if (size === "phone") {
    await ui.button("Rooms and agents").click();
    await focused(ui.button("Back to conversation"), "the drawer");
    await fits(page, "rooms");
    await shot(s, "5-rooms");
    await roomsFirst(page);
    await ui.button("Back to conversation").click();
    await focused(ui.button("Rooms and agents"), "the menu button");
  } else {
    await fits(page, "sidebar");
    await roomsFirst(page);
  }

  // The person's own theme outlives the system's.
  if (size === "phone") await ui.button("Rooms and agents").click();
  await ui.button("Switch to dark mode").click();
  await page.reload();
  await page.locator("body[data-theme=dark]").waitFor();
};

async function roomsFirst(page) {
  const rooms = await page.locator(".directory > nav").boundingBox();
  const agents = await page.locator("#roster").boundingBox();
  assert.ok(rooms.height > 0 && rooms.y + rooms.height <= agents.y, "rooms above agents");

  const room = page.locator("#rooms .room-choice").filter({ hasText: "a-room-with-a-rather-long-name" });
  const hide = page.getByRole("button", { name: /^Hide .*a-room-with-a-rather-long-name/ });
  await room.press("ArrowRight");
  await focused(hide, "Hide beside the long room name");
  await reachable(hide, "Hide room");
  const label = await room.boundingBox(), action = await hide.boundingBox();
  assert.ok(label.x + label.width <= action.x + .5, "Hide has its own space beside the name");
  assert.ok(action.width >= 32 && action.height >= 32, "Hide has a full button target");
  await hide.press("ArrowLeft");
  await focused(room, "back to the room");
  await hide.click();
  await page.locator("#archive-title").click();
  const show = page.getByRole("button", { name: /^Show .*a-room-with-a-rather-long-name/ });
  await reachable(show, "Show hidden room");
  await show.click();
  await room.waitFor();
}

// The sessions: first on a phone, one click away elsewhere. Who waits comes first;
// a change moves nothing under the pointer.
async function sessions({ page, host, ui, size, ...s }, sessionIs) {
  const list = page.getByRole("region", { name: "Sessions" }), items = list.getByRole("listitem");
  if (size === "wide") await ui.button(/^Sessions/).click();
  const first = items.first(), working = items.filter({ hasText: "a-session-name" });
  await first.getByText("waiting: permission").waitFor();
  await list.getByText("2 wait for you.").waitFor(); // it and the question in Updates
  assert.match(await page.title(), /^\(2\) /);
  assert.match(await first.textContent(), /Answer in the session itself, at .desk.*tell it: take a name with a2p2 whoami/s);
  await fits(page, "the sessions");
  await reachable(working.getByRole("button", { name: /^Write to worker/ }), "Write");
  await reachable(ui.button("Back to room"), "the way to the room");
  await shot({ page, size }, "40-sessions");
  if (size === "wide") {
    await page.setViewportSize({ width: 1920, height: 1080 });
    const box = await page.locator("#sessions").boundingBox();
    const list = await page.locator("#computers").boundingBox();
    assert.ok(Math.abs(list.x * 2 + list.width - box.x * 2 - box.width) <= 2, "sessions centred");
    await shot({ page, size: 1920 }, "40-sessions");
    await page.setViewportSize(WIDTHS.wide);
  }
  await first.getByRole("button", { name: /^Folder/ }).click();
  await first.getByText("/home/someone/projects/").waitFor();
  await fits(page, "a whole folder");

  // The other one stops for a question while the pointer is over the list.
  const write = working.getByRole("button", { name: /^Write/ });
  await write.hover();
  const at = await write.boundingBox();
  sessionIs("2", "waiting", "a question");
  sessionIs("1", "busy");
  await list.getByText("waiting: question").waitFor();
  await list.getByText("working", { exact: true }).waitFor();
  assert.deepEqual(await write.boundingBox(), at, "the button moved away under the pointer");
  await page.mouse.move(1, 1);
  await first.getByText("waiting: question").waitFor();
  sessionIs("1", "waiting", "permission prompt");
  sessionIs("2", "busy");
  await write.click();
  await focused(ui.message, "the message box");
  assert.match(await ui.to.locator("option:checked").textContent(), /^worker@/);
  assert.equal(await list.isVisible(), false);
  await ui.to.selectOption("");
}
