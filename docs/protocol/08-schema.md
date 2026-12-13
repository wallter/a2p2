## 8. Schema: baseline 18 and later migrations

A new database is made in one step at schema version 18 (`user_version`;
`application_id` 0x61327033, "a2p3"), the baseline in `store/baseline.go`
(D89). Never edit the
baseline; a change is a step appended to `store.migrations`, which holds the
steps after 18. A database below version 18 is refused (a build
before 0.5.0 made it); one made by 0.4 or earlier is refused as well. The
"migration N" in the table below names the step that introduced a table or
column in the releases before the baseline, and is history only. The tables
for attachments are in
[section 10.8](10c-storage.md#108-where-bytes-live-names-and-schema).

Columns nothing reads any more stay in the baseline, because it is the
shipped schema: `agents.first_seen_at`, `registrations.at`,
`rooms.joined_at`, `room_members.seen_at`, and the whole `refusals` table
(nothing writes it since D89; leaving a room still deletes its rows).

| Table | Columns | Keys |
|---|---|---|
| `rooms` | `id`, `label`, `create_id` (pinned), `gen` int, `joined_at` | `id` |
| `log` | `room`, `id`, `author`, `seq`, `bytes`, `sig`, `state` (`accepted`, `held`, `refused`, `invalid`: kept for replay, never passed on), `batch` int, `batch_pos` int | unique (`room`,`id`); index (`room`,`author`,`seq`), not unique, so both branches of a fork fit |
| `room_members` | `room`, `node`, `admin`, `name`, `addrs`, `seen_at` (cache of `Resolve`; named apart from v0.2's `members` table, which migration 10 dropped) | (`room`,`node`) |
| `records` | `room`, `id`, `author`, `epoch`, `seq`, `kind`, `ref`, `parent`, `thread`, `agent`, `created`, `hdr`, `sig`, `body` nullable, `reason` (`live`, `expired`, `withdrawn`, `not_admitted`, `missing`), `effect` (`ok`, `bad_reference`, `unresolved`) | unique (`room`,`id`); unique (`room`,`author`,`epoch`,`seq`); (`room`,`ref`); (`room`,`parent`); (`room`,`thread`) |
| `streams` | `room`, `author`, `epoch`, `contig`, `known`, `known_at`, `known_from` (the peer whose report set `known`; its later report can lower it). A report makes, or takes over from another peer, at most 32 streams per author and peer that hold nothing here, and a stream that holds nothing is deleted when the peer that set `known` stops reporting it, also by leaving its author out of a whole report, unless another peer's last observed detail reports it: then `known` falls back to that report | (`room`,`author`,`epoch`) |
| `observed` | `room`, `peer`, `author`, `digest`, `detail` json, `at`; the row with an empty `author` holds the peer's last log heads and extra | (`room`,`peer`,`author`) |
| `refusals` (never written since D89; rows of earlier homes stay until the room is left) | `room`, `peer`, `reason`, `count`, `last_at` | (`room`,`peer`,`reason`) |
| `peer_addrs` (migration 8) | `node`, `addr`, `source` (`self`, `peer`), `seen_at`, `failed_at`, `fails`; only for members of a room this machine is in | (`node`,`addr`) |
| index `records_reading` (migration 12; replaces migration 9's `records_history`) | `records (room, kind, created, author, seq, id)`, for `history` in place order | |
| `agents` | `id`, `label`, `harness`, `cwd`, `first_seen_at`, `last_seen_at`, `last_active_at` (migration 16, D77: milliseconds, 0 until a registration or a call that names the agent; v0.2's table without `joined_n`, which migration 10 dropped) | `id` |
| `cursors` | `agent`, `room`, `author`, `epoch`, `start`, `pos`, `early` (migration 15; nullable, NULL is `start`: where the agent's time began for messages addressed to it, set only by a first registration) | (`agent`,`room`,`author`,`epoch`) |
| `reads` | `agent`, `room`, `key`, `version`, `msg` (indexed) | (`agent`,`room`,`key`) |
| `read_heads` | `agent`, `room`, `author`, `record` | (`agent`,`room`,`author`,`record`) |
| `levels` (migration 11) | `agent` (label), `room`, `level` (`addressed` or `none`; no row is `all`) | (`agent`,`room`) |
| `skips` (migration 11) | `agent` (label), `room`, `msg`: a message a level change marked skipped | (`agent`,`room`,`msg`) |
| `shown` (migration 12) | `agent` (label), `room`, `key`, `version`, `msg` (indexed): a receipt of an entry a full `inbox` read listed (deleted when `seen` confirms it), or, with key `s:` and the message id, a mark that some read showed the agent that message's text | (`agent`,`room`,`key`) |
| `forks` | `room`, `author`, `epoch`, `seq`, `id`, `hdr`, `sig` (at most 3 refused records per position, as evidence) | (`room`,`author`,`epoch`,`seq`,`id`) |
| `registrations` | `agent`, `room`, `at` (when an agent's cursors were first set) | (`agent`,`room`) |
| `room_invites` (named apart from v0.2's `invites`, which migration 10 dropped) | `secret_hash`, `room`, `role`, `history`, `created_at`, `expires_at`, `bound_key`, `name`, `addrs`, `state` (`issued`, `previewed`, `accepted`, `expired`, `revoked`; signed and declined are read from the request), `request`, `reason`, `shown_member`, `shown_role`, `shown_history` (the terms the last preview showed); migration 17 (D78): `secret` (hex, only while the invite can be opened, cleared at accept, revoke or expiry) and `bound_pub` (the bound key's composite public key, from its TLS handshake) | `secret_hash` |
| `joins` (joiner side) | `invite` (SHA-384 of the secret), `room`, `label`, `create_id`, `role`, `history`, `member`, `admin` (full key), `addrs`, `gen`, `expires_at`, `state`, `reason`, `created_at`, `updated_at`, `admin_name` (migration 17: the admin machine's name from the preview, display only); written before `accept` is sent and kept afterwards, so an invite is used once | `invite` |
| `requests` | `id`, `kind`, `not_caught_up` (the person approved although this machine had not checked the room's log with another member since starting), `action` (admit, admit as admin, promote, remove, second, rejoin), `room`, `node`, `name`, `role`, `history`, `created_at`, `state`, `decided_at`, `entries`, `admins` (how many admins the room had when a request that makes an admin was raised; if that has changed at approval the request fails) | `id` |
| `relays` (step 20, D95) | `label`, `added` (milliseconds): the relay labels the person reserved; local only | `label` |
| `agents` (step 20, D95) | rows of harness `relay` from before the step are renamed `relay-pre-d95`, so their labels cannot be reserved | |
| `allowances` (step 21, D98) | `id`, `kind` (`room`, `join`), `room` (id), `machines` (JSON list of full node ids), `places`, `used`, `net`, `listen`, `net_base` (the networking decision in force when it was given), `net_request` and `net_off` (the decisions made and taken back under it), `created`, `expires`, `seen` (the latest time noticed while open), `ended`, `why`, `invites`, `refusals`, `refusal` (the latest reason), `let_in` (JSON list of the places used), `label`, `rev`, `dismissed`; times in milliseconds; local only, kept after it ended | `id` |
| `room_invites`, `requests`, `joins` (step 21, D98) | `allowance`: the permission it was made, decided or accepted under, empty for none; `room_invites` and `requests` also `allowed_by`, the agent's label | |
| `relay_marks` (step 20, D95) | `room`, `record`, `label`: a record this machine wrote as a reserved relay, decided in the transaction that stored it; deleted when the room is left | (`room`,`record`) |
| `meta` | `key`, `value`; empty on a new database (a home of 0.5.0 or 0.6.0 that came from v0.2 may hold `v02_removed`; nothing reads it) | `key` |

What the columns added by the steps before the baseline mean: `observed`
holds what each peer last reported; `streams.known_from` is the peer whose
report set a stream's known position; `log.arrival` is a position allocated
once per stored entry, from the counter `rooms.arrivals`, never reused (the
join's paging cursor); `joins.pinned_gen` is the generation the join's own pin
gave the room; leaving a room deletes the rows of `levels`, `skips` and
`shown`. `cursors.early` (D73): an agent's first registration starts its
cursor in a stream just before the first message there that is
addressed to it among the newest 10,000 records this machine holds (by
rowid, the order it stored them), with `early` there and `start` at the
stream's end; a
message above `early` and at or below `start` is in the agent's time only
if it is addressed to it. Per room at most 32 requests this machine started wait (proposals,
invite accepts, sends with files; a removal of an admin passes it once
per target), and requests raised to second another admin's entry wait at
most 32 in all, 4 per signing admin unless the place is spare, the first
removal of an admin per signer and target outside both (DESIGN section
7). 256 refused dependants and 256 invalid entries are kept. A `log` row's `reason` is explanation only:
a replay compares `state`, and a room whose stored log does not replay to
the same states is set aside, not opened (DESIGN section 5).

`gen` increases on leave and on join. `batch` and `batch_pos` record
arrival order for replaying `members.Machine`; accepted offers are applied
in causal order within a batch.

