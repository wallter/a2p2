// written by a2p2 install; a2p2 uninstall removes it
// Mail wakes this session. a2p2 decides if and when, and prints one fixed line
// for each wake; this file only passes that line on.
import { spawn } from "node:child_process"
const BINARY = "A2P2_BINARY"

export default function (pi) {
  let child
  const stop = () => {
    child?.kill()
    child = undefined
  }
  const listen = (ctx) => {
    if (child || ctx.mode !== "tui") return
    const cwd = ctx.cwd
    const mine = spawn(BINARY, ["hook", "--harness", "pi", "--event", "Wake"], { cwd, stdio: ["pipe", "pipe", "ignore"] })
    child = mine
    const gone = () => child === mine && stop()
    mine.on("error", gone)
    mine.on("exit", gone)
    mine.stdin.on("error", () => {})
    mine.stdin.end(JSON.stringify({ session_id: ctx.sessionManager.getSessionId(), cwd }))
    mine.stdout.on("data", (line) => {
      if (child !== mine) return
      const content = String(line).trim()
      pi.sendMessage({ customType: "a2p2", content, display: true }, { triggerTurn: true, deliverAs: "steer" })
    })
  }
  pi.on("session_start", (_, ctx) => {
    stop()
    listen(ctx)
  })
  // After the person stops a turn, nothing listens until the next one ends.
  pi.on("agent_settled", (event, ctx) => (event.aborted ? stop() : listen(ctx)))
  pi.on("session_shutdown", stop)
}
