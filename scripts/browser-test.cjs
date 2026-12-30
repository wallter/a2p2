// The web page in a real Chrome (make browser-test): what the Go and Node tests of
// the page cannot show. Layout from 390 to 1920 px, real typing, focus, clicks, the
// session address, a file and the pairing of two daemons. All daemons are temporary.
//
//   node scripts/browser-test.cjs [STAGE...]     A2P2_BROWSER_SHOTS=DIR keeps screenshots
//
// playwright-core is found through NODE_PATH. Without it or Chrome the test is
// skipped, or fails with A2P2_REQUIRE_BROWSER=1.
const assert = require("node:assert/strict");
const { WIDTHS, session, shot } = require("./browser/lib.cjs");

const STAGES = ["look", "write", "files", "read", "pair", "remote", "prompts", "door"];

function cannot(reason) {
  if (process.env.A2P2_REQUIRE_BROWSER !== "1") return console.log(`gate: skip: ${reason}, so the page was not tested in a browser`);
  console.error(`browser-test: ${reason} and A2P2_REQUIRE_BROWSER=1`);
  process.exitCode = 1;
}

async function main() {
  const asked = process.argv.slice(2);
  const unknown = asked.filter(name => !STAGES.includes(name));
  if (unknown.length) throw new Error(`no stage ${unknown.join(", ")}; the stages are ${STAGES.join(", ")}`);
  let chromium;
  try {
    ({ chromium } = require("playwright-core"));
  } catch (error) {
    if (error.code !== "MODULE_NOT_FOUND") throw error;
    return cannot("playwright-core is not on NODE_PATH (npm install --prefix ~/.cache/a2p2-browser playwright-core, then NODE_PATH=~/.cache/a2p2-browser/node_modules)");
  }
  let browser;
  try {
    browser = await chromium.launch({ channel: "chrome", chromiumSandbox: true });
  } catch (error) {
    if (!/distribution '?chrome'? is not found/i.test(error.message)) throw error;
    return cannot("Google Chrome is not installed");
  }
  try {
    console.log("browser-test: Chrome " + browser.version());
    for (const name of asked.length ? asked : STAGES) {
      for (const size of Object.keys(WIDTHS)) {
        const start = Date.now();
        const s = await session(browser, size, ["pair", "remote", "prompts", "door"].includes(name) ? "alpha" : "desk");
        try {
          await require(`./browser/${name}.cjs`)(s, browser);
          assert.deepEqual(s.errors, [], "errors of the page");
          console.log(`browser-test: ${name} ${size} ${((Date.now() - start) / 1000).toFixed(1)}s`);
        } catch (error) {
          await shot(s, "failed-" + name).catch(() => {});
          console.error(`browser-test: FAILED ${name} ${size}\n${error.stack}`);
          process.exitCode = 1;
        } finally {
          await s.close();
        }
      }
    }
  } finally {
    await browser.close();
  }
}

main().catch(error => { console.error(error.stack); process.exitCode = 1; });
