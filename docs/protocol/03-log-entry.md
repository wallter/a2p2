## 3. Log entry

| Field | Type | Meaning |
|---|---|---|
| `v` | integer | `3` |
| `room` | room id | |
| `author` | node id | signer |
| `seq` | integer ≥ 1 | per author, no gaps |
| `prev` | entry id | the author's entry at `seq − 1` |
| `parents` | array of entry ids | entries the signer had accepted, sorted, unique, 1–64; includes `prev` |
| `kind` | `create`, `add`, `remove`, `admin` | |
| `target` | node id | |
| `label` | string, 1–64 bytes UTF-8 | room label |
| `name` | label | target's label (display) |
| `history` | `true` | grantee may read earlier history |
| `from` | object `{"<node id>": ["<record id>", …]}` | signer's heads per author; ids sorted, unique, 1–16 per author; ≤ 64 authors |
| `created` | time | display only |
| `key` | Base64 of a public key (section 0) | `create`: the author's own; `add`, `admin`: the target's |

| Field | `create` | `add` | `remove` | `admin` |
|---|---|---|---|---|
| `seq` | 1 | ≥ 1 | ≥ 1 | ≥ 1 |
| `prev` | – | R iff `seq` > 1 | R iff `seq` > 1 | R iff `seq` > 1 |
| `parents` | – | R | R | R |
| `target` | – | R | R | R |
| `label` | R | – | – | – |
| `name` | – | R | – | O |
| `history` | – | O | – | O |
| `from` | – | O | – | O |
| `key` | R, hashes to `author` | R, hashes to `target` | – | R, hashes to `target` |

`key` is checked at S6 (Base64 of exactly 2,689 bytes, an ML-DSA-87 key
the decoder accepts and a point on P-384) and S7 (present where the table
says, and hashing to its node id: `bad_field`, field `key hash`). A
writer takes the target's key from the room's log, from entries it signs
in the same approval, or from the target's TLS handshake (section 0,
keys), and refuses to sign a grant without it.

Every grant that admits carries `from`, the signer's heads per author when
it signed, with or without `history`; it is omitted only when empty. `from`
is where the new machine's agents start reading; `history` decides only
whether text at or before it is readable. On an `admin` whose target was
already a member in the signer's view, `history` and `from` are ignored:
promotion does not change a permission. A grant that would need more than
16 heads for one author is refused by the writer, naming the author; a receiver does not store a
record that would give an author a 17th head (receiving a record, P7b), so a
grant does not meet the limit. Entry
header ≤ 81,920 bytes (v2: 16,384), so every grant the counts allow fits:
the largest, an `admin` with 64 parents, `from` at 64 authors of 16 heads
(73,025 bytes), the `key` (3,590), `seq` 2^53−1 and a 64-byte `name`, is
81,371 bytes. Wire object `{"h": …, "s": …}` (no `b`): at most 115,543
bytes (109,228 Base64 characters of header, 6,300 of signature, and the
framing); the enclosing request or page bounds it (4.6).

Receiving an entry, in order:

| # | Check | Code |
|---|---|---|
| S1–S7 | as for records, with this section's fields | as for records |
| V1, R1 | as for records | as for records |
| C1 | `create`: its id is the room's pinned create id (set at creation, or from the join preview) | `second_create` |
| G1 | the author's key: for `create`, its own `key`; otherwise from the room's log or the entries of the same batch (section 0, keys) | `unknown_key` |
| G1 | composite signature by `author` under domain `a2p2 entry v3` | `bad_signature` |
| C2 | `seq` > 1: `prev` held, same `author`, `seq` one below; otherwise held until it is | held |
| C3 | then `members.Machine.Receive` (positions, forks, settlement) | |

C2 runs before a position is reserved or fork evidence recorded. The log
index keeps both entries of a fork.

**Frontier and current permission.** A machine's current permission comes
from the effective grants of its current membership period (after its
latest effective removal). If any of them has `history`, and none lacks
it, the machine may read everything. Otherwise the frontier is the union,
per author, of the `from` heads of those without `history`; a record by A
is hidden (header only, no text) when it is at or before some head in the
union through `prev` and `links`. A head that is not held, or a relation
that cannot be decided, keeps that author's text unreadable and waiting:
a reader's cursor does not pass it, so nothing is skipped if it becomes
readable (fail closed for reading, not for the cursor). A member with no
usable grant (permission closed) is given no text at all.
`members.Resolve` exposes, per member, the ids of these grants.

