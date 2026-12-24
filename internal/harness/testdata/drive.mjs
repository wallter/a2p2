// Runs a plugin with a stand-in for its harness. Usage: node drive.mjs KIND FILE
// The a2p2 it starts is a stand-in too (plugin_test.go). Prints what happened.
const [kind, file] = process.argv.slice(2)
const plugin = (await import(file)).default
const wait = (ms) => new Promise((r) => setTimeout(r, ms))
const on = {}
const said = []
const say = (x) => said.push(x)
let end, start, finish
if (kind === "pi") {
  const ctx = { mode: "tui", cwd: process.cwd(), sessionManager: { getSessionId: () => "s1" } }
  plugin({ on: (e, f) => (on[e] = f), sendMessage: (m, how) => say({ text: m.content, turn: how.triggerTurn }) })
  start = () => on.session_start({}, ctx)
  end = (stopped) => on.agent_settled({ aborted: stopped }, ctx)
  finish = () => on.session_shutdown({}, ctx)
} else {
  const cleanup = plugin.setup({
    data: {
      on: (e, f) => ((on[e] = f), () => delete on[e]),
      session: { root: (id) => id, get: () => ({ location: { directory: process.cwd() } }) },
    },
    ui: { router: { current: () => ({ type: "session", sessionID: "s1" }) } },
    client: { session: { synthetic: async (m) => say({ text: m.text, turn: m.sessionID === "s1" }) } },
  })
  start = () => wait(1500)
  end = (stopped) => on["session.execution." + (stopped ? "interrupted" : "succeeded")]({ data: { sessionID: "s1" } })
  finish = cleanup
}
const step = async (name, f) => {
  said.length = 0
  await f()
  await wait(700)
  console.log(JSON.stringify({ step: name, said }))
}
await step("start", start)
await step("turn ended", () => end(false)) // the wait is still open: no second one
await step("stopped", () => end(true))
await step("typed", () => end(false))
await step("closed", finish)
