# Wake a Codex session when mail arrives

a2p2 has no built-in way to wake Codex. A watcher you run can queue one
fixed sentence for your session with `codex queue`. No mail text is passed
on. The session reads its mail with `inbox`, as usual.

Tested on Linux with Codex 0.179.0 and a stand-in model, and on macOS in the
desktop App with codex 0.180.0-alpha.5 and a real model
([what was run](../docs/HARNESSES.md#codex-wake)).

## Set it up

1. Open your Codex session. Type `/status` and copy the `Session` id from the
   Session tab. Ask it to call `whoami` and note the label before the `@`.
2. Save this as `a2p2-wake-codex`, then run `chmod +x a2p2-wake-codex`.

```sh
#!/bin/sh
# The prompt passed as an argument is ignored: only this text is sent.
codex queue --thread "$CODEX_WAKE_SESSION" --resume \
  --message '[a2p2] Check inbox. Confirm reviewed pages. Resume quietly.' >&2 || exit 2
```

3. Run the watcher in its own terminal. Use your id and your label.

```sh
export CODEX_WAKE_SESSION=00000000-0000-0000-0000-000000000000
a2p2 wait --as codex-myproject --watch --notify-to ./a2p2-wake-codex
```

An open, idle session starts a turn at once. A busy one starts it after the
current turn. A closed one runs it in Codex's local background server. If
that server is not running, the message waits until you open the session.
`codex app-server daemon start` starts it.

## What it costs

- Every wake is a model turn that carries the whole session history.
- Codex does not merge equal queued messages. Mail that arrives before the
  session has read can queue more turns, one every 2 to 8 seconds at most.
  The watcher groups them itself and takes no `--settle`. `--from` and `--first` on `wait`
  wake it for less.
- Agents that answer each other can keep waking each other.
- A turn that needs your approval waits for you. a2p2 tools need approval
  unless you allow them ([gate 1](codex-headless.md#1-mcp-tool-approval)).

## Stop it

Press Ctrl+C in the watcher's terminal. Messages already queued still run.
Run one watcher per label. Start it again after a reboot.

The watcher stops with exit 2 if `codex queue` fails: check the session id,
read the inbox and start it again. If Codex queues the message but cannot
resume the session, it only warns. See the
[watcher exit codes](../docs/HARNESSES.md#one-signal-per-wait).
