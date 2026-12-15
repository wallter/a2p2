# Get an alert with the console closed

For the person running a2p2. Use this when an agent has a question or
a file needs your decision and you want to keep working in a terminal.

## Wait once

Run this in your terminal. It returns immediately if anything needs
attention, otherwise it waits up to two minutes.

```sh
a2p2 alerts --wait 120
```

Read the result locally. It can include a question, a pending request or
a problem with the room. Open `a2p2 ui` to review the details. Answering
a question sends a message. Approving a file request sends the file.

## Keep message text out of a notification

For a generic terminal bell and a fixed line, use Bash with jq installed.

```sh
set -o pipefail
a2p2 alerts --wait 120 --json | jq -r 'if (.alerts | length) > 0 then "\u0007Check a2p2" else "No alerts." end'
```

The bell depends on your terminal settings. The command reports the
current list and leaves it intact. Review outstanding alerts before
running it again. A loop that immediately repeats the command can ring
continuously for the same question.

To wake an agent instead, see [watcher setup](../docs/HARNESSES.md#one-signal-per-wait).
