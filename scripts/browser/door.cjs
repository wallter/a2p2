// The page of this computer on a phone: a local proxy does what Tailscale Serve
// does (ends HTTPS, keeps the Host, names the login). The code, the yes at the
// computer, this computer and another one, a restart, signing out, the end.
const assert = require("node:assert/strict");
const { execFileSync } = require("node:child_process");
const { mkdirSync, readFileSync } = require("node:fs");
const http = require("node:http");
const https = require("node:https");
const { join } = require("node:path");
const { WIDTHS, machine, fits, reachable, shot, until, openSessions, loopback } = require("./lib.cjs");

const LOGIN = "me@example.com";

async function serve(home) {
  const dir = join(home, "proxy"), key = join(dir, "key.pem"), cert = join(dir, "cert.pem");
  mkdirSync(dir, { recursive: true });
  execFileSync("openssl", ["req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "2", "-subj", "/CN=localhost", "-keyout", key, "-out", cert], { stdio: "ignore" });
  const o = { login: LOGIN, to: null };
  const server = https.createServer({ key: readFileSync(key), cert: readFileSync(cert) }, (req, res) => {
    const headers = { ...req.headers, "x-forwarded-for": "100.64.1.2" };
    for (const name of Object.keys(headers)) if (name.startsWith("tailscale-")) delete headers[name];
    if (o.login) headers["tailscale-user-login"] = o.login;
    const [host, port] = o.to.split(":");
    const out = http.request({ host, port, path: req.url, method: req.method, headers }, (back) => {
      res.writeHead(back.statusCode, back.headers);
      back.pipe(res);
    });
    out.on("error", () => { if (!res.headersSent) res.writeHead(502); res.end(); });
    req.pipe(out);
  });
  await new Promise(done => server.listen(0, "127.0.0.1", done));
  o.origin = "https://localhost:" + server.address().port;
  o.close = () => { server.closeAllConnections(); server.close(); };
  return o;
}

module.exports = async function door(s, browser) {
  const { host, size } = s;
  const there = machine("studio");
  const proxy = await serve(host.home);
  const context = await browser.newContext({ viewport: WIDTHS[size], colorScheme: "light", ignoreHTTPSErrors: true, hasTouch: size === "phone" });
  const page = await context.newPage();
  page.setDefaultTimeout(20000);
  page.on("pageerror", e => s.errors.push(e.message));
  page.on("dialog", d => d.accept());
  const phone = { ...s, page };
  try {
    openSessions(host.home);
    openSessions(there.home)("1", "busy");
    host.send("reviewer", "This is the computer with the door.");
    there.send("builder", "This is the studio.");
    await host.terminal("remote", "door", "on", "--origin", proxy.origin, "--owner", LOGIN);
    proxy.to = host.json("remote", "door").listen;

    proxy.login = "somebody@example.com";
    assert.equal((await page.goto(proxy.origin)).status(), 403);
    proxy.login = LOGIN;

    await page.goto(proxy.origin);
    const code = page.locator("#code");
    await code.waitFor();
    assert.match(await code.textContent(), /^[A-Z2-9]{3}-[A-Z2-9]{3}$/);
    await fits(page, "the code");
    await reachable(code, "the code");
    await shot(phone, "30-code");
    await page.reload(); // the same browser keeps its code
    await code.waitFor();
    await host.allowDevice(await code.textContent());

    // It goes on by itself, as the page of the computer with the door.
    const here = host.json("status").node;
    const list = page.getByRole("region", { name: "Sessions" });
    const at = who => list.getByRole("region", { name: new RegExp("^.?" + who) });
    const toRoom = async () => { if (size === "phone") await page.getByRole("button", { name: "Back to room" }).click(); };
    const said = text => page.getByRole("region", { name: "Room history" }).getByText(text, { exact: true });
    if (size === "phone") {
      await at("alpha").getByText("waiting: permission").waitFor();
      await list.getByText("1 waits for you.").waitFor();
      assert.doesNotMatch(await page.locator("body").innerText(), /this computer|new here/i);
      await fits(page, "the sessions through the door");
      await shot(phone, "45-door-sessions");
    }
    await toRoom();
    await said("This is the computer with the door.").waitFor();
    assert.equal(new URL(page.url()).search, "?computer=" + here);
    await fits(page, "the page through the door");
    await shot(phone, "31-page");
    assert.equal(await page.evaluate(() => document.cookie), "", "a script reads the cookie");

    const message = page.getByRole("textbox", { name: "Message", exact: true });
    const write = async (text) => {
      await message.fill(text);
      await page.getByRole("button", { name: /^Post/ }).click();
      await said(text).waitFor();
    };
    await write("Written on the phone");
    assert.equal(host.json("history", "--person").entries.filter(m => m.text === "Written on the phone").length, 1);

    // Both computers must allow it: this one the phone, the studio this one.
    await host.terminal("net", "on", await loopback());
    await there.terminal("net", "on", "--outbound-only");
    host.cli("room", "create", "design-review");
    const token = host.cli("invite", "design-review", "--member").match(/^a2p2:\S+$/m)?.[0];
    const joining = there.terminal("join", token).then(() => true, () => false);
    await until("the request to join", () => host.json("confirm").requests?.length === 1);
    await host.terminal("confirm", host.json("confirm").requests[0].id);
    assert.ok(await joining, "the join failed");
    await there.terminal("allow", "remote", "--computer", here, "--may", "see");
    await until("the studio can be used", () => host.json("remote", "--person").computers.some(c => c.state === "ready"));
    await page.getByRole("button", { name: /^Sessions/ }).click();
    const open = list.getByRole("button", { name: "Open studio" });
    await until("the studio is in the list", async () => {
      if (!await open.isVisible()) await page.getByRole("button", { name: "Look for computers again" }).click({ timeout: 500 }).catch(() => {});
      return open.isVisible();
    });
    await page.mouse.move(1, 1); // nothing fills in under a resting pointer
    await at("studio").getByText("fix-login").waitFor();
    assert.match(await at("studio").innerText(), /new here/);
    assert.equal(await list.getByRole("region").count(), 2);
    await fits(page, "both computers through the door");
    await shot(phone, "46-door-all");
    await open.click();
    await page.getByRole("region", { name: "Which computer" }).getByText("on studio").waitFor();
    if (size === "wide") await page.getByRole("button", { name: /^Sessions/ }).click();
    await at("alpha").getByText("waiting: permission").waitFor();
    assert.doesNotMatch(await list.innerText(), /new here|this computer/);
    assert.equal(await page.getByRole("button", { name: /^Back to (this|the)/ }).count(), 0);
    await page.getByRole("button", { name: "Back to room" }).click();
    await said("This is the studio.").waitFor();
    await page.getByRole("button", { name: /^Post/ }).waitFor({ state: "hidden" });
    await fits(page, "another computer through the door");
    await shot(phone, "32-studio");

    // The daemon starts again: a new token for the same cookie, nothing to do.
    await page.goto(proxy.origin); // the tab was at its sessions
    await page.getByRole("button", { name: "Back to room" }).click();
    await said("Written on the phone").waitFor();
    await message.fill("A draft over the restart");
    host.cli("stop");
    host.cli("status");
    await until("the door is open again", () => { const d = host.json("remote", "door"); return d.on && !d.fault; });
    await write("Written after the restart");

    // From a link on another site the browser leaves the cookie out at first.
    await page.goto("data:text/html,<a href='" + proxy.origin + "/'>a2p2</a>");
    await page.getByText("a2p2").click();
    await said("Written after the restart").waitFor();

    // Signed out on the phone: nothing stays in the browser.
    if (size === "phone") await page.getByRole("button", { name: "Rooms and agents" }).click();
    const out = page.getByRole("button", { name: "Sign out" });
    await reachable(out, "Sign out");
    await shot(phone, "33-sidebar");
    await out.click();
    await page.getByText("This device is signed out.").waitFor();
    assert.equal(await page.evaluate(() => localStorage.length + sessionStorage.length), 0);
    await shot(phone, "34-out");
    await page.goto(proxy.origin + "/?computer=" + here);
    await code.waitFor();
    assert.equal(host.json("remote", "door").devices, 0);

    // Stopped at the computer: the open page is out at its next question.
    await host.allowDevice(await code.textContent(), "--may", "see");
    await toRoom();
    await said("Written after the restart").waitFor();
    await host.terminal("allow", "stop");
    await code.waitFor();
    await fits(page, "after the stop");
  } finally {
    await context.close();
    proxy.close();
    there.close();
  }
};
