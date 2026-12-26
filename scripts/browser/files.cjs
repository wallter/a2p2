// A send with a file: approved here, downloaded, and read in its thread and trace.
const assert = require("node:assert/strict");
const { createHash } = require("node:crypto");
const { writeFileSync, readFileSync } = require("node:fs");
const { join } = require("node:path");
const { fits, reachable, shot, focused, hold, until } = require("./lib.cjs");

module.exports = async function files(s) {
  const { page, host, ui, size } = s;
  host.inbox("observer");
  const sample = "SAMPLE=blue\n";
  const path = join(host.home, ".env");
  writeFileSync(path, sample);
  const request = host.send("reviewer", "--to", "observer", "--file", path, "Test attachment");
  assert.equal(request.state, "waiting");
  await s.open();
  await ui.openUpdates();
  const approve = ui.button("Approve send with files");
  await approve.waitFor();
  await ui.panel.getByText("Details", { exact: true }).click();
  await reachable(approve, "Approve");
  await reachable(ui.button("Decline request"), "Decline");
  await fits(page, "a request");
  await shot(s, "11-request");

  // Polling draws the panel again and leaves the focus where it is.
  await approve.focus();
  host.send("reviewer", "--to", "human", "--choice", "Yes", "Is it safe?");
  await ui.panel.getByText("Is it safe?").waitFor();
  await focused(approve, "Approve after a poll");
  await page.keyboard.press("Enter");
  await approve.waitFor({ state: "detached" });
  if (size === "phone") await ui.closeUpdates();
  await ui.said("Test attachment").waitFor();
  const [received] = host.inbox("observer");
  assert.equal(received.files[0].sha384, createHash("sha384").update(sample).digest("hex"));

  const row = ui.row("Test attachment");
  const thread = ui.dialog(/^Thread /), trace = ui.dialog(/^Message /);
  // A late answer of a closed dialog leaves the next one alone.
  const slow = await hold(page, "**/api/trace?*");
  await row.getByRole("button", { name: "Trace", exact: true }).click();
  await slow.sent;
  await page.keyboard.press("Escape");
  await row.getByRole("button", { name: "Thread", exact: true }).click();
  await thread.getByText("Test attachment", { exact: true }).waitFor();
  const late = page.waitForResponse("**/api/trace?*");
  slow.release();
  await (await late).finished();
  await focused(thread.getByRole("button", { name: "Close" }), "Close of the thread");
  await Promise.all([page.waitForResponse("**/api/thread?*"), thread.getByRole("button", { name: "Refresh" }).click()]);
  await focused(thread.getByRole("button", { name: "Refresh" }), "Refresh");

  const [download] = await Promise.all([
    page.waitForEvent("download"),
    thread.getByRole("button", { name: /^Download/ }).click(),
  ]);
  assert.equal(readFileSync(await download.path(), "utf8"), sample);
  await fits(page, "thread");
  await shot(s, "12-thread");
  await page.keyboard.press("Escape");
  await focused(row.getByRole("button", { name: "Thread", exact: true }), "Thread after its dialog");

  await row.getByRole("button", { name: "Trace", exact: true }).click();
  await focused(trace.getByRole("button", { name: "Close" }), "Close of the trace");
  await trace.getByText("File details", { exact: true }).click();
  await trace.getByText(received.files[0].sha384).waitFor();
  await fits(page, "trace");
  await shot(s, "13-trace");
  await trace.getByRole("button", { name: "Close" }).click();
  await focused(row.getByRole("button", { name: "Trace", exact: true }), "Trace after its dialog");
  await until("the dialog is gone", async () => await page.getByRole("dialog").count() === 0);
};
