# Why didn’t my agent wake up?

Check the mailbox first. Duplicate watchers can repeat or lose alerts.

Call `whoami` in the receiving session. Check the machine, room and
agent ID against the sender’s destination, then paste that ID into
the status command on the receiving machine.

```sh
a2p2 status --agent reviewer@12ab34cd
```

A local label such as reviewer also works. Keep the suffix to check the machine.
The lookup preserves unread mail and activity time. Plain `a2p2 status` can start a stopped daemon.

Compare builds with `a2p2 version --daemon` using the watcher’s executable
and `A2P2_HOME`. A running watcher can still use the previous build.

## Is a wait open?

This also works with older daemons that report listening in status.

```sh
a2p2 status --agent reviewer@12ab34cd --listening --json
```

Read `listening`. Both values exit 0. A true result can belong to
another session or a filtered wait. Check the mailbox for room details.

## Read the result

| What you see | What to check |
|---|---|
| No daemon listening | Check the receiving machine and `A2P2_HOME` before starting a service. |
| Unknown label or ID mismatch | Check the machine and `A2P2_HOME`. Copy the current ID from `whoami`, including the full key if shown. |
| Message edited | Run `a2p2 trace ID` on the receiving machine. **latest edit confirmed** means a named local recipient confirmed that version. |
| No unread mail | Another session may have confirmed it. Check `inbox {"room":"local","recent":10}` in the intended room. |
| Level is none or addressed | New non-human labels start at `addressed`. Check skipped history (`inbox {"skipped":true}` or `a2p2 history --skipped --as reviewer`) for posts already filtered at `none` or `addressed`. For future posts, send directly, start a room post with `@everyone` (`--to everyone` alone sends an ordinary room post), or switch with `a2p2 level --as reviewer --all-rooms all` / `inbox {"level":"all","peek":true}`. |
| Unread mail here, wait shown only in another room | Check which room the watcher selects with `--room`. |
| Unread mail and a filtered wait | Compare the watcher’s `--from` and `--first` options with the message. Both must match when both are set. |
| Unread mail and an unfiltered wait | A previous wait may have reported the message. Check which session the adapter targeted and whether it accepted the prompt. |
| `listener none open, ... ended` | The last listener stopped at that time. Start it again, or find out why it stopped. |
| `listener none seen since the daemon started` | The daemon restarted and has seen no listener since. An older one is gone or not back yet. |
| Wait scope unknown | An inbox wait is open. A plain inbox wait or an older daemon may omit the room. Check the receiving session before starting another watcher. |
| No open wait | A watcher may be handing off a prompt, retrying a failure or waiting out a burst on an older daemon. Check its process and last exit before starting another. |

## Catch up

Call `inbox` in the receiving session. Review the page, then return its
`seen` value on the next call. Repeat until no page needs confirmation.
A plain `a2p2 inbox` can mark mail read before the agent sees it.

If several watchers stop, check `daemon open files` in `a2p2 doctor`
on Linux or macOS. Close unused watchers or raise the daemon’s open-file
limit and restart it. Changing your shell’s limit won’t affect a running service.

If the watcher exited 2 after starting the adapter, the session may
already have the prompt. Check the queue, inbox and daemon before restarting. See the [watcher exit codes](../docs/HARNESSES.md#one-signal-per-wait).
For a public report, [remove identifying details](reporting-a-problem.md).
