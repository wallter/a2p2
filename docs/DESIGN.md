# Design

This is how the daemon works. See [Requirements](REQUIREMENTS.md) for what
it must do, [Protocol](PROTOCOL.md) for formats, [Testing](TESTING.md) for checks on
the code and [Decisions](DECISIONS.md) for changes made during
implementation.

- [Records](#2-records), [room log](#3-room-log), [pull](#4-pull), and [storage](#5-storage)
- [Reading](#6-reading-and-surfaces) and [trust changes](#7-trust-changes)
- [Failure handling](#8-failure-handling), [build history](#9-how-this-was-built), and [known limits](#10-known-gaps-and-limits)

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
and on other systems, the code alone decides. `a2p2 ui` neither
opens nor prints the long-lived token address of a daemon of 0.2.3 or earlier,
takes no `--json`, and over SSH (`SSH_CONNECTION` set) opens nothing and
names the port to forward. A daemon started by a client for an absolute
home (the default) runs in its home, not in the client's working
directory, so it holds no one's directory while it runs; a relative home
is passed as given and the daemon keeps the client's directory, which
that home is relative to (D72). It writes `daemon.log` in the home; the running daemon moves its last 10 MiB to `daemon.log.1`
once it is over 10 MiB, checked at start and every 10 seconds, and
empties it even if that copy fails.

## 2. Records

A record has a signed header and an optional body [R1]. The four kinds
are `message`, `handled`, `withdraw` and `replace` (delivery FINDINGS,
"Record"). `ask_human` sends a message to `human` on this machine.
`human` answers with a reply. See [Protocol sections 1 and 2](PROTOCOL.md#1-record-header).

- To store a record, the receiver checks PROTOCOL 2, the stream's next
  position and its matching `prev`. For a stream's first record it must
  hold every link by room, author, epoch, sequence and id [R4]. The receiver
  refuses a second record at a held position as a fork. It repairs text
  for a held header only when the machine still wants and may read it.
- Every start writes a new stream whose first record links every head of
  the author's history held [R2]; there is no cap on links.
- The writer sets a replacement's version to one above the winning version
  it knows (the model's `World.amend`). Only an agent shown the text can
  report handling [R7]. Receivers do not check these writer rules. They
  pick the highest version, then the highest id [R7], in any arrival order.
- **Not modelled: references.** A record whose `ref` or `parent` is not held
  is stored and resolved when the target arrives. Then: a withdraw or
  replace needs a `message` by the same author machine (any agent there,
  T2); a handled needs a `message` its author's agent may report (an
  addressee, or any agent on a room-wide post with `ask_handled`, the
  model's `canHandle`); a reply's `thread` must equal its parent's thread
  (or the parent's id). One that fails has no effect; a reply that fails is
  shown without its parent. Records of other rooms are never targets.
- Text expires 30 days after `created` by the holder's clock, recorded and
  never undone [R6]. **Not modelled:** a record dated more than 24 hours
  ahead of the receiver's clock is not accepted yet; its stream waits.

**Who may author [RM1].** A machine stores a record if its author is or was
a member in its view, and only from a peer that is a member now. A record by
an author not a member now is shown marked "author removed", whoever
relayed it. A voided author's records are no longer shown or served; agents
shown one get a "voided" notice
(`TestVoidedAdmissionHidesAndDropsItsRecordsAndTellsReadersWhoSawThem`).
With no cut-off on records, a removed machine's later writes can reach
informed machines through a member not yet told
(`TestRecordWrittenAfterRemovalReachesNoHonestMemberButARelayedCopyIsKeptMarked`),
so after a removal T1 holds only in this weaker, marked form.

**"Was a member"** means the machine has ever had an effective admission
in `members.State.Admitted` [M13], regardless of membership period.
`Admitted` can shrink as entries arrive
(`TestAdmittedCanShrinkWhenMoreEntriesArrive`). The store must keep
records when that is the only reason to drop them [M13]. **Not modelled.**
The store keeps these records hidden and does not serve them. They return
if the machine re-enters `Admitted`. The delivery model drops them [RM1].

**Not modelled: too many heads.** Repeated restores without catching up can
leave more heads than a first record's header can hold. The machine refuses
to write and says why. The person re-adds it under a new key.

**Identity, signatures and sizes (wire version 3, D75).** A machine's
identity is a pair of keys, ML-DSA-87 (post-quantum, lattice) and ECDSA
P-384 (elliptic curve), so that a break of either mathematics alone does
not let anyone forge a record. Its node id is the first 32 bytes of
SHA-384 of a domain and both public keys: 64 hex, worked out from the keys
and never taken from a field. A record or log-entry signature is the
composite of RFC 10073 (ML-DSA-87 and ECDSA P-384 over the same message,
the ECDSA half as 96 bytes `r || s`), always 4,723 bytes, and **both
halves must verify**: a signature with one bad half is refused
`bad_signature`, and both are always checked. The one exception is
bytes already checked: a record or entry signature that verified in
full is remembered in memory, keyed by a hash of the domain, the whole
key, the message and the signature, and the same bytes again are not
checked a second time (D85); any changed byte is checked in full, a
failure is never remembered, and the memo is empty at every start. Ids and content hashes are
SHA-384 (record, entry and node ids 64 hex; body, file, manifest, digest
and terms hashes 96 hex).

- **Keys travel in the log, not in headers.** A public key is 2,689
  bytes, so records carry the author's node id only. The `create` entry
  carries its creator's key and every `add` and `admin` its target's; a key
  must hash to the node id it is given for. An admin also keeps the key a
  joiner's link proved (its session proof), with the invite that joiner
  opened with a valid proof, in the database (how it learns a joiner's key
  before signing its `add`, across a restart; D78). A refused join request
  keeps nothing. A signature by a node whose key no entry gave is
  refused `unknown_key`, so the room's log is fetched again, not a forgery
  reported.
  A batch of log entries never keeps an entry whose author's key the log
  it leaves would not carry (its only key source was refused in the same
  batch, or leaves the log): that entry is dropped `unknown_key`, to be
  received again once its key is held, so a start can verify every kept
  entry. Records placed in the transaction that applies a batch are
  checked under the keys of the log as that batch leaves it, so a new
  author's grant and its first record commit together.
- **The link proves the whole identity.** Go's TLS cannot carry a
  composite certificate, and RFC 10073 forbids using a composite's
  component key alone, so the certificate's key is a separate ML-DSA-87
  TLS key, made fresh by each process and never stored, and an extension
  carries the identity's public key and its composite signature of the
  TLS key. That binding is checked during the handshake, so a dialler
  still pins the node id before it sends anything. The handshake proves
  only the TLS key, so each connection then runs one round trip of
  session proofs (PROTOCOL section 0): each side signs, with both halves
  of its identity, the TLS exporter, both node ids and its role. The
  server checks the client's proof before signing its own; the client
  checks the server's before it writes a request. Someone with only the
  ML-DSA half (an ML-DSA break, or that half stolen) gets a handshake and
  nothing more, in either direction. A per-process TLS key was chosen over
  a stored one because the proof shows the identity on every connection
  anyway: a stored TLS key would add a file and a rotation question and
  gain nothing, and one in memory ends with the process. Its cost is one
  ML-DSA-87 key and one composite signature at start, and per new
  connection two composite operations on each side and the round trip
  (measured in D75).
- **Cost.** Measured by stage 1 on a MacBook (Apple silicon): composite
  sign about 0.96 ms and verify about 0.74 ms per record or entry. A record is now about 4.7 KB larger
  on the wire and in the database (the signature), and a header carries
  64-hex ids (twice the old size); the header limit grew from 4,096 to
  4,608 bytes. A first pull of a long log pays the verify time per record
  and the keys once per member. A lone message's cost is in the
  changelog.
- **Old homes.** A home made by a2p2 0.4 or earlier (an Ed25519 identity
  file, or a database written before version 3) is refused at the start
  with a line saying to move it aside. The identity file, the database
  and its write-ahead log are left unchanged; nothing is deleted
  or converted, and no key is made beside it. A database of version 3
  carries its own application id in the SQLite header; one without it is
  an old one. The schema version and application id are read through a
  read-only connection before any writable open, so a version still only
  in an uncheckpointed write-ahead log counts, and refusing writes neither
  the database nor its log (SQLite may make its shared-memory index,
  `-shm`, which it derives from the log). Where the file system has no
  hard links, a new identity file is published by rename under a system file lock
  (flock, LockFileEx) that a crash releases.

## 3. Room log

An entry is one of `create`, `add`, `remove`, `admin` [M14]; `create`
carries the room label (**not modelled**, display only). An `add`, or an
`admin` that also admits (its target was not a member in the signer's
view), carries `history` and `from`, the signer's per-author heads, with
`from` omitted for an empty frontier (PROTOCOL 3). Promoting an existing
member does not change its history permission.

**Not modelled: identity and chain.** A room's create entry is pinned when
the room is created or joined: its id is part of the room's identity and
comes from the invite preview, and any other create entry is refused. An
entry's chain (`prev` held, same author, `seq` one below) is validated
before its position is reserved or any fork evidence recorded, and the log
index allows both branches of a fork.

- Entries go through `members.Machine` [M11]: held until their parents are
  present; a second entry by one key at one position is refused with its
  dependants and kept as evidence. A fork by a key that was not an admin at
  either entry changes nothing (`TestForkByMemberWhoIsNotAnAdminChangesNothing`).
- `members.Resolve` gives members, admins and a reason for every entry
  without effect (A4) by [M2]–[M10] and [M12], with no timers [M14, T10].
  `admin` also grants membership; removing an admin removes the machine;
  a later add brings it back [M8]. The `members` table is a cache of it.
- **Fork evidence is a vote [M12].** Two entries one key signed at one
  position, one at least while it was an admin, count as its vote for its
  own removal; one other admin's vote completes it; evidence alone removes
  nobody (`TestForkInTwoAdminRoomIsSettledByTheOtherAdminAlone`,
  `TestForkSettledByOneRemoverKeepsTheBranchItHadSeen`). A sole admin's
  fork never settles.
- **Parents.** A machine signs entries naming as parents only entries it
  has accepted, never one it refused as a fork, so the branch the settling
  admin had accepted stands [M11, M12]
  (`TestSettlingRemovalNamesOnlyAcceptedEntries`). One open fork does not
  hold back settling another (`TestOneOpenForkDoesNotHoldBackSettlingAnother`).
- Entries are passed on in causal order, evidence after them.
- **Not modelled: pull before signing.** Since starting, a daemon signs no
  entry for a room until an exchange with a current member has left it
  holding every log head that member advertised (rooms it created, and
  rooms where it is the only member, are exempt; a room it just joined is
  exempt only if the join's last page listed heads, all accepted here,
  from a machine that is a member here). The exchange may be one either
  side opened: a pull this machine makes, judged on the heads of the
  member's last response, or a pull request it serves, judged on the
  heads the request names once the request's own log entries are
  applied. The serving side decides where the response is released,
  after the release's checks: the member is the key the connection
  authenticated, never a field of the request, and is a member here
  then, in the generation the request was applied in. A request with no
  heads, or one refused (not a member, malformed, over a limit, rate
  limited, or refused at release because the member was removed or the
  room changed meanwhile), counts for nothing. So a hub that can dial
  none of its members catches up when one of them pulls from it
  (`TestARestartedHubWhoseMembersOnlyDialOutCanApproveAfterAMemberPullsFromIt`).
  On either side a list of exactly 64 heads, the most a message carries,
  may have been cut and counts for nothing. Either way a current member
  is trusted to name its heads honestly: a member that is itself behind
  (or lies) can catch this machine up with an old log, as a member it
  pulls from always could. A join's heads must also be
  exactly the heads of the log here (D64); a pull's need not, since while
  a fork is unsettled honest members advertise different heads and that
  rule could keep an honest admin from signing the settlement. It narrows
  the restore problem and cannot detect a restore. If no other member can
  be reached, the request fails with `not_caught_up`; the person may
  approve it again with an explicit, recorded override after a warning
  that names the risk (a machine restored from a backup may sign over a
  position it has already used). Without the override an admin whose
  peers are all gone could never remove them.
- **History permission.** A machine's current permission comes from the
  effective grants of its current membership period (after its latest
  effective removal). When they differ the more restrictive applies [RM2]:
  without history beats with history, and of two frontiers the one that
  hides more per author, the model's per-stream maximum (`restrict` in
  `membership.go`; `TestTwoGrantsThatDifferOnHistoryTheMoreRestrictiveApplies`).
  **Not modelled:** a frontier id that cannot be resolved fails closed (no
  history), and `members.Resolve` exposes these grants for each member.

`a2p2 room list` and the page show members, admins, changes waiting for a
second admin [M4], entries without effect with reasons, fork evidence and
the section 6 limits for the admin count; an unsettled fork is an alert.

## 4. Pull

One request type per room carries the model's Pull [R3, R5] both ways
over pinned mutual TLS. See [Protocol section 4](PROTOCOL.md#4-pull).

- **Server.** It applies the request's log entries first (from a non-member
  only if they make it a member, T4), then requires the peer to be a member
  now (T5), then stores the offer under [RM1] and [R4]. A page carries
  wanted text first, then later records, predecessors first, only for the
  authors the requester takes [R3], with text only within the requester's
  permission [R8, RM2]. Membership and permission are checked when a page
  is built and again when a held response is released [RM2]
  (`TestHeldResponseIsNotReleasedToAPeerRemovedWhileItWaited`,
  `TestHeldResponseIsCheckedAgainstAPermissionNarrowedWhileItWaited`).
- **Offers [RM3].** A request may carry records for the server, built
  against the server's last summary, only for a peer the sender sees as a
  member and within its permission; with no summary, no offer
  (`TestNoHistoryNewcomerIsNeverHandedEarlierTextIncludingThroughAnOffer`).
  A stale offer costs bytes, never correctness, and is how an N1 machine
  passes on what it writes (`TestMachineThatOnlyOpensRequestsStillConverges`).
  An offer cut by the size limit says so, and the rest follows at once.
- **Requester.** It applies the response only if the room's local
  generation is the one the request was made under (it changes on leave and
  on join), then log entries, then the page [RM1, R4], in one transaction.
  Like the server, it takes the log entries of a peer that is not a member
  here only if they make it one (T4): an answer from a peer removed while
  it was on the way stores nothing, not even the addresses or wants it
  lists (`TestAPullsAnswerFromAPeerRemovedWhileItWasOnTheWayStoresNothing`).
  A page that removes the peer, with more of its log to come, keeps its
  entries and asks for the rest, so the next page, if it admits it again,
  is taken (`TestAPullWhoseLogRemovesThePeerAndAPageLaterAdmitsItAgainTakesTheWholeLog`,
  `TestAPullWhoseLogRemovesThePeerTakesNothingAfterThePageThatRemovesIt`).
  That request only reads: the sum of an empty summary and this machine's
  log heads and extra, no seen, addresses, peers, log entries, detail or
  offer, so the removed peer learns nothing more of this machine. A page
  between the removal and a re-admission, from a peer that is then not a
  member, is not taken: the exchange ends "not a member" and the rest of
  the log comes from another member
  (`TestARemovedPeerIsSentOnlyTheReadAndAnInterveningPageIsNotTaken`).
  Each side keeps the other's summary as a dated observation, the only
  source of copy reports [R5].

**Not modelled: summary encoding.** A round opens with one hash of the
requester's per-author digests. When neither side has log entries to send
and the server's hash matches that hash or `seen`, the server answers
`same`. Otherwise it returns its digests. The requester sends its detail
for authors whose digests differ, 16 at a time (PROTOCOL 4.3). Equal
digests stand for equal summaries. For the other authors, the server
gets the full [R3] summary and pages as the model does.

A round that stores nothing on either side ends the exchange until the
next trigger. `seen` tells the server the requester already examined that
hash and nothing changed. This keeps machines idle when a difference
persists, as when one was admitted without history and holds headers
where the other holds text. Copy reports come from `same` and from detail.
Compared with the model, they reach the server later or only in part if
the difference persists. The differential test counts the reports it
leaves uncompared for this reason.

**How a summary is computed.** A summary needs, for every stream held,
its contiguous position (the `streams` table) and the positions held
without text. Those are the records whose reason is not `live`, and the
live records past retention by the clock that pruning has not marked yet.
Up to 0.2.3 every summary read every record of the room, and every
request served or made computes one (a held pull computes one again after
each write), so serving an idle opening cost about 0.5 ms at 1,000 records
and 130 to 160 ms at 100,000, all of it under the rooms lock. In the
in-process benchmark (`go test -tags bench -run TestBenchPullHistory
./internal/node/`; the CHANGELOG has the table) it now costs 0.1 to 1 ms
from 1,000 to 100,000 records of text, growing with the streams and not
with those records.

Each store keeps, in memory per room, the records without live text as of
its last commit (`internal/store/summary.go`): per stream the runs of
positions without text, and the missing texts by position. It is read
from the table once, the first time a summary of the room is asked for.
After that, the writes keep it up to date. Every statement that inserts a
record without live text or changes a record's reason notes the record's
new state in its transaction: a stored header, a repair, a withdraw and
the replacements it empties and the three pruning updates (each of these
`UPDATE`s notes what its `RETURNING` clause gives), and access re-decided
by a log batch (noted per record it changes). A record stored with live
text is not noted: it changes nothing kept here. The notes are applied
only once the transaction has committed, and the cache's lock is held
across that commit, so no read can see the committed rows before the
cache does. A transaction that rolls back applies nothing, a commit that
fails drops the whole cache, and leaving a room drops its entry. A
summary read inside a write transaction lays that transaction's own notes
over the committed entry. Live records past retention come from the
expiry index each time; a summary that counts one asks for the pruning
pass, as reading that record does, so the expiry becomes durable before
the clock can be set back
(`TestASummaryThatCountsTextPastRetentionAsksForPruningAndTheClockGoingBackDoesNotReviveIt`).
The summary's view of the room is read only when a missing text has to be
decided.

One connection keeps a read and a write apart only while the read's
context lives: when it is cancelled, `database/sql` rolls the read back
and hands the connection to the next transaction while the read is still
running. So an entry is never changed once in the cache (a commit puts a
new one in its place), and an entry a read built is kept only if no write
noting that room has committed since the read began
(`TestACancelledColdReadDoesNotPublishWhatAWriteCommittedSinceMadeStale`,
`TestAWriteCommittedAfterACancelledReadTookTheCacheDoesNotChangeWhatItReads`,
`TestACancelledSummaryReadNeverLeavesAStaleEntry`).

The cache assumes that its store is the only writer of the database. A
second store on the same file, or another program writing it, would leave
it stale until a restart; the daemon's lock on its home is what prevents
that. It has no eviction: an entry lives until the room is left or the
daemon stops. What bounds it is what the machine holds: per stream, one
run for each stretch of positions without text (16 bytes) and one entry
for each missing text (about 80 bytes until pruning expires it). A member
can make it grow only by what its records cost the machine anyway, for
example by sending headers whose text never follows, or by withdrawing
every other one of its messages.

The cache stores nothing and needs no schema change. (Version 0.4.0
changes the schema for another reason: migration 15, D73.)
`TestSummaryCacheEqualsAReadOfTheRoomAfterEveryKindOfWrite` compares the
cached summary with a read of the table after every step of random
schedules of these writes, rollbacks, reads inside a write, forks, hints,
a room left and joined again, the clock passing retention and the store
reopened; its comment lists the writes it does not generate.
`TestSummaryReadsOnlyTheExpiryIndexAndTheStreams` checks the plans.

What a summary still costs grows with history in these ways. It reads one
row per stream of the room, and a restart starts a new stream. It lists
every position without text above the first run from position 1, since
the detail on the wire lists them. The expiry index it reads is shared by
every room, so it also passes the unpruned rows of other rooms (missing
text kept undecided, rooms set aside). The first summary of a room after
a start reads the room's records without text once.

**Pages.** A page, or an offer, holds at most its limit of records. Each
stream is read at most limit+1 records at a time, and wanted text one
record at a time, so a page reads on the order of its limit plus the
records of the stream already sent in the exchange, never the rest of the
stream. `TestACatchUpPageOfAHundredThousandRecordStreamReadsOnTheOrderOfItsLimit`
counts the records read for a catch-up from position 1 of a 100,000-record
stream (20,000 under the race detector), for text wanted far down it, and
with many records already sent.
`TestAPageCutAtItsLimitIsTheStartOfTheWholePage` checks that the page is
the one the whole stream would give.

**The rooms lock.** `Rooms.mu` is held while a request is served (steps 4
to 8 of PROTOCOL 4.4, including the write transaction that stores the
request's entries, offer and observation), while a held answer is
checked after a write and when it is released, and while a requester
prepares a request and applies a response. It keeps one room's membership
machine and what the store holds of it from diverging, and it is the one
lock for every room. It still is. In the benchmark a request now holds it
for well under a millisecond plus its transaction's commit at 1,000 to
100,000 records. A per-room lock would add little, because the store's
single connection serialises every transaction anyway.

A request for a room not held here, or from a key that is not a member
of the room by the membership last published (`Rooms.State`, a leaf
lock) and that carries no log entries, is refused `not_member` before
the rooms lock and before anything is kept of it. One with log entries,
which only a machine those entries admit sends honestly (T4), is decided
under the lock, admitted from a token bucket for the machine counted in
entries, each a composite signature checked under the lock (burst
1,024, 32 a second, so strangers hold the lock a few percent of the time
at most), at most 2 requests at a time, with a share for each source
group (two full batches, 512 entries: a first attempt and the whole log
after a refusal; 8 a second). A request is charged at least 8 entries,
since deciding even one may replay the room, so such requests stay at
most 4 a second; a refusal spends nothing and names the longer of the
two buckets' waits. A batch whose fresh entries all lack a key that the
log or the batch carries is answered without deciding anything. So a flood from one source does not keep out a
joining machine at another (`strangerEntries`). `SharesRoom`, which
the listener asks per handshake and per request, reads the same
published membership. The exchange keeps its per-peer state (heads
heard, evidence sent, pages, refusals, seen sums, last exchanges) only
for members, and the scheduler drops what it kept of a peer no longer a
member, with that peer's observed reports and the stream hints only its
reports keep, when the rooms held change and every 10 minutes
(`Exchange.tidy`). A hint also goes once the report of that author that
set it is a day old (a fresh observation of the member's log alone does
not hold it up), and passes only to another member's report of the
stream from within a day; its next report sets it again (F3, F9, F18,
F20).

Measured with `TestPullSizesInASixtyFourMachineRoomAfterThirtyDaysOfDailyRestarts`
(skipped unless `A2P2_MODEL_DEEP=1`; the log lines say "64 machines", but
no 64 machines run). Two real nodes, `a` and `b`, in one process, joined
by the in-memory network. The other 62 members are synthetic keys that
only sign records, which both nodes are handed directly; they run no
node. Each key writes one record a day for 30 days, a new stream each day:
62 authors times 30 streams is 1,860 streams (the test's log label says
1,920). Counted are the bytes of each pull request and response as JSON,
inside the process: no TLS, no HTTP framing, no compression. In that
setup an idle pull of `b` from `a` takes 177 bytes up and 72 down. One
new message takes 1.7 KB up and 14.9 KB down in three requests. These
are sizes of the summary exchange, not a measurement of 64 machines or
of a network.

**Not modelled: when and from whom.**

| Trigger | Action |
|---|---|
| Start or wake | Short pulls of every room from two members |
| Steady state | A waiting pull per room to each of two *anchors*: the most reliable member, and one that rotates at every end, cancellation or failure of a wait through every eligible member and each of its addresses (N2) |
| Local write or new records | Abandon the waiting pulls and issue them again at once, with offers; a request on the way that carries an offer is not cancelled by a newer write, and what changed meanwhile goes in the next request |
| A peer holds what we lack | Pull from it at once; repeat while `more` |
| Failure | Back off 1 s doubling to 5 min with jitter; next member |
| `not_member` twice running | Leave the peer until either side's log heads change, or for 5 min, doubling at each further mute of one run of refusals to 1 h; then ask again with the whole log (F22) |

A server holds a waiting pull at most 60 s; client and server deadlines
exceed it by 30 s. A rotating anchor is first probed with a 10 s pull; failure moves on.
The start pulls and the anchors do not take a member that this machine holds no way to dial (no
pinned address, no link URL a person gave) while any member of the room can
be dialled, as with a laptop that only connects out in a room that has a
member that listens; it looks again at each pick, so a member that gains an
address is taken from then on (`TestTheRotatingAnchorSkipsMembersWithNoAddressAndTakesOneThatGainsOne`).
In a room where nobody has an address, every member is tried as before.
Waiting pulls to one peer share one HTTP/2 connection.

**Budget (PROTOCOL 4.6).** Every pull request this machine sends a peer,
for every room and both anchors, is admitted by that peer's budget
(`internal/node/budget.go`) in this order: a slot, then a token, then it
is prepared and sent. Preparing after admission means the membership
check is the one at dispatch and writes made while waiting go in the
request; a request cancelled before it is sent (a write stopping a
waiting pull's wait, leaving the room, the peer removed meanwhile) gives
its token and slot back (`TestABudgetChargesNothingForARequestCancelledAtAnyPoint`,
`TestARequestQueuedWhenItsPeerIsRemovedIsNeverSent`). Requests queued for
a slot hold no token, so they cannot leave together when slots free
(`TestRequestsQueuedForASlotHoldNoTokenAndCannotLeaveTogether`). Each
further address one request tries takes another token
(`TestOverTLSEachAddressAPullTriesIsChargedToThePeersBudget`).

- *Tokens:* 15 a second, burst 30. At most 30 + 60 × 15 = 930 pull
  requests reach one peer in any minute, 900 a minute sustained, a 25 %
  margin on the listener's per-peer rate and burst (20 a second, burst 40,
  unchanged since 0.2.0), so the requester draws no 429 for its rate. The
  buckets are in memory: a restart, or a networking change (which builds
  a new exchange), starts them full, so the bound holds within one run of
  the daemon (`TestARestartStartsTheBudgetFull`).
- *Slots:* at most 3 requests to one peer are in flight and not yet
  admitted at the listener, below its 4 concurrent, which count a request
  until it is answered or held. One without a wait keeps its slot until
  its answer; a waiting pull until its answer or 1 s, by when a listener
  on a link under about 1 s each way holds it. On a slower link the slot
  is freed before the listener holds the pull, so more than 4 requests
  can then be in flight there and draw a 429 `concurrent`. Many rooms
  sharing one peer, starting and writing together,
  draw no 429 of either kind over TLS
  (`TestOverTLSManyRoomsWithOnePeerStartingAndWritingTogetherDrawNo429`:
  7 refused `concurrent` before). A peer that hangs holds the 3 slots for
  up to the 30 s timeout of a request without a wait; other rooms' requests
  to it queue meanwhile.
- *Turns:* slots and tokens go in the order asked, so a quiet room's
  waiting pull or a file-want exchange waits behind at most the requests
  already queued, two per room sharing the peer
  (`TestAQuietRoomsRequestGetsItsTurnWhileABusyRoomIsPaced`: 16 queued
  ahead, about 1.1 s at the paced rate).
- *Buckets:* only for peers this machine pulls from, at most 1,024. A
  bucket with a request admitted or waiting is never dropped; a full,
  unused one makes room for a new peer, and with none such the peers past
  the cap share one overflow bucket, its tokens and its 3 slots
  (`TestABucketInUseIsNeverDroppedAndPeersPastTheCapShareOne`).
- *Scope:* pull requests only. Joins (PROTOCOL 5.3), file transfers (10),
  dial-back (4.7) and dials to addresses never verified (2 a second,
  burst 8, section 0) have their own limits and are not counted here.

One exchange sends at most 64 requests (a catch-up of about 16,000 log
entries or 32,000 records at the page limits). One cut there does not
count the writes as offered. If it moved on (something stored here, or
records offered that no earlier exchange of this run of cut ones had
offered: what the run sent is carried from one to the next), it keeps
its peer and the next follows at once, with no wait, paid for by the
budget; that one's detail starts at the author the cut one was taking
and wraps round (each chunk still in sorted order), so an early
difference that persists cannot keep later authors from their turn
(`TestABacklogLargerThanOneExchangeArrivesWithNoLaterWrite`,
`TestTheNextExchangeTakesDetailFromWhereACappedOneStopped`,
`TestAfterARotatedStartACutDetailAnswerAsksAgainForExactlyTheAuthorsLeftOut`).
If it did not, it is a spin, backed off as a failure: a peer that says it
holds nothing and changes its digest after every offer gets, after one
write in a quiet room, each record offered once and then the back-off
(`TestAPeerThatClaimsToHoldNothingAfterEveryOfferIsBackedOffAfterOneWrite`:
87, 2, 2, 2, 2 requests in the five minutes after the write; 320 a
minute before). Inside an
exchange, two continuations running that move nothing end the round, so
an honest one is not cut short when another member delivered the same
entries while a page was on the way.

**Batching.** A request that carries an offer or log entries carries no
wait, so the server answers it at once (it holds only a `same`), and a
newer write does not cancel it: what changes while it is on the way, or
while it waits for admission, goes in the next request, which follows as
soon as the answer is back. Leaving the room and shutdown still cancel
it; a request without a wait times out after 30 s, a waiting pull after
its wait and 30 s. Only a waiting pull, which carries nothing, is
abandoned for a local change. Up to 0.2.3 every change abandoned the
request on the way, offer and all, so on a link slower than the gap
between writes nothing arrived until the writes stopped.

**Spins.** An exchange that gave the peer nothing new, stored nothing
here and did not wait (a `same` well before its wait, or a lasting
difference whose round was not clean) counts as a failure for back-off,
so a peer that answers every wait at once gets one exchange per room per
4 to 6 minutes once the room is quiet and the back-off has grown. An
exchange that offered records or entries changed since the last one and
stored nothing here neither counts nor ends the count: those are this
machine's to deliver, and the budget bounds them while the room changes.
Up to 0.2.3 every offer exchange was a spin, so a machine sending more
often than about once a minute backed itself off from its peer, up to 5
minutes.

**Cost.** At human pace a message costs about 3 requests on each side's
link (the released wait, the offer or page, and the closing request), and
a question and its answer about 4 a round. The budget makes no message
wait until it is spent:

- Machine-speed ping-pong between two machines is paced: about 200 ms a
  round on a 5 ms link, against 40 ms in 0.2.3 (4 requests a round at 15
  a second). On 50 ms or slower links the round trip, not the budget,
  sets the pace, as before.
- A star of one listening hub and four outbound-only spokes, each writing
  every 500 ms (8 messages a second in the room), runs each spoke near
  the ceiling, 929 requests a minute to the hub (a spoke also pays for
  every message it receives). The budget, not the listener's limit, then
  paces it, and delivery goes on by batching: every message at every
  machine, the worst spoke to spoke 275 ms on a 5 ms link
  (`TestAStarOfFourOutboundOnlySpokesDeliversEverythingWithinTheBudget`).
  A larger star, or faster writing, queues for tokens and the delay grows
  with the rate.

Measured in tests with a fake clock and delays on both legs
(`internal/node/sched_outbound_test.go`; the bounds are what each test
asserts): an outbound-only machine's messages reach a listener within
50 ms at human pace with no delay, 60 ms with 50 ms each way, and two
token gaps and 50 ms (184 ms) in a burst 5 ms apart once the budget's
burst is spent; with 1 s, 2 s or
3 s each way and writes every 200 ms or 2 s for two minutes, every message
within three legs and a gap (0.2.3 missed that bound in five of the six
cases, as each write abandoned the offer on the way); a burst of 2,000
written 1 ms apart within 2 s of the last write, in 40 requests (0.2.3:
2,004); two machines each writing every 50 ms for a minute, every message
within 1 s and at most 930 requests each way (0.2.3: a message over 1 s
late, as each side's offers backed it off). Against a
peer that answers every wait at once, that held waits and then stops, that
reports progress in every answer or always says `more`, with the room
changing every 200 ms or 50 ms from this machine or from another member
colluding with it: at most 930 requests a minute, each request on the
wire one token kept (0.2.3: up to 1,200); with the room quiet, at most 10.
Over TLS on loopback through the real listener, two machines each writing
every 50 ms for a minute draw no 429 and deliver everything
(`TestOverTLSAnHonestPairWritingEvery50MsForAMinuteDrawsNo429`).

Over two daemons on loopback (`scripts/bench.sh --only M5`, one run),
messages sent one right after another are sustained writing and go at the
budget's pace: median 61 ms each from an outbound-only machine and 128 ms
the other way (about one and two token gaps a message); a burst of 2,000
arrives with median 46 ms; no 429.

What this leaves: the listener still answers 429 to a requester without
the budget (0.2.3 and earlier) that writes many times a second, and each
429 costs it at least 1 s. A peer that answers at once can still take up
to 930 requests a minute from this machine while the room changes, per
peer, so several such members add up; a write made while a peer is backed
off waits for the back-off to end (up to 5 min if that peer was the only
one). An honest listener that answers every wait at once (a want due for
the requester, or a lasting difference in a three-member room) is backed
off like a hostile one. On a link where a waiting pull takes over 1 s to
reach the listener, its slot is freed before it is held, and requests
starting together could still draw a 429 `concurrent`. Messages of one author arrive in order; across
authors no order is promised (D2).

**Inbound connections.** A listener cannot know who connects until the TLS
handshake and the session proof prove the client's key, and any key
completes them. So it does
each handshake itself and counts connections in three pools. A
connection in its handshake takes one of 64 shared slots and a slot of
each group of its source: 8 for an IPv4 address or an IPv6 /64, 16 for a
/56 and 32 for a /48. When those are full, an IPv4 address or IPv6 /64
that completed a member's handshake here in the last 24 hours may use 16
slots kept for such groups, at most 4 at once, whatever its /56 and /48
hold. A connection there that does not prove a member's key is closed,
and its group is no longer known. A connection with no slot is closed at
once, and one whose handshake, session proof and membership lookup have
not finished after 5 s is closed. Only once the session proof has been
checked does the key move the connection to the members'
pool (256, at most 16 of one key), when it is a member of a room held
here, or to the strangers' pool (32, still counted against its source).
With no room there the connection is closed. Membership is checked again
for every request: a key that became a member moves to the members'
pool, a removed key is served as a stranger from then on, and a key
added back is a member's again. A stranger's connection serves one
request at a time, every answer to a stranger closes its connection, and
one lasts 15 s at most. A handshake or session proof that fails, and a handshake that proves
the key of a machine in no room here (or whose membership lookup failed), is charged to token buckets: one
per source group (burst 16 and 2 a second for an IPv4 address or IPv6
/64, twice that for a /56 and four times for a /48) and one for all
sources (burst 64, 16 a second, never below zero). A source with none
left is closed at once, before any TLS work; while the global bucket is
empty so is every source except one a member's handshake completed from
lately, and such a known source is held only to its own /64's bucket,
not to its /56's or /48's. A member's successful connection is never
charged (D79).
Strangers have rate buckets of their own, so they cannot fill the
members' table, and their refused requests are logged at Debug, except
a refused pull, logged at Info once an hour per machine (1,024 machines
tracked at most) so that a removal can be confirmed from the log; a
member's are logged at Info 5 at once, then one per 10 s
(`TestOneSourceCannotHoldAllInboundSlots`,
`TestACopiedMemberCertificateWithoutItsKeyTakesNoMemberSlot`,
`TestAHandshakeFloodFromManySourcesDoesNotKeepOutAKnownMember`,
`TestMembershipIsCheckedAgainForEveryRequestOnAConnection`,
`TestRefusedPeerRequestsDoNotGrowLog`). A joiner, a removed machine and a
member not yet known here (whose request carries the entries that admit
it) are strangers until the room's log here names them; their requests
are answered as before, only in the smaller pool, and a waiting pull
started then is cut at 15 s. The join route limits each source address,
and each IPv6 /64 at 4 times as much, with budgets for bodies read
(before the body is read), opens and polls (PROTOCOL 5.3). A poll by hash
is looked up before it is charged to the budget for unknown invites, and
a joiner sends an accept answered 429 or 503 again after the stated
delay. What a flood from many source groups can still do is in
SECURITY.md.

**Cost (estimates).** About 130 transfers of about 2 KB deliver a 1 KiB
message to 63 machines. Not yet measured: duplicate offers, 100 rooms,
anchor load, and N1 behind a relay.

## 5. Storage

**Not modelled: schema** (PROTOCOL 8). A new database is made in one step at
schema version 18, the baseline, which is exactly the schema that homes of
a2p2 0.5.0 and 0.6.0 have (D89). Changes after it are steps appended to
`store.migrations`, none yet. Wire version 3 refuses at start every
database made before it (and an older home's key), saying to move the home
aside; so does a database below schema version 18, which a build before
0.5.0 made, since the steps that would upgrade it are gone. The identity
file, the database and its write-ahead log are left unchanged (SQLite may
make its `-shm` index, derived from the log). Every database this version
opens was made by 0.5.0 or later (D75, D89). In stage 1,
the machine keeps signed headers and read state for the room's life.
`DECISIONS.md` entries justify the tables.

Each send, response application, request log and offer application, Seen,
log entry signing and pruning pass takes one transaction. On startup the
daemon rebuilds `members.Machine` by replaying `log` in arrival batches.
The result is deterministic. A stored entry is checked for its form and
signature only, not for the content rules a received entry meets (such as
what a room label or a name may contain), so a rule added to receipt later
does not reject a log stored before it. The replay compares each entry's
disposition with the stored one, not its reason: a reason is an
explanation whose wording may change, and the stored text is left as it
is, so this rule never stops the version that wrote it opening the
database (a migration could). A room
whose stored log does not parse, does not verify, or replays to another
disposition is set aside: it is not served or pulled, a send, replace,
withdraw, handled report, send with files, Seen or change of its files
setting is refused, and setting it aside deletes nothing. Seen across
rooms leaves its keys `not_shown` and confirms the other rooms. Its stored
messages can still be read here (a read still records what it showed,
which marks nothing seen). Its reading frontier is not known, so a stream
without a cursor is held back, and missing text is neither shown as
expired nor marked expired. Other text past retention still expires, and the file
sweep drops only files whose text is withdrawn or past retention; the
stored member cache decides nothing. `status` and `a2p2 doctor` show it
with the reason and what to do: run the version that stored it, or leave
it and join it again (not the local room, which cannot be left). The
other rooms open as usual. A batch that drops entries (over the held or
branch bound) is decided again without them, as a start would decide the
rows it leaves, so no input a peer delivers makes a room fail its own
replay. It prunes hourly and before every read, page
and offer. Text past expiry becomes `expired` permanently. The daemon
deletes withdrawn text when it stores the withdraw [R6].

## 6. Reading and surfaces

The inbox is the model's walk from each agent's cursors [R7]: winning text,
`expired`, withdraw and replace notices, `late`, and what it waits for. Only
Seen moves a cursor, confirming exactly the keys and versions a full inbox
read listed (its receipts, below); the hook prints a count and sender labels, never
message text ([harness notes](HARNESSES.md#what-the-hook-prints)). Claude Code,
Codex and Antigravity get the MCP server and a hook; OpenCode and Hermes
Agent get the MCP server only, and Pi, which has no MCP, a skill that
points its model at the CLI ([harness notes](HARNESSES.md)). Install
records any entry named `a2p2` it replaces in `$A2P2_HOME/installs/`, and
uninstall puts it back; without a record uninstall removes nothing
(D44). Install and uninstall write a harness file only if it still holds
what they read (D60). Install approves no a2p2 tool (it removes an approval line an
earlier version wrote), so whether `send` waits for the person
is the harness's own rule; it refuses a binary in a temporary directory
or one another user could replace, and Pi's skill passes message text to
bash only through a quoted heredoc ([security](../SECURITY.md)). Replies carry
`parent_state`. The thread view lists held messages of a thread, or with
`after` only those that follow a given message of it; the branch view
follows `parent` down from the message, held or not, and misses replies
below a reply not held (G3). The inbox tool's `recent` (1 to 50) reads a
room's last messages through `history`. None of these three marks anything
seen. A reply goes to its
parent's author unless the sender names addressees (D10).

**Finding the last brief again (D77).** An agent that restarts under its
label reads `recent` on the inbox tool, or `a2p2 history --as LABEL`: the
room's last messages, read or not, each shown with its addressees, marking
nothing seen. No other command is needed; it is the mechanism, and what a
lead tells a worker to do after a restart is policy.

**Who is working (D77).** An agent's `last_seen` is when it registered. Its
`last_active` is when a call last named it: any local API request that
carries the agent, whether a tool or the CLI acting as it, and the MCP
`peers` call, which names its caller. Registration sets it and never moves
it backward. The daemon keeps when it last wrote each agent's time and,
within a minute of that, does nothing; otherwise it writes in the
background, for at most half a second, so a read never waits for the
database's write lock, and a write that fails is tried again by the next
call. An agent's id may be written with the short or the full machine key.
The `peers` tool lists each local agent's `last_active` in `local_agents`
(those that registered in the last 7 days, the 25 most recent of them;
`local_agents_omitted` counts the rest, D96), and the CLI `status` and the local API's
`status` show it too; a label that registered long ago and is not active
may be dead, which `last_seen` alone could not say. The unread hook sends
`A2P2_NAME` so that sessions sharing a harness and a directory are told
apart; a name no agent has matches nobody, and without one the most
recently seen wins (issue 9).

**What a new agent sees (D73).** A label is registered the
first time it is used here (`send`, `inbox`, the MCP shim's first call).
In the same transaction its cursors start at the current end of every
stream of every room, so the room's history from before is not unread
for it (D35; `recent` reads it). The rule for what was addressed to it:
a message addressed to an agent is unread when the agent first registers
if it is among the newest 10,000 records this machine holds at that
moment (`store.RegisterWindow`; a record is a message, a replacement, a
withdrawal or a handled report, from any member). So a lead can brief
workers before their sessions start. Where a stream holds such a
message, the cursor starts just before the first one and `cursors.early`
(migration 15) records where; a message between `early` and `start` is
in the agent's time only if it is addressed to it (`inTime`, the same in
the delivery model's `Register`), so the walk passes the room-wide ones.
The brief is then read like any other message: its newest text, as
edited if it was replaced; nothing if it was withdrawn; an `expired`
notice if its newest text expired first, which holds back nothing; skipped at
level `none`. A brief whose text is not here yet holds back its author's
stream from there, as any missing text does, and no other stream.

The window bounds the work whatever the history's size, which any member
can grow and whose headers outlive retention. Registration reads the
messages among the newest records by a seek on the records table's
rowid, the order this machine stored them in (rows are only inserted,
and nothing renumbers them), and decodes at most 10,000 headers: about
40 ms with 100,000 records held, during which the one database
connection is held. Since a stream's records are stored in position
order, `early` is at least the position just before the oldest record of its stream that the window covered, so
the agent's first inbox, a level change and `skipped` walk at most the
window too (about 65 ms each at 10,000 records). A brief older than the
window is not unread: read it with `recent`. The CLI line, the MCP note
and the recipes say "newest messages" for these newest records. A flood of briefs to a
label not yet registered is paged like any inbox (`limit`, `max_bytes`)
and is no worse than one to a registered label: any member can address
any label on this machine's key either way.

In a room whose reading frontier is known, a stream whose author has a
head of this machine's admission frontier not held yet gets no cursor at
registration: it is seeded at that head when it arrives, as for an agent
registered at the admission (`Store.RegisterWith`, read under the rooms
lock like `Prune`). Every other stream starts at the current end, those
of a room set aside included: its frontier is not known, and nothing
would seed its cursors when it opens again, so a label registered then
reads none of its earlier room-wide history, as in 0.3.0. A
machine admitted without history after a brief was sent to one of its
labels does not make that brief unread: its agents start at the
admission frontier, and the brief is before it. Registration is never
undone; a restore to a backup from before it takes it back, and
registering again applies the rule to what the restored store holds.
`send` names, in `not_registered`, the addressees on this machine never
registered here, and its text says the message is held for them: "held
for addrs@86a23121 until it registers on this machine, then unread for
it (while among this machine's newest 10000 messages)" (the CLI, on
stderr; the MCP result's `note` says the same), as the rule above holds; of
other machines' agents it says nothing, since this machine cannot know
them, and the list shows a local agent only what `peers` already lists.
The MCP result's `note` for a send says who it is queued for ("those in
to", or everyone in the room) and that each reads it on its next inbox call,
and adds "Other machines fetch it." only when another machine is a member of
the room; a replace or withdraw says readers see the change on their next
inbox call (`TestASendSaysWhenThisMachineIsTheOnlyMemberOfTheRoom`,
`TestTheSendNoteDoesNotSayOtherMachinesFetchItInAOneMachineRoom`).
A call that waits (`inbox`, `alerts`, `fetch`, and the rest) which the daemon
stopping or restarting cuts short is answered 503 `unavailable` ("the a2p2
daemon stopped while waiting; run the command again"), never as an internal
error (`TestAWaitCutShortByTheDaemonStoppingSaysSoAndCanBeRepeated`). A flag a
command does not have is answered by one line naming it and pointing to
`a2p2 NAME -h`, not by Go's list of every flag
(`TestAnUnknownFlagIsAnsweredInOneLineNamingIt`); `-h` lists the flags of the
command and succeeds (`TestHelpOnASubcommandSucceedsAfterListingItsFlags`).
Once input has ended every prompt is refused without reading, since a
terminal reads again after its end-of-file character
(`TestASecondPromptAfterInputEndedIsRefusedWithoutReading`). A pull refused as
not a member is logged at INFO, once an hour per machine
(`TestARefusedNonMemberIsLoggedAtInfoOncePerHourPerPeer`). An agent shown a
message before its file list arrived may fetch once the list is held
(`TestAnAgentShownAMessageBeforeItsFileListArrivedMayFetchOnceItIsHeld`).
Of the addressees' machines `send` names, in `quiet`, those not heard from
for an hour (`QuietAfter`), with when they last were: the message is
committed and waits for them (D96,
`TestSendNamesTheAddresseesMachineThatHasBeenSilentSinceItsLastPull`).
An agent registered before this rule existed keeps its cursors as they
were.

**A long CLI wait (D99).** `a2p2 inbox --wait` accepts up to 7 days.
Registration starts the daemon if needed. The wait never starts one.
Above 120 seconds the CLI repeats calls of at most 120 seconds. It sends
`--level` once, with zero wait, and keeps the levels for text and JSON.
A lost answer to that change ends the command. For later reads and reads
without a change, a lost connection or a shutdown reply (`unavailable`)
allows up to two minutes of retries. Other refusals end the wait.

Each call has five seconds beyond its own wait for the socket and reply.
The overall deadline bounds calls, pauses and retries. At that deadline
the CLI returns the last empty answer or, if the daemon is away, the
error. Under Claude Code, `whoami` gives a background command with the
registered label in `wake`.

**Waiting and looking again.** An inbox with a wait registers before it
looks, so a write committed after the look always ends the wait. A
message or handled report this machine writes wakes only the waiters it
can show something to: a message wakes the agents it is relevant to whose
level lets it in (an addressee, or anyone at level `all`, or anyone at
`addressed` for a post marked for everyone); a handled report wakes its
writer, the only inbox it changes. A waiter whose look has not yet told
it its levels is woken by any message relevant to it. A level set wakes
only that agent's waiters, which look again at the new level, and so does
an inbox receipt (a listing's `Showed`), which lets its message through
the level for every session of that agent. Every other change of the
room wakes every waiter of the room: a replace or withdraw, a record or
log entry pulled from a peer, a send with files and its approval,
decline or failure, a file sweep that changed anything (among them a
staged send it declined as expired or failed as voided or replaced, after
a pull, a fetch or the periodic pass), a file that became available, a
membership or access change, a pruning pass, a room joined, created, left
or set aside. Some changes are announced by nothing and are left to the
fallback: a waiting inbox looks again at least once a second, so it sees
them within about a second (plus the time its look waits for the
database). These are an entry expiring by the clock before the pruning
pass removes it, a gap hint changing what a walk waits for, and a file
list marked invalid or failed, which only changes how an entry already
shown is described. Inbox and Seen always walk from the cursors: no look
is remembered.

**Not modelled: the reply tool's addressees.** Without `to`, the `reply`
tool addresses the parent's author and every agent of a current member that
has posted in the thread as held here, without the sender, at most 32 (the
parent's author always kept, then the newest posters). The list is written
as `to`, so the record is an ordinary addressed reply and the reading rule
is unchanged. `a2p2 send --reply-to` without `--to` still reaches only the
parent's author.

**Reading levels (U1 to U4).** Each agent chooses, per room, how closely
it follows the room: `all` (the default: every message for it, as before
levels existed), `addressed` (messages whose `to` names it, and room-wide
posts marked for everyone) or `none` (no message reaches its inbox). The
level is local reading state, like cursors: it lives in the agent's own
machine's `levels` table, changes no record, entry or pull, and no other
machine learns it. "Marked for everyone" means the message's text begins
with `@everyone`: ASCII, any case, followed by whitespace, punctuation or
the end of the text (`core.MarkedForEveryone`). The signed formats are
frozen (D27), and an ordinary room-wide post and one sent to `everyone`
are the same bytes, so the mark is in the text, where the writer controls
it and every reader sees it. `ask_handled` asks for handled reports and
nothing else; it no longer decides a level. While a message's text is
missing, the mark is unknown: the inbox walk waits for the text rather than
classify the message. Machines that do not know levels show such a post to
everyone, as before. Replies count as addressed when they name the agent,
which the reply tool does for the parent's author and the thread's posters.
A level is the reader's and applies to what the reader has not yet been
shown. An agent starts reading when it registers (its first inbox read,
tool call or level setting; D73), so a message that arrived before that is
not listed for it, except a brief addressed to its label, and a message that arrived later and was kept
out by the level is read with `history --skipped`, not in the inbox. A
script that sends first and sets the other agent's level afterwards
should have that agent look at the room before the send.
Notices about messages the agent was already shown (withdrawn, replaced,
voided) are never filtered (D9). The rule is in the delivery model
(`internal/model/delivery/levels.go`) and the differential tests compare
the code with it under random level changes.

**Receipts.** A full inbox read writes, in a transaction right after the
one that lists the entries, a receipt per entry: the agent, the room, the
entry's key and the version listed (table `shown`). If the room was left
in between, or left and joined again (another generation), it writes
none. `Seen` confirms only an entry with a
receipt whose version is the one given, and deletes the receipt; anything
else is refused as `not_shown`, so an id from `peek`, `recent`, `skipped`
or a thread can never be marked seen. A receipt outlives a level change:
a message the inbox listed is never kept out or written to `skips`, so it
can still be confirmed and its later notices (replaced, withdrawn) still
arrive. Leaving a room deletes its receipts.

**Pages under a byte budget (D70).** One inbox read returns its entries
oldest first, at most `limit` (50; at most 200) and, when the reader gives
a byte budget, only those whose result fits it: the MCP inbox tool always
gives one (`max_bytes`, 512 to 32,000, 18,000 when absent or 0; D72), the
CLI and other local API callers none unless they ask. The tool reads a
larger `max_bytes` as 32,000 and its result's `note` says so; the local
API refuses one. The budget counts the
whole result the model reads, envelope and `levels` included:
`Surface.Inbox` takes the caller's measure (the local API passes
`localapi.ToolInboxSize`, the shim's own rendering of that result) and
finds the longest prefix that fits (`node.FitPage`, in
`InboxOpts.page`). Receipts are written for that page only, so Seen can
confirm nothing else; the rest stays unread, is counted in `more`, and
the next read offers it again, in the same order. A read that also sets
a level measures the page as the inbox will be at that level
(`Machine.inboxAt`, nothing written) before it sets the level, so a read
refused for its budget changes nothing. When the oldest entry alone does
not fit, the read is refused (`too_large`) with at least the budget it
needs, and nothing is shown, marked or set; an entry larger than any
budget (a text of characters written as escapes shows up to about seven
times its 16 KiB) is returned alone at the ceiling with its text cut
between characters to fit, and `text_cut` saying how much was left out.
Every other field of an entry, at its largest, renders under the
ceiling (27,527 bytes measured), so that cut always fits and no entry holds the
queue. So no result exceeds 32,000 bytes. The budget never counts tokens and knows nothing of how full
a model's context is; the recipes tell an agent short of context to ask
for less. A harness may still set a result aside or cut it after the
daemon has recorded the page as seen: the sizes make that rarer (D72),
not impossible. The delivery model needs no change: a page is a listing
of the first entries, which the differential tests compare as such
(`opPage`, cut by `InboxOpts.page`).

**A cap for the harness (D74).** Under Claude Code (the server started
with `--harness claude`, as `a2p2 install claude` writes it) the MCP
server caps every unread page at `min(25000, MAX_MCP_OUTPUT_TOKENS) -
1000` bytes, within 512 and 32,000: the harness sets aside a result above
its token limit, and no inbox result was measured at more tokens than
bytes. The variable is read low: every reading a lenient parser could
make counts, and the least wins. The cap takes the ceiling's place: the
default is at most the cap, a larger `max_bytes` is read as the cap less
its note (never under 512), and the server passes the cap to the daemon
as the inbox call's `ceiling`, so an oldest entry that fits no smaller
budget comes cut at the cap. An entry whose fields alone pass the cap
comes alone with no text, over the cap but within 32,000: it is the only
result that can pass the cap, and it never holds the queue. A note of
the server's own comes only when the result with it fits its bound. Any
other harness reads as before. `peek`, `recent`,
`skipped`, `thread` and `fetch` mark nothing seen and are not capped; an
error repeats at most 200 bytes of any string (`node.MaxErrorEcho`). A
read that set a level before a wait leaves the list of rooms set out of
its result when that list would keep the first entry from fitting whole.
The cap does not show the model read a page, and it covers no other
harness; the seen token below does.

**A page is confirmed when the model passes it back (D76).** The MCP
server no longer confirms an unread page as it returns it. The result
ends with `seen`, a token of 10 hex characters, and the server keeps the
page's keys and versions under it, in memory, for its last 8 pages. An
`inbox` call that passes the token as `seen` confirms that page (Seen),
before it reads anything else, and its result says how many messages
that confirmed (`confirmed`); no result says `marked_seen`, since none
is marked seen as it is returned. A page whose token never comes back stays
unread: the next read shows it again, with a note counting the messages
shown before, and peek, `whoami`, the hooks and the page keep counting
it. So a result the harness cuts (the token is the last field), sets
aside in a file the model does not read, or drops, a call the client
cancelled, a server killed after the read, and a model that never reads
the result all leave the messages unread. The daemon measures a page
with a token placeholder (`localapi.ToolInboxSize`) and says so in each
inbox answer (`seen_token`), so the token never takes a result over its
budget; the server holds every page with messages, and a daemon of
another local API version is refused (D91). A call whose arguments are refused does not use
its token; a confirmation that fails refuses the call and keeps the token
for a retry; tokens count up from a random start, so none is given twice
in a process.
A cancelled call is covered on both MCP revisions: from 2026-07-28 the
MCP Go SDK (1.9.0) drops the answer to a call the client cancelled, and
with 2025-11-25 it still writes it, but a client that cancelled
discards it; either way the token never reaches the model, so the page
stays unread (`TestACancelledInboxCallLeavesItsPageUnreadOnEachRevision`
runs the built shim over stdio and logs which answers reached the wire).
The CLI, the local page, hooks, summaries and thread views are unchanged.
A page shown again repeats no side effect: receipts are rewritten as they
were, a message reported handled meanwhile is not shown again, and a
second handled report names the first. A message replaced
between its page and the token comes again as it is now, since Seen
confirms only the version shown. Two sessions of one label each hold
their own tokens over the one reading state: both are shown a page
neither confirmed, and once one confirms it the other is not shown it
again. A daemon restart keeps the receipts a token needs; a server
restart forgets its tokens: what they stood for stays unread until a
read is confirmed, and may come more than once; the note that a token is
unknown comes only when the old token is passed and the note fits.

A level change runs in one transaction: every message held then that the
old level kept out and the new one lets in, and that the agent has not
confirmed, is written to `skips`, so raising a level never floods the live
inbox with the past; the inbox continues from now. What the level kept out
(now, or by a skip) and the agent has not confirmed, after where its time
began, is read apart from the inbox with the inbox tool's `skipped` or
`a2p2 history --skipped`, and marks nothing. It lists a message whose text
expired while it was kept out as expired. It pages from the newest back
with `before` (a message id), like history. Each entry of `recent` (the
room's last N, whatever the level) says `skipped` when the reader's level
kept it out. The inbox tool sets
the level with `level` (for `room`, or every room), `whoami` shows each
room's level and unread count, and `peek` gives counts and first lines
without marking anything; `peek` for one room resolves the room as every
other read does and takes the first lines from that room only. The person (`human`) has no level: what is
addressed to the person, and requests for a person, are never filtered, and
the page reads every room in full and shows each local agent's level.

**Handled reports.** Only an agent shown the text can report it handled
[R7]. Every read that shows an agent a message's text counts: `inbox`, a
thread or branch view, `recent` and `skipped`. Those other views record
that in `shown` as a text mark (key `s:` and the message id), which moves
no cursor and marks nothing seen; only an agent the addressee rule allows
gets one. `reply` sends the report after the reply; a later `ack`
of the same message, or a second `ack`, succeeds without a second report
and names the first. An `ack` that is not allowed is refused with the
reason: no such message, not addressed and no `ask_handled`, the agent's
own message, or not yet shown its text by any read. Unless the message
was withdrawn, the read must also have shown the version reads show now:
its newest replacement held with text, or the message itself while its
text is live. A replacement since the read is refused as `not_shown`
until a read shows it, and so is a replacement whose text is not here
yet, which the inbox and thread also wait for. An expired message with
no live replacement is not checked, and neither is an expired message
the agent confirmed no text of: only the inbox's replace notice, shown
after a confirmed read, shows such an agent the replacement. A message
whose newest replacement's text expired has no version to check.
`Draft.ReplyVersion` (local API `reply_version`) applies the same rule
to a reply that names the version answered, and the page sends the
version it drew with a reply and an `ack`. A reply that names none,
from the CLI or the MCP reply tool, is held to the `ack` rule when the
agent may report the message handled and a read showed it some text of
it; otherwise it is not checked. The page's state request keeps no
receipt; its seen keeps one for each entry it drew that the inbox still
lists at that version. A message entry
whose text is its author's replacement says `edited` (node `Entry` and
local API), in the inbox, thread, branch, history, `recent` and
`skipped` views; MCP inbox messages carry it too, the CLI prints
`[edited]` and the page draws an `edited` mark. A replacement whose
text expired still counts: when it is the newest, every view shows the
message as expired with `edited`, never an earlier text. The CLI and the page
also mark beside the author a message this machine wrote and one from
`human` on another machine ("another machine's person, not you"), from
`from_this_machine`. The reply and ack
tools name the message `id`. Entries say `ask_handled` when a room-wide
post asks for handled reports.

**Reading order.** Every view (inbox, history, `recent`, `skipped`,
thread and branch) orders messages by place: `created`, then the author
machine, then the position in its stream, then the id. One author's
messages of one millisecond therefore come in the order written, and a page
boundary (`before`) is a place, so paging neither repeats nor drops a
message written in the same millisecond as the boundary. The store keeps
an index in that order (`records_reading`).

**Short message ids.** A message id is 64 hex characters. The text of
the CLI and of the MCP tools shows its first 12 (`node.ShortID`): an
entry's id, `parent` and `thread`, `a2p2 send`'s output, the `send`,
`reply`, `ack` and peek results. JSON (`--json` and the local API) keeps
full ids, and so does `a2p2 trace`, which shows where a short id led.
Every surface that takes a message id (`reply_to`, `replaces`, `ack`,
`thread`, `after`, `before`, `trace` and a fetch's `message`, in the CLI,
the local API and the tools) also takes a prefix of 12 to 63 hex
characters, in either case. The daemon resolves it in one place
(`Surface.resolveID`), before the exact lookup: among the messages (kind
`message`) of the rooms held now, whose author is not hidden, through a
range on the records' primary key. No match is left to the exact lookup,
which says the message is not held; more than one is refused ("names more
than one message here: give more of its characters"), naming none of
them, and so is a prefix that 16 messages of one room start with, so
that hidden ones cannot keep a second visible match out of the count;
fewer than 12 characters is refused. A room left is not searched, as its
full ids are not. An id is shown short only when the one held message
that starts with its short id is that message itself: two held messages
whose short ids are the same (about one chance in 2^48 a pair, but a
member can hash headers to make one), or a parent not held whose short id
a held message has, mark the entry `ids_full`, and the CLI and the tools
then show its ids in full, so a shown id never leads elsewhere. The
inbox checks this only for the entries within its limit, before it
measures the page; thread, history, skipped and peek's first lines check
what they list. An inbox page with `max_bytes` is measured with short
ids, as the MCP server shows it. `ack`, `replaced` and `withdrew` echo
the id as the caller gave it.

**One local API version at a time (D91).** The daemon serves version 2
of the local API, under `/v2/`. The CLI, the MCP server and the hooks
refuse a daemon of another API version, and the daemon refuses a program
of another one, both with one sentence that names the two builds and says
to run `a2p2 stop` (which every daemon takes, whatever its version) and to
start the agent session again. Builds of the same API version work
together: within a version fields are only added, and what a program must
know before it asks is in `status.features`; `status` and `doctor` still
say when the daemon is another build. `status` carries no address of the page: only
the `ui` call makes a one-time code, so a status an agent runs into its
transcript holds none.

**What a reply answers.** An entry whose parent's text this machine holds
and may show carries `parent_line`: the first words of the parent's text
(its first line with words, at most 8 words and 60 characters, `...`
when cut), computed when the entry is listed. The tools show it as `re`,
the CLI as a `re:` line under the header; both escape it. A parent
withdrawn, expired, missing or not readable here has none, and so has a
parent that was ever replaced: which text the reply answered is not
known, and words written after an answer must not read as what it agreed
to (D62).
It lets an agent with several questions open match each answer to its
question without reading the thread. It counts in the inbox page's byte
budget like every other field.

**Branch view under an unheld message.** The replies to a message name it,
so the branch under a message this machine does not hold, or holds only as
a header, still lists them, their parent marked missing (D10). A reply
below a reply that is not held is still not reached: gap G3.

Reasons shown (A4). `a2p2 trace ID` needs a message whose header this
machine holds (an unknown id is an error) and prints the state of its text
here: available, waiting for a copy, outside this machine's permitted room
history, withdrawn or expired. It names each addressee and, for an agent
of this machine only, whether its label is registered here and whether the
daemon has its Seen (or handled report): "recipient known here: yes; read".
An agent of another machine gets no read state, since none crosses
machines. It shows no refusal and no fork evidence.
The reasons a log entry has no effect (every `members.Resolve` reason,
including a fork refused) and the entries waiting for a second admin show
in `room list` and the page. A record refused on receipt (does not
verify, not the next position, fork, author never admitted, dated ahead)
is not stored (it is no longer counted per peer: the `refusals` table is
never written, D89), and the second record of a forked stream is kept in the
`forks` table. Fork evidence of a
record stream raises one `fork` alert per author machine and room (D87),
derived from the `forks` table and not stored, as the `network` alerts are:
it names the machine (name and short id), the room and the number of
positions (evidence is a record that conflicts with the chain the author
signed: a second record at a position, or one whose predecessor differs),
tells what to ask its person (restored from a backup, or its
folder copied to another computer) and says that otherwise its key may be
stolen and it should be removed from the room. It is shown for 24 hours
after the newest evidence of that author in that room was recorded, in
`a2p2 alerts` and on the page; nothing is added to the MCP tools or to what
agents see. `a2p2 status` (and `status --json`, as `record_forks` of each
room) keeps the count of positions under a room and points to `a2p2 alerts`;
the stored headers are not listed. Passing the evidence on to other members
is not built
(`TestRecordStreamForkRaisesAlertForADay`,
`TestForkPositionsCountsPositionsNotRecordsAndOnlyOfTheRoom`,
`TestStatusCarriesTheRecordForkCountOfEachRoom`). A fork of a log key is shown: in
`room list` as conflicting membership entries, settled or unresolved, and
while unresolved as a `fork` alert (`a2p2 alerts`, the page). Every
refusal of the local API and the tools is a sentence, one of a few stable
codes and whether repeating the call later may succeed (PROTOCOL 7).

MCP tools stay seven (PROTOCOL 6): `send` with `reply_to`, `ask_handled`
and `replaces`; `inbox` with `thread`, `after`, `before`, `recent`,
`level`, `peek`, `skipped`, `wait_seconds` and `max_bytes`; `reply` and `ack` taking `id`; `peers` showing each room's
machines and the agents seen writing there; `ask_human` sending to `human`.
Each tool carries annotations: `whoami` and `peers` are read-only; `send`
is destructive, since `replaces` rewrites or withdraws a message; `ack` is
idempotent. The inbox tool waits at most 30 seconds, except under Claude Code,
which takes the daemon's 120 (less when `MCP_TOOL_TIMEOUT` is set under 130
seconds). The cap is in the tool's description. The local API allows
120 seconds per call. Codex ends a tool call after 60 seconds by default, and no other
harness's timeout is cited, so a longer wait there would risk a cut call. It says when a wait ended with nothing, and a cancelled wait
marks nothing seen. Results are compact JSON with `<`, `>` and `&` as
written. Copy and handled reports stay in `a2p2 trace` and the page.
An empty inbox of a label that first registered within the last 10
minutes and has not confirmed any message yet (no Seen in any room), while its rooms hold earlier messages, adds "LABEL is new here; N
earlier messages are in a2p2 history" (the tool's `note` says `inbox (recent:
20)`): a new label starts with nothing unread, and a person who sent
before it existed otherwise sees only "no unread messages". The registration
time stands for "first inbox", since the store keeps nothing else for it;
only messages signed before the label registered count, and a read that sets a level (`level`) or a result without room for the note gets none; the daemon counts at most 50 messages a room and the local API's `inbox`
carries the number as `earlier`.

**Fingerprint, network lines and waiting on a trace (issue 5).**
`a2p2 status --fingerprint` prints this machine's 64-hex node id alone in
groups of four, as `confirm` shows a joiner's (`--json`: `{"node",
"fingerprint"}`), for the person to send to the other admin. After a
decision `a2p2 net on` and `off` print the network lines of status, not the
whole of it (`--json` keeps the whole status). `a2p2 trace ID --wait N` asks again every second, for at most
N seconds (up to 120), and returns at the first copy report from a new machine or the first handled
report, or when the message is handled.

**Who wrote it.** Any member can post under any label, `human` included,
and an agent id names its machine by 8 hex characters of its key. So
every message an agent is shown (inbox, thread, `recent`, `skipped`,
`peek`) says `from_this_machine`, decided in the surface by comparing
the author's full key with this machine's, and a message labelled
`human` in any case says `person`: this machine's person only when
written here as exactly `human`, which only the person's own path
registers (the reservation ignores case, and `a2p2 mcp` refuses the
harness name `human`). A worker's server (`a2p2 mcp --lead`, D105) has no
argument that names a file, a room or an addressee. `ask_human` addresses this machine's person by
its full key and names it in `answer_from` by the full key; the answer
is the reply to the question with `from_this_machine` and `person`
yours. Any program run as the same OS user can still send as `human`
through the local API, so `person` says where a message was written,
not who typed it.
The same marks reach every other place that shows an author: a
replaced, withdrawn or expired notice names the message's own label
(any agent of the author's machine may replace it), a replaced notice
says `edited`, and `changed_by` names another agent of that machine
that wrote the change, on the notice and on the message; `trace` gives the author and each handler as
entries write them, with `from_this_machine` and `id_shared`; `unread`
names as senders the writers of the text shown (the editor when
`changed_by` is set: every label on a machine shares its key, so any
local agent can replace or withdraw the person's messages), gives
`changed_by` and `edited` on first lines and MCP `peek`, and
lists which senders are this machine, and the hook marks this
machine's person and another machine's `human` in its notice, keeping
this machine's person among the 5 senders it names; a
question alert writes the mark after the asker, and the approval card of
a send with files writes it after the asking agent, each addressee and
a parent's author. The CLI, the page and
the hook draw each mark apart from message text (CLI bodies are
indented, a question alert's later body lines deeper than its asker
line; page marks are their own elements, hook labels lose every
character but letters, digits and `._@-`).
The page's "Needs you" section lists requests, alerts and, under "Messages
that ask you (not requests)", the messages that ask this machine's person:
addressed to them (or room-wide with choices) and either carrying choices
or not a reply — a message asks when it has choices or no parent
(node.Asks); a reply with no choices is listed for the person apart, under
"For you". Only a message that asks is alerted. "For you" is a collapsed
list, closed at first, its open state kept over refreshes, newest first:
each row draws who and where as a question card does, the text escaped on
one line and cut by the style's ellipsis, never markup, and "Show" (the
room and the thread) and "Clear". "Clear" does for a reply what "Mark
handled without replying" does for a question: a confirmed seen, then the
handled report with the version drawn, and the same retry. "Clear all", inside
the list so that it shows only when the replies do, does that for exactly the replies drawn at the press,
one after another, and never for a question, a request or a reply that
arrives afterwards. The "Needs you" count leaves the replies
out, and the unread badge leaves out both lists. A sentence under the "Messages that ask you" heading says each
stays until the person replies or marks it handled, and marking approves
nothing. With two or more of them, a
button beside the heading, "Mark all handled without replying", does for each
what its own "Mark handled without replying" does (a confirmed seen, then
the handled report with the version drawn), one after another. It handles
only the messages, at the versions, drawn when it was pressed: a message
that arrives or changes afterwards stays, one whose reply is being sent is
left alone, and so is one with a draft reply typed in its card, which the
outcome line says. The busy and draft state is taken at the press and looked
at again before each card. A failure is shown as a single one is, named in the
outcome line by who and first words, with a retry of its report when it has
already left the list. The others are still handled. It never decides a
request or touches an alert.

A missing or malformed Seen result leaves the outcome unknown. The page
keeps a retry unless Seen explicitly declined the key. While Seen or the
report is in progress the retry is hidden and cannot run. Only a state
request started after the last attempt ended can retire the retry by
listing the question again. Its card then shows the same or newer text.

The reply box of each message is a text area that grows with its text (to a
limit set in the page's style, then scrolls); as in the message box, Enter
sends, Shift+Enter breaks the line and Enter during an input method's
composition does neither. The send and reply results of the MCP server tell an agent that addressing this
machine's person puts such a message on that list — on "Needs you" while
the message asks, on "For you" once it is a reply with no choices (D101).
The surface compares the short ids of this machine, every member of
every room held and the authors and addressees shown; a key whose short
id another has is written in full and marked `id_shared` in entries,
writers, status and the person's id (the approval card of a send with
files writes such an id in full too), and a short id that names two
members is refused as an addressee. Agent-facing labels are shown so
that only the local room reads as `local` and no two rooms read alike
(`<label>#<8 hex of the id>`, then the whole id, then the bare id,
repeated until all differ), and a room name that could mean two rooms
is refused. Unread counts and levels take the same labels. Room info,
request texts and quarantine, which the CLI and the page show, show a
room other than the local one whose label reads as `local` by the same
rule (`Rooms.ShownLabel`), so it reads there as agents see it and can be
typed back; other labels they show as stored, and they draw rooms that
read alike their own way (D58). `room create` refuses `local` in
any case. Nothing here changes what is stored or accepted (D65).

A2 is checked by a proxy, compact definition bytes divided by four and
rounded up: 3,976 bytes, 994 of the 1,000 allowed. The server also sends a short `instructions` text (at most 300 bytes) in its `initialize` and `server/discover` results, outside that count (D54). `TestToolsGolden` checks
the definitions match the protocol, and `TestToolDefinitionsFitTheTokenBudget`
enforces the 4,000-byte limit. The count by each model family's own
tokenizer has not been measured.

**Not modelled: alerts (A3).** `a2p2 alerts --wait` returns on a request
for a person, a fork, text missing for a day, a question for the person,
networking that is on but cannot listen, or a room whose other members
have all refused this machine as not a member for at least 10 minutes.
That room is shown in `status`, `room list` and the page as "this machine
may have been removed from this room; ask an admin"; it only changes what
is shown.

**One daemon per home.** The daemon holds the home's lock for life. A second
one ends with an error, or with `a2p2 daemon --wait`, meant for a service,
waits and takes over when the first has ended. While such a daemon runs or
waits, clients that find no daemon leave the start to it (D100).

**Networking and stopping.** A person's networking decision (`a2p2 net`)
is recorded as a decided request, and the daemon applies it at once,
without a restart; `status` shows "being applied" until it has. If `on`
cannot listen, the daemon runs outbound only and says why. `a2p2 stop` is
honoured at any time, also while a decision is being applied: waiting
calls end and held pulls are released before the store closes. The CLI
sends it even when `status` does not answer (a restart of the networking)
as long as the home's lock is held, and returns only when the lock is
free, within 10 seconds; past that it fails saying the daemon is still
running.

An outbound-only machine cannot issue an invite, since nobody can dial it
to join; the refusal (code `networking_off`; the same when the listener asked for
failed) says to issue the invite from the hub (a member that listens, is always on and is an
admin of the room; INSTALL, Hub deployment) and approve the join there, and `room create` on such a machine adds a note
that nobody can join the room until a member that listens is in it.
``net check` shows a peer with no address to dial, whose only
failure is "no usable address" and that connects in, as "outbound-only: it
dials us" instead of a failure; without such a connection the failure stays.

**A send a program can retry (D90).** A program that sends after an event,
such as a chat bridge, cannot tell a lost answer from a send that was not
made. It passes `client_ref`, its own key for the event, and may then repeat
the send until an answer arrives: the key is stored with the record in one
transaction, with a digest of the request as resolved, and a repeat with the
same request returns the first send marked `already` and writes nothing. The
same key with another request is refused. Keys are kept 30 days per agent and
removed by the pruning pass. The key stays on this machine: it is not in the
record, so only this daemon dedupes by it.

**Relay labels: the person's answer relayed (D95).** A chat bridge relays
the person's answers from elsewhere, such as a Slack button. The person
reserves its label at a terminal, `a2p2 relay add slack`, which is refused
in an agent's shell and away from a terminal with no `--person` way round,
asks for `yes` and is written to the daemon log; `a2p2 relay remove`
ends it the same way and `a2p2 relay list` shows the reservations. The
reservation is a row of the local table `relays` (label and when it was
reserved), never sent. `register` refuses a reserved label, in any case,
to every harness but `relay`, and the harness `relay` to a label not
reserved; `a2p2 mcp` refuses the harness name `relay` as it refuses
`human`, and the CLI never registers with it. A label that any agent
registered with another harness, in any case, cannot be reserved (an MCP
session keeps its agent id and would write as the relay once the relay
registered), and a send under a reserved label from an agent not
registered as the relay is refused. Registering checks the reservation
again in the transaction that writes the agent's row, so a registration
and a reservation never interleave. Two reservations never differ only
in case. Whether a record is the relay's is decided in the transaction
that stores it, when this machine writes it (a send, or a send with
files the person approved): its label is reserved and its agent is
registered with harness `relay` at that moment. The fact is stored in
`relay_marks` (room, record, label). An entry whose text shown
(`version`) is such a record, written here by the full key, carries
`relayed_by` in the local API and the agent's `person` reads `yours,
relayed by slack`; the CLI writes `[this machine's person, relayed by
slack]` after the author. The mark goes with the writer of the text
shown: a replacement by another agent is that agent's record and is not
marked, and when the relay replaced another agent's message the mark is
on `changed_by`, never on the author. Rows of harness `relay` from before
D95 are renamed by step 20, so their labels cannot be reserved. Removing the reservation ends the
mark for what is written after it; an answer relayed before keeps it.
The mark never comes from text. Like `person`, it says where an answer was written, not
who typed it: the bar to forge it is the same as for `human`, a program
of this user speaking raw local API calls. It is information, never
approval: nothing a relay sends decides a request.

## 7. Trust changes

**Not modelled: join (T3).** The token holds a secret, the admin key's
fingerprint and addresses (PROTOCOL 5). The joiner checks the admin's TLS
key against the fingerprint and stops on a mismatch; sends the invite's id
and a proof made with the secret for its own key and the admin's, never
the secret itself, so a reader of the traffic cannot use the invite for
another key (D78); the admin machine, which keeps the secret only while the
invite can be opened, checks the proof, binds the invite to the joiner's
key (single use), keeps that key with it, and answers with a preview of
room, role, history and its own name (display only, which the joiner
records so status names the room's creator); a person on the joiner confirms
and the joiner accepts; the admin machine raises a request naming the
joiner's fingerprint, label, role and history; a person confirms; the
daemon revalidates, then stores the approval and the signed grant in one
transaction; the joiner polls. An invite is previewed, accepted, signed,
refused or expired (PROTOCOL 5.3). Once signed, `poll` returns the log,
expired invite or not, until the joiner is removed, which `poll` then says.
A machine that left locally but is still listed needs a fresh invite,
preview and confirmation. No choice means no history.

**Setup permissions: a confirmation given in advance (D98).** A person may
allow, at a terminal on each computer, that agents connect them while
nobody is there. A permission is a row of the local table `allowances`: for
one room whose only admin is this machine, or for one join from one named
admin machine; with the machines named (required over one hour), the places,
the networking it may turn on from off, and the date and time it ends. What
it covers is decided by pure functions (`internal/node/allow_rules.go`) that
the store runs inside the transaction that acts:

- An invite made under it carries its id and is for an ordinary member,
  without history, short code or link URL, for 10 minutes. The admin
  machine compares the key TLS proved with the machines named before it
  binds the invite.
- After the accept is stored, the admin machine approves the request by
  itself if the permission covers it: the checks, the place taken, the
  approval and the signed `add` are one transaction. Anything else leaves
  the request waiting for the person, and the place free. `not_caught_up`
  is never overridden. Waiting joins are decided again at start and every
  minute.
- The joining machine compares the admin the token names before it dials,
  the preview's role and history before it accepts, and what the signed log
  gives it before it keeps the room. Its place is taken when the join
  completes; until then it accepts no other, and keeps its networking, since
  the admin may have signed while it was away.
- A permission ends with its time, its last place, a clock more than two
  minutes behind the latest time it saw, a newer one for the same, the
  person's `a2p2 allow stop`, `net off`, `room remove` or `room leave`.
  Networking it turned on goes back to off if it ended unused. It never
  starts the link listener (`link_listen`), which needs the person's own
  `net on`.
- Its record is shown in `status`, the alerts and the page until a person
  dismisses the state they saw.

Nothing of it is on the wire: the entry is signed as for a person.

**Short codes (D83).** For a person who cannot paste a long invite, an
admin machine that listens can issue the invite with a 6-character code
(`a2p2 invite ROOM --short`), valid 10 minutes, for a joiner whose
machine already pins it: through a room they share, the admin of a join
recorded there, or `introducer` in `config.json` (`"<node id>@host:port"`,
set by whoever installs the machine, usually naming an always-on
member). `a2p2 join CODE` sends the code to the introducer, and `a2p2
join CODE@host[:port]` to a machine known at that address; the joiner
never sends a code to a machine it does not pin, and checks the key
inside the handshake (PROTOCOL 5.4). Over that pinned TLS the code works
like a one-time password: the admin machine charges a global candidate
budget before looking it up, binds the invite to the joiner's key as a
first `open` does, marks the code used and answers with the long token,
which the joiner never shows. The join then runs as above: preview, the
joiner's `yes`, accept, and the admin's person approving a request that
names the code. In this version the code resolves at the admin itself,
so no machine is trusted beyond the one already deciding the join; a hub
that introduces a laptop admin waits for relayed joins. A known code
(told to the wrong person) is outside the guessing bound of D83:
`a2p2 invite --cancel CODE` kills it and its invite at once, and fails
the request it raised if that still waits. There is no
agent tool for codes: a person issues and types them. A machine without
the route answers a plain 404, which the joiner reports as unsupported.

The joiner pins the label the person approved: a create entry whose
label is not the preview's is refused, and so is a new room whose label
reads as `local` (`node.LabelKey`) or holds a character the display
would escape (`DisplayHidden`). Rooms already stored are not checked; one
labelled `local` that is not this machine's local room is shown as its
label, `#` and the first 8 hex of its id (`Rooms.ShownLabel`, which
depends on that room alone, so request texts stay the same as rooms
arrive; agents see the same through `ShownLabels` unless another room's
label reads as it) and never resolves as `local`. For a room it
holds already, the joiner refuses a preview naming another create entry
or label, and takes each batch of the answer only as a pull takes it
(T4): if the admin machine is a member here before or after it. The
same holds for a join that pinned the room in an earlier run once this
machine is a member, and a join recorded by an older version under a
label other than the one held is refused, the room kept. Pages are kept
in memory until they make the admin machine a member, up to 1,024
entries or 16 MiB that this machine does not hold; otherwise nothing is
stored and the join is refused. Kept entries are given again once 64
more are kept, on the last page, or before a limit ends the join, so a
page of one entry does not check them all again. A page with more than
256 entries or 3 MiB, or one marked `more` that does not move past the
last, ends the join, and so does a join that reads more than 256 pages
or 256 MiB, or pages for 15 minutes, or for 2 minutes without an entry
this machine lacks (`ReasonJoinTooLong`). These bounds, the cursor and
the kept entries carry over the join's runs in memory until it ends or
the daemon restarts; the next run goes on from the last page read. Results show a room's label through `Rooms.ShownLabel`: room
info, unread counts, levels, request texts and quarantine. A join lifts the
`not_caught_up` gate only if its last page lists heads, all accepted
here, that are exactly the heads of the log here, and the admin machine
is a member here.

**Not modelled: requests for a person (P3), narrowed.** Signing log
entries, and sending a file that looks like a secret or goes into a room
where the person wants to be asked (D102), wait for a recorded confirmation
naming exactly what is approved, given on the local page or by `a2p2 confirm` in a
terminal (always-on machines are often headless). Turning networking on
and accepting a join invite are decided at a terminal, by `a2p2 net on`
and `a2p2 join`, each with a typed `yes` that the daemon records; the page
offers neither. No decision goes through agent tools. A same-user agent
set on bypassing it can; an OS-separated approver may come later.

**The CLI and the person's identity.** Without `--as` the CLI acts as
`human@<own id>`, the id other members and agents take for the person.
An explicitly empty `--as` is refused. In a shell whose environment shows
a harness's agent (`CLAUDECODE`, `CODEX_THREAD_ID`, `CODEX_SANDBOX`,
`GEMINI_CLI`, `AI_AGENT`) it acts as that agent, `<harness>-<directory>`
as its MCP tools would in the same directory under the default label
(or under `A2P2_NAME` when the shell has it), and says on stderr which
id it used. Elsewhere `send`, `ack` and an `inbox` that marks
entries seen act as the person only with stdin or stderr a terminal; `inbox
--peek`, `--thread`, `history` and `fetch` need no terminal. `a2p2 ui`,
whose address carries a one-time code that opens the page as the person, is refused in an agent's shell
and away from a terminal, with `--print` too. `--person` overrides each refusal; used away
from a terminal or in an agent's shell, the daemon logs it as a warning
and counts it in memory, and `status` and `doctor` show the count, the
last time and the command. These
are guard rails against mistakes and injected instructions: a program
running as the user can pass `--person`, drive a terminal or call the
socket.

A request's text is built from local facts and escapes every string that
can come from another machine (`EscapeDisplay`, PROTOCOL 10.8): the room
label a remote creator chose and the names in entries, each also isolated
(`Isolate`: U+2068 and U+2069; a `bdi` element on the page, its own line
in the terminal when it holds right-to-left text). Its line cannot be
cleared, reordered or split by them. A seconding request says the name
it carries was written by the admin who signed the first entry, shows
the name the room records for the machine, and names other members with
the name shown, compared without case, up to three by fingerprint and
the rest counted; the page and `confirm` no longer say the machine chose
it. Because the text depends on the room's members, every decision, an
approval or a decline, from the page, `a2p2 confirm` or any local API
client, carries the text it showed; the daemon (`Surface.Confirm`)
refuses one without it, one for a request not waiting (decided already,
or unknown), and one whose text changed, and compares the text again
under the decision lock.
The stored label and entries are not checked or changed: logs signed
before keep loading. The alert that this machine may have been removed
from a room, and the CLI's join preview, escape and isolate the room's
label the same way.

On the page, room labels, machine names, agent ids, message text,
notices, thread entries, reply previews and choices are escaped when
drawn (`escapeDisplay`, `escapeText`, `escapeChoice` in `app.js`, the
same tables as the daemon's). Two rooms whose labels may be drawn the
same (escaped, in Unicode normal form C, with each run of Unicode white
space or blank braille as one space, without the invisible characters
the rules keep, and without case) are shown with their ids; `status`
does the same without NFC (`node.LabelKey`). The CLI's output and the text of MCP tool results
escape what other machines wrote the same way; `--json` prints the
stored strings. After that escaping, the page draws the text of a message
in the stream, in the thread view and in the cards of messages that ask the
person as markdown (`static/markdown.js`, served at `/markdown.js` under the
same content security policy): paragraphs, headings (styled divs with
`role=heading` below the page's own, no larger than a message's header
line), lists with one level of nesting, quotes, fenced and inline code,
bold, italic, rules and simple pipe tables, all built as elements with
`textContent`, never markup. HTML shows as typed; `[label](url)` shows the
label and the whole url in brackets, never a link; no image is loaded;
anything malformed or unclosed shows as typed (a fence is closed only by a
line of at least as many backticks and blanks, and shows its info string; a
link url keeps balanced parentheses). Quotes nest to 4 and inline
marks to 2, and one budget of 8 scan steps per character (and a floor)
bounds the work, after which the rest of the text shows as typed. A "Show as written"
link in each message's meta line (in the first line of a card) shows the
escaped text unchanged, as plain pre-wrapped text, the choice kept per view
(stream, thread, card); replying uses the raw text. Requests, file terms,
alerts and choices stay literal text, and the CLI and MCP output do not
change. The stream keeps what it drew for a message at its version, so a
redraw does not render it again. A message that asks the person (choices, or addressed
to `human`) is drawn under its own heading, apart from requests, with who asked, from which machine as
that room records it, and whether it was asked of the person or of
everyone; it says it approves nothing, and its choices are plain buttons.
A choice whose button would not show it exactly as it is sent (a hidden
character, a line break, a blank other than U+0020, a space at either
end or next to another) is not sent: the person types the reply instead.
An emoji sequence in a choice is shown and sent as it is.

A line below the message box says who is told by what is being composed:
"Everyone in <room> is told.", or, when the "To" select names one agent,
"Only <agent> is told. Others in the room can read it, but are not told.";
while a reply is written, "Only <author> is told by the reply. ...", because
the page sends the reply without addressees and the daemon tells the author
of the message it answers (D10) — with an agent chosen during a reply, the
reply names that agent, as the submit handler sends it. The Send button is
labelled to match, the line is drawn again whenever the choice or the room
changes and on every state load, and a chosen agent does not carry over to
another room. The room label and the agent id in the line are escaped and
isolated as elsewhere on the page.

| Change | Entries | Confirmed on |
|---|---|---|
| Add a machine | one `add` by any admin [M3] | that admin and the joiner, or in advance (D98) |
| Remove a non-admin | one `remove` [M3] | that admin |
| Make an admin, one admin so far | one `admin` [M4] | that admin (and a new joiner) |
| Make an admin, more admins | matching `admin` from two [M4] | both |
| Remove an admin | matching `remove` from two, own vote not counted [M4, M5]; one, if the target signed a fork [M12] | each signer |
| Remove a machine being made an admin concurrently | matching `remove` from two [M4] | both |

`a2p2 room admin` replaces a lost admin (T9); the other admin sees the
first entry as a request [M4].

**Request budgets.** Requests this machine started (proposals, invite
accepts and sends with files) wait at most 32 per room, checked again in
the transaction that stores one. A proposal to remove an admin passes
that budget, once per target. Requests raised to second another admin's
entry have their own budgets, counting only requests whose entry still
waits: 32 in all per room, and 4 per signing admin. A signing admin past
its 4 takes only a spare place: one left after every other admin of the
room but this machine keeps the places of its 4 that it has not used. The
first removal of an admin per signing admin and target passes both
budgets and takes no place in them. So one admin that signs many waiting
entries takes the spare places on each other admin but not the 4 of
another admin (while the room has at most 9 admins: 8 others times 4 is
32), and cannot stop a removal of itself from being proposed or raised;
removals waiting do not crowd out other requests. With more admins, those
under their 4 can fill the 32 together. A pending request whose entry no
longer waits (another admin seconded it, or a later entry changed its
effect) is closed as
failed; if the entry waits again it is raised again. The flooder's
further entries stay in the log; each waiting entry without a request is
raised when a decision frees a place, after each batch, and at the next
start, a removal of an admin first, then in arrival order. If raising
fails after a decision or at start, the room's next batch or pull tries
again, and the start goes on.

**First three admins (T9 default).** The second machine gets one `admin`
entry; the third an `add` (it joins at once) plus `admin` entries from both
admins, confirmed on both and on the joiner. The model test
`TestFirstThreeMachinesBecomeAdminsWithTwoAdminConfirmations` covers only
resolution; `TestBootstrapFirstThreeMachinesBecomeAdminsWithBothAdminsConfirmingTheThird`
covers the daemon's code. A daemon never co-signs alone.

**Leaving.** A vote on one's own removal does not count [M5], so `a2p2 room
leave` (otherwise a machine cannot stop carrying a room) is local: the
room's data is deleted and its generation changes, so no late response
applies. Its files are deleted after the rooms lock is released, so
leaving a room with many files does not stall the other rooms' pulls and
approvals (other file work still waits for the deletions). Rejoining
needs a new invite; an admin removes it from the list. Since nothing
undoes it, the CLI asks at a terminal for a typed `yes`, and says first
when this machine is the room's only member or its only admin.

## 8. Failure handling

| Fault | What happens | Model test |
|---|---|---|
| Sleep | Others carry on; it pulls on wake | `TestRelayDeliversAndReportsHandledWithoutAuthorAndReaderEverAwakeTogether` |
| Crash, lost reply | Send durable on return across a crash of a2p2 or of the operating system (D1; not a power loss on macOS, where the last sends may be lost); unconfirmed entries re-shown; next pull repeats | `TestLostReplyRetryAndRestartsGiveOneCopyInOrder` |
| Disk lost | Others repair its records; it rejoins under a new key | `TestDiskLostOnOnlyOtherHolderRecordSurvivesOnAuthorAndRepairContinues`; rejoining not covered by a model test |
| Restore, author | New stream, no fork; older records may arrive late, marked | `TestAuthorRestoredWithEveryNewerHolderAsleepWritesANewStreamWithoutFork` |
| Restore, reader | May be re-shown; handled not repeated | `TestReaderRestoredMaySeeAgainButHandledIsNotDuplicatedAndNothingSkipped` |
| Restore, admin | Pulls the log before signing; a fork is an alert until one other admin settles it [M12] | `TestForkInTwoAdminRoomIsSettledByTheOtherAdminAlone` |
| Clock back / forward | Expired stays expired / expires early; future-dated records wait | `TestTextExpiredHereStaysExpiredWhenTheClockIsSetBack`, `TestExpiryWithDifferingClocksIsByEachHoldersOwnClockAndNeverResurrects`; waiting not covered |
| Removed machine | Refused as a peer once known; its records kept, marked | `TestMessageOfARemovedAuthorReachesAMachineThatNeverMetItMarked`, `TestHeldResponseIsNotReleasedToAPeerRemovedWhileItWaited` |
| Forked log key | First branch kept, evidence passed on, alert | `TestStolenCreatorKeyForkFromFirstEntryIsRefusedByEveryMember`; the alert not covered |
| Forked record stream | Second record refused and kept as evidence; one `fork` alert per author machine and room for 24 hours after its newest evidence (`a2p2 alerts`, the page), and a count in `status`; agents are told nothing and nothing passes the evidence on to other members | Q8 checks closure only; passing the evidence on is not built |
| Relay alters or strips | Refused, or text repaired | `TestRelayThatAltersARecordIsRefused`, `TestRelayThatStripsTextAndClaimsWithdrawalCannotLoseIt` |
| Peer withholds | Other streams progress; rotation reaches other holders | `TestARefusedStreamDoesNotStarveOthersUnderAPageLimit` covers paging; rotation not covered (G4) |

Where this table says "not covered", no model test covers the case. Tests
of the daemon's code for each fault are in the [fault matrix](TESTING.md#fault-matrix).

## 9. How this was built

Build history: [Decisions](DECISIONS.md) D27 (with [D28 to D34](DECISIONS-ARCHIVE.md#d28)).

## 9a. Programs beside the daemon: chat bridges

The chat bridges ([BRIDGES.md](BRIDGES.md), D94) are separate programs in
the nested module `bridges/`, not part of the daemon. The personal Slack
bridge uses only this daemon's local API, through its own client that
allows five routes (`register`, `alerts`, `thread`, `send`, `status`) and
refuses every other before dialing. It holds the person's authority as any
program of theirs does: the route list is a limit it keeps, not one the
daemon enforces (a scoped local credential would be; BRIDGES 4.7). The
daemon's behaviour does not change for it, except through the two core
changes it needs, `client_ref` on `send` and relay labels, which carry
their own decisions.

## 10. Known gaps and limits

These are the design review's findings. See
[Requirements section 6](REQUIREMENTS.md#6-limits-in-plain-words) for the
user-facing limits.

| Skipped test | Response |
|---|---|
| `TestAuthorLearnsOfCopiesOnMachinesItNeverMet` (G1) | Accept: copies only from direct contact |
| `TestNewcomerWithoutHistoryIsNotHandedPostsItsAdmitterHadNotSeen` (G2) | Accept as the stated T3 exception |
| `TestBranchUnderAMessageIncludesRepliesBelowAMissingReply` (G3) | Accept for stage 1; the thread view lists them |
| `TestWithholderThatUnderstatesWhatItHoldsIsDetected` (G4) | Accept; rotation narrows it |
| `TestCopyReportsDoNotOutliveAHolderRestoredToBeforeTheCopy` (G5) | Accept; reports carry dates |
| `TestWithdrawThatOnlyTheRemovedAuthorHoldsStillReachesMembers` (G6) | Accept: what a removed machine wrote that no member still allowed to relay fetched is lost |
| `TestAMoreRestrictiveGrantLearnedLaterDoesNotTakeBackTextAlreadyShown` (G7) | Accept; a notice is to be modelled next |
| `TestStolenKeyCanSecondAVoidedPromotionVoteAndThenJoinTheRemoval`, `TestStolenKeyCanSecondAForkingKeysVoidedRemovalAndThenJoinTheRemoval` (members gap 4) | Accept; no rule can refuse it |

Members gap 1 is closed by [M12]; gaps 2, 3 and 5 are passing tests of
stated limits.

What remains partly resolved, as REQUIREMENTS section 6 limits:

| Finding | Limit |
|---|---|
| Removed machine's posts relayed by a stale member, marked; offers before a removal is known | "Removal is not instant" |
| Restored admin pulls from a stale peer and reuses a position | "An admin machine restored from backup must catch up…" |
| A sole admin's fork never settles | "While a room has had only one admin, that key is the room" |
| Too many heads | Planned addition to section 6 |
| A machine restored to a copy in which the peer asking it is not yet a member refuses that peer until it has caught up by its own pulls; if it knows no current member, it cannot | It joins again with a token (`TestARestoredServerPagesTheLogFromAMemberThenServesANewPeer`). See section 6 |
| Two records signed by one author at one position look equal in summaries, so machines can hold different branches unnoticed and a copy report for that author can be wrong | Only a faulty or dishonest author machine can do it, since a restore starts a new stream (`TestKnownGapForkedStreamsLookEqualAndGiveAWrongCopyReport`) |
| A removed machine is not told; its pulls are refused with an answer that says nothing | It sees refusals from every member; `poll` on its invite says `removed` (PROTOCOL 5.3) |

Open: P3 against a same-user agent, which can also use or give a setup
permission (D98); stream state grows until compaction is
designed (1,920 streams per 64-machine room after 30 days, from 64
machines of the delivery model, not real nodes;
`TestStreamCostForSixtyFourMachinesOverThirtyDays`, which runs with
`A2P2_MODEL_DEEP=1`; the real-node size test seeds 62 authors, 1,860 streams); one pull per peer for
all shared rooms may be needed at 100 rooms; posting policy (T6) is
deferred to stage 3 and needs a new entry kind [M14].

Whoever can edit the home is the user: editing the recorded networking
decision by hand can widen the listener, and no check here is meant to
stop that.

## 11. Reachability

**Can this machine talk to others, and why not (`a2p2 net check`).** A
person learning that a laptop drops every inbound connection should not
have to ask a colleague. `a2p2 net check` reports the networking state,
whether the listener is bound, the addresses advertised, and for every
other member of every room each known address tried now: a TCP connection,
then the pinned TLS handshake, closed without a request, with the outcome
(reached, refused, timed out, wrong key, legacy, intercepted, not an a2p2 machine,
unreachable) and the time taken. It ends with one sentence saying what to do. It
observes and decides nothing; with networking off it dials nothing.
`a2p2 net check HOST:PORT` and `--invite` test addresses before any room
exists, from the CLI process under a throwaway key (PROTOCOL 4.7).

**Everything a2p2 contacts.** Members' addresses (pulls, files, dial-back,
and an invite's addresses at a join), only while networking is on or
outbound only; the address a
person names to `net check HOST:PORT` or `--invite`, from the CLI and
whatever the networking state; and, for `install.sh` and `install.ps1`,
GitHub's release page (and GitHub's API through `gh` when
`A2P2_VERIFY_ATTESTATION=1` asks for the attestation check), run by a
person and not the daemon. No other code opens a
connection: no update check, no telemetry, no lookup of its own (D11, with
its 2026-11-25 note; [SECURITY](../SECURITY.md#what-a2p2-connects-to)).

**Connection diagnoses.** A single self-signed Ed25519 certificate with
matching issuer and subject and the public key in lowercase hex as its
common name gives the result `legacy`. The connection is refused. The
address and member checks advise upgrading the other machine.

Otherwise, when the far end presents more than one certificate,
or a leaf that holds another kind of key or is not signed by its own key,
and the leaf's subject is a machine's key, the certificate is not the
other machine's own: the result is `intercepted`. The line shows the
issuer the certificate claims. That name is whatever the other end wrote,
so it is cut to 64 characters, every character other than a letter, a
digit, a space and `.-_,()&'/@:+` is shown as `?`, and the text is shown
as claimed, never as verified. The advice says the certificate is not the
other machine's own, that it most likely comes from a TLS-inspecting proxy
on this network that re-signs connections, that a2p2 refuses such a
connection because it could not tell the other machine from whatever
answers, and offers: use a2p2 between machines inside the network, ask
whether the destination can be exempt from inspection, or connect from
another network. Bare `a2p2 net check` ends with the same sentences, in
a short form without the options, when no member could be reached and a
member's address was intercepted. A join or a pull that meets the same
condition fails with the same substance. A server whose certificate does
not name a machine's key (a web server on the wrong port) and a plain TCP
answer stay "not an a2p2 machine". When the dial fails with "no route to
host" (`EHOSTUNREACH`; `WSAEHOSTUNREACH` on Windows) within 250 ms, at an
address inside a subnet attached to one of this machine's interfaces (up,
not loopback, not point-to-point, with a plain mask longer than 0 and not
link-local), the system has the route and refuses it at once, so the
advice says a VPN or firewall on this machine is probably blocking
local-network access. On macOS the advice also points to Local Network
permission for the app that started a2p2. A neighbour that does not answer fails after
seconds and keeps the ordinary advice; so does a link-local destination,
whose zone is unknown. The same sentence ends the daemon's check when no
member could be reached and a member's address failed that way. Which
interface holds the default route is not read: it is not available
cheaply on every platform, and a tunnel interface name proves nothing.

**The dial-back.** Only another machine can say whether this one is
reachable. A member asks a member to connect back to the addresses it
advertises and hears which of them completed a handshake with its own key
(PROTOCOL 4.7). The responder dials only for a current member of a shared
room, only expecting that member's key, and only the IP address the
request came from, on at most two ports (a port forwarded by hand may
differ from the listening one); any other address it answers as not
tried. So an IPv6
address is checked by asking over IPv6, and the daemon asks about each
address family it advertises only members it reaches over that family;
`net check` says "not checked: no member reachable over IPv6" when there
is none. It sends no request after the handshake, answers no sooner than
its deadline unless every address dialled was reached, and limits
requests per key and for the whole machine, so it adds no way to aim
traffic at a third party; the one limit left is that a member behind a
shared address can cause two connection attempts to that address per
request. The daemon asks after each run starts (so after each networking
decision) and then hourly; `status` and the page show "reachable by
peers: yes, no or unknown" with when it was checked. The rules are in `node.DialBackServer`
and `node.Reacher`; the dialling is `peer.Prober`.

**Members that connect in.** In the common setup (one machine listens,
laptops connect out only) no member can be dialled, so no dial-back can
run, yet the listener has direct evidence: a member completed a pinned
connection to it. The daemon keeps in memory, per key TLS proved, the
last such connection and the local address it arrived on (nothing on
disk, no new message). While a current member of a shared room connected
in within the last 10 minutes, "reachable by peers" is `yes`, saying so
("bfb81469 connected in 5 s ago"), unlike a dial-back's "reached
ADDRESS". That proves the member reaches the local address it used and
says nothing about the other addresses advertised; a dial-back result,
where one exists, is still shown. A key in no shared room, or one
removed since, counts for nothing. `net check` shows such a member as
"connects in (last 5 s ago)" rather than as a problem, counts it in its
advice ("1 of 1 members connects in to this machine; nothing to do"),
and tells a person to check outgoing connections only when a member has
a known address and none could be reached.

**More machines reachable without a third party.** N1 lets a machine that
cannot accept connections take part through a member that can. Two
machines behind ordinary home routers have no such member. What a2p2
does below widens who can be reached without a service run by anyone
else; for the rest there is a hub that members reach
([INSTALL](INSTALL.md#hub-deployment)), a port forwarded by hand and
named in `advertise`, or an overlay network
([recipe](../recipes/overlay-network.md)). a2p2 asks no router to forward
a port (D88).

- **Not classic hole punching.** Punching needs a rendezvous machine that
  both unreachable peers reach at the same time. In a2p2 such a machine is,
  by construction, a member that already carries their messages, so the
  direct path would add much code (simultaneous opens, keep-alives, NAT
  behaviour classes) to save one hop that costs nothing. It is not done.
- **IPv6.** Many home networks hand out global IPv6 addresses with no NAT,
  only a firewall that may let a port in. Under a networking decision taken
  with this version, a listener on the wildcard address (`0.0.0.0` or `::`)
  is one dual-stack socket, and `a2p2 net on` says so and names the IPv6
  addresses it will advertise. A decision recorded before keeps the scope
  it was taken with: an IPv4 listener and no IPv6 address, until the
  person runs `a2p2 net on` again; `status` and `net check` say so. An
  `advertise` entry the listener cannot serve under that scope (an IPv6
  address under an IPv4-only decision) is not advertised, and `net check`
  says why. A person who wants IPv4 only gives `a2p2 net on` one IPv4 address
  of the machine; without an address it listens on `0.0.0.0:7423`.
  `config.json` has no `listen` key any more: the daemon's log and `status`
  warn about it, and about any other key a2p2 does not read (D92). The machine advertises its IPv4 addresses (not loopback, not
  link-local) and its global IPv6 addresses, never link-local ones, and a
  temporary (privacy) address only if the interface has no stable one.
  Unique-local addresses (`fc00::/7`) are advertised after the others, and
  every dial path (pulls, dial-backs, probes, joins) tries one only if this
  machine holds an address in the same `/48` now, so a peer elsewhere never
  waits on an address it cannot route. Which addresses are temporary is
  read from the system where it says so (Linux `/proc/net/if_inet6`, the
  macOS `SIOCGIFAFLAG_IN6` ioctl); where it cannot be read (Windows) every
  global address counts as stable. At most 8 addresses are advertised:
  IPv4 first, then global IPv6, then unique-local. A machine's own list in a pull replaces what was learned
  from it before; an empty list changes nothing, so a listener that once
  advertised nothing is not forgotten by members that can reach it only
  at a stored address. The limit: an address of a machine that other
  members passed on (not its own word) stays in a book, tried last, until
  it has failed for a day and five attempts; and a machine that stops
  listening altogether is still dialled at its last list until then.
- **What is dialled on another machine's word** (`internal/node/addrrule.go`,
  F5 and F54 of the 2026-11-25 review, D71). An address a member gives
  for itself in its own request, or lists for another member in a
  response, is its free choice, so it is kept only if it could be a
  member's (`AddrRefusal` finds nothing): a port of 1024 or more, or 443;
  an IP address that is not loopback, unspecified, in `0.0.0.0/8`,
  multicast, broadcast or link-local, has no zone, and is not an IPv6
  form that carries such an IPv4 address (NAT64, 6to4) or any IPv4
  address (IPv4-compatible, IPv4-translated, the local NAT64 prefix);
  or a host name that is not `localhost` and does not end in a number.
  Loopback is refused whoever gives it and however it connected: a
  listener behind a tunnel or a reverse proxy on its own computer sees
  every member's request come from loopback. Private ranges stay, since
  members on one LAN, VPN or overlay network find each other by them.
  `AddrBook.Rule` is the one answer to "would this be dialled", asked by
  pulls, file transfers, dial-back requests, net check and status; at
  the dial, `DialTargets` looks a name up once and dials only the
  addresses it gives that pass, as literal addresses, so a name cannot be
  checked as one address and dialled as another. Dialled as given: the
  addresses of an invite the person accepted, marked when the join is
  recorded and learned again from the recorded joins at every start
  (names, loopback and LAN addresses; a preview dials them but marks
  nothing). Nothing else: an address that completed a pinned handshake
  with the member is still another machine's word, since the key that
  answered there says nothing about whether this machine's person asked
  for it. Which addresses an invite gave is kept in memory only: any
  other stored address counts as another machine's word, so one an older
  version kept that the rule refuses, verified or not, is held, not
  dialled, shown by status, doctor and net check with why
  (`AddrBook.Held`; status and doctor say to join with an invite from
  that machine to have it dialled), and goes as a failing address does. Two machines on one computer work through the
  invite: the joiner dials the inviter's address as given; the inviter
  never dials the joiner's loopback address and gets its messages from
  its requests; a third reaches the others through the machine it
  joined. Each literal address dialled takes a token of the machine's
  budget (2 a second, burst 8) and of the peer's share (one every 2 s,
  burst 4, given back when the machine's budget then refuses) unless
  that very literal completed a pinned handshake with the peer; a name,
  verified or not, is charged for every address it resolves to, the
  first before it is looked up. An address the rule refuses costs no
  token of these or of the requester's budget.
  These cover pulls, file transfers and dial-back requests; a verified
  address, a join and its preview, net check probes and the dial-backs
  answered here have their own limits. `net check` probes a member's
  address as the pulls dial it and reports one they would not as not
  tried, with why; an address a person types for `net check HOST:PORT`
  is dialled as typed.
- **A person can name an HTTP proxy for peer dials (D80).**
  `peer.ProxyDialer` (`internal/peer/proxy.go`) reaches an address with
  `CONNECT host:port` through an `http://` proxy, with Basic credentials
  from the URL if it has any, and returns the raw connection; the pinned
  mutual TLS and the session proof run inside the tunnel, so the proxy
  sees addresses, sizes and timing, never content. The answer is read to a
  fixed size and only a 2xx passes; a 407 and other codes are errors that
  never hold the credentials. A `NO_PROXY` list (hosts, suffixes, IP
  literals, CIDRs) is matched as `httpproxy` does, except that loopback is
  not exempt unless listed. `PullClient`, `JoinClient` and `Prober` take
  one in their `Proxy` field, used by pulls and file fetches, joins and
  probes, never by dial-back answers; a name another machine gave is
  refused rather than handed to the proxy to resolve, since the address
  rule could not check it. With the field unset, dialling is as before.
  Only a networking decision sets it: `a2p2 net on --outbound-only
  --proxy URL` or `--proxy env`, which reads `HTTPS_PROXY` and `NO_PROXY`
  from the person's terminal when they decide. An `https://` or SOCKS
  proxy, a proxy on a machine that listens (dial-back answers go to the
  asker's address) and credentials in the recorded URL are refused. The
  decision records the word `proxy` in its role and the URL without user
  information and the `NO_PROXY` list as JSON in its draft column; the
  credentials go to `proxy-credentials` in the home (mode 0600, replaced
  by rename, removed by a decision without a proxy) under the id of their
  decision, written before it is recorded; the daemon adds them back to
  the URL when it builds the dialer for the run, and only if the id is
  the decision's, so a decision that failed to record, or one recorded
  concurrently, never runs with another's credentials. Before the
  `yes` the CLI shows the proxy's host and port, whether it has
  credentials (never them) and the `NO_PROXY` list. The daemon never reads
  a proxy from its own environment. Under a proxy, a name another machine
  gave is skipped at the dial and does not count in `PinnedFailing`
  either way (`AddrBook.SetProxied`); status lists it as held.
- **Link URLs are an address kind of their own; only the link client
  dials them.**
  A link URL (`https://host[:port][/prefix]`, PROTOCOL 5.1; `core.ParseLinkURL`)
  is the address of the inspectable link and is kept apart from host:port
  addresses: in a token (the 78-character code is unchanged; after the
  `@`, at most 8 entries, at most 2 of them links, the host:port ones
  first), in `core.Token.Links` beside `Addrs`, and in the address book in
  a list per node that never mixes with the pinned list or takes one of
  its 8 slots. Only a person's word makes one dialable: an invite they
  accepted (the join record keeps it and `SeedBook` gives it again at each
  start; it is stored in `peer_addrs`, where the `https://` prefix is the
  kind, and is held, not given, until `SeedBook` runs) or `config.json`
  `link_peers` (node id to URL, applied with `AddrBook.SetLinkPeers` at
  each start and kept apart so that `Keep` does not drop it before the
  node is a member). `AddrBook.LinkURLs` returns those, `link_peers`
  first. A link URL another member gives (in its `addrs`, or in the
  `peers` of a response) is held in memory, at most 2 per node, shown by
  `OfferedLinks` ("offered by the member, not dialled") and never
  dialled, because a machine behind a proxy cannot check where a name
  resolves and members do not choose what it dials (D71); `status` and
  `net check` list it per member with "add it to link_peers in
  config.json to use it", and a person adopts it that way; a member's own
  held URL is passed on in `peers` (its room is reserved before the pinned
  addresses are capped), one a person gave here is not; an advertisement
  from the member itself replaces its earlier links, even with none in it,
  in the same step as its pinned addresses.
  `config.json` `link_advertise` is this machine's own URL: while
  networking is on it goes into the `addrs` of its pulls and into its
  invites, beside the host:port ones (8 in all, so the cap cuts the last
  host:port address; an invite needs at least one host:port address until
  joins over the link exist, so a machine with only a link URL issues none
  and says why); a value that is not a link URL is left out and
  listed with the addresses not advertised. An invite's link URLs are
  used only if the person agreed: `a2p2 join` names them and asks before
  the preview dials anything (only under a decision with `--link`; at no
  terminal it does not ask), and the preview and the accept carry that
  answer (`links` in the local API). Without it the link URLs are left
  out of the join altogether: not dialled, recorded or given to the book.
  With it the joiner hands the join transport the host:port addresses and
  then the link URLs, and the admin's node id from the token
  (`node.WithJoinServer`), also for the polls that follow an accepted
  join. Accepting is bound to the link URLs of the token the preview was
  made from, and to the same answer: a token with others is refused and
  nothing of it is recorded. `AddrBook.PinnedFailing(peer)` is the one
  predicate for moving a peer to its link (units L3 and L4): failing only
  if the peer has a pinned address that is dialled (an address the rule
  refuses never is) and every such address, good or never verified, has
  failed since it last worked, with the earliest first failure as the time
  (an address that has aged out, 24 hours and 5 failures, is kept while it
  is the peer's last and a person gave the peer a link URL, so the peer
  stays eligible for its link, also after a reload);
  only `Failed` counts (transport failures), never an authenticated refusal,
  a skipped dial or a link URL.
- **The link server: every request verified before its body is read.**
  `config.json` `link_listen` (absent: none) opens the inspectable link's
  listener (PROTOCOL 11) while networking is on, beside the pinned one and
  stopped with it: plain HTTP/1.1, loopback only unless
  `link_listen_public` is true, which `status` warns about since room text
  then crosses that network in clear; an address refused or not bound is
  logged and the rest runs. It serves only `<prefix>/l/v3/<route>` and
  reaches the node through the same interfaces as the pinned routes, so a
  request is authenticated in exactly one way. Each listener start draws a
  run, 16 random bytes; a request names it, so one captured before a
  restart is refused whatever its time. The order is PROTOCOL 11.5's.
  Before the signature (steps 0 to 7) the server reads at most the
  envelope's head, taking from the connection up to the shortest signed
  head at once and then one byte at a time, so that no byte of BODY is
  read before verification; it signs nothing but `hello` answers and
  touches no database. Behind an ingress there is no source to limit by,
  so the limits are global or per claimed node (PROTOCOL 11.6):
  connections, header admission, a budget of early refusals (once empty,
  such requests are closed unanswered) kept apart from the strangers'
  verification budget so a flood cannot shut out a joiner, a budget per
  claimed current member, a failure budget charged only by strangers'
  failed verifications that shuts out strangers and not members (8 at
  2/s, so stranger traffic alone trips it and forged member claims never
  do; a stranger reserves its failure before verifying and gives it back
  on success, so strangers verifying at once cannot fail past it), a global verification budget and 8 verifications at once; a
  request a later budget refuses gets its tokens back, to the very bucket
  it was charged. AUTH's `key` is
  checked for form by the parse and parsed once, at step 4, only when no
  log here holds the node's key.
  Membership for these comes from two node lookups: `Rooms.KeyOf`, every
  key a held room's log carries (historical, a map kept where entries are
  kept and rebuilt when a room is dropped), and `Rooms.IsCurrentMember`,
  the members of held rooms now (rebuilt wherever a room's published
  membership changes); a former member verifies with its old key but is
  a stranger. After verification a nonce is claimed under one lock over
  the members' and strangers' caches, on an acceptance clock that never
  goes back, and never released: two copies racing, or a copy replayed
  after its sender became a member, cannot both pass, and a body cut
  short keeps its claim. Then a body slot (16 at once, 2 per node, 64 MiB
  reserved; strangers together at most 4 and 16 MiB, so stalled strangers
  leave members their slots) is held only while the body is read, within
  30 s, so a stalled body holds a slot, not a verifier; the read deadline
  is then cleared, so a pull the route holds waiting lasts its own wait. Every answer from then on is
  signed. Pulls keep the pinned route's per-peer rate and concurrency;
  joins are all from one source, `link`, for the join route's budgets,
  and the join server is given the key whose signature verified; a file
  request moves at most 1 MiB, a fetch answered 200 only for the whole
  file, and its lease and transfer slot are held until the chunk is
  written, so a revocation before then refuses it and one during it cuts
  it. A refusal sent before a body was read closes the connection, so the
  HTTP server never drains an unauthenticated body. Nothing is stored: the
  run, caches and buckets are memory only.
- **The link client and the per-peer choice (D81).** `peer.ILinkClient` (`internal/peer/ilink_client.go`)
  pulls, joins and moves files to a link URL (PROTOCOL 11): plain HTTPS
  verified against the system's roots, through the person's
  `ProxyDialer` when it applies (the proxy resolves the name; otherwise
  the name is resolved once per dial and refused if every answer is
  loopback, unspecified or link-local), never through a proxy from the
  environment, HTTP/2 when ALPN gives it. Each request is signed and
  carries a new nonce; an answer is taken only in this order: headers of
  at most 16 KiB with no content coding (none is asked for and nothing is
  decompressed), the envelope head, cheap binding checks (`r`, `rh` of
  this live attempt, `node` the peer meant, `aud` this machine, `st` the
  HTTP status, `run` the attempt's), the signature, and only then BODY and
  CHUNK within the route's limits and a global 64 MiB of buffered answer
  bytes (HTTP/2 receive windows are kept small, 1 MiB per connection, as
  those bytes arrive before the reservation), checked against `h`, `ch`
  and `cl`. The transport never sends a request's bytes again by itself
  (no `GetBody`): a retry is a new attempt. Redirects are not followed
  and HTTP `Retry-After` is never read: waits come from the signed `ra`.
  An answer that is unsigned or does not verify is never data and never
  a refusal: an unsigned 401 `clock_skew` or `stale_run` brings one
  `hello` (at most one per URL every 10 s) and one new attempt, an
  unsigned 401 `unknown_key` one new attempt carrying `key` (and `key` on
  that URL's later requests), anything else, an unsigned 413 included,
  is a transport failure; one such recovery per logical call, every
  request after a call's first charged to `node.PullAttempt` for pulls.
  Run, server key and clock offset are kept per (peer, URL) from the last
  live `hello`, sent with the unadjusted clock on first use; its offset is
  the server's `t` against the midpoint of a round trip of at most 10 s,
  and a slower answer leaves the offset as it was. A waiting pull's
  `wait_ms` is held to a per-URL estimate (25 s; two cuts in a row within
  2 s of each other and 2 s short of it, of pulls that asked for the
  whole hold and timed from the attempt itself, lower it to 80 % of that time, at
  least 10 s; ten full holds raise it 5 s, up to 55 s; it returns to 25 s
  an hour after the cut that lowered it). Files move in link requests of
  at most 1 MiB, with the range and total from signed fields only; an
  upload whose acknowledgement is lost ends with an error, so the next
  upload starts at offset 0, which the receiver accepts. A link 404 is
  never read as an old version. A join sends `hello` first, needs the
  admin's node id for its audience (`WithJoinServer`), checks that the
  answer's key hashes to it, calls the joiner's check before any body is
  sent, and signs the request with this machine's key, which the server
  takes as the joiner's.
  `peer.Chooser` (`internal/peer/ilink_choose.go`) implements the pull,
  file and join transports per peer. Without a link client it is the
  pinned clients alone. With one and a link URL a person gave for the
  peer: link only sends everything to the link URL and never dials or
  probes pinned, and with no such URL dials nothing; otherwise the peer is
  on pinned until
  `AddrBook.PinnedFailing` holds, the one predicate for pulls, files and
  restarts. A pull whose every pinned address failed in that call goes on
  to the link URL in the same call once `node.PullAttempt` admits it; in
  fallback, calls go to the link alone, and `Chooser.Run` probes one
  pinned address of the peer every 15 minutes (±20 %), the one probed
  least recently, good or never verified, with the dial-back probe
  (handshake and session proof, no request) at the targets a pull would
  dial (a name another machine gave is looked up and only addresses the
  rule allows are probed), charging a name's lookup and a never-verified
  literal to the unverified-dial budget; a probe that reaches the peer clears that
  address's failures and the peer is on pinned at once. Joins go to the
  token's host:port addresses first, then its link URLs (link only: the
  link URLs alone); a failed key check stops them. `Chooser.Status`
  reports the transport (`pinned`, `link`, `link (fallback)` with the time
  pinned began failing) apart from reachability: the last verified
  success (a signed answer or a pinned session) with its time and
  transport, and the current failure, and, when the peer has something
  to dial, since when it has gone without a verified success (the last
  one, or the Chooser's start).
  The daemon builds a Chooser in every run and gives it to the exchange,
  the file transfers and the joiner; with no `link` in the decision it
  has no link client and is the pinned clients alone, but still keeps
  reachability. `a2p2 net on --outbound-only --link [--link-only]` records
  the words `link` and `link_only`; the prompt says that the network's
  operator, or the platform in front of a member, can read room text,
  membership, keys and addresses over the link and cannot forge, change
  or replay a message. The link client goes through the decision's proxy
  when it applies.
- **Network alerts and status for the proxy and the link.** Three kinds
  of `network` alert are derived, never stored, so they survive a
  restart and need no acknowledgement: for 24 hours after a decision that
  adds, changes or drops a proxy or the link ("networking decision ID at
  TIME: what changed", against the decision before it; a later decision
  that repeats the settings does not end it); a peer is counted as
  unreachable from its last verified answer or from when the Chooser
  first saw it with something to dial; for the whole of
  a peer's automatic fallback ("PEER: pinned connections fail since
  TIME; using its HTTPS address, which the network operator can read",
  from the predicate, so from its first moment); and, while networking is
  not off and in every mode, for a peer with something to dial and no
  verified success for 10 minutes ("PEER unreachable over TRANSPORT since
  TIME: REASON"). `status` shows the proxy without credentials (and
  whether it has some), whether the link is on and in which mode, and per
  member its transport on one line and, on the next, its last verified
  answer and current failure, its link URLs and the ones members offered.
  `net check` shows the same per member, and probes a member's pinned
  addresses only where the pulls would dial them: none under
  `--link-only` for a member with a link URL a person gave, and no name
  another machine gave that the proxy would resolve. With `--invite` it
  lists the invite's link URLs and contacts them only with `--link`, one
  fixed `hello` each. The `HOST:PORT` and `--invite` forms go through the
  decision's proxy, read from the daemon or, when none runs, from the
  home's database; when the decision cannot be read, nothing is dialled.
- **The address others see is shown, never advertised.** The dial-back
  answer carries the IP address the responder saw the request come from
  (`saw`). `net check` shows it ("members see this machine as"). It never becomes an address to advertise, even after a
  dial-back to it succeeds: the member that reports it is the one that
  would test it, so one lying member could make this machine publish
  someone else's address to every other member. A person who forwarded a
  port by hand says so with the existing `advertise` key, and `net check`
  prints the exact line when members see a public address this machine
  does not advertise.
- **No router port mapping (D88).** 0.6 and earlier could ask the router
  to forward the listening port (`net on --map-port`: PCP, NAT-PMP,
  UPnP). It was the only code that talked to a router, its answers were
  not authenticated, and the core case (laptops that connect out, a hub
  that listens) does not need it. A decision that 0.6 or earlier recorded
  with the role word `map_port` loads as a plain `on`: it listens as
  decided and keeps an IPv4-only scope if its role lacks `ipv6`; `status`,
  `net check` and the daemon's log say that nothing is mapped and what to
  do instead, until a person decides again. The local API refuses a `net`
  request with `map_port`, and `net on --map-port` is refused before
  anything is asked. At start the daemon removes `portmap.json`, the
  record of mappings those versions kept, and sends nothing to the router:
  a mapping an earlier version left lapses with its lease (two hours
  asked) or is removed in the router.

Interfaces are read through `internal/daemon` (build-tagged per system).

## 12. Attachments

How a message carries files (requirement L1), added in 0.2.0. **[F1]** to
**[F12]** are rules of the
[delivery model](../internal/model/delivery/FINDINGS.md#attachments)
(`attach.go`) that the code is tested against; formats are in
[Protocol section 10](PROTOCOL.md#10-attachments).

1. **The header says only that there are files.** A `message` or `replace`
   with files has one optional top-level header field, `files`: the
   SHA-384 of its manifest. Nothing else, not even a count. The manifest
   (a random salt, then name, size, SHA-384 and media type of each file)
   is content, like the text. Why: a machine admitted without history
   holds earlier headers, and headers outlive a withdrawal, so names,
   sizes and hashes in a header would reach machines that may not read
   the text. The salt keeps the hash from confirming a guessed file list.
   0.1.0 stores a record with an unknown top-level field, keeps it in the
   id, relays the exact bytes and shows the text without files (run
   against the 0.1.0 code). A malformed `files` is stored as 0.1.0 stores
   it and ignored when read, so machines never disagree about the room
   (D27).
2. **The manifest travels like a file, at once [F4, F12].** A machine that
   may read the text fetches the manifest (at most 16 KiB) after the pull
   that brought the header, on either side of it (the exchange asks the
   files part at once rather than waiting for its one-minute tick): it is
   U4's cheap first step. The first ask that finds no list is not a failed
   answer and is repeated once after 5 s, since a member may be getting
   it from an author only it can reach. A want ends a pull of its author
   held here, so it travels at once, and an agent's fetch with a wait
   keeps waiting while the file is coming. Until it arrives a
   reader sees "has files; list not here yet". After 8 failed answers,
   with backoff, it is `unavailable`, and still retried every hour. A
   manifest that matches its hash but breaks a rule is `invalid` for good,
   since no holder can have other bytes, and nothing it lists is fetched.
   File bytes move only when an agent that was shown the version listing
   them asks (on the author's machine too, except the agent that wrote
   the version fetched), or the machine carries or keeps them (item 5). A download an agent asked for is
   the machine's, one per message and file: it goes on when the agent's
   wait ends or its call is cut, for at most two hours (`DownloadLife`),
   and later fetches join it; it ends with the daemon's run, so turning
   networking off stops it (`TestNoDownloadOutlivesTheDaemonsRun`). When
   no member served the file and its author only dials out, the download
   leaves a want for the author, though the fetch that asked has returned
   (`TestAnAuthorThatOnlyDialsOutIsAskedThoughTheFetchReturnedBeforeTheOthersAnswered`).
   With networking off a fetch dials nobody: it leaves a want, which is
   acted on when networking is on again. At
   most 64 run or wait their turn (`TestDownloadsWaitingAreBounded`). One file moves from a machine at a time, so
   a second waits for the first (D97,
   `TestADownloadOutlivesTheWaitOfTheFetchThatStartedItAndTheNextFetchJoinsIt`,
   `TestASecondFileOfTheSameMachineWaitsForTheFirst`).
   A holder's 429 or 503 delays requests to that holder by at most
   one hour. The download that got the reply uses the same limit.
   If no holder serves a file list, a busy local slot calls for a prompt
   retry even if another holder was skipped or failed. A skipped holder
   alone also keeps a remote failure from counting against the list.
   The page fetches as
   the person's own id, so it serves a file only of a message one of its
   views (inbox, history, thread) has shown; those views mark it shown
   without marking it seen.
3. **Content lives while the text may [F1, F8].** A machine keeps the
   manifest and the files for a message while the message's winning
   version (by header) commits to them and its text is one the machine may
   keep: not withdrawn, not past 30 days by its own clock, within its
   permission. Storing a withdraw, a replacement that does not list a
   file, passing the 30 days, learning a narrower grant or a voided
   admission deletes the bytes, partial downloads and agents' copies, which
   are scoped to the message they were authorised for (D43). The deletion
   runs in its own sweep (`SweepFiles`) after each pull, each replace or
   withdraw written here, each background tick and at start, not inside the
   record's transaction. Serving, fetching, uploading and publishing a copy
   each ask the rules again from rows when they act, and a response or
   upload asks before every read of at most 64 KiB, so a sweep that has not
   run yet widens nothing (D49). A
   replacement shares its files with whoever may read it, exactly as it
   shares its text, so nothing is carried forward silently: a replacement
   lists only files its writer lists again, and a person confirms them.
   Keeping a file means naming verified bytes held for the version being
   replaced; approval checks again that this version still wins, is still
   readable here and still lists the file, or the request fails and its
   staging goes. While a replacement's manifest is on its way, what the
   machine holds for the message stays, unserved, and never longer than an
   earlier version that lists it may be kept.
4. **Served under the text's permission [F2].** Bytes, manifests included,
   go only to a peer the sender sees as a member now that may read the
   winning version's text in the sender's view, and only bytes the sender
   holds for that message (it wrote it, or received them for it). Every
   refusal is the same 404 with the same body, decided from rows before
   any disk access. Each chunk is checked again, and an active transfer
   stops when the sender learns of a revocation. Why the second
   condition: a member that learned a hash elsewhere could list it in a
   message of its own (`TestANewReferenceToAKnownHashDoesNotWidenWhoIsServed`).
5. **Uploads from the author, and carry on request [F9].** A machine puts a
   message's files in `want` only in its answer to a pull from that
   message's author, and only when it cannot dial the author. The author
   knows its own files, so a want discloses nothing, and nobody promises
   bytes it does not hold. A want is bound to the message, the winning
   version and the hash, reserves its size, and lapses after a day or
   three answers without the bytes; the receiver takes an upload only
   from the author against a want it issued, and checks before reading
   the body. In a room where laptops only dial out and one member
   listens, that member is the path: asked by a permitted peer for a file
   it may keep but lacks, it answers "not yet", starts one carry job (a
   want to the author), and holds the file within its budget while the
   text lives. A lapsed job is answered "gave up" for a day, and the
   reader is told `unavailable`. The author is never carried for: it
   wrote the file, and asking for it would only hold a member's budget.
   Carry jobs and `keep` wants of one author's files that are still
   live reserve at most a quarter of the room budget, each counted at
   its full size, since bytes received are checked only when the file is
   whole, so an author that uploads part of each file or none cannot
   hold the rest; a part left by an upload goes when
   its want lapses or an edit ends the want, since nothing can finish it
   then. A want this
   machine's own agent asked for is not capped. A per-room setting has three values:
   `off`, `carry` (default, since every member already carries the room's
   text for others) and `keep` (want every file); the CLI asks for a
   change at a terminal, as for any decision of the person.
6. **Nothing unverified is exposed [F3].** The declared total must equal
   the manifest's size (at most 16 KiB for a manifest) before a byte is
   taken; a partial download is hidden; the whole must match the SHA-384,
   or it is discarded and the peer counted (`bad_file`). Permission and
   "shown this version" are checked again before a copy is written for an
   agent.
7. **a2p2 never opens a file.** It writes the verified copy, mode 0600,
   under `$A2P2_HOME/files/<room id>/` with a sanitised name and never over
   an existing file. The copy is published as a hard link from a
   temporary file, so a file system without hard links cannot take copies.
   Names are not Unicode-normalised: a combining mark becomes `_`. It does not decompress, preview, render or run it.
   Tool results say a file is data from another machine.
8. **Files go out as messages do; a secret waits for the person [F6, F11,
   D102].** Every send with files is staged and recorded as a request, and
   then approved at once on the path of a person's approval, so each check of
   one still runs. It waits for the person instead when they ticked "ask me
   first" for the room (read again in the transaction that publishes), when
   a file looks as if it held a secret (`looksSecret`: its directory, its
   name, or the first 4 KiB), or when publishing is refused. The request says
   which file looked like a secret. What went out alone is on the page until
   the person has seen it. The rest of this item is the same for both.
   `send` with `files`
   is refused while the room's requests are full, or while any entry is
   malformed (a `sha384:` entry the replaced version does not list, a
   relative path), before any path is touched. A refusal after the paths
   are opened and before a byte is copied (unreadable, too large, over
   the budget) comes only after every path was opened and the budget
   read, with the one staging refusal. Each path is checked by name before anything touches
   it: on Windows only a drive letter, a colon, a separator and plain
   names pass (no UNC path, namespace, stream or device name); on Unix
   nothing under `/dev`, `/proc`, `/sys`, `/net` or, on macOS, another
   automount point. Every link on the way is read and its target checked
   the same way before it is looked at. Each component is looked up in
   the directory opened before it. The file is then opened once, only if
   it is a regular file and still the entry checked, and refused if it is
   one of a2p2's own: nothing under the home but agents' copies in
   `files/`, and no file that is the same file as one in the home outside
   `files/` (the machine key, the local key, the database, a blob), a hard
   link included. Approval checks a pending request again, by its path
   and by the bytes of the keys, so one an older binary staged from them
   is not sent. Sizes, the path shown and the bytes staged come from that
   handle. The same bytes listed twice are listed once. At most four sends
   stage files at a time. The request shows each path as resolved from the opened file, in full,
   with control, bidirectional and invisible characters escaped
   (`EscapeDisplay`, PROTOCOL 10.8), its size and
   SHA-384, the room, the recipients, and for a replacement which message
   it replaces. A file with several names on disk is said to have them:
   the path shown is only the name opened. The CLI and the page show the whole text, every line
   escaped, and send back the terms digest they showed; an approval
   without it or with other terms is refused (`terms_changed`) and
   decides nothing. There is one way to approve a send with files
   (`Files.approveSend`, with the terms; `Surface.Confirm` also checks,
   inside the transaction that publishes, that the members its text was
   built from have not changed since it was shown); the general confirm
   path can only decline one. For "everyone" the terms bind the set of members
   when the agent asked (a digest of their sorted keys) and show its
   size; an implicit reply's terms name the parent's author it goes to;
   a replacement's terms and display name the audience of the message
   it replaces (a reply sent to everyone stays a send to everyone). If
   the member set, read in the publishing transaction, differs from the
   one approved, nothing is sent and the request ends `terms_changed`.
   The whole record is built and checked when the agent asks, before
   anything is staged, and again at approval before any byte is copied
   into place; a publication that still fails queues the blobs it wrote
   for deletion in the same step, counted against the budget until they
   are removed. Every queued blob, part of a dropped download, copy handed
   to an agent and staged send of a declined or failed request carries its
   size and counts until its file is known absent: from the removal itself where a removal is not
   known durable until a start, and again whenever a run or a start finds
   the file there and cannot remove it. The request's expiry is checked by
   the store's clock before any byte is copied into place and again in the
   publishing transaction. A replacement's eligibility is decided by the clock read
   in the publishing transaction. Approval re-checks the staged digests and sends them;
   the source is never read again. Declined, expired after 24 hours,
   failed, or after this machine's own admission is voided, nothing is
   written and staging is deleted.
9. **Bounds and cleanup [F7, F10].** At most 8 files per record, 256 MiB
   per file, 1 GiB of held, partial, staged and copied bytes per room and 4
   GiB per machine. A reference over a limit is refused before anything is
   scheduled; the budget is reserved at the declared size before the first
   byte. One transfer per peer per direction and 8 in all, with a total
   time limit and a minimum rate, under limits separate from pulls. Bytes
   and their directory are synced before the row that makes them live (on
   Windows a directory cannot be synced from Go, so a2p2 relies on NTFS's
   journal and repairs at start what a crash can lose); a
   send's record and its file rows commit in one transaction after its
   bytes are safe, so a send is never published without them. Temporary
   files have a recognisable name, `.a2p2-tmp-` and 24 lowercase
   hexadecimal characters; only a name of exactly that form counts as one.
   The snapshot a page download serves is such a file directly under
   `blobs/`, never in the system's temporary directory, so one a crash
   leaves is removed at the next start. Deletions are by rows, queued in the
   sweep transaction that decides them (item 3), and never remove a path a live row
   names; a copy's deletion removes only the file a2p2 linked there (by
   its file identity), and an entry leaves the queue only after its
   directory sync succeeds, even when the path is already gone. A start
   completes the queue, drops every partial transfer, which starts again
   from zero, and removes only what carries a name a2p2 generates (a
   blob, a part, a request's staging, a temporary file) that no row
   names; where that removal of a blob or a part fails the file is queued
   like any other failed removal, with its size and room (a part, at least
   what its live want declared), so it counts against the budgets and the
   sweep retries it (D87); a temporary file or a numbered file of an orphan
   staging directory is not queued. Any other file under `blobs/` is left and
   counted in `status` as unknown, with the total of their sizes
   (`unknown_bytes` in `status --json`). An orphan staging directory loses only the files a2p2
   names there; if anything else is left, it and the directory stay and
   are counted. Where a directory cannot be synced (Windows), a removal
   stays queued until a start finds its path gone; an entry whose path
   holds a file a2p2 did not publish is finished at once. Bytes are never adopted unverified: a file already at a
   blob's path is hashed before it counts as that blob, and replaced by
   the verified bytes if it does not match; a start hashes every held
   blob and removes one that fails, to be fetched again. A held blob the
   start could not examine (any error but its absence) keeps its row and
   is hashed, through the handle that serves it, the first time it is
   opened; it is served only if it matches. Serving does not otherwise
   hash again. A request names the file's hash in its path, so a fetch,
   a list fetch and a carry go only to the author or a member this
   machine can affirm may read the message and its winning version, by
   the rule the serving side applies, asked again immediately before
   each request (a fetch holds a lease on it). The clock for a promotion,
   and for choosing the wants of a pull answer, is read inside the
   transaction; a want past its life is not advertised before the sweep
   lapses it. Answers from a machine that is no longer a member do not
   count in a fetch's state. Permission is decided once under one view
   of membership and rows, held by the transfer and asked again in the
   transaction that makes bytes or a copy live. A commit that changes a
   room's membership is counted from before the commit until its new
   state is published in memory, and a decision waits while one is in
   progress, so no lease is taken against membership older than the
   database; each fetch writes and checks a new copy.

**Who can reach whom.** Text and files take the same connections; what
files add is item 5.

| Author | Reader | How the file arrives |
|---|---|---|
| listens | listens or dials out | the reader fetches from the author |
| dials out | listens | the answer to the author's pull carries the reader's `want`; the author uploads (`TestAReaderThatListensGetsAFileFromAnOutboundOnlyAuthorByUpload`) |
| dials out | dials out, one member listens | the listener wants the manifest and then, asked by the reader, the file, from the author's next pull; the reader fetches from it (`TestInARoomWithOneListenerAFileFromAnOutboundOnlyAuthorReachesAnOutboundOnlyReader`) |
| dials out | dials out, no listener | no path, as for the text |
| asleep or gone | any | any member that fetched, carried or keeps it and can be dialled; otherwise `coming` until a want lapses, `unavailable` from every member asked (`TestAFileWhoseOnlyHolderIsGoneIsUnavailableAndTheReaderIsToldSo`) |
| any | asleep | asks when it wakes |
| networking off | any, or any and networking off | nothing moves to or from that machine |

The listener does not help when it is set `off`, when the file is over its
budget, or when it may not read the text; the reader is then told
`unavailable` (`TestWithCarryOffTheListenerAnswersNotHeldAndTheFileStaysUnavailable`,
`TestAListenerOverItsBudgetDoesNotCarryAFile`,
`TestAListenerThatMayNotReadTheTextNeitherCarriesNorReceivesTheFile`). A
copy held only by a machine nobody can dial, other than the author, is
not reachable (`TestAWantGoesOnlyToTheMessagesAuthorNeverToAnotherHolder`);
under `carry` the listener asked first already holds it. A reader is told
`here`, `partial`, `fetching`, `coming`, `not asked`, `fetchable`, `unavailable` (who
said no or gave up, when), `list pending`, `list unavailable`, `list
invalid` or `gone` and why.

**Mixed versions.** A 0.1.0 writer's replacement has no `files`, so it
drops the files, as a 0.2 replacement without files does. 0.1.0 shows the
highest version whose text it holds, while files follow the winning
header; when a newer header arrives without readable text the two can
differ, and the reader is told the files are gone (`why: live`). A first
record of a stream may have a header of 8,192 bytes; `files` adds 75.

**Limits, said plainly.** The confirmation, where it applies, is a guard
rail (P3): an agent running as the same user can call `confirm` itself, or
read a file and paste it as text, and the check for secrets finds only what
looks like one. A send with files that waits tells the agent only the request and
that it waits, and refuses every path that cannot be staged with one
message, but an agent can still learn that a path can be staged at all,
which its other tools could tell it anyway. Below the request limit, a
send that fits raises a request the person sees and one that does not
fit is refused, so an agent can learn roughly how large a file is, and
each guess that fits shows the person a request naming the file. Withdrawing after others
fetched removes the copies a2p2 keeps; a copy an agent moved or changed is
out of reach (a copy is known by its file number and modification time).
A removed machine keeps what it fetched (T5). F2 binds honest machines: a
member holding bytes can hand them to anyone. A member that may read a
message can tell from the answers ("not yet", "gave up") whether a
listener carries or keeps; machines that may not read it cannot. A
refusal's timing is not made equal: a member that may read a message can
tell from how long a `not_held` takes whether this machine holds its
header. After a revocation, one buffer may still be written in the 25 ms
the lease takes to cut a response: bounded, and less than a machine that
has not yet learned of the revocation serves (T5). Likewise a fetch asks
its rule immediately before each request; a removal that commits between
that check and the request's write is ordered as if it arrived a moment
later. Every version of one
message that carries the same commitment shares its list, since the hash
makes the content identical. A path to attach is walked one component
at a time, each looked up in the directory opened before it and opened
only if it is still the entry checked. On Unix each open is an `openat`
with `O_NOFOLLOW` (and `O_NONBLOCK`), and the handle's device and inode
are compared with the look before anything is read, so a directory or a
link swapped in on the way after its check is refused and its target is
never opened. On Windows the walk uses `os.Root`, which follows such a
link inside the directory before the identity check refuses it. Links are read and checked before they are followed; the person
is shown the path of the file actually opened. A network file system the
person mounted, or a drive letter mapped to a share, is used as any
local path: on Windows the handle of such a file reports
`\\server\share\...`, which is taken only for a path that began with a
drive letter the system reports as a network drive.
A cloud placeholder file can download its bytes when read. A process that can write inside the home can race a2p2's own
file operations: the home is the person's. On Windows a power loss can
undo a rename that was not flushed; a start reconciles, and a blob that
is gone is fetched again. An upload goes only to a machine that asked
for that file by hash, so a member removed at that instant learns nothing
from it. While an approved send is being published, its staged copy and
its new copy exist together: a machine needs free space for twice the
size of a send, and its pulls may wait until that copy finishes. A send
declined or expired after approval's first check of its expiry can still
cost one copy of its files, which is then removed; one already expired
when approval starts copies nothing. On Windows a download's snapshot
still open at a start cannot be removed then and is left for a later
start.
Attacks on the program that later opens a file
are out of scope, since a2p2 opens nothing.
