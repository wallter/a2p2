## 0. Conventions

| Item | Format |
|---|---|
| Machine key | a composite key (below): ML-DSA-87 and ECDSA P-384 |
| Public key | 2,689 bytes: the ML-DSA-87 public key (FIPS 204 encoding, 2,592 bytes) ‖ the P-384 public key as an uncompressed SEC 1 point (`0x04` ‖ X ‖ Y, 97 bytes). Base64 when carried in JSON (3,588 characters) |
| Node id | 64 lowercase hex: the first 32 bytes of SHA-384(`a2p2 node v3` ‖ `0x00` ‖ public key) |
| Short node | first 8 hex of the node id (display only) |
| Key fingerprint | the node id's 32 bytes |
| Record id, entry id | 64 lowercase hex: the first 32 bytes of SHA-384(domain ‖ `0x00` ‖ signed bytes exactly as received) |
| Hash | 96 lowercase hex: SHA-384 of the bytes named (bodies, files, manifests, digests, sums, terms, invite secrets) |
| Domains | ASCII, no terminator: `a2p2 record v3` (14 bytes) for records, `a2p2 entry v3` (13) for entries, `a2p2 node v3` (12) for node ids, `a2p2 tls key v3` (15) for the certificate binding and `a2p2 session v3` (15) for the session proof (peer link, below); `a2p2 link request v3` (20) and `a2p2 link response v3` (21) for the inspectable link (section 11) |
| Signature | 4,723 bytes: composite, below |
| Room id | `r_` + 32 lowercase hex (random) |
| Epoch | 16 lowercase hex, not all zeros |
| Time | `YYYY-MM-DDTHH:MM:SS.mmmZ`, UTC, exactly 24 characters |
| Integer | JSON number matching `0\|[1-9][0-9]*`, at most 2^53−1; no sign, fraction or exponent |
| Agent label | `^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$` |
| Agent id (local API, tools) | `<label>@<short node>` |
| Base64 | RFC 4648 section 4 alphabet, `=` padding required, pad bits zero, no whitespace or line breaks |

Headers, entries, bodies and all peer requests and responses use
**strict JSON** (RFC 8259, UTF-8 without BOM).

- Reject invalid UTF-8 and `\u` escapes that form a lone surrogate.
- Compare case-sensitive keys after unescaping. Reject duplicate keys at
  any depth. More than 16 levels in signed JSON is `bad_json`.
- Reject `null` at any depth. Unknown top-level fields can hold any other
  value.
- Writers emit compact JSON in any field order and omit zero, empty,
  false or absent values. Receivers accept insignificant whitespace and
  parse by name. A known field with zero, an empty string, an empty
  array or `false` is an error.
- Store and pass on the exact signed bytes.

**Composite signature.** RFC 10073 (draft-ietf-lamps-pq-composite-sigs),
combination MLDSA87-ECDSA-P384-SHA512, with the ECDSA half in a fixed
encoding. To sign message M (the header bytes) under domain D (`a2p2
record v3`, 14 bytes, or `a2p2 entry v3`, 13 bytes; the peer link's two
domains below are 15 bytes each; the inspectable link's are in section
11):

1. M' = `CompositeAlgorithmSignatures2025` (32 ASCII bytes) ‖
   `COMPSIG-MLDSA87-ECDSA-P384-SHA512` (33 ASCII bytes) ‖ one byte, the
   length of D ‖ D ‖ SHA-512(M) (64 bytes).
2. s1 = ML-DSA-87.Sign(ML-DSA private key, M', context string
   `COMPSIG-MLDSA87-ECDSA-P384-SHA512`): 4,627 bytes. Hedged (randomized)
   signing; deterministic is also valid.
3. (r, s) = ECDSA P-384 signature of SHA-384(M'), randomized or RFC 6979;
   s2 = r ‖ s, each as 48 bytes big-endian: 96 bytes. RFC 10073 encodes
   this half as DER; a2p2 does not (D75), so a signature has one length.
4. The signature is s1 ‖ s2, 4,723 bytes.

A signature is valid only if s1 verifies under the ML-DSA-87 key and
(r, s) under the P-384 key, both over the same M'; a verifier checks both
halves whatever the first gives. A signature with one good half and one
bad half is `bad_signature`. Both halves verify over M' alone, so halves
of two valid signatures of the same M by the same key also verify
together; no id depends on a signature.

**Keys.** Records and entries name their author by node id only. A
verifier finds the author's public key in the room's log: the `create`
entry carries its creator's (`key`), and every `add` and `admin` its
target's, each checked to hash to that node id (section 3). A key that
hashes to a node id is that node's key, wherever it was read, so a
verifier may build its lookup from every entry it holds or is checking,
verified or not, and use each key for its own node id only. A machine
also learns a key from a link whose session proof it checked (peer link,
below): the machine key the certificate binds, which hashes to the node
id the connection proves. An admin's machine learns a joiner's key that way and
carries it in the `add` it signs. A record or entry whose author's key is
not known when it is checked is refused `unknown_key` (G1).

**Peer link.** TLS 1.3 only. Key exchange SecP384r1MLKEM1024 only
(IANA group 4589), offered and accepted by both sides, with no other
group and no fallback. Cipher suite `TLS_AES_256_GCM_SHA384` only.

*Certificate.* Each side presents one certificate: X.509 v3, self-signed
with ML-DSA-87 by a **TLS key**, an ML-DSA-87 key that is not a component
of the machine key (RFC 10073 section 9.3 forbids using a composite's
component alone). a2p2 makes a new TLS key for each process and never
writes it down. The certificate's subject CN is the node id; it has no
subject alternative name. One non-critical extension, OID
`2.25.1937246109`, binds the TLS key to the machine key: its value is the
DER of `SEQUENCE { key OCTET STRING, sig OCTET STRING }`, `key` the
machine's public key (2,689 bytes) and `sig` its composite signature
(4,723 bytes) under domain `a2p2 tls key v3` of the certificate's
ML-DSA-87 public key (2,592 bytes, FIPS 204 encoding). The handshake's
CertificateVerify is signed by the TLS key (scheme `mldsa87`, 0x0906). A
receiver accepts the certificate, during the handshake, only if it is
the one certificate sent, its key is ML-DSA-87 and signs it, it has
exactly one binding extension and no alternative name, the binding's key
is a valid machine key whose ML-DSA-87 half is not the TLS key, its
signature verifies, and the CN is that key's node id. The node id so named is what a dialler checks against the peer
it meant (its pin) inside the handshake. After the handshake each side
checks the version, suite and group are those above.

*Session proof.* The handshake proves only the TLS key. Before any HTTP,
each side proves it holds the whole machine key for this TLS session,
in one round trip, inside the TLS stream:

| Step | Bytes | Content |
|---|---|---|
| client → server | 4,724 | `0x03`, then the client's proof |
| server → client | 4,724 | `0x00`, then the server's proof |
| or server → client | 1 | a refusal, then the connection is closed: `0x01` the first byte was not `0x03` (no proof, for example an HTTP request); `0x02` the proof does not verify |

A proof is the composite signature (4,723 bytes), domain `a2p2 session
v3`, of 113 bytes: the role (`0x01` client, `0x02` server) ‖ the
signer's node id (32 bytes) ‖ the other side's node id (32 bytes) ‖ the
TLS exporter of the connection (RFC 8446 section 7.5, label
`EXPORTER-a2p2 session v3`, empty context, 48 bytes). Each proof is
checked under the machine key the other side's certificate binds. The
server reads and checks the client's proof before it signs its own; the
client checks the server's before it writes anything else. A proof made
for another connection, for the other role, naming another machine, or
by another key fails. The whole exchange shares the handshake's limit
(5 s on the server, section 4.6); a server that answers neither way is a
transport failure to the client, like a refusal. A connection whose
client sent no good proof is never given to a route and never counts as
a member's (4.6). The node id so proven is the requester's identity for
every route; nothing in a request names it. Validity dates are not
checked.

Peer routes are `/p/v3/join`, `/p/v3/pull`, `/p/v3/dialback` and
`/p/v3/file/`. A machine of wire version 2 fails the handshake.

A peer's key is its node id, learned from the room log or an invite token;
every outbound TLS connection is pinned to it. Addresses are hints, learned
from the token, a peer's `addrs`, and `peers` in responses, stored per
node (`peer_addrs`, section 8) and tried most recent success first. At most
8 per node; an address a node reports for itself takes a slot before one
heard from a third party; one that has failed for 24 hours and at least 5
attempts is dropped. Dials to addresses that have never completed a pinned
handshake share one budget for the daemon (2 a second, burst 8), and each
peer has a share of it (one every 2 s, burst 4).

A link URL (5.1) in a peer's `addrs` or in `peers` is held (at most 2 per
node, in memory) and never dialled: it is shown, and a person adopts it
with `link_peers`. A machine puts its own `link_advertise` URL in its
`addrs` while networking is on, within the 8; the rule below is for
host:port addresses.

An address in a peer's `addrs` or in `peers` is kept and dialled only if
it is `host:port` as in a token, with a port of 1024 or more or 443, and
its host is either an IP address that is not loopback, unspecified, in
`0.0.0.0/8`, multicast, broadcast, link-local or zoned, and not an IPv6
form carrying such an IPv4 address (NAT64 `64:ff9b::/96`, 6to4
`2002::/16`) or any IPv4 address (`64:ff9b:1::/48`, IPv4-compatible,
IPv4-translated); or a name that is not `localhost` and does not end in a
number. Loopback is refused whoever lists it and however the peer
connected. A name is looked up at the dial, once, and only the addresses
it gives that pass the same rule are dialled. Addresses from a token the
person pasted and accepted are dialled as given, and only those: an
address that completed a pinned handshake with the peer is still checked
by the rule. The same rule applies
to file transfers, dial-back requests and `net check` of members; an
address a person types for `net check HOST:PORT` is dialled as typed.
Nothing on the wire changed: an address the rule refuses is dropped, not
refused, so a peer of any version that sends one is answered as before.

