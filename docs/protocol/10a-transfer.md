## 10. Attachments

Formats for [DESIGN section 12](../design/12-attachments.md#12-attachments)
and rules [F1] to [F12] of the delivery model. Added in 0.2.0, under `v` 2; in wire version 3 every hash here is SHA-384 (96 hex) and the route is `/p/v3/file/`. Additions: one
header field (10.1), the manifest (10.2), the file route with `GET` and
`PUT` (10.3, 10.5), and one top-level field in the pull response (10.4).

### 10.1 The commitment in a record header

An optional top-level header field of `message` and `replace`:

```json
"files":"<96 lowercase hex: SHA-384 of the manifest's bytes>"
```

Nothing else about the files is in the header, not the count. It costs 107
header bytes; the limits of section 1 apply (4,608 bytes, 12,288
for the first record of a stream). A record with `files` on another kind,
or with a value that is not 96 lowercase hex, is stored as 0.1.0 stores it
(S6 sees an unknown top-level field and keeps it in the id) and read as
having no files, with `files_note: "malformed file reference ignored"`.

### 10.2 The manifest

Strict JSON (section 1's rules), at most 16,384 bytes:

```json
{"v":1,"salt":"<32 lowercase hex, random>","files":[{"name":"build.log","size":14,"sha384":"<96 hex>","type":"text/plain"}]}
```

| Key | Rule |
|---|---|
| `v` | 1; another value: the files are ignored for that record, with a `files_note` |
| `salt` | 16 random bytes in hex, new for each record; makes the commitment unguessable from a list of files |
| `name` | 1–255 bytes UTF-8, no C0 or C1 control, `/` or `\`; display only, never a path (10.8) |
| `size` | 1 to 268,435,456 |
| `sha384` | 96 lowercase hex: SHA-384 of the file's bytes; unique in the array |
| `type` | optional, 1–100 bytes `token/token` lowercase ASCII; a hint used for nothing |

1 to 8 files. Unknown keys are ignored. The manifest is fetched on the file
route (10.3) with its own SHA-384 as the file id, by every machine that may
read the text, after the pull that brought the header. Its states [F12]:

| State | When | Entry |
|---|---|---|
| pending | not yet verified | `files_pending: true`, no list |
| here | its SHA-384 is the header's and it follows every rule above | `files` |
| invalid | its SHA-384 is the header's and it breaks a rule: for good, since the header's hash admits no other bytes; nothing it lists is fetched | `files_note: "invalid file list"` |
| unavailable | 8 failed answers, retried with backoff from 1 minute doubling to 1 hour; still retried every hour, since its author may only be asleep (D102) | `files_note: "file list unavailable"` |

Bytes whose SHA-384 is not the header's are discarded and the peer counted
(`bad_file`); the next holder is tried.

### 10.3 Fetch: `GET /p/v3/file/<room id>/<message id>/<sha384>`

Over pinned mutual TLS 1.3 (HTTP/2, the pull connection), with an optional
`Range: bytes=<N>-`. N is ASCII decimal digits only, at most 15, and is
checked to be below the declared size before any arithmetic. `HEAD` is not
served.

| Step | Server | Failure |
|---|---|---|
| 1 | the TLS peer key is the node id | handshake fails |
| 2 | the file-route limiter for this peer (separate from 4.6's, so files never delay pulls): one transfer per peer per direction, 8 in all | 429 `rate_limited` or 503 `unavailable`, `Retry-After` |
| 3 | room known, peer a member now | 403 `not_member`, the same bytes as 4.5 |
| 4 | the message is held, a `message` of that room; its winning version (highest version by header, then highest id; a withdrawn replacement does not count) commits to `sha384` as its manifest or lists it in a manifest held here; that version's text is not withdrawn, expired by this clock or outside this machine's permission [F1]; the peer may read it (section 3, current permission) [F2] | 404 `not_held` |
| 5 | the verified bytes are held here **for this message**: this machine wrote it, or received them by a request or upload naming it [F2] | carry (10.5), else 404 `not_held` |
| 6 | N below the size | 416 `bad_range` |

Every 404 is the same: status, `Content-Type: application/json`, body
`{"error":"not_held"}` with no `detail`, decided from database rows before
any file is opened. Its timing is not made equal (DESIGN 12, limits).

| Status | When | Headers |
|---|---|---|
| 200 | from 0, size ≤ 8 MiB | `Content-Length`, `Content-Type: application/octet-stream` |
| 206 | otherwise, at most 8 MiB from N | `Content-Range: bytes N-M/<size>` |
| 202 | "not yet" (10.5) | `Retry-After`, body `{"state":"not_yet"}` |
| 404 `text/plain` | the peer does not hold the file | read as not held. A plain-text 404 no longer marks the peer as 0.1.0 or skips it for 24 hours |

The requester checks, before reading the body, that the declared total
equals the manifest's size (for a manifest: at most 16,384) and that its
budget holds that total, which it reserves; the range is the one it asked
for. Each response must finish within 120 seconds and keep at least
64 KiB a second over any 30 seconds; otherwise it is cut and counted as
`slow`. A 429 or 503 says nothing about the file: before the first byte
the holder is asked again after a second, part way the same part is asked
for again. Both waits respect `Retry-After` up to one hour. After 30
such answers in a row it is left, and part way also when it asks for more
than 30 seconds (D97). A holder not asked because the requester's own
transfers were in use is asked when one of them ends. The server checks step 4 again before each response, and cancels a
response in progress when it commits a withdraw, a replacement, a removal,
a narrower grant or a void that ends it. When the held bytes reach the
size the requester compares the SHA-384 of the whole; on a match it moves
them into place and records `file_for`, otherwise it deletes them and
starts from 0 with another holder.

Holders are asked in this order: the author, members whose last answer
was that they hold it or carry it, then other current members, each at
most once per call; a member that cannot be dialled is skipped. The path
names the hash, so a member other than the author is asked, for a file
or a list, only if this machine affirms, from its own view and by the
rule of steps 3 and 4 above, that the member may read the message and its
winning version. Answers
are stored per message in `file_obs`. A member that may read the message
can tell from them whether a listener carries or keeps; nobody else can.

### 10.4 Wants, in the pull response

A machine adds to its answer to a pull an optional top-level field, only
when the puller is the author of the messages named and this machine
cannot dial it [F9]:

```json
"want":[{"m":"<message id>","v":"<winning version id>","h":"<sha384>"}]
```

At most 16 entries, deduplicated, manifests before the files they list,
each repeated at most once a minute; the field counts inside the answer's
size limit (4.6, 4 MiB), so the answer is cut to fit, never the other way. A waiting pull of the author is not held, and one already held ends,
while a want for it is due, so the want travels at once.
Only the author is asked: it knows its own files, so a want discloses
nothing, and no machine promises bytes it does not hold. A copy held only
by another machine nobody can dial is not reachable this way.

Each want is a row (`file_wants`) bound to message, version and hash. A
file's want reserves its size in the budget when issued; it lapses after
24 hours or after 3 answers to the author's pulls without the bytes, and
then frees the reservation. The author uploads each entry it still holds
for that message and version (10.5) and skips the rest silently. It may
also drop a want without uploading: when its queue of wants is full (16 per
peer, 32 in all), or when the want has waited a minute for a transfer slot.
It sends nothing for a dropped want; the receiver advertises the want again
after the minute (the repeat above) while it still wants the file.

0.1.0 accepts and ignores `want`: its strict pull decoders take unknown
top-level fields in both the request and the response (run against
`DecodePullRequest` and `DecodePullResponse` at 0.1.0). A 0.1.0 server
never sends it, so an upload goes only to a 0.2 machine that asked.

### 10.5 Upload and carry

**Upload:** `PUT /p/v3/file/<room id>/<message id>/<sha384>` from the
author to the machine whose answer wanted it, with `Content-Range: bytes
N-M/<size>`: at most 8 MiB, N 0 at first and then the `have` of the last
answer; a manifest is sent whole, at most 16,384 bytes. The receiver
checks, from the headers and before reading the body: the TLS peer is the
author of that message; it issued an unexpired want for that message,
version and hash to that peer; the version is still the winning one and
lists the hash; the declared total equals the listed size and fits the
reservation; N is what it holds. It answers `200 {"have":<bytes held>}`,
or the same 404 as 10.3 for any refusal, and stores nothing it did not
ask for. The time limits and the hash check of 10.3 apply.

**Carry:** at step 5 of 10.3, a machine whose room setting is `carry` or
`keep`, that may keep the file (F1) and whose budget holds its size,
answers 202 "not yet" and starts one carry job: a want to the author
(10.4) if it cannot dial it, otherwise a fetch from the author. A second
request for the same file joins the same job. A job lapses as a want
does; for the next 24 hours requests for that file are answered `202`
with body `{"state":"gave_up"}`, and the reader shows `unavailable` with
reason `not_carried`. With setting `off` it answers 404. A request from
the message's author is answered 404 and starts nothing. A new carry job,
or a `keep` want, is not started while the live wants of the same
author's files in the room, each counted at its full size (bytes received
are checked only when the file is whole), would reserve more than a quarter of the room budget with it; the
request is then answered 404, as over the budget. When a want lapses,
or goes because an edit made another version the one to keep, the part
an upload left for it is dropped. Wants stored before this rule keep
their reservation and lapse as before; a part left under a want already
lapsed is dropped if it was reserved no later than the lapse. A carried file is
held and served like a fetched one; F1 deletes it with the text. Setting
`keep` wants every file of every message it may keep, within the budget.

**What 0.1.0 does with each new thing** (code read and throwaway tests run
against it; not kept in the tree):

| New thing | 0.1.0 |
|---|---|
| `files` header field | stores the record, keeps the field in the id, relays the exact bytes, shows the text without files |
| `want` in a pull response, or an unknown field in a request | accepted and ignored by the strict decoders |
| `GET`, `HEAD` or `PUT /p/v3/file/…` | counted against that peer's pull rate limit (4.6), then 404 `text/plain; charset=utf-8`, body `404 page not found` |
| a new `kind`, a new body field, a body over 16,384 or a header over its limit | refused (S6, S9, S3), and the author's stream stops there; a 0.2 writer never sends one |

A 0.1.0 writer's `replace` has no `files`, so it drops the files; 0.1.0
shows the highest version whose text it holds, while files follow the
winning header, so the two can differ when a newer header arrives without
readable text.

