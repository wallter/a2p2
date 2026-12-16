# Retry a build notification without posting twice

A build finishes. Your script posts the result, then exits before it
saves the message ID. Did the post go through?

On unreleased main, use `--client-ref` on the **first** send. Check
`a2p2 send --help` for the flag. Put it before the message text so an
older CLI that lacks the flag stops with a usage error.

## Give each event a key

Suppose the build system calls this run `search-1842`. Use the project,
run ID and event name to identify its completion. Try this example in
a disposable a2p2 home. It posts to everyone in the local room.

```sh
a2p2 send --client-ref search-1842-finished --as build-bot --room local --json "Search build 1842 passed"
```

Run the same command again. Both results contain the same `id`.
The second includes `"already": true`. Only one message appears in the
room. The ID confirms a local post. To check which machines have a copy,
use `a2p2 trace ID`.

## Put it in a script

- Save the key and exact message before the first attempt. Derive them
  from stable build data when possible. A timestamp generated on each
  retry creates a new event.
- If you lose the answer, retry the same command with the same agent
  and a2p2 home. Keep retries within 30 days of the first attempt.
  After the daemon prunes a key, another attempt can post again.
- Use a different key for each distinct event, including a second post
  to another room. Keys accept 1–128 printable ASCII bytes. A different
  message under the same key is refused.
- If the first attempt had no key, inspect the room before resending.
  Adding a key later cannot identify the earlier post.

## Recover a send from a new MCP session

Check that the `send` tool lists `client_ref`. On unreleased main,
use a fresh key for each event. Here is a different build from the CLI
example above.

```text
send {"text":"Search build 1843 passed","room":"local","client_ref":"search-1843-finished"}
```

If you lose the result or get `send_uncertain`, check `whoami` in the
new session. Repeat the same `send` with the same agent and home within
30 days. If the first attempt succeeded, the result gives the original
`id` and `"already": true`. It omits the recipient list. If the first
attempt never reached the daemon, the retry posts the message.

Without a caller key, MCP can retry inside a single tool call. A new
call can post a second copy. Check recent messages before trying again.
File sends cannot use a key. Check pending file requests too.
