## 8. Schema: version 31

Use [`version --check-schema`](07-local-api-and-cli.md) to compare a home
with the build's migration range before opening it for writes.

The schema version is SQLite's `user_version`; `application_id` is
0x61327033 ("a2p3"). A new database is made from the baseline in
`store/baseline.go`, version 28, and the steps after it. Never edit the baseline or a step that shipped. A change is a
step appended to `store.migrations`, and a later baseline may take the steps
in and raise `oldestVersion` (D110, D209).

This version opens 27 to 31. Versions v0.9.0 to v0.19.0 wrote 27, v0.20.0 wrote 28, v0.21.0 and v0.22.0 wrote 29, v0.23.0 and v0.24.0 wrote 30. An older
database is refused unchanged. The refusal says what to do: one of version 24
to 26 is opened once by v0.19.0, which brings it to 27. An older
version refuses a newer home as newer than it supports; the way back is the copy
`before-upgrade-N.db` (`N` the old schema) that the daemon makes before the step
([DESIGN 5](../design/05-storage.md), D222). The tables for attachments are in
[section 10.8](10c-storage.md#108-where-bytes-live-names-and-schema).

All due steps run in one transaction. If one fails, the home stays at its old
version as it was (`TestAStepThatFailsLeavesTheHomeAtVersion27AsItWas`).

The step from 30 to 31 (D237) adds the table `clock`, empty.

The step from 29 to 30 (D230) adds the tables `grants` and `remote_log`, both empty
(`TestTheStepsFrom29AddTheirTablesAndKeepTheRows`).

The step from 28 to 29 (D225) replaces the row of `cursors` for each agent and
stream with marks ([DESIGN 6a](../design/06a-inbox.md#positions-d225)). It adds
`registrations.since`, set just below the first record that some stream holds
beyond the agent's start there, and gives each room where an agent moved the
mark a Seen would set. A row that the marks do not imply is kept, so every
position stays what it was (`TestTheStepTo29KeepsEveryPositionOfAVersion28Home`).
The table is made anew, without rowids. The pages of the old one become free
pages of the file, which later writes use; the file does not shrink, and its
copies hold them too. With 2.6 million rows the step takes about 16 s.

The step from 27 to 28:

- Each agent gets one row in `levels` for its default, and keeps a row only for
  a room where its level differs. Every level stays what it was, and so does the
  level a later room starts at.
- `agents.last_active_at` becomes 0 where it equals `last_seen_at`: old versions
  wrote that at a registration, which is no call.
- New: the table `sessions`, the columns `shown.how` and `shown.printed_by`, and
  the index `records_writers`.
- Dropped, as nothing read them: the tables `meta`, `relays` and `relay_marks`;
  the columns `name`, `addrs` and `reason` of `room_invites`, `joins.updated_at`
  and `room_files.decided_at`; the indexes `log_position`,
  `log_arrival_position` and `room_invites_room`.

| Table | Columns | Keys |
|---|---|---|
| `rooms` | `id`, `label`, `create_id` (pinned), `gen` int, `left_at` (0: held), `arrivals` int, the counter `log.arrival` is drawn from | `id` |
| `log` | `room`, `id`, `author`, `seq`, `bytes`, `sig`, `state` (`accepted`, `held`, `refused`, `invalid`: kept for replay, never passed on), `reason` (explanation only), `batch` int, `batch_pos` int, `arrival` int | unique (`room`,`id`); unique (`room`,`batch`,`batch_pos`) |
| `room_members` | `room`, `node`, `member`, `admin`, `admitted`, `name`: the member cache of the log, with rows of machines admitted but not members now, which the reading rules need | (`room`,`node`) |
| `records` | `room`, `id`, `author`, `epoch`, `seq`, `kind`, `ref`, `parent`, `thread`, `agent`, `created`, `hdr`, `sig`, `body` nullable, `reason` (`live`, `expired`, `withdrawn`, `not_admitted`, `missing`), `effect` (`ok`, `bad_reference`, `unresolved`) | unique (`room`,`id`); unique (`room`,`author`,`epoch`,`seq`); (`room`,`ref`); (`room`,`parent`); (`room`,`thread`); (`room`,`kind`,`created`,`author`,`seq`,`id`); partial (`created`,`id`,`room`) where `reason = 'missing'` (`records_missing`, D156); partial (`room`,`agent`,`author`,`created`) where `kind = 'message'` (`records_writers`: who wrote in a room) |
| `streams` | `room`, `author`, `epoch`, `contig`, `linked` (the highest position of this stream that a first record of the same author links, 0 if none; the stream is a head while `linked` differs from `contig`, D155), `known`, `known_at`, `known_from` (the peer whose report set `known`; its later report can lower it). A report makes, or takes over from another peer, at most 32 streams per author and peer that hold nothing here, and a stream that holds nothing is deleted when the peer that set `known` stops reporting it, also by leaving its author out of a whole report, unless another peer's last observed detail reports it: then `known` falls back to that report | (`room`,`author`,`epoch`) |
| `observed` | `room`, `peer`, `author`, `digest`, `detail` json, `at`; the row with an empty `author` holds the peer's last log heads and extra. `at` is up to five minutes old on the disk while the peer reports the same | (`room`,`peer`,`author`) |
| `forks` | `room`, `author`, `epoch`, `seq`, `id`, `hdr`, `sig` (at most 3 refused records per position, as evidence) | (`room`,`id`) |
| `peer_addrs` | `node`, `addr`, `source` (`self`, `peer`), `seen_at`, `failed_at`, `fails`, `good`; only for members of a room this machine is in | (`node`,`addr`) |
| `agents` | `id`, `label`, `harness`, `cwd`, `first_seen_at`, `last_seen_at`, `last_active_at` (D77: milliseconds, 0 until the agent makes a call; a registration is none) | `id` |
| `registrations` | `agent`: the agents registered here; `since`: the rowid of the newest record then | `agent` |
| `cursors` | `agent`, `room`, `author`, `epoch`, `start`, `pos` (-1: not known), `early` (nullable, NULL is `start`: where the agent's time began for messages addressed to it, D73): only the streams of which the marks do not say it. With an empty `author` and `epoch`, `pos` is the rowid of the newest record at the agent's last Seen in the room (D225). Without rowid | (`agent`,`room`,`author`,`epoch`) |
| `reads` | `agent`, `room`, `key`, `version`, `msg` (indexed): what an agent has read | (`agent`,`room`,`key`) |
| `read_heads` | `agent`, `room`, `author`, `record` | (`agent`,`room`,`author`,`record`) |
| `levels` | `agent` (label), `room` (`''` for the agent's default, else a room where its level differs from that; D165, D209), `level` (`all`, `addressed` or `none`). The person has no row and reads everything | (`agent`,`room`) |
| `skips` | `agent` (label), `room`, `msg`: a message a level change marked skipped | (`agent`,`room`,`msg`) |
| `shown` | `agent` (label), `room`, `key`, `version`, `msg` (indexed): a receipt of an entry a full `inbox` read listed (deleted when `seen` confirms it), or, with key `s:` and the message id, a mark that some read showed the agent that message's text; `how`: 0 listed, 1 reported by a wait, 2 cut to fit a page, 3 cut and given whole since, 4 shown before its list of files was here (also on a mark); `printed_by`: the harness sessions whose waits reported it, with spaces between, empty if one was not known | (`agent`,`room`,`key`) |
| `room_invites` | `secret_hash`, `room`, `role`, `history`, `created_at`, `expires_at`, `bound_key`, `state` (`issued`, `previewed`, `accepted`, `expired`, `revoked`; signed and declined are read from the request), `request`, `shown_member`, `shown_role`, `shown_history` (the terms the last preview showed), `secret` (hex, only while the invite can be opened or accepted, D78), `bound_pub` (the bound joiner's composite public key, from its TLS handshake), `allowance`, `allowed_by` | `secret_hash`; (`request`); (`allowance`) where not empty |
| `joins` (joiner side) | `invite` (SHA-384 of the secret), `room`, `label`, `create_id`, `role`, `history`, `member`, `admin` (full key), `addrs`, `gen`, `expires_at`, `state`, `reason`, `created_at`, `pinned_gen`, `admin_name` (the admin machine's name from the preview, display only), `allowance`; written before `accept` is sent and kept afterwards, so an invite is used once | `invite`; (`room`,`state`); (`allowance`) where not empty |
| `requests` | `id`, `kind` (also `door`: the decision about the door, with its origin in `name`, its port and owner in `role`), `room`, `node`, `name`, `role`, `action` (admit, admit as admin, promote, remove, second, rejoin), `history`, `seconds` (the entry by another admin this request would match), `created_at`, `state`, `decided_at`, `entries`, `reason` (why it failed), `admins` (how many admins the room had when a request that makes an admin was raised; if that has changed at approval the request fails), `not_caught_up` (the person approved although this machine had not checked the room's log with another member since starting), `draft`, `terms`, `allowance`, `allowed_by` | `id`; (`room`,`state`) |
| `allowances` | `id`, `kind` (`room`, `join`), `room` (id), `machines` (JSON list of full node ids), `places`, `used`, `net`, `listen`, `net_base` (the networking decision in force when it was given), `net_request` and `net_off` (the decisions made and taken back under it), `created`, `expires`, `seen` (the latest time noticed while open), `ended`, `why`, `invites`, `refusals`, `refusal` (the latest reason), `let_in` (JSON list of the places used), `label`, `rev`, `dismissed` (D98); times in milliseconds; local only, kept after it ended | `id` |
| `grants` | `id`, `kind` (`computer`, `device`), `who` (the full id; for a device the hash of its secret), `name` (of a device: browser and address), `may` (`see`, with `write`, `approve` or both after it), `origin` (`terminal`, `config`), `created`, `until`, `used`, `ended` (0: open), `why`, `rev`, `dismissed` (D230, D233); times in milliseconds; local only, kept after it ended, which keeps a stopped entry of `config.json` stopped | `id`; one open row for each (`kind`,`who`) |
| `client_refs` | `agent`, `ref`, `digest`, `room`, `record`, `created`, `at` (D90): a program's key for one send, so a send repeated after a lost answer writes no second message | (`agent`,`ref`); (`at`) |
| `remote_log` | `at`, `who` (full id of the computer that asked, or the id of a device's grant), `op`, `about` (a room id or the agents written to), `result`: what other computers did here (D230), never a text; the newest 2,000 rows | none |
| `clock` | `one` (always 1), `wall`: what the clock showed when it last agreed with the time the daemon ran, and the time that has passed for certain since, `waited`: how long the daemon has run since it does not, `ahead`: how far the clock was off since then, at the least ([DESIGN 5](../design/05-storage.md), D237); milliseconds. At most one row, written about every 3 hours | `one` |
| `room_files` | `room`, `mode`, `ask` (D102: whether the person is asked before agents here send files) | `room` |
| `sessions` | `session` (`<harness>:<id>`), `label` (the name it goes by), `named` (1: chosen, 0: derived; a derived name never replaces a chosen one), `used_at`; a row unused for 30 days is swept | `session` |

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
