// written by a2p2 install; a2p2 uninstall removes it
// Mail wakes the session open in this terminal. a2p2 decides if and when, and
// prints one fixed line for each wake; this file only passes that line on.
import { spawn } from "node:child_process"
const BINARY = "A2P2_BINARY"

export default {
  id: "a2p2",
  setup(context) {
    const sessions = context.data.session
    const root = (id) => sessions.root(id) ?? id
    const open = () => {
      const at = context.ui.router.current()
      return at?.type === "session" ? root(at.sessionID) : undefined
    }
    let child, session
    const stop = () => {
      child?.kill()
      child = session = undefined
    }
    const listen = (id) => {
      if (child && session === id) return
      stop()
      const cwd = sessions.get(id)?.location?.directory ?? process.cwd()
      const mine = spawn(BINARY, ["hook", "--harness", "opencode", "--event", "Wake"], { cwd, stdio: ["pipe", "pipe", "ignore"] })
      child = mine
      session = id
      const gone = () => child === mine && stop()
      mine.on("error", gone)
      mine.on("exit", gone)
      mine.stdin.on("error", () => {})
      mine.stdin.end(JSON.stringify({ session_id: id, cwd }))
      mine.stdout.on("data", (line) => {
        if (child !== mine) return
        const text = String(line).trim()
        context.client.session.synthetic({ sessionID: id, text, description: "a2p2: mail" }).catch(() => {})
      })
    }
    // After the person stops a turn, nothing listens until the next one ends.
    const on = (event, then) =>
      context.data.on("session.execution." + event, (e) => {
        const id = e.data?.sessionID
        if (id && id === open()) then(id)
      })
    const off = [on("succeeded", listen), on("failed", listen), on("interrupted", stop)]
    const first = setTimeout(() => open() && listen(open()), 1500) // the screen is not set yet
    return () => {
      clearTimeout(first)
      off.forEach((f) => f())
      stop()
    }
  },
}
