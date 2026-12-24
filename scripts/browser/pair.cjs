// Two daemons pair over loopback; the person approves the joining machine here.
const assert = require("node:assert/strict");
const { createServer } = require("node:net");
const { machine, fits, reachable, shot, until } = require("./lib.cjs");

// A free loopback address for the listener.
async function loopback() {
  const server = createServer();
  await new Promise((ok, fail) => { server.once("error", fail); server.listen(0, "127.0.0.1", ok); });
  const address = "127.0.0.1:" + server.address().port;
  await new Promise(done => server.close(done));
  return address;
}

// The wide window admits a member without history, the narrow one an admin with it.
module.exports = async function pair(s) {
  const { size } = s;
  const [role, history] = size === "wide" ? ["member", false] : ["admin", true];
  const { page, host, ui } = s;
  const joiner = machine("beta");
  try {
    await host.terminal("net", "on", await loopback());
    await joiner.terminal("net", "on", "--outbound-only");
    const id = joiner.json("status").node;
    host.cli("room", "create", "design-review");
    const token = host.cli("invite", "design-review", "--" + role, ...(history ? ["--history"] : [])).match(/^a2p2:\S+$/m)?.[0];
    assert.ok(token, "no invite");
    await s.open();
    // A failed child's error holds its command line: keep the invite out of it.
    const joining = joiner.terminal("join", token).then(
      ({ stdout }) => stdout.includes("joined room") && stdout.includes(" as " + role + "."), () => false);
    const approve = ui.button("Approve " + role);
    await ui.updates.filter({ hasText: "(1)" }).waitFor();
    await ui.openUpdates();
    await approve.waitFor();
    const words = await ui.panel.innerText();
    assert.ok(words.includes(id.match(/.{4}/g).join(" ")), "the joiner's fingerprint");
    assert.match(words, new RegExp(`as an? ${role}, ${history ? "with" : "without"} earlier history`));
    await reachable(approve, "Approve");
    await reachable(ui.button("Decline request"), "Decline");
    await fits(page, "a join request");
    await shot(s, "16-join");
    await approve.click();
    await approve.waitFor({ state: "detached" });
    assert.ok(await joining, "the join did not end with the role of the invite");
    joiner.cli("send", "--as", "reviewer", "--room", "design-review", "Joined from the second machine.");
    if (size === "phone") await ui.closeUpdates();
    await ui.room("design-review");
    await ui.said("Joined from the second machine.").waitFor();
    await until("the room counts two machines", async () => (await page.getByText("2 machines").count()) > 0);
    await fits(page, "a shared room");
    await shot(s, "17-shared");
  } finally {
    joiner.close();
  }
};
