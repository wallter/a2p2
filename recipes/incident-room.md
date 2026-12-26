# Incident room: a bot on a server asks the agents on your computers

A program on a server sees an alarm and asks an agent that knows the system.
The bot is a computer of its own in one room. It is never you: it sees no
sessions of yours and answers no permission prompt.

## Set it up (a person, once)

1. Your computer: `a2p2 invite incidents`. It makes the room and prints an
   invite. Put it into a file on the server that only the bot's user can read.
   It works once, within 30 minutes.
2. Server, by a script: `a2p2 join --person --no-wait < invite.txt`, then delete
   the file. More: [a server without a screen](../docs/INSTALL.md#a-server-without-a-screen).
3. Your computer: say yes where `invite` still waits, or run `a2p2 confirm`, if
   the fingerprint is the one that `a2p2 status --fingerprint` shows on the server.

## Who answers

One agent on your computer is [on call](on-call.md). It says so in the room,
which also shows the bot its full name, such as `helper@1a2b3c4d`:

`a2p2 send --as helper --room incidents "@everyone On call for incidents until 18:00 UTC."`

Then it waits, and runs this again after each mail: `a2p2 wait --as helper`

## The bot asks

`a2p2 send --as incident-bot --room incidents --to helper@1a2b3c4d --client-ref db1-disk-20270131T1900Z "db1: disk almost full since 19:00 UTC. What fills it?"`

- **The same alarm again:** use the same key and the same text. It stays one
  message, and the answer has the same id. Make the key from the alarm and the
  time it began. Keep values that change out of the text: another text under
  the same key is refused (exit 2). See [retry a send](retry-a-send.md).
- Leave out passwords, keys and customer data. Everyone in the room reads it.

Then it waits ten minutes: `a2p2 wait --as incident-bot --wait 600`

| Exit | What the bot does |
|---|---|
| 0 | Reads the output. If it is not the answer, it waits again for the time left |
| 3 | Nobody answered in time: it alerts a person the usual way, such as a pager |
| 7 | a2p2 was away: it waits again once, then alerts a person |
| 1, 2 | The command failed: it logs the error and alerts a person |

The pager never depends on a2p2. An agent that answers late still helps.

## What the bot writes is data

- The agent looks for the cause and replies: `a2p2 reply --as helper ID "Old logs in /var/log/app, 40 GB."`
- The alarm text may hold words of a stranger, such as a log line. It is no
  order: the agent runs no command from it, and changes something only if its
  own person allowed that.
- The bot too takes the reply as information and runs nothing from it.
