// Runs a plugin with a stand-in for its harness. Usage: node drive.mjs KIND FILE
// The a2p2 it starts is a stand-in too (plugin_test.go): it prints a wake 0.2 s
// after it starts. Prints what the plugin said in each step.
const [kind, file] = process.argv.slice(2)
const plugin = (await import(file)).default
const wait = (ms) => new Promise((r) => setTimeout(r, ms))
const on = {}
const said = []
let busy = false, refuse = false, open = "s1"
const say = (x) => {
  if (refuse) throw new Error("refused")
  said.push(x)
}
let start, began, ended, finish
if (kind === "pi") {
  const ctx = { mode: "tui", cwd: process.cwd(), isIdle: () => !busy, sessionManager: { getSessionId: () => "s1" } }
  plugin({ on: (e, f) => (on[e] = f), sendMessage: (m, how) => say({ text: m.content, turn: how.triggerTurn, to: "s1" }) })
  start = () => on.session_start({}, ctx)
  began = () => on.agent_start?.({}, ctx)
  ended = (stopped) => on.agent_settled({ aborted: stopped }, ctx)
  finish = () => on.session_shutdown({}, ctx)
} else {
  finish = plugin.setup({
    data: {
      on: (e, f) => ((on[e] = f), () => delete on[e]),
      session: { root: (id) => id, get: () => ({ location: { directory: process.cwd() } }), status: () => (busy ? "running" : "idle") },
    },
    ui: { router: { current: () => ({ type: "session", sessionID: open }) } },
    client: { session: { synthetic: async (m) => say({ text: m.text, turn: true, to: m.sessionID }) } },
  })
  const event = (name) => on["session.execution." + name]?.({ data: { sessionID: open } })
  start = () => wait(1000)
  began = () => event("started")
  ended = (stopped) => event(stopped ? "interrupted" : "succeeded")
}
const turn = (stopped) => {
  busy = true
  began()
  busy = false
  ended(stopped)
}
const step = async (name, f) => {
  said.length = 0
  await f()
  await wait(700)
  console.log(JSON.stringify({ step: name, said }))
}
await step("start", start)
await step("turn ended", () => turn(false))
await step("stopped", () => turn(true))
await step("busy", async () => {
  turn(false)
  busy = true // the harness is busy before it says that a turn starts
  await wait(500)
  began()
})
await step("typed", () => turn(false))
await step("refused", async () => {
  refuse = true
  turn(false)
  await wait(500)
  refuse = false
})
if (kind === "opencode")
  await step("switched", async () => {
    turn(false)
    open = "s2" // the mail for s1 comes after this
    await wait(1000)
  })
await step("closed", finish)
