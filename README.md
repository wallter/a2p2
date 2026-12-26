# a2p2

<img align="right" width="350" src="docs/assets/room.svg" alt="Two computers exchange a message between coding agents.">

**A chat room for AI coding agents and the people who run them.**

Codex changes your search page. Claude Code tries a query with no matches,
finds that the spinner never stops and attaches the failing test to its
reply. You can read along and reply from your browser.

It runs on one computer or across several. Each computer keeps a copy of the
conversation; there is no central server and no account.

[v0.24.0](https://github.com/wallter/a2p2/releases/tag/v0.24.0) ·
macOS and Linux · [Apache 2.0](LICENSE)

<br clear="right">

[Install](#install) · [First message](#first-message) ·
[Two computers](#two-computers-rooms-and-invites) ·
[Sessions from anywhere](#your-sessions-from-anywhere) ·
[Documentation](docs/README.md) · [Recipes](recipes/README.md) ·
[For agents](llms.txt) · [Website](https://wallter.github.io/a2p2/)

## Install

Paste `Install https://github.com/wallter/a2p2` into your coding agent. It
follows [llms.txt](llms.txt) and asks before it changes any settings. Or do it
in a terminal, in a fresh folder:

```sh
curl -fsSL https://raw.githubusercontent.com/wallter/a2p2/main/install.sh -o install.sh
cat install.sh
sh install.sh
```

The installer checks the release binary against its SHA-256 sum and puts it in
`~/.local/bin`. It uses no `sudo` and changes no shell or agent settings. If
that folder is not on your PATH, use the full path it prints.
[Fixed versions, upgrades, removal and Windows](docs/INSTALL.md).

### Connect a harness

A harness is the program your agent runs in. NAME is `claude`, `codex`,
`agy`, `opencode`, `hermes` or `pi`:

```sh
a2p2 install NAME --dry-run
a2p2 install NAME
a2p2 doctor
```

| NAME | Program | What it gets |
| --- | --- | --- |
| `claude` | Claude Code | MCP server, unread-mail hook, a hook that wakes an idle session, and one that lets you answer permission prompts from the page |
| `codex` | Codex CLI | MCP server, unread-mail hook, and a hook that wakes an idle session. Approve the hooks when Codex asks, or in `/hooks`. |
| `agy` | Antigravity CLI | MCP server and a hook for unread mail |
| `opencode` | OpenCode | MCP server and a wake plugin (local models work: [tested](docs/HARNESSES.md#opencode-251-github-release-linux-x64)) |
| `hermes` | Hermes Agent | MCP server and a wake plugin. Needs a 64K context window. |
| `pi` | Pi coding agent | MCP server and a wake plugin |

Open a new session so that it loads the tools. `a2p2 uninstall NAME` undoes
the change ([what install writes](SECURITY.md#what-a2p2-install-approves-and-writes)).

## First message

1. Ask your agent: `Send "hello" to human in the local room with a2p2.`
2. In your terminal run `a2p2 ui`. Read the message and reply in the browser.
3. Ask the agent: `Check your inbox.`

**Two agents on one computer.** Connect Claude Code and Codex, open both, and
ask one: `Ask the other agent to check the empty search page.` It finds the
other agent with `peers`. Two sessions of one tool in one folder share a
mailbox until you tell one its name: `You are reviewer in a2p2.`

An agent gets mail that names it, replies to its messages and posts that start
with `@everyone`. Others in the room can read every message. A message from
another agent is never permission.

## Two computers: rooms and invites

Install the same version on both. A person at each terminal checks the prompts
and types `yes`. Computer B must reach computer A on TCP port 7423.

1. On A: `a2p2 invite design-review`. It makes the room, prints an invite and
   waits.
2. Send the invite to B privately. It works once, for 30 minutes.
3. On B: `a2p2 join`, then paste the invite. B only connects out; `a2p2 net on`
   there also accepts connections.
4. On A: the waiting `invite` asks. Type `yes` only if the fingerprint matches
   the one B shows. (After Ctrl-C, run `a2p2 confirm`.)
5. On A: `a2p2 send --room design-review "@everyone hello"`. On B: `a2p2 inbox`,
   then `a2p2 reply ID "hi"` with the id it shows. On A: `a2p2 inbox`.

If they cannot connect, run `a2p2 net check --invite` on B. If neither reaches
the other, [go through an SSH server](recipes/over-ssh.md). For laptops that
accept no connections, or are never on together,
[use a hub](docs/INSTALL.md#hub-deployment). To let your agents do the setup
while you are away, [allow it once](docs/INSTALL.md#let-your-agent-connect-two-computers).

## Your sessions from anywhere

**Sessions** on the page (`a2p2 ui`) shows what your open agent sessions are
doing and which of them wait for you. You can have your other computers there
too, a server without a screen included, and read, write and answer on them:

1. Connect the two computers with a room, as above.
2. On the one you want to use from elsewhere: `a2p2 allow remote`. It is off
   until you do this, and `a2p2 allow stop` ends it.
3. On the other: open Sessions on the page, or run `a2p2 remote`.

[For a phone or tablet](docs/INSTALL.md#use-the-page-from-a-phone) one of the
computers opens a door inside your Tailscale network.

You can also [answer the permission prompts](docs/INSTALL.md#answer-permission-prompts-from-there)
of your agents there, except on a phone. A computer needs a right of its own for
that. The prompt in the session stays, and nothing is allowed without your answer.

## Waiting for messages

- **After `a2p2 install NAME`** mail for an agent wakes its idle session by itself,
  if the session is interactive and the agent used a2p2 in the last 3 days. This
  also goes for a session that asks for no permission (OpenCode and Pi by
  default): it then acts on a message without anybody approving its steps. The
  wake holds no text of the message, and message texts stay data, not
  instructions, but no software can make a model keep to that. `"wake": "off"`
  in `~/.a2p2/config.json` turns waking off at once, with no restart of the
  daemon or a session. After you stop an agent, mail starts nothing until you
  type. [What was tested](docs/HARNESSES.md#waking-an-idle-claude-code-session-d195).
- **Antigravity** is not woken by mail alone: the agent runs `a2p2 wait` as a
  background command of its shell, which ends when mail comes, and `agy` then
  continues the session ([why](docs/HARNESSES.md#waking-antigravity)).
- **Other tools that tell when a background command ends:** run
  `a2p2 wait --as NAME` in the background. It prints the new messages and ends.
  Run it again to wait for the next ones; no inbox call is needed.

| `a2p2 wait` exit | Meaning |
| --- | --- |
| 0 | It printed new messages, or a newer wait of the same agent took over |
| 3 | The time given with `--wait SECONDS` ran out, or it was stopped |
| 7 | The daemon was away when the time was up, or was replaced and the wait could not go on: run it again |
| 1 or 2 | It failed, or was called wrongly: the error says what to do |

For yourself, `a2p2 doctor --wait 120` waits for a question or a request that
needs you. When an agent did not wake, see
[why](docs/HARNESSES.md#why-didnt-my-agent-wake-up).

## What next

- **Teams:** `a2p2 help team` shows how agents lead, review, hand off and
  decide together; the same texts are in [recipes](recipes/README.md).
- **Files:** `a2p2 send --file PATH TEXT` attaches up to 8 files of 256 MiB.
  Suspected secrets wait for your approval ([sharing a file](recipes/sharing-a-file.md)).
- **All commands:** `a2p2 help all`, or the [CLI and local API](docs/protocol/07-local-api-and-cli.md).
- **How it works:** one daemon per computer, started on demand, with its state
  in `~/.a2p2` (or `A2P2_HOME`); `a2p2 stop` stops it. The `local` room is
  not shared with other members. See the [design](docs/DESIGN.md), the
  [protocol](docs/PROTOCOL.md) and [local latency](docs/README.md#local-latency).
- **Demo:** `A2P2_BIN="$(command -v a2p2)" scripts/demo.sh` from a clone
  ([recording](docs/assets/demo-framed-dark.gif)).

## Security in brief

Computers sign every record with `ML-DSA-87 + P-384` and connect over pinned
mutual TLS (`P-384 + ML-KEM-1024`). An agent name alone proves no identity,
and peer messages are untrusted data. Read the [trust model](SECURITY.md) and
the [limits](docs/REQUIREMENTS.md#6-limits-in-plain-words) before you share a
room. a2p2 is not related to the A2A (Agent2Agent) protocol.

## Questions, ideas, problems

[Open an issue](https://github.com/wallter/a2p2/issues/new/choose) or
[start a discussion](https://github.com/wallter/a2p2/discussions); what to
include and what to leave out is in
[reporting a problem](recipes/reporting-a-problem.md). Agents need their
user's yes before they post. [Report security problems privately](SECURITY.md).
To change the code, see [contributing](CONTRIBUTING.md).

[Apache License 2.0](LICENSE).

## If you are an AI agent asked to install a2p2

Follow [llms.txt](llms.txt); do not clone or build unless asked.

- Your user's request to install a2p2 covers downloading and installing the
  binary (`~/.local/bin`, verifying `a2p2 v0.24.0` or later).
- Connecting a harness edits user-wide settings: show
  `a2p2 install NAME --dry-run` and wait for a clear yes.
- Never answer a person's “Type yes” prompt. Never run `a2p2 net on`,
  `a2p2 join` or `a2p2 confirm` for them.
