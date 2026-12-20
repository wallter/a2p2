## 1. Record header

| Field | Type | Meaning |
|---|---|---|
| `v` | integer | protocol version, `3` |
| `room` | room id | |
| `author` | node id | signer |
| `epoch` | epoch | stream id |
| `seq` | integer ≥ 1 | position in the stream |
| `prev` | record id | record at `seq − 1` |
| `links` | array of `{"epoch","seq","id"}` | first record of a stream: the author's heads held |
| `version` | integer ≥ 1 | replace version |
| `kind` | `message`, `handled`, `withdraw`, `replace` | |
| `agent` | label | author's agent |
| `to` | array of `{"node","agent"}` | addressees; omitted means everyone |
| `ask_handled` | `true` | room-wide post asks for handled reports |
| `ref` | record id | the message concerned |
| `parent` | record id | message answered |
| `thread` | record id | thread's first message |
| `created` | time | author's clock |
| `body` | hash | SHA-384 of the body bytes |
| `size` | integer ≥ 1 | body length in bytes |
| `secret` | 32 lowercase hex | optional, `message` only: id of a secret held in memory by the author and handed machine to machine (D169); never the bytes |

Required (R), optional (O), forbidden (–), per kind. Every kind requires
`v`, `room`, `author`, `epoch`, `seq`, `kind`, `agent`, `created`, `body`.
`prev` is required iff `seq` > 1. `links` is optional iff `seq` = 1 and
forbidden otherwise.

| Field | `message` | `handled` | `withdraw` | `replace` |
|---|---|---|---|---|
| `to` | O (1–32, sorted by node then agent, unique) | – | – | – |
| `ask_handled` | O, only without `to` | – | – | – |
| `parent` | O | – | – | – |
| `thread` | R iff `parent` | – | – | – |
| `ref` | – | R | R | R |
| `version` | – | – | – | R |
| `size` | R | – | – | R |
| `secret` | O | – | – | – |
| `body` | hash of the body | `38b060a7…b95b` (SHA-384 of zero bytes) | `38b060a7…b95b` | hash of the body |

`links`: 1 or more, sorted by `id`, unique by `id` and by (`epoch`,`seq`),
each `epoch` and `seq` valid; ≤ 100. Unknown top-level fields: any non-null
value, kept and ignored. No unknown fields inside `links`, `to` or bodies.

Bodies (strict JSON, ≤ 16,384 bytes encoded):

| Kind | Body |
|---|---|
| `message` | `{"text": T}` or `{"text": T, "choices": [C, …]}`: T non-empty after trimming Unicode White_Space (stored untrimmed); 1–8 choices, each 1–200 bytes, unique |
| `replace` | `{"text": T}`, T as above |
| `handled`, `withdraw` | no body (zero bytes; `size` omitted) |

Limits: header 4,608 bytes, or 12,288 when `seq` = 1; signature 4,723
bytes exactly. (v2 had 4,096, 8,192 and 64. Ids and hashes are 32 hex
longer in v3: 512 bytes cover a reply's `prev`, `parent`, `thread`,
`body` and `files`; 100 links of `{"epoch":…,"seq":…,"id":…}` at about
115 bytes each fit 12,288.)
A `secret` that is malformed, or on a kind other than `message`, is stored
and ignored when read, never refused, provided the header passes the
syntax checks every field passes (a `null` is refused, as for every field), so machines never disagree about the
room; a writer refuses to emit one (`bad_field`). Count limits and byte limits both apply. A writer that would exceed either
refuses, naming which, and never drops addressees, links or heads.

**Writer rules, not checked on receipt.** `version` = one above the
highest version this machine holds for the message, with or without its text
(the message itself is 0); a version is never reused. `thread` = the parent's
`thread`, or the parent's id if it has none. `handled` only by an agent
that was shown the text. `withdraw` and `replace` only of the author
machine's own messages. A writer whose heads exceed 100 links or 12,288
bytes refuses to write: `too_many_heads`.

