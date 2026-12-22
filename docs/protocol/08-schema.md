## 8. Schema: version 27

Use [`version --schema`](07-local-api-and-cli.md) to compare a home
with the build's migration range before opening it for writes.

A new database is made in one step at schema version 25 (`user_version`;
`application_id` 0x61327033, "a2p3"), the baseline in `store/baseline.go`
(D110): the schema the code reads and writes, and nothing else. Never edit
the baseline; a change is a step appended to `store.migrations`, which
brings a home from the oldest version a2p2 opens, 24, up to it. A database
below version 24 is refused — a2p2 cannot open a home that old — and one
made by 0.4 or earlier is refused as well. The "migration N" in the code's
file comments names the step that introduced a table or column before the
baseline; it is history only. The tables for attachments are
in [section 10.8](10c-storage.md#108-where-bytes-live-names-and-schema).

The step from 24 to 25 dropped what no code used any more: the `refusals`
table, `rooms.joined_at`, `registrations.at`, `room_members.addrs` and
`room_members.seen_at`, and `allowances.bytes_limit`, `bytes_used` and
`members`. A home made new and one brought up from 24 hold the same schema
(`TestAHomeOfVersion24BroughtTo25MatchesANewHomeAndKeepsItsRows` in
`internal/store`).

The step from 25 to 26 added `streams.linked` and filled it from the `links` of the held first records, grouped once by room, author and target epoch. A home that already held more than 16 heads of an author keeps them (`TestAHomeOfVersion25WithManyHeadsKeepsThemThroughTheStep`).

The step from 26 to 27 added the partial covering index `records_missing` (`records(created, id, room) WHERE reason = 'missing'`) so `MissingBetween` seeks missing rows without scanning live records (D156).

| Table | Columns | Keys |
|---|---|---|
| `rooms` | `id`, `label`, `create_id` (pinned), `gen` int, `left_at` (0: held), `arrivals` int, the counter `log.arrival` is drawn from | `id` |
| `log` | `room`, `id`, `author`, `seq`, `bytes`, `sig`, `state` (`accepted`, `held`, `refused`, `invalid`: kept for replay, never passed on), `reason` (explanation only), `batch` int, `batch_pos` int, `arrival` int | unique (`room`,`id`); unique (`room`,`batch`,`batch_pos`); index (`room`,`author`,`seq`), not unique, so both branches of a fork fit; (`room`,`arrival`) |
| `room_members` | `room`, `node`, `member`, `admin`, `admitted`, `name`: the member cache of the log, with rows of machines admitted but not members now, which the reading rules need | (`room`,`node`) |
| `records` | `room`, `id`, `author`, `epoch`, `seq`, `kind`, `ref`, `parent`, `thread`, `agent`, `created`, `hdr`, `sig`, `body` nullable, `reason` (`live`, `expired`, `withdrawn`, `not_admitted`, `missing`), `effect` (`ok`, `bad_reference`, `unresolved`) | unique (`room`,`id`); unique (`room`,`author`,`epoch`,`seq`); (`room`,`ref`); (`room`,`parent`); (`room`,`thread`); (`room`,`kind`,`created`,`author`,`seq`,`id`); partial (`created`,`id`,`room`) where `reason = 'missing'` (`records_missing`, D156) |
| `streams` | `room`, `author`, `epoch`, `contig`, `linked` (the highest position of this stream that a first record of the same author links, 0 if none; the stream is a head while `linked` differs from `contig`, D155), `known`, `known_at`, `known_from` (the peer whose report set `known`; its later report can lower it). A report makes, or takes over from another peer, at most 32 streams per author and peer that hold nothing here, and a stream that holds nothing is deleted when the peer that set `known` stops reporting it, also by leaving its author out of a whole report, unless another peer's last observed detail reports it: then `known` falls back to that report | (`room`,`author`,`epoch`) |
| `observed` | `room`, `peer`, `author`, `digest`, `detail` json, `at`; the row with an empty `author` holds the peer's last log heads and extra | (`room`,`peer`,`author`) |
| `forks` | `room`, `author`, `epoch`, `seq`, `id`, `hdr`, `sig` (at most 3 refused records per position, as evidence) | (`room`,`id`) |
| `peer_addrs` | `node`, `addr`, `source` (`self`, `peer`), `seen_at`, `failed_at`, `fails`, `good`; only for members of a room this machine is in | (`node`,`addr`) |
| `agents` | `id`, `label`, `harness`, `cwd`, `first_seen_at`, `last_seen_at`, `last_active_at` (D77: milliseconds, 0 until the agent makes a call; a registration is none) | `id` |
| `registrations` | `agent`: the agents registered here | `agent` |
| `cursors` | `agent`, `room`, `author`, `epoch`, `start`, `pos`, `early` (nullable, NULL is `start`: where the agent's time began for messages addressed to it, D73) | (`agent`,`room`,`author`,`epoch`) |
| `reads` | `agent`, `room`, `key`, `version`, `msg` (indexed): what an agent has read | (`agent`,`room`,`key`) |
| `read_heads` | `agent`, `room`, `author`, `record` | (`agent`,`room`,`author`,`record`) |
| `levels` | `agent` (label), `room` (room id, or `''` for the agent's default level across new rooms; D165), `level` (`all`, `addressed`, or `none`; lookup checks `(agent,room)`, then `(agent,'')`, then legacy `all`) | (`agent`,`room`) |
| `skips` | `agent` (label), `room`, `msg`: a message a level change marked skipped | (`agent`,`room`,`msg`) |
| `shown` | `agent` (label), `room`, `key`, `version`, `msg` (indexed): a receipt of an entry a full `inbox` read listed (deleted when `seen` confirms it), or, with key `s:` and the message id, a mark that some read showed the agent that message's text | (`agent`,`room`,`key`) |
| `room_invites` | `secret_hash`, `room`, `role`, `history`, `created_at`, `expires_at`, `bound_key`, `name`, `addrs`, `state` (`issued`, `previewed`, `accepted`, `expired`, `revoked`; signed and declined are read from the request), `request`, `reason`, `shown_member`, `shown_role`, `shown_history` (the terms the last preview showed), `secret` (hex, only while the invite can be opened or accepted, D78), `bound_pub` (the bound joiner's composite public key, from its TLS handshake), `allowance`, `allowed_by` | `secret_hash`; (`room`); (`request`); (`allowance`) where not empty |
| `joins` (joiner side) | `invite` (SHA-384 of the secret), `room`, `label`, `create_id`, `role`, `history`, `member`, `admin` (full key), `addrs`, `gen`, `expires_at`, `state`, `reason`, `created_at`, `updated_at`, `pinned_gen`, `admin_name` (the admin machine's name from the preview, display only), `allowance`; written before `accept` is sent and kept afterwards, so an invite is used once | `invite`; (`room`,`state`); (`allowance`) where not empty |
| `requests` | `id`, `kind`, `room`, `node`, `name`, `role`, `action` (admit, admit as admin, promote, remove, second, rejoin), `history`, `seconds` (the entry by another admin this request would match), `created_at`, `state`, `decided_at`, `entries`, `reason` (why it failed), `admins` (how many admins the room had when a request that makes an admin was raised; if that has changed at approval the request fails), `not_caught_up` (the person approved although this machine had not checked the room's log with another member since starting), `draft`, `terms`, `allowance`, `allowed_by` | `id`; (`room`,`state`) |
| `relays`, `relay_marks` | the relay labels of D95, removed since (D114): the tables stay in the baseline schema, a shipped table is never dropped, but a2p2 no longer reads or writes them | `label`; (`room`,`record`) |
| `allowances` | `id`, `kind` (`room`, `join`), `room` (id), `machines` (JSON list of full node ids), `places`, `used`, `net`, `listen`, `net_base` (the networking decision in force when it was given), `net_request` and `net_off` (the decisions made and taken back under it), `created`, `expires`, `seen` (the latest time noticed while open), `ended`, `why`, `invites`, `refusals`, `refusal` (the latest reason), `let_in` (JSON list of the places used), `label`, `rev`, `dismissed` (D98); times in milliseconds; local only, kept after it ended | `id` |
| `client_refs` | `agent`, `ref`, `digest`, `room`, `record`, `created`, `at` (D90): a program's key for one send, so a send repeated after a lost answer writes no second message | (`agent`,`ref`); (`at`) |
| `room_files` | `room`, `mode`, `decided_at`, `ask` (D102: whether the person is asked before agents here send files) | `room` |
| `meta` | `key`, `value`; `backlog_agents` and `backlog_joins`: the highest row ids of `agents` and `joins` when the rule of D201 came; its presence with `rooms` and `agents` marks a database as an a2p2 one | `key` |

`observed` holds what each peer last reported; `log.arrival` is a position
allocated once per stored entry, from the counter `rooms.arrivals`, never
reused (the join's paging cursor); `joins.pinned_gen` is the generation the
join's own pin gave the room; leaving a room deletes the rows of `levels`,
`skips` and `shown`. `cursors.early` (D73): an agent's first registration
starts its cursor in a stream just before the first message there that is
addressed to it among the newest 10,000 records this machine holds (by
rowid, the order it stored them), with `early` there and `start` at the
stream's end; a message above `early` and at or below `start` is in the
agent's time only if it is addressed to it. Per room at most 32 requests
this machine started wait (proposals, invite accepts, sends with files; a
removal of an admin passes it once per target), and requests raised to
second another admin's entry wait at most 32 in all, 4 per signing admin
unless the place is spare, the first removal of an admin per signer and
target outside both (DESIGN section 7). 256 refused dependants and 256
invalid entries are kept, counting stored rows a batch moves into either
class (held entries that turn invalid when their parent arrives). A
`log` row's `reason` is explanation only: a replay compares `state`, and a room whose stored log does not replay to the
same states is set aside, not opened (DESIGN section 5).

`gen` increases on leave and on join. `batch` and `batch_pos` record
arrival order for replaying `members.Machine`; accepted offers are applied
in causal order within a batch.
