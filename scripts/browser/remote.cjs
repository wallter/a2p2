// Another computer on the page: which one it is, reading, answering and writing
// there, a draft that stays with its computer, and the end of the permission.
const assert = require("node:assert/strict");
const { machine, fits, reachable, shot, until, focused, openSessions, loopback, hold } = require("./lib.cjs");

module.exports = async function remote(s) {
  const { page, host, ui, size } = s;
  const there = machine("studio-with-a-rather-long-name");
  const name = "studio-with-a-rather-long-name";
  try {
    openSessions(there.home);
    await host.terminal("net", "on", await loopback());
    await there.terminal("net", "on", "--outbound-only");
    host.cli("room", "create", "design-review");
    const token = host.cli("invite", "design-review", "--member").match(/^a2p2:\S+$/m)?.[0];
    const joining = there.terminal("join", token).then(() => true, () => false);
    await until("the request to join", () => host.json("confirm").requests?.length === 1);
    await host.terminal("confirm", host.json("confirm").requests[0].id);
    assert.ok(await joining, "the join failed");
    const here = host.json("status").node, far = there.json("status").node;
    const builder = there.send("builder", "The **build** is ready.\n\n| step | time |\n| --- | --- |\n| test | 3 s |");
    there.send("builder", "--to", "human", "--choice", "Run tests", "--choice", "Skip them", "What should happen next?");
    host.send("reviewer", "This is the computer here.");

    await s.open();
    await ui.said("This is the computer here.").waitFor();
    await ui.message.fill("A draft for this computer");
    const nav = ui.button("Rooms and agents"), list = ui.dialog("Computers");
    const choose = async () => {
      if (size === "phone") await nav.click();
      await ui.button("Computers").first().click();
      await list.waitFor();
    };
    await choose();
    await list.getByText(/^Cannot be opened \(1\)/).waitFor();
    await list.getByText(/cannot be reached/).waitFor();
    await fits(page, "the list without a permission");
    await shot(s, "20-computers-none");

    await there.terminal("allow", "remote", "--computer", here);
    const open = list.getByRole("button", { name: "Open " + name });
    await until("the computer can be opened", async () => {
      if (!await open.isVisible()) await ui.button("Look again").click({ timeout: 500 }).catch(() => {});
      return open.isVisible();
    });
    await list.getByText(far).waitFor(); // new here: the whole id
    await fits(page, "the list");
    await shot(s, "21-computers");
    await open.focus();
    await page.keyboard.press("Enter");

    // Now at the other one, without this one's draft.
    const where = page.getByRole("region", { name: "Which computer" });
    await where.getByText("You are on").waitFor();
    await ui.row("The build is ready.").waitFor();
    assert.equal(await ui.message.inputValue(), "");
    assert.equal(await ui.said("This is the computer here.").count(), 0);
    await ui.openUpdates();
    await fits(page, "another computer with Updates");
    await shot(s, "22-there-updates");
    const post = ui.button("Post on \u2068" + name + "\u2069");
    await reachable(post, "the send button");
    await reachable(ui.message, "the message box");
    await ui.button("Run tests").click();
    await until("the answer is there", () => there.inbox("builder").some(m => m.text === "Run tests"));
    await ui.closeUpdates();
    await fits(page, "another computer");

    // A lost answer, and the same words again: written once.
    await page.route("**/api/remote/*/send", async route => { await route.fetch(); await route.abort(); }, { times: 1 });
    await ui.message.fill("Only once, please");
    await page.keyboard.press("Enter");
    await page.getByText("Sending the same again writes it only once.").waitFor();
    await fits(page, "a send without an answer");
    await shot(s, "23-unconfirmed");
    await ui.message.focus();
    await page.keyboard.press("Enter");
    await page.getByText(/Its Trace shows later who read it/).waitFor();
    await until("the message is shown", async () => await ui.row("Only once, please").count() === 1);
    assert.equal(there.json("history", "--person").entries.filter(m => m.text === "Only once, please").length, 1);
    await shot(s, "24-sent");

    await ui.button("Room and machine details").click();
    await ui.dialog("Room and machine details").getByRole("button", { name: "Agents" }).click();
    await page.getByText("fix-login").waitFor();
    await fits(page, "the sessions there");
    await shot(s, "25-sessions");
    await ui.button("Close details").click();

    // A draft here is not a draft there.
    await ui.message.fill("A draft for the studio");
    await where.getByRole("button", { name: "Back to this computer" }).click();
    await ui.said("This is the computer here.").waitFor();
    assert.equal(await ui.message.inputValue(), "A draft for this computer");
    await where.getByText("This computer").first().waitFor();
    await shot(s, "26-back");
    await choose();
    await open.click();
    await ui.row("Only once, please").waitFor();
    assert.equal(await ui.message.inputValue(), "A draft for the studio");

    await there.terminal("allow", "stop");
    await where.getByText(/Not reachable|no longer allows/).waitFor();
    assert.equal(await post.isDisabled(), true);
    assert.equal(await ui.message.inputValue(), "A draft for the studio");
    await fits(page, "after the end of the permission");
    await shot(s, "27-ended");
    await page.reload(); // nothing is filled yet: the whole sentence
    await where.getByText(/cannot be reached|does not allow/).waitFor();
    await reachable(where.getByRole("button", { name: "Back to this computer" }), "the way back");
    await fits(page, "a computer that cannot be opened");
    await shot(s, "28-empty");
  } finally {
    there.close();
  }
};
