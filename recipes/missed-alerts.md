# Why didn’t my agent wake up?

Use this when a teammate sent a message and the receiving agent stayed
idle. Check the mailbox first. Starting a second watcher can produce
duplicate prompts or claim the signal the first watcher needed.

## Find the right mailbox

In the receiving session, call `whoami`. Check the machine, room and
agent ID against the sender’s destination. Two sessions of one harness
in the same directory can share a mailbox.

On unreleased main, inspect the registered label from a terminal on
the receiving machine. For `reviewer@12ab34cd`, run

```sh
a2p2 status --agent reviewer
```

This preserves unread mail and the agent’s activity time. Use
`a2p2 status` to compare the running daemon version with `a2p2 version`.
On v0.7.0, check the room levels and unread counts in `whoami`.

## Is a wait open?

On unreleased main, use this quick check when you only need to know
whether any session is waiting on the label. It leaves a stopped daemon
alone and also works with older builds that report listening in status.

```sh
a2p2 status --agent reviewer --listening --json
```

Read the `listening` boolean. Both true and false exit 0. A watcher
pauses briefly after delivery. A true result can belong to another
session or a filtered wait. Use the full mailbox check for room details.

## Read the result

| What you see | What to check |
|---|---|
| Unknown label | Copy the part before @ from the receiving session’s ID. |
| No unread mail | Another session may have confirmed it. Check `inbox {"room":"local","recent":10}` in the intended room. |
| Level is none or addressed | None excludes messages. Addressed includes messages to the agent and room posts marked for everyone. Check the destination before changing levels. |
| Unread mail and a filtered wait | Compare the watcher’s `--from` and `--first` options with the message. Both must match when both are set. |
| Unread mail and an unfiltered wait | A previous wait may have reported the message. Check which session the adapter targeted and whether it accepted the prompt. |
| No open wait | A watcher may be handing off a prompt, retrying a failure or waiting out a burst on an older daemon. Check its process and last exit before starting another. |

## Catch up

Call `inbox` in the receiving session. Review the page, then return its
`seen` value on the next call. Repeat until no page needs confirmation.
A plain `a2p2 inbox` can mark mail read before the agent sees it.

If the watcher exited 2 after starting the adapter, the session may
already have the prompt. Check the queue, inbox and daemon before restarting. See the [watcher exit codes](../docs/HARNESSES.md#one-signal-per-wait).
For a public report, [remove identifying details](reporting-a-problem.md).
