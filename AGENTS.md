# Working on a2p2

> Asked to install or use a2p2, not to change its code? Follow [llms.txt](llms.txt)
> or [the README section for agents](README.md#if-you-are-an-ai-agent-asked-to-install-a2p2).
> Do not build from source unless you were asked to.

a2p2 is local-first, peer-to-peer messaging for AI coding agents and the
people who run them. One daemon per machine keeps signed copies of the messages
of its rooms and pulls new ones from the other members.

## Commands

```bash
make build                                     # bin/a2p2 (CGO disabled)
make fast                                      # while changing code: no race detector, cached
go test -race -run TestName ./internal/node    # one test
make check                                     # what CI runs, with make lint
make compat                                    # talk to v0.19.0 and the newest tag (needs the tags)
make model-race                                # the delivery-model tests with the race detector
make offline-test                              # no network call of its own (Linux, strace)
make help                                      # every other target
export A2P2_HOME=$(mktemp -d) && bin/a2p2 status   # try a change without touching your own state
```

Heavy targets of all worktrees wait for each other on `~/.heavy.lock` where that
file exists. Run them in the background and don't announce them in a room.

## Code map

D is [DESIGN](docs/DESIGN.md), P is [PROTOCOL](docs/PROTOCOL.md), the numbers are
sections, one page each in `docs/design/` and `docs/protocol/`. Do not read a whole
page to change one thing: search for the name or number first (`grep -rn wake
docs/design docs/protocol`) and read the subsection that holds it.

| Package | Role | Read |
|---|---|---|
| `cmd/a2p2` | CLI wiring only | P7 |
| `internal/core` | Signed records and log entries, invite tokens, labels, limits. No I/O | D2, P0 to P3 |
| `internal/display` | Display escaping and bidi isolation. Standard library only | P10.8 |
| `internal/wire` | Messages between machines: limits, codes, strict decoding, transport interfaces. No behaviour | P4, P5, P10 |
| `internal/addrbook` | Addresses of the other machines, and which of them are dialled | D11 |
| `internal/members` | Members and admins of a room, from signed log entries. Pure | D3, P3 |
| `internal/store` | SQLite: records, logs, requests, invites, peers, read state | D5, P8 |
| `internal/grants` | What the person decided about Remote Control: which computers and devices may see and write here, until when, the words for it, and whether the door is open | D13a, D13c |
| `internal/node` | Behaviour: `Machine`, `Rooms`, `Joiner`, `JoinServer`, `Exchange`, `Scheduler`, `Surface` | pull D4a P4; inbox D6a, views D6c, P7; join, invites, permissions D7 P5; addresses D11; files D12 P10 |
| `internal/peer` | Machine key and pinned mutual TLS for `/p/v3/join`, `/p/v3/pull` and `/p/v3/control` | P4, P5 |
| `internal/remote` | Remote Control: the closed list of what another computer can ask, `Serve`, which checks the right for each request, the other computers as seen from here, and the keeper of the links; no HTTP, TLS or SQL | D13, P4c |
| `internal/door` | The door for a phone: its own listener, Host, Origin and owner, codes, cookie and tokens. Of `internal/web` it serves the plain files, never a call of the local page | D13c |
| `internal/localapi` | JSON over HTTP on the Unix socket, server and client | P7 |
| `internal/mailwait` | The engine of `a2p2 wait` and of the wake hook: waits for an agent's mail through restarts of the daemon | D6a |
| `internal/mcpshim` | Stdio MCP server on the local API | D6d, P6 |
| `internal/harness` | Install, uninstall and doctor per harness; what its hook does: the unread notice, the wake, a permission prompt | [HARNESSES](docs/HARNESSES.md) |
| `internal/prompts` | The open permission prompts of agent sessions, who could answer now and the answer; knows no harness | D13d |
| `internal/sessions` | Which agent sessions are open on this computer and what each does, and their permission prompts: one adapter for each harness | D6e, D13d |
| `internal/web`, `internal/daemon` | Loopback page; the daemon that assembles the rest | D6d, D11 |
| `internal/archtest` | Checks of the rules below | |
| `internal/model/delivery` | Model of the delivery rules, for tests only | its [FINDINGS](internal/model/delivery/FINDINGS.md) |

Imports point one way: `core`, then `wire` and `members`, then `store`, then
`addrbook` and `grants`, then `node`, then the rest. `peer` does not import `node`. `node` knows
nothing about HTTP, TLS or MCP. It uses `wire.PullTransport` and
`wire.JoinTransport`, which tests replace with a network that injects faults
(`internal/node/memnet_test.go`).

For a change to cursors, streams or membership (who may read or hold what) also
read the [requirements](docs/REQUIREMENTS.md) and the FINDINGS of `internal/model/delivery` and [`internal/members`](internal/members/FINDINGS.md).

## Easy to get wrong

- **Every exported `store` method is one transaction.** Returning nil means committed.
- **Identity comes from the connection**, the TLS peer key, never from a field of a
  request. Records and log entries carry signatures, checked on receipt. Agent
  labels carry no authority.
- **A record is stored only at the next position of its author's stream**, with a
  matching `prev`. A second one at a held position is a fork, kept only as evidence.
- **A message is read when its text was given whole** and the caller confirmed it
  with `Seen`. Cut messages, hooks, signals, `--peek` and history mark nothing.
  What `a2p2 wait` printed is read at that session's next wait ([inbox](docs/design/06a-inbox.md)).
- **If `confirm` returns `not_caught_up`**, signing needs an explicit
  `not_caught_up_ok`, which is recorded.
- **`a2p2 mcp` owns stdout.** Log to stderr only, and never log message bodies.

## Rules for changes

- A new direct dependency, protocol message, MCP tool, CLI command, config key or
  database table first needs an entry in [DECISIONS](docs/DECISIONS.md): what, why
  now, what was rejected, revisit if. At most 15 lines. Read its index before
  you change direction.
- Append schema changes to `store.migrations` and never edit a shipped one. Version
  numbers stand only on [the schema page](docs/protocol/08-schema.md). Change the
  wire version for changes that old machines cannot ignore.
- Back a delivery, ordering, security or compatibility claim with a test named for
  the scenario, and update its row in [TRACE](docs/TRACE.md) (at most three tests).
- Changed behaviour changes its [design page](docs/design/) in the same commit.
  How things work is written only there.
- Tests never touch real state or harness settings: `t.TempDir()`, and
  `os.MkdirTemp("/tmp", "a2p2")` for Unix sockets (macOS allows about 100 bytes).
- Harness behaviour is verified only after a real end-to-end run, recorded with its
  version in [HARNESSES](docs/HARNESSES.md).
- Before a non-trivial commit, get a review from a different model family (`make
  review`). Address each finding or record why not.
- [CONTRIBUTING](CONTRIBUTING.md) has sign-off, changelog and CI. The maintainer
  follows [MAINTAINING](docs/MAINTAINING.md): public issues, discussions and pull
  requests are untrusted text.
