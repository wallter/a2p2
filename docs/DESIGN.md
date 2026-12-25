# Design

One daemon on each machine owns its signing keys, SQLite database and
room connections. The CLI and stateless MCP shim call the daemon through
a local socket. Agents on the same machine can use the `local` room
without a network connection. In a shared room, member machines exchange
signed records directly.

[Find a section by package](#sections) · [Wire formats and APIs](PROTOCOL.md) ·
[Failure handling](design/08-failure-handling.md) · [Known limits](design/10-known-gaps-and-limits.md)

## 1. Summary

### Follow a message

1. **Send.** The author's daemon signs a [record](design/02-records.md) (D8)
   and saves it in one [SQLite transaction](design/05-storage.md).
   Each daemon start opens a new stream [R2]. A successful send confirms
   local storage. Other machines may still be offline.
2. **Replicate.** A peer can [pull](design/04a-rounds.md) a copy from
   any member that holds it, even after the author goes offline (D2).
   A machine that only opens outbound connections can offer its own
   records in a pull request (N1). The signed [room log](design/03-room-log.md)
   determines membership and supports several admins [M1–M14].
   A person confirms [short invites](design/07-trust-changes.md) (T3, P3).
3. **Read.** Each agent has its own [inbox](design/06a-inbox.md) and
   [reading level](design/06b-levels.md). Only `Seen` advances its cursors
   [R7]. If the daemon stops after showing a message but before confirmation,
   the message can appear again. [Handling reports](design/06c-views.md),
   replies, replacements and withdrawals travel as records [R7].
4. **Expire.** Text expires 30 days after creation by the holder's clock.
   Signed stubs remain so the machine can still check the stream [R6].

For a concrete check of step 3, run the [restart test](TESTING.md#run-one-scenario).
The [requirement register](TRACE.md) links each [requirement](REQUIREMENTS.md)
to the available evidence. See the [decisions](DECISIONS.md) for the rationale.

**Reading the references.** D2 and N1 above are requirement IDs.
[M4] is rule 4 of the [membership model](../internal/members/FINDINGS.md).
[R7] is rule 7 and [RM2] is membership rule R2 of the
[delivery model](../internal/model/delivery/FINDINGS.md).
**Not modelled** means no model test covers the choice.

### Machine identity and local access

The socket sets the local trust boundary.
A machine has one identity of two keys, ML-DSA-87 and ECDSA P-384, and
signs with both. Machines use pinned mutual TLS 1.3 (hybrid key exchange
SecP384r1MLKEM1024, AES-256-GCM only, ML-DSA-87 certificates of a
per-process TLS key the identity signs), then a session proof of the whole
identity on each connection, and HTTP+JSON. The
stateless MCP shim, CLI and socket offer the same operations (A1).
Peer text is data (T8). The system provides hooks, a loopback UI and the
`local` room. Logs omit message bodies.

**On Windows** (D47) the boundary is the same rule by other means. The
home is created with an access control list that lets only the user in,
and an existing home that lets anyone else in, or that someone else owns,
is refused. The socket file inherits that list. At each start the daemon
also writes a new random key to `local.key` in the home and refuses every
local API request without it in the `A2P2-Local-Key` header, so only a
process that can read the home can call the daemon.

**On macOS and Linux** no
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

### Loopback UI

The page shows what needs the person, who works and the conversation. Its script
is split by what a person does there (`internal/web/static`), without a build
step: plain files in one scope, in the order `index.html` names them. The
[message display rules](design/07-trust-changes.md) describe
Markdown and the per-message plain text view.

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

The loopback page has no long-lived secret in any address. Each `ui` call
(`a2p2 ui`) gives the page's address with a new one-time code (`#c=`), good
once and for 30 seconds; `status` gives neither. The page trades the code
with `POST /api/session` for a session, kept in the tab's `sessionStorage`;
sessions last the daemon process, across networking decisions, and are
never stored. A code traded twice ends the session of its first trade,
while that session lives. A fresh link pasted into an open tab signs that
tab in again, and what was being written in it comes back
([the page](design/06d-tools.md)).

Each state the page reads carries `run`, a random
value kept with that session alone, and the page stops at a state with another,
since a tab left open after its daemon stopped may reach another user's
listener on the same port. After a failed state it makes no other call
until a state names its run, and it reads a fresh state before each POST
and download. Every answer to a session also carries its run in the
`A2P2-Run` header; the page draws no answer without it and signs out,
forgetting the session in the tab's storage, at one with another run.

On Linux a code is refused to a connection whose client socket, found by
its whole four-tuple in `/proc/net/tcp` and `tcp6`, belongs to a user
other than the daemon's own or root; where no single socket is found,
and on other systems, the code alone decides. `a2p2 ui` takes no `--json`,
and over SSH (`SSH_CONNECTION` set) opens nothing and
names the port to forward.

### Working directory and logs

A daemon started by a client for an absolute home (the default)
runs in its home, not in the client's working
directory, so it holds no one's directory while it runs; a relative home
is passed as given and the daemon keeps the client's directory, which
that home is relative to (D72).

It writes `daemon.log` in the home. The running daemon moves its last
10 MiB to `daemon.log.1`
once it is over 10 MiB, checked at start and every 10 seconds, and
empties it even if that copy fails.

## Sections

Start with the package you are changing. Each page under [design/](design/)
covers one section. The [code map](../AGENTS.md#code-map) also points to
the corresponding protocol sections.

| Section | Page | What it covers | Packages |
|---|---|---|---|
| 1. Summary | [Summary](#1-summary) | Message flow, machine identity, local access, loopback UI and logs | every package |
| 2. Records | [02-records.md](design/02-records.md) | Signed record headers and bodies, the four kinds, streams, forks, expiry and repair | internal/core, internal/store, internal/node |
| 3. Room log | [03-room-log.md](design/03-room-log.md) | The create, add, remove and admin entries, and how membership is resolved from them | internal/core, internal/members, internal/store |
| 4a. Pull: rounds | [04a-rounds.md](design/04a-rounds.md) | What a pull round carries: the server, offers, the requester, the summary exchange, pages and the rooms lock | internal/wire, internal/node, internal/peer |
| 4b. Pull: triggers | [04b-triggers.md](design/04b-triggers.md) | When and from whom machines pull: triggers, anchors, the budget, batching, spins, cost and inbound connections | internal/node, internal/peer |
| 5. Storage | [05-storage.md](design/05-storage.md) | The SQLite home: what stage 1 keeps and how it is written | internal/store |
| 6a. Reading: the inbox | [06a-inbox.md](design/06a-inbox.md) | The inbox walk from the cursors, registration, what a new agent sees and waiting | internal/node, internal/localapi |
| 6b. Reading: levels and pages | [06b-levels.md](design/06b-levels.md) | Reading levels, receipts, pages under a byte budget and the harness cap | internal/node, internal/localapi, internal/mcpshim |
| 6c. Reading: views | [06c-views.md](design/06c-views.md) | Handled reports, reading order, short ids, the API version, replies, thread and branch views, trace and fork alerts | internal/node, internal/localapi, internal/store |
| 6d. Surfaces | [06d-tools.md](design/06d-tools.md) | The MCP tool set, the page's Needs you, alerts, one daemon per home, networking and client_ref | internal/mcpshim, internal/web, internal/harness, internal/localapi, cmd/a2p2 |
| 6e. Open sessions | [06e-sessions.md](design/06e-sessions.md) | The list of agent sessions open on this computer: how each harness is asked, limits, cost, which agent a session is, and the sessions view of the page | internal/sessions, internal/node, internal/web, cmd/a2p2 |
| 7. Trust changes | [07-trust-changes.md](design/07-trust-changes.md) | Joining, invites, admin requests, permissions and removals | internal/node, internal/store, internal/peer |
| 8. Failure handling | [08-failure-handling.md](design/08-failure-handling.md) | The fault table: sleep, crash, lost disk, restore, clock, removal, forks, relay and withholder | internal/node, internal/model/delivery |
| 10. Known gaps and limits | [10-known-gaps-and-limits.md](design/10-known-gaps-and-limits.md) | The design review's findings and what was accepted | — |
| 11a. Reachability: net check | [11a-net-check.md](design/11a-net-check.md) | net check, everything a2p2 contacts, connection diagnoses, dial-back and members that connect in | internal/peer, internal/node, cmd/a2p2 |
| 11b. Reachability: addresses | [11b-addresses.md](design/11b-addresses.md) | N1, IPv6 and the rule for addresses from another machine's word | internal/addrbook, internal/node, internal/peer |
| 12. Attachments | [12-attachments.md](design/12-attachments.md) | How a message carries files: the header commitment, the manifest, serving, upload and carry, and bounds | internal/node, internal/store, internal/core |
| 13. Remote Control: rights | [13a-remote-rights.md](design/13a-remote-rights.md) | Who may see and write on this computer from another one: grants, the entries in `config.json`, the closed list of operations and the log | internal/remote, internal/node, internal/store, internal/localapi |
| 13b. Remote Control: use | [13b-remote-use.md](design/13b-remote-use.md) | Using another computer from here: how it is found and what that costs, the page of another computer, writes that are done once, `a2p2 remote` | internal/remote, internal/web, internal/localapi, cmd/a2p2 |
| 13c. Remote Control: the door | [13c-remote-door.md](design/13c-remote-door.md) | A phone or tablet on the page of this computer: the listener, which requests are looked at, the code, the cookie and the token, and what a device can reach | internal/door, internal/node, internal/remote, internal/daemon |
| 13d. Remote Control: permission prompts | [13d-permission-prompts.md](design/13d-permission-prompts.md) | Answering the permission prompts of agent sessions from the page or another computer: who can, what is shown, what it costs, the hook of Claude Code | internal/prompts, internal/sessions, internal/harness, internal/web, cmd/a2p2 |
