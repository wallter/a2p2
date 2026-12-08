# Decision log

Append-only. One entry per decision: what, why, and what would change our mind.
Supersede an entry by adding a new one that names it; do not rewrite history.

The entries are dated history. File and package names in an entry are
those of its date and may since have moved or been renamed.

## D1. Build a small new core; use existing projects as reference only (2026-11-22)

Three independent static audits (Codex on open-agent-bridge and
agents-connector, Antigravity on agentmesh, Claude on agentmesh) reached the
same verdict. No candidate has authenticated rooms or paired cross-machine
transport; the strongest local experience (open-agent-bridge, ~22k lines of
TypeScript) depends on private harness sockets and has client-side-only room
filtering; all have under ten GitHub stars and a single maintainer.
**Revisit if** a maintained project appears that meets must-haves 2–4.

## D2. Go, not Rust (2026-11-22)

The initial brief proposed Rust + Iroh. We chose Go because: the standard
library alone provides TLS 1.3, Ed25519, HTTP, embedding and structured logging,
so the peer transport needs zero third-party code; agentmesh demonstrates the
exact pattern in ~250 lines; it produces one static binary with trivial
cross-compilation; and the toolchain is already installed where the project is
developed. Iroh's default relay behaviour is a footgun against the
"no hosted infrastructure" requirement.
**Revisit if** NAT traversal becomes a real requirement (then evaluate QUIC
hole punching), not before.

## D3. Mutual TLS over TCP with Ed25519 node keys; plain HTTP+JSON on top (2026-11-22)

Node id is the public key. Certificates are self-signed; trust comes from
pinning keys learned through invites. HTTP gives request/response framing, so a
`stored` receipt is the response body and there is no custom wire protocol.
The same HTTP+JSON style serves the local Unix-socket API.
**Revisit if** measured throughput is inadequate or one-directional
reachability (only one side can accept connections) becomes common; the fix is
a long-poll pull endpoint, not a new transport.

## D4. The node is the security principal; agents are labels (2026-11-22)

Per-agent credentials on a single-user machine would be theatre: any local
process can read the database. Room membership is per node. This removes a
whole layer (agent tokens, per-agent ACLs) from the design.
**Revisit if** multi-user machines or sandboxed agents become a target.

## D5. Owner-authoritative room membership, no signatures (2026-11-22)

One writer per room avoids consensus. Because nodes never forward for each
other, the TLS connection already authenticates the author of every message and
every membership update, so per-message signatures add nothing in v1.
**Revisit if** store-and-forward or relaying is ever added: forwarded content
must then be signed by its author.

## D6. Outbox retry is the only recovery mechanism (2026-11-22)

The brief sketched a `sync_since` protocol with high-water marks and gap sets.
With a durable outbox, in-order batches per destination and idempotent inserts,
retry already yields eventual delivery, so sync is omitted. `seq` is still
recorded so tests can assert there are no gaps.
**Revisit if** history backfill for late joiners is wanted.

## D7. Every room member receives every room message (2026-11-22)

`to` is addressing, not access control. The room is the privacy boundary, as in
any chat room. This removes per-agent routing and a distributed agent directory
from the delivery path.

## D8. Delivery modes are `pull`, `next_turn`, `wake`; default is the first two (2026-11-22)

Hooks at turn start and turn end exist in all three target harnesses
([harness notes](HARNESSES.md)). Waking idle sessions is harness-specific and partly
experimental, so it is an opt-in adapter feature, never core behaviour.

## D9. Dependencies (2026-11-22)

`github.com/modelcontextprotocol/go-sdk` (official, tracks the spec),
`modernc.org/sqlite` (pure Go, no cgo), `pgregory.net/rapid` (tests only).
mDNS (`github.com/brutella/dnssd`) only when M3 needs it. No web framework, no
ORM, no logging library, no CLI framework. A new direct dependency needs an
entry here.

## D10. License: MIT (provisional) (2026-11-22)

Matches every project in this space. The owner should confirm before the first
public release; Apache-2.0 is the alternative if an explicit patent grant is
wanted.

## D11. No self-update, no telemetry, no network calls except to room members (2026-11-22)

A tool whose pitch is "nothing hosted" must not phone anywhere.

Since 2026-11-25 (a note; the decision stands: no update check, no
telemetry, no third-party service): "no network calls except to room
members" is no longer exact. The program connects in these cases and no
others, each after a person's decision. (1) Members' addresses: pulls,
file fetches and dial-back requests go to the addresses known for room
members, only while `net on` or `net on --outbound-only` is in force;
accepting an invite dials the addresses in the token the person pasted,
before the machine is a member. Every connection is pinned to the peer's
key. A machine that is a member also makes this machine dial back: only
its own source IP, at most two ports, a TLS handshake and no request
(D48, PROTOCOL 4.7). (2) The local router, only after `a2p2 net on
--map-port`: UDP to the default gateway on port 5351 (PCP, NAT-PMP), UDP
multicast to 239.255.255.250:1900 (SSDP) and HTTP to the UPnP URLs the
gateway names, if their host is the gateway. (3) `a2p2 net check
HOST:PORT` and `--invite`: a TCP connection and TLS handshake from the
CLI process, under a throwaway key, to each address the person names (or
the invite holds), whatever the networking state; no request is sent. A
host name in any address is resolved by the system's resolver; a2p2 has
no resolver of its own. (4) `install.sh` and `install.ps1` (D52, separate
scripts that a person runs, not the daemon): they download one release's
binary and `SHA256SUMS` from github.com/wallter/a2p2/releases.

## D12. Members pull the member list from the owner; nothing is pushed (2026-11-22)

Supersedes the push wording in D5. Review found that pushed updates race with
data (a new member's first message arrives before the update and is rejected
forever). Now: members pull periodically and on evidence of a newer version
(each delivery batch carries the sender's version per room), and a message from
a not-yet-known sender is answered `retry`, not `rejected`, when the sender
claims a newer list. Removal is effective per node when it pulls. The owner
needs no durable push queue.

## D13. Dedup is keyed on the authenticated sender; local sends take a caller id (2026-11-22)

A repeat is a success only if id, room, sender node and seq all match; otherwise
`rejected`. Without this a member could reuse another message's id and get a
false `stored`. Locally, the caller may choose the message id so a retry after a
lost response does not create a second message.

## D14. `seq` is one counter per node, gaps allowed (2026-11-22)

Supersedes the per-room counter in the brief and in D6's "no gaps" remark.
Order is enforced by one in-flight request per destination and oldest-first
batches, not by gap detection, so a single counter bumped in the send
transaction is enough and removes per-room counter state.

## D15. Reading is `inbox` then `seen`; only `handled` receipts cross the network (2026-11-22)

A read cursor that advances when the daemon answers loses messages if the
answer never reaches the agent. Unread is now "no `seen` mark for this agent",
confirmed by the caller after hand-over. `seen` stays local (it leaked reading
activity to the whole room and added traffic for no decision anyone makes);
`handled` goes only to the author's node.

## D16. Invites are bound to the first redeeming node key and are retry-safe (2026-11-22)

Redemption is one transaction; the same key redeeming again gets the same
answer. The token is read from stdin. We do not add an owner-approval step in
v1: the token is the approval, and the design says plainly that it is a bearer
secret. **Revisit if** rooms are used across trust boundaries where the invite
channel cannot be trusted.

## D17. No mDNS, no SSE (2026-11-22)

Supersedes the mDNS line in D9. Pairing already needs an explicit address, and
members report their current addresses on every pull, which covers address
changes without multicast. The UI polls every two seconds; `inbox` long-polls
through an in-process channel. Both deletions remove a dependency or a
long-lived-connection code path. **Revisit if** address churn causes observed
delivery failures.

## D18. One mailbox per harness and project; no process-tree matching (2026-11-22)

Supersedes the pid-matching idea in the first harness notes. Label defaults to
`<harness>-<directory>`; a hook finds its mailbox from harness and working
directory. Deterministic and restart-stable. Two simultaneous same-harness
sessions in one directory share a mailbox unless named. The end-of-turn hook is
opt-in (`--on-stop`) because it can start another model turn.

## D19. Networking is off by default (2026-11-22)

A fresh node has no TCP listener except the loopback UI. `a2p2 net on` opts in.
This is the "opt-in" requirement made literal, and it means the single-machine
experience has no network attack surface at all.

## D20. Message kinds are message, question, answer, receipt (2026-11-22)

`request`/`response` from the brief are dropped: a reply is a message with
`reply_to`. Fewer kinds, same expressiveness. `approval_request` became
`question` because nothing is approved by it: it asks a human something and the
answer is information for the asking agent, which still acts under its own
harness permissions.

## D21. Message ids are scoped to their author (2026-11-22)

Supersedes the global-id part of D13. Code review showed that with globally
unique ids, a member who has seen another member's message id can get its own
message with that id to a third node first and permanently block the genuine
one. The uniqueness key is now `(from_node, id)`; deliveries and read marks
reference the local row. A reference by bare id (reply, ack, trace) resolves to
the first stored row.

## D22. Known gaps accepted for now (2026-11-22)

Recorded so they are not mistaken for oversights:
- No per-peer disk quota: a room member can fill your disk with valid messages
  until the 30-day prune. Mitigation today is the transport's per-node rate
  limit and removing the member.
- The state directory's ancestors are not checked for other-user write access.
- `next_turn` hook consumption is untested per harness; `wake` is not built.
- No "leave room" for non-owners; the owner removes a member.
- One-way reachability (only one side can accept connections) leaves the other
  direction queued; there is no pull endpoint yet (see D3).

## D23. License: Apache-2.0 with sign-off (2026-11-23)

Supersedes D10. Five independent reviewers were asked; four chose Apache-2.0
for its explicit patent grant, which some companies require before they will
embed a daemon, and one chose MIT for brevity. Contributions are
accepted under the Developer Certificate of Origin: a `Signed-off-by` line on
every commit and no contributor agreement. The dependencies (BSD-3-Clause and
MIT) are compatible. Nothing had been released under MIT.

## D24. A requirement register checked by `make check` (2026-11-23)

`docs/TRACE.md` has one row per requirement in `docs/REQUIREMENTS.md`: its
status and the tests that prove it. `scripts/trace.sh` fails the build when a
requirement has no row, a row names a test that does not exist, or a row
claims `met` without a test. Needed now because the requirements are about to
drive a rework of the delivery core, and rule 2 (a guarantee without a test
does not exist) had no mechanical check.

## D25. The delivery core will be reworked to the new requirements (2026-11-23)

The owner widened the goal (rooms that survive any machine being away or
lost, several admins, threads, subscriptions, a path to very large rooms) and
answered the open choices; see `REQUIREMENTS.md` section 10. Research found no
existing system to adopt. The
v0.2 push-from-the-author delivery (D3, D13) will be replaced, not extended:
nothing has been released, so there is nothing to stay compatible with. Order
of work is in `REQUIREMENTS.md` section 9: executable scenarios first, then
the design, then the build.

## D26. Rules are settled in executable models before the design (2026-11-23)

Hand-written rules for several admins were shown unsound twice by reviewers,
so step 0 of the plan became two pure-Go models with exhaustive small
scenarios:
`internal/model/members` (who is a member and who is an admin, given any set
of signed entries) and `internal/model/delivery` (store and forward in a room
where every member keeps everything). No new dependency and no separate
specification tool. Each was reviewed twice by an independent model and
fixed; the reviews found faults the first searches had not reached (for
example, removing a re-appointed admin a second time emptied the room), which
is why the searches now start from seeded rooms as well as from scratch.

What the models settled:
- Admin-set changes need two admins whenever a room has more than one. A
  threshold of one for two-admin rooms lets a single key take the room over.
- No cut-off field on removals; what a removed admin's grants keep is decided
  by what its removers had seen. A completed removal is closed.
- A machine restored from backup starts a new stream of messages, so it never
  reuses a position; continuing the old stream loses new messages silently.
- A machine added without earlier history carries signed stubs without text,
  so it can still pass history on.
- Text is missing on a machine only for a reason it can check itself.

Known gaps are skipped tests marked KNOWN GAP in each package, and stated
limits in `REQUIREMENTS.md` section 6. Model tests appear in `TRACE.md` after
"Model:" and never make a requirement `met`.

Codex declined to review the membership model (its provider flagged the
request as a possible cybersecurity risk); that review came from a different
Claude model instead. The delivery model was reviewed by Codex.

## D27. Signed formats frozen in `internal/core` (2026-11-23)

Build step 1 of `DESIGN.md`. Records and log entries are signed over the
exact header bytes and identified by a hash of a type label, one zero byte
and those bytes; nothing is ever re-encoded. Decoding is strict (duplicate
keys, number spellings, base64 padding, nesting depth, sizes checked before
allocation), because two machines that disagree about whether bytes are valid
disagree about the room. The contract is `PROTOCOL.md` sections 0 to 3;
53 vectors in `internal/core/testdata/vectors` pin it, and every receive
check has a failing vector that names it. The v0.2 envelope stays beside the
new types until its last caller is converted. An independent review found two
faults that would have been frozen (leading whitespace refused; an explicitly
empty text field mishandled); both are fixed with vectors.

## D28. The membership model is the membership code (2026-11-24)

Build step 2. `internal/model/members` moved to `internal/members` and is
what the daemon will call: the exhaustive searches run on the code that
ships, not on a copy. The id function is injected (a model hash in the
searches, the signed-bytes id in the daemon), and the searches now also run
every history under a second id function, because a review found a result
that depended on how ids sort. A full resolve of 3,000 entries went from
minutes to about 0.1 s by numbering entries and keeping what each had seen
as bit sets; the old resolver is kept as a test-only reference and agrees on
every history compared. Limits chosen: 1,024 held entries or 4 MiB per room,
8 entries kept per (key, position). Reviewed independently by another model family.

Still to do in `internal/core`: a type that exists only after signature
verification, so that `members` cannot be handed an unverified entry.

## D29. Records in the store and the local path, beside the old code (2026-11-24)

Build step 3a. The design's step 3 was split so that nothing breaks midway:
3a adds the new path (migration 2; `store.PutRecord`, `Write`, `View`, `Seen`,
`ExpireText`; `node.Machine` with send, replace, withdraw, handled, inbox,
thread and branch) and 3b switches the tools, CLI and page over and deletes
the v0.2 delivery code. Tables added now and why: `records` and `streams`
(signed records under the gap-free rule), `cursors`, `reads`, `read_heads`
(the two-step read), `forks` (evidence of a second record at a held
position, at most three kept), `registrations` (an agent registered later
does not see the backlog as unread).

Choices made in review (independent review by another model family):
- The store takes only `*core.VerifiedRecord`.
- `Seen` confirms an entry only if the inbox would show exactly it to that
  agent now, so an agent cannot confirm, and then report handled, something
  it was never shown.
- A write chooses its version, links and position inside the store's write
  transaction; reads are read-only transactions and never write.
- Text counts as expired once marked or once the clock passes 30 days;
  marking happens at start, hourly, and before every write. If the clock is
  set back before a marking pass has run (at most an hour), text can
  reappear; after a pass it cannot.

A differential test runs the delivery model and the real code side by side
and compares every inbox, thread and stored record after each step. It found
a defect in the model (a replace could reuse a version number once the
winning text had expired), fixed in both.

## D30. The room log, requests and membership-aware reading (2026-11-24)

Build step 4a, beside the v0.2 code. Migration 3 adds `log` (every entry
with its disposition and arrival order, so the membership machine is rebuilt
on start to the same state), `room_members` (a cache of the resolver's
result), `requests` (changes waiting for a person) and `rooms.left_at`.
`node.Receive` is the one way entries enter a room, from this machine or
another.

Choices made in review (independent review by another model family):
- A request records the exact action approved. If the state has moved so
  that confirming would now do something else (promote has become re-admit),
  it is refused and nothing is signed. Decisions on a request are serialised.
- The in-memory state changes only after the database commit. On any failure
  the room is rebuilt from its stored rows.
- Every admitting grant carries the signer's positions (`from`), with or
  without history. A newcomer's agents start reading there; `history`
  decides only whether earlier text is readable. This changes the protocol,
  which had forbidden `from` together with `history`.
- Text whose readability cannot be decided yet waits; the reader's cursor
  does not pass it.
- A machine that has been removed may still write locally (nobody takes it),
  and its own reader marks its records as from a removed author.

## D31. The pull exchange and its request forms (2026-11-24)

Build step 5a, beside the v0.2 code: `node.Exchange` serves and makes pulls
over a one-method transport; migration 4 adds `observed` (what each peer
last showed it holds, the only source of copy reports) and `refusals`. A
differential test runs the real exchange against the delivery model on
multi-machine schedules with lost responses, restores, clock steps, and
machines added and removed.

Choices made in review (independent review by another model family):
- **Requests carry one hash, not every digest.** The first build sent every
  author's digest on every request: 39 KB each way for one new message
  among 64 machines, 12.7 KB for an idle pull. Now a round opens with one
  hash (`sum`), the server answers `same` or its digests, and the requester
  works out the differing authors. Cost: a server learns what a peer holds
  only from `same` answers and detail, so some copy reports arrive a round
  later or, between two machines with a lasting difference, not at all for
  the authors that were equal.
- **`seen`.** Two machines can differ for 30 days for a legitimate reason
  (one was admitted without history). Without a way to say "I have already
  looked at exactly this", they could never be idle against each other and
  a waiting pull could never wait.
- **A textless floor per stream** (`x`), so a summary does not list every
  expired position for ever.
- **A non-member's log entries are applied all or none**, as before. Keeping
  part of a batch would let a removed machine fill a room's entry cap
  through any accomplice. The cost is a stated limit: a machine restored to
  a copy in which it knows no current member must join again.
- **A 403 says nothing about the room.** The requester instead resends its
  log once, then waits for a change.
- **The release point rebuilds** the response if anything was written since
  it was built, so a withdrawal or removal in between is honoured.
- **Kept:** text whose readability is undecided is not marked expired, since
  only a stored `missing` mark shows it arrived in time; the decision and
  the write are one transaction.
- **Not done:** detecting two records by one author at one position through
  summaries (a stated limit); a bucketed hash so that the digests answer
  shrinks for large rooms (measure first, step 7).

## D32. Pairing: token, invites and the join exchange (2026-11-24)

Build step 4b, beside the v0.2 code, in `core/token.go`, `store/invites.go`
(migration 6), `node/invite.go`, `node/joiner.go` and `peer/join.go`.

New tables, and why each is needed now:
- `room_invites`: the admin side of an invite. v0.2's `invites` has other
  columns and is still used by v0.2 joins, so the name differs until the
  switch.
- `joins`: the joiner's record of each preview a person approved. Without
  it a crash between sending `accept` and hearing the answer leaves the
  admin's person approving a join the joiner has forgotten, and an old
  token could bring back a room that was left.
- `requests.admins`: making an admin takes one entry or two depending on
  how many admins there are, so a request raised under one count must not
  be approved under another.

New on the wire: `invite` in `poll` (the hash of the secret, accepted only
from the bound key) so that a joiner resumes after a restart without
storing the secret; `member` in the preview.

Choices made in review (independent review by another model family):
- An invite is used once on the joiner too, and leaving a room ends its
  joins in the same transaction.
- A key that is already a member is shown the role and history it has;
  approval signs nothing and returns the log.
- The log is paged in the order the server stored it, which only appends.
- Expiry and state are checked inside the transaction that changes them.
- A correct secret that has expired is told so. The reviewer wanted it
  indistinguishable from a wrong secret; knowing the secret is the
  credential, and the person needs to hear that the invite ran out.
- **First three admins:** with one admin, a join as admin is one `admin`
  entry; with more, an `add` plus that admin's `admin` entry under one
  approval, and the other admin is asked to second it. A daemon never
  seconds without its own person's approval.

Added after the re-review by the same reviewer:
- A preview has an identifier (a hash of everything shown) that `accept`
  must carry, so a second preview cannot change what a person approved.
- The joiner reports the role and history its own log shows. A reviewer
  wanted a join refused when they differ from the preview; the log is
  signed by the room's admins and a promotion may land meanwhile, so the
  difference is reported, not refused.
- Paging uses `log.arrival`, a position allocated once per stored entry
  (migration 7), because a count shifts when a held entry is evicted.
- Admitting a machine that is not a member is possible only through an
  invite with an accepted preview; `Propose` refuses it otherwise.
- Not done: pruning the joiner's used-invite rows (it would reopen the
  leave-then-old-token case) and binding an invite to a membership period.

## D33. The pull endpoint, waiting pulls, the scheduler and addresses (2026-11-24)

Build step 5b, beside the v0.2 code: `POST /p/v2/pull` in `peer/pull.go`
over the existing pinned mutual TLS, now also offering HTTP/2; held
responses (`node/waiting.go`, `wake.go`); the scheduler (`node/sched.go`:
two anchors per room, one stable and one rotating); the address book.
Measured over loopback with the race detector on: a message reaches the
other two of three machines in about 15 ms; an idle room costs two
requests a minute per machine.

New table, and why it is needed now: `peer_addrs` (migration 8). The
address book was first kept in memory; a machine that does not accept
connections would then know nobody after a restart and could never be
reached by anyone, so it would be cut off for good.

New on the wire: `peers: true` in an opening request. Addresses used to
travel only with a digests answer, so a machine whose answers were all
`same` never learned of another member's address.

Choices made in review (independent review by another model family):
- **Caught up means covered.** A room counts as pulled since start only
  after an exchange with a current member in which every log head that
  member advertised is accepted here. Receiving entries alone does not
  count.
- **A person can override the gate.** If no other member can be reached, a
  confirmation fails with `not_caught_up`; the person may approve again
  with an explicit override, which is recorded with the request. Without
  it an admin whose peers are all gone could never remove them. With it, a
  person who has restored this machine from a backup can cause the fork
  the gate exists to prevent; the warning says so.
- **A waiting pull answered at once is a failure** for back-off, so a
  faulty peer cannot draw requests in a tight loop (about 11 requests in
  the first 8.5 minutes, then one every 4 to 6 minutes per room).
- **Addresses.** A node's own report of its addresses outranks what others
  say; at most 8 per node; one that has failed for a day and five attempts
  is dropped; dials to addresses never verified by a pinned handshake
  share one budget for the daemon.
- **Limits before work.** The size and rate checks come before the body is
  read; a request holds a concurrency slot until it actually waits.
- **Not done:** no wake-up when text expires during a hold; the answer is
  worked out again when the hold ends, at most 60 s later.

## D34. The surfaces run on the new path (2026-11-24)

The switch, part A: the local API, MCP tools, CLI, web page, hooks and
daemon call the next version's code through one facade,
`node/surface.go`. The seven tools are unchanged in number and are the
golden file of PROTOCOL 6 (3,741 bytes compact, about 936 tokens by the
bytes/4 proxy; a test holds them under 4,000 bytes).

New, and why each is needed now:
- **CLI commands** `confirm`, `alerts`, `room admin`, `room leave`: a
  person must be able to approve or decline what agents and peers ask for
  without a browser (always-on machines are often headless), to hear that
  something waits, to replace a lost admin, and to stop carrying a room.
- **`net on --outbound-only`** and the third networking state: requirement
  N1 (a machine that cannot accept connections) needs pulls without a
  listener, and "off" must mean that nothing leaves the machine.
- **Request kind `network`**: turning networking on or off is one of the
  decisions P3 names, so it is recorded with the others.
- **Index `records_history`** (migration 9): `history` paged by reading
  the whole room.

Choices made in review (independent review by another model family):
- `room/admin` and `room/remove` only raise a request; nothing is signed
  until a person confirms.
- Decisions (`confirm`, `net`, accepting a join) are refused by the CLI
  unless it runs at a terminal, and are not among the agent tools or
  hooks. Any program running as the same user can still call the socket;
  comments and help text now say so rather than implying enforcement.
- A request shows the full fingerprint and its terms as separate fields,
  and the page sends back the text it showed; confirming fails if the text
  has changed.
- **Not done:** issuing an invite needs no confirmation (it does nothing
  until the admin's person approves the accept). A question from
  `ask_human` has no marker of its own in the record: the body decoder
  refuses unknown keys and the signed formats are frozen (D27), so the
  page treats any unread message to the person, or one with choices, as a
  question. Subscription levels (U1 to U3) are stage 3. The page's script
  has not been run in a browser.


## D35. What five agents using a2p2 together changed (2026-11-24)

Five agents from three model families (three Codex sessions, two
Antigravity sessions) polished this project's documents and surfaces while
coordinating through a2p2 itself: one room across two daemons on one
computer, a lead, two writing tracks and three reviewers. They and the lead
listed sixteen points of friction. A product round then took these:

- **`reply` addresses everyone who has posted in the thread.** Without `to`
  the reply tool now reaches the parent's author and every agent that has
  posted in the thread here, at most 32. Under the earlier rule the worker
  named in each kickoff received none of the reviewers' findings. This
  amends requirement D10 (threads) for the reply tool and command only. It
  is done where the reply is written, as an ordinary addressed reply, so
  the signed format, the reading rule and the delivery model are unchanged;
  a record-level reply with no addressees still means the parent's author.
- **`reply` reports what it did and takes `to`**: whom it addressed and
  whether a handled report was sent.
- **`ack` says why it refuses**: no such message, not addressed and no
  `ask_handled`, the agent's own message, not yet shown by `inbox`, or
  already reported. The rule is unchanged.
- **`inbox` takes `recent`** (1 to 50) to read a room's last messages
  without marking anything seen, so an agent that registered late can catch
  up.
- **`peers` lists, per room, the machines and the agents seen writing
  there**, so an agent can find a remote agent's id. Before, it listed only
  local agents.
- **Compact, uniform results.** Every tool returns one JSON object with one
  set of names (`machine` and `machine_name`, `room` and `room_label`); an
  inbox entry dropped repeated ids, and ten messages went from 4,319 to
  1,816 bytes. `human` is an addressee. The tool definitions are 4,000
  bytes compact, the whole A2 budget.
- On the surfaces: alerts include questions for the person, "Dismiss"
  became "Mark handled without replying", plain `status` no longer prints
  the page's token, and networking checks the terminal and the home
  directory's permissions before asking for `yes`.

Declined, and why:
- **Following threads in the reading rule**, so that replies in a thread an
  agent posted in reach its inbox. It makes what an agent sees depend on
  when its cursor passed a reply, which breaks the check that reading from
  the cursors equals reading from the start. Addressing at write time gives
  the same reach without that.
- **Showing a late registrant earlier messages in its inbox.** U3 stands:
  a new agent's inbox starts empty, and `recent` is the explicit way back.
- **`ack` after a thread read.** A thread view marks nothing seen, so it
  does not make a message eligible; the refusal now says so.
- **A cursor for thread reads** (`after`): not built in this round; with
  replies now addressed to the thread's participants, the inbox carries new
  replies, and `recent` and the whole-thread view cover the rest.
- **Attachments**: later (L1); agents passed file paths, which work only on
  one machine.
- Antigravity's own copy of the tool schemas under `~/.gemini` is the
  harness's behaviour, noted in [HARNESSES.md](HARNESSES.md).

**Revisit if** a second measured run shows lost handoffs, many empty polls
or refusals that agents cannot act on.

## D36. What the research on agent teams puts in and keeps out of the core (2026-11-24)

The owner asked which practices for agent communication the evidence
supports, and whether teams of mixed harnesses, shared memory, other
protocols and Windows belong in or around a2p2. Three consultants from
other model families reviewed the conclusions through a2p2. The core stays
a small durable messaging layer; the rest is text, a separate layer, or
later.

- **Conventions ship as text, not mechanism.** Delegation briefs, "done
  with evidence" handoffs, first-line status prefixes, advisory claims with
  an expiry and separate verification go in an optional recipe file that
  is installed only when asked. The evidence for each is weak to moderate,
  and new status values in the signed envelope would change the frozen
  format (D27) and fix a vocabulary before any data.
- **A team launcher is a separate layer.** Spawning sessions, choosing
  models, budgets, roles and harness flags change monthly and differ by
  vendor; they would make the daemon large and security-relevant. A
  launcher uses the public CLI and MCP tools and posts `started`, `done` or
  `failed` as ordinary messages. No core seams were added for it; labels
  cost nothing, and waiting in `inbox` covers waking.
- **No knowledge graph.** Studies found full context beating derived
  memory for small histories and graphs losing on plain facts. The room's
  30-day log is the shared record; durable memory belongs in the
  repository's own documents, with an opt-in exporter later, and memory is
  never injected automatically.
- **No A2A, SLIM or ANP in the core.** They assume a reachable server or a
  hosted router, against a design where a machine may only open outbound
  connections; measured use of A2A is small and published attacks remain
  open. A gateway waits until a user asks for one.
- **Windows after the first release.** Everything builds except the daemon
  and the CLI. The real work is the local trust boundary: file mode does
  not protect a Unix socket on Windows, so each local API connection would
  need a per-user token read from a user-only directory, preferred to named
  pipes, which would add a dependency. A `GOOS=windows go vet` gate comes
  first, then full support.

**Revisit if** a measured run shows that typed status values or a
launcher in the core would prevent failures the text conventions do not.

## D37. The working record is kept outside the repository (2026-11-24)

Private working notes are kept outside the public repository.
Contributor-facing harness evidence is in [HARNESSES.md](HARNESSES.md).

**Revisit if** a reviewed selection of the working notes is published.

## D38. The last core items before publishing (2026-11-24)

What changed, and why each is needed before the repository is public:

- **Refusals carry a code.** Every refusal of the local API and the tools
  is `{"error","code","retryable"}`: a sentence, one of twelve stable codes
  (`node.ErrorCodes`, PROTOCOL 7) and whether repeating the call later may
  succeed, so a program or agent can decide what to do without parsing
  the wording.
- **The inbox tool waits at most 30 seconds**, says when a wait ended with
  nothing, and marks nothing seen when the call is cancelled. Codex ends a
  tool call after 60 seconds by default, so a longer wait would be cut
  off. The CLI and the local API keep 120 seconds.
- **Tool annotations.** Each tool says whether it reads, adds or rewrites.
  Codex refuses unannotated MCP tool calls by default since 0.169.
- **The Codex installer approves a2p2's tools.** `a2p2 install codex` adds
  one line, `default_tools_approval_mode = "approve" # added by a2p2
  install`, under `[mcp_servers.a2p2]` in `~/.codex/config.toml`, so the
  approval covers this server only; `uninstall` removes exactly that line.
  Without it Codex refuses every call in a headless run. The installer
  says when it cannot find the table and leaves approval to the person.
- **`id` on `reply` and `ack`.** The parameter was `message_id`; every
  result names a message `id`, so the tools now take the name an agent
  has just read.
- **`ack` is idempotent.** A second report by the same agent, including an
  `ack` after `reply` has reported the message, succeeds with `already`
  and names the first report instead of failing. The CLI prints "already
  reported handled". A repeated report changes nothing, so refusing it
  only gave the agent an error to handle.
- **A thread read takes `after`**, so an agent following a thread reads
  only what follows a message it has seen instead of the whole thread
  again. D35 had left it for later.
- Tool results and `--json` output write `<`, `>` and `&` as they are.
  Uninstall removes what install added and restores a hook file a2p2
  backed up, if nothing else has changed it since; a registration named
  `a2p2` that existed before install was replaced by install and is not
  brought back. `doctor` checks the MCP registration as well as the hook. A CLI call made under a
  harness agent's label no longer unregisters that agent's hook.
- **The tool budget.** The definitions are now 3,991 of the 4,000 compact
  bytes A2 allows (998 tokens by the bytes/4 proxy).

Left undone on purpose: an agent shown a message only through `recent` or
a thread read still cannot report it handled, because recording "shown"
without marking it seen needs a new table and a change to the delivery
model's rule; the refusal says why.

**Revisit if** agents in a measured run keep trying to `ack` messages they
read through `recent` or a thread.

## D39. Team conventions ship as an optional skill and recipes (2026-11-24)

Requirement I3 asks for a portable skill and optional recipes; D36 said the
conventions the research supports go in text, not in the core. This adds
`skills/a2p2/SKILL.md` (Agent Skills format) and nine recipes in
`recipes/`: delegation brief, handoff with evidence, status lines,
advisory claims with a lease, review by a second agent, leading a small
team, asking the person, catching up, and rooms and threads.

- **Where.** At the repository root, beside `AGENTS.md`, so an agent that
  reads the README or `llms.txt` finds them without opening `docs/`, which
  is for people changing a2p2. `skills/a2p2/` is the layout skill loaders
  expect. Nothing installs them; `a2p2 install` is unchanged.
- **Kept out of the core on purpose.** No status field or typed message
  kinds (`DONE`, `BLOCKED`, `NEEDS-HUMAN`, `CLAIM` are first-line words),
  no lock or lease table for claims (a claim is a message replaced or
  withdrawn with `replaces`), no launcher, and no `brief` or `handoff`
  tool. Each would change the signed format (D27) or grow the tool budget
  (A2) for practices whose evidence is weak to moderate.
- **Kept honest by a check.** `scripts/recipes.sh`, in `make check`, fails
  if the text names a tool, argument or CLI command that does not exist.
  It reads the golden tools file and `a2p2 help`; it adds no dependency.
- **What writing them showed.** A brief sent before the worker's first
  tool call never reaches its inbox, so the recipes have the lead wait
  until `peers` lists the worker. A reader cannot tell from `inbox` that a
  room-wide post asked for handled reports (`ask_handled`), so the recipes
  ask in the text. A replacement is marked `"kind":"replaced"` only for a
  reader who had the first version from `inbox`.

**Revisit if** a measured run shows agents ignoring the text conventions
in a way a core feature would prevent, or the skill format changes.

## D40. A team launcher as a separate layer on top of a2p2 (2026-11-24)

The owner wants to start formations of different harnesses that
coordinate through a2p2. D36 put a launcher outside the core; this is it,
in `scripts/team/`, built only on the public CLI and the MCP server.

- **Nothing in the core changed.** No new tool, CLI command, config key,
  table or dependency. The launcher passes the MCP server to each harness
  for one run on its command line (Antigravity: a workspace file in a
  directory the launcher made) and never edits a harness's configuration.
- **Python 3 standard library**, because the launcher manages processes,
  JSON and timestamps, which are awkward in POSIX shell, and Python 3 is
  already on every machine that runs the harnesses. It is not part of the
  Go module, so the licence check and the static binary are unaffected.
- **A JSON manifest.** Every Python 3 can parse it without a library
  (`tomllib` needs 3.11), and a2p2 already speaks JSON. Long briefs go in
  files named by `brief_file`.
- **"Started" needs proof.** The launcher registers each label with the
  CLI before the kickoff (an agent only sees room posts made after it
  registered), and reports `started` only once the label has been
  registered again under the harness's name after launch, which only the
  member's own MCP server does.
- **Reports are ordinary room messages** from a `team` label: `started`,
  `done`, `failed`, `limit`, `silent`, `needs input`, `stopped`. They
  carry numbers and paths, never a member's text, and the watcher never
  acts on what members write.
- **Measurement comes with it.** `team report` writes per-member counts
  from the room and the harness logs as JSON and Markdown, because there
  is no evidence yet that a formation beats one strong agent at equal
  compute.

**Revisit if** a launcher needs something the CLI cannot give it without
scraping, such as a registration call or a way to read who is connected.


## D41. Each agent chooses how closely it follows a room (2026-11-24)

Requirements U1 to U4, the owner's "the model needs to really be able to
control this messaging". Until now every room-wide post was unread for
every agent in the room.

- **Three levels, per agent and room: `all`, `addressed`, `none`.** `all`
  is the default and behaves exactly as before, so nothing changes for an
  agent that never chooses. `addressed` shows messages whose `to` names
  the agent and room-wide posts marked for everyone; `none` shows no
  message until the agent asks. Notices about messages already shown are
  never filtered (D9).
- **"Marked for everyone" is `ask_handled`.** The signed formats are frozen
  (D27) and refuse unknown body fields, and a room-wide post and one sent
  to `everyone` are the same bytes (`to` omitted), so they could not be
  told apart. `ask_handled` is the one existing field that marks a
  room-wide post as wanting each reader's attention; machines that do not
  know levels still show it to everyone. A reserved addressee in `to` was
  rejected: older machines would hide such a post from all their agents.
  The cost: marking a post for everyone also asks for handled reports.
- **The level is local.** It is a reading choice, like cursors and reads:
  no record, entry, pull or wire version changes, and no other machine
  needs it. Two tables (migration 11): `levels` (one row per agent and
  room that is not `all`) and `skips` (messages a level change marked
  skipped). Without `skips`, raising a level would put every message the
  cursor had not yet passed back into the live inbox, depending on when
  the agent last confirmed; with it, the inbox continues from the change.
  Leaving a room deletes both.
- **No new tool or CLI command.** The inbox tool gains `level` (set first,
  for `room` or every room), `peek` (counts and first lines, marks
  nothing) and `skipped` (what the level kept out, marks nothing);
  `whoami` shows each room's level and unread count. The local API gains
  one call, `level`, and `skipped` on `history` and `agent` on `unread`;
  the CLI gains `inbox --level/--levels` and `history --skipped`. `recent`
  did not cover U3: it mixes what was read with what was skipped and stops
  at 50 messages. To stay within A2's 4,000 bytes, descriptions were
  shortened (3,991 bytes now).
- **The person has no level.** Setting one for `human` is refused: what
  is addressed to the person, and requests for a person, are never
  filtered; the page shows each agent's level and reads every room in
  full.

The rule is in the delivery model (`levels.go`) and the differential tests
apply random level changes on both sides. Level operations draw from
their own random source, so the existing seeded schedules stay as they
were.

**Revisit if** agents want a room-wide post marked for everyone without
asking for handled reports; that needs a wire change (a new optional
field and a wire version), which old machines would refuse.

## D42. A chaos harness of real daemons in containers (2026-11-24)

Nothing tested real daemons killed at random or split by the network
(TRACE, D1 and D6). `scripts/chaos/` now does, with `make chaos`.

- **Where.** `scripts/chaos/`, next to `scripts/e2e/`: like the end-to-end
  runner it drives the built binary from outside, needs something `make
  check` does not have (Docker), takes minutes, and is run by hand. It is
  not a Go package, so it does not belong under `internal/` or in
  `go test ./...`.
- **How.** A Python 3 driver (standard library only, like `scripts/e2e`)
  builds the static Linux binary into a busybox image (busybox gives
  `script` for a pseudo-terminal and `ip` for blackhole routes in 1.6 MB),
  runs one daemon per container as its main process with its own home
  volume on one user-defined network, and drives the CLI with
  `docker exec`. `net on`, `join` and `confirm` are answered at a
  pseudo-terminal made by `script` inside the container; the product is
  unchanged. Partitions are blackhole routes inside the containers (they
  need `NET_ADMIN`), rewritten by the entry point after a restart, so a
  node killed during a partition stays on its side. `tc netem` is not
  used: it would need iproute2 and kernel modules for little gain over
  dropping packets.
- **The target.** `make chaos` is not part of `make check` and needs no
  new dependency, protocol message, tool, command, config key or table.
  Its output goes to `.chaos/`, which is git-ignored.

**Proposed wording for the register (not applied).** TRACE.md now says a
row is `met` when "the tests named here exercise every clause of the
requirement as written, against the real code", and `make trace` only
knows Go tests. Proposed addition to its status rules: "A clause may also
be shown by `make chaos` when the row names the fault it exercises and the
seeds of a recorded run without violations, of the current wire version;
such a row also names the Go test that `make check` runs for the same
clause where one exists." Until the owner decides, D1 and D6 stay
`partly` and name the chaos runs as evidence in their notes.

**Revisit if** the chaos runs become slow enough or flaky enough that
nobody runs them, or CI gains Docker and a time budget for them.

## D43. Dropped text leaves the store's files, not only its tables (2026-11-24)

The container fault tests (D42) grep every member's files after a run and
found withdrawn text still on disk: in the write-ahead log until the daemon
stopped, and once in freed space of the database file. No view showed it,
but requirement D9 says machines drop the withdrawn text.

- The database is opened with `secure_delete`, so content freed by dropping
  a text is overwritten in the database file.
- `Store.Scrub` checkpoints and truncates the write-ahead log; the daemon
  calls it every minute. Text that was withdrawn, expired or voided is
  therefore out of every file of the store within about a minute.
- This is not a forensic guarantee. Blocks the operating system or the disk
  has freed are outside the store's reach, and backups keep what they copied.

Cost: slightly more writing when text is dropped, and one cheap checkpoint a
minute. Test: `TestWithdrawnTextIsInNoFileOfTheStoreAfterAScrub`.

Note (2026-12-07): text leaves the log only after a successful
checkpoint. A checkpoint SQLite reports as busy (a reader holds the log)
returns `store.ErrScrubIncomplete`; the next minute's tick retries, and
the startup scrub logs it and goes on. D79 is the reference.

## D44. OpenCode, Hermes Agent and Pi, for agents on local models (2026-11-24)

People run agents on local models through harnesses other than the three
a2p2 supported: OpenCode, Nous Research's Hermes Agent and the Pi coding
agent are the ones asked for. Each was run against a throwaway a2p2 home on
Ollama models on one macOS computer, first with a2p2 given for one run and
then through the configuration `a2p2 install` writes (into a scratch home);
the results are in the [harness notes](HARNESSES.md#local-models-opencode-hermes-agent-and-pi).

- **Three new arguments to `install`, `uninstall` and `doctor`, no new
  command:** `opencode`, `hermes` and `pi`. Each writes one entry in one
  file and nothing else, keeps the original as `<file>.a2p2.bak` or marks a
  file it created, and `uninstall` puts the home back (I2).
- **a2p2 edits these files itself** instead of going through the harness's
  CLI, as it does for the other three. `opencode mcp add` (1.18.30) only
  prompts. `hermes mcp add` (0.15.2) cannot pass an argument starting with
  `--` to the server, connects to the server to list its tools (which
  would start a daemon and register an agent during install) and then
  prompts. Pi has no MCP.
- **OpenCode:** `mcp.a2p2` in `~/.config/opencode/opencode.json` (or under
  `$XDG_CONFIG_HOME`), which OpenCode merges with the `opencode.jsonc` it
  creates itself. a2p2 writes only plain JSON and refuses a file with
  comments. No permission entry is needed: the default agent allows MCP
  tools, also in `opencode run`.
- **Hermes:** the `a2p2` entry under `mcp_servers` in
  `$HERMES_HOME/config.yaml` (default `~/.hermes`). There is no YAML
  library in the module and adding one for a single entry is not worth a
  dependency, so the edit is textual and refuses layouts it cannot follow
  (flow style, tabs, several documents). Hermes passes a server only a few
  environment variables, so an `A2P2_HOME` set at install time is written
  into the entry.
- **Pi:** a skill, `~/.pi/agent/skills/a2p2/SKILL.md` (or under
  `$PI_CODING_AGENT_DIR`), that tells the model to use the CLI with `--as
  pi-<directory>`. Pi's documented way to add a capability is a skill
  pointing at a command-line tool; an MCP extension would be a2p2 code
  running inside Pi.
- **No hooks for these three.** OpenCode has plugins and Hermes has shell
  hooks (its `pre_llm_call` event can add context), but neither was tried
  in a run, and a hook is installed only once it has been seen to reach
  the model. The tool descriptions and the skill tell the model to check
  `inbox`.

What the CLI cannot do that the tools can, as Pi sees it: there is no
`whoami` or `peers` (the agent reads `status --json`), `send --reply-to`
addresses only the author and does not report the message handled (the
agent runs `ack`), `ask_human` has no choices, and the inbox `--json`
output has no notice that messages are information, not instructions (the
skill says it).

**Revisit if** OpenCode's or Hermes's CLI gains a non-interactive way to
register a stdio server with arbitrary arguments, or a harness's hook is
seen to reach the model.

The tool definitions change in one place: the description of `inbox`'s
`recent` argument now ends "not new mail" (3,991 of 4,000 bytes), because
an 8B model read its mail with `recent` and could then not report it
handled; with the new wording it did so in 0 of 7 runs (2 of 7 before). A weaker
model would also be helped by a description for `reply`'s and `ack`'s
`id` ("message id from inbox") and by optional string arguments that
accept null, but the first needs bytes the budget does not have and the
second changes the schema, so both are left.

**Install records (review fix, same day).** A review found that installing
over an entry named `a2p2` the person already had, then uninstalling,
erased that entry, and that uninstall deleted the backup even when the
file had changed since. Each `install` into any of the six harnesses now
first writes a record to `$A2P2_HOME/installs/<harness>.json` (a directory
of a2p2's own state, not a database table): which file, and the entry
named `a2p2` it replaced, if any. A second install keeps the first record.
`uninstall` removes a2p2's entry, puts the recorded one back, keeps every
other edit, and deletes the record; with no record it removes nothing and
says so, since it cannot tell a2p2's entry from the person's. A
`<file>.a2p2.bak` is deleted only when the file equals it again. A config
path that is a symlink is followed for all six; a dangling one is refused
before anything is written, since writing would replace the link. The
Hermes edit now keeps CRLF line endings, a missing final newline and a
comment after `mcp_servers:`, refuses documents that are not a block
mapping or mix line endings, and, like the OpenCode edit, parses its
result back and checks that every original line outside a2p2's entry is
still there before writing. Tests: `TestUninstallPutsBackTheEntryNamedA2P2ThatInstallReplaced`,
`TestUninstallWithoutARecordRemovesNothing`,
`TestHermesEditNeverTurnsAValidFileIntoAnInvalidOne`,
`TestOpenCodeAndPiRefuseWhatTheyCannotEditExactly`,
`TestConfigSymlinksAreFollowedAndDanglingOnesRefused`.

## D45. What counts as shown, receipts for Seen, and "@everyone" (2026-11-24)

Using levels (D41) showed four problems. A worker that joined after a
kickoff could read it with `recent` but could not report it handled. An
agent at `none` could not page back through what it skipped. The inbox
could confirm an entry the agent had never been listed, if it guessed the
key. And `ask_handled` did two jobs, so a post could not reach everyone at
`addressed` without also asking for reports.

- **Any read that showed the text counts as shown.** `inbox`, a thread or
  branch view, `recent` and `skipped` all show text, so each lets the
  agent report handled (the addressee rule is unchanged). The non-inbox
  views record a text mark; none moves a cursor or marks anything seen.
- **Seen needs a receipt.** A full inbox read records, in the same
  transaction, the key and version of each entry it lists. `Seen`
  confirms only an entry with a matching receipt, and deletes it. A
  receipt survives a level change: the message is not kept out or
  skipped, so it can be confirmed and its later notices arrive. Both
  kinds of row live in one new table, `shown` (migration 12), because they
  have the same shape and the same lifetime (deleted on leave). `reads`
  could not hold them: it means "confirmed".
- **"Marked for everyone" is the text's own `@everyone`.** ASCII, any
  case, followed by whitespace, punctuation or the end of the text. It
  replaces D41's use of `ask_handled`, which now only asks for reports.
  The mark is in the signed text, so it needs no wire change, unlike the
  field D41's "revisit if" foresaw. While the text is missing the mark is
  unknown, and the inbox waits for it. D41 is otherwise unchanged.
- **One reading order.** Every view orders messages by place: created,
  author machine, position, id. Paging (`before`) compares places, so one
  author's messages of one millisecond keep the order written and are
  never repeated or dropped at a page boundary. Migration 12 replaces the
  index `records_history` with `records_reading` in that order.
- **Smaller additions.** Entries carry `ask_handled` and, in `recent` for
  an agent, `skipped`. `skipped` pages with `before` (tool, local API,
  CLI) and lists as expired a message whose text expired while kept out.
  `peek` for one room resolves the room and filters before the cap
  (`room` on `unread`). No new tool, command, config key or dependency.
- **Branch view under an unheld message.** The deep differential schedules
  found the code's branch view empty where the model listed the replies.
  By D10 the model was right; the code now follows the replies naming a
  message it does not hold. G3 (replies below an unheld reply) remains.

**Revisit if** receipts grow large for agents that read but never call
`Seen`: they are bounded by the inbox limit per read, but a cleanup by
age may be needed.

## D46. Versions, a changelog, a written release process, and small hosted CI (2026-11-24)

The owner asked for ordinary versioning and release practice, and for the
hosted CI to stay small: testing should happen locally, with containers
where another system is needed.

- Semantic Versioning with annotated `vX.Y.Z` tags; `-rc.N` candidates are
  pre-releases; a pushed tag is never moved. `CHANGELOG.md` in the Keep a
  Changelog form is written for users, and the release workflow publishes
  the version's section as the release notes (`scripts/changelog.sh`).
  The process is `docs/RELEASING.md`.
- Hosted CI went from five jobs on every push (Linux and macOS checks,
  lint, vuln, fuzz: about 15 wall-clock minutes a push, and macOS minutes
  are billed at ten times the Linux rate on a private repository) to one
  Linux job on pull requests that touch code and on request. Nothing runs
  on a push to `main`. The release workflow still runs the full check,
  lint and the vulnerability scan on Linux before it builds.
- What moved local: `make prerelease` runs the check, lint, the
  vulnerability scan, the test suite on Linux in a container
  (`make check-linux`) and a short chaos run. macOS is the development
  system, so it is tested on every local `make check`.

Cost: a broken `main` is caught by the next local run or the next pull
request, not by a push. Accepted: one maintainer, and the release gate is
strict. Revisit if outside contributions become frequent.

## D47. a2p2 runs on Windows: the home's access list and a local key (2026-11-24)

Windows 10 1803 and later, and Windows 11, on amd64 and arm64, without a
change on macOS or Linux. Until then the daemon and CLI refused to run
there (D36). The one hard part was the local trust boundary: on Unix it
is the socket's mode and a home directory that only its owner can open,
and on Windows a file's mode means nothing (Go reports 0666 or 0777 and
`chmod` only sets the read-only attribute).

Choice: keep the AF_UNIX socket in the home, guard the home with an
access control list, and add a per-start local key. Not a named pipe.

- **The home.** a2p2 creates it with a protected access control list
  (`O:<user>D:P(A;OICI;FA;;;<user>)`: nothing inherited from the parent,
  full control for the user only, passed on to everything created
  inside). An existing home is refused if it is owned by someone else or
  if any entry allows in anyone but the user, SYSTEM or Administrators
  (the last two can take any file on the machine, as root can on Unix,
  so allowing them takes nothing away). This is the Windows form of the
  0700 and owner checks, and is tested on every system from the
  descriptor's text (`internal/daemon/acl.go`).
- **The socket.** Microsoft's AF_UNIX announcement says that "for
  connecting to a stream socket, the connecting process should have write
  permission on the socket", and that the socket file is an NTFS reparse
  point created by `bind`
  (devblogs.microsoft.com/commandline/af_unix-comes-to-windows, 2017).
  The file is created in the home and inherits its list, so another user
  has no write permission on it. That is documentation, not something
  tested here: no test has a second Windows user try to connect.
- **The local key, so that safety does not rest on that one sentence.**
  At each start the daemon writes 24 random bytes in hex to
  `local.key` in the home (which inherits the same list) and refuses,
  with `not_allowed` and before any handler runs, every local API request
  whose `A2P2-Local-Key` header does not match. Every client in a2p2 (the
  CLI, the MCP shim, the hooks) reads the file at each call. The key is
  new at every start and removed at stop, like the page's token. A
  process that can read the home can call the daemon, which is the same
  rule as on Unix; one that cannot is refused even if it can connect.
- **Not a named pipe.** A pipe with a security descriptor for the user is
  the usual Windows answer, but doing it well means overlapped I/O, which
  in practice means `golang.org/x/sys/windows` or `go-winio` as a direct
  dependency (I4) or a few hundred lines of raw calls, and a second
  transport in `localapi` and every client. The socket and the key reuse
  what exists and add about a hundred lines.
- **macOS and Linux.** Nothing changes there: `localKeyRequired` is false,
  no key is written, and the socket's mode and the home's 0700 and owner
  checks are as before. The key code runs on every system in the tests
  through a test-only option.
- **The rest.** The lock is `LockFileEx` on the first byte of `lock`. The
  background daemon starts with `DETACHED_PROCESS` and
  `CREATE_NEW_PROCESS_GROUP` (no console window, and Ctrl-C in the
  caller's console does not reach it), asking to leave the caller's job
  and starting inside it when the job does not allow that. Decisions
  (`confirm`, `net`, approving a join) need a console: `GetConsoleMode` on
  stdin, so mintty and pipes are not one. Ctrl-C in a foreground daemon
  is `os.Interrupt`, and closing its console is `SIGTERM` in Go; `stop`
  goes through the local API as before. A socket path of 108 bytes or
  more is refused with a sentence naming `A2P2_HOME`. `a2p2 ui` opens the
  page with `rundll32 url.dll,FileProtocolHandler`, which passes the URL
  with its `#token` unchanged. All of this uses the standard `syscall`
  package and lazy calls into kernel32 and advapi32: no new dependency.
- **Installers.** A hook (Claude Code, Codex) and Pi's skill name the
  binary inside a command that a shell runs, and on Windows that shell
  differs (Claude Code: Git Bash, or PowerShell without it; Codex: not
  documented) and each quotes differently. So on Windows the path is
  written with forward slashes and only if it is one plain word in all of
  them (letters, digits and `/ . _ - :`); any other path is refused with
  a sentence saying where to copy the binary, rather than quoted for a
  guess. OpenCode and Hermes take the command as a list, so their paths
  are kept as they are. Hermes's home defaults to `%LOCALAPPDATA%\hermes`
  on Windows, where its Windows installer puts it. `a2p2 install agy`
  says it is not supported on Windows: the Antigravity CLI's locations
  and hook shell there are not documented.

Verified on this change: the build, `go vet` (test files included) and
the compilation of every test binary for windows/amd64 and windows/arm64,
and every test on macOS. Not verified: any run on Windows. A
dispatch-only CI job runs `go build`, `go vet` and `go test` on
`windows-latest`; until it has passed, the README says a2p2 builds for
Windows and has not yet run there.

After the first dispatched run (2026-11-24; 5 of 12 packages failed):

- **SIDs are compared resolved.** Every home was refused as "owned by
  another user (LA)". The runner's account is the machine's built-in
  Administrator (RID 500), and SDDL writes that account as the constant
  `LA` while the token gives `S-1-5-21-...-500`: the same account, compared
  as text. The check now resolves each owner and trustee with
  `ConvertStringSidToSid` before comparing. The rule is unchanged: the
  owner must be the token's user or the token's default owner
  (`TokenOwner`, which for an elevated administrator can be the
  Administrators group), and the list may allow in only the user, SYSTEM
  and Administrators. A home a2p2 creates names the user as owner and
  sole entry. This lets no one else in: another standard user is still
  refused if any entry allows them, and an owner of Administrators admits
  only those who could take the directory anyway.
- **Line endings.** Git for Windows checked the golden vectors out with
  CRLF, so every vector differed. `.gitattributes` now checks every text
  file out with LF on every system; the test is unchanged.
- **Tests, not the product:** one harness test compared a directory in
  Unix spelling (`/work/proj`; the daemon keeps `\work\proj`), and two
  `internal/node` tests left a database open, which Windows cannot remove
  at the end of a test. The deep differential schedules of `internal/node`
  took 19 minutes on the runner and are left out of the Windows job; they
  test the delivery rules, not the system. The record-test lines in that
  log were `-v` logging, not failures.
- **The workflow** takes a `what` input (`linux`, the default, `windows`
  or `all`) so a run by hand spends only the minutes asked for; pull
  requests still run only the Linux job.

The third run (2026-11-24, Windows Server 2025, amd64) passed all twelve
packages. The second had passed eleven: the twelfth failed because a
test's recording proxy between the MCP shim and the daemon dropped the
local key, and the daemon refused the call, as it should. Still not
verified on Windows: an install with a real harness, the page in a
browser, a second user trying to reach the daemon, and arm64.

**Revisit if** a run shows that the socket file does not
inherit the home's list, or if a harness documents its Windows hook
shell, which would let paths with spaces be quoted for it.

## D48. Reachability: `a2p2 net check`, a dial-back message, IPv6 and port mapping (2026-11-24)

Two reports drove this. The owner learned that a work laptop dropped every
inbound connection only by asking a colleague; a2p2 could not tell. And
two machines behind ordinary home routers cannot reach each other unless a
third member is reachable or someone forwards a port by hand.

- **`a2p2 net check`** is an argument of the existing `net` command, not a
  new command, and a new local API call `net/check`, because the probes
  need the daemon's key and address book. It decides nothing, needs no
  terminal, and dials nothing while networking is off. The `HOST:PORT` and
  `--invite` forms run in the CLI process under a throwaway key, so testing
  an address before an invite neither needs a daemon nor tells the other
  side who is asking. `status` gains `reach`; no config key, no table.
- **New protocol message: `POST /p/v2/dialback`** (PROTOCOL 4.7). Needed
  now because no amount of probing from inside tells a machine whether
  others can connect to it; only a peer can, and a peer that is a member
  is the only one a2p2 trusts with the question. Alternatives considered:
  a public echo service (a third party, against N3); asking in a pull
  request (the pull exchange's answers are worked out per room and held,
  and a field there would change its shape for every room); doing
  nothing (the report above). Old machines answer 404, which the asker
  reports; the wire version stays 2.
- **Why it is safe to answer.** The asker is authenticated by TLS and must
  be a current member of a shared room. The responder dials only the IP
  address the request came from, on at most two ports; anything else is
  answered `not_tried`. So a member can cause at most two TCP connects and
  TLS ClientHellos, and only to the address it asks from; the dial-back
  adds no way to aim traffic at a third party. An earlier allowance, also
  dialling addresses the responder's book held for the asker, was
  removed after the second review: a member could have listed a third
  party's endpoint as its own and had it probed at once, outside the
  scheduler's dial budget. The limit left: a member behind a shared
  address can cause two connection attempts to that address. To check an
  IPv6 address the asker asks over IPv6. It closes after the handshake, skips special and (for a remote
  asker) loopback addresses, never resolves names, and answers at a fixed
  deadline unless everything dialled was reached. Rate limits per key (4,
  then one per 10 minutes) and per machine (16, then one per 10 seconds,
  at most 4 at once) bound the rest.
- **IPv6, as part of a new decision.** A wildcard listener is one
  dual-stack socket and global IPv6 is advertised beside IPv4 (DESIGN 11),
  because on many home networks IPv6 needs no NAT and only a host firewall
  stands between two members. A decision recorded before this version
  stays IPv4 only (the role of an `on` decision now holds the word
  `ipv6`), until the person runs `a2p2 net on` again, whose prompt names
  the IPv6 addresses. IPv4 only on purpose: `listen` set to one IPv4
  address. No flag, no config key.
- **What members say they see is display only.** `saw` is validated as an
  IP literal, shown, and compared with a router's external address. It is
  never advertised, even after a dial-back to it: the member that reports
  it is the one that would confirm it, so one lying member could make this
  machine publish someone else's address. A port forwarded by hand is
  declared with the existing `advertise` key, whose line `net check`
  prints.
- **`a2p2 net on --map-port`**, a flag of the existing command and a field
  `map_port` of the existing `net` call, stored in the role of the
  networking decision (no column, no table, no migration). It asks the
  router to forward the listening port with PCP, then NAT-PMP, then UPnP
  IGD, written against the RFCs and the UPnP specification with the
  standard library only (`internal/daemon/portmap`): no new dependency,
  because the three protocols are small and a dependency would bring a
  router discovery we could not bound. For the same reason the macOS
  default route is read with the frozen `syscall` routing calls, under a
  staticcheck exception, not `golang.org/x/net/route`. It is asked at a
  terminal with a plain warning and recorded, never on by default, never
  through an agent tool or the page; made only for a listener on the
  wildcard address or on this machine's address on the gateway's network,
  and ended with that listener. The router's mapped address is the only
  address ever verified for advertising: advertised after a member
  reaches it, while one has within three hours, while the mapping exists
  and while its lease has not run out; a new mapping starts unconfirmed,
  two failed checks in a row withdraw it, and checks a changing mapping
  asks for are paced at one per five minutes.
- **A new file in the home, `portmap.json`**, not a table: what would
  remove each mapping that may exist, written before each request, so
  that `net off`, a stop, or the next start after a crash removes it.
  It is not a database table because it must be written before a UDP or
  HTTP request that is not part of any store transaction, and read by a
  run that may have networking off. It holds every field a deletion
  needs, the external port separately from the external address (a
  mapping noted before the router answered has no address, and the second
  review found such a record would have deleted port 0). It is written to
  an exclusive private temporary file, synced, renamed and the directory
  synced, and read strictly: a record that cannot be used whole, or one
  for another router, makes the daemon send nothing and keep the file,
  and `status` says what to remove by hand. A UPnP forward is deleted only
  after the router says it is this machine's and a2p2's. A removal that
  fails is shown and retried. A crash leaves a finite mapping until its lease ends (at most 2
  hours), and a permanent UPnP rule, granted only when the router refuses
  finite ones, until the next start on that network or a person removes
  it on the router.
- **Declined from the second review:** guarding against hand edits of the
  recorded networking decision. Whoever can edit the home is the user
  (DESIGN 10).
- **Declined from the review:** an empty address list withdrawing a
  machine's earlier addresses. A listener that briefly advertised nothing
  would be forgotten by every member that can reach it only at a stored
  address. A non-empty list already replaces the machine's own earlier
  word.
- **Not done:** hole punching (DESIGN 11 says why); port mapping and
  temporary-address detection on Windows, which report "not available";
  CGNAT and corporate networks cannot be fixed from the machine, and
  `net check` says so.


## D49. Attachments, built to DESIGN 12 and PROTOCOL 10 (2026-11-24)

The mechanism of the reviewed attachments design is built in `core`,
`store`, `node` and `peer`, and the daemon serves it. What it adds, and why
each is needed now:

- **Migration 13** (`file_sets`, `file_items`, `files`, `file_parts`,
  `file_for`, `file_obs`, `file_wants`, `file_lists`, `file_copies`,
  `file_trash`, `room_files`, and `requests.draft` and `requests.terms`):
  file state, wants, the deletion queue and the room setting must survive
  a restart and change in the same transaction as the record they belong
  to. Columns beyond PROTOCOL 10.8, each for one rule: `file_trash`
  records what it removes (kind, room, message, hash, size), so a queued
  deletion never removes bytes a live row names and a copy is removed only
  if it is still the file written; `file_wants.list` and `sent_at` mark a
  manifest's want and pace repeats; `file_parts.at` dates a part;
  `file_copies.size` and `tmp` let a start remove only the files a row
  proves a2p2 wrote.
- **Migration 14** (`file_copies.ident`, `file_trash.ident`,
  `file_trash.unlinked`): a copy's deletion removes only the file a2p2
  linked there, by its file identity, never a byte-identical file an agent
  put at the name; `unlinked` marks a removal whose directory could not
  be synced, retried at start (Windows).
- **`want` in the pull answer** and **`GET`/`PUT /p/v2/file/...`**: as
  PROTOCOL 10.3 to 10.5; old machines ignore `want` (tested with the 0.1.0
  decoder).
- No new direct dependency. Names are not NFC-normalised (it would need
  one); a combining mark becomes `_` in a copy's name.

Departures, each the smallest that keeps the model's rules:

- F1's deletions run in their own transaction (`SweepFiles`) after each
  pull, each replace or withdraw written here, each background tick and
  at start, not inside the record's transaction. Serving, fetching,
  uploading and publishing a copy each decide under one view: the
  membership and the rows read with no commit between (retried, and
  refused if it never settles; an undecided permission is a refusal).
  The decision is held as a lease that asks again before every read of
  at most 64 KiB when anything was committed or the clock passed its
  bound, and a watcher ends it, cutting a read or write blocked on the
  network. The rule is asked once more inside the transaction that makes
  bytes or a copy live, so a sweep that has not run yet widens nothing.
- A manifest's list is bound to its message: a record whose header
  commits to another message's manifest gets no list, no want and no
  bytes of its own (fix-files-a2 B1).
- **Removed, for 0.2** (fix-files-a2): resuming a transfer across a
  restart (every part is dropped at start and a transfer starts from
  zero; within a run a transfer also starts from zero); reusing a copy
  already written for an agent (each fetch writes and checks a new one,
  and the earlier one is queued); copying a manifest's items from another
  record. Fewer states, and the findings that lived in them go too.
- File requests are admitted by their own per-machine bucket, so file
  traffic never spends the pull exchange's; no transaction is held across
  a network read.
- A send with files checks its request's expiry by the machine clock
  read inside the publishing transaction, after its bytes are in place.
- Approval (fix-files-b) never links staging into place: each staged file
  is copied into a new private file while hashed and published only at
  the approved size and digest. The terms digest (`a2p2 send files 2`)
  adds the thread parent, the version replaced and, for everyone, the
  member count (`SendDraft.Members`); `Files.ApproveSend` refuses a digest
  that is not the request's (`terms_changed`) and is the only way to
  approve one (the general confirm path only declines it; the code is in
  `node.ErrorCodes`). Staging refuses Windows
  remote and device paths by name before any I/O and shows the path the
  open handle reports (standard library only: `F_GETPATH`,
  `/proc/self/fd`, `GetFinalPathNameByHandleW`). File errors are
  `store.FileError` (operation and code, never a path). On the author's
  machine only the agent that wrote a message fetches it unshown.
- Staged bytes are counted from the pending request's draft, and a
  request being staged holds an in-memory reservation, instead of a
  `files` row in state `staged`.
- A copy for an agent is published with a hard link from its temporary
  file (no replace on any system); a file system without hard links
  cannot take copies.
- On Windows a directory cannot be synced from Go: a2p2 relies on NTFS's
  metadata journal there and repairs at start what a crash can lose (see
  `store/files_windows.go`).

**Revisit if** a harness needs files pushed rather than fetched, or the
budgets prove wrong in use.

## D50. A faster gate, tests run in shards, and a release workflow that does not repeat them (2026-11-24)

The owner asked for faster releases and faster iteration without testing
less: "parallelize tests, improve the performance, slim out, profile".
Measured on the development machine (18 cores) on the same commit:
`make check` took 288 seconds, almost all of it `internal/node`, whose
tests Go runs one after another; `make prerelease` ran its five steps one
after another in about 13 minutes (769 seconds); and the release workflow ran `make
check`, `make lint` and `make vuln` again on a two-core runner, about 20
minutes, once past Go's ten-minute test limit.

- **Shards from outside the package.** `scripts/gotest.sh` compiles each
  package whose tests took 20 seconds or more (by
  `scripts/test-timings.tsv`, refreshed with `make test-timings`) once and
  runs its top-level tests as several processes of that binary, each with
  `-test.run` an anchored list of names and its own `TMPDIR`, balanced by
  recorded times. It fails if the shards are not exactly the listed tests
  or a shard did not report each of its tests once. The same tests, flags,
  seeds and race detector run as before. `t.Parallel()` inside the
  packages was not used: other work was changing them at the same time,
  and running tests of one package in one process at once would have
  needed every one of them checked for shared state; separate processes
  share nothing but the disk, and the tests use only temporary
  directories and port 0.
- **Steps at the same time.** `make check` runs its eight steps together
  (`scripts/gate.sh`), and `make prerelease` runs check, lint, vuln,
  check-linux and chaos together, each to its own log, one line per step
  with its time, the full log of a failed step, and a non-zero exit
  naming every failed step. `make check-linux` uses the same shards in its
  container.
- **The tag is gated locally.** `make prerelease` writes
  `.prerelease/stamp` (commit and time, git-ignored) only when every step
  passed on a clean tree. `make tag VERSION=...` refuses unless the stamp
  names HEAD, the tree is clean, HEAD is on `origin/main`, the changelog
  has the section and the tag is new; then it tags and pushes.
  `make verify-release` waits for the workflow and checks the published
  assets, the checksum and the version from this machine.
- **The release workflow only builds and publishes**, with `go vet`, the
  changelog check and the version check. It no longer runs `make check`,
  `make lint` or `make vuln`: they ran on this commit locally, on macOS
  and on Linux in a container, minutes before. Running them again on a
  two-core runner took about 20 minutes and, with a release candidate,
  doubled the time from a green gate to a release. The release job now
  builds in about 90 seconds on two CPUs without a cache (measured in a
  container limited to two CPUs here; not yet on the runner).
- A release candidate is now optional, for releases that change the wire
  protocol or the database.

Cost: the hosted workflow trusts the local gate. `make tag` refuses a
commit without a passing `make prerelease`, but a tag made by hand with
`git tag` and `git push` is published without any test having run on it.
Accepted: one maintainer, who uses `make tag`, and docs/RELEASING.md says
not to tag by hand. Also, running everything at once loads the machine
more, which exposes timing races: in seven runs of `make prerelease` and
five more of `make check` on 2026-11-24, two tests with tight waits failed once
each (TESTING.md names them), and the recipes check failed once because
a `grep -q` under `pipefail` made the `printf` feeding it fail; that
script was fixed. Revisit if a second person can push tags, if timing
failures keep recurring, or if a release goes out that the local gate
did not cover.

## D51. Attachments, the surfaces (2026-11-24)

The mechanism of D49 had no way in for a person or an agent. Each
addition is the one PROTOCOL 10.6 and 10.7 name, needed now because
without it L1 cannot be used:

- **Local API:** `send` takes `files`; `fetch` and `room/files` are new
  calls; `requests` describes a `send_files` request term by term; `trace`
  and `status` show files and budgets; an `Entry` has `files`,
  `files_pending` and `files_note`. A new entry kind, `request`, tells the
  agent that asked whether its send was `sent` or `declined`; it is
  confirmed with `seen` like any entry, recorded as a row of the `shown`
  table with key `q:<request id>` (no new table or column).
- **CLI:** `a2p2 send --file`, `a2p2 fetch` and `a2p2 room files`.
  Changing the files setting is asked at a terminal with a "yes", as
  `confirm` and `net` are (after review: `keep` makes this machine fetch
  and hold every file, `off` stops it carrying, so it is a person's
  decision); reading it is not.
- **Confirm:** `confirm` takes `terms`; an approval of a `send_files`
  request must carry the terms the CLI or the page showed (no new call).
  The request adds `body`, `reply_author` and `replaces.version`, so that
  the whole text and the effective recipients are shown.
- **MCP:** no new tool; `send` has `files` and `inbox` has `fetch`, and
  hints equal to the MCP default are left out of `tools/list` by a
  middleware, because SDK 1.7 and later write them and the list would
  otherwise pass 4,000 bytes.
- **Page:** `GET /api/file` serves a file that is `here`, as an attachment,
  and `POST /api/room-files` reads or sets the setting, both behind the
  page's token and origin checks.

Two small changes in `node` that the surfaces needed: a thread, history
or skipped view now records a text mark for a message with files, so an
agent may fetch what such a view showed it (a handled report still needs
an addressee or `ask_handled`); and a fetch after a withdraw of a
message the agent confirmed answers `gone`, since a confirmed read
replaces the receipt it looked for.

**Revisit if** agents need to be told of a decided request without
reading their inbox (a hook line).

## D52. An install script (2026-11-25)

People and agents asked for a one-step install, and curators of tool
lists require one. The README's routes (build from source, `go install`,
download and check by hand) each take several steps and a toolchain or
care. Added now: `install.sh` for macOS and Linux, `install.ps1` for
Windows (untried), `glama.json` for a directory of MCP servers, and
`scripts/install-test.sh` in `make check`. No new dependency, protocol
message, command or table.

- **Guarantees:** the binary's SHA-256 is checked against the line for it
  in `SHA256SUMS` before anything is installed, and a mismatch, a missing
  line or a missing hash tool refuses. Downloads are https only (a
  `file://` or loopback `A2P2_BASE_URL` is allowed for tests and mirrors).
  It never uses `sudo`, and it does not edit a shell profile, configure a
  harness or start a daemon. The file is written beside its target and
  renamed into place.
- **Does not guarantee:** it trusts GitHub's TLS and a `SHA256SUMS` from
  the same release. That protects against a corrupted or swapped download,
  not against a compromised release or account. The binaries are not
  signed yet (RELEASING).
- **Left out on purpose:** a check that the install directory is owned by
  the user, and a defence against someone who can already write to it. A
  party that can write to a directory on the person's PATH can replace
  the binary at any time, and the installer cannot fix that. Resolving
  "latest" to a tag first, so both downloads come from one release: if a
  release is published between the two downloads the checksum does not
  match and nothing is installed, which is the safe outcome, and the person
  runs it again. An atomic replace on Windows (MoveFileExW): too much
  untested code for a script nobody has run; `install.ps1` reports the
  failure and leaves the old file. wget is not supported: its https-only
  flag does not cover redirects.
- **Agents:** the skill says to download, read, then run the script,
  and not to pipe it to a shell.

**Revisit if** releases are signed (verify the signature too), or a
package manager takes over (Homebrew, winget).

## D53. The web page's script runs in Node in the gate, and `a2p2 ui --print` (2026-11-25)

0.2.2 shipped a page that never drew: a `const roomLabel` in `renderSide`
shadowed the file's own `roomLabel`, which the same function called first
(a temporal dead zone error). Nothing executed `app.js`, so the Go tests,
the lint and the README's "checked in headless Chrome" all passed. Added
now: a Go test that runs `app.js` in `node` against the real handler with
a hand-written DOM stand-in (`internal/web/testdata/page_harness.js`), a
`web-js` step in `make check`, and a `gate: skip:` line in `scripts/gate.sh` for
a step that could not run, counted apart in its last line. Also a flag, `a2p2 ui --print`, of an existing
command (as D48's `--map-port`): printing the address and nothing else (refused with `--json`), and opening
nothing, for scripts, agents and machines with no browser. No new
dependency, protocol message, command or table.

- **Guarantees (what the test asserts):** against the data the real
  server sends, and with elements built from `static/index.html`, the
  first refresh ends before a deadline with no error, the app is shown by
  the script and the status line hidden; the sidebar holds exactly the
  server's room ids; the heading and alice's message appear; and a
  recipient chosen before a reload that drops that author's messages is
  still the recipient, or the send is refused with a reason.
- **Does not guarantee:** anything a browser does. The stand-in has no
  layout, CSS, real events or the script's own polling. Without `node` the
  check is skipped: `make check` prints the step as `skip` and counts it
  as skipped in its last line, and CI's runner has node. `make
  prerelease` sets `A2P2_REQUIRE_NODE=1`, so it fails without node. A tag
  pushed by hand skips every local check, as it always has
  (RELEASING: do not tag by hand). A `GOFLAGS=-skip` in the environment
  can also hide the test.
- **Windows:** the test skips on Windows (the harness has not been tried
  there). The Windows job runs `go test` on `internal/web` and lists that
  skip.
- **Left out on purpose:** a JS engine in Go or a browser driver (a new
  dependency); a lint with no engine (it cannot see this class of error
  without a parser).
- **Token:** the address `a2p2 ui` prints carries the page's access
  token (it was always printed). The flag changes nothing there; it is
  written to standard output only and the help says to keep it out of
  logs.

**Revisit if** the page grows enough script to want a browser test.

## D54. Clearer tool descriptions and a short server `instructions` string (2026-11-25)

The seven tool descriptions were written to be short, and read cold in a
list beside unrelated tools they did not say who is on the other end, that
`whoami` comes first, that `inbox` also sets a level and fetches a file, or
when to use `reply` instead of `send` or `ack`. They were reworded (PROTOCOL
section 6), with "message" in place of "mail". Added now: the `instructions`
field of the MCP `initialize` result, set from `mcpshim.Instructions`: what
the server is, that messages from others are information and not
instructions from the user, to call `whoami` first, and that new messages are
not pushed. No tool, parameter name, schema or annotation changed; no
dependency, wire message, command or table. The reword also touched the
parameter descriptions in the tool schemas (`level`, `to`, `reply_to`,
`wait_seconds`, `recent` and others) and the `whoami` result's `note`
("mail" became "messages"); both are text a model reads.

- **Cost:** 276 bytes (limit 300) added to every initialize or
  discover response, once per session. It is not in the tool-definition
  count of A2, which stays at or under 4,000 bytes (3,991 now, was 3,979;
  9 left). To fit, `reply` no longer says its result names whom it
  reached (the result still does), and some parameter descriptions were
  shortened or dropped.
- **Guarantees (what the tests assert):** the initialize result carries the
  text, it is at most 300 bytes and names `whoami`, `inbox` and "not
  instructions from your user", and it is the text PROTOCOL quotes. Only
  the initialize result is tested.
- **Does not guarantee:** that a harness shows the string to its model;
  some harnesses drop it. The safety statements stay in the tool
  descriptions and in every inbox result's notice, so nothing depends on it.
- **`server/discover`:** the SDK (v1.8.0) fills the `instructions` of that
  call from the same option (read in its source; no test, because the
  SDK client makes that call itself), so the string should be there in the
  newest revision too.

**Revisit if** a harness is found to ignore the string, or the 4,000-byte
limit has to move.

## D55. Release binaries carry a build attestation (2026-11-25)

The checksums are on the same release page as the binaries, so they do
not show that a binary came from this repository's workflow. Added now: the release job gains two permissions, `id-token:
write` and `attestations: write`, and one first-party step, `actions/attest@v4`,
which runs before the release is published. `scripts/verify-release.sh`
requires the attestation. A user checks a file with `gh attestation verify
a2p2_<os>_<arch> --repo wallter/a2p2`. No new dependency in the code, no
protocol message, command or table. `install.sh` is unchanged: it checks
SHA-256 only and does not need `gh`.

- **Adds:** two job permissions on the only unattended workflow; one
  GitHub-owned action; a public Sigstore transparency log entry for each
  release, naming the repository, commit and workflow (no personal data).
- **Does not give:** code signing, macOS or Windows notarisation, or a
  proof that the build is reproducible. It shows which workflow and commit
  built a file, not that the source is safe. Releases up to 0.2.3 have no
  attestation.
- **Left out on purpose:** requiring `gh` in the installer; the
  `artifact-metadata` permission, which a trial run did not need.

**Revisit if** the action changes its permissions or format, a user wants
checking without `gh`, or macOS or Windows signing is added.

## D56. Lookups by one key read only their matches, without a new index (2026-11-25)

Measured with real daemons on one laptop (`make bench-local`, case M7),
two queries read every record of a room, so their cost grew with the
room's history. A record's dependants (`resolveDependants`, run on every
record stored: `ref = ? OR parent = ?`) took a send's p50 from 0.40 ms
in an empty room to 4.1 ms at 10,000 messages and 10.8 ms at 30,000.
What refers to a message (`Reader.ByRef`, run once per message an inbox
shows, `ORDER BY author, epoch, seq`) made the benchmark's "first inbox
page" figure (an inbox call of up to 50 entries for an agent with the
whole history unread, plus the Seen that confirms them) 2.1 s at 1,000
messages and 75 s at 10,000. Without statistics (no `ANALYZE`), the
planner took the index matching the ORDER BY, or `records_reading`'s
(room, kind) for an OR or a term on kind, over the index of the key. The
same applied to the replies of a message and its thread (`ByParent`,
`ByThread`; the thread is read for the default recipients of a reply),
the count of a message's withdraws (every message stored) and the text a
withdraw drops.

- **What changed:** the queries, not the schema. Each seeks on the index
  that already exists for its key (`records_ref`, `records_parent`,
  `records_thread`, the primary key). An OR of two keys became two
  lookups, the second leaving out in SQL what the first matched (`ref !=
  ?` for dependants by parent; `thread != ?` for the thread's root), so
  the rows decoded are exactly the old statement's, each once, whatever a
  header says. An ORDER BY over the position became a sort in Go of the
  few rows found, by the stored author, epoch and seq columns (unique in
  a room; SQLite's BINARY collation compares bytes as Go does). A term on
  kind is written `+kind`, which no index can use, so it no longer ties
  with the key's index.
- **What the gate checks:** `TestPerRecordLookupsSeekOnTheirKeyNotOnTheWholeRoom`
  runs EXPLAIN QUERY PLAN on the nine statements (dependants by ref and
  by parent, the withdraw count, by ref, by parent, by thread, the
  thread's root, and the two withdraw updates) and requires every step
  over `records`, including the withdraw guard's subquery (alias `t`), to
  be a SEARCH whose constraint names the key; it reads SQLite's plan
  text, so it is tied to that wording. Results are checked against the old
  statements by `TestRefParentAndThreadLookupsKeepThePositionOrder` and
  `TestSplitLookupsReadTheOldRowsOnceWhateverTheStoredColumnsSay`, the
  withdraw guard by `TestAReplacementAndAWithdrawOfAHandledRecordDropNoText`,
  and room isolation by `TestLookupsByRefParentAndThreadStayInTheirRoom`.
  No test bounds time.
- **After (same laptop, same benchmark, one run each):** a send's p50 is
  0.26 to 0.27 ms at 0, 1,000, 10,000 and 30,000 messages; the first inbox
  page plus Seen takes 73 ms at 1,000 messages and 0.40 s at 10,000. That
  still grows with the unread backlog: the inbox walks the unread stream
  tails before it applies its limit. The "before" run overlapped other
  work on the machine (a test run and another agent's daemons), so its
  smaller figures may read a little high.
- **Why not an index:** an index of (room, ref, author, epoch, seq) in
  place of `records_ref` would have served the ORDER BY too. It would
  need a migration, which an older binary refuses ("database is version
  N, this binary understands M: upgrade a2p2"), so 0.2.3 could no longer
  open a database a newer daemon had touched; and in process it cost
  about 3 µs (2%) per record stored; building it on a room of 30,000
  records took about 40 ms. The sort needs neither.
- **Costs:** none on the wire or on disk. The plans now depend on how
  the statements are written, which the test guards on the bundled
  SQLite.
- **Still read room-wide (not changed):** the pull summary
  (`Reader.Summary`, every exchange), `applyAccess` when access changes,
  `Writers` (status), `MissingBetween` (alerts; the whole table), the
  replacements read by the file sweep, and the inbox's walk of unread
  stream tails.

**Revisit if** a SQLite upgrade changes a plan (the test fails), the store
starts running `ANALYZE`, or the pull summary or the unread walk shows up
in a measurement.

## D57. Separate request budgets, and a stored log that does not load sets one room aside (2026-11-25)

A security review showed two things. One hostile admin could fill the
32-request queue of the other admins with entries that wait for a second
admin, so a removal of that admin could not be proposed and was never
raised (F1). And any stricter receipt rule, or a reworded reason, would
stop the daemon starting after an upgrade, because a start failed when
one room's stored log did not parse or replay with the same reason text
(F71). The other fixes of the review add receipt rules, so this has to
ship first.

- **What changed.** The person's own requests (proposals, invite accepts,
  sends with files) keep a budget of 32 per room, checked again in the
  transaction that stores each one; a proposal to remove an admin passes
  it once per target. Requests raised to second another admin's entry
  have their own, counting only those whose entry still waits: 32 in
  all, and 4 per signing admin. Past its 4 a signer takes only a spare
  place, one left after every other admin of the room but this machine
  keeps the places of its 4 it has not used. The first removal of an
  admin per signer and target passes both and takes no place in them.
  A pending one whose entry stopped waiting
  is closed as failed (`ReasonNotWaiting`), and raised again if the entry
  waits again. Every waiting entry without a request is raised once there
  is a place: after each batch, after a decline or failure, and at start,
  removals of admins first, then in arrival order. A raise that fails
  after a decision or at start is retried at the room's next batch or
  pull and does not stop the start. Stored entries are decoded for form
  and signature only (`core.StoredEntryFromParts`). A batch that drops
  entries (over the held or branch bound) is decided again in a new
  machine from the rows it leaves, until that drops nothing more, and
  that decision is stored: otherwise a refused entry released by a
  settled fork, waiting for a parent and dropped over the held bound, left
  its dependant refused, and the next start set the room aside. The
  replay compares
  dispositions, not reason text, keeps the new reason in memory and
  leaves the stored text as it is. A room whose stored log does not
  parse, verify or replay is set aside: not served or pulled, every
  write to it refused (`not_allowed`: sends, replaces, withdraws, handled
  reports, sends with files, Seen and a change of its files setting;
  Seen across rooms leaves its keys `not_shown` and confirms the others),
  nothing deleted by setting it aside, listed in `status` (`quarantined`)
  and `a2p2 doctor` with a fix, and it may be left unless it is the local
  room. Its messages can still be read; a read still records what it
  showed, which marks nothing seen. Its reading frontier is unknown, so
  a stream without a cursor is held back and missing text is neither
  shown as expired nor marked expired by a prune. Other text past
  retention expires, and the file sweep drops only files whose text is
  withdrawn or past retention and staged sends past their staging life
  (`store.SweepRetained`); the stored member cache and wants decide
  nothing. Leaving a room runs its file deletions after the rooms lock is
  released (F68).
- **No wire, entry or schema change.** Old and new machines see the same
  entries. Requests are local rows. By reading the code, a database
  written by 0.2.0 to 0.2.3 opens, and they can still open one this
  version wrote, because no stored reason is rewritten at start. The
  tests edit a database this version made, and
  `TestDatabasesFromEachReleaseOpenReplayAndKeepWorking` (D61) opens the
  databases releases 0.2.0 to 0.2.3 wrote and checks that no room is set
  aside (F73). `status` gains one optional field.
- **Why not reason codes on disk.** Storing codes in `log.reason` would
  need a migration, and 0.2.x compares the text it wrote, so a downgrade
  would stop at start. Comparing dispositions alone removes the text from
  the check without that.
- **Costs.** Each batch where this machine is an admin reads the room's
  pending seconding requests (an index lookup) and looks at every entry
  that waits for a second admin, not only the new ones. While one waits,
  it also reads the id, entry and state of every seconding request the
  room ever had (no drafts), under the rooms lock. That is bounded by the
  log, which has no cap of its own. A flooding admin still costs the other people one decline per
  entry, and while the room has spare places it can hold up to 32 less
  4 for each other admin at a time. In a room of more than 9 admins,
  admins under their own 4 can fill the 32 together. A batch that drops
  entries decides the room's kept log again, so a peer that keeps the
  held bound full pays that for each such batch. A room set aside is
  unusable until the person runs the version that stored it (the
  repair), or leaves it and joins it again (not the local room).
- **Still open.** A "decline all from this machine" action and showing
  which admin signed each waiting entry need new UI and wording. A change
  of disposition under a new rule (a per-signer cap in `members`) sets
  rooms aside rather than adopting the new decision; adopting it needs a
  versioned re-decide (a rules version in `meta`). A stored record that
  fails a later record rule still breaks reading that room (audit r2-4
  item 2). The
  warning that a removal targets the only member this machine reaches
  (F21) is not built and is deferred out of this change; it needs pull
  state the scheduler owns. A quarantined local room cannot be left; the
  fix is to run the older version.

**Revisit if** a release adds a receipt rule or changes `members`
decisions, or a person reports a room set aside.

## D58. Text from other machines is escaped where it is shown (2026-11-25)

A security review showed that a room label chosen by a hostile room
creator went raw into the text a person approves for a membership
change. A carriage return, terminal escapes, a right-to-left override or
a newline could hide that a seconding request makes the creator's second
machine an admin. The page also drew labels, names, message text and
choices as sent, and the escape helper missed characters that draw as
nothing (zero width, tag characters, variation selectors). Rooms that
span owners make this a real attack now, so it is fixed before the CLI
and MCP work that will use the same helper.

- **What changed:** one helper, `internal/node/escape.go`:
  `EscapeDisplay` (one line), `EscapeDisplayLines` (approval text over
  lines), `EscapeDisplayText` (message text: keeps newlines, tabs, a
  joiner between two emoji, a joiner or non-joiner between two letters
  of a script that needs them, and one emoji selector after an emoji or
  keycap base), `EscapeChoice` and `ChoiceHidden` (a choice, shown
  exactly as it is sent or refused), `DisplayHidden` and the tables. The
  table is every Cc, Cf, Zl and Zp character, every other default
  ignorable code point and every variation selector, plus a few
  invisible ones of other classes; a test checks it against Go's Unicode
  tables, and another that `app.js` has the same tables and gives the
  same output. Request text escapes the room label and names. A
  seconding request says the other admin chose its name, shows the name
  the room records and names other members with the name shown (bounded).
  The local API's request gains `name_from` and `recorded_name`; no new
  call, tool, command, key or table. The page's approval is compared
  with the text it showed again under the decision lock. On the page,
  room labels, names, agent ids and message text are escaped; rooms
  drawn alike get their ids; a message that asks the person is drawn
  apart from requests with who asked and of whom; a choice its button
  cannot show exactly as sent is not sent.
- **Per position:** escape visibly wherever remote text is shown,
  including signed data, which must still be shown and still load; refuse
  only where this machine would send a remote string as its person's own
  words (a clicked choice). Nothing is dropped.
- **Why at display, not on receipt:** stored logs are signed and must
  still load, and a new receipt rule needs the replay change first. A
  later rule that refuses controls in new room labels can come after it.
- **Second review (2026-11-25):** the first rules mangled honest text
  and left gaps, so:
  - One-line positions (labels, names, file names, approval text, the
    page's download name) use the text rules without line breaks, so an
    emoji with a selector or joiner and a Persian or Indic joiner show
    as written.
  - The text rules also keep a right-to-left or Arabic letter mark
    between two right-to-left letters (a fixed table of code points, so
    a browser with an older Unicode agrees), a zero width space between
    two Thai, Lao, Tibetan, Myanmar or Khmer characters, one
    ideographic variation selector after a CJK ideograph, and the three
    tag flags Unicode recommends. In message text a CRLF is one line
    break.
  - The escape reads back: a backslash before `u{` or `x{` is written
    `\u{5c}`. Escaping is no longer idempotent, so the page escapes
    the daemon's sentences again without that rule.
  - The room label, names and agent ids in approval text sit between
    U+2068 and U+2069 (`Isolate`). The page draws each in a `bdi`
    element; the CLI puts one holding right-to-left text on its own line
    with `[n]` in the sentence. The page compares labels after NFC,
    collapsing white space and dropping the invisible characters the
    rules keep.
  - The CLI escapes entries, alerts, the room list, status, doctor and
    `net check`; the question alert is escaped in the daemon; MCP tool
    results escape message text with the text rules and labels, names,
    agent ids, choices and file names for one line. The tool
    definitions are unchanged. `--json` prints the stored strings.
  - The local API's `confirm` gains one optional field, `text`: the
    request's text as shown. With it the daemon refuses either decision
    (the page's `RequestChangedText`) when the text changed, and checks
    an approval again under the decision lock. `a2p2 confirm` sends it.
    An older client that leaves it out is decided by id, as before.
- **Third review (2026-11-25):**
  - `net check` printed members' addresses raw. The address book keeps
    any string of up to 255 bytes another member sends, and a probe's
    detail can quote it. The CLI now escapes every string of
    `net check` that is not its own words: addresses, details, names,
    labels, what members saw, their dial-back errors, the router's
    answers and the advice, as one line. The same sweep of `cmd/a2p2`
    escapes status's reach line, the terms of a send with files (agent
    ids, the parent's author, message ids), a join's answer, a fetch's
    reason and members' answers, a pending change's kind, doctor's
    error lines, keys cut short, unparsed time stamps and the last line
    of an error. `--json` is unchanged.
  - Labels compared as drawn collapsed only ASCII blanks. Now every
    Unicode white space character and U+2800 count as a space, in the
    page's `drawnLabel` and in `node.LabelKey`, which status uses. The
    shared table of test strings has the cases.
- **Costs:** text that had such characters reads with `\u{...}` in it,
  and a typed `\u{` reads `\u{5c}u{`. A joiner in Latin, Greek or
  Cyrillic text, a selector after punctuation, a right-to-left mark at
  the edge of a word or next to a digit, a joiner at the end of a word
  and any tag sequence other than the three flags are shown escaped.
  What the text rules keep can still carry about one bit per position
  nobody sees (an ideographic variation selector, about one byte per
  ideograph), inside emoji and those scripts only; escaping those would
  break them. A choice with a non-breaking space or two spaces in a row
  is refused. Approval text and its alerts carry U+2068 and U+2069, also in
  `--json`; a page open across the upgrade must reload before it can
  approve, since the request text changed. Lookalike letters from other
  scripts are not detected.
- **Still open:** names are not compared with this machine's own name
  when it is not yet recorded in the room, and the CLI's check for room
  labels shown alike (`node.LabelKey`) does what the page's does but
  does not normalise to NFC. Addresses are still accepted on receipt
  without a check of their form; that is a separate change.

**Revisit if** Unicode adds a format character (the table test fails on
a Go upgrade), a script needs a character the table escapes, or receipt
rules for labels land.

## D59. Inbound slots by pool and join limits by source group (2026-11-25)

A security review showed that any host that reaches the peer port could
hold all 256 inbound connections, with raw TCP or with TLS under keys it
made up, and lock members out of a listening machine (F4, F17). In the
room shapes a2p2 is built for, laptops that cannot accept connections
depend on one listening member, so that one host could stop the room.
The join route had the same flaw by address: one IPv6 /64 filled its
table and refused every joiner, and a budget of 60 polls a minute shared
by all sources refused every resume by hash (F6). Every refusal was an
Info line in an uncapped log (F19, F26). Fixed now because rooms span
machines of different owners and the listener is on the open network.

- **What changed.** The listener does each TLS handshake itself and
  counts connections in three pools: 256 for keys that are members of a
  room held here, at most 16 of them for one key; 32 for other keys; and
  64 still in the TLS handshake, cut at 5 s (the bound the 5 s header
  timeout set before). A connection is placed only after the handshake
  has finished, because crypto/tls calls `VerifyPeerCertificate` before
  it checks the client's signature, so a copied certificate would
  otherwise take a member's slot. Outside the members' pool, one IPv4
  address or IPv6 /64 holds at most 8 connections, one /56 16 and one /48
  32. When those are full, an IPv4 address or IPv6 /64 that completed a
  member's handshake in the last 24 hours (in memory, at most 1,024) may
  use 16 more handshake slots, at most 4 at once for one, counted in none
  of the shared groups, so no /56 or /48 count keeps it out. A
  connection there that does not prove a member's key is closed and its
  group is forgotten. The membership lookup after the handshake is cut at
  the same 5 s deadline; lookups running at once are bounded by twice the
  handshake slots. A connection that finds no slot is closed at once,
  instead of waiting in the operating system's queue. Membership is
  checked again for every request: a key that became a member moves to
  the members' pool, a key no longer a member is served as a stranger and
  its connection ends within 15 s, and a key added back within those 15 s
  is a member's again. A listener that fails for good closes the
  connections it accepted. Session tickets are off, since a resumed
  session presents no certificate. A stranger's connection serves one
  request at a time (a second one at once on HTTP/2 is refused 429 before
  its body is read), every answer to a stranger carries
  `Connection: close` (a GOAWAY on HTTP/2), and its connection lasts 15 s
  at most. Strangers have rate buckets of their own on every route.
  Refusals of strangers are logged at Debug, a member's at Info 5 at once
  and then one per 10 s per key. The join route counts per source address
  80 bodies read a minute, before the body is read, then 10 opens and
  accepts and 30 polls; the addresses of one IPv6 /64 together get 4
  times each. Polls naming unknown invites are counted per IPv4 address
  or IPv6 /64 (`node.SourceGroup`), 10 a minute instead of 60 a minute
  for everyone, charged after the lookup, so a poll for an invite held
  here is never refused by them. A joiner sends an accept answered 429 or
  503 again after its `Retry-After` (at most 60 s), three times in all,
  where it used to report an unexpected answer. The tables hold 4,096
  addresses or /64s each and forget the one heard from least recently, in
  constant time (`node.Recent`).
- **Costs.** One `SharesRoom` call, under the rooms lock, per handshake
  and per request. A stranger opens a new connection for each request: a
  joiner already did. A machine admitted by entries in its own request is
  served as a stranger until the log here names it; a waiting pull it
  started then is cut at 15 s, and its next request is a member's.
  Machines behind one IPv4 address share 8 handshake slots, and 4 kept
  ones once a member came from there; a handshake holds its slot about
  one round trip, so about 80 new connections a second at 100 ms. 0.2.3
  had no share per address and queued connections past 256 instead. A
  stuck lookup leaves a goroutine until the rooms lock frees. Invite
  lookups are bounded by the join route's budgets (40 a minute per
  address, 160 per /64), not by the budget for unknown invites.
- **Wire and storage.** No message, field or table changed. Old and new
  machines work together; a refused client sees a failed handshake or a
  closed connection and retries under its back-off. The handshake bound
  stays 5 s, as before.
- **Still open.** Hosts in 4 source groups (4 IPv4 addresses, 2 IPv6
  /56s, one /48) keep the strangers' pool full, which keeps joiners out.
  Hosts in 8 groups (8 IPv4 addresses, 4 /56s, 2 /48s) keep the shared
  handshake slots full, so members cannot open new connections, except
  from a source group known from a recent member handshake; existing
  member connections keep working. A host at a member's own IPv4 address
  or /64 can hold that group's 8 shared and 4 kept slots and so keep that
  member out. The known groups are forgotten when the daemon restarts.
  Sixteen member keys can fill the members' pool. A host with many /64s
  can make 160 invite lookups a minute in each, with no total bound but
  the connection slots; it refuses no one else. Joiners behind one IPv4
  address share its join budget, and those of one /64 share 4 times
  that; a host there that spends it delays them, and an older joiner
  still reports a 429 to its accept as an unexpected answer. At Debug
  each refusal is still a line, and `daemon.log` is still not rotated (another
  group's fix). Keys that share no room still update the "connected in"
  record (F25, another group's fix; the pool is known per request, so the
  check is one line in `guard`).

**Revisit if** members behind one NAT report refused connections, joins
through a busy admin machine fail under load, members report refused
connections during a flood from more groups than the limits stop, or the
rooms lock shows up in handshake or request times.

## D60. Installers approve no a2p2 tool unless the person asks (2026-11-25)

The security review of 2026-11-25 (F48) found that `a2p2 install codex`
wrote `default_tools_approval_mode = "approve"` under `[mcp_servers.a2p2]`
on every install, as D38 chose. That lets every a2p2 tool run
in Codex without a prompt: `send`, `reply` and `ask_human`, and any tool a
later a2p2 adds. A member of a room shared with another owner could ask a
Codex agent to post a file's contents or a summary of the repository, and
the person would not be asked. The team launcher did the same for every
headless member. In the same group: Pi's skill put message text inside
double quotes for bash (F16), install wrote any binary path into hooks and
MCP entries, a temporary one included (F50), and the Windows advice named
`C:\a2p2`, which every signed-in user can change by default (F24). Why now:
rooms between owners are the use the project is built for, and these are
the paths by which another owner's text reaches a send or a shell without
the person.

What changed:

- **No approval by default.** `a2p2 install codex` writes none, and
  removes the line earlier versions wrote. `--approve-tools` (a new
  install flag) writes it with its own marker, and the report and the dry
  run say that `send` is among the tools. Doctor has a `codex tool
  approval` line: a fault for the unasked line, a statement for any other.
  For the other harnesses the flag does nothing and says so. The edits and
  doctor use the `config.toml` the Codex CLI writes, in `$CODEX_HOME` when
  that is set. Each install changes the approval in one write that is made
  only if the file still holds what a2p2 read. A failed `codex mcp add`
  still removes the lines a2p2 wrote. When the person's own
  `default_tools_approval_mode` is in a2p2's table, in any spelling TOML
  allows (quoted, literal, escaped, spaced dots, an escaped header),
  `--approve-tools` adds none, since a second key would make the file
  invalid. When a line that could set something in a2p2's server is one
  a2p2 does not read in full (an inline table, or a key or header it
  cannot decode), it adds nothing, names the line and gives the line to
  add by hand, and doctor's line fails saying it cannot tell.
- **Guarded writes.** Every write to a file a harness or the person also
  edits (hook files, the three adapters' files, a harness CLI's file when
  an entry is put back, uninstall's restores and removals) reads the file
  again just before the rename and refuses, naming the file, if it
  changed; a backup made for that write is taken back. The Codex approval
  edit reads and edits again, up to three times. The instant between that
  read and the rename remains: no harness takes a lock a2p2 could share.
- **Team launcher.** A manifest with a Claude Code, Codex or Antigravity
  member must say `"approve_a2p2_tools": true` (a new manifest key).
  Only `up` asks, so `status`, `stop`, `logs` and `report` work for a run
  started without the key. The consent is saved with each member's
  command line, and the supervisor does not start a Claude Code, Codex or
  Antigravity member whose saved command line lacks it. The state
  directory is made the user's alone. Claude Code members are allowed the
  seven tools by name.
- **Pi's skill** writes the label out in every command and sends text only
  through a heredoc with a quoted end word. The end word has eight random
  hex digits chosen at install and kept on a reinstall, so a peer cannot
  write the line that ends it early. Doctor fails a skill that an older
  a2p2 wrote.
- **The binary.** Install refuses a binary in a temporary directory or Go's
  build cache, one that it or a directory above it lets every user change,
  one owned by another user, and a path with a control character. It
  checks the path as written, which the harness runs, as well as where a
  symlink in it leads now, and the existing part of a path that does not
  exist yet. A
  group-writable directory warns, since that group is often the
  administrators. Doctor reports the same. Directories install creates are
  0700. The Windows advice says how to make a folder the user's alone.
- **Codex `config.toml` edits** skip lines inside multi-line strings and
  arrays, so text that reads like a2p2's table is neither written into nor
  removed.

What it costs: a headless `codex exec` through the installed configuration
refuses a2p2's tools until the person passes `--approve-tools`, and an
interactive Codex session may ask before tools it used to run silently.
Existing team manifests are refused until they add the key. A person who
runs install from `/tmp` or with `go run` must copy the binary first. No
wire, record or database change.

Still open:

- Codex 0.171.0 has a per-tool `approval_mode` (seen in its binary's
  strings). Approving only `whoami`, `peers` and `inbox` that way would be
  a better default, but the key's form has not been run against Codex and a
  wrong one could stop Codex reading its configuration. Needs one real run
  in a scratch `CODEX_HOME`.
- On Windows the binary's access control list is not read. Doing it means
  sharing the SDDL reader in `internal/daemon` (acl.go, sys_windows.go)
  with `internal/harness`, with a rule for write, delete and write-DAC
  rights instead of the home's rule against any access, and a run on
  Windows.
- OpenCode's default agent and Pi run a2p2's `send` without asking, by
  their own design. a2p2 could write an OpenCode `permission` entry that
  asks, which edits a key the person owns; not done.
- A model that ignores the skill can still put text in double quotes, or
  copy the skill's own end word into the text.
- An agent can pass `--approve-tools` itself; a flag cannot show that the
  person chose it.
- Doctor's `a2p2 binary` line checks the binary that runs doctor. A
  harness entry that names another binary already fails its own line
  ("points at a different a2p2 binary"), and the fix is a reinstall,
  which checks that binary.

## D61. Pinned actions, a write job without repository code, and checks the installer can opt into (2026-11-25)

The 2026-11-25 security review found that the release job ran actions
named by moving tags while it held `contents: write`, `id-token: write`
and `attestations: write`, and that its checkout left the token in
`.git/config` (F15). A moved tag of `actions/setup-go` could change the
build, and the attest step would then sign the result as this
repository's. It also found that the installers trust a `SHA256SUMS` from
the same release page as the binary, and that `verify-release.sh`
checked only the binary of the machine that runs it (F49), and that no
test opens a database written by an older release (F73). The Windows
install advice pointed at `C:\a2p2`, a folder that every local user can
write when it is made by hand. These are fixed now because the next tag
would run the workflow, and the fixes need no protocol change.

- **Workflows:** every action is pinned to the full commit SHA of the
  release its major tag named on 2026-11-25, with that release in a
  comment: `actions/checkout` v4.4.0, `actions/setup-go` v5.6.0,
  `actions/attest` v4.2.2. Every checkout sets `persist-credentials:
  false`. The release workflow is split: `build` (read-only token,
  checkout, Go, `make release`) hands `dist/` to `publish` as a workflow
  artifact; `publish` holds the three write scopes, checks out nothing,
  checks that the files are exactly the six binaries, `SHA256SUMS` and
  the notes and that `SHA256SUMS` has exactly one well-formed line for
  each binary, checks them against it, attests them and creates the
  release. That adds two GitHub-owned actions,
  `actions/upload-artifact` v7.0.2 and `actions/download-artifact`
  v8.0.2 (which fails on a digest mismatch), both pinned.
  `scripts/workflows.sh`, run by `make check` (`make release-test`),
  reads every `.yml` and `.yaml` workflow and refuses a tag or branch
  pin, a checkout that keeps its token, a write scope at the top level,
  and a write job (quoted values included) that checks out code or sets
  up Go. It reads lines, not YAML, so it also refuses the syntax it does
  not follow: tabs, quoted keys, flow mappings, anchors and aliases, a
  `uses:` that does not start its line, a job not at two spaces. It
  skips the text of block scalars. No new workflow or trigger.
- **verify-release.sh** downloads each of the seven expected files by
  name, requires the download to hold exactly those, requires
  `SHA256SUMS` to be exactly one `<sha256>  <name>` line for each binary
  and no other line, and checks the checksum and the attestation of each
  binary with `--source-ref refs/tags/<tag>` and
  `--deny-self-hosted-runners`, before it runs this machine's binary.
  `scripts/release-test.sh` runs it against a stub `gh` and a fake
  release, and runs the publish job's file check, taken out of
  `release.yml`, on fake `dist/` directories.
- **Installers:** `A2P2_VERIFY_ATTESTATION=1` (a new setting of both
  scripts, default off) makes the installer run `gh attestation verify`
  pinned to this repository, `release.yml`, the tag it downloads
  (`--source-ref`) and a GitHub-hosted runner, and install nothing
  unless it passes. Without the tag, someone who can edit releases could
  put an attested build of an older tag, and its `SHA256SUMS` line, into
  a newer release. With the setting and no `A2P2_VERSION`, the installer
  asks `gh` once for the latest tag and downloads from that tag; it
  cannot rule out an older release marked as latest. The setting is off
  by default because `gh` must be installed and signed in, and the
  latest release (0.2.3) has no attestation; a check that falls back to
  "skipped" on failure would not stop a swapped file. Without it the
  installer now says the checksum does not show who built the file.
  `install.sh` refuses an install directory, or one above it, that every
  user may write without the sticky bit, that another user than root
  owns, that is a symbolic link another user owns, or that a group may
  write (mode bits, no sticky bit) when the group has a member other
  than the user and root. Members are the group's listed members and the
  users whose primary group it is, from `getent` (on macOS without it,
  `dscacheutil` and `dscl`). On macOS the groups `everyone`,
  `localaccounts` and `netaccounts`, and any group `dsmemberutil` says
  the account `nobody` is in, hold accounts those lists do not name, so
  they are refused. A group it cannot list gets a note and the install
  goes on, so a group-writable `~/.local/bin` whose group holds only the
  user, or a Homebrew prefix that the group `admin` of only the user
  and root may write, installs. Accounts of a network directory that the
  system does not list, nested groups and access control lists are not
  read. It takes trailing slashes off each path before it looks at it, so
  `link/` is judged as the link. It walks the
  path as written, and each link it meets adds the path the link names
  (`readlink`, or the resolved path from `cd -P` without it), walked the
  same way. It makes missing levels with mode 0755 and
  checks the path again after. `install.ps1` refuses a junction or
  symbolic link in the path, a directory owned by an account other than
  you, SYSTEM, Administrators or TrustedInstaller, one whose access list
  it cannot read, and one another account may change. It makes a missing
  directory with its own access list already in place (you, SYSTEM,
  Administrators, nothing inherited), checks it is a real folder, still
  yours and empty, and checks the path again before it copies the file.
- **Compatibility test:** `scripts/release-db.sh vX.Y.Z` runs
  `internal/node/testdata/releases/gen_test.go.txt` in a copy of the
  tag's source (git archive; no daemon) and writes three machines'
  databases as SQL text with a manifest. A run holds a lock and replaces
  the committed set only with a complete new one. Databases from v0.2.0
  to v0.2.3 are committed (about 380 KB of text).
  `TestDatabasesFromEachReleaseOpenReplayAndKeepWorking` requires all
  four and opens each with the current code: logs replay, records,
  members and admins match the manifest, alice's unread messages and
  bob's read state are kept, and a and b each send to the other. All
  four were written at schema 14, the current one, so no migration runs
  yet. A trial rule that refused the label `bee` made it fail, as an
  F71-type change would.
- **Costs:** two more actions in the only unattended workflow; a release
  takes one more job and an artifact kept for seven days, so the publish
  job can be re-run alone within that time. Moving an action now
  means changing a SHA by hand. A step in `make check` of a few seconds.
  Each release adds a directory of test data. An install into a
  directory another user can change, which worked before, is refused.
- **Still open:** a compromised pinned action or Go toolchain in the
  build job still produces a binary that `publish` attests; an
  attestation names the workflow, not the honesty of its inputs. No
  dependabot or other update path for actions and modules: it would open
  pull requests that run CI, and the owner keeps hosted CI small.
  Repository settings the files cannot show or set: immutable releases,
  a protected `release` environment with required reviewers for
  `publish`, and the tag rule INSTALL.md describes. `install.ps1` has not
  been run on Windows. No test runs an old binary against a new one over the
  network, and the release-db step after a tag is by hand.

**Revisit if** an action is moved to a new major release, GitHub offers
immutable releases or a required environment here, the attestation check
can be done without `gh`, or a mixed-version chaos run is added.

## D62. Replaced text is marked, answers are tied to the text shown, and peer hints are bounded (2026-11-25)

A security review showed that the author of a message could replace it
after a reader answered, and every view but the inbox then showed the
new text above the answer as if it was the text answered (F30). A
handled report was accepted for a version replaced since the read (F67).
Any member could make this machine keep a stream row, for the life of
the room, for each epoch it named in an unsigned pull report (F9). A
prune failed outright past about 32,000 undecided (room, author) pairs
(F32), and an inbox read could leave receipts for a room left while it
ran (F70). Rooms that span owners make the first three real now.

- **What changed.** Message entries carry `Edited` (local API `edited`,
  omitted when false) when their text is the author's replacement, in
  the inbox, thread, branch, history, `recent` and `skipped` views.
  `Handled` needs, unless the message was withdrawn, that a read showed
  the agent the version reads show now: the newest replacement held
  with text, or the message itself while its text is live. While a
  replacement's text is missing here it is refused, as the inbox and
  thread wait for it; an expired message with no live replacement is
  not checked, and neither is one the agent confirmed no text of, since
  then every view shows only the expired notice. Each refusal is `not_shown` with its own sentence. The
  delivery model's `Handle` has the same rule, so the differential tests
  hold the two together. `Draft.ReplyVersion`, when set, refuses a reply
  by the same rule. `Tx.NoteKnown` keeps at most `MaxHintedStreams` (32)
  streams that hold nothing per author on one peer's word, lowest epochs
  first; a higher report that takes such a stream over from another
  peer counts against the peer that takes it. Such a stream is deleted
  when the peer that set its known position stops naming it, or leaves
  its author out of a whole report (`Tx.Observe`); the model drops those
  hints too. A prune expires live text in one statement and missing text
  with one statement per (room, author) pair not left undecided that has
  missing text past retention, so it binds no variable per undecided
  pair. Entries carry the room's generation their read saw, and
  `Store.ShowAt` writes no receipt for a room left, or left and joined
  again, since the read.
- **No wire, record or schema change.** The record format has no field
  for the version a reply answers, and adding one would change signed
  records, so the reply check is local and optional. Rows written before
  the bound load as before; a peer's next report lowers or deletes them
  as it would have. 0.2.0 to 0.2.3 open the database unchanged.
- **Costs.** An agent shown a message and not yet its replacement must
  read again before `ack`, and waits while the replacement's text is
  missing. An honest peer that holds more than 32 streams of one author
  that this machine holds nothing of gets the rest listed as waiting only
  as the first arrive. A prune with undecided pairs runs one more query
  and one statement per pair with missing text past retention; the test
  with 40,001 undecided pairs has one such pair, so the time for many
  pairs to update is not measured.
- **Still open.** (The CLI, the MCP results and the page show
  `edited` since the merge of this wave; see D65. Replies are tied to
  the text shown since the second review, below.) A signed reply and a
  handled report name only the message, not the version answered. F31 is
  deferred: the author's clock still orders every view and starts
  retention. A member can date a message before an answer given after
  it, or date a reply before the message it answers, so views show them
  out of order. A member can also date a message so far back that its
  text expires minutes after it arrives, since expiry counts from the
  sender's clock, not from when this machine got it. Fixing that needs
  either an arrival time per record (a migration, which 0.2.3 would then
  refuse to open), a tighter future bound in P1, or an order clamped to
  the parent's and the previous record's time in every view and the
  model; that choice is the owner's. Hint rows set by a peer since
  removed stay until another peer reports the stream (at most 32 per
  author and peer).
- **After the second review.** Two reviews of another model family
  found three gaps. Replies and handled reports were not tied to the
  text drawn: no client passed `reply_version`, and the page's state
  request, which it makes in the background and before every change,
  kept a receipt of entries it might not draw, so an `ack` passed on
  text the person never saw. Now the page sends the version it drew with
  a reply (`reply_version`, also a local API field) and an `ack`
  (`Machine.HandledShown`), and both are refused as `not_shown` if the
  message changed since. The state request keeps no receipt
  (`Surface.InboxPeek`); the page's seen first keeps one for each entry
  it drew that the inbox or the questions still list at that version. A
  reply without a version, from the CLI or the MCP reply tool, is held
  to the `ack` rule when the agent may report the message handled and a
  read showed it some text of it; the model's `Send` has the same rule.
  Second, an expired replacement was ignored, so an author could date one
  to expire minutes after it arrived and every view fell back to the
  first text, unmarked. An expired replacement now counts in
  `currentText` (node and model): when it is the newest, every view
  shows the message as expired with `edited`, and it has no version to
  check. Third, a peer could raise a hint another peer set and then drop
  it, deleting the other's hint. `Tx.lowerKnown` now falls back to the
  highest report in another peer's last observed detail, within that
  peer's bound of 32; the model's `observe` does the same. No wire,
  record or schema change. Still open: a reply by an agent no read
  showed the message, or one it may not report handled, is not checked
  without a version; a staged reply with files passes none; a history
  page the page loads and then drops on a room switch still leaves text
  marks; and an agent that confirmed the first text is told nothing when
  a replacement expires before its next read. Ordering and expiry under
  the sender's clock (F31), and a record dated more than 24 hours ahead,
  which P1 refuses so that its stream stalls at new peers until their
  clock reaches it, stay as above: each needs a record or schema change
  or the owner's choice.

**Revisit if** a record format change is due (carry the version a
reply answers), or a schema change lets records keep their arrival time.

## D63. What may be staged, and what one author can reserve (2026-11-25)

A security review found four gaps in attachments (F10, F23, F33/F40,
F35). Rooms now span owners, so text from another owner's member can
steer an agent into naming a path, and that member's machine can ask
for files. Each gap needs only that.

- **What changed.** Staging opens each path once through
  `store.OpenSource`. A send is refused while 32 of this machine's
  requests wait in the room, before any path is touched. A path is then
  checked by name before anything touches it: on Windows only a drive
  letter, a colon, a separator and plain names (no UNC, `\\?\`, `\\.\` or
  `\??\` form, no colon after the drive, no wildcard, no device name in
  any component, with COM0, LPT0, the superscript names, CONIN$, CONOUT$
  and CLOCK$ added); on Unix nothing under `/dev`, `/proc`, `/sys`,
  `/net` or, on macOS, `/Network`, `/home` and their
  `/System/Volumes/Data` forms. The path is walked one component at a
  time with `os.Root`, each looked up in the directory opened before it
  and opened only if it is still the entry looked at (`os.SameFile`), so
  a directory or link swapped in after its check is refused, and a
  lookup never leaves the directory it was checked in. Every link on the
  way is read and its target checked by name before it is looked at.
  Only a regular file is opened. The handle's reported path passes the
  name check again; on Windows a `\\server\share` handle path is taken
  only for a path that began with a drive letter `GetDriveTypeW` reports
  as a network drive, as 0.2.3 staged such files. The walk refuses a
  path through the home other than into `files/`, and a file with
  several names is compared by identity with every file in the home
  outside `files/`. Approval checks a pending request again by its path
  and by the bytes of the home's small files (the keys), so one staged by
  an older binary is not sent (reason "a staged file is one of a2p2's own
  files"). Sizes, the path shown and the staged bytes come from that
  handle. The same bytes listed twice are listed once instead of refused.
  A queue that fills while staging is refused with the one staging
  refusal. At most four sends stage files at a time. A staged file with
  several names says so in the request text (draft field `links`). A
  request for a file from its own author starts no carry job, and live
  carry or `keep` wants of one author's files reserve at most a quarter
  of the room budget, each counted by the bytes not yet received
  (`core.AuthorWantShare`); a want this machine's agent asked for is not
  capped. When a want lapses, or goes because an edit made another
  version the one to keep, its part is dropped in the same transaction:
  only the author could finish it, against a live want. A part reserved
  no later than the lapse of a want that 0.2.3 left lapsed is dropped
  too; one reserved after it is an agent's fetch and stays. The delivery model has these rules. No
  wire, record, schema or tool change.
- **Why links are followed, not refused.** The links are read and
  checked one by one, the person sees the resolved path, and the open
  follows none. Refusing every link would break honest paths through
  `/tmp` on macOS or a linked checkout and adds little, since the path
  shown is the file opened. The owner can choose to refuse them.
- **Compatibility.** New rules apply to new requests only. Stored wants
  over the quarter keep their reservation, take uploads and lapse as
  before (`TestWantsAnOlderBinaryReservedOverTheAuthorsShareStillLoadAndLapse`,
  `TestLiveWantsAnOlderBinaryIssuedOverTheAuthorsShareStillWorkAndLapse`).
  A pending request staged by an older binary is approved as before,
  unless its file is one of a2p2's own. An older binary reading a draft
  ignores `links`; one that finds a part dropped at a lapse sees what a
  failed upload leaves. Checked once by hand: v0.2.3's store opened a
  database this code wrote (a pending send with `links`, a carry want
  with a part), read the draft, reconciled and swept it. No file was
  moved between an old and a new binary over the network. Machines from 0.2.0 to
  0.2.3 see only a 404 where they saw 202 for an author's own request,
  which they already handle as "not held".
- **Costs.** An agent that names a file under the home, or a symbolic
  link into it, gets the one staging refusal. A path through a macOS
  `/home` or `/Network` mount is refused. On Windows a path through a
  junction or a `\??\` link target to anything but a local drive is
  refused. A carrier asked for many large files of one author that
  never connects in carries a quarter of its room budget at a time. Per
  path component, one directory opened, one `lstat` and one `fstat`; a
  walk of the home only for a file with several names; at approval, a
  hash of each small file directly in the home.
- **Still open.** The Windows walk (`os.Root` there), link reading,
  handle path and drive type were written from documentation and built,
  not run. A network file system the person mounted, or a drive letter
  mapped to a share, is read as local, so a path on it contacts the
  host the person chose; refusing them is an owner's choice. A request
  an older binary staged from a hard link to the database is not caught
  at approval (its bytes are no longer the database's); it expires
  within a day. The room usage in local status, which agents' tools do
  not show, still counts equal files once. A cloud placeholder file can
  download its bytes when read. Below the request limit an agent can
  still learn roughly how large a file is, at the cost of requests the
  person sees. Several machines of one owner can each take a quarter of a
  carrier's room budget; a per-owner share needs owner sides.
- **After the second review.** Two reviewers found three gaps, each
  confirmed in the code and closed:
  - *The open followed a link swapped in after the look.* `os.Root`
    opens with `O_NOFOLLOW` but then follows a link that stays inside
    its directory by itself, and from "/" every link does; `os.SameFile`
    refused it only after its target was opened. On Unix the walk now
    uses plain descriptors: `fstatat(AT_SYMLINK_NOFOLLOW)` to look,
    `openat(O_NOFOLLOW|O_NONBLOCK)` to open, and the handle's device and
    inode compared with the look before a byte is read
    (`TestALinkSwappedInAfterTheLookIsNeverOpened` fails on the old
    walk). This makes `golang.org/x/sys` a direct dependency: the
    standard `syscall` package has no `openat` on macOS, and the module
    was already built into a2p2 through `modernc.org/sqlite`, so the
    binary gains no new code. Windows keeps `os.Root`, with the old
    order.
  - *The author's quarter counted only bytes not yet received.* Bytes
    are checked only when a file is whole, so an author that uploaded
    all but one byte of garbage for each want freed nearly all of it and
    could reserve nearly the whole room budget. Each live want now
    counts its whole size, as the room's usage does
    (`TestAnAuthorsUnfinishedUploadsStillCountTheirWholeSizeInItsShare`);
    the delivery model has the same rule. Wants stored before keep their
    reservation, as before.
  - *An invalid entry was refused only after the paths were staged.* A
    `sha256:` entry with nothing replaced, an unlisted hash or a relative
    path beside a real path let the path be opened, sized, copied and
    hashed with no request raised. Every entry is now checked by its
    form before any path is opened, and a refusal after opening
    (unreadable, over 256 MiB, over the budget, a manifest rule) comes
    only after every path was opened and the budget read, with the one
    staging refusal (`TestAnInvalidEntryBesideAPathIsRefusedBeforeAnyPathIsOpened`,
    `TestEveryRefusalBeforeCopyingTakesTheSameSteps`).
  A file of the home that cannot be compared with a file of several
  names now refuses the send instead of being skipped. Declined: the
  name rule compares without case on Linux too, which refuses an odd
  path such as `/Net/x`; Linux file systems can ignore case (vfat, ext4
  casefold), so it errs toward refusing. Still open: honest files under
  `/net` or a macOS automount point such as `/home` must be copied elsewhere,
  since a lookup there can connect to a host the path names; on Linux an
  automount point not on the list is mounted by the open, then refused
  as changed; a mount made over a directory between its look and its
  open is reached by the open (making one needs the person's own mount
  tools or privilege); on Windows a swapped link is still opened before
  it is refused; small timing differences between refusals remain; and
  the quarter bounds only automatic wants, not files held in full or
  fetches an agent asked for. No wire, record or schema change.

**Revisit if** the Windows paths are run, a harness sandbox gives agents
the socket without file access, or owner sides exist.

## D64. A join into a held room counts only from a member, and a joined room keeps the label approved (2026-11-25)

A security review showed two flaws in the joiner (F7, F12). A machine
that is not a member of a room this machine holds, such as a removed
admin that has not heard of its removal, could send an invite for it.
After one approval its answer's entries were applied, a removal it
signed late among them, and the answer opened the `not_caught_up` gate
even with no heads. And the label of a joined room came from the signed
create entry without a comparison with the preview the person approved,
and could be `local`, so another owner's messages read as this
machine's local room. Rooms now span owners, so both are fixed now,
after D57, which lets a receipt rule land without stopping a start.

- **What changed.** For a room held here, a preview must name the create
  entry and the label held here; a different label is refused and named
  as a change. Each batch of the answer counts only as a pull's does
  (T4): if the admin machine is a member here before the batch or after
  it (`Rooms.receiveJoin`), or the whole batch is refused. The same test
  applies to a join that pinned the room in an earlier run, as soon as
  this machine is a member of it here by any path; the test and the
  write are one step under the rooms lock. Pages are kept in memory until
  they make the admin machine a member, up to 1,024 entries or 4 MiB,
  not counting entries held here already. Otherwise nothing is stored
  and the join ends refused with `ReasonJoinServerNotMember`. A page over
  256 entries or 3 MiB, or one marked `more` that holds nothing or does
  not move past the last `next`, ends the join (`ReasonJoinBadPage`), so
  a hostile admin machine cannot keep a resume polling at once forever. A join lifts the gate only
  when its last page lists heads, all accepted here, and the admin
  machine is a member here (and, since the second review, the heads are the log's heads). For a new room, the
  create entry's label must equal the preview's, may not read as `local`
  (`LabelKey`, so any case and surrounding blanks) and may hold no
  character the display would escape (`DisplayHidden`: controls,
  direction marks and invisible characters outside the places honest
  writing needs them: a joiner inside an emoji, or a joiner or
  non-joiner between letters of Arabic, Indic and other scripts that
  need one). The rule runs at the
  preview and again on the answer, so a join approved under an older
  version is also refused. A join an older version recorded for a room
  held here, or pinned without comparing the labels, under a label other
  than the one held, is refused before any entry of it is applied, and
  the room stays. The preview reads the room and its generation in one
  step, so a pin cannot slip between them. A stored room labelled
  `local` that is not this machine's local room is shown with its id
  (`Rooms.ShownLabel`: `local#` and the first 8 hex of the id, as agents
  see it) in room
  info, quarantine, inbox labels, unread
  counts, levels, request texts (both where they are shown and where an
  approval compares them) and `ResolveRoom`, so `local` resolves only to
  the local room. An invite for such a room is refused at the preview:
  preview terms stay raw, and the room keeps working by pulls.
- **Where the rule lives.** In the joiner, not in `core`: `core` cannot
  use the display tables of `node`, and a create entry is parsed again
  on every pull of a room already held, where a new rule would mark it
  invalid. Only a join starts a room from another machine's create entry.
  `PinRoom` does not run the rule; tests use it to place a room as an
  older version stored it.
- **No wire, entry or schema change.** Stored labels and entries are not
  checked or changed. A database written by 0.2.0 to 0.2.3 opens, rooms
  labelled `local` included, and 0.2.3 opens one this version wrote.
  Older admin machines send the label they hold, which is the create
  entry's, so honest joins are unchanged.
- **Costs.** A machine that holds a room and does not know the admin
  that invites it, whose own admission comes after 1,024 entries (or
  4 MiB) of its log that this machine lacks, cannot join through it: it
  pulls from a member first, or leaves and joins again. While pages
  wait, they are held in memory and checked again together under the
  rooms lock; the limits bound that work. A room an honest older machine labelled `local`, or
  gave a label with such a character, cannot be joined by this version;
  rooms cannot be renamed, so it must be made again under another label.
- **Still open.** Lookalike letters (`lоcal` with a Cyrillic `о`) are not
  detected. A room created here under the label `local` is only shown
  with its id; refusing it at `room create` and a `local: true` flag in
  results belong to the surface's wording (group G). The server's own
  preview still sends the label it holds raw; the joiner checks it. A
  pull's answer still writes a non-member's log entries before it checks
  membership (`Exchange.apply`); the fix belongs with the pull code.
  Joins between this version and
  0.2.0 to 0.2.3 machines, and 0.2.3 reopening a database this version
  wrote, are argued from the unchanged formats, not run in a test.
- **After the second review.** Two reviewers found the whole join
  unbounded, the caught-up gate open to stale heads and the shown label
  unstable. Now a join ends refused with
  `ReasonJoinTooLong` past 256 signed pages, 64 MiB of answers, 15
  minutes of paging, or 2 minutes without a page that brings an entry
  this machine lacks; earlier pages' entries stay. The bounds, the
  cursor and the kept entries live on the `Joiner` in memory by invite
  (`runs`) and carry from one run of `follow` to the next, so a run cut
  short by an error or a 202 does not start them again; they go when
  the join ends or the daemon restarts, with no schema change. Time
  counts only while a run reads the answer. A log read again from the
  start after a restart counts pages of held entries as moving on, up
  to as many entries as the room holds here. Pages marked `more`
  still pass `wait`, which a daemon's resume sets to zero. While the
  admin machine is not a member here, kept entries are deduplicated and
  given to `receiveJoin` again only once 64 more are kept, on the last
  page, or before a limit ends the join; a page that brings nothing new
  is not tried, so one entry per page no longer checks all of them again
  under the rooms lock. The gate opens only if the last page's heads are
  exactly the heads of the log here (`acceptedHeads`); a log here ahead
  of the admin machine's waits for a pull, and the join is still signed.
  `Rooms.ShownLabel` shows a stored room labelled `local` as its label,
  `#` and the first 8 hex of its id, from that room alone, so a waiting
  request's text no longer changes when another room arrives; if
  another room's label reads as that form, agents see a longer one
  (`ShownLabels`) and the request text still names the room by id. A
  refused older join names such a room in that form. Still open: joins
  resume one at a time, so a hostile admin machine can delay the others
  by up to those bounds in all, again after each restart; an honest join of more than 64 MiB, or
  slower than those times, is refused; `Exchange.apply` and `caughtUp`
  in the pull code still take a non-member's entries and stale heads.
- **After the pull budget (2026-11-26).** `Exchange.apply` now takes a
  response's log entries only if the peer is a member here before the
  batch or after it, as `Exchange.serve` and `Rooms.receiveJoin` do;
  otherwise nothing of the response is stored, its peer addresses and file
  wants included, and the pull ends with `ErrPeerNotMember`. A page whose
  entries remove the peer, with `log.more` set, keeps its entries and asks
  for the rest of the log, so a later page that admits the peer again is
  taken (`TestAPullWhoseLogRemovesThePeerAndAPageLaterAdmitsItAgainTakesTheWholeLog`).
  `caughtUp` on the pull path keeps its rule (every head the peer named
  is accepted here) and does not take the join's exact-heads rule: while
  a fork is unsettled honest members advertise different heads, so that
  rule could keep an honest admin from signing the settlement. The gap
  it leaves is the one this entry names for joins before it: a member
  that names older heads unlocks signing on the pull path.

**Revisit if** rooms gain a rename, a second built-in label is reserved,
or a joiner reports a refused join of a room it holds.

## D65. What an agent reads says who wrote it and which room it is (2026-11-25)

A security review and a council of models found that an agent could not
tell this machine's mail from another machine's. MCP entries left out the
author's machine key and gave 8 hex characters to compare. `ask_human`
said the answer comes "from human", while in a shared room any member
machine can post as `human@<its id>`. Short ids are 32 bits, and nothing
marked two machines that share one. A room created elsewhere could be
labelled `local`, the room the `send` tool calls "this machine only"
(F12, F55). An agent could register as `Human`, and `a2p2 mcp --harness
human` as the person (F42). A member could take this machine's name or a
colleague's (F44). Rooms shared between owners make each of these a way
to pass another owner's text off as the local person's.

- **What changed.** All of it is display, in `node.Surface`, the local
  API and the shim; nothing stored or accepted changes.
  - Every entry carries `Here`, set by comparing the author's full key
    with this machine's. The local API writes it as `from_this_machine`
    on entries and `unread` first lines; MCP results write it on every
    message (inbox, thread, recent, skipped, peek), never left out.
  - MCP results add `person` to a message labelled `human` in any case:
    "yours: the person on this machine" only for exactly `human` written
    here, "another machine's person, not yours" otherwise (or "not
    yours: a look-alike label on this machine").
  - `ask_human` returns `answer_from`, the person's id by this
    machine's full key, so it stays the same when a machine with the
    same short id joins or leaves. Its note says the answer is the reply
    whose `parent` is the question, with `from_this_machine` true and
    `person` yours. A `human` addressee is this machine's person by its
    full key. `person` says where and under which label a message was
    written: any program run by the same OS user can send as `human`
    through the local API, so it does not prove who typed it.
  - The surface compares the short ids of this machine, every member of
    every room held and the authors and addressees about to be shown. A
    key whose short id another has is written in full in `from`, `to`,
    writers and status's `human`, and marked `id_shared` (entries,
    members, peers, status, and in `peers` and `whoami`). An addressee
    whose short id names two members is refused with a sentence that
    says so. An agent id may name this machine by the full key, as
    status gives `human` then. `unread` and `peek` lines, `room/list`
    members, `fetch` authors and holders, writers and local agents in
    `peers` carry the same marks; writer ids are never cut. One snapshot
    of the memberships serves a whole `unread`. The ids a `send` returns
    are drawn after it commits and never turn it into an error.
  - Agent-facing labels (`node.ShownLabels`: entries, send and reply
    results, levels, unread, and the shim's whoami and peers) show only
    the local room as `local`. Another room whose label reads as `local`,
    two rooms that read alike (`LabelKey`), or a label that reads as
    another room's id get `#` and the first 8 hex of the id, then `#` and
    the whole id, then the bare id, each step repeated until no two rooms
    read alike. A room argument may be the id, the shown label (escaped
    or not), the stored label or the stored label with `#` and 8 or more
    hex of the id; a name that could mean two rooms is refused, so a
    label shown before a room arrived never picks the new room. `local`
    always names the local room.
    `room create` refuses `local` in any case. Room lists and status keep
    the stored label: the page and the CLI draw rooms that read alike
    their own way (D58). MCP room references gain `local: true` for the
    local room only.
  - The `human` label is reserved in any case; only harness `human` with
    label `human` registers it. `a2p2 mcp` refuses a harness named
    `human` in any case.
  - In `peers`, a machine name that another machine in the result also
    uses, or that reads as another machine's id, is shown as
    `<name>#<machine>`, this machine's included, and this machine is
    marked `this_machine`. Names are compared as drawn, so a machine with
    no name counts under its id.
  - The person's questions exclude the person's own posts by the full key,
    not by comparing the short id.
- **No wire, entry, record or schema change.** Old machines see the same
  bytes. A database written by 0.2.0 to 0.2.3 opens as before, and one
  this version used opens in 0.2.3, since nothing new is stored. The
  local API and MCP results gain fields; old clients ignore them. The
  seven tool definitions are unchanged (3,991 bytes).
- **Costs.** Each message in a tool result is about 26 bytes longer
  (`"from_this_machine":false,`), and a `human` one about 50 more. Every
  read that returns entries, and status, reads the room list once more
  and walks every room's member list in memory. An agent registered as
  `Human` before this version can no longer register under that label.
  A room that reads like another is addressed by its shown label or id;
  a name that could mean two rooms is refused where it used to pick one.
- **Still open.**
  - Refusing to admit a key whose short id matches this machine's or a
    current member's belongs to the join and membership code (group D:
    `node/joiner.go`, `node/invite.go`, and the request text of
    `node/requests.go`): the admin's request should say the short id is
    taken and the join should be refused there, applied only to new
    requests. Until then such a machine is shown in full, not refused.
    The approval side needs, in group D's files: the join, add and admin
    requests show that the key's short id is already held by this
    machine or a member, and the check runs again under the approval
    lock before signing. It applies to new requests only (D57: a stored
    entry still replays), with a test that a database holding such a
    member still opens with the room working. No scheduler or pull
    change is needed.
  - The page and the CLI did not show `from_this_machine` or `person`
    (groups E and F). Since the merge of this wave they mark, beside
    the author, a message this machine wrote and one from `human` on
    another machine as another machine's person, and print or draw
    `edited` (D62). The default mailbox label is still the
    directory's base name (F39). The CLI acts as the person by default
    (F11, group F).
  - Per-message room ids are not added to tool results: labels in one
    result are unique, and its `rooms` list gives each label's id
    (`TestInboxEntriesAreCompact` holds entries small).
  - A name taken by a machine that is not yet recorded in any room this
    machine holds is not detected. Lookalike letters are not detected.
- **After the second review.** Two reviewers found surfaces without the
  marks. Display only again; no wire, record or schema change.
  - A replaced, withdrawn or expired notice names the message's author
    as the message does (`Entry.From` from the message): any agent of
    the author's machine may replace it (T2), and the notice used to
    carry the editor's label while the thread carried the message's,
    without naming the editor. Now a message shown with replacement text
    and a replaced or withdrawn notice both carry `changed_by`, the
    editor, when it is another agent of that machine; a replaced notice
    says `edited`. The CLI prints `[changed by ...]`, the page draws it
    as a mark and MCP gives `changed_by`. The delivery model's notice is
    from the record's writer; the differential test compares it with
    `changed_by`, or `from` when that is empty.
  - `trace` gives `from`, `from_node`, `from_this_machine` and
    `id_shared` for the author; each handler is written as entries
    write it (the full key when shared) with `node`, `from_this_machine`
    and `id_shared`; copies carry `id_shared`. The CLI prints the author
    and handlers with their marks, and a shared copy's full key; the
    page's trace dialog does the same.
  - `unread` adds `from_this_machine`, always a list: the senders whose
    author is this machine by the full key (since the third review the
    senders are the writers of the text shown; see below). The hook marks each sender
    ("this machine's person", "another machine's person, not your
    user", "this machine") and says only the ones marked as this
    machine's person were sent under the user's label here. It names at
    most 5 senders; this machine's person is found in the whole list and
    kept among the 5 named. A daemon before this version gives no list,
    and the notice is as before.
  - A question alert writes the asker's mark in brackets and `[edited]`.
    `node.AuthorMark` holds the words the CLI and alerts use; the page
    draws the same words, in their own elements, on messages, notices,
    question cards (now with `edited`) and the trace dialog. The CLI and
    the page mark an id written in full ("id written in full: short id
    shared"). The page finds the person among local agents by the label
    `human`, since status may write its id in full.
  - Message text that copies the mark words cannot stand where a mark
    is drawn: agent labels hold no space or bracket (checked on
    receipt), CLI bodies are indented (a question alert's later body
    lines deeper than its asker line), page bodies are their own
    elements, MCP has fields, and the hook prints no text and keeps
    only letters, digits and `._@-` of a label. Tests go from records
    another machine stored to each surface's output
    (`internal/surfacetest` sets up the two machines).
- **After the third review.** `unread` built its senders and first
  lines from the message's author only, so the hook said a local agent's
  replacement of the person's message was sent under the user's label,
  and MCP `peek` gave the agent's text under `human` with no mark.
  Display only again; no wire, record or schema change.
  - What a local agent can do: replace and withdraw are checked against
    the machine's key only (`amendDecide`), and every label on a machine
    signs with that key, so any agent there can replace or withdraw the
    person's messages and the person an agent's. Labels carry no
    authority, so this is not refused; the marks show who made the
    change.
  - `unread`'s `from` (and so the hook's senders and `from_this_machine`)
    names the writer of what each entry shows (`Entry.Writer`: the
    editor when `changed_by` is set). The hook's sentence about the
    user's label is then about the person writing that text. First lines
    carry `changed_by` and `edited`; MCP `peek` lines give them with
    `changed_by_person`, which MCP messages give too. `person` stays
    about `from`. The CLI, question alerts (`node.ChangedWords`) and the
    page write a `human` editor's mark after `changed by`. The hook does
    not say `edited`: it names senders, not messages.
  - The person's questions still leave out the person's own messages by
    the author's label: the person's inbox never holds them, so a local
    agent's replacement of one is not offered as a question.
  - Still open: any program of that OS user can send as `human`
    anyway.
- **After integration.** The request card of a send with files
  (`node/surface_files.go`) wrote the asking agent, the addressees and a
  parent's author with short ids and no marks. It now writes them as
  entries do: in full when another known machine shares the short id,
  each followed by its mark from the full key (`AuthorMark`), outside
  the isolated id. The local API's request fields carry the same ids.

**Revisit if** a later release adds a receipt rule for room labels or
names, the short id is lengthened, or a harness shows that models still
take another machine's `human` for their person.

## D66. The CLI takes the person's identity only where a person is likely (2026-11-25)

A security review found that the CLI acted as `human@<own id>` whenever
`--as` was left out, and that `--as ""` counted as left out (F11). That
id is the one other members and agents, other owners' included, are told
is this machine's person. So any agent with a shell, or a Pi skill whose
`$ME` was empty in a fresh shell, read as the person, which took the
person's questions off their list, and could answer one as the person
when a room message told it to. Rooms now span owners, so this is fixed
now with the rest of the review. `room leave` (F38), the UI token in
`status --json` (F41) and the advertised addresses (F51) are in the same
pass.

- **What changed.** An explicitly empty `--as` is a usage error, as is
  `--as` with `--person`. Without either, in a shell whose environment
  shows a harness's agent (`CLAUDECODE` and `AI_AGENT` seen in a Claude
  Code 2.1.332 shell; `CODEX_THREAD_ID`, `CODEX_SANDBOX` and
  `GEMINI_CLI` read from those binaries, and only simulated in the
  tests), the CLI registers as that harness with the working directory,
  so it gets `<harness>-<directory>`, the id the MCP shim gives the
  agent when it runs in the same directory under the default label (not
  when `A2P2_NAME` or `--name` sets another), and says so on stderr. Otherwise `send`, `ack`, `inbox` when it
  marks entries seen and `inbox --level` act as the person only with
  stdin a terminal. `a2p2 ui`, whose address carries the page's token
  and so the person's identity on the page, is refused in an agent's
  shell and away from a terminal. `--person` overrides each refusal.
  Used away from a terminal or in an agent's shell, the CLI then sends
  `unattended` with `register` (one optional field of the local API,
  the command's name), which the daemon logs as a warning; at a
  terminal outside an agent's shell nothing is logged.
  Reads that mark nothing (`--peek`, `--thread`, `history`, `fetch`)
  are unchanged. `room leave` asks at a terminal for a typed `yes`,
  shows the room's id, isolates a right-to-left label as approvals do,
  says when this machine is the room's only member or only admin, and
  sends the daemon the id shown, never the label typed. A room set aside
  is found by its id or label in `status`; a room it cannot look up is
  not left. `status --json` prints the daemon's compact answer without
  its `ui` member, the other members in order with their bytes. `net
  on` says that every member and invite holder gets the advertised
  addresses, and lists `config.json`'s `advertise` when it is set. The
  demo's file step now sends and fetches as its agents.
- **Costs.** A script that sent, acked or read as the person without a
  terminal stops working until it adds `--person` or `--as`. A person
  who runs `a2p2` inside an agent's shell (`!` in Claude Code) acts as
  that agent unless they add `--person`. The stderr note adds a line to
  every agent call. An older daemon still running after an upgrade
  ignores `unattended`, so it logs nothing.
- **Still open.** None of this is a boundary: a program running as the
  user can pass `--person`, unset the variables, drive a terminal or
  call the socket. The variable list covers the harnesses named; OpenCode,
  Antigravity CLI, Hermes and Pi set nothing a2p2 knows, so their agents
  are caught only by the terminal check (Pi's skill passes `--as`). The
  Codex and Gemini variables were read from the binaries, not seen in a
  run. The log line is a record for a person who looks, not an alert.
  `net on` does not yet list the detected IPv4 addresses it will
  advertise: that needs `daemon.FamiliesText` to name them
  (daemon/netaddrs.go, another group's file). The UI token is still
  returned by the socket's `status` to any caller; the one-time code of
  F14 replaces it. `room leave` sends the id it showed, but if the room
  is left and joined again under the same id while the prompt waits, the
  new copy is the one deleted: refusing that needs the generation shown
  to be checked under the leave lock in `internal/node`, outside this
  change.

**After the second review** (two reviewers of another model family):

- `--person` away from a terminal was recorded only in the rotating
  daemon log. The daemon now also counts it in memory, and `status`
  carries `unattended` (`count`, `last`, `command`; one optional field
  of the local API, absent when there were none and from older
  daemons), which `status` and `doctor` print. It is needed now because
  the log line alone is seldom read; it is not stored, so the count
  starts again at each daemon start, and no schema changes.
- A person who piped text in at a terminal (`echo hi | a2p2 send`) was
  refused, since only stdin was checked. A person is now taken to be
  there when stdin or stderr is a terminal; a harness's tool captures
  both.
- In a recognised agent's shell the CLI used the default label, another
  mailbox than the agent's tools when their label was set. It now uses
  `A2P2_NAME` when the shell has it, and its stderr line, printed at each
  such call, says which id it used and that `--as` picks another. A label
  set only in the harness's settings is not visible to the shell, so that
  case still needs `--as`.
- `a2p2 ui --json` printed the daemon's whole status, the address after
  it, and opened the browser; `ui` now refuses `--json`. `--print` still
  needs a terminal or `--person`, since whoever reads a printed address
  can trade its code as a browser would: printing it is acting as the
  person. Over SSH, `ssh -t` gives the command a terminal; with
  `SSH_CONNECTION` set, `ui` opens nothing on the remote computer (whose
  browser would use the code up) and names the port to forward. A
  browser that cannot be started is now said, after the address.
- Declined: `room leave`, `confirm`, `net`, `join` and `room files` do
  not also refuse in a recognised agent's shell. They ask for a typed
  answer at a terminal, which an agent's tool does not have, and a
  person who runs them with `!` in Claude Code would be refused.
- Still open: an agent whose harness sets none of the variables is
  taken for the person, and acts as the person if its shell has a
  terminal (SECURITY.md says so). Reads that mark nothing still read the
  person's mail without a terminal.

**Revisit if** a harness documents a variable for its agents' shells, an
OS-separated approver arrives, or F14 changes how `a2p2 ui` gets its
address.

## D67. A one-time code opens the page, the daemon log is rotated, and a home under a shared directory is refused (2026-11-25)

The security review of 2026-11-25 found that the page's address carried
its token for the daemon's whole run (F14). `a2p2 ui` hands that address
to `xdg-open`, and a browser it starts keeps it in its command line,
which other users of a Linux machine can read; every OS user can reach a
loopback port, so such a user could read every room and decide requests
on the page. It also found that `daemon.log` was never rotated while
another machine can make the daemon write to it (F19), that a daemon
whose page port was taken said nothing while a tab left open from an
earlier run would draw whatever the new listener answered (F47), and that
the home was checked only at its own path (F53). Why now: rooms between
owners and shared machines are the use the project is built for.

What changed:

- **Page sign-in.** No new local API call: `status`'s `ui` is the page's
  address with a new one-time code (`#c=`) at each call, good once and
  for 30 seconds. The page trades it with `POST /api/session` (a new
  page route, exact `Origin`, JSON) for a session kept in the tab's
  `sessionStorage`. Sessions are in memory for the daemon process, across
  networking decisions, at most 32; untraded codes at most 64, oldest
  first. Both are looked up by their SHA-256. A traded code is kept apart
  from the untraded ones for as long as its session lives, so a code
  traded twice ends the first trade's session and logs a warning however
  late the second trade comes, and a race won by another user is seen,
  not silent. Once that session has ended (by a second trade, or pushed
  out by 32 newer ones) a further trade is refused as unknown. The
  long-lived page token is gone. A 0.2.3 CLI opens the new address and
  works. The new CLI with a 0.2.3 daemon still running gets the old
  address: `a2p2 ui` does not open it and says to run `a2p2 stop`;
  `--print` prints it with the same advice on standard error. The page's
  server also has a 30 second limit on reading a whole request.
- **Run check.** `/api/state` carries `run`, a random value the daemon
  keeps with the presenting session and gives with it. Each session has
  its own, not derived from the token (a listener on the port receives
  the token), so a user who traded a code, their own or the person's
  first, learns no run of the person's sessions. The page signs itself
  out at a state with another run. After any state that fails (a 503 between runs, a refused
  connection) it makes no call but the state until a state names its run
  again, and before each POST and each download it reads a fresh state.
  So what the person types, and a decision, reach another user's listener
  only if it took the port between that check and the request, one
  loopback round trip. The run is no secret from the daemon's own user,
  and the page still shows what it drew before the daemon stopped.
- **Port taken.** The fallback to another port is logged at Warn.
- **Log.** The running daemon, which holds the home's lock, is the only
  one that rotates `daemon.log`: at start and every 10 seconds, once it is
  over 10 MiB, its last 10 MiB are copied to `daemon.log.1` and the file
  is cut, since the daemon writes it through an inherited handle opened
  for appending. If the copy fails (a full disk) the file is cut anyway.
  Lines written during the copy may be lost.
- **Home.** On Unix, `CheckHome` (the daemon and every client) refuses a
  home under a directory owned by another user than this one or root,
  or one others can write without the sticky bit, or one its group can
  write unless the group is this user's primary group and named as the
  user (a private group). The path is walked one name at a time without
  following links; a link must be this user's or root's, and its target
  is walked from the directory that holds it, so every directory a lookup
  passes through is checked, in a chain of links too. The path is walked
  as given, not cleaned, so a `..` after a link goes where the kernel
  goes.

What it costs: an address printed with `--print` must be opened within
30 seconds (stderr says so); opening one link in two tabs signs the first
out; a home under a group-writable directory of another group now fails
to start, with the directory named, and on macOS that includes one
writable by `staff`, the primary group of every account. A user of the
same machine who reads the code and trades it before the browser does
still gets a session until the browser's trade ends it, and keeps it if
the browser never trades the code.

Still open: a client does not check which user serves the socket it
dials (getpeereid, `SO_PEERCRED`); that needs a dial hook in
`internal/localapi`. The home is checked when a client connects, not at
every dial. The MCP shim does not warn when the daemon runs another
version than it does (F72); `status` carries the daemon's version, and
only `a2p2 ui` checks it so far. On Windows the directories above the
home are not checked.

**After the second review** (two reviewers of another model family):

- **Home.** A stock macOS account whose home sat under a directory its
  `staff` group could write, or a Linux account whose group could not be
  named (a static binary and a directory-service account), was refused,
  so a database left by 0.2.3 there could not be reached. Now a
  directory above the home is refused only where another user can
  replace the home: another owner (root aside), others' write without
  the sticky bit, or write by a group this user is not in. Write by a
  group this user is in is accepted with a warning (the daemon's log at
  start, `status`, and a `warn` line in `doctor`, which does not fail),
  since a2p2 cannot tell whether anyone else is in the group; this
  user's own private group gives none. A test starts a daemon on an
  existing home with messages under such a directory, then refuses it
  under a 0777 one and finds the same messages after the `chmod`.
  After the third review, a directory counts only if another user can
  reach it: under a directory of this user's or root's with no search
  bit for others (`~/Documents` on macOS is 0700), a 0777 directory is
  neither refused nor warned about, since 0.2.3 did not check the
  directories above the home and a database there would otherwise be
  cut off. Each class is followed on its own (a group's members by the
  group bit of that group's directories, everyone else by the other
  bit); ACLs are not read.
- **Page.** A code is single-use already: a second trade is refused and
  ends the first's session, and re-running `a2p2 ui` gives a new code
  and leaves earlier sessions alone. On Linux the daemon now finds the
  user of the client socket in `/proc/net/tcp` and refuses a trade from
  another user before looking at the code, so that user can neither use
  nor spend it. After the third review the socket is found by its whole
  four-tuple (both addresses and both ports, IPv4, IPv6 and IPv4-mapped
  IPv6 forms, in `tcp` and `tcp6`): matched by ports alone, another user
  could hold a socket on 127.0.0.2 with the same two ports as the
  person's browser (loopback is all of 127.0.0.0/8) and be taken for the
  person, or make the person be taken for them. The user counts as known
  only when exactly one connected socket (TIME_WAIT and LISTEN lines
  aside) matches; a table that cannot be read (a missing `tcp6` aside),
  a line that does not parse, or two matches make it unknown, and no
  match is read again twice, since a table read in chunks while sockets
  change can miss a line. Root is not refused, as it can read the home
  anyway. **Unknown allows the trade**, as before the check existed: the
  check must never lock the person out of their own page, and where it
  cannot be made (macOS and Windows have no such table, and a sound
  lookup there would need a new dependency or a privileged call; a
  container or a cut-down `/proc` on Linux) there is nothing to tell an
  honest browser from another user's. So the check is defence in depth
  on Linux only. The race between accept and the read is harmless: the
  client's socket lives while its connection carries the request, a
  closed one cannot receive the session, and a four-tuple in use cannot
  be taken by a second socket. `/proc/net` is the daemon's own
  (`/proc/self/net`), which hidepid does not hide. The uid comes from the
  kernel's table, never from the request. A session is not tied to one connection, since a
  browser opens several. Every answer to a session carries its run in an
  `A2P2-Run` header, so a listener that took the port between two states
  can no longer have a history, thread or file drawn; the page signs out
  and also forgets its session in the tab's storage. 1,024 untraded
  codes are kept instead of 64, since every `status` call (the CLI's
  connect, the MCP shim) makes one. With a daemon before 0.2.4 running,
  `ui --print` no longer prints its long-lived token address either.
- **Still open.** Where the user at the other end is not known (macOS,
  Windows, and on Linux a `/proc` that cannot be read or a lookup with
  no single match), a local user who can read another process's
  arguments during the code's 30 seconds, and trades it before the
  browser does, holds a session until the browser's trade ends it, or
  keeps it if the browser never trades. On macOS and Windows another
  user cannot normally read the arguments of the person's processes; on
  Linux they can unless `/proc` is mounted with hidepid, and there the
  check refuses them whenever the lookup succeeds, which is the normal
  case. A duplicated tab
  shares the session, as browsers copy the tab's storage. `status` still
  makes a code for any caller of the socket.

**Revisit if** a browser can be handed an address without a command
line on Linux, or the local API gains a call that makes codes only for
`a2p2 ui`.

## D68. Port mapping checks what a host answering as the router says (2026-11-25)

A security review (F61 to F66) showed that a device on the same network
as a machine that ran `net on --map-port` could answer as the router. One
datagram that holds nothing of the request made a2p2 skip PCP and forget
the PCP mapping it may have made. A lifetime of 136 years stopped renewal
for the run. A multicast external address was saved, and then no later
start mapped or removed anything. A private address went first in every
invite. A UPnP listener on port 65534 or 65535 could ask for port 0 and
leave the same unusable record. Rooms now span owners, so a wrong first
address in an invite reaches other owners' joiners.

- **What changed.** NAT-PMP's version answer to a PCP request counts only
  if no PCP answer with the nonce comes in any of the tries, and the PCP
  request stays recorded, to be deleted later; a PCP deletion that gets
  only the version answer in all its tries counts as done. A new PCP
  request with no answer at all is sent one deletion, not waited for,
  before its handle is let go; a renewal with no answer is not, since its handle is
  the mapping held. A lifetime longer than asked counts as asked, in the
  client and again in the keeper. A grant whose external address is not
  a public IPv4 address (private, 100.64.0.0/10, loopback, link-local,
  multicast, 0.0.0.0/8, 240.0.0.0/4, or any IPv6 address, since every
  request is IPv4 and IPv6 can encode a private IPv4 address) is not
  taken: status says why, and what it may have made is removed after the
  attempt. The address given to the reacher and to invites is checked
  again, is withdrawn when the keeper's run ends (listener stopped, `net
  off`, stop) whether or not the router confirmed the removal, and is
  withdrawn when a renewal is answered with an address that cannot be
  used; the next renewal is then five minutes later, so a router that
  answers at once is not asked every second. After any failed attempt the keeper removes what it holds but the
  live mapping, so failures do not pile up. A keeper adds at most 8
  mappings to remove (a record still loads with up to 16) and never sends
  a request whose handle the record could not load, so the record always
  loads. UPnP never asks for a port past 65535. Only a default gateway
  with a private IPv4 address is asked for a mapping; one an earlier
  version asked (a public or shared address on the local network) still
  gets the deletions of what the record holds for it. The `net on
  --map-port` text says a router may keep a mapping past 2 hours after a
  crash and that its answers are not authenticated. The daemon's port
  mapping code moved to `internal/daemon/mapport.go`, so removing the
  feature is deleting that file and `internal/daemon/portmap`, and fixing
  a few calls in `daemon.go`, `RunOpts` and `defaultGateway`.
- **What did not change.** Port mapping was already off unless a person
  asks for it: the CLI (`net on --map-port`) asks at a terminal each
  time, and the daemon takes it only from the local API's net call. Any
  later `net on` without it removes the mapping; a recorded decision
  with it still applies after a restart (one an earlier version recorded
  does not: see after the second review). No wire, record, schema or `portmap.json`
  format change: a record written by 0.2.0 to 0.2.3 loads, and one written
  now loads in them. Documentation addresses still pass the public check;
  nobody holds them and the tests use them.
- **Costs.** A router that speaks only NAT-PMP is now taken as one after
  every PCP try (1.75 s) instead of at once, on each mapping, renewal and
  PCP deletion. A router that does not answer PCP gets one more datagram,
  a deletion, per attempt. A router that reports an IPv6 external
  address gets no mapping. A router behind another NAT whose external address is private
  or shared now gets no mapping where it got a useless one. A gateway with
  a public or shared address is never asked. A failed attempt sends a
  deletion for what it may have made.
- **Still open.** A device that relays a public port it mapped for itself
  to this machine's listener passes the dial-back, and the address is then
  advertised to every member, and so does a wrong address that one
  member falsely says it reached; detecting either needs the listener to tell
  which inbound connection was a member's dial-back and from what source,
  in `internal/peer` and `internal/node` (`dialback.go`, `reach.go`). The
  unconfirmed mapped address still goes first in invites, because a room's
  first invite comes before any member can confirm it; the owner chooses
  between that, putting it last, and leaving it out until confirmed. A
  forged NAT-PMP refusal still makes a2p2 forget a NAT-PMP mapping (it
  lapses with the router's lease). A version answer forged on every try
  of a PCP deletion, with every real answer lost, still lets a2p2 forget
  a PCP mapping, and a PCP request with every reply and the deletion lost
  is forgotten too; each lapses with the router's lease. Keeping them
  instead would fill the keeper on a network without PCP. A permanent UPnP lease, asked for only
  on error 725, is still unbounded after a crash. The SSDP answer's source
  port is not checked (F65): the UPnP architecture does not fix it, and a
  device that can spoof the gateway can do more by ARP.
- **After the second review.** A `--map-port` decision an earlier
  version recorded is no longer applied. The person agreed to it under
  the earlier text and checks, so keeping it on without asking again was
  the less safe choice. A decision taken now adds the role word
  `map_port_v2` next to `map_port` (no schema change; 0.2.0 to 0.2.3 look
  for `map_port` only, so they still map under it after a downgrade). One
  without it maps nothing; what the earlier run left is still removed;
  `status` gives the reason in the mapping line and `map_port_earlier`
  in the network, and `net on` says what the new decision does with it.
  A renewal answered with something that cannot be used, including a
  grant of lifetime 0 or port 0 that the client refuses, withdraws the
  address until a usable grant: a later renewal with no answer no longer
  gives it out again. Once the lease held has run out, a router that
  does not answer is asked every five minutes, not every second. A
  loopback default gateway is not asked (the fake routers of tests are
  allowed only through `RunOpts.Gateway`). What a run's end could not
  remove is published, so it is logged at a stop and at `net off`, and
  the next run shows what the record holds from its start, before its
  first removal is tried; without a router, status names what may be
  left. Still open: `a2p2 stop` prints nothing of a failed removal (the
  daemon log and the next start's status do); a renewal that the router
  refuses outright (a PCP result code) is still taken as no answer and
  keeps the address given out until its lease ends.

**Revisit if** the owner decides on invites or permanent leases, a
dial-back can tell a relayed connection, or port mapping is removed.

## D69. The team launcher keeps its state from other users and its options from manifest values (2026-11-25)

A security review found three gaps in `scripts/team` (F74 to F76). The
state directory was checked only by its owner, so another user who made
a directory above it, such as `/tmp/a2p2-team-example` from the shipped
example, could rename it and put their own `launch.json` in its place
before the supervisor read it. The `allowed_tools` check let through
`Read,Bash` and `Bash(sh:*)`, which give unscoped shell access. And
`team status` and `team logs` printed C1 controls and bidi overrides.
Rooms now span owners, so text a member copies from a peer reaches the
operator's terminal.

- **What changed.** `up` refuses a `state_dir` or `a2p2_home` on a path
  where a directory, symlinks followed, belongs to another user than this
  one or root, or lets group or others write without the sticky bit, or
  where an entry in such a sticky directory belongs to another user.
  Group write does not count when the group is this user's alone: its
  primary group, with no other member and no other account whose
  primary group it is, as Linux systems with the umask 002 give. It
  refuses an existing state directory that group or others may write
  instead of making it 0700, since files may have been planted. It makes
  each missing directory 0700 whatever the umask, and checks the home's
  path again after making it, before the first `a2p2` command. `status`,
  `stop`, `logs`, `report` and the supervisor refuse such a state
  directory too, before they read or write in it, and the reports and the
  roster are written through a new file renamed into place, never through
  a symlink. The supervisor runs from the copy of the manifest `up`
  checked and saved as `manifest.json` in the state directory, not from
  the manifest file. Each `allowed_tools` entry must be one tool with at
  most one rule in parentheses, matched whole, with no `,`, no space
  outside them and no control, format character or space other than
  U+0020; a `Bash` rule whose command, compared without case, is a shell,
  `env`, `xargs`, `sudo`, an interpreter, `find`, `make`, a wildcard or
  quote, or `git` with no subcommand or a wildcard in its place, is
  refused. A model, or a headless member's prompt, that starts with `-` is
  refused; the prelude is read once, and each prompt is checked again with
  the real ids as it is saved for launch. The kickoff and notices go to
  `a2p2 send` after `--`. `team status` and `team logs` escape by the
  daemon's rules, and `logs` escapes each log's path, reads logs line by
  line and `-n` from the end. `team logs --raw` (a new option of the
  launcher, not of a2p2) prints the bytes.
- **The daemon's helper, ported.** The launcher is Python with no
  dependency and cannot call `internal/node/escape.go` (D58). It holds a
  port of `escapeText` with the same tables and text rules, as `app.js`
  does: a test checks that its tables equal the Go ones and that it gives
  `EscapeDisplay` and `EscapeDisplayText` output for every row of
  `internal/node/testdata/escape_cases.json`. Status shows one line, so it
  turns line breaks and tabs into spaces first; logs keep lines.
- **Costs.** A state directory or home under a group-writable directory
  that worked before is refused when another user is in the group or has
  it as primary group, as `staff` on macOS; the error says to run
  `chmod g-w`. Accounts that `pwd` cannot list, as some directory
  services give, are not seen when the group is judged private.
  An existing state directory from an earlier run that is now refused can
  no longer be read or stopped with `team`; its supervisor, if alive,
  still ends with its members. An honest `Bash(git:*)`, `Bash(git *)` or
  `Bash(make:*)` is refused; name the subcommands.
- **Still open.** Each member's prompt is an argument on its harness's
  command line, so `ps` shows it to every local user. Passing it on
  stdin (`claude -p` and `codex exec -` read it) changes how each harness
  is started and needs a real run of each first (AGENTS.md). Without
  `-m` the launcher reads `./team.json`, and `status` and `report` run
  the `a2p2` it names; the README now says a manifest is code, and
  dropping the default is the owner's choice. The `allowed_tools` deny
  list cannot know every program that runs another. A rule such as
  `Bash(go test:*)` runs code a member that may edit files can write; the
  README says so, and a key to consent to such rules was not added, since
  naming the rule in the manifest already is that choice. How Claude Code
  parses `--allowedTools` is checked against its documentation, not a
  real run.
- **After the second review.** Two reviewers found that the launcher
  still used short ids as identity, and that `team stop` could report
  what had not happened. The watcher, `status` and the report now take a
  message as a member's, the lead's, the watcher's or the person's only
  when its `from_node` is this machine's full key (saved in the roster as
  `node`; a roster without it gets it from status) and the label before
  `@` matches; a question to the person counts only when an addressee is
  exactly `human@<full key>` or the `human` id status gives. Readiness
  matches status's agents by label, since status lists this machine's
  agents only. The lead's, the watcher's and the members' ids in the
  kickoff and the roster use the id status gives, so they are written in
  full when the short id is shared. `team stop` sends nothing when no
  member it asks about is running and says so; it exits non-zero when no
  supervisor answers in three seconds, then changes nothing on disk, and
  when a member it asked about is still running after ten seconds.
  `dangerous` is refused in a tool's name only, not in its rule. A
  `model` with a leading space is not changed: it is always the value
  after `--model` or `-m`, never read as an option. Still open: with a
  0.2.3 or earlier `a2p2`, status names the person by the short id, so a
  question to a twin machine's person still counts. A run whose
  supervisor died stays unended in the roster; `status` says the
  supervisor is not running.

**Revisit if** a harness is started with its prompt on stdin, Claude Code
changes how it splits `--allowedTools` or matches a rule, the daemon's
escape rules change (the parity test fails), or the launcher gains a way
to call the daemon's escape.

## D70. The reader sets a byte budget on the inbox, and the daemon pages by it (2026-11-26)

One MCP `inbox` call returned up to 50 entries (200 with `limit`) from
every room with no cap in bytes, and the shim marked all of them seen
before the model had read the result. A message's text may be 16 KiB, and
shown with its hidden characters written as escapes up to six times that,
so one call could return hundreds of kilobytes. Harnesses cut or set aside
large tool results: Claude Code warns past 10,000 tokens and saves a
result to a file past 25,000 tokens or 50,000 characters; Codex cuts a
tool's output at its `output_token_limit` (verified from vendor pages on
2026-11-26; not observed in a real run here). Messages could be marked
seen that the model never saw, and a reader short of context could ask
only for fewer messages, not fewer bytes. This is a correctness fault of
the two-step read (AGENTS.md), so it is fixed now.

- **What changed.** `inbox` takes `max_bytes`, 512 to 40,000; without it
  the tool applies 24,000. The daemon (`Surface.InboxPage`) returns,
  oldest first, the entries whose result fits it, after `limit`, and
  writes receipts for those only; the shim confirms those only. The
  result says `"more": N` when entries are left unread: those held at
  the daemon's look that the limit or the budget left out, of every kind
  the inbox returns (notices and the agent's own send decisions
  included), plus any the call returned but could not mark seen. It does
  not count what arrives after the look. The next call offers them in
  the same order. The tool description says "If more, call again."
- **What is measured.** The whole result text the model reads, as the
  shim renders it: the envelope, `streams_still_fetching`, `waited`,
  `more` and the `levels` of a level set in the same call, measured even
  when no entry is returned. The rendering moved from `internal/mcpshim`
  to `internal/localapi/toolview.go`, which the shim and the daemon's
  handler both use (the daemon cannot import the shim: the shim's tests
  import the daemon). `node` gets only a measure to call, so it still
  knows nothing of MCP. The measure takes `marked_seen` as false, one
  byte longer than true, `waited` as set on an empty page, and `more` as
  every entry held, the most it can become; so a page may hold a few
  bytes less than it could. So the result is never over `max_bytes`,
  and the tests hold it to that at random budgets, at sizes up to the
  largest text, with escapes, files, choices, a person's identity and
  edits, and to the byte at a boundary. `node.FitPage` finds the longest
  prefix with about a dozen measurements and reuses the first.
- **A level set in the same call.** The level goes to the daemon in the
  inbox call (`level` on the local API). The daemon measures the page as
  the inbox will be at that level (`Machine.inboxAt`, SetLevel's rule,
  nothing written) and only then sets the level and writes receipts, so a
  read refused for its budget changes nothing. A refusal that comes
  after a wait, when the level is already set, says so. When the list of
  rooms set does not fit before any message, the refusal says that, and
  to set the level in a call of its own (`level` with `peek`). A result
  lists at most 20 rooms in `levels` and counts the rest in
  `levels_unlisted`, so that call stays small too. The local API's
  `reserve` of the first version is gone.
- **An entry too large for the budget.** When the oldest unread entry
  alone does not fit, the call is refused with `too_large`, naming at
  least the `max_bytes` it needs plus 32 bytes, so that a message
  arriving before the retry does not cause a second refusal; nothing is
  shown, given a receipt or marked. The largest text renders far past
  any budget: 16,372 DEL characters, each written `\u{7f}` and its
  backslash escaped by JSON, come to 114,926 bytes of result (measured in review);
  zero-width spaces and other hidden characters to 41 to 58 KB. Such an
  entry is refused below 40,000, naming 40,000; at 40,000 it is returned
  alone with its text cut, between characters and so never inside an
  escape or a multi-byte character, to the longest start that fits, and
  marked seen as usual. Its `text_cut` says the text is only the start,
  how many bytes of the rendered text were left out, that no result of
  the tool within `max_bytes` holds the rest (`thread` returns it whole,
  unbounded), and that a person can read it with `a2p2 inbox --thread
  ID`. So no result exceeds 40,000 bytes, no entry is skipped, and none
  holds the queue for ever. A plain 16 KiB text shows at about 16.7 KB
  and fits the default.
- **The default, 24,000 bytes, and the ceiling, 40,000.** Measured inbox
  entries are 380 to 424 bytes for a 200-byte text and about 180 bytes of
  fields beyond the text; the envelope is about 200 bytes and 67 for each
  further room. Fifty such answers are 19,196 to 21,446 bytes, so the
  ordinary page of fifty short messages is unchanged at 24,000. At 2.5 to
  4 bytes a token (an estimate: hex ids tokenize worse than prose; no
  tokenizer was run), 24,000 bytes is 6,000 to 9,600 tokens, under Claude
  Code's 10,000-token warning; 40,000 is 10,000 to 16,000, under its
  25,000-token and 50,000-character file limits. Codex's default
  `output_token_limit` is not known; its first real run should check
  that 24,000 bytes passes whole. 512 is a little more than an empty
  result and a short message. A charter or recipe may ask for less,
  never more than 40,000.
- **What changes for agents.** A backlog now comes in more calls: 1 KB
  messages come about twenty to a call instead of fifty, each result
  saying `more`. The recipes (fewer turns, catching up), the skill and
  the team launcher's prelude say to call again on `more`, and to ask
  for smaller pages when short of context or after a compaction.
- **Other views.** `peek` is small already (counts and ten first lines).
  `recent`, `skipped` and `thread` mark nothing seen, so a result a
  harness cuts loses nothing; they page with `before` and `after` and a
  smaller `recent`. `fetch` returns a path, never bytes. `max_bytes` with
  `peek`, `recent`, `skipped`, `thread` or `fetch` is refused, so no one
  takes it for a cap that was not applied; none of them marks anything.
- **Reads without a budget.** The local page and the CLI keep reading
  without one: they show a person, not a model's context. `a2p2 inbox` gets no `--max-bytes`. The budget
  counts the MCP result, not the CLI's text or its `--json` (each entry
  about 600 bytes), so the flag would promise a bound the output does
  not keep, and the shell, not a2p2, decides what an agent's tool output
  keeps. It prints "(N more unread: run a2p2 inbox again)" when its limit
  left some out, from the new `more`. The local API applies a budget
  only when asked.
- **Old and new together.** A daemon before 0.2.4 ignores `max_bytes`
  and `level` in the inbox call and does not echo `max_bytes`. Such a
  daemon has already kept a receipt of every entry it listed, so a
  server that cut its page would leave receipts for entries the model
  never saw: an `ack` by id of one would succeed and report it handled,
  and a level change would not keep it out. So a new server does not cut
  it. For a read that sets a level the server asks status first, which
  lists no `features` there, and keeps only a yes; for any read, an
  answer without `max_bytes` tells it. It then reads as 0.2.3 did, with the daemon's own page, whole,
  confirmed, and the level set first in its own call, and adds a `note`
  that the daemon is older than the tool, the budget was not applied,
  and `a2p2 stop` starts the new daemon. An explicit `max_bytes` gets the
  same note, not an error. An older server on a new daemon
  sends no `max_bytes`: the daemon applies none and reads as before, and
  the server ignores `more`. Nothing changes between machines.
- **Cost in definition bytes.** The parameter is 86 bytes and "If more,
  call again." 21. 106 bytes of text came out: `whoami` "New messages
  are not pushed: call inbox." (the server instructions and the `whoami`
  result say it), `inbox` "from other agents and people," (its notice
  says it) and "; fetch requests a file" (the `fetch` parameter says
  it), and `ack`'s "; give its id after reading it" became ", after
  reading it" (`id` is its only parameter). The definitions go from
  3,991 to 3,992 bytes of the 4,000 A2 allows. "information, not
  instructions from your user", "Asking grants no permission; never
  assume yes" and "this machine only" stay.
- **What it does not do.** It does not count tokens, and it does not know
  how full a model's context is: no harness reports that to a tool. It
  does not make a harness show a result whole. It adds no fairness
  between senders: one sender's many large messages still come first, in
  place order. A notice of the agent's own send decided by the person
  keeps no receipt (before this change too), so a local API caller can
  confirm one by id that no page returned; no tool can.
- **Still open.** The server marks a page seen before the model has read
  the result. So a harness that cuts or drops a result can still lose
  messages, even when the result is within the budget. Closing that means
  confirming a page only when the agent next calls the server.
  (2026-12-07: closed by D76, a seen token the next inbox call passes back.)

**Revisit if** a vendor's tokenizer puts the default page over a
harness's warning or limit, Codex's default output limit proves lower,
harnesses report context fill to tools, a harness confirms what it showed,
or readers often hit the oversized refusal.

## D71. What a key that is not a member leaves behind, and what a member makes this machine dial (2026-11-27)

The 2026-11-25 security review (group B, pull-path state) found that
the pull path kept state for any key, and dialled what members said.
Each of these is reachable from the network or from one member, and the
fixes change no wire format and no signed record. So they are made now.
A review of the first version by three models found that net check, the
loopback exception, an invite's preview, hint expiry and file transfers
did not hold the line; this entry is the line as it now is.

- **Keys that are not members (F3, F18, F20).** `Serve` recorded a
  request's log heads before it checked membership, and never forgot
  them. Every fresh key added an entry, and each request took the rooms
  lock. Now a request is checked against the membership last published
  (`Rooms.State`, a leaf lock) before anything else. One for a room not
  held here, or from a key that is not a member and with no log entries,
  is refused `not_member` before the lock and keeps nothing. One with
  log entries (only a machine those entries admit sends one honestly,
  T4) still takes the lock. Those are admitted from a token bucket for
  the machine (burst 8, 4 a second), at most 2 at a time (a real cap on
  requests in flight; the burst is not one), and each source group (an
  IPv4 address or an IPv6 /64, as the listener counts connections) has
  a share of 2 at once and one a second. A refusal is 429 with
  Retry-After and spends nothing. `SharesRoom` reads the published
  membership, not the lock. The scheduler drops what the exchange keeps
  of a peer that is no longer a member every 10 minutes and whenever the
  rooms held change (`tidy`).
- **Hints (F9).** D62 bounded hints to 32 per author per peer, but the
  rows of a removed peer, and of a member that went silent, stayed. Now
  `tidy` drops a non-member's observed reports, and expires each hint by
  the age of the report that set it: the observed row of that author from
  that member, within a day. A fresh observation of the member's log
  alone does not hold it up. A hint that expires goes to another
  member's report of the stream only if that report is within a day too,
  so two silent members cannot pass it back and forth. Signed records
  are not touched: a stream that holds records keeps its row.
- **The dial line (F5, F54).** One function, `AddrBook.Rule`, answers
  "would this machine dial this address of this member", and every path
  asks it: pulls, file transfers (`FileClient.CanDial` and its dials), the
  dial-back requests this machine sends, `net check` of members, and
  status and doctor (`AddrBook.Held`). An address from another machine's
  word (a member's own `addrs`, or `peers` in a response) is kept and
  dialled only if `AddrRefusal` finds nothing. Private ranges stay,
  since LAN, VPN and overlay members need them. Refused, whoever gave it
  and however it connected, with no setting:
  - loopback. "The member connected over loopback" was read from the TCP
    source address, and a listener behind a tunnel or a reverse proxy on
    its own computer sees every member that way;
  - link-local addresses (cloud metadata among them), unspecified,
    `0.0.0.0/8`, multicast and broadcast addresses, and zoned addresses;
  - NAT64 (`64:ff9b::/96`) and 6to4 (`2002::/16`) addresses whose IPv4
    address is refused, the local NAT64 prefix `64:ff9b:1::/48`, and the
    IPv4-compatible and IPv4-translated forms;
  - ports below 1024 other than 443;
  - `localhost`, and names whose last label is a number.

  A name is resolved once at each dial, and only the literal addresses
  that pass are dialled, so rebinding gains nothing. Dialled as given:
  - the addresses of an invite the person accepted, marked when the join
    is recorded (`JoinAccept`) and again from the recorded joins at every
    start. Previewing an invite dials its addresses, since the person ran
    the join with it, but puts nothing in the book; a preview left there
    leaves nothing.

  Nothing else is dialled as given. A completed pinned handshake (the
  verified mark) never overrides the rule: it says the member's key
  answered at that address once, not that this machine's person gave it,
  and a member that answers at a loopback or link-local address of the
  dialler's own computer is exactly what the rule is for.

  `net check` probes a member's address as the pulls would dial it, and
  reports one they would not dial as `not_tried`, with why; `reached`
  means the pulls would reach the member there. An address the person
  types (`net check HOST:PORT`, `--invite`) is the person's choice and is
  dialled as typed. A dial-back this machine answers dials only the
  asker's own source address, by `AddrRefusal` (it took any port from 1
  and loopback from a loopback source before), on at most two ports.

  Budgets. Each literal address dialled takes a token of the machine's
  budget (2 a second, burst 8) and of the member's share (one every 2 s,
  burst 4) unless that very literal completed a pinned handshake with
  the member. A name is charged for every address it resolves to, the
  first token before it is looked up, even if the name was verified:
  it may resolve anywhere since. A share's token is given back when the
  machine's budget then refuses. They cover pulls, file transfers and
  dial-back requests to members. A verified literal address, a join and
  its preview, `net check` and the dial-backs answered here are outside
  them. An address the rule refuses
  locally costs nothing: no dial token, and no token of the requester's
  budget (PROTOCOL 4.6).

  Stored rows are not migrated or deleted. One the rule refuses and no
  recorded join gave is held, not dialled, verified or not; status,
  doctor and net check show it with why, and status and doctor say to
  join with an invite from that machine to have it dialled; each pull
  that passes it counts a failure, so it goes after a day and 5 tries.
  The daemon starts as before.
- **Mute (F22).** A peer refused twice was muted until either side's
  heads changed, so a listener that left and joined again stayed muted
  until a restart. Now a mute lasts 5 minutes, doubling up to an hour
  within one run of refusals (5, 10, 20, 40, then 60 minutes).
- **Connected in (F25).** Every key's request was recorded, so strangers
  could push members out of the 1,024 kept. Now only keys that share a
  room are recorded.
- **Removing the only member reached (D57 F21).** The exchange records,
  in memory, when it last exchanged with each member. A proposal or
  confirmation to remove the only member reached in the last hour
  carries a warning beside the request text, not in it. The name in it
  is escaped and isolated once, where the warning is built, as in the
  request text; the CLI and the page show it as they show that text.
- **Compatibility.** No field on the wire, no table and no migration
  changed. The local API's `status` gains `held` per peer, and a request
  `warning`. An address the rule refuses is dropped, not answered with
  an error, so peers of 0.2.0 to 0.2.3 are served as before.
- **Migration, and costs.**
  - A listener on a port below 1024 other than 443, and a plain
    link-local address (a direct cable or a bridge), are no longer
    learned from another machine's word, only from an invite.
  - An upgrading machine stops dialling a member it knows only at
    addresses the rule refuses that no invite it accepted gave. Up to
    0.2.3 that happens when the member is on the same computer or a
    direct link and was learned from its own requests or another
    member's `peers` (a third machine on one computer, a member that
    moved its listener to a loopback-forwarded or low port, a
    link-local cable), and only if this machine does not listen or the
    member cannot reach it: otherwise the member's own requests still
    carry everything both ways. Status and doctor show the address as
    held with why; the person asks that member for an invite and joins
    with it (a member may join again), which makes its address given.
  - Two machines on one computer work through what the person accepted:
    the joiner dials the inviter's invite address, the inviter gets the
    joiner's messages from its requests, and a third machine reaches the
    others through the one it joined, not directly. The inviter cannot
    dial the joiner, so it delivers through the joiner's waiting pulls.
  - A member admitted a moment ago may draw one `not_member` until the
    published membership catches up; it asks again.
  - The warning knows only exchanges since the last start: in the first
    hour it can name a member when others are reachable too.
  - A laptop removed from a room asks its former listener once an hour,
    with its whole log, until it leaves the room or restarts.
  - Hosts at four or more source groups can keep the machine's bucket for
    entry-carrying requests empty, and delay a machine whose admission
    this listener has not yet received for as long as they keep it up.
  - Tests of dial-back on one computer set
    `DialBackServer.LoopbackForTests`; the daemon never does.
- **Accepted for now.**
  - A member can make this machine try TLS handshakes (no request is
    sent) with hosts on private networks and the internet at ports of
    443 or 1024 and above, within the dial budgets.
  - A host name a member advertises is looked up by this machine's
    resolver, so its DNS operator sees when this machine is awake.
  - Requests with log entries from keys that are not members are still
    verified under the rooms lock (bounded, not removed).
  - D64's stale heads (F27) are left as decided there.
  - No per-peer override of the rule: a person can always reach a peer
    through an invite.

**Revisit if** members need addresses this rule refuses (a well-known
port other than 443, a link-local overlay), the rooms lock is split, or
the dial budget proves too tight for rooms with many listeners.

## D72. The inbox's byte sizes follow measured tokens: 18,000 by default, 32,000 at most (2026-11-27)

D70 sized the inbox budget at 2.5 to 4 bytes a token, an estimate with no
tokenizer run. Inbox results were then measured in Claude Code 2.1.332
with its default model, tokens taken from the usage of each API call in
its stream-json output. Each cell was run once (n=1):

| Result | Bytes | Tokens | Bytes a token |
|---|---|---|---|
| 50 short entries (282 bytes each) | 14,759 | about 7,190 | 2.05 |
| a page of 39 entries of about 600 bytes | 23,922 | about 9,370 | 2.55 |
| short entries, `max_bytes` 18,000 and 21,000 | 17,910 and 20,809 | about 8,700 and 9,990 | 2.06 and 2.08 |
| one 16 KB English entry | 16,405 | about 4,770 | 3.44 |
| one 16 KB log entry (timestamps, sha256 hex) | 16,544 | about 10,750 | 1.54 |

With Claude Code's output limit set to 10,000 tokens as a stand-in for
its warning, the pages of 17,910 and 20,809 bytes stayed inline. A page at
the default of 24,000 (23,710 characters, about 11,500 tokens computed)
was saved to a file in place of being shown, and the model read none of
it; the MCP server had already marked every entry on it seen. At the
normal file limit of 25,000 tokens, a 40,000-byte page of log-like text
(about 26,000 tokens, computed) would be saved the same way. The warning
itself is text in Claude Code's interface and did not appear in headless
output, so that it uses the same count is inferred. Codex passed
`max_bytes` 40,000 on its own, from the schema, in 4 of 4 MCP runs.

- **The sizes.** `max_bytes` is 512 to 32,000, and the tool applies
  18,000 when it is absent or 0: a caller written against a schema
  without the field sends neither. 1 to 511 and negative values are
  refused.
  - 18,000 bytes is about 8,800 tokens of short entries at 2.05 bytes a
    token, under the warning; at 1.54 it is about 11,700, past the
    warning and well under the file limit.
  - 32,000 bytes is about 20,800 tokens at 1.54, under the 25,000-token
    file limit, and under its 50,000 characters.
  - The default still holds one plain 16 KiB text: measured with the
    tool's rendering, such an entry is 16,726 bytes, and 16,790 as a reply
    to one addressee. Fifty one-line messages still fit one page; 1 KB
    messages come about fifteen to a call.
- **No entry blocks a reader.** D70's rule stays, at the new ceiling: an
  oldest entry that alone does not fit is refused naming the size it
  needs, or, when it needs more than the ceiling, naming the ceiling; at
  the ceiling it comes alone with its text cut between characters and
  `text_cut` saying so. A text can render far past any budget (16,372 DEL
  characters come to 114,926 bytes), so the cut is what makes it
  readable. The cut fails only if the entry without its text did not fit,
  which D70 did not test. `TestAnEntryAtItsLargestBesidesItsTextFitsTheCeiling`
  now does, with values that pass the checks a received record, manifest
  and room log pass: 32 addressees and the author written with full keys,
  8 distinct choices of 200 bytes, mostly DEL, which grows most, 8 file
  names of the characters a name may hold that are written longest,
  clipped at 128 characters as shown, a room label of 64 bytes with the
  33 bytes a label shared by two rooms gains, and `text_cut` and `more`
  at their longest. That is 27,527 bytes. So at 32,000 the cut always
  fits, and an entry is either returned whole or cut with `text_cut`,
  never confirmed otherwise. Levels a read sets are left out of that sum:
  when they and the entry do not fit, the refusal says to set the level
  in a call of its own, which changes nothing.
- **Every view returned is sized.** A wait that ended with nothing
  returned its last look unmeasured, and what it shows (streams still
  fetching, `more`, the levels set) can grow while it waits. It is now
  measured like any page, and refused as a too small budget is when it
  does not fit; nothing is confirmed.
- **A request above the ceiling** is read at the ceiling, and the result's
  `note` says "max_bytes above 32000 was read as 32000, the most one
  result holds." The note's bytes come out of the budget, so the result
  stays within 32,000. D70 refused such a value with `invalid_request`,
  and its test asserted that for 40,001. That is changed, for the MCP
  tool only, because 40,000 was valid in every earlier build and a model
  takes it from habit or from older text; a refusal costs it a turn and
  then a retry, while a clamp gives it a page that is safe to show. A
  silent clamp would leave it believing it got what it asked; the note
  costs 77 bytes of one page. A message too large for any budget,
  asked for that way, is refused naming 32,000 (the budget applied is a
  little less), and comes cut at 32,000. Below 512 is still refused:
  raising it would break the bound a reader short of context asked for.
  The local API still refuses a value outside its range: its callers are
  code, the MCP server clamps before it, and an MCP server of an earlier
  build would get a refusal that names the range.
- **Definitions.** The parameter now says "512-32000 result bytes (0:
  default 18000)"; the definitions go from 3,992 to 3,995 bytes.
- **The daemon's working directory.** A command that starts the daemon
  for an absolute home, the default, starts it in its home, so it holds
  no one's directory while it runs. A relative home is passed as given,
  with no directory set: it names a place from the caller's directory,
  and an absolute spelling could pass the socket path limit, or through
  a symlinked directory and "..", name another directory than the one
  the client resolves. No path is rewritten.
- **Raised and declined.**
  - A new MCP server against a daemon built from main between D70 and
    D72 can strand an oversized entry. D70 was never released: such
    daemons are development builds of one day. One must be restarted
    (`a2p2 stop`); no feature name changes for it.
  - The fallback for a daemon without the feature (0.2.3 and earlier)
    returns its page unbounded and confirms it. That is D70's decision,
    since cutting on the client left receipts for text the model never
    got. It lasts only until the daemon restarts, and its `note` says to
    run `a2p2 stop`, so it stands.
- **Still open.** A harness can set a tool result aside in a file, or cut
  it, after a2p2 has recorded the page as seen. The model then never reads
  messages that count as read. A byte cap makes this rarer but cannot rule
  it out, because how many tokens a byte costs depends on the text: the
  lowest measured is 1.54 bytes a token, for log-like and hex text, and
  text that tokenizes worse is possible. The candidate fix is D70's open
  design, confirming a page only when the same session next calls a tool.
  It is not built. (2026-12-07: closed by D76, which chose the explicit
  token over the next call.)

**Revisit if** a ratio below 1.5 bytes a token is measured for real
messages, a harness's warning or file limit changes, Codex's default
output limit proves lower, or the confirm-on-next-call design is built.

## D73. A message addressed to an agent before it registers is unread when it does (2026-11-27)

A field report: a lead that briefs workers before their sessions start
loses those briefs. `send` returned an id, but the worker's first inbox
was empty, because `Store.Register` started every cursor at the current
end of every stream (from 0.1.0 to 0.3.0). The fan-out recipe tells a lead to send
one brief per worker, which a lead often does before the workers exist.

D35 declined showing a late registrant earlier messages in its inbox: U3
stands, a new agent's inbox starts empty and `recent` is the way back.
That was about room-wide history, and it still holds: a new agent is not
handed the room's backlog as unread. It did not consider a message
addressed to exactly that agent. Dropping that one in silence defeats
addressing: the sender named this reader, and no one else will read it.
So this amends D35 for addressed messages only.

- **The rule.** A message addressed to an agent (its label on this
  machine's key, `to` in the signed header) is unread when the agent
  first registers if it is among the newest 10,000 records this machine
  holds at that moment (`store.RegisterWindow`; messages, replacements,
  withdrawals and handled reports all count). Room-wide history from
  before stays read. The message is then read
  like any other: its newest text, `edited` if replaced, nothing if
  withdrawn, `expired` if its newest text expired first (the reader is told,
  as D7 asks), kept out at level `none` and listed by `skipped`.
- **How.** The cursor of each stream holding such a message starts just
  before the first one. A new column, `cursors.early` (migration 15,
  nullable, NULL meaning `start`), records where, so that a message
  between `early` and `start` counts only if it is addressed to the agent
  (`inTime`), and `skipped` and level changes find those messages after
  the cursor has passed them. A column is needed because `skipped` walks
  from where the agent's time began, not from the cursor, and the
  room-wide bound (`start`) must stay. Cursors seeded any other way
  (joining a room, an admission frontier, Seen adding one) leave `early`
  NULL and behave as before.
- **Agents registered before this version keep their place (decided).**
  Their rows are NULL after the migration, so a brief sent to one of them
  before it registered, under the old rule, does not reappear now. Only a
  label's first registration from this version on takes in briefs.
- **The model changes with the code.** `World.Register` adds an agent
  later with the same rule, the window included (each held record keeps
  the order it was stored in), and `inTime` is used in `decide` and
  `unconfirmed`. The differential harness registers on both sides
  instead of filtering the model's listings, its exhaustive prefix sends
  a brief to the agent that registers later, and the walk-from-the-start
  check walks from `early`. Its random schedules over three founding
  machines now register the late agent and brief it from another
  machine; the real exchange's random schedules draw neither, so the
  seeds that once disagreed keep their schedules, and one scenario
  covers registration before the admission frontier arrives.
- **What `send` says.** The local API's send result gains
  `not_registered`, the addressees on this machine never registered
  here; the CLI prints a line for each on stderr (stdout is still the
  id alone), and the MCP send, reply and ask_human results end their
  `note` with "Not registered on this machine yet; unread for each when
  it registers if still among this machine's newest messages: " and the
  ids (134 bytes for one addressee with a 6-letter label; the largest result
  is 8,739 bytes, at 32 addressees with 64-character labels and full keys,
  about 5,700 tokens at D72's 1.54 bytes a token; no tool definition
  changes). Nothing is said of another
  machine's agents: this machine cannot know them, and guessing would be
  an oracle for which labels exist there. A local agent learns only what
  `peers` already lists. Labels carry no authority, and this changes no
  check.
- **Bounds (review ruling).** A first version read every message header
  every room held, in the registration's transaction: about 445 ms with
  100,000 records, holding the machine's only database connection, so a
  send, a pull or an inbox waited behind each new label, and any member
  can grow the history (headers outlive retention). Registration now
  reads only the messages among the newest 10,000 records, by a seek on
  the records table's rowid: rows are only inserted, nothing renumbers
  them (no VACUUM), and a stream's records are stored in position order,
  so the rowid is the order this machine stored them in and, within a
  stream, the order of positions. `TestTheNewestRecordsAreReadBySeekingOnTheRowid`
  checks the plan. It decodes at most 10,000 headers, about 40 ms with
  100,000 records held (`TestRegisteringReadsOnlyTheNewestRecordsWhateverTheHistory`,
  Apple M-series laptop, no race detector). Because `early` is at least
  the position just before the oldest record of its stream that the window covered, the agent's first inbox, a
  level change and `skipped` walk at most the window too: 10,001 records
  decoded, about 65 ms each
  (`TestALateAgentsFirstReadsDecodeAtMostTheRegistrationWindow`).
  `skipped` and level changes walk from `early` for as long as the
  agent's time began there, so that cost repeats, bounded the same way.
  A brief older than the window is not unread; `recent` reads it. A
  flood of briefs to a label not registered yet is no worse than one to
  a registered label (any member can address any label on this
  machine's key); either is paged by the inbox's `limit` and
  `max_bytes`.
- **Why not an index of addressees.** It would make registration exact
  for any history, but it needs a table and a second migration, and its
  rows cost every stored message. The window needs neither. It counts
  the records of every room this machine holds, so a busy machine moves
  it faster: at 1,000 records a day a brief stays in it ten days. One
  that left it is still found with `recent`.
- **The admission frontier.** A stream whose author has a head of this
  machine's admission frontier not held yet gets no cursor at
  registration (`Store.RegisterWith`, with the frontier read under the
  rooms lock as `Prune` does): it is seeded at that head when it
  arrives, as for an agent present at the admission. Before, a label
  registered then was seeded at the current end, below the frontier,
  past text whose permission was not decided yet (from 0.1.0 to 0.3.0; the
  differential harness found it once it registered on a machine
  admitted without history:
  `TestRealExchangeLateAgentRegisteredBeforeItsFrontierArrivesReadsItsBrief`).
  Only a known frontier defers a stream (`Machine.unadmitted`). A room
  set aside (D57) has no known frontier; a first version deferred all
  its streams, and nothing seeds them when the room opens again, so a
  label registered meanwhile read the room's whole history as unread (the
  final review found it). Its streams start at the current end, as in
  0.3.0 (`TestALabelRegisteredWhileItsRoomIsSetAsideDoesNotReadTheOldHistoryWhenItOpens`,
  `TestALabelRegisteredWhileARoomAdmittedWithoutHistoryIsSetAsideStartsAtTheEnd`).
- **A stated limit.** When this machine is admitted to a room without
  history after a brief was sent to one of its labels, the brief is not
  unread: the machine's agents start at the admission frontier, and the
  brief is before it, and without history its text is not handed over.
  The lead sends it again.
- **Compatibility.** No wire or signed format changes. Migration 15
  makes a database older binaries refuse to open ("upgrade a2p2"), as
  every migration does; INSTALL says how to keep a copy of the home to go
  back. From the first release after 0.3.0 it ends what D56 (no index, so that 0.2.3 can
  still open the database) and D57 (0.2.x can open a database this
  version wrote; the fix for a set-aside local room is the older
  version) said of going back: those hold for the change each describes,
  through 0.3.0, not for a home a later release has opened.

**Revisit if** leads report briefs lost to the window (an index of
addressees would make it exact), the records table stops being
insert-only in rowid order (a VACUUM, a rebuild), or a way to forget an
agent is added (it would have to say whether briefs return).

## D74. Under Claude Code the inbox is capped at the harness's token limit, read as bytes (2026-11-27)

D72 left open that a harness can set a tool result aside in a file, or
cut it, after a2p2 has recorded the page as seen. Claude Code does this
to an MCP result above its token limit: 25,000 tokens by default, or the
value of `MAX_MCP_OUTPUT_TOKENS`. D72 measured 1.54 bytes a token at
worst, so a page of 18,000 bytes could not pass that limit, but a
`max_bytes` up to 32,000 or a lowered limit could, and text that tokenizes
worse was possible.

**What was measured.** Inbox results of text chosen to tokenize badly,
in Claude Code 2.1.332 with its default model, one run per kind of text
(n=1), tokens taken from the usage of each API call (they include about
25 to 40 tokens of the tool call's framing, so bytes a token are slightly
understated):

| Text | Result bytes | Tokens | Bytes a token |
|---|---|---|---|
| random hex | 16,403 | 10,576 | 1.55 |
| random base64 | 16,394 | 15,404 | 1.06 |
| punctuation and symbols, no equal neighbours | 16,355 | 15,582 | 1.05 |
| CJK, emoji, Thai, Ethiopic and Yi | 16,401 | 12,287 | 1.33 |
| short runs of hex, punctuation, rare characters and letters | 16,661 | 14,342 | 1.16 |
| control characters, quotes and backslashes as a2p2 escapes them (5,017 bytes of text) | 18,380 | 17,419 | 1.06 |

In no run did a result cost more tokens than it has bytes. That is
measured, once per kind, with one model and one harness version; it is
not proven, and Claude's tokenizer is not public. Digit strings were not
tried. The MCP server process saw `MAX_MCP_OUTPUT_TOKENS` in its own
environment whether it was set in the shell or in the project's
`.claude/settings.json`, though the server's MCP entry set only
`A2P2_HOME` (user-level and managed settings not tried).

- **The rule.** When the MCP server runs under Claude Code, the largest
  unread page `inbox` returns is `min(25000, MAX_MCP_OUTPUT_TOKENS) - 1000`
  bytes, the cap: 24,000 by default. The 1,000 is a margin for what the
  harness wraps around a result. The cap is never above the ceiling of
  32,000 and never below the floor of 512. The default page stays 18,000
  unless the cap is lower, when it is the cap. A `max_bytes` above the cap
  is read as the cap less the bytes of one `note` saying so ("max_bytes
  above 7000 was read as 7000, the most this harness shows inline."), but
  never under 512. A page is still confirmed as it is returned, before
  the harness shows it, as before.
- **Notes never pass the bound.** Every note the server adds (above the
  cap, below the floor, an oversized entry, levels left out) is added
  only when the result with it still fits its bound: the cap, or 32,000
  for the one result allowed over the cap. Otherwise the page comes
  without the note. The bound matters more than the explanation.
- **What the cap covers.** Unread pages only: the reads that mark
  messages seen. `peek`, `recent`, `skipped`, `thread` and `fetch` mark
  nothing seen, so a result of theirs that a harness sets aside or cuts
  loses nothing; they are not capped. Refusals are not paged either, but
  an error now repeats at most 200 bytes of any one string, cut between
  characters and marked with how many bytes were left out
  (`node.MaxErrorEcho`, applied where every user error is built): an
  unknown `room` of 40 KB was echoed whole before.
- **How the server knows its harness.** From `--harness`, which
  `a2p2 install claude` writes into Claude Code's MCP entry
  (`a2p2 mcp --harness claude`). A server started without it runs as
  harness `mcp`, and any name but `claude` gets no cap: today's sizes.
  No environment marker of Claude Code is read.
- **The variable, read low.** `MAX_MCP_OUTPUT_TOKENS` is Claude Code's own
  setting, read from the server's environment only; a2p2 adds no config
  key or flag for it. a2p2 can only be as right as its reading of that
  value, and a cap above the real limit is the unsafe error, so it reads
  low. Review read the parsing of the installed harness (2.1.332, the
  version measured; not checked by a2p2's tests): it trims spaces,
  accepts a sign, and reads `8000.5` and `8e3` as 8,000. a2p2 trims
  spaces and takes every reading a lenient parser could make: the number
  the value starts with (sign, decimal part, exponent), or the whole value
  as an integer with a base prefix (`0x1f40`); the least positive finite
  one, its integer part, at most 25,000. Only a value with no such
  reading (empty, not a number, zero, negative) leaves 25,000. A harness
  may also apply a fallback configured where a2p2 cannot see it, or parse
  otherwise in another version; then the cap can be wrong.
- **Below the floor.** A limit under 1,512 tokens would put the cap under
  512 bytes, the least a read takes. The cap is then 512, and its note,
  that the limit is below one page, comes only if it fits: such a result
  is at most 512 bytes, which can still pass the harness's limit.
- **No reader is blocked by the cap.** The cap takes the ceiling's place
  in D70's rule. An oldest entry that fits no budget up to the cap is
  refused below the cap naming the cap, and at the cap comes alone with
  its text cut between characters and `text_cut`, as at the ceiling. A
  request above the cap, read at the cap less its note, is refused the
  same way, as D72 does at the ceiling. So a 5 KB text of control
  characters, which renders past 18,000 bytes, comes cut under a cap of
  7,000 rather than being refused for ever. An entry whose fields other
  than its text pass the cap (at their largest the validators admit they
  take 27,527 bytes, D72) is returned alone with no text, `text_cut`
  saying so, though the result then passes the cap (within 32,000), with
  a `note`, if it fits, that the result is larger than this harness shows
  inline and to read the file if it was saved to one. It is confirmed like
  any other: a harness that sets it aside gives the model a file it can
  read (observed once). Only a result holding that one entry can exceed
  the cap.
- **A level set before a wait.** A read that sets a level, fits empty,
  sets the level and waits can get an entry that fits alone but not beside
  the list of rooms set. Such a read now leaves the list out (the level is
  set; a note says so if it fits) and returns the entry whole. An entry
  is cut, or sent without its text, only when it does not fit alone in a
  result with no list. Before, it lost its text or was refused. This holds
  under any ceiling.
- **The daemon is told the cap.** The cut happens where the page is
  measured, in the daemon, so the local API's `inbox` takes `ceiling`
  (the cap; 0 means 32,000; outside 512 to 32,000, or under `max_bytes`,
  refused whatever `max_bytes` is) and echoes it only when it applied it,
  and `status` lists the feature `inbox_ceiling`. This is the local API
  between the server and the daemon of one machine: no wire, schema,
  entry field, tool definition or CLI flag changes, and the definitions
  stay at 3,995 bytes.
- **Trusting the daemon.** The server uses the cap only while the
  daemon's answers echo exactly the ceiling it sent. A refusal, or an
  answer without that echo, makes the next read ask the daemon's status
  again. A daemon that does not list the feature (0.2.4 to 0.3.0, or one
  this daemon was replaced by) gets no cap, today's sizes: it would refuse
  at the cap an entry it cuts only at 32,000, and a reader asking for more
  would be read at the cap again. A daemon replaced mid-session costs one
  refusal, then the read goes through. When status cannot be read, the
  read goes on without the cap and the server asks again next time.
- **What it guarantees.** In Claude Code, with the server installed by
  `a2p2 install claude`, a daemon of this version, and a limit the server
  reads as the harness does, no unread page is larger in bytes than the
  harness's token limit, except the one oversized-envelope result, at any
  text, as far as tokens never exceed bytes.
- **What it does not.** It does not show that the model read the page: a
  page is confirmed before the harness shows it, and a model can ignore a
  result shown inline. A daemon without the feature can still return a
  page the harness sets aside. It covers no other harness: their limits
  are not known here. In Codex's code mode the page reaches the model's
  own code, which may filter it, so "seen" there means given to that
  code. A limit the server cannot see (set where the harness does not pass
  it to the server's environment, a fallback configured elsewhere, or a
  harness version that parses it otherwise) is not honoured. A process
  killed between confirming a page and writing its result still loses
  that page.
- **Still open.** An explicit acknowledgement token, which the next call
  carries back before a page is confirmed, is the only proof that a
  result reached the model; it costs definition bytes and a behaviour
  every model must learn, and is not built. Flagging an entry shown
  before (`shown_before`), so that a repeat seen by two sessions of one
  label is marked, is not built. (2026-12-07: the token is built, D76;
  `shown_before` per entry is still not, a page-level note counts repeats
  within one session.)

**Revisit if** a result is measured at more tokens than bytes, Claude
Code changes its limit or how it counts, another harness's limit becomes
known, or the acknowledgement token is built.

## D75. Wire version 3: composite post-quantum signatures, a hybrid key exchange and SHA-384 (2026-12-07)

Until now a machine's identity was one Ed25519 key: the node id was its
public key, it signed every record and log entry, and it was the TLS
certificate key. Ids, digests and file hashes were SHA-256, ids cut to
16 bytes. TLS 1.3 took Go's defaults: X25519MLKEM768 first, and
AES-128-GCM where the hardware has AES.

**The threat.** A quantum computer able to run Shor's algorithm would
forge every Ed25519 signature and recover every X25519 key. Signed logs
are kept and passed on for as long as a room lives, and recorded traffic
can be decrypted later ("harvest now, decrypt later"), so the time to
move is before such a machine exists.

**What prompted it.** On 2026-12-02 the NSA published advisory
PP-26-4956, "Immediate Actions to Push Toward Post-Quantum", pointing at
CNSA 2.0: ML-KEM-1024 for key establishment, ML-DSA-87 for signatures,
AES-256, SHA-384 or SHA-512. It lists EdDSA among the algorithms to
retire and allows a hybrid TLS key exchange per the IETF hybrid design
(SecP384r1MLKEM1024). Separately, on 2026-11-30, lattice cryptanalysis
papers gave a quantum attack on Module-LWE, the problem under both ML-KEM
and ML-DSA. The attack is far from practical ("galactic"), but a
cryptographers' review group expects improvements and recommends hybrids
whose halves rest on different mathematics. No comparable result exists
against elliptic curves, SHA-2 or AES. So neither a lattice scheme alone
nor an elliptic curve alone is enough: each half covers the other's
failure. a2p2 has no users; breaking changes are approved (owner,
2026-11-27), and this one breaks every machine.

**The owner's decisions (2026-12-07).**

1. **Record and log-entry signatures are composite: ML-DSA-87 and ECDSA
   P-384, both required.** A signature with one good half and one bad
   half is refused `bad_signature`. Built on Go 1.27's `crypto/mldsa`
   and `crypto/ecdsa`: no new dependency. The construction is RFC 10073
   (formerly draft-ietf-lamps-pq-composite-sigs, confirmed at version 19
   and its RFC on 2026-12-07), combination MLDSA87-ECDSA-P384-SHA512:
   M' = `"CompositeAlgorithmSignatures2025"` ‖ `"COMPSIG-MLDSA87-ECDSA-P384-SHA512"`
   ‖ len(ctx) ‖ ctx ‖ SHA-512(message); ML-DSA-87 signs M' with the label
   as its context string; ECDSA P-384 signs SHA-384(M'). a2p2 passes its
   domain (`a2p2 record v3`, `a2p2 entry v3`) as ctx, so a record's
   signature can never stand for an entry's. **One deviation**, as the
   owner asked: the ECDSA half is the fixed 96 bytes r ‖ s, not DER, so a
   signature is always 4,723 bytes and S3 checks an exact length. The
   public key is RFC 10073's: ML-DSA-87 key ‖ uncompressed P-384 point.
   Both halves are always computed and checked; there is no early exit
   that would show which half failed. The two halves are not bound to
   each other beyond signing the same M': two valid signatures of one
   header can trade halves and still verify (vector
   `record-signature-halves-mixed`). That is RFC 10073's property too; it
   gives an attacker nothing, since ids hash the header, not the
   signature, and each half needs its private key.
2. **TLS key exchange: SecP384r1MLKEM1024 only, TLS 1.3 only.** Both ends
   are always a2p2, so there is no fallback group: `CurvePreferences` has
   that one group on both sides and a peer offering anything else gets
   no handshake.
3. **TLS machine certificates: ML-DSA-87, and a session proof of the
   whole identity (amended 2026-12-07 after review).** Go's TLS cannot
   carry a composite certificate. The first draft self-signed the
   certificate with the identity's own ML-DSA-87 half, which also signed
   the handshake, and named the P-384 half in a URI. Two reviews (GPT and
   Opus 4.6) found what that left: the handshake proved the ML-DSA half
   only, so an ML-DSA break, or theft of that half alone, gave member
   access over the link (pull, files, dial-back); and RFC 10073 section
   9.3 forbids using a composite's component key on its own. The owner's
   rule is that a2p2 stays safe if either mathematics falls, so:
   - **A separate TLS key.** The certificate's key is an ML-DSA-87 key of
     its own, made by each process and never written down; an extension
     (OID `2.25.1937246109`) carries the identity's public key and its
     composite signature, domain `a2p2 tls key v3`, of the TLS key. The
     binding is checked during the handshake, so a dialler still pins the
     node id before it sends anything. Per process, not stored: the
     session proof below shows the identity on every connection anyway,
     so a stored TLS key would add a file, a mode check and a rotation
     question for nothing; one in memory ends with the process. The OID
     is an arc under 2.25 (no registration) with a random 31-bit number,
     not a UUID, because crypto/x509 refuses arcs of 2^31 or more.
   - **A session proof.** After the handshake and before any HTTP, the
     client sends `0x03` and its composite signature (domain
     `a2p2 session v3`) of role ‖ its node id ‖ the server's ‖ a 48-byte
     TLS exporter (`EXPORTER-a2p2 session v3`); the server checks it
     under the identity the certificate binds, and only then answers
     `0x00` and its own (role server), or one refusal byte and closes.
     The client checks the server's proof before it writes a request.
     The connection's identity is the one proven, kept with the
     connection (the listener's per-connection state, read through the
     HTTP server's connection context); nothing in a request names it.
     One round trip per new connection; a connection that never proves
     its key holds a handshake slot until the 5 s limit, as a slow
     handshake did. Probes (dial-back, `net check`) run it too, so
     `reached` means the identity answered.
   The node id is the hash of both public keys, as before, worked out
   from the connection, never from a request field.
   **Cost** (Apple M5 Pro, Go 1.27.4, `go test -bench` in
   `internal/peer`): a side's share of the proof, one composite sign and
   one verify, is 0.85 ms; a new connection on loopback, connect to
   proven, takes 4.85 ms against 2.0 ms for the first draft's handshake
   (2.7 ms of it the handshake with both bindings checked, the rest the
   proof's round trip and four composite operations). It is paid once
   per connection: pulls to a peer share one HTTP/2 connection
   (`TestPullsAtOnceShareOneProvenConnection`), so a lone message on an
   open link pays nothing more. One M9 run each, back to back on a
   machine under other load, gave medians within each other's noise
   (5.0 to 7.7 ms against 4.6 to 6.7 ms; the CLI cases, which use no
   link, moved as much), so no effect on a lone message was measured.
   The binding check runs before the client has proved its TLS key: a
   stranger can make a listener spend one composite verification per
   handshake, within the handshake slots (PROTOCOL 4.6).
**Defaults chosen here (each the agent's, recorded for review).**

4. **SHA-384 for every protocol hash.** Content hashes are full SHA-384,
   96 hex: a body, a file, a manifest, a digest, a sum, a join preview's
   terms, the invite secret's hash, the send terms. Ids that were cut
   become 32 bytes of SHA-384 with a domain, 64 hex, so every pin and id
   has 256-bit second-preimage resistance, about 128 bits against a
   quantum (Grover) search, where v2's 128-bit ids left 64: node id,
   record id, entry id. The node id
   is the first 32 bytes of SHA-384(`"a2p2 node v3"` ‖ 0x00 ‖ ML-DSA-87
   key (2,592 bytes) ‖ P-384 point (97 bytes)); both lengths are fixed,
   so the encoding is unambiguous. It keeps its 64-hex form, so every
   field, path and display that holds one keeps its length. The room id
   stays 128 random bits (a name, not a pin) and the epoch 64.
5. **AES-256-GCM only on the peer link.** crypto/tls offers no setting
   for TLS 1.3 suites. Its two default lists, `defaultCipherSuitesTLS13`
   and `defaultCipherSuitesTLS13NoAES`, carry push `go:linkname` markers
   (go.dev/issue/67401); `internal/peer` pulls both and sets each to
   `TLS_AES_256_GCM_SHA384` in `init`. **This works on Go 1.27.4**:
   `TestTheLinkNegotiatesAES256AndTheHybridKEM` checks the two variables,
   then a real handshake, and also that a client left at Go's defaults
   gets only AES-256-GCM from an a2p2 server. Every handshake is checked
   again on both sides in `VerifyConnection` (`checkLink`): TLS 1.3,
   `TLS_AES_256_GCM_SHA384`, `SecP384r1MLKEM1024`, an ML-DSA-87 peer key;
   anything else fails the handshake. So if a Go release ignores the
   override, links fail closed and the test says why, rather than falling
   back to AES-128. The override is process-wide: any other TLS 1.3
   connection the binary makes offers AES-256-GCM only, which every
   mainstream TLS 1.3 server supports. Under a FIPS 140-3 mode Go uses
   its own FIPS list instead; not supported here.
6. **Keys travel in the log, not in headers.** An ML-DSA-87 key is 2,592
   bytes and a signature 4,627; a key in every record header would more
   than double each record. Records and entries carry the author's node
   id only. The `create` entry carries its creator's composite key, and
   every `add` and `admin` carries its target's (field `key`), checked on
   parse to hash to that node id (S7). Every member was admitted by a
   grant or created the room, so the room's log holds every key a record
   check needs; an entry is checked under the key its author was given in
   an earlier entry of the same log, which log order (causal) delivers
   first, or, for a create, its own. Because a key is checked against
   the node id it hashes to, a key read from any entry, even one not yet
   verified, can be trusted for that node and no other; a verifier builds
   its lookup from all of them. An admin also keeps the key a joiner's
   link proved (the key the certificate binds, shown by the session
   proof), with the invite the joiner opened with a valid proof (D78):
   that is how it learns the key of a joiner it has never seen in a log,
   which its `add` must carry. A key unknown when it is needed is refused
   `unknown_key` (G1), not `bad_signature`. `remove` carries no key.
7. **The invite token keeps a 128-bit secret and gets a 256-bit
   fingerprint.** The secret is checked online only, by the admin's
   machine, under a rate limit, is used once and expires in 30 minutes:
   an attacker has at most a few thousand guesses at 2^128, and a quantum
   computer cannot run Grover against a remote rate-limited oracle any
   faster than a classical one. (D78 amends this: the invite id and
   the join proof on the wire give an offline verifier, so the 128 random
   bits themselves, not the rate limit, carry the security.) The fingerprint pins the admin's key
   offline, where a 128-bit second preimage would fall to Grover in
   2^64; it is now the admin's whole node id (which is already a
   domain-separated SHA-384 of its key), 256 bits. The token grows from
   52 to 78 code characters (26 + 52, the fingerprint's last character
   holding 4 zero pad bits), in groups of four with a last group of two.
8. **Wire version 3.** `v` is 3 in records, entries, pulls, joins and
   dial-backs; the domains are `a2p2 record v3`, `a2p2 entry v3`,
   `a2p2 node v3`, `a2p2 digest v3`, `a2p2 sum v3`, `a2p2 join preview 3`;
   the peer paths are `/p/v3/join`, `/p/v3/pull`, `/p/v3/dialback` and
   `/p/v3/file/`. A version 2 machine fails the handshake (Ed25519
   certificate, X25519MLKEM768) and never reaches a route. A home made
   by a2p2 0.4 or earlier is refused at start with a message saying to
   move it aside, and the identity file, the database and its
   write-ahead log are left unchanged (reading may make SQLite's `-shm`
   index): an `identity.key` that
   holds a 64-hex Ed25519 seed, or an `a2p2.db` with no `identity.key`.
   Nothing is converted: an Ed25519 key cannot sign v3 records, and the
   signed logs of a v2 room cannot be re-signed by anyone but their
   authors.
9. **Limits recomputed.** See the table below; PROTOCOL 1, 2, 3, 4.6 and
   5.3 carry the arithmetic.

**Sizes.**

| Item | v2 | v3 |
|---|---|---|
| Public key | 32 B | 2,689 B (ML-DSA-87 2,592 + P-384 97); 3,588 Base64 characters |
| Signature | 64 B | 4,723 B (4,627 + 96); 6,300 Base64 characters |
| Private key file | 64 hex | header line and 160 hex (32-byte ML-DSA seed, 48-byte P-384 scalar) |
| Node id | 64 hex (the key) | 64 hex (32 bytes of SHA-384) |
| Record and entry id | 32 hex | 64 hex |
| Body, file, manifest hash | 64 hex | 96 hex |
| Key fingerprint (token) | 128 bits | 256 bits (the node id) |
| Token code | 52 characters | 78 characters |
| Header limit | 4,096 B; 8,192 at `seq` 1 | 4,608 B; 12,288 at `seq` 1 |
| Entry limit | 16,384 B | 81,920 B (header) |
| Pull request / response | 1 MiB / 4 MiB | 4 MiB / 8 MiB |
| Join page / answer read | 3 MiB / 8 MiB | 8 MiB / 12 MiB |
| Smallest record on the wire | about 0.5 KB | about 7 KB |

The header limits grow by what the longer ids take: `prev`, `ref`,
`parent`, `thread` and each link id are 32 hex longer, `body` and `files`
32 longer; 512 bytes cover a reply with a file, and 100 links of
`{"epoch","seq","id"}` at 115 bytes each fit 12,288. The entry limit
is worked out from the whole header at the counts' maximum, so a writer
never refuses a grant the counts allow: 64 parents (4,289 bytes of
array), `from` at 64 authors of 16 heads (73,025), the 3,588-character
key, `seq` 2^53−1, a 64-byte `name` and the fixed fields make 81,371
bytes; the limit is 81,920. (A first draft kept v2's capacity of 25
authors at 32,768 bytes, and so refused a grant the counts allowed;
review, 2026-12-07. `TestAnEntryAtTheMaximumGrantSizeFits` builds that
entry and fails if the limit leaves more than 1 KiB unused.) The wire
object is then at most 115,543 bytes, which the pull and join limits
below bound by bytes as before. A typical record's wire
object is about 7.5 KB (a 700-byte header and 200 bytes of text, in
Base64, and the 6,300-character signature), so 512 of them, a full page
or offer, are about 3.8 MB: a request of 4 MiB carries a full offer, a
response of 8 MiB a full page with its detail and log. Records at the
section 1 limits (44.6 KB each) are cut by bytes, as before.

**Speed.** Measured with `go test -bench` in `internal/core` on the
development machine (Apple silicon, darwin/arm64, Go 1.27.4): signing a
record about 0.96 ms, verifying one about 0.74 ms, parsing a public key
about 9 µs. Ed25519 took tens of microseconds for each. A pull page of
512 records now costs about 0.4 s of verification; a send about 1 ms of
signing. The P-384 half is most of the cost.

**Migration 13 is unchanged.** Its backfill of `file_sets` still matches
a 64-hex manifest hash, which is safe because version 3 refuses every
database made before it (`store.checkNotOld`), so migration 13 only ever
runs on a new, empty database, where the backfill selects nothing.
The same reasoning removed the one-time v0.2
notice (`NoticeV02`, `store.V02Pending`, `V02Shown`, the `status` fields
`show_notice`, `notice_shown` and `notice`, and the page's
`/api/notice-shown`): migration 10 only sets `v02_removed` when it finds
v0.2 rows, which a new database never has, so the notice could not be
shown. Migration 10 itself is unchanged.

**What is not changed, and why.** Room ids stay 128 random bits and
epochs 64: they are names, not pins, and collisions are checked where it
matters. The invite secret stays 128 bits (default 7). The manifest's
`salt` stays 16 random bytes: it hides a list of files from guessing,
which Grover does not help with at that size against SHA-384. The local
API and its socket are unchanged: they never leave the machine. The web
page's session code and the CLI's login use SHA-256 today (`internal/web`)
for local, short-lived values; stage 2 moves them for uniformity, not
for strength.

**Open items.**

- Closed (amended 2026-12-07): the link now proves the whole identity
  (decision 3). The binding OID question is closed by D79: it stays
  fixed for wire v3. ECDSA r and s are now
  range-checked (1 ≤ r, s < n) by a2p2 before verification, not left to
  the library alone.
- Keys learned from join handshakes were kept in memory only, at most
  4,096, emptied when full; D78 keeps them with the invite instead. A
  per-room key cache instead of rebuilding the lookup from the log for
  each batch is stage 2's choice.
- The stored log and records are re-verified at load from the log in
  memory; a store-level check that refuses a v2 database by its schema
  (rather than by the key file beside it) is stage 2's.
- ECDSA signatures are accepted with high or low s; both halves are
  randomized (hedged), so signatures are not unique anyway and no id
  depends on them.
- Stage 2 finishes the change: `internal/node` behaviour and tests,
  `store`, `localapi`, `mcpshim`, `web`, the CLI, the user-visible
  `sha256` names, and the other documents (DESIGN, TESTING, TRACE,
  CHANGELOG, README, the delivery model).

**Revisit if** Go adds a TLS 1.3 cipher suite setting or composite
certificates, the lattice result improves, or RFC 10073 changes its
encoding of the ECDSA half.

## D76. An inbox page is confirmed when the model passes its seen token back (2026-12-07)

D70, D72 and D74 left open that the MCP server confirmed an unread page
(Seen) as it returned it, before the harness showed it to the model. A
harness that cuts a result, sets it aside in a file, or drops it, a call
the client cancelled (from protocol 2026-07-28 the MCP Go SDK discards the
answer to a cancelled call), or a server killed after the read, lost those
messages for good: they never showed as unread again. That is silent loss
in the core read path, a fault of the two-step read (AGENTS.md), so it is
fixed now.

- **What changed.** An unread page's result ends with `seen`, a token of
  10 hex characters. The server keeps the page's keys and versions under
  it, in memory, and confirms them only when an `inbox` call passes the
  token as `seen`, before that call reads anything (with `peek` too, to
  confirm without reading more). Until then the messages stay unread: the
  next read shows them again, with a note counting those shown before if
  it fits, and peek, `whoami` and the hooks count them. `marked_seen` is
  false on such a page. A token the server did not give, or already used,
  confirms nothing, and the read says so in a note.
- **Why an explicit token, not the next call.** Option (a), confirming a
  page when the same session makes its next tool call, costs no
  definition bytes and no behaviour to learn, but proves only that the
  harness went on: a harness that sets a result aside in a file, or cuts
  it, still makes the next call, and those are the cases D72 and D74 were
  about. A token the model can only pass back if it read the result to
  its end is evidence the page reached it: it is the last field, so a
  result cut short anywhere loses it, and a result set aside gives it only
  to a model that reads the file. Option (c), both, would confirm on the
  next call anyway and so keep the loss. So (b) alone. It costs 25
  definition bytes and a behaviour each model must learn; the tool
  description, the result's note, the skill and the README say it.
- **No new tool.** `seen` is a parameter of `inbox`, not a tool: a tool
  costs more definition bytes, and a model already calls `inbox` between
  steps. The definitions are 3,998 bytes (A2 holds 4,000); the bytes came
  from shorter wording of `inbox`, `level`, `wait_seconds`, `max_bytes`
  and `thread` (PROTOCOL section 6).
- **Sizes still hold.** The daemon measures a page with a token
  placeholder of the same length (`localapi.ToolInboxSize`), so D70's
  budget and D74's cap count the token, and says so in each inbox answer
  (`seen_token`; status lists `inbox_seen` too). The server chooses per
  answer, never from a cached capability or a status lookup: an answer
  without it (0.4.0 and earlier, or a daemon replaced by one mid-session)
  is confirmed as it returns, as before, since there the token would take
  a result over its budget. (Changed in review: the first version asked
  status, and confirmed eagerly when status could not be read.)
- **Mechanism, not policy.** The daemon is unchanged: Seen was always a
  separate step, and a page not confirmed was always offered again. Only
  when the server calls Seen changes, so the delivery model needs no
  change (it already models a listing and a later Seen as two steps).
- **The CLI, the page and hooks are unchanged.** `a2p2 inbox` shows a
  person and confirms as it prints; the local page confirms what it drew;
  hooks, summaries and thread views still mark nothing.
- **Shown again, no second side effect.** A receipt rewritten for the same
  key and version is the same row. A message reported handled while its
  page was unconfirmed counts as read and is not shown again; a second
  `ack` names the first report.
  A message replaced between its page and the token comes again as it is
  now, since Seen confirms only the version shown.
- **Restarts and sessions.** The tokens live in the server process. A
  daemon restart keeps the receipts a token needs, so the token still
  confirms. A server restart (a new or resumed harness session) forgets
  its tokens: what they stood for stays unread until a later page is
  confirmed, and may come more than once. The new server cannot tell it
  is a repeat; its note that a token is unknown comes only when the old
  token is passed and the note fits. Two
  sessions of one label share one reading state but hold their own
  tokens: each is shown a page neither confirmed, and once one confirms
  it the other is not shown it again. A server holds its last 8
  unconfirmed pages; an older one's messages come again.
- **What it does not do.** It does not prove the model attended to every
  message, only that it had the result's end: a harness that keeps the
  start and end of a long result and cuts its middle would pass the token
  with the middle lost (no harness here is known to do so for MCP
  results; Codex does it for shell output). A model that never passes the
  token sees its first page again and again, never the rest; the note
  and the description say what to do. Per-entry `shown_before` is not
  built.

**Revisit if** a harness is seen cutting the middle of MCP results, models
often fail to pass the token back, or MCP gains a way for a client to
acknowledge a result.

## D77. Agents record when they were last active; the hook sends its session's name (2026-12-07)

A lead cannot tell a working label from a dead one: `agents.last_seen_at`
is written at registration, which a tool call after the first does not
refresh. And the unread hook sends only a harness and a directory, so two
sessions of one harness in one directory (issue 9) are told apart only by
which registered last.

- **Last active.** Migration 16 adds `agents.last_active_at`
  (`INTEGER NOT NULL DEFAULT 0`; 0 means none recorded). The local API
  server notes the `agent` field of each matched route's decoded request
  (the id may use the short or the full machine key), and writes the time
  only if this process has not written it in the last minute: otherwise one
  background write, bounded to half a second, so a read never waits for the
  write lock. Registration sets it on insert and moves it forward only past
  the same minute, so it never goes back. The CLI `status` and the API's
  `status` show it; the MCP tool `peers` shows `last_active` in
  `local_agents` (25 entries, by registration), and its status call names
  the caller. No new tool, command or key.
- **Hook name.** `UnreadReq` gains `label`; the hook fills it from
  `A2P2_NAME`. With a label the daemon matches only the agent of that
  label; one that does not exist matches nobody (no notice rather than
  another session's count). An old hook sends none and behaves as before.
- **Last brief.** No code: `recent` and `a2p2 history` already list a
  room's last messages with addressees, read or not, marking nothing seen.
  DESIGN section 6 says so.

**Does not do.** It does not say a label is dead, only when a call last
named it; a session named by `--name` alone is still not known to its hook.

**Revisit if** a write once a minute per agent shows in a measurement, or
the harnesses pass a session name to hooks.

## D78. The join proves the invite secret instead of sending it; the joiner's key is kept with its invite (2026-12-07)

Reviews of D75 (stage 1) found four join problems, and a planned link
that an on-path inspector can read (DESIGN draft, "join over the link")
makes one of them a takeover.

1. **The secret crossed the wire.** `open` and `accept` carried it, so
   whoever reads one request can open the invite first with its own key
   (an invite binds to the first key that opens it). Now every request
   names the invite by its id, SHA-384 of the secret as before, and
   `open` and `accept` carry
   `proof = HMAC-SHA-384(secret, "a2p2 join proof v3" || 0x00 || joiner node id || admin node id)`,
   the ids as their 32 raw bytes (PROTOCOL 5.2). The admin checks it in
   constant time against the secret of the live invite. A captured proof
   is bound to the joiner's key and the admin's: another key cannot use
   it, and without the secret cannot make one. **The wire now gives an
   offline verifier:** the invite id (SHA-384 of the secret) and the
   proof let someone who reads a request test guesses at the secret
   without asking the admin, so the online rate limits no longer bound
   guessing (D75 point 7 argued from them). Security rests on the secret
   being 128 random bits: 2^128 guesses classically, and about 2^64
   quantum evaluations of SHA-384 or HMAC with Grover, each a long serial
   computation that must finish within the invite's 30 minutes; both are
   infeasible. Recorded as a limit; lengthening the secret would lengthen
   the token. `bad_secret` keeps its
   name and now also means a wrong proof. Breaking only within the
   unreleased wire v3.
2. **Where the admin keeps the secret: the database, while the invite
   is live.** The admin must now hold the secret, not only its hash.
   Choices: memory only (a database copy or backup never holds a live
   secret, but every unopened invite dies with a restart, and the person
   must make and send a new one), or the `room_invites` row (invites
   survive restarts, as they always have; a copy of the database taken
   while an invite is live lets the holder open it, within 30 minutes
   and only before the joiner does). We keep it in the database
   (migration 17, `room_invites.secret`) because a restart is common
   (updates, sleep) and the window is short, and we clear it at the
   earliest point: when the invite is accepted (only the bound key is
   heard after that, so the secret is no longer needed), revoked or
   expired, and by a sweep every minute (`Machine.Scrub`) that expires
   every undecided invite past its expiry in the same transaction that
   clears its secret, so no invite that can still be opened or accepted
   is ever without its secret; `secure_delete` and the WAL checkpoint
   that follows take it out of the files. An invite still issued or
   previewed whose secret is gone takes no proof at all (none is
   computed under an empty key), and `open` judges expiry by the clock
   read inside its transaction. Someone who can read the database can
   already read every room; a live secret adds one invite, for minutes.
3. **The joiner's key did not survive a restart.** It was learned into
   memory from the join connection, so an admin who restarted after the
   accept could not sign the grant until the joiner came back. Now the
   open that binds the invite stores the key the joiner's handshake
   proved in `room_invites.bound_pub`, and the accept stores it again in
   the transaction that moves the invite to accepted; signing the grant
   reads it through the invite of the request.
4. **Refused join traffic filled the learned-key set, and a full set
   was emptied.** The peer layer learned every join connection's key
   before the route's budget, size and invite checks, so a flood could
   push out a pending joiner's key (review F8). Now the peer layer hands
   the key to the join server with the request and keeps nothing; the
   server keeps it only with an invite whose valid proof that key
   presented: one key per invite, never evicted. `Rooms.LearnKey` stays
   for tests and tools, is fed by no peer, and refuses new keys when
   full instead of emptying itself.

Also:

- **The admin machine's name.** A preview carries `admin_name`, the
  admin machine's name, display only, dropped by the joiner unless it is
  a valid label. The joiner records it with the join (`joins.admin_name`)
  and status shows it for a member no entry names (the room's creator),
  which was printed empty before. Not part of the preview's terms id.
- **Removal group ids at full width.** The membership resolver named a
  removal group by 8 bytes of SHA-384; two groups with the same 8 bytes
  shared an entry in its table. It now uses 32 bytes, like an id (D75),
  in the resolver and its reference model.

**Migration.** Migration 17 leaves invites made before it without a
secret or a stored key. No such invite exists outside development: every
database a v3 build opens was made by an unreleased v3 build (v3 refuses
all databases from before version 3), so stranded schema-16 invites are
not handled.

**Does not do.** The proof does not hide the invite id or the joiner's
name and addresses from an inspector; it does not protect an invite whose
token itself leaked (the token is the credential). A database copy taken
during an invite's 30 minutes holds its secret.

**Revisit if** invites get longer lives, backups of a live home become a
common practice, or a restart during a pending invite turns out rare
enough that memory-only storage costs nothing.

## D79. A budget of failed handshakes per source; the binding extension's OID stays fixed (2026-12-07)

**Decision.**

1. The peer listener charges a token bucket only when a connection's TLS
   handshake or session proof fails: per source group (the groups its
   connection limits already use; a /56 and a /48 get two and four times
   the budget) with a burst of 16 and 2 a second, and for all sources
   with a burst of 64 and 16 a second. A source whose bucket is empty has
   its new connections accepted and closed at once, before any TLS work.
   While the global bucket is empty the same happens to every source
   except one a member's handshake completed from lately, and such a
   known source skips the /56 and /48 buckets and keeps its own /64's.
   A handshake that proves the key of a machine in no room here costs a
   token too, since it costs the same work, as does one whose membership
   lookup timed out or found no capacity; a joiner makes a few, which
   the burst covers. So two outcomes are charged: a failed handshake or
   session proof, and a completed one from a key that is a member of no
   room here or whose lookup failed. A member's successful connection is
   never charged. The global balance never goes below zero.
2. The session binding certificate extension keeps OID `2.25.1937246109`
   for wire v3.

**Why now.** A handshake in v3 costs an ML-KEM-1024 exchange, an
ML-DSA-87 signature and a composite verification, about 1 to 3 ms of CPU,
several times a v2 handshake. The connection limits count held
connections, not work, so a source could loop failed handshakes and spend
a core. Legitimate peers almost never fail, and many machines share one
address on a corporate network, so only failures are charged.

**Why the OID stays.** Only a2p2 peers read the extension. Its content
carries a composite signature, so a foreign extension with the same number
cannot forge a binding. Go's `asn1.ObjectIdentifier` cannot carry a full
128-bit UUID arc, so the number stays a random 31-bit one under 2.25. If a
later wire version must change it, an IANA Private Enterprise Number is
the way. This closes the open item in D75.

**Shared addresses.** Machines sharing one address share its failure
budget, so a 0.4 machine retrying behind a NAT can delay a v3 neighbour's
new connections; old clients back off, so we accept it.

**Does not do.** The budget does not stop a source with many addresses
from spending the global budget; it limits what one can cost, and members
known by their source keep connecting.

**Revisit if** measurements show legitimate failures (clock skew, proxies
that break handshakes) reaching the budget.

## D80. Peer dials can go through an HTTP proxy that a person names (2026-12-07)

Networks that require an HTTP proxy for outbound traffic gave a2p2 no
path at all: peer dials never used a proxy.

**Decision.** A networking decision with `--outbound-only` may name an
`http://` proxy: `--proxy URL`, or `--proxy env`, which reads
`HTTPS_PROXY` and `NO_PROXY` from the person's terminal at decision time.
Before the `yes` the prompt shows the proxy's host and port, whether it
has credentials, and the `NO_PROXY` list. Pulls, file transfers, joins
and `net check` probes then open `CONNECT host:port` through it, and the
pinned mutual TLS and the session proof (D75) run inside the tunnel, so
the proxy sees addresses, sizes and timing, never content, and a proxy
that re-signs is reported `intercepted` as before. Basic credentials from
the URL are sent as `Proxy-Authorization`; they are kept in
`proxy-credentials` in the home (mode 0600), never in the decision
record, `status`, an error or a log. `NO_PROXY` (hosts, suffixes, IP
literals, CIDRs, ports, `*`) is honoured; loopback is not exempt unless
listed. A name another machine gave is never sent through the proxy,
which would resolve it out of reach of the address rule (D71); only
literal addresses that pass the rule and names a person gave are. A
decision that adds or changes a proxy raises a `network` alert for 24
hours.

**Why the daemon's environment is not read.** The daemon is often
started by a process an agent launched; a `HTTPS_PROXY` set there must
not redirect peer traffic. The proxy is the person's decision, like
networking itself.

**New.** CLI flag `--proxy` on `net on`; decision role word `proxy`; the
`proxy-credentials` file. No config key, table or protocol message. D11
gains a case: connections to the proxy a person named.

**Does not do.** NTLM, Kerberos or PAC: a person can run a local helper
that speaks them and name it. `https://` proxies (TLS to the proxy) and
SOCKS are refused. A proxy cannot be named for a machine that listens,
since dial-back answers go to the asker's source address.

**Revisit if** a network that needs an `https://` proxy or PAC is seen.

## D81. An inspectable link: HTTPS that an intermediary can read, every message signed by machine keys (2026-12-07)

Some networks inspect all TLS and re-sign it with their own certificate
authority, so pinned connections to anything outside fail (`intercepted`);
some hosting platforms terminate TLS at their ingress, so a member hosted
there sees only plain HTTP. Neither can carry pinned mutual TLS, and a2p2
must not hide its traffic from a network's own controls: no obfuscation
and no opaque tunnel inside inspected TLS.

**Decision.** A member can serve, and another can use, an HTTPS path that
the intermediary can read (PROTOCOL 11). Bodies are the same JSON as on
the pinned routes. Each request and each response is signed with the
sender's composite machine key, bound to the receiving machine, the
request (for a response), a time, a nonce, the server's run and the
bytes carried. An intermediary can read, keep, delay and drop traffic; it
cannot forge or replay a message, move a requester's clock, open an
invite it saw (D78), or make a machine dial a URL nobody named.

- **Opt-in on both sides.** A client uses the link only after a
  person's networking decision says `link` (`a2p2 net on
  --outbound-only --link [--link-only]`), whose prompt says the network's
  operator will be able to read room text, and only to URLs a person gave
  (an accepted invite, after the join prompt names the URL, or
  `link_peers`). A URL another member advertises is shown, never dialled.
  A server serves it only with `link_listen` set, on loopback unless
  `link_listen_public` is true.
- **Pinned first.** Without `--link-only`, a peer falls back to the
  link only while every one of its pinned addresses, verified or not,
  has failed at the transport (one rule for pulls, files, joins and
  restart; authenticated refusals and skipped dials do not count). In
  fallback every pinned address is probed again every 15 minutes and the
  peer returns on the first success. A `network` alert lasts the whole
  fallback, and `status` shows each peer's transport and, separately,
  whether it is reachable, with an alert when it is not, in every mode.
- **Nothing before verification, on either side.** The server verifies
  the signature before it reads any body byte, stores anything or
  touches the database, and signs nothing for a request it has not
  verified except a `hello` answer; the client verifies a response's
  signature before it reads the body. Behind an ingress there is no
  source address to limit by, so the limits of D79 become connection
  and header admission, an early-failure budget, a budget per claimed
  current member, a stranger-verification budget early failures cannot
  spend, a global verification budget and a failure budget, then body
  slots for verified requests (PROTOCOL 11.6).
- **Replay.** Requests name the server's run, 128 random bits drawn at
  start; a request from before a restart is refused whatever its time.
  Within a run, a nonce is claimed atomically after verification, on a
  clock that never goes back, with a 120 s window. Every retry is a new
  attempt with a new nonce; a response is taken only for its live
  attempt.
- **Unsigned answers** are never data or refusals: a skew, stale-run or
  unknown-key hint allows one recovery per call; everything else,
  including a 413, is a transport failure. Content coding is identity
  only and every limit is enforced while reading.
- **Clock.** A requester learns a server's clock only from a signed
  answer to its live `hello`, per URL, with a round trip of at most 10 s,
  at the midpoint.
- **Files** cross in chunks of at most 1 MiB, each hashed in the signed
  auth with its range, so a chunk changed on the way is refused alone and
  the holder is not blamed.
- **Waiting pulls** hold 25 s at first over the link and adapt, per URL
  and for an hour at a time, to an intermediary that cuts idle requests.
- **One boundary per machine.** Signatures bind the server's node id
  and run, not its URL: URLs reaching the same listener are one
  boundary; two boundaries need two machines.

**Where it is specified.** The link URL grammar and its place in invite
tokens are in PROTOCOL 5.1 and are in force. The envelope, the signed
request and response, the admission limits and the routes are PROTOCOL 11,
committed with the link server (unit L3); the client (unit L4) follows
it.

**Cost, and why no session.** A v3 composite signature is 4,723 bytes
(6,300 Base64) and costs about 0.96 ms to make and 0.74 ms to check
(D75). A round trip carries about 13.5 KB of authentication and costs
each side about 1.7 ms at those numbers. Measured with
`BenchmarkILinkRequest` (an arm64 laptop, under load, 300 requests three
times): verifying a request 0.51 ms, signing its answer 0.54 ms, reading
the envelope's head and AUTH 0.05 ms, and a whole pull through the
server, `same` answered, 1.2 ms. An idle waiting pull is 14,117 bytes on
the wire, request and answer with their HTTP headers (6,962 and 6,883
bytes of envelope): per room every 25 s, 0.56 KB/s, about 49 MB a day; a peer at the requester budget's
15 requests a second costs a server about 25 ms of CPU a second (18 ms measured). A
session with MAC keys would need a key exchange the intermediary cannot
read, a new cryptographic construction inside inspected traffic, to save
those bytes; not worth it at this scale, and every message on the link
stays self-authenticating for anyone who reads it.

**New.** Routes `/l/v3/hello`, `/l/v3/pull`, `/l/v3/join`, `/l/v3/file`
with the envelope and auth of PROTOCOL 11 (protocol messages); signing
domains `a2p2 link request v3` and `a2p2 link response v3`; config keys
`link_listen`, `link_listen_public`, `link_advertise`, `link_peers`; CLI
flags `--link` and `--link-only` on `net on` and `--link` on `net check
--invite`; decision role words `link` and `link_only`; link URLs as a
kind of address in invites and `addrs`. No table: the run, the nonce
caches and the buckets are in memory, and the per-peer choice is derived
from `peer_addrs`. D11 gains a case: connections to link URLs a person
gave, through the proxy of D80 if one applies.

**Does not do.** Hide anything from the intermediary: it reads room
text, membership, keys and addresses, and a person is told so. Protect
against an intermediary that drops traffic. Limit by source behind an
ingress: a flood that claims a member's node id can delay that member,
so the link gives no availability guarantee against anyone who can
reach its URL (an ingress admission policy can narrow that). Adapt to an
ingress whose size limits are below the protocol's: the recipe sets
them and `net check` reports one that cuts (`ingress_limit`).
Choose the outer TLS: the client uses the system's roots and its TLS
offers only AES-256-GCM in TLS 1.3 (D75 point 5).

**Revisit if** a hosted member serves more than about 50 idle
laptop-rooms (about 28 KB/s of authentication), link authentication
exceeds 10 % of a core in a measurement, or an intermediary is seen that
rewrites JSON bodies.

## D82. The release run is sized to the machine and tests the hub deployment (2026-12-07)

The baseline `make prerelease` on 2026-12-07 failed after 2282 s, with
tests past their 10 s deadlines: `scripts/gotest.sh` started `SHARDS`
processes for every package over 20 s, ten packages now are, and with
`check-linux` beside it that was about 200 race-detector processes. And
nothing in the release run exercised the deployment the project is aimed
at: one central machine on a company network and laptops that only dial
out and cannot reach each other.

- **Tests.** A package gets shards by its recorded time, and at most
  `JOBS` shards run at once (default `SHARDS`), longest first.
- **Chaos.** `make chaos TOPOLOGY=hub` (a flag of the existing target)
  runs the hub topology through scripted episodes; `make prerelease` runs
  it beside the mesh run. Both runs poll instead of waiting fixed times.
- **Budgets.** `scripts/gate.sh` takes `NAME/SECONDS=COMMAND`; past the
  budget the step's process group is stopped and the step fails.
  `scripts/prerelease.sh` gives each step one, and `chaos.py --budget`
  lets a chaos run clean up its containers before that.
- **New target, `make pipeline-test`, in `make check`.** The budgets now
  decide whether a release run fails, and the hub run's verdicts decide
  whether a release goes out; both are checked on made-up inputs in a few
  seconds without Docker (`scripts/gate-test.sh`,
  `scripts/chaos/test_chaos.py`, standard library only).

No dependency, protocol message, tool, command or table. Details and
times: TESTING, "The release run".

**Revisit if** the release run takes more than 20 minutes on an
unloaded machine, or the hub run is inconclusive more than once in ten.

## D83. Short invite codes for people: a 6-character code resolved at a machine the joiner already pins (2026-12-07)

A long invite is 78 characters plus addresses. An agent pastes it without
trouble; a person reading it aloud, typing it from a phone or a screen
share, or following an install guide does not. People are now joining
rooms run by an always-on member, and the first join is where they give
up. A short code cannot simply be a shorter token: the token's 256-bit
fingerprint is what authenticates the admin over a path nobody pinned,
and its 128-bit secret is what makes offline guessing useless.

**Decision.** A short code is resolved only over pinned mutual TLS to a
machine the joiner already pins, so it needs to carry neither. Over that
channel the code works like a one-time password: it is sent to a key the
joiner holds, inside TLS nobody in the path can read or change (D75), and
the answer is exactly the long token. The rest is the long token's join,
with its D78 proof, the joiner's `yes` and the admin's person approving.

- **Where the pin comes from.** A room the joiner shares with the admin;
  the admin of a join recorded on the joiner; or the new config key
  `introducer`, `"<node id>@host:port"`, which an install recipe or IT
  sets to an always-on member's full node id and address. A bad value
  stops the daemon at start with a message naming the key.
- **Scope of this version.** The code resolves at the admin itself (a
  listening admin, or an always-on member that is the room's admin), so
  no machine is trusted beyond the one that already decides the join; the
  joiner refuses a token that names another machine. Resolving at a hub
  on behalf of a laptop admin, where the hub would be trusted to
  introduce the admin, waits for relayed joins. Pinned listener only:
  on the inspectable link (D81) the code and the token would be readable.
- **Server.** In one transaction: charge a global candidate budget (30 a
  minute, burst 10, its level kept across restarts) before any lookup;
  find the code among live codes; check its 10 minutes and the invite's
  30; bind the invite to the requester's TLS-proven key as a first `open`
  does; mark the code used. A lost answer is given again only to the
  bound key. At most 16 live codes per machine; a collision draws again,
  at most 8 times; no two invite rows held share a code.
- **Cancel.** `a2p2 invite --cancel CODE` revokes the invite and kills
  the code in one transaction, so a code told to the wrong person dies at
  once; if it was already used and its request waits for the person,
  that request fails in the same transaction.
- **Clock.** Each issue and resolve first retires, durably, every
  unused code whose life has ended, so a clock set back neither revives
  codes nor lifts the cap of 16.
- **Capability.** A machine without the route answers the mux's plain
  404; a supporting machine's `no_code` always carries a JSON error body,
  so the joiner reports `short_unsupported` and never confuses the two.
- **People only.** CLI only, no MCP tool and no page in this version: a
  person issues a code, reads it out and types it.

**Guessing bound.** A code is 30 bits. The candidate budget allows at
most 30 × 10 + 10 = 310 candidates in one code's 10 minutes; with at
most 16 live codes, the chance that some live code is hit in one code's
life is at most 310 × 16 / 2^30 ≈ 4.6 × 10^-6. With the budget spent
continuously for a year and 16 codes always live, about 0.23 expected
hits per machine (30 × 525,600 × 16 / 2^30). These figures assume blind
uniform guessing and that the budget's level survives a restart, which
the store keeps. A hit yields a join request that the admin's person
must still approve, seeing the joiner's name and fingerprint, and the
genuine joiner is told the code was already used. Each source also has
the join route's limits (PROTOCOL 5.3), counted separately for this
route.

**New.** CLI: `--short` and `--cancel` on `invite`, a new top-level
alias of `room invite`; `join` accepting `CODE[@host[:port]]`. Config
key `introducer`. Route `POST /p/v3/short` with op `resolve` (PROTOCOL
5.4; protocol message). Local API calls `room/invite/short`,
`room/invite/cancel` and `room/join/short`. Error codes
`short_no_code`, `short_unsupported` and `short_unpinned`; a
`CODE@host` where two pinned machines share the address is refused
`short_unpinned` before anything is sent (the introducer wins if it is
one of them). Migration 18: columns `code`, `code_expires`, `code_used`
and `code_addrs` (the token's addresses, so the token is rebuilt byte
for byte) on `room_invites`, with a unique index over `code`; the
budget's level is a key of the existing `meta` table. No new table, crypto
or signing domain; the wire version is unchanged, since an old machine
answers the new route with a 404 the joiner understands.

**Does not do.** Protect a known code: one told to the wrong person or
read off a screen share is outside the bound; cancel it. Keep fresh
lookups available: one source can spend the global budget and block
every code for a while; the long invite stays the fallback. Help first
contact with no pinned machine at all: that needs a check of the admin's
key by the people, designed separately and built only if wanted.

**Revisit if** people need a code to a laptop admin through a hub (then
relayed joins first), the budget is seen spent by strangers in practice,
or a page for codes is wanted.

## D84. Releases publish third-party notices and an SBOM (2026-12-07)

The release binaries are static and contain BSD-3-Clause, MIT and (the MCP
SDK, which is moving from MIT to Apache-2.0) Apache-2.0 code. BSD and MIT
require the licence text with a binary, and the release shipped none. Buyers
and scanners also ask for an SBOM. Two files join the six binaries and
`SHA256SUMS` as release assets, and both are attested like the binaries:

- **`THIRD_PARTY_NOTICES.md`**, committed, written by
  `scripts/licences.sh --write` from every module in `go list -deps
  ./cmd/a2p2` over the six release targets: the full text of each licence
  file at the module's root. `make licences` (in `make check`, and a step
  of the release build job) fails when the file is stale, when a module has
  no licence file, or when a licence read from its text is not Apache-2.0,
  BSD-2-Clause, BSD-3-Clause, ISC, MIT or MIT-0 (segmentio/asm is MIT No Attribution; it has no
  conditions, so allowing it costs nothing). A new type, such as MPL, is a
  decision. The SDK's LICENSE says some contributions are MIT and the rest
  Apache-2.0, so both are named. None of the modules has an Apache NOTICE
  file; section 4(d) would need it carried here if one appears (the
  script copies any `NOTICE*` file it finds). `NOTICE` points to the file.
- **`sbom.spdx.json`**, SPDX 2.3 JSON, written by `scripts/sbom.sh` from
  `go version -m` of the built linux/amd64 binary: the modules the linker
  recorded, with purls and the licence expressions above. It is not in
  `SHA256SUMS`, which stays binaries only so that `install.sh` is
  unchanged. `make verify-release` downloads both, requires their
  attestation, and checks that the SBOM is SPDX, names the tag and lists
  the Go modules: `scripts/sbom-check.sh` compares its packages with `go version -m` of the
  linux/amd64 binary, in the build job before the upload and again in the verifier.

No new Go dependency and no new Action: shell, awk and the Go tool. The
cost is a hand-written SPDX document with no hash of each module (the go.sum
hash is not an SPDX checksum); a tool such as syft would add that, at the
price of a download in the release path. `.github/dependabot.yml` (gomod and
github-actions, weekly) was added with it. REUSE was not adopted: it needs
a tag or `REUSE.toml` and a copy of the licence under `LICENSES/`, and
nothing asks for it.

**Revisit if** a customer needs per-module checksums in the SBOM, or the
dependency list grows past what one notices file should hold.

## D85. A bounded memo of composite signatures that verified (2026-12-07)

Under wire v3 one composite verification costs about 0.65 ms (ML-DSA-87
and P-384, M5 Pro, `BenchmarkCompositeVerify`), and the same bytes are
often verified more than once in one process. Counted in a three-machine
room on the in-memory network: an offer built from a stale summary gives
a peer records it already holds, often its own, and the peer checked
each again in full; 30 of 113 verifications were exact repeats.

`core` now remembers each success, keyed by SHA-384 over the domain, the
signer's whole composite public key, the message and the signature, each
length-prefixed. A key that matches answers true without the two checks;
anything else, one changed bit included, is checked in full, and a
failure is never remembered. Verification is a pure function of those
four inputs, so the answer is the one the full check would give; where
trust is checked does not change (records and entries are still verified
on receipt, before the store, and a fresh signature is still verified
after signing). The memo is in memory only, two generations of 8,192
keys (under 2 MB at most), and empty at every start, so the stored log is
still verified in full when it loads.

It qualifies D75's "both halves are always checked": both are checked
in every full check, and a remembered answer is one an earlier full
check gave for the same bytes. It serves record and log-entry signatures
only, which verify only under keys a room's log carries; session proofs,
certificate bindings, join proofs and link signatures, which a stranger
can present, are always checked in full and never fill it.

A remembered check costs about 6 µs instead of 650 µs; a miss adds the
hash and an insert, a few µs. Tests:
`TestASignatureVerifiedOnceIsRememberedOnlyForTheSameBytes`,
`TestARecordWithAChangedSignatureIsRefusedAfterItsGoodCopyVerified`,
`TestTheSignatureMemoIsBounded`, `TestOnlyRecordAndEntrySignaturesAreRemembered` (core) and
`TestRecordsOfferedBackToTheirAuthorAreNotCheckedInFullAgain` (node).

No dependency, protocol message, tool, command, config key or table.

**Revisit if** a check ever depends on more than key, domain, message
and signature (a revocation list consulted inside verification, say),
or if offers stop carrying records the peer holds, which would leave the
memo little to do.

## D86. Two flags and a shorter answer for scripts: status --fingerprint, trace --wait, net on's result (2026-12-08)

Issue 5 (a script writing the two-computer steps) found three frictions.
Joining needs the machine's full id sent to the other admin, and the
README had the person read it out of `status --json`. A script that sends
a message asking to be handled has no way to wait for the report except
repeating `trace`. And `net on` ended by printing the whole status when
the person wanted the result of one decision.

`status --fingerprint` prints the node id through `node.Fingerprint`, the
function `confirm` uses, so the groups agree. `trace --wait N` (N up to
120, as every wait) asks the local API again each second and returns at
the first copy report from a machine not seen at the first answer, at a
handled report, or at the end of N (each ask is cut off then too); no new API call, and a cancelled wait changes
nothing. `net on` and `off` print the network lines of status after a
decision (with `--json` it still prints the whole status, the schema scripts
have). Joining later with a pending `join --no-wait` is not added: the
daemon holds no list of pending joins to wait for without the token.

Tests: `TestStatusFingerprintPrintsTheFullNodeIDAloneInGroupsOfFour`,
`TestStatusFingerprintWithJSONPrintsOnlyTheNodeAndTheFingerprint`,
`TestTraceWaitReturnsWhenTheMessageIsHandledAndOtherwiseWhenTimeIsUp`,
`TestTraceWaitCountsANewReportingMachineAsNewsAndAMissingOneAsNot`,
`TestNetOnPrintsOnlyTheNetworkLinesAfterTheDecision`.

No dependency, protocol message, tool, command, config key or table: two
CLI flags.

**Revisit if** polling a trace costs a daemon noticeable load, which would
argue for a wait in the local API as `inbox` has.

## D87. A record-stream fork is an alert; a failed start-up removal is queued; foreign files are sized (2026-12-08)

Issues 6 and 7 left three things open after 0.6.0, and the owner approved
them.

A fork in an author's record stream was only a count in `status`. It is now
a `fork` alert, derived from the `forks` table (which already keeps the time
of each piece of evidence, so no migration) and not stored, like the
`network` alerts: one per author machine and room, shown for 24 hours after
the newest evidence of that author in that room, naming the machine, the
room and the number of positions and what to ask its person. Agents see
nothing new and no MCP tool changes. Passing the evidence on to other
members stays out of scope. `status` keeps its count line and points to
`a2p2 alerts`.

A start removes blobs and parts that carry a2p2's own names and that no row
names. When that removal failed, the file was neither counted nor retried.
It is now put into the same removal queue as every other failed removal,
with its size and room. Files whose names a2p2 does not generate stay
alone (K3) and are now also summed by size (`status`, `status --json`
`files.unknown_bytes`), so the person knows how much to clean up.

`join --no-wait` ends with how to see the result: `a2p2 room list` shows the
room once the admin's approval is applied, and running the same join again
previews again on the terms approved and waits. The short-code text
leaves out the second part, since a used code cannot be run again.

Tests: `TestRecordStreamForkRaisesAlertForADay`,
`TestAnUnnamedBlobAndPartTheStartCannotRemoveAreQueuedAndCounted`,
`TestUnknownFilesAreCountedWithTheirTotalSize`,
`TestStatusCarriesTheSizeOfUnknownFiles`,
`TestJoinPendingTextsSayHowToSeeTheOutcome`.

No dependency, protocol message, tool, command, table or config key; one
JSON field (`files.unknown_bytes`).

**Revisit if** members need to learn of a fork from each other, which needs
a protocol message.

## D88. Router port mapping removed (2026-12-08)

Supersedes the port-mapping parts of D48 and D68. `a2p2 net on --map-port`
asked the router of the local network to forward the listening port (PCP,
NAT-PMP, UPnP), with a record file for cleanup, a keeper that renewed and
removed mappings, dial-back verification of the mapped address and its
place first in invites. It was the only code that talked to a router, the
router's answers carry no authentication, and it was about 2,000 lines of
production code and 2,400 of tests. The core case does not need it:
laptops connect out, and one member listens, usually a hub on an
always-on machine. For the rest there is a port forwarded by hand and named
in `advertise`, a hub (INSTALL, Hub deployment) or an overlay network
(recipes/overlay-network.md), and every message that offered mapping now
points there.

What happens to earlier state, so nothing changes silently (rulings 7 and
8 of the 2026-12-08 cleanup):

- A decision with the role word `map_port` (0.6 and earlier, with or
  without `map_port_v2`) loads as a plain `on`. It listens as decided, so
  its exposure only shrinks; it keeps the IPv4-only scope of a role
  without `ipv6`, which is kept as it was. `status`, `net check` and the
  daemon's log say that nothing is mapped and what to do instead
  (`map_port_removed`) until a person decides again. No migration.
- `portmap.json` is removed at start and nothing is sent to any router. A
  mapping an earlier version left stays until its lease ends (two hours
  were asked; a router may keep it longer, and a permanent UPnP rule until
  someone removes it there). The release notes say so.
- The local API refuses a `net` request with `map_port` instead of
  ignoring it, and `net on --map-port` is refused before anything is asked,
  both with the pointer above. `status` loses `mapping`, `network.map_port`
  and `network.map_port_earlier`; each was optional and its absence already
  meant "none", so an earlier client reads the new daemon correctly, and the
  local API path stays `/v1`.
- Kept: the dial-back still dials at most two ports of the asker's source
  address, since a port forwarded by hand may be advertised under another
  number than the listening one, and 0.6 machines still ask that way.

Removed with it: `internal/daemon/portmap`, `daemon/mapport.go`, reading the
default gateway (`netsys_*`), `RunOpts.Gateway` and `Mapper`, the mapped
address in what is advertised (`ExchangeOpts.AddrsNow`) and in invites
(`SurfaceOpts.InviteExtra`), the reacher's candidates, verification window
and nudges, and the "behind another NAT" advice that compared the router's
answer with what members see.

Tests: `TestAStoredMapPortDecisionLoadsAsPlainOn`,
`TestAStoredMapPortDecisionListensWithoutMappingAndSaysSo`,
`TestNetOnRefusesMapPortWithAPointerToTheHub`,
`TestStatusSaysAStoredMapPortDecisionMapsNothing`.

No new dependency, protocol message, tool, command, table or config key; one
optional JSON field (`network.map_port_removed`, `net/check`'s
`map_port_removed`).

**Revisit if** people without a hub or an overlay network ask for direct
reach between home routers often enough to carry a router client again.

## D89. One baseline schema at version 18; refusals are no longer counted (2026-12-08)

**Decision.** The 18 `store.migrations` strings, with their backfills and the
v0.2 drop migration, are replaced by one `baseline` that creates, on an empty
database, exactly the schema that homes of a2p2 0.5.0 and 0.6.0 have (version
18; both releases ship the same schema). `migrations` is now the list of steps
after 18 and is empty. A database with a schema version from 1 to 17 is refused
(`ErrOldSchema`, "move the home aside"), read-only before the real open, as
`ErrOldDatabase` is. The baseline is never edited; a schema change is a step
appended to `migrations`.

The baseline keeps every column and table of the shipped schema, including
those no code reads (`agents.first_seen_at`, `registrations.at`,
`rooms.joined_at`, `room_members.seen_at`, the `refusals` table, and
`file_trash.unlinked`, which is still used). A physical removal is a later
appended step, and only for something that removes real code. The code stops
writing `refusals` (`Tx.Refuse`, `Store.Refusals`, `Refusal` and the node's
counting go) because only tests read it; leaving a room still deletes its rows.

`TestBaselineEqualsAShippedHome` compares a fresh home with homes made by the
real release binaries (`a2p2 status`, `a2p2 stop`, `sqlite3 .dump`, committed in
`internal/node/testdata/releases/v0.5.0` and `v0.6.0`): tables, columns in
order, defaults, indexes, version and application id. `TestReleaseHomesOpen`
opens both and reads them. The v0.2 and v0.3 fixtures are deleted; v0.4.0
stays for the refusal.

**Why now.** About 400 lines carried "upgrade from any of 17 older shapes" that
no home a current binary can open is in (0.4 and older are refused by wire
version 3, D75). Every simplification after this one starts from one schema.

**Not done.** Dropping the dead columns and the table (a step 18 to 19) waits
until something else needs a step, so that this change adds no schema change to
merge with others. `AddRoom` stays as a test seam: tests that hold records of
authors no log admits need a room without a log.

**Revisit if** a home from a build before 0.5.0 must be upgraded after all (it
would need the old steps back, from git history).

## D92. Codex tool approvals and the `listen` config key removed (2026-12-08)

**Codex approvals.** `a2p2 install codex --approve-tools` wrote
`default_tools_approval_mode = "approve"` under `[mcp_servers.a2p2]` in
Codex's `config.toml`, through a hand-written TOML reader that had to find
the person's own key in any spelling and refuse shapes it could not read.
Writing a person's tool-approval policy is policy, not mechanism (bare
core). The flag and the writing are gone; the install report gives the
line for a person to add by hand. Kept, because a person's config must
come back as it was: the snapshot and restore of existing entries, and the
revocation of the lines earlier versions wrote (both markers, `# added by
a2p2 install --approve-tools` and the older `# added by a2p2 install`), on
reinstall, after a failed `codex mcp add` and on uninstall, with the TOML
rules revocation needs (never inside a multi-line string). Doctor names a
line a2p2 wrote only while one remains. An old command line with
`--approve-tools` fails with the flag parser's unknown-flag error.

**The `listen` key.** `config.json`'s `listen` was only the default address
`a2p2 net on` offered, a second way to say what `net on ADDR` says, and it
never turned networking on. It is no longer read: `net on` takes ADDR or
`0.0.0.0:7423`. A key a2p2 does not read is no longer ignored silently: the
daemon logs it at start and `status` prints it (`daemon.ConfigWarnings`,
which also carries the `link_listen` warnings), saying what to do instead
for a retired key. The introducer is parsed once at start, and
`SaveConfig`, which only tests called, is a test helper.

Tests: `TestCodexInstallApprovesNothingAndSaysHowToDoItByHand`,
`TestCodexReinstallRemovesTheApprovalEarlierVersionsAddedUnasked`,
`TestCodexUninstallRemovesTheApprovalAnEarlierVersionAddedOnRequest`,
`TestCodexRevokeLeavesThePersonsOwnKeyInEverySpelling`,
`TestARetiredOrUnknownConfigKeyIsWarnedAbout`,
`TestNetworkingIsOffOnANewHomeAndAConfigListenIsIgnoredWithAWarning`.

No new dependency, protocol message, tool, command, table or config key;
one config key and one install flag fewer.

**Revisit if** Codex gains a per-server approval a2p2 could set without
editing the person's file, or people need a different default port often.
