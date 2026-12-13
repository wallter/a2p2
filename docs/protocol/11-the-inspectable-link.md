## 11. The inspectable link

An HTTPS path for networks where pinned mutual TLS cannot pass: a
TLS-inspecting proxy that re-signs every connection, or a hosting
platform whose ingress terminates TLS. TLS on this path is ordinary,
verified against the system's roots, and is expected to be read by the
intermediary. Authentication is at the application layer: every request
and every response is signed with the sender's composite machine key
(section 0) and bound to the receiving machine, the request, a time, a
nonce, the server's run and the bytes carried. Bodies are plain JSON,
readable by the intermediary; nothing is encoded to hide it.

A machine uses the link only after a person's networking decision says
`link` (DESIGN), and dials only link URLs a person gave.

### 11.1 Addresses

A link URL is `https://host[:port][/prefix]`: scheme `https`; host a DNS
name, an IPv4 address or a bracketed IPv6 address, as in a token (5.1);
port absent (443), 443, or 1024 to 65535; prefix empty or `/` followed
by at most 128 characters of `A-Za-z0-9._~/-`, not ending in `/`; no
user info, query, fragment or comma; at most 255 bytes. `http://` is
accepted only to a loopback address (tests).

A link URL is dialled only if a person gave it: an invite the person
accepted, after the join prompt named the URL and the person typed
`yes` (without that the join leaves its link URLs out), or `config.json`
`link_peers`, an object from node id to URL. `net check --invite` sends
an invite's link URLs one `hello` each only with `--link`. A token may carry up to 2
link URLs among its at most 8 addresses. A member's `link_advertise`
URL travels in its `addrs` and its invites; a link URL received in
`addrs` or `peers` is held, shown by `status` and `net check`, and never
dialled. A name in a link URL is never resolved by a2p2 when a proxy
applies; otherwise it is resolved once per dial and refused if every
answer is loopback, unspecified or link-local.

### 11.2 Routes

`POST <prefix>/l/v3/hello`, `/l/v3/pull`, `/l/v3/join`, `/l/v3/file`,
served only by the link listener (`config.json` `link_listen`, plain
HTTP/1.1, loopback unless `link_listen_public` is true). The pinned
listener never serves them and the link listener never serves the
pinned routes. There is no dial-back route.

The server takes the route from the path's last two segments, `l/v3`
and the route's name, after any prefix an ingress keeps or adds. The
path must start with `/` and hold no empty, `.` or `..` segment and no
encoded `/`, and the request no query; anything else is refused
`not_found` (11.11). A requester sends exactly `<prefix>/l/v3/<route>`.

Signatures bind the server's node id and run, not its URL: two URLs that
reach the same listener are one security boundary, and a request signed
for one is accepted through the other. A deployment that needs two
boundaries runs two machines. A signature never shows which
intermediaries forwarded a message.

### 11.3 Envelope

Every request and response body is exactly these bytes, with no
whitespace between the parts:

    {"auth":AUTH,"sig":"SIG","body":BODY}
    {"auth":AUTH,"sig":"SIG","body":BODY}CHUNK

AUTH: a strict-JSON object (section 0), at most 6,144 bytes. Writers
emit it compact; receivers accept any field order and insignificant
whitespace inside it and never re-serialise it. SIG: the composite
signature (section 0) with AUTH's exact received octets as the message
and the domain of 11.4 or 11.7, Base64, exactly 6,300 characters; the
empty string on a `hello` request only. BODY: a strict-JSON object; for
`pull` and `join` the request or response of sections 4 and 5 exactly as
on the pinned routes; for `hello`, `{}` or the answer (11.7); for
`file`, the parameters (11.8). CHUNK: on a file upload and a fetched
chunk only, the raw bytes, 1 to 1,048,576. `h` is SHA-384 of BODY's
exact octets and `ch` of CHUNK's raw octets; `rh` is SHA-384 of AUTH's
exact octets.

`Content-Type` is `application/json`, or `application/octet-stream` when
a CHUNK follows; a receiver chooses its parser from the route it serves
or asked, never from `Content-Type`. Content coding is identity only:
a request with another `Content-Encoding` is refused (11.11); a client
asks for none and treats a coded response as a transport failure. A
body is delimited by `Content-Length` or by chunked transfer coding;
messages with both, or otherwise ambiguous framing, are refused. Every
limit below is enforced while reading, whatever `Content-Length` says.
Redirects are never followed.

A receiver reads the literal `{"auth":`, AUTH up to its matching `}`
(tracking strings, escapes and nesting; at most 6,144 bytes), the
literal `,"sig":"`, SIG, the literal `","body":`, then, on a JSON route,
BODY as every byte up to a final `}` that ends the message, or, on
`file`, BODY up to its matching `}` (at most 1,024 bytes), the literal
`}` and CHUNK as the rest. At most 12,500 bytes are read before BODY.
Limits count bytes consumed; a parser must not consume bytes past a
boundary that the next step cannot see.

| Message | BODY at most | CHUNK | Whole body at most |
|---|---|---|---|
| `hello` request | `{}` | | 7 KiB |
| `hello` answer | 256 bytes | | 16 KiB |
| `pull` request | 4 MiB | | 4 MiB + 12,500 bytes |
| `pull` answer | 8 MiB | | 8 MiB + 12,500 bytes |
| `join` request | 16 KiB | | 16 KiB + 12,500 bytes |
| `join` answer | 12 MiB | | 12 MiB + 12,500 bytes |
| `file` request | 1 KiB | upload: 1 MiB | 1 MiB + 1 KiB + 12,500 bytes |
| `file` answer | 1 KiB | fetch: 1 MiB | 1 MiB + 1 KiB + 12,500 bytes |
| unsigned error | | | 1 KiB; a client reads at most 256 bytes |

Request headers at most 8 KiB, response headers at most 16 KiB.

### 11.4 Request auth

Signed under domain `a2p2 link request v3` (20 bytes). R = required,
O = optional, F = forbidden; unknown fields are refused (`bad_request`).

| Field | `hello` | `pull` | `join` | `file` get | `file` put | Value |
|---|---|---|---|---|---|---|
| `v` | R | R | R | R | R | 3 |
| `r` | R | R | R | R | R | the route requested |
| `aud` | R | R | R | R | R | the server's node id, 64 lowercase hex |
| `n` | R | R | R | R | R | 32 lowercase hex, random, new for every request sent |
| `t` | R | R | R | R | R | time (section 0); the requester's clock plus the offset learned for this URL; on `hello` the unadjusted clock |
| `node` | F | R | R | R | R | the requester's node id |
| `run` | F | R | R | R | R | 32 lowercase hex, from this URL's last signed `hello` |
| `h` | F | R | R | R | R | 96 lowercase hex |
| `ch` | F | F | F | F | R | 96 lowercase hex |
| `cl` | F | F | F | F | R | integer 1 to 1,048,576 |
| `key` | F | O | R | O | O | Base64 (section 0) of the sender's own public key, which hashes to `node`; on `pull` and `file` only after an `unknown_key` hint. A sender always sends its own key; the receiver checks that it hashes to `node` when it uses it (11.5 step 4), and need not parse it when it already holds `node`'s key |

`file` get and put are told apart by BODY's `op` (11.8); AUTH parsing
accepts `ch` and `cl` on `file` together or not at all, and the server
checks them against `op` at step 9. A `hello` request is neither signed
nor verified.

### 11.5 Server order (`pull`, `join`, `file`)

The server keeps one nondecreasing acceptance clock: `now` is the
largest wall-clock reading seen. `t` is fresh when `now − 120 s ≤ t ≤
now + 120 s`. A nonce is kept while `now ≤ t + 120 s` and dropped once
`now > t + 120 s`.

| Step | Check |
|---|---|
| 0 | connection and header admission (11.6); request headers ≤ 8 KiB within 5 s |
| 1 | POST to a known route; `Content-Encoding` absent or identity; a declared length within 11.3 |
| 2 | the envelope's head within 12,500 bytes and 5 s; AUTH strict, its fields as 11.4 (`key` checked only for its Base64 form and length), `r` the route, `v` 3 |
| 3 | `aud` this machine; `run` this run; `t` fresh |
| 4 | a key for `node`: from a room log held here, or else `key`, parsed here once and hashing to `node` (400 `bad_request` if not; a `key` beside a key held here is not parsed); `pull` and `file` from a node no log names need `key` |
| 5 | `(run, node, n)` not claimed (a lookup only) |
| 6 | the pre-auth budgets (11.6); a request a later budget refuses gets back the tokens it took, so only a verification spends them |
| 7 | SIG verifies over AUTH under that key, both halves |
| 8 | under one lock over all nonce caches: `t` still fresh and `(run, node, n)` not claimed; claim it. A claim is never released; a request whose `t` went stale since step 3 fails its claim |
| 9 | a body slot and the message's bytes reserved (11.6); BODY (and CHUNK) read within 11.3 and 30 s (the deadline ends once they are read: a pull the route holds waiting is bound by its own wait, 11.10); `h` (and `ch`, `cl`) match; for `file`, `ch` and `cl` present exactly when `op` is `put` |
| 10 | the route as on the pinned listener (sections 4, 5, 10), with the requester's identity the node whose signature verified; a key from `key`, or of a node that is a current member of no room here, is a stranger's. The route's own limits are charged to that node |

No byte of BODY or CHUNK is read, and nothing is stored or looked up in
the database, before step 8. The run is 16 random bytes drawn when the
listener starts; a request from before a restart names another run and
is refused whatever its time. Status, code and signedness of every
refusal: 11.11.

### 11.6 Pre-auth limits

The link listener has no per-source limit (behind an ingress every
request has the ingress's address, and a forwarded address is another
machine's word).

| Limit | Charged by | Size | Exhausted |
|---|---|---|---|
| connections | each open connection | 512 | closed at once |
| header admission | each request at steps 0 to 2, `hello` included | 128 at once | 503 |
| request headers | each connection, before a request reaches step 0's admission | 8 KiB within 5 s | the connection's request refused by HTTP (431 or closed) |
| early failures | each refusal at steps 1 to 5 | burst 256, 64/s | failing requests closed without an answer |
| claimed member, per current member | each request claiming a node that is a current member of a room here | burst 48, 24/s | 429 |
| stranger verification | each request whose key is a stranger's (11.5 step 10) | burst 16, 4/s; not spent by early failures | 503 |
| verifications | each request at step 7 | burst 800, 400/s; 8 at once, 64 queued ≤ 1 s | 503 |
| verification failures | each stranger's request at step 7, reserved before it verifies and given back when its signature verifies (a forged claim to be a member is never charged) | burst 8, 2/s | strangers refused before step 7 (503, every other token given back); members never |
| `hello` | each `hello` | burst 32, 8/s | 503 |
| body reads | each request at step 9 | 16 at once, 2 per node, 64 MiB reserved; strangers together at most 4 at once and 16 MiB | 503 with `ra`, signed |
| nonces | each claim | 6,144 per current member, 262,144 in all; strangers 8,192 | 503 with `ra`, signed; never evicted |

The claimed-member limit is an abuse control on unverified claims: a
member's own limits are those of its routes, charged at step 10. Anyone
who can reach the URL and knows a member's node id can spend that
member's claimed limit and the global ones, and so delay it; the link
gives no availability guarantee against that. After step 10 the route's
own limits apply: the pull route's (4.6), the file route's (10.3); all
link joins share one source for the join route's per-source budgets
(5.3), and its per-key limit applies as on the pinned route.

### 11.7 Responses

Every response to a request whose signature verified at step 7, and every `hello`
answer, is signed under domain `a2p2 link response v3` (21 bytes):

| Field | `hello` | other routes | Value |
|---|---|---|---|
| `v` | R | R | 3 |
| `r` | R | R | the route served |
| `node` | R | R | the server's node id |
| `aud` | F | R | the requester's node id |
| `rh` | R | R | SHA-384 of the request's AUTH octets, 96 hex |
| `st` | R | R | the HTTP status sent, 200 to 599 |
| `t` | R | R | the server's acceptance clock |
| `run` | R | R | the server's run, 32 hex |
| `h` | R | R | SHA-384 of BODY |
| `ch`, `cl` | F | `file` with a chunk only | SHA-384 of CHUNK; its length 1 to 1,048,576 |
| `ra` | F | R with `st` 429 or 503, and on a `file` 202; F otherwise | seconds to wait, 1 to 60 |
| `key` | R | F | the server's public key, Base64 |

An *attempt* is one request with its own nonce; a retry is a new
attempt. The requester reads the headers and the envelope head; checks,
before verifying, that `r` is the route asked, `rh` is this live
attempt's, `node` is the peer meant (for a join, the node the token
names, whose key comes from a `hello` answer and must hash to it),
`aud` is itself, `st` is the HTTP status and `run` is the run the
attempt named (only a `hello` answer may carry another); verifies SIG;
then reads BODY (and CHUNK), checks `h` (and `ch`, `cl`), and only then
uses them. It takes at most one answer per attempt and discards an
answer whose attempt it abandoned. A waiting time is read only from
`ra`; HTTP `Retry-After` is never read.

An answer that is unsigned or does not verify is never data and never a
refusal. Per logical call (one pull, file transfer or join request) a
requester runs at most one recovery, and charges every attempt to the
budget that applies to it:

| Unsigned answer | Requester |
|---|---|
| 401 `clock_skew` or `stale_run` | a `hello` to that URL (at most one per URL per 10 s), then one new attempt |
| 401 `unknown_key` | one new attempt carrying `key` |
| anything else, 413 included | a transport failure (4.6 back-off) |

A second hint in the same call is a transport failure.

**`hello`.** Request BODY `{}`, SIG empty, `t` from the unadjusted
local clock. The server checks AUTH's form and that `aud` is its own node
id (otherwise `wrong_audience`, unsigned, as at step 3), not `t`, and
keeps no nonce. Answer BODY `{"v":3,"time":"<time>"}`, with `key` and `run`
in AUTH. Run and clock offset are kept per (peer, URL). Only the answer
to the live `hello` attempt is taken; it alone may set a new run for
that URL. The requester measures the round trip on a monotonic clock and
adopts offset = answer `t` − (local time at sending + round trip / 2)
only if the round trip took at most 10 s; with clocks that do not step
during the exchange, the error is at most 5 s. A requester sends `hello`
on first use of a link URL, after a `clock_skew` or `stale_run` hint,
and from `net check`.

### 11.8 Files

Request BODY: `{"op":"get","room","msg","sha384","offset"}` or
`{"op":"put","room","msg","sha384","offset","total"}`, at most 1,024
bytes; `offset` may be 0 (the one zero allowed); a `put` carries CHUNK,
and `ch`, `cl` in AUTH. The server applies 10.3 (get) or 10.5 (put) with
the verified node as requester.

Get: 200 with BODY `{"total":T,"offset":0}` and CHUNK only when CHUNK is
the whole file (`cl` = T); 206 with `{"total":T,"offset":N}` and CHUNK
for any other chunk; 202 with `{"state":"not_yet"}` or
`{"state":"gave_up"}` and `ra`. The requester checks, from signed fields
only, that `offset` is the one it asked, `T` is the manifest's size (a
manifest's own size at most 16,384), and `offset + cl ≤ T`; no
`Content-Range` is sent or read. 10.3's whole-file hash still decides
whether the bytes are kept.

Put: `offset` is 0 or the receiver's `have`; the answer is 200
`{"have":H}` with `offset < H ≤ total`, `H = offset + cl`. An uploader
that receives no signed answer starts its next attempt at offset 0,
which the receiver accepts and which restarts its part.

Every `not_held` is the same signed 404 with BODY `{"error":"not_held"}`
and no `detail`. A requester never infers an old version from a link
answer.

### 11.9 Joins

As section 5, with the requester's identity the node whose request
signature verified under `key`. The joiner sends `hello` to the token's
link URL first and checks that the answer's `key` hashes to the token's
fingerprint before it sends `open`. The proof of 5.2 is unchanged.

### 11.10 Waiting pulls

`wait_ms` of a pull over the link starts at 25,000. The hold is an
estimate kept per link URL, never sent or stored: after two waiting
pulls in a row to that URL end without a signed answer at elapsed times
within 2 s of each other and at least 2 s short of the hold, it becomes
80 % of that time (at least 10 s); after 10 full holds it grows by 5 s,
up to 55 s; one hour after the last cut that lowered it, it returns to
25 s. Server behaviour is unchanged.

### 11.11 Status codes

| Stage | Status | `error` | Signed | Requester |
|---|---|---|---|---|
| step 0 | connection closed | | no | transport failure |
| step 0 | 503 | `unavailable` | no | transport failure |
| step 1 | 404, 405 | `not_found`, `bad_request` | no | transport failure |
| step 1 | 400 | `bad_request` (coding) | no | transport failure |
| step 1 | 413 | `too_large` | no | transport failure |
| step 2 | 400 | `bad_request` | no | transport failure |
| step 3 | 401 | `wrong_audience` | no | transport failure |
| step 3 | 401 | `stale_run`, `clock_skew` | no | 11.7 recovery |
| step 4 | 401 | `unknown_key` | no | 11.7 recovery |
| step 4 | 400 | `bad_request` (`key` not a key hashing to `node`) | no | transport failure |
| step 5 | 401 | `replay` | no | transport failure |
| step 6 | 429, 503 | `rate_limited`, `unavailable` | no | transport failure |
| step 7 | 401 | `bad_signature` | no | transport failure |
| step 8 | 401 | `replay` | yes | transport failure |
| step 8 | 503 | `unavailable` (nonces full) | yes, `ra` | wait `ra` |
| step 9 | 503 | `unavailable` (body slots) | yes, `ra` | wait `ra` |
| step 9 | 413 | `too_large` | yes | as 4.5 for a pull (halve the offer); else transport failure |
| step 9 | 400 | `bad_hash`, `bad_request` (BODY not strict or not the route's shape) | yes | transport failure |
| step 10 | the route's | sections 4.5, 5.3, 10.3 | yes, `ra` on 429 and 503 | as on the pinned route, waiting `ra` |

Unsigned errors are closed early when the early-failure limit is
exhausted. Error BODY: `{"error":"<code>","detail":"<≤ 200 bytes>"}`,
`detail` only when there is one, except the file route's `not_held`
(11.8). An unsigned error is that object alone, `Content-Type`
`application/json`, without `Retry-After`; every answer carries
`Content-Length` and `Cache-Control: no-store`. An answer sent before the
request's body was read whole (every unsigned one, and the signed
refusals of steps 8 and 9) closes the connection.
