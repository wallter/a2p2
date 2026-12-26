## 2. Receiving a record

The wire object is `{"h": base64(header), "s": base64(signature), "b":
base64(body)}`. Omit `b` when sending no text. Run the checks in order. The
first failure gives the code and prevents storing the record.

**Syntax**

| # | Check | Code |
|---|---|---|
| S1 | wire object is strict JSON with keys `h`, `s`, optional `b` only, each a string | `bad_wire` |
| S2 | each is valid Base64 (section 0) | `bad_base64` |
| S3 | signature is 4,723 bytes; header ≤ 4,608 bytes (12,288 if it parses with `seq` 1); body ≤ 16,384 bytes. The wire object's own size is bounded by the enclosing request (4.6): at most 44,560 bytes for a record at every limit (16,384 + 6,300 + 21,848 Base64 characters and framing) | `too_large` |
| S4 | header is valid UTF-8 with no lone surrogate | `bad_utf8` |
| S5 | header is one strict JSON object, no duplicate keys, nothing after it | `bad_json` |
| S6 | every field has its type and format (section 0, 1); no `null`; no present zero, empty or `false` | `bad_field` |
| S7 | required and forbidden fields for its kind and `seq`; `to`, `links` order and uniqueness | `bad_field` |
| S8 | `handled`, `withdraw`: `b` absent or empty, `body` = SHA-384 of zero bytes | `bad_body` |
| S9 | `b` present: length = `size`, SHA-384 = `body`, body is valid per kind (section 1). `b` present but empty on a `message` or `replace` | `bad_body` |

**Version, room, admission, signature**

| # | Check | Code |
|---|---|---|
| V1 | `v` = 3 | `bad_version` |
| R1 | `room` = the room of the request or response it arrived in | `wrong_room` |
| A1 | `author` in `Admitted` here (DESIGN 2) | `author_not_admitted` |
| G1 | the author's key is known (section 0, keys) | `unknown_key` |
| G1 | the key hashes to `author`, and both halves of the composite signature (section 0) verify over the header bytes as received under domain `a2p2 record v3` | `bad_signature` |

**Placement** (outcome, not an error code sent anywhere)

| # | Condition | Outcome |
|---|---|---|
| P1 | `created` > own clock + 24 h | not stored now: `future` |
| P2 | id held, no text held, `b` present, text wanted here and permitted | text stored |
| P3 | id held otherwise | nothing |
| P4 | `seq` ≤ contiguous position, different id held there | `fork`: kept as evidence, not stored |
| P5 | `seq` ≠ contiguous + 1 | nothing: `not_next` |
| P6 | `prev` ≠ id held at `seq − 1` | `fork` |
| P7 | a link (room, author, epoch, seq, id) not held | nothing: `link_missing` |
| P7b | storing it would leave the author with more than 16 heads in the room (streams with a held record that no first record of the same author links at their last held position) | nothing: `too_many_heads` |
| P8 | otherwise | stored [R4]; text kept or dropped per [R6] |

P7b is a rule of the receiver and nothing a sender can see or tell apart
from `link_missing`: the wire is unchanged. It bounds what a grant's `from`
can have to carry (PROTOCOL 3): a first record that links the heads it
follows never adds one, so an author that links what it holds never meets
it; one whose clock was ahead leaves out what P1 holds back (DESIGN 2, D239). Records received together in one page or offer are held to it as a whole: if a record of the batch is refused here, the batch is placed again with the bound off and kept only when no author is over it afterwards, so a merge is stored with the branch it links. A record refused here is not stored and is offered again on every pull,
like one whose links are missing; the author's later records of that
stream wait behind it as `not_next`.

References are resolved after storing, and again whenever a target
arrives: `ref` must be a `message` of the same room (for `withdraw` and
`replace` by the same `author`; for `handled`, one whose `to` names
`{author, agent}`, or with no `to` and `ask_handled`); `parent` must be a
`message` of the same room whose `thread` (or id) equals `thread`. A
record whose reference fails has no effect (stored as `bad_reference`; `trace`
does not print it); a
reply that fails is shown without a parent.

Refusals are not counted or stored (since D89 nothing writes `refusals`); nothing is sent back. `trace` shows none of them. A
second record at a held position (`fork`) is kept in `forks` as evidence;
`a2p2 status` shows how many positions of a room hold some, not the records.

