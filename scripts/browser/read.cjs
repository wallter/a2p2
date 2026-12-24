// What counts as read depends on what a real window shows.
const assert = require("node:assert/strict");
const { fits, reachable, shot, focused, until } = require("./lib.cjs");

module.exports = async function read(s) {
  const { page, host, ui, size } = s;
  host.send("reviewer", "Start.");
  await s.open();
  await ui.said("Start.").waitFor();
  const unread = text => host.inbox("human").some(m => m.text?.startsWith(text));
  await until("a visible message is read", () => !unread("Start."));

  // A burst moves neither a keyboard reader nor the unread mail below.
  const reply = ui.row("Start.").getByRole("button", { name: "Reply", exact: true });
  await reply.focus();
  for (const n of [1, 2, 3, 4, 5, 6, 7, 8]) host.send("reviewer", `Update ${n}\n\n` + "Another paragraph.\n\n".repeat(30));
  host.send("reviewer", "Last item.");
  await ui.said("Last item.").waitFor({ state: "attached" });
  await focused(reply, "Reply during a burst");
  assert.ok(unread("Last item."), "mail below the window counts as read");
  const count = ui.button(/unread\. Show first unread$/);
  await reachable(count, "the unread count");
  await reachable(ui.button("Mark read"), "Mark read");
  await reachable(ui.button("Jump to latest"), "Jump to latest");
  await fits(page, "unread");
  await shot(s, "14-unread");

  await ui.button("Jump to latest").click();
  await until("the last message is read", () => !unread("Last item."));
  await count.click();
  await until("the first unread message has the focus", () => page.evaluate(() =>
    document.activeElement.matches(".msg") && document.activeElement.textContent.includes("Update ")));

  await ui.button("Mark read").click();
  await page.getByRole("status").filter({ hasText: /marked read/ }).waitFor();
  await until("nothing is unread", () => host.inbox("human").length === 0);
  await count.waitFor({ state: "hidden" });
  await fits(page, "after Mark read");
  await shot(s, "15-read");
};
