## 4. Pull (continued)

### 4.4 Server order

| Step | Action | Failure |
|---|---|---|
| 1 | Use the node id the TLS handshake proved (section 0, peer link) | handshake fails |
| 2 | declared size, then the rate limit for this peer, both before the body is read | 413 `too_large`, 429 `rate_limited` |
| 3 | strict JSON at every level, `v`, field limits, the shape of 4.1 | 400 `bad_request` |
| 4 | room known; apply `log.entries` (section 3), from a non-member all or none: only if, applied, they make it a member | 403 `not_member` (also for an unknown room) |
| 5 | peer is a member now | 403 `not_member` |
| 6 | store `offer` (section 2) and what the request shows the peer holds | |
| 7 | steps 4 and 6 in one transaction | 503 `unavailable` |
| 8 | prune; build the response: `same`, or the digests answer, or for a continuing request the server's detail and the page for those authors: wanted text first, then later records per stream, predecessors and links first, stopping a stream at anything not sent, text only within the peer's current permission (section 3) | |
| 9 | if `wait_ms` > 0 and the answer is `same`: hold until it would no longer be, or `wait_ms` passes | |
| 10 | on release, repeat step 5; if anything was written since step 8, or text chosen for the page has passed its retention time, repeat step 8; the answer of a held request is always worked out again [RM2] | 403 `not_member` |
| 11 | if the request has `push`, the answer is not `same` and has no log entries: answer with a push instead. The server remembers, in memory, what it held when it last knew that a peer needs nothing, and with which `sum` of the peer. If it has forgotten that, the request has another `sum`, or nothing readable is new since then, the answer of step 10 goes out | |

Both sides send the HTTP header `Date`; versions before v0.25.0 send it only
in answers. It is used only to tell a person that a clock is wrong (DESIGN 8), and never decides
anything about a record.

Requester on 200: discard if the room's local generation changed since the
request; otherwise in one transaction apply `log.entries`, then `page`
(section 2), then store what the response shows the server holds. As at
step 4, the server's `log.entries` count only if it is a member here before
them or they make it one; otherwise nothing of the response is stored, not
even the addresses in `peers` or the wants of 10.4, and the exchange ends.
If they remove it and `log.more` is set, only the entries are kept and the
next request only reads the rest of the log: an opening whose `sum` is that
of an empty summary, with `log.heads` and `log.extra` and nothing else (no
`seen`, `addrs`, `peers`, `log.entries`, `detail` or offer). If that page
admits the server again it is taken as usual and the exchange starts a new
round; if not, nothing of it is stored and the exchange ends. Send the next
request at once while differing authors are not covered, or `more`,
`log.more` or its own offer was cut, each admitted by the requester's
budget (4.6).

Requester on any 403 from a peer it believes is a member: forget what it
had observed of that peer's log; the next attempt sends its accepted log
from the start, once, with no offer. If that is refused too, later attempts
carry neither entries nor offers until its own accepted log changes or a
request from that peer shows different log heads, or 5 minutes pass:
then it is asked again as after a first 403, and a further 403 in the same
run of refusals leaves it twice as long, up to an hour. A server that is
behind catches up through its own pulls, where `log.more` pages without
limit.

A server checks membership before it keeps anything of a request: one
for a room it does not hold, or from a key that is not a member of the
room without `log.entries`, is answered 403 at step 4 at once, by the
membership as last decided; one with `log.entries` goes through step 4,
admitted from a token bucket for the whole server counted in entries
(burst 1,024, 32 a second), at most 2 requests at a time, with a share
per source IPv4 address or IPv6 /64 (512 entries, 8 a second), each
request charged at least 8 entries; past it, 429 `rate_limited` with
`Retry-After`. Nothing of either is kept: not its heads, its addresses or
a refusal count.

### 4.5 Status codes

| Status | `error` | Requester |
|---|---|---|
| 200 | | apply |
| 400 | `bad_request` | back off |
| 403 | `not_member` | see 4.4; the body is the same in every 403 case and says nothing about the room |
| 404 | none: the machine has no such path, so it speaks another wire version | back off, and tell the person (DESIGN 11, "Another version") |
| 413 | `too_large` | halve the offer and retry |
| 429 | `rate_limited`, with `Retry-After` (seconds) | wait that long |
| 503 | `unavailable`, with `Retry-After` | wait that long |

A listener notes a member's `POST` to `/p/<other version>/pull` in the same
way before it answers 404. A stranger's leaves no note.

Error body: `{"error":"<code>","detail":"<≤ 200 bytes>"}`.

### 4.6 Timing and limits

| Item | Value |
|---|---|
| Hold of a waiting pull | ≤ `wait_ms` ≤ 60 s |
| Client timeout, waiting pull | `wait_ms` + 30 s |
| Server write deadline per request | `wait_ms` + 30 s |
| Server read | header 5 s, body 30 s; idle 120 s |
| Client, other requests | 30 s; dial 3 s; TLS 5 s |
| Probe of a rotating anchor | 10 s |
| Back-off | 1 s doubling to 5 min, ±20 % jitter |
| Per peer | one waiting pull per room (a new one releases the old); 8 other concurrent, 4 before v0.21.0 (a request counts until it enters a hold); 20 per s, burst 40 |
| Requester budget | every pull request to one peer, of every room and anchor (openings, continuations, closing rounds, waiting pulls), is admitted by that peer's budget in this order: a slot (at most 3 requests in flight and not yet admitted, below its limit of concurrent requests: one without `wait_ms` until answered, a waiting pull until answered or twice the peer's recent answer time has passed, at least 50 ms and at most 1 s, by when the listener holds it; on a link slower than that more can be in flight there; after a 429 the slots are kept for the full second until answers come fast again), then a token of its bucket (15 a second, burst 30), then it is prepared, membership checked again; each further address one request tries takes another token. So at most 30 + 60 × 15 = 930 pull requests reach one peer in any minute, 900 a minute sustained, a 25 % margin on the per-peer rate and burst above, within one run of the daemon: a restart or a networking change starts full buckets. Slots and tokens go in the order asked; waiting ends when the room is left or the daemon stops, and costs nothing. Buckets are kept for at most 1,024 peers; past that, while none is full and unused, the others share one bucket. The budget covers pull requests only: joins (5.3), file transfers (10), dial-back (4.7) and dials to unverified addresses (section 0) have their own limits. An exchange sends at most 64 requests; one cut there that stored something or offered records not offered before in that run of cut exchanges is taken up by the next at once, with no wait; one that did not is a spin |
| Requester batching | a request that carries an offer or log entries carries no `wait_ms` and is not cancelled by a newer write (leaving the room and shutdown still cancel it; its timeout is 30 s, a waiting pull's `wait_ms` + 30 s); changes made while it is on the way, or while it waits for admission, go in the next request, which follows as soon as the answer is back. A waiting pull carries nothing and is abandoned for a local change |
| Requester spins | an exchange that gave the server nothing new, stored nothing on the requester's side and did not wait (`same` well before its wait, or a round that was not clean) counts as a failure for back-off. One that offered records or log entries changed since the last exchange and stored nothing on the requester's side neither counts nor ends the count; the budget bounds those while the room changes, the back-off once it is quiet |
| Inbound connections | 256 of members of a room held here, at most 16 of one key; 32 of other keys ("strangers"); 64 still in the TLS handshake, and 16 more for source groups (IPv4 address or IPv6 /64) that completed a member's handshake in the last 24 h, at most 4 of them for one group |
| Per source, outside the members' pool | 8 per IPv4 address or IPv6 /64, 16 per /56, 32 per /48, in the shared handshake slots or of strangers; a connection with no slot is closed at once. The 16 kept slots are not counted here; one there that does not prove a member's key is closed and its group is no longer known |
| Server TLS handshake | 5 s for the handshake, the session proof (section 0) and the membership lookup after them; the pool is chosen once the session proof has been checked, and a full pool closes the connection |
| Connection of a stranger | one request at a time (a second one at once is refused 429 before its body is read); closed after each answer (HTTP/1.1 `Connection: close`, HTTP/2 GOAWAY) and after 15 s at most; its rate buckets are separate from members' |

A key is a member here when a room this machine holds lists it now,
checked at the handshake and again for every request. A machine whose
request carries the entries that admit it is answered as usual, in the
strangers' pool, so a waiting pull it starts then lasts 15 s at most.
None of this changes what is sent: a client that is refused a slot sees
a failed handshake or a closed connection and retries under its
back-off.

The requester's budget, batching and spin rule are the requester's own
choices: no field, message or server step is new. The server still holds any opening that carries `wait_ms`
while its answer is `same`, and answers one that stored an offer at once. A 0.2.0 to 0.2.3 server therefore
sees from a requester of this version fewer requests, with changes made
close together in one offer, and never more than three quarters of its per-peer limit.
A server of this version sees from a 0.2.0 to 0.2.3 requester what it saw
before: that requester has no budget, abandons an offer in flight for a
newer change, and can still be answered 429 when it writes many times a
second.

### 4.7 Dial-back and `net check`

A machine cannot see from inside whether others can connect to it. It asks
a member to try: `POST /p/v3/dialback`, strict JSON, over the same pinned
mutual TLS as a pull (HTTP/2).

```json
{"v":3,"addrs":["203.0.113.9:40001","203.0.113.9:7423","192.168.1.5:7423"]}
```

answered 200 with

```json
{"v":3,"reached":["203.0.113.9:40001"],"not_tried":["192.168.1.5:7423"],"saw":"203.0.113.9"}
```

| Field | Meaning | Limit |
|---|---|---|
| `addrs` | addresses the asker says are its own: literal IP address and port, IPv6 in brackets without a zone, no names, none repeated once normalised (`[::ffff:198.51.100.4]:7423` repeats `198.51.100.4:7423`) | 1 to 8, each ≤ 255 bytes |
| `reached` | the asked addresses at which the asker's own key completed the handshake, in the order asked; omitted when none | only addresses asked |
| `not_tried` | the asked addresses the responder did not dial (rule 5); omitted when none | only addresses asked, none also in `reached` |
| `saw` | the IP address the responder saw this request come from: an IP literal without zone or port, or absent; anything else makes the answer invalid. Shown to a person, never advertised | ≤ 255 bytes |

Responder, in order:

1. The asker is the TLS peer key. It must be a member now of a room the
   responder holds; otherwise 403 `not_member`, with the body of every
   other 403, and nothing is dialled.
2. Declared size ≤ 4 KiB before the body is read (413 `too_large`); strict
   JSON and the limits above (400 `bad_request`).
3. Rate limits, each 429 `rate_limited` with `Retry-After`: per asking key a
   burst of 4, then one every 10 minutes; for the whole responder a burst
   of 16, then one every 10 seconds; at most 4 requests being dialled at
   once. A key over its own limit spends nothing of the responder's.
4. An address is dialled only if the rule of section 0 for addresses on
   another machine's word allows it: never loopback (behind a tunnel or
   proxy on the responder's machine every request comes over loopback),
   unspecified, multicast, broadcast or link-local, and only on port 443
   or 1024 and above. Until D71 a loopback address was dialled when the
   request came over loopback, and any port from 1 was.
5. Of the rest, the responder dials only the IP address the request came
   from, on at most two ports the asker names (the first two such
   addresses asked: its listening port and, for a port forwarded by hand
   under another number, the advertised one). Every
   other address is answered in `not_tried`, without a dial. To have an
   IPv6 address checked, the asker sends the request over IPv6.
6. The addresses left are dialled at once, all within 3 seconds together:
   a TCP connection, then a TLS 1.3 handshake in which the responder
   presents its own certificate and accepts only the asker's key, then
   the session proof (section 0): an address is reached only if the asker
   proved its machine key there. The connection is then closed; no HTTP
   request is sent on it. Unless every
   address dialled was reached, the answer waits for the 3 seconds.

A machine that does not know the route answers 404; the asker reports
that member as running an a2p2 without the dial-back.

**What a member can cause.** A member's request makes the responder open
at most two TCP connections, and send TLS ClientHellos (and its own
certificate, to a server that proved the asker's key), to the address the
request came from; nothing else. The one limit left: a member behind a
shared address (a NAT, a proxy) can cause two connection attempts to that
shared address per request, within the rate limits (4 per key per 10
minutes, 6 a minute for the whole machine after a burst of 16). `not_tried`
says only which addresses were not the source, which the asker knows. The
answer says only whether the asker's own key answered, never whether an
address refused, timed out or answered with another key, and its time is
fixed by the 3-second bound. Names are never looked up.

**When the daemon asks.** A run that listens asks, for each address family
it advertises, up to three members it can reach over that family (members
whose addresses completed a pinned handshake first), over that family and
about that family's addresses only: 20 seconds after it starts, so after
every networking decision, then every hour, or after 10 minutes while the
result is unknown. Within a run it asks a member that answered about a
family at most once an hour, and one that did not at most every 10
minutes, after the others, except when a person runs `a2p2 net check`, which asks over each
family the members it reached over it. A family with no such member is
reported in `not_checked` ("not checked: no member reachable over IPv6"). The answer is `yes` if any
member reached any address, `no` if members answered and tried but reached
none, `unknown` otherwise (none answered, or those that answered tried
nothing); an `unknown` never replaces a `yes` or `no` already known.

**Local API.** `status` gains `reach`: `{"state":"yes"|"no"|"unknown",
"checked"?,"reached"?,"not_tried"?,"saw"?,"verified"?,"not_checked"?,
"connected_in"?,"why"?}`; `no` with `why` when networking is off, outbound
only, or on and not listening. `connected_in` is `[{"node","ago_s",
"local"?}]`: each current member whose pinned connection to this
machine's listener completed within the last 10 minutes (kept in memory
only), most recent first, with the local address it arrived on. While it
is non-empty `state` is `yes` and `why` says which member connected in
and that this proves only the address it used. `net/check` (new; request `{}`) tries now every known address
of every other member of every room (one probe per node and address, at
most 64, 8 at a time; each a TCP connection within 3 s and a pinned
handshake and session proof within 5 s, then closed) and, if one was reached and this
machine listens, asks the members reached to dial back, without the
hourly limit. It answers `{"state","listening","listen"?,"fault"?,
"ipv4_only"?,"advertised":[…],"not_advertised"?,"members":[{"room","room_label","node",
"name"?,"reached","addrs":[{"addr","result","ms","node"?,"detail"?}],
"connects_in"?}],
"reach":{…},"forward"?,"advice"}`. `result` is `reached`,
`refused`, `timed_out`, `wrong_key` (the certificate offered names another
key; the server has not proved it holds that key), `intercepted` (otherwise, more
than one certificate, or a leaf with another kind of key or not signed by
its own key, with a machine's key as subject: not the other machine's own
certificate; a TLS-inspecting proxy is one possible cause; the address carries
`issuer`, the name the certificate claims, cut and reduced to plain
characters, never verified), `not_a2p2`, `unreachable` (the
address carries `on_link` when the error was "no route to host" within
250 ms inside a subnet attached to this machine, not link-local) or `not_tried`; `not_advertised` is each `advertise` entry
of `config.json` that the listener cannot serve under the recorded
decision (an IPv6 address under an IPv4-only decision or listener), which
is left out, with why; `advice` is one sentence saying what to do.
While networking is off it dials nothing. It decides nothing, but it does
change two things: the reachability answer `status` shows, and the order
in which the address book tries a member's addresses (an address that
answered goes first, as after a pull).

**CLI.** `a2p2 net check [--json]` prints that. `a2p2 net check HOST:PORT`
and `a2p2 net check --invite [TOKEN]` (the token as the argument or on
stdin) run in the CLI process, not the daemon: a DNS lookup if HOST is a
name, a TCP connection, then a TLS handshake that presents a certificate
of a fresh throwaway key once the server's certificate is accepted, and
the session proof under that throwaway key, then close, with no HTTP
request; a machine is reported as answering only if it proved its key. The other side learns the source address
and that throwaway certificate; never the token, which stays unused, nor
this machine's key. The forms report whether an a2p2 machine answered and
its key, and for an invite whether that key matches the invite's
fingerprint ("certificate key mismatch" if not, in which case no
certificate is presented). Neither needs a daemon, a terminal or
networking on. `net check HOST:PORT` exits 1 when the address did not
answer as an a2p2 machine, so a script can tell; the other forms keep
their exit codes (D109).

**Addresses a machine gives (DESIGN 11).** `addrs` in pulls and invites
lists, at most 8: IPv4 interface addresses (not loopback, not link-local), then global
IPv6 (a temporary address only where its interface has no stable one;
never deprecated or tentative ones), then unique-local IPv6. IPv6 is
listened on and advertised only under a networking decision whose role
holds `ipv6`, which every `on` decision from this version records; an
older decision stays IPv4 (a `tcp4` listener, no IPv6 address) until the
person decides again, and `network` in `status` carries `ipv4_only`. A
dialler skips a peer's unique-local address, on every dial path (pulls,
dial-backs, probes, joins), unless it holds one in the same `/48` now.
A peer's own list in a pull replaces the addresses earlier learned from
that peer itself; an empty list changes nothing. An invite's list is the
same.

**What members see.** `saw` is never advertised: one lying member could
otherwise make this machine publish someone else's address. A person who
forwarded a port by hand sets `advertise` in `config.json`; `net/check`
gives the line in `forward` when members see a public address that is not
advertised.

