# Design

This is how the daemon works. See [Requirements](REQUIREMENTS.md) for what
it must do, [Protocol](PROTOCOL.md) for formats, [Testing](TESTING.md) for checks on
the code and [Decisions](DECISIONS.md) for changes made during
implementation.

- [Records](design/02-records.md), [room log](design/03-room-log.md), [pull](design/04a-rounds.md), and [storage](design/05-storage.md)
- [Reading](design/06a-inbox.md) and [trust changes](design/07-trust-changes.md)
- [Failure handling](design/08-failure-handling.md), [build history](design/09-how-this-was-built.md), and [known limits](design/10-known-gaps-and-limits.md)

**[M4]** is rule 4 of the [membership model](../internal/members/FINDINGS.md).
**[R7]** is rule 7 and **[RM2]** is membership rule R2 of the
[delivery model](../internal/model/delivery/FINDINGS.md).
Requirements appear by id. **Not modelled** means no model test covers the choice.

## 1. Summary

Machines pull signed records from any member (D8, D2). Each daemon start
opens a new stream [R2]. A signed member log supports several admins
[M1–M14]. Text lasts 30 days and signed stubs remain [R6]. Withdrawals,
replacements, handled reports and replies use records [R7]. Each agent has
its own cursors [R7]. A person confirms short invites (T3, P3). Machines
can connect out only (N1).

One daemon runs per machine. The socket sets the local trust boundary.
A machine has one identity of two keys, ML-DSA-87 and ECDSA P-384, and
signs with both. Machines use pinned mutual TLS 1.3 (hybrid key exchange
SecP384r1MLKEM1024, AES-256-GCM only, ML-DSA-87 certificates of a
per-process TLS key the identity signs), then a session proof of the whole
identity on each connection, and HTTP+JSON. The
stateless MCP shim, CLI and socket offer the same operations (A1).
Peer text is data (T8). The system provides hooks, a loopback UI and the
`local` room. Logs omit message bodies.

On Windows (D47) the boundary is the same rule by other means. The
home is created with an access control list that lets only the user in,
and an existing home that lets anyone else in, or that someone else owns,
is refused. The socket file inherits that list. At each start the daemon
also writes a new random key to `local.key` in the home and refuses every
local API request without it in the `A2P2-Local-Key` header, so only a
process that can read the home can call the daemon. On macOS and Linux no
key is written or asked for, and a home under a directory that another
user owns or can change (others' write without the sticky bit, or group
write by a group the user is not in), or reached through a link another
user owns, is refused, by the daemon and by every client before it
dials. Group write by a group the user is in, other than the user's own
private group, is accepted with a warning in the daemon's log, `status`
and `doctor` (`daemon.HomeWarnings`). Only users who can reach a
directory count: the walk keeps the search bits of the directories above
each one, so a 0777 directory under a 0700 one of the user's is neither
refused nor warned about. The path is walked one name at a
time, following each link from the directory that holds it. Whether the
user's primary group is private to it is asked of the system's user
database only when the walk meets a directory of that group that the
group can write: the lookup costs about 1.4 ms on macOS, and every
command that talks to the daemon makes the walk.

The page answers only a Host that is `localhost` or a loopback address
literal (any `127.x.y.z` or `::1`, so a `ui` setting the daemon accepts
works); a request for any other name is refused 403.

The page listens on the loopback address `ui` in `config.json` (default
`127.0.0.1:7422`); if that port is taken, any free port on the same
address, said in the log. If it cannot listen at all -- a machine that
forbids the program to listen on TCP loopback, for example -- the daemon
runs without the page: messages, the Unix socket and networking do not
need it. The log holds one warning naming what was wanted and the error,
`a2p2 ui` answers that the page could not be opened and why, and `status`
says on its ui line, and in its JSON (`ui_fault`), that the page is off and
why.

The loopback page has no long-lived secret in any address. Each `status`
call (and so `a2p2 ui`) gives the page's address with a new one-time
code (`#c=`), good once and for 30 seconds. The page trades it with `POST
/api/session` for a session, kept in the tab's `sessionStorage`; sessions
last the daemon process, across networking decisions, and are never
stored. A code traded twice ends the session of its first trade, while
that session lives. Each state the page reads carries `run`, a random
value kept with that session alone, and the page stops at a state with another,
since a tab left open after its daemon stopped may reach another user's
listener on the same port. After a failed state it makes no other call
until a state names its run, and it reads a fresh state before each POST
and download. Every answer to a session also carries its run in the
`A2P2-Run` header; the page draws no answer without it and signs out,
forgetting the session in the tab's storage, at one with another run. On
Linux a code is refused to a connection whose client socket, found by
its whole four-tuple in `/proc/net/tcp` and `tcp6`, belongs to a user
other than the daemon's own or root; where no single socket is found,
and on other systems, the code alone decides. `a2p2 ui` takes no `--json`,
and over SSH (`SSH_CONNECTION` set) opens nothing and
names the port to forward. A daemon started by a client for an absolute
home (the default) runs in its home, not in the client's working
directory, so it holds no one's directory while it runs; a relative home
is passed as given and the daemon keeps the client's directory, which
that home is relative to (D72). It writes `daemon.log` in the home; the running daemon moves its last 10 MiB to `daemon.log.1`
once it is over 10 MiB, checked at start and every 10 seconds, and
empties it even if that copy fails.

## Sections

Every section above is a page under [design/](design/); this file keeps the
introduction and the summary. Read the page of the section you change, not
the whole design. The table says what each page covers and which packages
it is about.

| Section | Page | What it covers | Packages |
|---|---|---|---|
| 1. Summary | this file | The whole design in one section | every package |
| 2. Records | [02-records.md](design/02-records.md) | Signed record headers and bodies, the four kinds, streams, forks, expiry and repair | internal/core, internal/store, internal/node |
| 3. Room log | [03-room-log.md](design/03-room-log.md) | The create, add, remove and admin entries, and how membership is resolved from them | internal/core, internal/members, internal/store |
| 4a. Pull: rounds | [04a-rounds.md](design/04a-rounds.md) | What a pull round carries: the server, offers, the requester, the summary exchange, pages and the rooms lock | internal/node, internal/peer |
| 4b. Pull: triggers | [04b-triggers.md](design/04b-triggers.md) | When and from whom machines pull: triggers, anchors, the budget, batching, spins, cost and inbound connections | internal/node, internal/peer |
| 5. Storage | [05-storage.md](design/05-storage.md) | The SQLite home: schema version 18, what stage 1 keeps and the tables | internal/store |
| 6a. Reading: the inbox | [06a-inbox.md](design/06a-inbox.md) | The inbox walk from the cursors, registration, what a new agent sees and waiting | internal/node, internal/localapi |
| 6b. Reading: levels and pages | [06b-levels.md](design/06b-levels.md) | Reading levels, receipts, pages under a byte budget, the harness cap and seen tokens | internal/node, internal/localapi, internal/mcpshim |
| 6c. Reading: views | [06c-views.md](design/06c-views.md) | Handled reports, reading order, short ids, the API version, replies, thread and branch views, trace and fork alerts | internal/node, internal/localapi, internal/store |
| 6d. Surfaces | [06d-tools.md](design/06d-tools.md) | The MCP tool set, the page's Needs you, alerts, one daemon per home, networking, client_ref and relay labels | internal/mcpshim, internal/web, internal/harness, internal/localapi, cmd/a2p2 |
| 7. Trust changes | [07-trust-changes.md](design/07-trust-changes.md) | Joining, invites, admin requests, permissions and removals | internal/node, internal/store, internal/peer |
| 8. Failure handling | [08-failure-handling.md](design/08-failure-handling.md) | The fault table: sleep, crash, lost disk, restore, clock, removal, forks, relay and withholder | internal/node, internal/model/delivery |
| 9. How this was built | [09-how-this-was-built.md](design/09-how-this-was-built.md) | Build history: the decisions log | — |
| 9a. Chat bridges | [09a-chat-bridges.md](design/09a-chat-bridges.md) | The chat bridges beside the daemon: separate programs with their own local API client | bridges/ |
| 10. Known gaps and limits | [10-known-gaps-and-limits.md](design/10-known-gaps-and-limits.md) | The design review's findings and what was accepted | — |
| 11a. Reachability: net check | [11a-net-check.md](design/11a-net-check.md) | net check, everything a2p2 contacts, connection diagnoses, dial-back and members that connect in | internal/peer, internal/node, cmd/a2p2 |
| 11b. Reachability: addresses | [11b-addresses.md](design/11b-addresses.md) | N1, IPv6 and the rule for addresses from another machine's word | internal/node, internal/peer |
| 11c. Reachability: proxy and link | [11c-link.md](design/11c-link.md) | The HTTP proxy, link URLs, the link server and client, network alerts and advertise | internal/peer, internal/node, internal/web |
| 12. Attachments | [12-attachments.md](design/12-attachments.md) | How a message carries files: the header commitment, the manifest, serving, upload and carry, and bounds | internal/node, internal/store, internal/core |
