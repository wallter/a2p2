// Real typing and the keyboard: send, answer, keep drafts, and the session address.
const assert = require("node:assert/strict");
const { fits, reachable, shot, focused, until } = require("./lib.cjs");

module.exports = async function write(s, browser) {
  const { page, host, ui, size } = s;
  const agent = "r".repeat(56);
  host.inbox(agent);
  host.cli("level", "--as", "reviewer", "--room", "local", "all");
  host.cli("room", "create", "quiet");
  host.send("reviewer", "Ready.");

  // The address works once and leaves the address bar. Opened a second time, it
  // also ends the session of the first; a fresh one pasted into the tab works.
  const link = () => host.cli("ui", "--print", "--person");
  const address = link();
  const visit = (tab, url) => tab.goto(url).catch(() => { throw new Error("could not open the test page"); });
  await visit(page, address);
  await ui.toRoom();
  await ui.said("Ready.").waitFor();
  assert.equal(new URL(page.url()).hash, "", "the code stayed in the address bar");
  await page.reload();
  await ui.said("Ready.").waitFor();
  const other = await browser.newContext();
  const second = await other.newPage();
  await visit(second, address);
  await second.getByText("this link was used already").waitFor();
  await other.close();
  await page.getByText("This tab is signed out").waitFor();
  await shot(s, "0-signed-out");
  await visit(page, link());
  await ui.said("Ready.").waitFor();

  const ready = ui.row("Ready.");
  const delivery = ready.getByRole("button", { name: "Check delivery and handled reports" });
  const [indicatorBox, timeBox] = [await delivery.boundingBox(), await ready.locator(".time").boundingBox()];
  assert.ok(indicatorBox.x + indicatorBox.width <= timeBox.x, "delivery indicator belongs to the left of the time");
  await delivery.click();
  const trace = ui.dialog(/^Message /);
  await trace.getByRole("heading", { name: "Handled", exact: true }).waitFor();
  await trace.getByRole("button", { name: "Close" }).click();

  await ui.message.pressSequentially("First line");
  await page.keyboard.press("Shift+Enter");
  await page.keyboard.type("second line");
  assert.equal(await ui.message.inputValue(), "First line\nsecond line");
  await page.keyboard.press("Enter");
  await until("the message is sent", () => host.inbox("reviewer").some(m => m.text === "First line\nsecond line"));
  await until("the box is empty", async () => await ui.message.inputValue() === "");
  await focused(ui.message, "the message box after a send");
  await ui.row("First line").getByRole("button", { name: "Saved on this machine. Check delivery and handled reports" }).waitFor();

  // A long address stays on the row of the send button and is readable below.
  const long = await ui.to.locator("option").filter({ hasText: agent }).textContent();
  await ui.to.selectOption({ label: long });
  const send = ui.button("Send to " + long);
  const [a, b] = [await ui.to.boundingBox(), await send.boundingBox()];
  assert.ok(a.y < b.y + b.height && b.y < a.y + a.height, "a long recipient pushed Send off its row");
  await reachable(send, "Send with a long recipient");
  await fits(page, "long recipient");
  await shot(s, "6-recipient");
  await ui.to.selectOption({ value: "" });

  // Names after @ are offered and picked with the keyboard.
  await ui.message.pressSequentially("@revi");
  await page.getByRole("option", { name: /^@reviewer / }).first().waitFor();
  await shot(s, "7-mention");
  await page.keyboard.press("Enter");
  await until("the name is completed", async () => (await ui.message.inputValue()).startsWith("@reviewer"));
  await ui.message.fill("");

  // Insert a name in front of a word without replacing the existing text.
  await ui.message.fill("Please review");
  await ui.message.evaluate(el => el.setSelectionRange(0, 0));
  await ui.message.pressSequentially("@revi");
  await page.getByRole("option", { name: /^@reviewer / }).first().waitFor({ timeout: 3000 });
  await page.keyboard.press("Tab");
  assert.match(await ui.message.inputValue(), /^@reviewer(?:@[a-f0-9]+)? Please review$/);
  await ui.message.fill("");

  // A question arrives while something is being written.
  await ui.message.pressSequentially("Keep my draft");
  const question = host.send("reviewer", "--to", "human", "--choice", "Run tests", "What next?");
  host.send("reviewer", "--to", "human", "--choice", "Stop", "And after that?");
  await ui.updates.filter({ hasText: "(2)" }).waitFor();
  await focused(ui.message, "the message box when a question arrives");
  await ui.openUpdates();
  await ui.button("Run tests").waitFor();
  await reachable(ui.message, "the message box under a question");
  await shot(s, "8-questions");
  await ui.button("Run tests").click();
  await ui.button("Run tests").waitFor({ state: "detached" });
  await until("the answer is a reply", () => host.inbox("reviewer").some(m => m.text === "Run tests" && m.parent === question.id));
  const answer = ui.panel.getByRole("textbox", { name: /^Reply to / });
  await answer.pressSequentially("Then release");
  await page.keyboard.press("Enter");
  await answer.waitFor({ state: "detached" });
  await until("the typed answer is sent", () => host.inbox("reviewer").some(m => m.text === "Then release"));
  assert.equal(await ui.message.inputValue(), "Keep my draft");
  if (size === "phone") await ui.closeUpdates();

  // A draft and a reply stay with their room, and outlive a reload.
  await ui.room("quiet");
  await until("an empty box in the other room", async () => await ui.message.inputValue() === "");
  await ui.room("local");
  await until("the draft is back", async () => await ui.message.inputValue() === "Keep my draft");
  await page.reload();
  await until("the draft after a reload", async () => await ui.message.inputValue() === "Keep my draft");
  await ui.row("Ready.").getByRole("button", { name: "Reply", exact: true }).click();
  await focused(ui.message, "the message box after Reply");
  await reachable(ui.button("Cancel reply"), "Cancel reply");
  await shot(s, "9-reply");
  await ui.button("Cancel reply").click();
  await focused(ui.message, "the message box after Cancel reply");

  // While a2p2 is stopped nothing is sent and the text stays.
  host.cli("stop");
  await page.getByRole("status").filter({ hasText: "not answering" }).waitFor();
  await page.keyboard.press("Enter");
  await page.getByRole("alert").filter({ hasText: "your text is kept" }).waitFor();
  assert.equal(await ui.message.inputValue(), "Keep my draft");
  await fits(page, "stopped");
  await shot(s, "10-stopped");
};
