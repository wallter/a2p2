// written by a2p2 install; a2p2 uninstall removes it
// Mail wakes the session open in this terminal while it is idle. a2p2 decides
// if and when, and prints one fixed line for each wake; this file passes that
// line on and answers true or false. Closing the pipe ends the wait.
import { spawn } from "node:child_process"
const BINARY = "A2P2_BINARY"
const LOOK = 1000 // OpenCode has no event for a change of the open session

function wait(input, idle, pass) {
  const child = spawn(BINARY, ["hook", "--harness", "opencode", "--event", "Wake"], { cwd: input.cwd, stdio: ["pipe", "pipe", "ignore"] })
  let over = false, passing = false
  child.on("error", () => {})
  child.stdin.on("error", () => {})
  child.stdin.write(JSON.stringify(input) + "\n")
  child.stdout.on("data", async (line) => {
    while (!over && !idle()) await new Promise((r) => setTimeout(r, LOOK / 4))
    if (over) return
    passing = true
    const took = await pass(String(line).trim()).then(() => true, () => false)
    passing = false
    child.stdin.write(took + "\n")
    if (over) child.stdin.end()
  })
  return () => {
    over = true
    if (!passing) child.stdin.end()
  }
}

export default {
  id: "a2p2",
  setup(context) {
    const sessions = context.data.session
    const stopped = new Set() // by the person: silent until their next turn ends
    let session, end
    const listen = (id) => {
      if (session === id) return
      end?.()
      end = undefined
      session = id
      if (!id) return
      const cwd = sessions.get(id)?.location?.directory ?? process.cwd()
      end = wait({ session_id: id, cwd }, () => idle() === id, (text) =>
        context.client.session.synthetic({ sessionID: id, text, description: "a2p2: mail" }))
    }
    const idle = () => { // the open session, if nothing runs in it
      const at = context.ui.router.current()
      const id = at?.type === "session" ? sessions.root(at.sessionID) ?? at.sessionID : undefined
      return id && !stopped.has(id) && sessions.status(id) !== "running" ? id : undefined
    }
    const on = (event, then) => context.data.on("session.execution." + event, (e) => then(e.data?.sessionID))
    const ended = (id) => {
      stopped.delete(id)
      listen(idle())
    }
    const off = [
      on("started", (id) => id === session && listen(undefined)),
      on("succeeded", ended),
      on("failed", ended),
      on("interrupted", (id) => {
        stopped.add(id)
        listen(idle())
      }),
    ]
    const look = setInterval(() => listen(idle()), LOOK)
    return () => {
      clearInterval(look)
      off.forEach((f) => f())
      listen(undefined)
    }
  },
}
