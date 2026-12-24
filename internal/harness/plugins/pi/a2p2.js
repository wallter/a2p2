// written by a2p2 install; a2p2 uninstall removes it
// Mail wakes this session while it is idle. a2p2 decides if and when, and prints
// one fixed line for each wake; this file passes that line on and answers true
// or false. Closing the pipe ends the wait.
import { spawn } from "node:child_process"
const BINARY = "A2P2_BINARY"

export default function (pi) {
  let end
  const stop = () => {
    end?.()
    end = undefined
  }
  const listen = (ctx) => {
    stop()
    if (ctx.mode !== "tui") return
    const cwd = ctx.cwd
    const child = spawn(BINARY, ["hook", "--harness", "pi", "--event", "Wake"], { cwd, stdio: ["pipe", "pipe", "ignore"] })
    let over = false, passing = false
    end = () => {
      over = true
      if (!passing) child.stdin.end()
    }
    child.on("error", () => {})
    child.stdin.on("error", () => {})
    child.stdin.write(JSON.stringify({ session_id: ctx.sessionManager.getSessionId(), cwd }) + "\n")
    child.stdout.on("data", async (line) => {
      // Pi is busy before agent_start already, and while it compacts.
      while (!over && !ctx.isIdle()) await new Promise((r) => setTimeout(r, 250))
      if (over) return
      let took = passing = true
      try {
        const content = String(line).trim()
        pi.sendMessage({ customType: "a2p2", content, display: true }, { triggerTurn: true, deliverAs: "followUp" })
      } catch {
        took = false
      }
      passing = false
      child.stdin.write(took + "\n")
      if (over) child.stdin.end()
    })
  }
  pi.on("session_start", (_, ctx) => listen(ctx))
  pi.on("agent_start", stop)
  // After the person stops a turn, nothing listens until the next one ends.
  pi.on("agent_settled", (event, ctx) => (event.aborted ? stop() : listen(ctx)))
  pi.on("session_shutdown", stop)
}
