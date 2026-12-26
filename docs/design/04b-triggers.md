## 4. Pull (continued)

**Not modelled: when and from whom.**

| Trigger | Action |
|---|---|
| Start or wake | Short pulls of every room from two members |
| Steady state | A waiting pull per room to each of two *anchors*: the most reliable member, and one that rotates at every end, cancellation or failure of a wait through every eligible member and each of its addresses (N2) |
| Local write or new records | Abandon the waiting pulls and issue them again at once, with offers; a request on the way that carries an offer is not cancelled by a newer write, and what changed meanwhile goes in the next request |
| A peer holds what we lack | Pull from it at once; repeat while `more` |
| Failure | Back off 1 s doubling to 5 min with jitter; next member |
| `not_member` twice running | Leave the peer until either side's log heads change, or for 5 min, doubling at each further mute of one run of refusals to 1 h; then ask again with the whole log (F22) |

The scheduler subscribes to changes and reads the room’s change counter
under the same lock before choosing a peer. A later write closes that
channel and advances the counter for the next offer.

A server holds a waiting pull at most 60 s; client and server deadlines
exceed it by 30 s. A rotating anchor is first probed with a 10 s pull; failure moves on.
The start pulls and the anchors do not take a member that this machine holds no way to dial (no
pinned address) while any member of the room can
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
  admitted at the listener, below its 8 concurrent (4 before v0.21.0), which count a request
  until it is answered or held. One without a wait keeps its slot until
  its answer; a waiting pull until its answer, or for twice the time in
  which the peer answered lately (a slower answer counts at once, a faster
  one by half), by when the listener holds it: 50 ms to 1 s, and 1 s while
  no answer is known or the peer shares the bucket of those past the cap
  (`TestAWaitingPullsSlotIsFreedAfterTwiceThePeersAnswerTimeOrItsOwnAnswer`).
  A fixed 1 s let three waits a second start, and with ten busy rooms a
  message took over 1 s to arrive. On a link that takes over 1 s, or
  suddenly becomes much slower, the slot is freed before the listener holds
  the pull, so more requests can then be in flight there and draw a
  429 `concurrent`. After one, slots are kept for the full second until answers
  come fast again. Many rooms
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
Nor does an early answer that wants a file this machine is the author of
and can upload: a listener that cannot dial it asks that way after every
file message. Each want counts so at most `WantTries` times, at least
half of `WantRepeat` apart (an honest peer sends no more, and spaces them by its own
clock), and is forgotten after `WantLife`; a repeated, invented or unservable want is a spin like
any other early answer (`Files.newWork`,
`TestPlainMailAfterFileMessagesArrivesAtOnceInBothDirections`,
`TestAMemberThatSendsWantsForEverIsBackedOff`,
`TestAMemberThatWantsEveryFileForEverIsBackedOffOnceTheTriesAreSpent`,
`TestAWantCountsAsWorkForItsTriesAndAgainAfterItsLife`).
Up to 0.15.0 it was a spin, and mail in both directions waited up to 5
minutes after a few file messages from an outbound-only machine.
A change of the room, such as a new message to send, ends a spin back-off,
but not before 1 s after the spin, and the count stays, so a peer that
answers at once while the room keeps changing gets about one such exchange a
second (`Scheduler.changed`,
`TestAPeerThatAnswersAtOnceWhileTheRoomKeepsChangingGetsAboutOneExchangeASecond`).
The count ends with the first wait that is held. A back-off after a failure
or a refusal runs its time
(`TestAChangeOfTheRoomEndsASpinBackOffButNotOneAfterARefusal`).
Up to 0.2.3 every offer exchange was a spin, so a machine sending more
often than about once a minute backed itself off from its peer, up to 5
minutes.

**Network changes and wake.** A back-off that came from a failed dial
(a transport failure: refused, timed out, failed handshake, wrong key) ends
when the network is different or the machine has slept, not when its timer
runs out. The daemon polls the interface addresses (not link-local or
temporary ones, nor awdl0 and llw0), the local address the system would use
to reach each of up to 16 member addresses (a connected UDP socket, nothing
sent) every 5 s (`node.NetPoll`), and the wall clock; a set that holds for 2 s
(`NetSettle`) is a change, a clock jump above the poll plus 15 s
(`WakeSlack`) is a wake, and at most one signal in 10 s (`NetSignalFloor`)
reaches `Scheduler.NetChanged`. It sets such a peer's failure count to at
most 1 and its next attempt about a second away, once per peer in 30 s
(`NetResetFloor`), and the pull client drops its connections. A signal inside a floor waits for the floor to end. Contact from a
member (a served pull, or a net check that reached it) after five minutes of
silence from it allows one try at once and keeps the failure count. A
deadline further away than its own length plus the slack counts as expired,
so setting the clock back cannot freeze a peer. A peer's last address is
never dropped for failing, and a dead HTTP/2 connection is noticed after
15 s. Only marked dial, handshake, timeout and connection errors count as
transport failures; a failure from a pull begun before the latest network
change uses the reset rule. The reset floor is per machine, and a clock set
back counts the floor as passed. The watcher checks for a wake at every
sample, settles for at most five rounds, and the watcher compares the route
result of each probed address with its last one (new addresses are baselines),
so a member's new advertised address changes nothing. A room whose pull began
before a change takes the reset another room already got from it, once. A
client retired while a pull uses it has its idle connections closed when that
pull returns. 403, 413, 429, 503, Retry-After waits, spins, refused addresses
and the dial budgets are left as they are, and back-off deadlines are
compared by wall time so suspended time counts. Nothing selects a route or
works around a VPN (D158). The constants are `SchedOpts` fields.

**Cost.** At human pace a message to a machine that waits costs one request,
the wait that the push ends. One from a machine that only dials out costs two:
the abandoned wait and the offer. Where every machine listens, a record is
still sent about three times as often as needed, as every machine that stores
it offers it to its anchors at once (D220 says why that stays). The budget makes no message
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
(`internal/node/sched_outbound_test.go`, `sched_budget_test.go`; the bounds are what each test
asserts): an outbound-only machine's messages reach a listener within
50 ms at human pace with no delay, 60 ms with 50 ms each way, and two
token gaps and 50 ms (184 ms) in a burst 5 ms apart once the budget's
burst is spent; with 1 s, 2 s or
3 s each way and writes every 200 ms or 2 s for two minutes, every message
within three legs and a gap (0.2.3 missed that bound in five of the six
cases, as each write abandoned the offer on the way); a burst of 2,000
written 1 ms apart within 2 s of the last write, in 40 requests (0.2.3:
2,004); two machines each writing every 50 ms, every message
within 1 s and at most 105 requests each way in five seconds, the
budget's bound (0.2.3: a message over 1 s
late, as each side's offers backed it off). Against a
peer that answers every wait at once, that held waits and then stops, that
reports progress in every answer or always says `more`, with the room
changing every 200 ms or 50 ms from this machine or from another member
colluding with it: at most 930 requests a minute, each request on the
wire one token kept (0.2.3: up to 1,200); with the room quiet, at most 10.
Over TLS on loopback through the real listener, two machines each writing
every 50 ms for a minute draw no 429 and deliver everything
(`TestOverTLSAnHonestPairWritingEvery50MsForAMinuteDrawsNo429`).

Over two daemons on loopback (one benchmark run, up to v0.11.0),
messages sent one right after another are sustained writing and go at the
budget's pace: median 61 ms each from an outbound-only machine and 128 ms
the other way (about one and two token gaps a message); a burst of 2,000
arrives with median 46 ms; no 429.

What this leaves: the listener still answers 429 to a requester without
the budget (0.2.3 and earlier) that writes many times a second, and each
429 costs it at least 1 s. A peer that answers at once can still take up
to 930 requests a minute from this machine while the room changes, per
peer, so several such members add up; a write made while a peer is backed
off after a failure waits for the back-off to end (up to 5 min if that peer
was the only one). An honest listener that answers every wait at once (a
lasting difference in a three-member room) is backed off like a hostile
one, and what it has for an outbound-only machine waits meanwhile. On a link where a waiting pull takes over 1 s to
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
`a2p2 join` sends an accept answered 429 or 503 again after the stated
delay, and says for how long it waits.

**What a flood can still do.** [Security](../../SECURITY.md#a-host-that-reaches-your-listening-port)
has it in short. The numbers:

- *Joiners* share the 32 places of strangers. Hosts in 4 source groups fill them: 4
  IPv4 addresses, 2 IPv6 /56s or one /48. Members keep pulling.
- *Members' new connections* need one of the 64 handshake slots. Hosts in 8 source
  groups keep them full: 8 IPv4 addresses, 4 /56s or 2 /48s. The 16 kept slots help
  only a member whose IPv4 address or /64 is known from the last 24 hours. One from a new
  address, or the first since the daemon started, is refused until the flood stops, and
  so is one whose /56 or /48 share a neighbour in another /64 holds.
- *Join budgets* are spent for the host's own address and its own /64 only. Each address
  can make 40 invite lookups a minute and each /64 160. A host with a /48 has 65,536 of
  them, bounded only by its connection slots, and refuses no one else.
- *A pull with log entries* from a stranger is a signature check under the rooms lock, so
  it has the budget of PROTOCOL 4.4. Hosts at four or more sources can keep that bucket
  empty and so delay a machine whose admission this listener has not received yet.
- *A neighbour of a member*, behind the same IPv4 address or in the same /64, shares its 8
  shared slots and its 4 kept ones. One connection in a kept slot that proves no member's
  key ends the kept slots until a member's next handshake there. While the host holds all 8,
  the member opens no new connection. Honest machines behind one address share them too: a
  handshake holds a slot for about one round trip, so at 100 ms about 80 new connections a
  second pass, and a refused one is retried under the back-off.
- *Members* have 256 places, at most 16 for one key, so 16 member keys fill them.

**Access logs.** If the handler returns without starting a response and
the request context is canceled, the debug log records
`status=0 outcome=canceled`. Zero is a log marker only. A listener
shutting down can still answer a waiting peer with HTTP 503. Once a
response starts, the log keeps its status even if the peer disconnects.
That status alone cannot confirm delivery.

**Cost (estimates).** About 130 transfers of about 2 KB deliver a 1 KiB
message to 63 machines. Not yet measured: duplicate offers and N1 behind a
relay. What a machine spends with up to 30 machines, 500 rooms and 50,000
messages can be measured with `internal/scale`.

