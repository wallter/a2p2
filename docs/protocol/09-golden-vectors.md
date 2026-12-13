## 9. Golden vectors

Fixed test keys (each derived from a seed string by SHA-512 and SHA-384,
`testKey` in `internal/core/vectors_test.go`) and a fixed random source
(`cryptotest.SetGlobalRandom`, seed 3, so the hedged signatures are
reproducible) generate [these vectors](../../internal/core/testdata/vectors/).
The decoder tests check the expected outcomes. Each vector holds a wire
object, an expected id or code, and a one-line note; the keys of A, B and
C are known to the checker, as a room's log would give them. Another
implementation can check every id and refusal from the files alone; it
cannot reproduce the signature bytes without Go's random source, and
need not: any valid signature verifies.

| Name | Proves |
|---|---|
| `record-message` | a message with `to`, `parent`, `thread`, `choices`: id, signature, body hash |
| `record-message-everyone-ask` | `to` omitted, `ask_handled` |
| `record-first-links` | `seq` 1 with two `links` |
| `record-handled` | empty-body hash, no `b`, no `size` |
| `record-withdraw` | as handled |
| `record-replace` | `version`, `ref`, body `{"text"}` |
| `record-unknown-field` | an unknown top-level field is kept in the id and ignored |
| `record-key-order` | same fields in another order: a different id, still valid |
| `entry-create`, `entry-add`, `entry-add-from`, `entry-remove`, `entry-admin`, `entry-add-from-history` | one per kind; `from` with two authors; `create` carries the author's key, `add` and `admin` the target's |
| `record-signature-halves-mixed` | valid: the ML-DSA-87 half of one signing and the P-384 half of another, of the same header |
| `record-message-files`, `record-replace-files`, `record-files-on-handled`, `record-files-malformed`, `manifest-*` | section 10 |
| `bad-wire-extra-key` | S1 |
| `bad-base64-unpadded`, `bad-base64-pad-bits`, `bad-base64-newline` | S2 |
| `too-large-header` (4,609 bytes at `seq` 2), `too-large-body`, `bad-signature-length` (4,722 bytes) | S3 |
| `bad-utf8`, `bad-utf8-lone-surrogate` | S4 |
| `bad-json-duplicate-key`, `bad-json-duplicate-after-unescape`, `bad-json-trailing`, `bad-json-too-deep`, `bad-field-leading-zero` | S5 |
| `bad-field-null`, `bad-field-false`, `bad-field-empty-array`, `bad-field-float`, `bad-field-exponent`, `bad-field-too-big`, `bad-field-uppercase-hex`, `bad-field-time` | S6 |
| `bad-field-forbidden-ref-on-message`, `bad-field-missing-prev`, `bad-field-links-unsorted`, `bad-field-to-duplicate`, `bad-field-ask-with-to`, `entry-key-not-target` | S7 |
| `bad-body-handled-nonempty` | S8 |
| `bad-body-hash`, `bad-body-size`, `bad-body-blank-text`, `bad-body-unknown-field`, `bad-body-empty-b` | S9 |
| `record-handled-empty-b`, `record-wire-whitespace` | valid: an empty `b` on a record without text; whitespace around the wire object |
| `author-not-admitted` | A1 (checked by the caller, not by `internal/core`) |
| `bad-version` | V1 (`v` 2) |
| `wrong-room` | R1 |
| `bad-signature`, `bad-signature-p384-half`, `bad-signature-mldsa-half`, `entry-bad-signature-p384-half` | G1 `bad_signature`: another key; one half changed, the other intact |
| `entry-unknown-key` | G1 `unknown_key`: a `remove` by a machine no entry carries the key of |
| `entry-second-create` | C1 |

