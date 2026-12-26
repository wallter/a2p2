## 5. Join

### 5.1 Token

```text
a2p2:KSWT-54VG-HARN-HH1N-C9M1-BVJJ-RG88-Z3MN-VR9J-9VFZ-RQP1-ADMA-BM39-E0ZZ-Q1BE-JYQ8-8W1Q-PAFW-0DQA-Z0@203.0.113.7:7443,[2001:db8::7]:7443
```

78 Crockford base32 characters (390 bits) in groups of four, the last
group of two. Characters 1–26 are the 128-bit secret, ending in 2 zero
pad bits; characters 27–78 are the admin's 256-bit key fingerprint (its
node id's 32 bytes, section 0), ending in 4 zero pad bits. Bits are read
most significant first. The example decodes to secret
`9e79a293708ab158c435626815ee52c4` and fingerprint
`423e3a57784c93b7ff17b054da29741a5c0ffee15ba5eba11c0deca7f00dbabe`.
Decoding ignores `-` and case, reads `I` and `L` as `1` and `O` as `0`,
and refuses a code that is not 78 characters and non-zero pad bits.
Then `@` and 1 to 8 comma-separated `host:port` (IPv6 in brackets). An
invite is single use and expires 30 minutes after creation. The
admin's machine names it by SHA-384(secret), its id, and keeps the
secret itself only while the invite can be opened (until it is accepted,
revoked or expired, D78); the joiner never stores it, and no request
carries it (5.2). The secret stays 128 bits. The invite id and the
proof of 5.2 cross the wire, so someone who reads a request can test
guesses at the secret offline, without the admin and its rate limits:
security rests on the secret being 128 random bits, which is
infeasible to search classically (2^128) and, with Grover, still about
2^64 serial evaluations within the invite's 30 minutes (D75, D78).
Spellings: surrounding whitespace is ignored;
`a2p2:` in any case; a port is decimal, 1 to 65535, without leading zeros;
a host is DNS labels without a trailing dot, an IPv4 address, or a
bracketed IPv6 address without a zone.

An entry that starts with `https://` (or `http://`) is no address at
all and is refused: a token holds 1 to 8 `host:port` addresses, and a
join dials only them. The 78-character code is as it was, so a token
with no link URL is the token of before and every one still decodes;
link URLs were removed with the inspectable link (D114), and a token
that carries one is refused.

### 5.2 Requests

`POST /p/v3/join` over the peer link (section 0). The joiner dials the
invite's addresses in a staggered race: it starts a dial with TLS and the
session proof to the first address, then to the next after 250 ms or at once
when an attempt fails. Inside each handshake the joiner checks that the node
id the server's certificate proves equals the token's fingerprint, sending
no HTTP body to a mismatch. The first connection that proves the expected
key wins, the remaining dials are cancelled, and the request body is sent
only on that connection. If the request then fails on that winner, the
joiner drops that address and races the rest within the same 15 s deadline.
It returns `wrong_key` only if no address proved the expected key and at
least one proved another. The winning address for an address list is
remembered in a small bounded map and tried first on subsequent calls so
preview, accept and polls dial once. The joiner's own key reaches the server only
through its certificate: the server keeps it (section 0, keys) with the
invite, for the `add` it may sign, and only once a request from that key
carried a valid proof for a live invite (below); a refused request leaves
nothing behind.

```json
{"v":3,"op":"open","invite":"<96 hex>","proof":"<96 hex>","name":"laptop","addrs":["…"]}
{"v":3,"op":"accept","invite":"<96 hex>","proof":"<96 hex>","terms":"<96 hex>","name":"laptop","addrs":["…"]}
{"v":3,"op":"poll","invite":"<96 hex>","after":4711}
```

`invite` (every request): the invite's id, SHA-384 of the 16 secret
bytes, 96 lowercase hex. `proof` (`open` and `accept` only, never
`poll`): 96 lowercase hex of

```text
HMAC-SHA-384(key = the 16 secret bytes,
             msg = "a2p2 join proof v3" || 0x00 || joiner || admin)
```

where the label is its 18 ASCII bytes, `0x00` is one zero byte, and
`joiner` and `admin` are the 32 raw bytes of the joiner's and the admin's
node ids (section 0; not their hex). The joiner is the node id its TLS
certificate proves; the admin is the token's fingerprint, which the
handshake already matched. The server recomputes it with the secret it
holds for the invite and the requester's authenticated node id, and
compares in constant time. A request carries no secret. Someone who
reads a request learns the invite id and a proof that holds for that
joiner and that admin only: it cannot open the invite for another key
(it can test guesses at the secret offline; 5.1 says why that is
infeasible). An invite still issued or previewed whose secret the server
no longer holds takes no proof at all.
Example: secret `9e79a293708ab158c435626815ee52c4`, joiner 31 zero bytes
and `01`, admin the fingerprint of 5.1 give
`ffbefaa52cb2251c672c1757dfbf2f3105ce50a029cf08e367cb86f548469a94f74bd850a584e1ea6c4624937b254306`.

| `op` | Server |
|---|---|
| `open` | invite held and unexpired, proof valid for this key; bind to this key if unbound; refuse if bound to another |
| `accept` | only after `open` by the same key, and only if `terms` matches what that key was last shown (else `revoked`); then move to accepted and raise a request for a person (DESIGN 7); repeat is a no-op |
| `poll` | report the state |

`terms` (accept only): 96 hex, SHA-384 over the lines `a2p2 join preview 3`,
room id, label, create entry id, role, history, member, admin key and
expiry as the preview gave them, each ending in a newline, so a person's
approval on the joiner covers exactly one preview. An `accept` without an
earlier `open` by the same key is 400 `bad_request`. `after` (poll only, never 0): the `next` value of the last page
received.
`poll` is accepted only from the key the invite is bound to, so a joiner
that restarts resumes without having stored the secret. Once an invite
is accepted, revoked or expired the server no longer holds its secret:
`open` and `accept` are then answered (by their state) only to the bound
key, whose proof is not checked, and an unbound expired invite answers
`expired`. `name` and `addrs` only on `open` and `accept`.

### 5.3 States

| State | Reached by | `open` / `poll` answer | `accept` answer |
|---|---|---|---|
| previewed | first `open` | 200 `{"state":"previewed","room":{"id","label","create"},"role":"member"\|"admin","history":bool,"member":bool,"admin":"<node id>","admin_name":"<label>","expires":"<time>"}` | 202, moves to accepted |
| accepted | `accept` | 202 `{"state":"accepted","retry_ms":5000}` | 202 same |
| signed | a person approves; approval and grant entries stored in one transaction | 200 `{"state":"signed","room":{…},"entries":[…],"more":bool}`, the log in the order the server stored it, after position `after`, ≤ 256 and ≤ 8 MiB (v2: 3 MiB; an entry's wire object is up to about 50 KB, typically 10 to 14 KB), with `next` (a position allocated once per stored entry and never reused) and, on the last page, `heads` (the server's accepted log heads) | 200 same |
| refused | a person declines, or revalidation fails | 403 `declined` or `revoked` | 403 same |
| expired | 30 minutes pass before signing | 403 `expired` | 403 `expired` |

`admin_name` is the admin machine's name, display only and absent if it
has none; it is not part of `terms`. The joiner keeps it only if it is a
valid label (section 0), records it with the join, and shows it as the
name of that machine where no entry names it (the creator of a room).
`room.create` is the create entry id the joiner pins; the signed log must
begin with that entry. `member` is true when the key is a member already:
`role` and `history` are then the ones it has, whatever the invite says, and
its `accept` is answered 200 signed at once: no person is asked and nothing is
signed. (Up to v0.24 a person of the admin machine approved it.) The terms
shown in a preview are recorded on both sides; if they no longer hold at
accept or at approval, the invite is refused with `revoked` and a new one
is needed. The joiner records the approved preview before it sends
`accept`, uses an invite once, and a join in progress ends when its room
is left. `room/leave` with `pending`, which
`a2p2 room leave` sends for a room not held here, cancels the join in
progress (by room id or the label previewed) and nothing else: if the
room is held by then, it is refused and the room stays. The admin machine
is not told, and its later approval has no effect here. Pinning a room
for a join checks the join and the room's generation in the same write. The joiner reports success only when the
last page is applied, it has accepted every entry in `heads`, and its own
state shows it a member; an entry it refuses or finds invalid, such as
fork evidence the admin machine keeps, is kept or counted as on every
member and does not fail the join (a room that once held a fork stays
joinable); it then reports the role and
history its own state shows, and says so if they differ from the preview
(the log is the truth; a promotion may have landed meanwhile). The joiner
refuses, on receipt only: a preview of a room it does not hold whose label
reads as `local` or holds a character the display escapes (10.8); a
create entry whose label is not the preview's; and, for a room it holds,
a preview naming another create entry or label, and entries from an
admin machine that is not a member there before or after each batch (as
T4 for a pull; pages are kept until they make it one, up to 1,024
entries or 16 MiB not held there), and any page over 256 entries or
8 MiB, or marked `more` without moving past the last `next`. A last
page without `heads`, or from a machine that is not a member there, does
not count as caught up. After signed, the
answer stays signed, expired or not, while the key is a member; once it is
removed the answer is 403 `removed`. A pending promotion of the joiner
(third admin) is visible in the returned log as an entry waiting for a
second admin. A key that left locally but is still a member needs a fresh
invite too, previewed and accepted by its person.

**The address of an admin machine that moved.** A member joins again with an
invite of that machine, and dials the addresses of the invite from the accept
on, also after a restart. An invite cannot send a member to a wrong machine: the
joiner takes terms only from the key whose fingerprint the invite holds, in the
TLS handshake and before it sends anything, and records the addresses for that
key alone. Every later connection to them expects that key again, so a wrong
address can only fail. A preview changes no address.

| Status | `error` | Meaning |
|---|---|---|
| 403 | `bad_secret` | unknown invite, a proof that does not hold for this key, or bound to another key |
| 403 | `declined`, `revoked`, `expired`, `removed` | as above |
| 429 | `rate_limited`, `Retry-After` | per source address, a minute: 80 bodies read, counted before the body (at most 16 KiB) is read; then 10 opens and accepts, and separately 30 polls. The addresses of one IPv6 /64 together get 4 times each. 10 per minute per key that presented a valid proof. Polls by hash naming an invite not held here: 10 per minute per IPv4 address or IPv6 /64, charged after the lookup, so a poll for an invite held here is never refused by it. While a table of 4,096 addresses or /64s is full, the one heard from least recently is forgotten |
| 503 | `unavailable`, `Retry-After` | the room already has 32 requests this machine started waiting for a person (requests raised to second another admin's entry are not counted) |

The joiner polls every `retry_ms` (5 s) while the admin machine answers, so it
notices an approval within seconds. While that machine does not answer, a waiting
`a2p2 join` doubles the interval up to 60 s. The daemon, which goes on after it,
then takes a tenth of the time since the first poll it missed, at least 5 s and at
most 60 s, also when another key answers at the address. The daemon does not send an accept answered 429 or 503 again: it tells the
command for how long the join is put off (`Retry-After`, at most 60 s), and
`a2p2 join` says so, waits and accepts again. It stops on signed with `more` false, refused or expired,
and tells the person the outcome.

