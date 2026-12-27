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
    openSessions(host.home)("1", "busy");
    there.within("2", "whoami", "--name", "worker");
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
    // Before that the list says "cannot be reached", and the page keeps an answer for 30 s.
    await until("the first message from there", () => host.json("status").peers?.some(p => p.node === far && p.last_heard));

    await s.open();
    await ui.said("This is the computer here.").waitFor();
    await ui.message.fill("A draft for this computer");
    const list = page.getByRole("region", { name: "Sessions" });
    const at = who => list.getByRole("region", { name: new RegExp("^.?" + who) });
    const choose = async () => {
      await ui.button(/^Sessions/).click();
      await at("alpha").getByText("fix-login").waitFor();
    };
    await choose();
    await list.getByText("Nothing waits for you.").waitFor();
    await list.getByText("Other computers (1)").click();
    await list.getByText(/has not let this computer in/).waitFor();
    await fits(page, "the list without a permission");
    await shot(s, "41-other-computers");

    // All computers at once; one that does not answer holds up nobody.
    await there.terminal("allow", "remote", "--machine", here);
    const slow = await hold(page, "**/api/remote/*/sessions");
    await until("the computer is in the list", async () => {
      if (!await at("studio").isVisible()) await ui.button("Look for computers again").click({ timeout: 500 }).catch(() => {});
      return at("studio").isVisible();
    });
    await slow.sent;
    assert.match(await at("studio").textContent(), /Asking…/);
    assert.equal(await at("alpha").getByText("fix-login").isVisible(), true);
    slow.release();
    await at("studio").getByText("waiting: permission").waitFor();
    await list.getByText(/^2 wait for you on .studio/).waitFor();
    await list.getByText(far).waitFor(); // new here: the whole id
    await fits(page, "all computers");
    await shot(s, "42-all-computers");

    // "Write" opens that computer with the box addressed.
    await at("studio").getByRole("button", { name: /^Write to worker/ }).click();
    await page.getByText("on " + name).first().waitFor();
    await focused(ui.message, "the message box there");
    assert.match(await ui.to.locator("option:checked").textContent(), /^worker@/);
    await page.getByRole("button", { name: "Back to this computer" }).click();
    if (size === "wide") {
      await ui.said("This is the computer here.").waitFor();
      await choose();
    }
    const open = list.getByRole("button", { name: "Open " + name });
    await open.focus();
    await page.keyboard.press("Enter");

    // Now at the other one, without this one's draft.
    const where = page.getByRole("region", { name: "Which computer" });
    await where.getByText("on " + name).waitFor();
    if (size === "phone") {
      await at("studio").getByText("waiting: permission").waitFor();
      assert.ok((await where.boundingBox()).height < 48, "the line at the top takes two lines");
      await fits(page, "a phone at another computer");
      await shot(s, "43-phone-first");
      await ui.button("Back to room").click();
    }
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

    await ui.button(/^Sessions/).click();
    await at("studio").getByText("fix-login").waitFor();
    await at("alpha").getByText("fix-login").waitFor();
    await fits(page, "the sessions there");
    await shot(s, "44-sessions-there");
    await ui.button("Back to room").click();

    // A draft here is not a draft there.
    await ui.message.fill("A draft for the studio");
    await where.getByRole("button", { name: "Back to this computer" }).click();
    await ui.toRoom();
    await ui.said("This is the computer here.").waitFor();
    assert.equal(await ui.message.inputValue(), "A draft for this computer");
    await where.getByText("This computer").first().waitFor();
    await shot(s, "26-back");
    await choose();
    await open.click();
    await ui.toRoom();
    await ui.row("Only once, please").waitFor();
    assert.equal(await ui.message.inputValue(), "A draft for the studio");

    await there.terminal("allow", "stop");
    await where.getByText(/Not reachable|no longer allows/).waitFor();
    assert.equal(await post.isDisabled(), true);
    assert.equal(await ui.message.inputValue(), "A draft for the studio");
    await fits(page, "after the end of the permission");
    await shot(s, "27-ended");
    await page.reload(); // nothing is filled yet: the whole sentence
    await where.getByText(/allowed this computer when it last answered/).waitFor();
    await reachable(where.getByRole("button", { name: "Back to this computer" }), "the way back");
    await fits(page, "a computer that cannot be opened");
    await shot(s, "28-empty");
  } finally {
    there.close();
  }
};
