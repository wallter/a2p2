// What a first look shows: every section filled, at this width, light and dark.
const assert = require("node:assert/strict");
const { mkdirSync, writeFileSync } = require("node:fs");
const { join } = require("node:path");
const { fits, reachable, shot, focused, until } = require("./lib.cjs");

const LONG = "Release notes\n\n" + "A paragraph of the plan.\n\n".repeat(20) +
  "```text\n" + "prefix ".repeat(40) + "target phrase\n```";

// A stand-in for Claude Code with two open sessions, where its installer puts it.
function openSessions(home) {
  const at = { kind: "interactive", startedAt: Date.now() - 7200e3 };
  const list = [
    { ...at, sessionId: "1", name: "fix-login", cwd: "/home/someone/projects/" + "a-long-folder-name/".repeat(5), status: "waiting", waitingFor: "permission prompt" },
    { ...at, sessionId: "2", name: "a-session-name-without-any-place-to-break-".repeat(3), cwd: "/srv/app", status: "busy" },
  ];
  mkdirSync(join(home, ".claude"));
  mkdirSync(join(home, ".local/bin"), { recursive: true });
  writeFileSync(join(home, ".local/bin/claude"), `#!/bin/sh\ncat <<'END'\n${JSON.stringify(list)}\nEND\n`, { mode: 0o700 });
}

module.exports = async function look(s) {
  const { page, host, ui, size } = s;
  openSessions(host.home);
  host.cli("room", "create", "a-room-with-a-rather-long-name-for-the-sidebar");
  host.send("reviewer", "The **build** is ready.\n\n| step | time |\n| --- | --- |\n| test | 3 s |");
  host.send("builder-with-a-very-long-agent-label-that-goes-on", LONG);
  const first = host.send("reviewer", "Started the second pass.");
  host.send("reviewer", "--reply-to", first.id, "--to", "human", "Review notes are attached.");
  host.send("reviewer", "--to", "human", "--choice", "Run tests", "--choice", "Skip them", "What should happen next?");
  await s.open();
  await ui.said("Started the second pass.").waitFor();
  await ui.openUpdates();
  const choice = ui.button("Run tests");
  await reachable(choice, "a choice of the question");
  await reachable(ui.message, "the message box beside an open question");
  await reachable(ui.button("Post to room"), "the send button");
  await ui.panel.getByText(/^For you/).click();
  await ui.panel.getByText("Review notes are attached.").waitFor();
  await fits(page, "Updates open");
  await shot(s, "1-updates");

  await ui.button("Collapse updates").click();
  await focused(ui.updates, "the Updates button");
  assert.equal(await ui.panel.isVisible(), false);
  for (const [what, control] of Object.entries({
    "Updates": ui.updates, "Find": ui.button("Find messages"), "theme": ui.button(/^Switch to /),
    "Details": ui.button("Room and machine details"), "message box": ui.message,
  })) await reachable(control, what);
  await fits(page, "conversation");
  await shot(s, "2-conversation");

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
    if (tab === "Agents") {
      const open = details.getByRole("list", { name: "Open sessions" }).getByRole("listitem");
      await open.filter({ hasText: "waiting: permission" }).filter({ hasText: "fix-login" }).waitFor();
      assert.equal(await open.count(), 2);
    }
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
    await ui.button("Back to conversation").click();
    await focused(ui.button("Rooms and agents"), "the menu button");
  } else {
    await fits(page, "sidebar");
  }

  // The person's own theme outlives the system's.
  await ui.button("Switch to dark mode").click();
  await page.reload();
  await ui.said("Started the second pass.").waitFor();
  assert.equal(await ui.button("Switch to light mode").isVisible(), true);
};
