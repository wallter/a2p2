## 4. Pull

One request type per room carries the model's Pull [R3, R5] both ways
over pinned mutual TLS. See [Protocol section 4](../protocol/04a-format.md#4-pull).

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
  A restored peer can lack a predecessor it previously reported holding.
  If its detail shows a lower contiguous position for that stream, the
  next round can offer the later records again in order. Only the first
  offer of each record counts as new work for the scheduler. The retry
  uses the current permissions and the usual request budget (D150).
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
requester's per-author digests. With nothing stored and no log entries
to send, the server answers `same` when its hash matches that hash or
`seen`. A complete offer can also finish in one request (D147). The
server compares hashes after storing the offer and checks for missing
log entries. It can confirm an exact match immediately when the
request has no wait, `seen` or log entries and every offered record was
accepted or already held. Otherwise it returns its digests. The requester sends its detail
for authors whose digests differ, 16 at a time (PROTOCOL 4.3). Equal
digests stand for equal summaries. For the other authors, the server
gets the full [R3] summary and pages as the model does.

A round that stores nothing on either side ends the exchange until the
next trigger. `seen` tells the server the requester already examined that
hash and nothing changed. This keeps machines idle when a difference
persists, as when one was admitted without history and holds headers
where the other holds text. Copy reports come from `same` and from detail.
When a detail reply is lost, the differential test gives the model
the author IDs in the interrupted request. The model computes the
stream positions and missing text from its own records. The server
keeps earlier reports for other authors, with their original dates.
The test still counts reports it cannot compare, for example when
the requester applied an opening reply before losing the page.

**Push (D220).** A waiting pull is answered with the new records themselves,
so a message reaches a machine that waits in one leg and one request, not
three and two (`internal/node/pull_push.go`,
`TestAWaitingPullIsAnsweredWithTheNewRecordInOneRequest`). The server remembers per
room and peer what it held when the peer last needed nothing. Peers of a
room with the same state share one such summary, all of them together are
bounded by `PushMemoryBytes` (8 MiB; the one not used for longest goes
first), and a peer that is no longer a member loses its entry. It takes page
and `sum` from one view of the store, and checks membership and permission
as for any page. The requester compares the `sum` with its own: equal ends
the exchange, anything else starts an ordinary round. What a push says of the
peer counts as newer than any request the peer sent during the wait, so the
record is not offered back
(`TestAPushedRecordIsNotOfferedBackThoughThePeerAskedDuringTheWait`). So a push that is
lost, cut or wrong, or a memory lost in a restart, costs that round and
never a message. A record the peer refuses is pushed once. The delivery model
has it too (its FINDINGS, "Push"). A change of the room log is not pushed.

**First contact.** Two machines often join through the same admin and
already have identical signed membership logs. The scheduler asks for
the peer’s heads before sending entries when it has no observation of
that log, no offer, fewer than 64 heads and no held or refused entries.
The opening never waits. Equal heads then cover every accepted entry.
If the heads differ, the next request sends the missing entries, even
when the peer answered `same` for the record summaries. A `not_member`
answer gets one immediate retry with the accepted log under the usual
request budget. A second refusal mutes the peer as usual. One-shot
pulls still include the log on first contact.

**How a summary is computed.** A summary needs, for every stream held,
its contiguous position (the `streams` table) and the positions held
without text. Those are the records whose reason is not `live`, and the
live records past retention by the clock that pruning has not marked yet.
Up to 0.2.3 every summary read every record of the room, and every
request served or made computes one (a held pull computes one again after
each write), so serving an idle opening cost about 0.5 ms at 1,000 records
and 130 to 160 ms at 100,000, all of it under the rooms lock. In the
in-process benchmark of that change (the CHANGELOG has the table) it now costs 0.1 to 1 ms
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

The cache stores nothing and needs no schema change.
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
stream. `TestACatchUpPageOfALongRecordStreamReadsOnTheOrderOfItsLimit`
counts the records read for a catch-up from position 1 of a 100,000-record
stream (5,000 under the race detector), for text wanted far down it, and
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

Signatures of what a peer sent are checked before the lock and the
transaction (`Exchange.check`): the lock is taken once to copy the room's
keys, then the entries, and from a member the offer or page, are parsed
and checked without it. Inside, a result counts only if the author's key
there is the one it was checked with; otherwise the signature is checked
again. Every entry is passed in with its result, also one whose signature
does not hold, because the key it carries takes part in the decision about
the others. The offer of a machine that is not a member is not parsed
before the lock. That of a member whose own entries remove it is checked
for nothing, which the limits on its requests bound. Admission, room,
position, `prev`, links and forks are decided inside, against the state
read there. So a member that sends 512 records
with bad signatures costs processor time, but other rooms go on sending
(`TestAnotherRoomCanSendWhileSignaturesOfPeerDataAreChecked`). Every record
of a request is still checked: giving up after some bad ones would refuse
good records of other authors that a relay sent along.

They are checked side by side (`verify_helpers.go`). The caller goes through
the page in order and gives a signature to a helper, or checks it itself if
none is free, so nobody waits for one. There are fewer helpers than
processors, and the data of one peer gets at most half of them, over all its
requests (`TestAPeerGetsOnlyItsShareOfTheHelpers`). Results stay in the order
of the page.

A request for a room not held here, or from a key that is not a member
of the room by the membership last published (`Rooms.State`, a leaf
lock) and that carries no log entries, is refused `not_member` before
the rooms lock and before anything is kept of it. One with log entries,
which only a machine those entries admit sends honestly (T4), is decided
under the lock, admitted from a token bucket for the machine counted in
entries, each a composite signature to check (burst 1,024, 32 a second),
at most 2 requests at a time, with a share for each source group (two
full batches, 512 entries: a first attempt and the whole log after a
refusal; 8 a second). A request is charged at least 8 entries, since
deciding even one may replay the room, so such requests stay at most 4 a
second; a refusal spends nothing and names the longer of the two
buckets' waits. A batch whose fresh entries all lack a key that the log
or the batch carries is answered without deciding anything. So a flood
from one source does not keep out a joining machine at another
(`strangerEntries`).
`SharesRoom`, which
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

