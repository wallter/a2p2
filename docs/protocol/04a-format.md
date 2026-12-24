## 4. Pull

`POST /p/v3/pull`, strict JSON, over pinned mutual TLS 1.3, HTTP/2.

### 4.1 Request

A round opens with:

```json
{"v":3,"room":"r_…",
 "sum":"<96 hex>","seen":"<96 hex>",
 "log":{"heads":["<entry id>",…],"extra":["<entry id>",…],"entries":[{"h":…,"s":…}]},
 "offer":[{"h":…,"s":…,"b":…}],"offer_more":true,
 "addrs":["192.0.2.4:7443"],
 "wait_ms":60000,"push":true}
```

and continues with:

```json
{"v":3,"room":"r_…",
 "snap":"<96 hex>","detail":{"<node id>":[{"e":"<epoch>","c":12,"x":2,"nb":[3,7],"w":[7]}]},
 "log":{…},"offer":[…],"offer_more":true}
```

| Field | Meaning | Limit |
|---|---|---|
| `sum` | the requester's summary hash (4.3) | 96 hex |
| `seen` | optional, only with `sum`: the server's `sum` from the last round with this server that ended having stored nothing on either side; sent only while the requester's own `sum` is what it was then | 96 hex |
| `snap` | the server's `sum` from the answer that opened this round; present iff `detail` is | |
| `detail` | the requester's detail for the next differing authors, in order; `[]` for an author it holds nothing of. These are the authors the requester takes [R3] | ≤ 16 authors |
| `log.heads` | accepted entries no accepted entry names as parent | 1–64 |
| `log.extra` | held and refused entry ids | ≤ 256 |
| `log.entries` | entries not at or before the server's last `log.heads` and not in its last `log.extra`, in causal order | ≤ 256, cut by bytes too |
| `offer` | records for the server [RM3]: only authors in the server's last `authors`, built against the server's detail as observed when the round began, within its permission, ordered as a page | ≤ 512 |
| `offer_more` | the offer was cut; the rest follows in the next request | |
| `addrs` | requester's addresses | ≤ 8, each ≤ 255 bytes |
| `peers` | `true`, only with `sum`: asks for `peers` in the answer. Sent when the requester has no address for some current member, and otherwise at most once an hour per peer | |
| `wait_ms` | 0 to 60,000; only with `sum` | |
| `push` | `true`, only with `wait_ms`: the answer that ends the wait may be a push (4.2). A server that does not know the field ignores it | |

Exactly one of `sum`, or `snap` with `detail`, is present. A continuing
request carries neither `wait_ms` nor `peers`. Keys are spelled exactly at
every depth; `nb` and `w` are left out when empty and are strictly
increasing; an integer is unsigned digits (no `-0`). Request ≤ 4 MiB,
counted over the whole encoded message (v2: 1 MiB). A record's wire
object is at least about 6.4 KB now (the signature alone is 6,300 Base64
characters) and typically about 7.5 KB, so a full offer of 512 is about
3.8 MB; larger records are cut by bytes, as before.

### 4.2 Response (200)

To an opening request, either

```json
{"v":3,"same":true,"log":{"heads":[…],"extra":[…]}}
```

or

```json
{"v":3,
 "authors":["<node id>",…],
 "digests":{"<node id>":"<96 hex>",…},
 "sum":"<96 hex>",
 "log":{"heads":[…],"extra":[…],"entries":[…],"more":true},
 "peers":[{"node":"<node id>","addrs":["…"],"seen":"<time>"}]}
```

or, when it ends a wait of a request with `push`, a *push*: the new records
themselves

```json
{"v":3,"sum":"<96 hex>","log":{"heads":[…],"extra":[…]},"page":[{"h":…,"s":…,"b":…}]}
```

and to a continuing request

```json
{"v":3,
 "detail":{"<node id>":[…]},
 "log":{…},
 "page":[{"h":…,"s":…,"b":…}],"more":true}
```

| Field | Meaning | Limit |
|---|---|---|
| `same` | nothing to exchange (4.3); carries no entries | |
| `authors` | the server's `Admitted` set | ≤ 1,024 |
| `digests` | one for each author in `authors` the server holds anything of | ≤ 1,024 |
| `sum` | the server's summary hash; must equal the hash recomputed from `digests`; in a push, the hash of what the server holds as the page is built | |
| `detail` | the server's detail for exactly the authors of the request's `detail` | |
| `log.entries` | not at or before the request's `log.heads`, not in its `log.extra`: accepted in causal order, then held and refused as evidence | ≤ 256, cut by bytes too; `log.more` |
| `page` | for the authors of the request's `detail` that are in the server's `Admitted` [R3] (4.4 step 8); in a push never empty | ≤ 512 records |
| `more` | page cut at a limit | |
| `peers` | other members with addresses; only when the request asked, with a `same` answer or a digests answer | ≤ 64 |

Every response carries `log.heads`. A malformed `peers` entry refuses the
whole response. Response ≤ 8 MiB, counted over the whole encoded message (v2: 4 MiB;
a full page of 512 typical records, about 3.8 MB, with its detail and log
fits). A requester
refuses, and counts, a response whose shape does not fit its request.

### 4.3 Summary exchange

Detail of one author: its streams sorted by `e`; `c` contiguous position;
`x` the floor, the length of the longest run of positions from 1 that are
held without text and not wanted (`c` when the stream holds no text and
wants none, so a stream whose text has all expired costs one number); `nb`
the positions above `x` held without text (ascending); `w` the subset of
`nb` wanted [R3, R6]. Text is held at position p iff `x` < p ≤ `c` and p is
not in `nb`. Checks: 0 ≤ `x` ≤ `c`; `nb` strictly ascending within
(`x`, `c`]; `w` a subset of `nb`. An author with nothing held has detail
`[]` and no digest.

Digest of one author: SHA-384(`"a2p2 digest v3"` ‖ `0x00` ‖ lines), 96 hex,
one line per stream `<e>:<c>:<x>:<nb comma-joined>:<w comma-joined>\n`.
Equal digests are treated as equal summaries.

`sum`: SHA-384(`"a2p2 sum v3"` ‖ `0x00` ‖ the sorted `author:digest\n` lines
of every author in the sender's `Admitted` it holds anything of), 96 hex.

A first opening to a peer whose log is unknown may omit entries and
ask for an immediate answer. When the returned heads differ, the
requester continues with the entries the peer lacks even if the reply
says `same`. A `not_member` reply permits one retry with the accepted
log, subject to the ordinary byte, entry and request limits.

1. The requester opens a round with its `sum`. Call the exchange *quiet* if
   the request's entries and offer stored nothing and the server has no log
   entry to send. If it is quiet and the server's own `sum` equals the
   request's `sum`, the server answers `same` and records that the peer's
   digests equalled its own at that time. If it is quiet and the server's
   own `sum` equals the request's `seen`, it answers `same` and records
   nothing. A server that stored a complete opening offer may also
   answer `same` and record equal digests if its updated `sum` matches
   the request's `sum`, it has no log entry to send, and the request
   has no `wait_ms`, `seen`, `offer_more` or log entries. No offered
   record may have been refused (D147).
   Otherwise it answers with its `authors`, `digests` and `sum`.
2. The requester works out the authors whose digests differ (present on one
   side only counts as differing), among the authors in both its own
   `Admitted` and the server's `authors`, sorted, and sends its detail for them,
   16 per request, each request carrying `snap`. The server answers each
   with its own detail for those authors and their page; it does not
   compare `snap` with its current state.
3. A `same` answer to the first opening of an exchange with a
   complete offer and no log entries ends the exchange. Otherwise, when
   every differing author has been covered, the round ends. If the
   round stored a record, text or entry on either side (for the server's
   side the requester counts records and entries it gave that it had not
   given earlier in the exchange), a new round opens.
   If it stored nothing and the requester first learned in it detail from
   which it can build an offer, one more round carries that offer. If it
   stored nothing and nothing in it was refused, skipped, cut short or
   counted `too_large`, the requester keeps the server's `sum` as `seen`
   for that peer, for this generation of the room and for at most one
   hour; either way the exchange ends until the next trigger (DESIGN 4).
   If a peer’s detail at the end of the round shows a lower contiguous
   position than the one used to build the offer (including a stream
   now absent), the next round may retry records first offered beyond
   that previous position. Each can be retried once across the exchange
   and any continuation after a cap. The same page order and permission
   checks apply. A refusal alone does not trigger a retry.
   Two machines whose summaries differ for a lasting reason (one was
   admitted without history and holds headers where the other holds text)
   are therefore idle against each other after one round.
   After a push the requester stores the page as any other. If its own
   `sum` then equals the `sum` of the push, the exchange ends as after
   `same`. Otherwise an ordinary round follows at once. A push is only a
   short cut: a record that it misses, or that the requester refuses,
   leaves the two sums different, and that round brings it.
4. A cut page, offer or log batch justifies another request; only something
   stored, locally or as the other side acknowledges, counts as progress. A
   stream blocked by a refused record does not hold back other streams,
   including the same author's. Held and refused entries the peer cannot
   list in `extra` are sent at most once in an exchange. Two continuations
   running that do not advance end the round quietly and are counted (one
   may move nothing because another member delivered the same entries while
   it was on the way). An exchange sends at most 64 requests and 32 rounds;
   one that reaches either ends, keeps what it applied, and the next
   exchange goes on from there.
5. A cached detail of a peer's author is discarded when that author's digest
   from the peer changes. One author's detail must fit in one request or
   response; otherwise that author is skipped and counted as `too_large`.
   A response puts its detail before its page in the size budget; detail
   that does not fit is left out for the last authors asked, and the
   requester asks for them again. A page record by an author not in the
   request's `detail` is refused before anything is applied.
6. What a peer holds is recorded only from `same` answers and from detail,
   each dated by when the request was built or received; an observation
   made earlier never replaces one made later. A copy report for an author
   that was equal during a differing round appears at the closing `same`.
   From a `same` answer to a request that carried `seen` the requester
   records only the log, since it cannot tell which hash matched. Between
   two machines with a lasting difference, the server side therefore learns
   what the requester holds only for the differing authors.
7. `seen` and the refusal state of 4.4 are kept in memory and start empty
   after a restart.

Sizes are measured by `TestPullSizesInASixtyFourMachineRoomAfterThirtyDaysOfDailyRestarts`.

