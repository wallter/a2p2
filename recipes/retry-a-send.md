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

## Files and MCP calls

File sends cannot use `--client-ref`. Check the room and pending file
requests before trying again. MCP handles text retries within one tool
call. If it returns `send_uncertain`, check recent messages first.
Starting a new call can post another copy.
