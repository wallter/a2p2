## 7. Local API and CLI

The socket is `$A2P2_HOME/sock` (default `~/.a2p2/sock`). Calls use
`POST /v2/<name>` with JSON requests and responses: this is version 2 of
the local API (D91). Within a version, calls are added and fields are added
and removed as the programs that read them change (D111); an addition a
program must know of before it asks is listed in `status.features`. A
change that breaks a call raises the version and its path, and the daemon
serves only the new one. Every daemon
from version 2 on also answers `GET /version` with its build in
`{"version","api_prefix"?,"features"?}`. The optional prefix
(currently `/v2/`) and feature list describe the local API (D134). `stop` is an ordinary versioned call (`POST /v2/stop`), so any a2p2
binary can stop any daemon that speaks this API version. A call to a
path of another version is answered 400 with code `version_mismatch` and
"the a2p2 daemon is version X and this program is older or newer: run
`a2p2 stop` and start your agent session again"; X is the build
`GET /version` reports, or "of another version" when it reports none. The
CLI and the MCP server check the other way too (a daemon of API 1 answers
`/v2` with a plain 404) and refuse every call with the same sentence,
naming both builds. A build of the same API version is not refused. An
unknown call under `/v2/` is a 404 with code `invalid_request`.

`register` always returns the `features` array next to the agent fields, as
`status.features` lists them (D163). A client that needs a feature checks
for that one with one shared helper. If the daemon lacks it, the client
refuses with a single error (code `version_mismatch`) that names the missing
feature and says to run `a2p2 stop` and start again. No client reads a
different way instead, and none asks `status` again after a connection
loss. An unknown call under `/v2/` is turned into the same restart
refusal by the client.

For `send`, omit unused options. An omitted room defaults to local for a
new post. A reply or edit can inherit its room from the message ID.
If supplied, `room`, `reply_to`, `replaces` and `reply_version` must be
nonblank strings. A supplied `client_ref` must be a nonempty string
and spaces count. Both `thread: true` and `reply_version` need a
`reply_to` ID. A text reply can name the parent version the caller saw.
File sends cannot check `reply_version` and reject it before staging.
These errors return `invalid_request`.

A program that reads for an agent calls `register` once (`{"harness","label"}`
→ the agent's `id`), then loops: `inbox` (with `wait_ms` to wait) returns
entries, the program shows or handles them, and `seen` with the `key` and
`version` of each entry shown confirms them; what is not confirmed comes
again on the next `inbox`. `ack` reports a message handled, `send` with
`reply_to` answers it, and a `send` that may be repeated after a lost answer
carries `client_ref` (D90). A refusal with `retryable: true` (`unavailable`,
`not_registered` after registering again, `rate_limited`, `internal`) may be
repeated unchanged; any other needs a changed call.

Errors return `{"error","code","retryable"}` with 400 (user error), 503
(`unavailable` during startup, shutdown or restart) or 500: `error` is a plain sentence saying what to do, `code` one of the
codes below, and `retryable` whether the same call, repeated later
unchanged, may succeed. The codes are few and never renamed (the list in
the code is `node.ErrorCodes`):

| Code | Retryable | Meaning |
|---|---|---|
| `invalid_request` | no | malformed, or names something that cannot be (the default) |
| `not_found` | no | no such room, message, member or request here |
| `not_allowed` | no | the caller may not do this (not addressed, its own message, not an admin, the local room, a room set aside) |
| `not_shown` | no | a handled report before the agent was shown the text, or before it was shown the newest replacement held (or while a newer replacement's text is not here yet); reading it first makes the call succeed |
| `already_done` | no | done before (a request already decided, an invite already used) |
| `not_registered` | yes | the agent is not registered here; registering again (the MCP shim does) makes it succeed |
| `too_large` | no | the message body, recipient list, header or stream links exceed a limit, or the oldest unread entry, or the `levels` of the same call, does not fit the inbox's `max_bytes` (the sentence names the `max_bytes` to ask with, or a call of its own for the level) |
| `networking_off` | no | refused while networking is off or outbound only; only the person can change it |
| `not_caught_up` | no | signing needs the person's explicit `not_caught_up_ok` |
| `terms_changed` | no | an approval of a send with files without the terms shown or with terms that are no longer the request's; nothing is sent, show the request again |
| `rate_limited` | yes | another machine is limiting requests |
| `unavailable` | yes | the daemon is starting or stopping (older plain HTTP 503 responses also map to this code), could not be reached, or stopped or restarted while a call was waiting (503 from the daemon: "the a2p2 daemon stopped while waiting; run the command again") |
| `internal` | yes | the daemon failed (500) |
| `send_uncertain` | no | MCP only. A write may have succeeded. Check the room and any pending file request before sending again. |
| `secret_in_plaintext` | no | the text of a send, reply or replace, or a choice, looks like a key or token (D168); send again with `allow_secret` (CLI `--allow-secret`) only for a false positive |
| `no_permission` | no | no setup permission covers this (D98): a person must do it, or allow it, on this computer |
| `version_mismatch` | no | the daemon and the program speak different versions of the local API; run `a2p2 stop` so the newer binary starts the daemon |

Responses are JSON with `<`, `>` and `&` written as they are, not
escaped. CLI `--json` prints the response unchanged: strings as stored,
escaped by JSON's rules only. Otherwise the CLI prints the sentence, with
what other machines wrote escaped (10.8).

Clients accept replies with or without `Content-Length`. The Go client
limits successful versioned replies to 64 MiB and the unversioned
`/version` reply to 1 MiB. A longer body fails with `too_large` even if
the prefix within the limit is valid JSON.

On Windows every call carries the header `A2P2-Local-Key` with the
contents of `local.key` in the home (48 hex characters, new at each
daemon start, removed at stop). A call without it, or with another value,
gets 401 with code `not_allowed` before any handler runs. On macOS and
Linux the daemon writes no key and ignores the header (D47).

| Call | Request | Response |
|---|---|---|
| `send` (changed) | `{"agent","room"?,"text","to"?,"reply_to"?,"reply_version"?,"ask_handled"?,"replaces"?,"choices"?,"thread"?,"files"?,"client_ref"?,"allow_secret"?}`; missing or null `text` returns `invalid_request`. `allow_secret: true` lets text or a choice that looks like a key or token through (otherwise `secret_in_plaintext`, D168). To withdraw, include `replaces` and `"text": ""`. Omit `to` to use the default audience. A supplied `to` must be a nonempty list of nonblank recipients. When `room`, `replaces` and `reply_to` are all empty and `to` names one or more remote `label@prefix` targets (at least 8 hex digits not matching this machine), each remote prefix must match at most one machine ID across all held rooms; if exactly one shared room holds every remote target, the send auto-resolves to that room, otherwise >1 matching rooms are refused listing candidates and 0 matching rooms fail with `noMachine` noting no shared room holds the machine (D173). `client_ref` (1 to 128 printable ASCII bytes, not with `files`): the program's key for this send, kept per agent for 30 days with a digest of the request as resolved (room, text, `to` as full ids sorted, `reply_to`, `reply_version`, `replaces`, withdraw, `choices`, `ask_handled`, `thread`); a repeat with the same key and request answers the first send's `id` and `room` with `already: true` and writes nothing, and the same key with another request is refused `invalid_request` (D90); `"human"` in `to` is the person at this machine; `thread: true` with `reply_to` and no `to` addresses the parent's author and every agent of a current member that has posted in the parent's thread as held here, without the sender, at most 32 (the parent's author always kept, then newest post first); with them, `to: ["all"]` also addresses those the thread's messages name who have not posted, in its newest 1,000 (D202, feature `reply_all`, which a client checks first: an older daemon takes `all` for a label); the surface writes that list as `to`, so on the wire it is an ordinary addressed reply. Without `thread`, a reply with no `to` goes to the parent's author | `{"id","message","room","room_label","to"?,"to_omitted"?,"not_registered"?,"only_machine"?,"already"?,"parent_edited"?,"idle_here"?:[{"agent","last_active","idle_days"}],"quiet"?:[{"machine","last_heard"?}],"new_unread"?,"newest_from"?}` (file sends return `{"request","state","message"?,"room_label"?,"to"?,"to_omitted"?,"not_registered"?,"not_seen"?,"only_machine"?,"quiet"?,"idle_here"?,"new_unread"?,"newest_from"?}`; every one but `to_omitted` and `new_unread` only when `state` is `sent`); `message` is the id the message keeps: for a replace, the replaced message's, the one readers see and later commands name; for a new message, the same as `id` (D109); `new_unread` and `newest_from`: the sender's unread mail in all rooms that no `inbox` read has shown it, without the message answered, and the author of the newest, left out at 0 and for the person (D202); `quiet` names the addressees' machines, members now and not this one, that this machine has had no direct contact with for over an hour, with when it last had (absent: never) (D96); `only_machine: true` when this machine is the room's only member (the MCP note then says the message is stored here, not that other machines fetch it); `to` is the addressees as written, omitted for everyone and for `replaces`; `to_omitted` counts thread participants the limit left out; `not_registered` lists the addressees on this machine that have never registered here; for each the message is unread when it registers if it is then among the newest 10,000 records this machine holds (nothing is said of other machines' agents) |
| `inbox` (changed) | `{"agent","room"?,"rooms"?,"limit"?,"wait_ms"?,"max_bytes"?,"compact_previews"?,"ceiling"?,"as_sent"?,"after"?,"from"?,"first"?,"thread"?,"thread_after"?,"other_after"?,"wait_mark"?,"signal_only"?,"group_ms"?,"not_first"?,"not_from"?,"snapshot"?,"older"?,"listen"?}`; `older: true`: the caller shows its reader the `older` of the answer; `listen`: `{"kind","since","until"?,"again"?}`, the listener a waiting call belongs to (`wait`, `watch`, `wake_hook` or `inbox`), when it began, when its own time is up, and whether it asks again when the call finds nothing; `compact_previews`: the caller prints a shared parent preview once per page, so count it once toward `max_bytes` (D151). The response keeps every parent line. `as_sent` with `max_bytes`: the budget counts this JSON response, and for a body, choice, preview, reason or file name that prints longer in the CLI's text than it is sent, the difference too. `after` (a message id): only messages after it, in the order the inbox lists in, count and are shown, and earlier unread stay unread (an unknown id is `not_found`); `from` (labels or `label@machine`) and `first` (first words, a trailing colon optional, case-sensitive) keep only messages whose author or first word is one of them, the two combined as AND, at most 16 values of 256 bytes each, and a message they reject stays unread and never ends a wait; with either, only messages are listed; `thread` (a message id of a thread): a wait also ends when the thread holds a message another agent wrote that is newer than `after`, else than `thread_after`, else than its newest message at the call, answered as `thread_new: true` with the baseline as `thread_head` (a message id, or `none`; pass it back as `thread_after`) and the thread view of the same call as `thread_entries`; other unread mail ends the wait only when it arrived after the wait began: it is after the newest unread message of the first call (the order of `after`), answered as `other_head` (a message id, or `none`; pass it back as `other_after`) with `other_new: true` when it ended the wait, while `entries` still holds all the other unread mail; the thread's own messages are not "other" mail, the entries returned are only counted (no receipt is kept), `from` with `label@machine` follows the rules of `to` (D117); `status.features` lists `inbox_filters` when all of this is known; `snapshot` (D160, feature `inbox_snapshot`) lists the unread messages passing the filters like an ordinary read but records no shown receipt, and is refused with `wait_mark`, `thread`, `max_bytes` or `ceiling`; a caller checks `inbox_snapshot` in `status.features` before sending it; `not_first` (D160, feature `inbox_not_first`): up to 16 first words matched like `first`, whose messages are left out (they stay unread, never end a wait and are part of the wait-mark key); `not_from` (D202, feature `inbox_not_from`): the same for authors, named as in `from`; an `inbox_mark` answer with unread mail also carries `oldest`, the creation time of the oldest message it counted; `wait_mark` (D118, `a2p2 wait`): only messages count, and only those an earlier wait with the same agent, room, `from` and `first` has not reported (the set of reported message keys and versions is kept in memory only, at most 2048 per wait, the oldest dropped first (a wait never misses mail; it may report mail once more), and uses no signed timestamp); the answer names the newest as `newest` (an `Entry` whose text is cut to its first line of 64 characters) and, when it reports anything (`unread` above 0), carries `mark`, a token; `inbox_mark` advances nothing, and a client must make a second call, `POST /v2/inbox_mark_commit {"agent","mark"}`, after it has shown the result, which adds what the answer counted to the set (best effort, an unknown, evicted, foreign or older token is a no-op with reply `{"unconfirmed":true}`. A successful commit or a retry of the current token by its agent returns `{}`.); a client that does not commit is told the same mail again; the answer (`inbox_mark` has its own, `{"unread","to_you"?,"newest","mark"?,"signal_only"?,"batch"?}`, `newest` null when nothing is reported or `signal_only` is true) has no `entries` and no `waiting`; and `limit`, `max_bytes`, `ceiling` and `after` are refused; `after` is refused; it goes to its own routes, `POST /v2/inbox_mark` (then `inbox_mark_commit`; `inbox` and `inbox_wait` refuse `wait_mark`, `signal_only` and nonzero `group_ms`), a commit applies only if no other report of the same wait key was committed since its look (it stores the generation it was prepared against), so an older commit never undoes a newer one; overlapping waits for one agent, room and filters may both report a message; it marks nothing seen, keeps no receipt, and is refused with `thread`; `status.features` lists `wait_mark` when it is known; a request with any of `rooms` (requires `inbox_rooms` in `status.features`), `after`, `from`, `first`, `not_first`, `not_from`, `snapshot`, `thread` or `thread_after` (a `snapshot` alone too) goes to `POST /v2/inbox_wait` (the same answer as `inbox`). A client checks the features its request needs before sending it (D163). The plain `inbox` call refuses them with `invalid_request`; an open wait (`wait_ms` above 0) makes its agent `listening` until it ends, whichever way; `max_bytes` (512 to 32,000, refused outside it; absent or 0: no budget): oldest first, the entries whose MCP inbox tool result (section 6) fits that many bytes; a receipt is kept of those only; an oldest entry that fits no budget comes cut, with `text_cut` (the bytes of its rendering left out). A request with `level` is refused (`invalid_request`): the level is set with the `level` call. `ceiling` (512 to 32,000 and at least `max_bytes`, refused otherwise whatever `max_bytes` is; absent or 0: 32,000, D74): the most a read of this caller holds; an oldest entry is cut at it instead of 32,000, and one whose fields besides its text pass it comes alone with no text, within 32,000. Refused with `too_large` as in section 6 | `{"entries":[Entry],"waiting":[Wait],"more"?,"more_to_you"?,"older"?,"earlier"?,"earlier_rooms"?,"newest"?}`; `older`: how many room-wide posts lapsed unread and unshown and that this call moved the cursor past, said once, best effort, and only to a call that asks with `older` (D201); never with `wait_ms`, a filter or `snapshot`; `earlier`: with no entries, a label registered within 10 minutes and the room (or rooms) holding earlier messages: how many, at most 50 a room (F4); `earlier_rooms`: with `earlier` and every room read, where the messages are: the rooms holding them, most first, at most 3, each `{"label","select","count"}` with the label as shown and `select` what a command names the room by: the label when it is one plain word (letters, digits, `.`, `_`, `-`) naming that room alone, else the room id (D109); `more`: entries held at the look that `limit` or `max_bytes` left out; `waiting` lists the streams the inbox is still fetching, one `Wait` each: only how many there are is read |
| `thread` (changed) | `{"agent","id","after"?,"max_bytes"?,"before"?,"soft"?,"ends"?}`; `id` must be nonblank; `after` is a message id in that thread; optional `max_bytes` (512 to 32,000, feature `thread_max_bytes`, D174) pages forward through `Surface.ViewPage`. With feature `thread_ends` (D186): `before` (needs `after` and `max_bytes`) stops the page short of that message; `soft` marks the budget as a default, so a message too large for it comes whole; `ends`, without `after`, answers the first message and the newest that fit | `{"entries":[Entry],"more"?,"gap"?}`, only those after `after` when given (`not_found` if it, or `before`, is not in the thread); `more: true` when the budget left entries out; `gap`: `{"omitted","after","before"?}`, what an `ends` view left out, between `entries[0]` and the rest; marks nothing |
| `seen` (changed) | `{"agent","entries":[{"key","version"}],"next"?}` | `{"results":[{"key","ok"}]}`: each entry is confirmed only if a full `inbox` read listed this key at this version to this agent (its receipt) and it is still unread. A message counts as read at the version it was last shown at, also if it was edited or withdrawn since, which the next read then says (D202); the rest are applied. An entry only `unread`, `history` or `thread` showed is refused (`not_shown`). A replaced entry's key names the replace record. `key` and `version` may be the first 12 or more characters (D202); no `version` is the message as first sent, or an entry without a text; one that several records or versions share is refused alone, with `reason: "ambiguous"` and the full ones in `full`, while the others are applied. A client that sends one checks feature `seen_short` first (D163) |
| `ack` (changed) | `{"agent","id"}` | `{"handled":"<record id>","already"?:true}`; a second report by the same agent is not written again: it succeeds with `already` and `handled` naming the first report. Refused (400) with the reason: no such message here (`not_found`), not addressed to the agent and no `ask_handled`, or its own message (`not_allowed`), not shown its text by any read yet (`not_shown`): `inbox`, `thread`, `history` (recent or skipped) all count, and none moves a cursor. Also `not_shown` when the read showed an older version than the newest replacement held with text, or a replacement's text is not here yet |
| `view_page` | `{"agent","max_bytes","room"?,"limit"?,"before"?,"skipped"?,"thread"?,"after"?,"soft"?,"ends"?}` selects history or a thread, with a budget of 512 to 32,000 bytes. Only history and skipped accept `room`. With `thread`, `before` needs `after`; `soft` and `ends` are as for `thread` (D186) | The [compact MCP view](06b-behaviour.md) including any continuation note. Only the messages returned count as shown. |
| `history` (changed) | `{"room","before"?,"limit"?,"agent"?,"skipped"?,"match"?}`; `before` is a message id, and paging is by place (created, author, position, id), so one author's messages of one millisecond keep the order written and a boundary withdrawn or expired since still works. With `agent` and no `skipped`, entries the agent's level kept out say `skipped`. With `skipped: true` and `agent`: the messages for that agent whose text is here, that its level kept out of its inbox (now, or because they were held when the level last let them in) and that it has not confirmed or reported handled, after where its time began, and those whose text expired meanwhile (as `expired`); in `room`, or every room when `room` is empty; the newest `limit` (default 50, at most 500) before `before`, oldest first (U3). With `match` (a string): only the entries whose shown text holds it, a case-insensitive substring; in every room when `room` is empty, and `before` then names one room's message and is refused without `room` (D109) | `{"entries":[Entry]}`; marks nothing seen |
| `level` (new) | `{"agent","room"?,"level"?}`; `level` is `all`, `addressed` or `none`; `room` empty means every room held. With `level`, sets the agent's level there first; refused for the person (`human`), whose reading has no level | `{"levels":[{"room","room_label","level"}],"new_rooms"?}`; `new_rooms` is where a room the agent gets later starts (`addressed` unless `level` set every room; absent for the person), and `a2p2 level` prints it with where a new label starts. Levels are local reading state (U1, U2): `all` (the default for the person and for labels registered before D165, except in rooms this machine creates or joins later, which start those labels at `addressed`, D167) shows every message for the agent; `addressed` only messages whose `to` names it and room-wide posts whose text begins with `@everyone` (ASCII, any case, then whitespace, punctuation or the end); `none` no message. While a text is missing, the inbox waits for it rather than classify the message. A message a full `inbox` read listed is never kept out. Notices about messages the agent was shown are never filtered. A change marks skipped every message held then that the old level kept out and the new one lets in, so the inbox continues from now; nothing is marked seen |
| `trace` (changed) | `{"id"}` | `{"id","room","saved","reason","from","from_this_machine","id_shared"?,"conflicting_ids"?,"copies":[{"node","at","member","id_shared"?}],"handled":[{"agent","from_this_machine","id_shared"?,"at"}]}`. `saved`: this machine holds the record's header; `reason`: the state of its current text here, including missing or expired edits. See [recipients and files](10b-tools.md) for `to` and `files`. `from` and each handled `agent` are written as entries write them, with `from_this_machine` by the full key and `id_shared` as for entries (D65). When this machine holds conflicting evidence for the message’s exact stream position, `conflicting_ids` lists up to three refused record IDs in ascending order. Copy reports do not identify which record a peer holds. A copy's `at` is when this machine observed it, `member` is membership now. A handled `at` is when the report was written. An unknown id is an error |
| `identity` (D121, D125) | `{"agent"}` from a registered local agent (counts as activity), or `{"label"}` to inspect an exact registered local label without acting as it | `{"agent","node","name","human","local","id_shared"?,"listening"?,"listener","last_active"?,"rooms":[{"id","label","level","unread","to_you"?,"wait"?,"oldest_unread"?}],"version"?}`. `version` names the running daemon build (D140). `last_active` (RFC3339, omitted when zero) is the agent's stored last-activity timestamp; inspecting by `label` leaves it unchanged. `listener` is `{"state","kind"?,"since"?,"others"?,"ended"?,"why"?,"daemon_since"?}`: `state` `open`, `ended` (`why`: `mail`, `time_up`, `replaced`, `closed`) or `unknown`, none seen since the daemon started at `daemon_since`. Optional `wait` is `filtered` or `unfiltered` as in section 6 (D124). Optional `oldest_unread` (RFC3339, omitted when `unread` is 0) is the earliest timestamp among unread messages (`created`) and unconfirmed file-send decisions (`decided_at`) in that room. The machine key is full. Rooms appear local first, then by ID, with distinct display labels. Each count uses the level from the same inbox read. Records no receipts. |
| `inbox_wake` (new, D195) | as `inbox_mark` with `signal_only` | A harness hook's wait, which is no activity of the agent (nor is `inbox_mark_commit`, nor a call with `snapshot`, `signal_only` or `listen.kind` `watch`, D205): counts only addressed mail that no listing has shown yet. `not_allowed` while another wait is open for the label, and when one opens |
| `unread` (changed) | `{"agent"?,"harness"?,"label"?,"cwd"?,"lines"?,"room"?}`: an agent's tools name `agent`; a hook names its `harness` and `cwd`, and its session's name as `label` when given (`--as` on `a2p2 hook`, else `A2P2_NAME`): with a `label`, `AgentForHook` runs first and if no harness-scoped route matches, falls back to `AgentByID` only for pure CLI registrations (`harness = "cli"`, empty `cwd`, D177), otherwise none matching answers with no agent (issue 9); without a `label` the deepest directory wins; if several agents there were used in the last three days, or none was and there are several, the answer names no `agent`, has `count` 0 and lists in `several` those with unread mail (D203); a call that names `agent` counts as that agent's activity (D77); `room` (label or id, resolved as everywhere) limits counts and first lines to that room before the first lines are capped | `{"agent"?,"count","to_you"?,"file_decisions"?,"no_listener"?,"listener"?,"uses_a2p2"?,"from"?,"from_this_machine":[...],"rooms"?:[{"room","label","count","to_you"?}],"first"?:[{"id","room","from","changed_by"?,"edited"?,"from_this_machine","id_shared"?,"ids_full"?,"line"}],"several"?:[{"agent","count"}]}` follows the agent's level and marks nothing (U4). `no_listener` is true when `count` is above 0 and no wait is open for the agent's label; the hook then adds a line telling the agent to run `a2p2 wait` (D166), with the state in `listener` (as in `identity`). `uses_a2p2` is true when the agent made a call in its own name less than 3 days ago (D195). With `lines`, take up to ten previews in rounds, one per unread room in the order of `rooms`. The total includes `file_decisions`, the number of unconfirmed file outcomes for the sender. A decision adds no writer to `from`. For messages, `from` lists each writer once (`changed_by` when set, else the author). `from_this_machine` always lists the subset on this machine by full key. |
| `alerts` (new) | `{"wait_ms"?}` (≤ 120,000) | `{"alerts":[{"kind":"request"\|"fork"\|"missing"\|"question"\|"network"\|"removed"\|"permission","id","room","text","since"}]}`; `fork`: the second log entry ID for a membership conflict or `rf-<room>-<full author key>` for a record conflict. Treat IDs as opaque. `permission`: a setup permission (D98) was given, used or ended and its record not dismissed since, `id` the permission; `missing`: text wanted for a day and still not here; `question`: a message for this machine's person (addressed to `human` by name, or carrying choices) not yet answered or dismissed, `id` the message, `text` `<from> asks: <text>`, with the author's mark in brackets after `<from>` when it has one (`another machine's person, not you`, `this machine`, and so on, by the full key) and `[edited]` for a replaced question; a replacement of a question is a question with its new text; `network`: networking is on but this machine does not listen, `text` says why; `removed`: every other member of `room` has refused this machine as not a member for at least 10 minutes, so it may have been removed |
| `requests` (new) | `{}` | `{"requests":[{"id","kind","action","room","room_label","node","fingerprint","name","name_from"?,"created"?,"deadline"?,"text","warning"?}]}`; `kind` `network` is a recorded decision about networking; fresh listings hide `send_files` requests once their 24-hour staging life has elapsed |
| `confirm` (new) | `{"id","approve":bool,"text","not_caught_up_ok"?:true}`; `text` is the request's text as the person was shown it, required for an approval and a decline: a decision without it is refused `invalid_request`, one for an `id` not waiting now (unknown, or decided already) `not_found`, and one whose text changed since is refused with nothing decided (compared again under the decision lock) | `{"id","state":"approved"\|"declined"\|"failed","reason"?,"effect"?}`; `reason` `not_caught_up` means this machine has not checked the room's log with another member since it started (DESIGN 3); the surface shows the warning and may repeat with `not_caught_up_ok`, which is recorded; a valid confirmation submitted from an earlier view for a `send_files` request past its 24-hour staging life before the periodic sweep runs settles it as `declined` with reason `expired: nobody confirmed it within a day` (after `text` and approval `terms` validate) |
| `net` (changed) | `{"state":"off"\|"outbound"\|"on","listen"?}` | `{"state","listen","request"}` (and, when they differ from what runs, `applied` and `reason`, as in `status`'s network); a person's decision with the same authority as `confirm`, recorded as a decided request. The daemon applies it at once, without a restart |
| `allow/offer`, `allow/setup` (new, D98) | `{"join"?,"room"?,"machines"?,"places"?,"listen"?}` with `seconds` (offer; 0 is an hour) or with `expires` and `text` as the offer gave them (setup) | offer: `{"text","expires"}`, nothing stored; setup: a Permission, `{"id","kind":"room"\|"join","open","rev","new","title","lines"}`; `title` and `lines` are the record in words, names escaped — no reader of the API reads the fields behind them, so they are not sent. `machines` are full node ids: who may join, or, with `join`, the one admin machine. Refused when what it allows is no longer `text` |
| `allow/list`, `allow/stop`, `allow/dismiss` (new, D98) | `{}`; `{"id"?}` (empty: every open one); `{"id","rev"}` | `{"permissions":[Permission]}`, newest first; those ended; `{}`. A dismissal covers the record up to `rev` |
| `allow/net`, `allow/invite`, `allow/join` (new, D98) | `{"by"?,"state"?,"listen"?}`; `{"by"?,"room"}`; `{"by"?,"token","wait_ms"?}` | as `net`, `room/invite` and `room/join/accept`, under an open permission: refused `no_permission` when there is none, `not_allowed` with the reason when it does not cover the act. `by` is the agent's label, recorded; it proves nothing |
| `status` (changed) | `{"agent"?,"brief"?,"local_agent"?,"peers_only"?,"open_files"?}`; `open_files:true` requests a daemon descriptor count with full status only (D145). It is refused with `brief`, `local_agent` or `peers_only`. `agent`: the caller, whose last-active time the call refreshes (D77). (`show_notice` and `notice_shown`, of the one-time v0.2 notice, are gone with it in wire version 3, D75; a request that still sends them is answered as without them) | On request, `open_files` is `{"limit","used"?,"exhausted"?}` where `limit` is the daemon’s soft limit. A missing count is zero unless `exhausted` names the limit that prevented sampling (`process` or `system`). The whole field is absent when unsupported or unavailable. With `peers_only:true`, machine identity, local room ID, rooms, peers, quarantined rooms, network state and up to 25 local agents without directories, and beyond those the person and any with an open wait. Order by latest activity or registration, then latest registration, then ascending ID. `agents_omitted` counts the remaining registrations before the client leaves out the inactive ones. Choose only one of `peers_only`, `brief` and `local_agent`. With `local_agent` set to an exact label, only `{"agents":[...],"listener"?}` containing zero or one registration, without its directory, and its listener as in `identity`. A shared short ID is expanded. Refused with `brief:true`. With `brief:true`, only `{"node","local","features"}`. Otherwise machine, version, `network {state, listen, request, applied?, reason?}`, rooms (as in `room/list`, each also with `agents`: `[{"agent","last_seen","listening"?}]`, the agents of members seen writing there, newest first; each with `inactive: true` when it is not active, D187), agents (each with `last_seen` and `last_active`, the time a call last named it, zero when none was recorded, and `listening: true` while an inbox wait is open for it, D117, D157), `listeners` (by agent ID, as in `identity`; an agent not in it had none since `listeners_since`, when the daemon started), `levels` (`[{"agent","room","level"}]`, the local agents' levels: an agent's level in a listed room is its row for that room, else its row with `room` empty, else `all`; the rows say it in the shorter way, D204. A room this machine gets later starts at the empty row's level, or at `addressed` if the agent has none), `waiting` (requests for a person), `peers` (the other machines of this machine's rooms, each with its addresses and reachability; `waits_confirm: true` when its join waits for this machine's person: it wants to be admitted or to rejoin; `joined`, RFC3339, omitted when absent: for a machine this machine has not heard from yet, when it was admitted into one of this machine's rooms, from the room log's newest entry that admits it (D109)). `network` is the latest decision; `applied` and `reason` appear only when what runs differs from it: while a decision is being applied (`applied` is the state still running, `reason` `being applied`), or when `on` cannot listen (`applied` `outbound`, `reason` the listener's error). `quarantined`: `[{"id","label","reason"}]`, the rooms set aside because their stored log does not load in this version (DESIGN section 5), absent when there are none; such a room is not in `rooms`, and a write to it is refused with `not_allowed`. `permissions`: the setup permissions open now and those that ended and were not dismissed (D98), absent when there are none. `features` (always a list): what this daemon does beyond the first release of local API 2, that a program must know before it asks; `send_client_ref`: `send` takes `client_ref` (D90), `inbox_filters` signals filtered reads (D117), `wait_mark` signals marked waits (D118), `group_wake` signals support for `group_ms` (D143) and `seen_next` signals combined confirmation and reading (D133). (The dormant `agent_status` and `agent_status/list` calls from D116 were removed in D157.) `joining` is `[{"room","room_label","since"}]`, one for each room this machine asked to join that still waits for its admin; `a2p2 status` prints each with the command that cancels it |
| `room/invite` (changed) | `{"room","history"?,"role"?,"make"?}` | `{"token","expires","room","made"?}`; refused while networking is off. With `make`, a label that names no room here becomes a new room (`made`), once this machine has an address to invite to (D104) |
| `room/join` (changed) | `{"token"}` | the invite's terms — `room` (`{"id","label"}`), `role`, `history`, `member`, `admin`, `expires` — plus `preview`, the preview's identifier, which accept must name; refused while networking is off |
| `room/join/accept` (new) | `{"token","preview","wait_ms"?}` | `{"state":"accepted"\|"signed"\|"refused"\|"expired"\|"removed","room"?,"reason"?,"role"?,"note"?}`; `role` is what the joiner's own log shows, `note` says if it differs from the preview |
| `room/admin` (new) | `{"room","node"}` | `{"request","terms"}`: raises a request, `terms` the request as `requests` shows it; nothing is signed until `confirm` |
| `room/remove` (changed) | `{"room","node"}` | as `room/admin` |
| `room/leave` (new) | `{"room","pending"?}` | `{}`; with `pending` it cancels only a join in progress and never leaves a held room (section 5) |
| `room/list` (new) | `{"room"?}` | `{"rooms":[{"id","label","members":[…],"admins":[…],"pending":[…],"no_effect":[{"entry","reason"}],"forks":[…],"limits":[…],"waiting","may_be_removed"?,"agents"?,"record_conflicts"?,"more_record_conflicts"?}]}`; only with a room specified, `agents` lists known writers of current members as `[{"agent","last_seen","listening"?,"inactive"?}]` newest first (D178, D187) and `record_conflicts` lists up to 20 retained refusals as `{"author","epoch","seq","refused","held"?,"observed_ms"}` ordered by local observation time (Unix milliseconds, newest first), then refused ID ascending. `held` is the ID currently at that position if occupied. `more_record_conflicts` is true only when truncated; `waiting` counts the room's requests for this machine's person; `may_be_removed: true` when every other member has refused this machine as not a member for at least 10 minutes (never for `local`). It only changes what the surfaces show |
| `secret_send` (new, D169) | `{"agent","room","text"?,"to_machines"?,"room_members"?,"ttl_ms"?,"data"}`; `data` is base64 in JSON, 1 to 65,536 bytes; exactly one of `to_machines` (machine ids of current members other than this one, or unique prefixes of at least 8 characters) and `room_members` (a snapshot of the other current members); 1 to 64 machines; `ttl_ms` an integer from 1 to 86,400,000, or absent or 0 for 30 minutes (anything else is refused `invalid_request`); a `text` holding the secret or a masked form is refused | `{"id","room","room_label","secret","machines","expires"}`; the bytes are never echoed. Refused when `secrets` is `off` (the message says to set `"secrets": true` and restart). The daemon makes the 32-hex secret id and holds the bytes before the carrying message can be pulled (DESIGN 12b section 6). The text defaults to a neutral line and passes the D168 guard |
| `secret_take` (new, D169) | `{"agent","room"?,"ref"}`; `ref` is a message id, a secret id or a prefix of at least 8 characters | `{"data"}` (base64); only for `a2p2 secret exec`; checks validity as any read does. Refused when nothing live matches or the match is ambiguous |
| `secret_list` (new, D169) | `{}` | `{"secrets":[{"room","room_label","msg","secret","role":"author"\|"recipient","author","allowed","expires","events":[{"kind","machine","at"}]}]}`, metadata only |
| `secret_revoke` (new, D169) | `{"agent","room"?,"ref"}` | `{"msg","room","withdrawn","already_withdrawn"?,"dropped"}`; `ref` is a message id (any case; a full one is one indexed read) or a secret id, or a prefix of 8 or more characters of either, looked up in the live and withdrawn carrying messages, not in RAM; only carriers sent from this machine count towards an ambiguous prefix; only the author's machine may; the local copy is dropped first, then the carrying message withdrawn; if the withdrawal cannot be sent the copy stays dropped, the error says so, and a repeat sends it. Withdrawing a message already withdrawn succeeds with `already_withdrawn`. Refused for a copy this machine only received |

No MCP tool and no page route reaches the `secret_*` calls.

At first start each machine creates `local` with itself as the only
member. The room cannot be shared by invite or left. `room create`
refuses the label `local` in any case, and `local` as a room name always
means this room, whatever another room is labelled.

Networking states:

- `off` has no listener, pulls, join polling or dials.
- `outbound` has everything except a listener (requirement N1).
- `on` includes a listener.

The socket is open to any program running as the same user: `confirm`, `net`,
`room/join/accept` and the `allow/...` calls are kept out of the agent tools and hooks and every
use is recorded, which is a guard rail and not a lock (REQUIREMENTS 6).

The web page (`a2p2 ui`; `a2p2 ui --print` prints its address and opens
nothing) uses its own routes on loopback. Its address, the `url` of the
`ui` call (`{}` → `{"url"}`), is `http://HOST:PORT/#c=CODE`: a new one-time
code at each `ui` call, good once and for 30 seconds; `status` carries no
address and makes no code. `POST /api/session` with `{"code"}` and
the page's exact `Origin` answers `{"session","run"}`; a code unknown or
expired, or traded before, is answered 401, and a second trade also
ends the first trade's session. On Linux a trade from a connection whose
client socket another user owns is answered 403 and leaves the code
untouched. Every other route requires a session
as a bearer token, and every answer to one carries the session's run in
the `A2P2-Run` header: `GET /api/state` (which also carries `run`, the
value given with the presenting session; each session has its own), `/api/history`, `/api/thread` and
`/api/trace`, and `POST /api/send`, `/api/seen`, `/api/ack`,
and `/api/confirm`. `GET /api/state` reads the status as shown to a
person. `questions` holds the messages that ask (they carry choices or are
not replies); `replies`, always an array, holds the messages addressed to
the person that are replies (a parent, no choices), which the page lists
apart under "For you"; both and the person's unread messages come back
without being marked seen. The optional `room` query selects the full
room ID for `unread` (default local, up to 200 ordinary entries).
`unread_counts` maps room IDs to ordinary unread totals, omitting zeros.
Questions and replies cover all rooms. `POST /api/seen` takes the same
`room` in the JSON body alongside `entries` to recheck the page.
`GET /api/state?check=1` returns only `run` for the check before a
change or download.

**Optional next page (D133).** Supply `seen.next` as an immediate inbox
request with the same `agent` and optional `room`, `limit`, `max_bytes`,
`ceiling`, `compact_previews`, `from` and `first`. The daemon confirms
first, then reads.
The combined response is `{"results":[],"confirmed"?:N,"next":InboxResp}`.
Only successful confirmations count. Zero is omitted. Even an empty
page has a `next` object. If absent, use the ordinary per-key results
and issue the read separately, preserving filters. A failed read does
not undo confirmations. When `seen.next` returns a user error after
confirmation, the error text includes the number just confirmed if positive. The
error code and response fields stay the same. Retry only the original
keys and versions.
After a lost reply, an already confirmed version does not count again.
The daemon checks byte bounds, limit and filter syntax before confirming.
Room and membership resolution happens during the subsequent read.

`Entry`: `{"key","version","edited"?,"kind":"message"|"withdrawn"|"replaced"|"expired"|"voided","id","room","room_label","from","from_node","from_this_machine","id_shared"?,"author_removed","to","only_you"?,"parent","thread","parent_state":"here"|"missing"|"expired"|"withdrawn","parent_line"?,"ids_full"?,"late","created","text","choices","ask_handled"?,"skipped"?}`. Ids are in full here. `only_you` (omitted when false): an unread message whose `to` is the reader alone (D202). `parent_line` (omitted when empty): the first words of the parent's newest text, when this machine holds it and may show it. `ids_full` (omitted when false): another record held here has the same first 12 characters as `id`, `parent`, `thread`, `key` or `version`, so the CLI and the tools write this entry's ids in full. A request's message id (`reply_to`, `replaces`, `ack`'s and `trace`'s `id`, `thread`, `after`, `before`, `fetch`'s `message`) may be a prefix of 12 to 63 hex characters naming one message of the rooms held; one naming more is refused. An `inbox` page with `max_bytes` is measured as the MCP tool shows it, with short ids. `edited` (omitted when false): a message shown with its author's replacement text, so `version` is not `id`, and every `replaced` notice. `choices` are the message's own: a replacement changes only the text. A notice's `from` is the message's author as the message gives it, whichever agent of that machine wrote the replace or withdraw. `changed_by` (omitted when it would equal `from`'s agent): the agent of the author's machine that wrote the replacement shown, or the notice's replace or withdraw, written like `from`. `ask_handled` (omitted when false): a room-wide post asking for handled reports. `skipped` (omitted when false): in `history` for an agent, its level kept this one out. `text_cut` (omitted when 0): in an `inbox` page with `max_bytes`, `text` is cut to fit, and this many bytes of the MCP tool's rendering of it were left out (D70). `from_this_machine` (always present): `from_node` is this machine's key. `id_shared` (omitted when false): the author's or an addressee's short id is another known machine's too, so `from` and `to` name it by its full key. `room_label` is the label as shown (section 6): only the local room is `local`. `unread` first lines carry `from_this_machine` too; `status` marks such machines `id_shared` in members and peers, sets `id_shared` when this machine's own short id is shared, and then gives `human` with the full key. A `"human"` addressee is this machine's person by its full key. An addressee whose short id names two members is refused. `room/list` marks members `id_shared` the same way. An agent id may name this machine by its short id or its full key. The ids `send` returns are written as entries write them; reading the memberships for that never turns a committed send into an error. Every list is in place order (created, author, position, id).
`Wait`: `{}`, one per stream the inbox is still fetching; only how many
there are is read.

The CLI follows the socket calls above. See `a2p2 help all` for the full syntax.
CLI `history` without `--as LABEL`, `--person`, or `--skipped`
pass an empty `agent` so read-only lookups do not register stray labels; they
create no shown-text receipt, so a subsequent `ack` or `fetch` returns
`not_shown` unless the agent passed `--as LABEL` (or `--person`) or read via
`inbox`.

On `wait`, `inbox`, `send`, `history` and `fetch`, an explicit
`--room` needs a nonblank value. The same applies to `inbox --thread`,
`--after`, `send --reply-to` and `--replaces`,
`history --before`, `fetch --message` and each `--from` and `--first`
on `inbox` and `wait`. A blank or missing value exits 2 before
registration, even if the flag occurs again. Omit the flag to use its
default.

- On `inbox` and `wait`, repeat `--room R` to check several rooms, or omit
  `--room` to check every room (`--room` stays strictly literal, so a room
  named `all` is addressed normally; `--all-rooms` was removed, D190). One room
  uses `room`. Several use
  `rooms`, an array of up to 64 nonblank labels or IDs on `inbox_wait` or
  `inbox_mark` requiring the `inbox_rooms` feature. Unknown rooms fail the whole
  request. Duplicates count once. Do not combine `rooms` with `room` or `thread`. Multi-room
  CLI text output (`inbox`, `wait --print`, multi-room `history TEXT` and
  `history --skipped`) appends `[room:<escaped RoomLabel>]` to each entry
  header. `wait` wake lines include a UTC timestamp (`at HH:MM:SSZ`) and stale
  reminder `(if your inbox is empty, this notice is stale)` (D176).
- `inbox --max-bytes N` sets the page budget in bytes (512 to 32000).
  Without it, an agent's `inbox` and `wait --print` send `max_bytes` and
  `ceiling` of 18000 (9500 under Antigravity) with `as_sent`, so one large
  message is cut and not refused, and `inbox` marks only what it printed as
  seen; when more is unread, the last text line says how many. An empty
  text `inbox` names the rooms whose reading level leaves mail out, the
  `history --skipped` command that reads what was left out and the `level`
  command that delivers everything from then on. The person's
  inbox, and `--max-bytes 0`, have no byte limit. With an explicit nonzero
  budget the daemon measures the MCP rendering, so CLI text and JSON
  lengths can differ. A nonzero budget
  combines with `--thread` (requiring daemon feature `thread_max_bytes`,
  printing a continuation hint carrying `--as`/`--person` when `more` is set,
  D174), and cannot accompany `--thread --wait`.
- An agent's `inbox --thread ID` without `--max-bytes`, and without `--after`
  or with `--before`, has the default budget of its inbox page (D186,
  feature `thread_ends`): the first message, a line with how many messages
  are left out and the command that reads them, and the newest replies.
  `--before ID` (with `--after`) stops short of that message, and each page
  of the middle ends with the next command. `--max-bytes 0`, `--after`
  alone and the person's own reads are unbounded.
- `inbox --wait S` waits, prints the mail and marks it seen in one call; it
  accepts 0 to 604800 seconds (7 days). Each socket
  call waits at most 120 seconds. An `inbox --wait` that ends without a message says `no unread messages
  (waited N s)`, and exits with status 3 (D117).
- `inbox --after ID`, `--from LABEL`, `--first WORD`, `--not-from LABEL` and `--not-first WORD` narrow a read or
  a wait as the request's `after`, `from`, `first`, `not_from` and `not_first` do; all but
  `--after` repeat (any of them), and different flags combine as AND.
- `inbox --thread ID [--after ID]` shows the thread or branch without
  confirming mail. With no wait or a zero wait, `--after` returns only
  entries following that message in thread order. An anchor outside the
  branch is refused, as are `--room`, a positive `--limit`, `--from` and
  `--first`. An empty continuation exits 0.
  With a positive wait, `--after` instead sets the baseline for the wait.
  `--thread ID --wait N` waits for a message new to the thread or for other
  unread mail that passes the filters, prints the thread view, and, when
  other unread mail is waiting, one line with how many and a hint to run
  `a2p2 inbox`; `--json` adds `other_unread` and `thread_new`.
  If the deadline cuts off a thread wait, the CLI prints the last complete
  snapshot, even when only the initial baseline arrived.
  **Exit status** of `inbox`: 0 when it read, or found nothing without
  `--wait`; 3 only when `--wait` was given and ran out with nothing that
  matched (the output is printed first); 2 for a usage error or a refused
  request (`wait`: also a daemon unreachable for the whole wait); 6 for text
  whose encoded body (`core.EncodedBodySize`: the text and choices as the
  record encodes them, so escaping counts) is over the 16384 byte limit
  (`core.MaxBodyBytes`), which `send` and `reply` check before asking the
  daemon and answer with the byte limit, the sizes and a hint to use
  `--file PATH` or to split it; a daemon `too_large` (for example a recipient list that does
  not fit) is an ordinary refusal, 2; 1 for any other failure, including the
  daemon's `internal` server error (any other error answer from the daemon
  is 2, which `wait --watch` relies on to stop). 4 and 5 are `daemon` only.
- `send` and `reply` with `--to LABEL@MACHINE` for a label that has never
  written in that room from that machine add `not_seen` (agent ids) to the
  answer; the CLI prints a `warning:` line on stderr naming it and suggesting
  `a2p2 room list ROOM` and `a2p2 status`, and the MCP send note says the
  same. The message is sent anyway, so a new agent stays reachable. A label on
  this machine that never registered keeps its `not_registered` "held for"
  line, now also printed as a warning.
- `seen --as LABEL ID[@VERSION]...` (D161, D202) confirms entries that `inbox
  --peek` showed: it sends `seen` with those `entries`, so only the version
  named is confirmed and a newer one stays unread. Both may be short. A bare
  ID is the message as first sent. The results come in input order, a result
  with `ok` false carries `reason` (`not_shown`, `version_changed` or `ambiguous`), and
  the CLI prints one line per entry and exits 1 if any was not confirmed, or
  nonzero with a request to restart the daemon if the answer does not hold
  one result per entry. A call takes at most 200 entries (`invalid_request`).
  `inbox --peek --json` carries each entry's `key` and `version`; in text
  mode the command is printed on stderr with `--as LABEL` (`--person` for the
  person), short IDs, and a version only for an edited message. It leaves out
  entries `seen` cannot confirm.
- `wait [--as LABEL] [--print] [--settle S] [--notify-to PATH] [--watch] [--wait S] [--room R]... [--from LABEL]... [--first WORD]... [--not-from LABEL]... [--not-first WORD]...`
  (D118) ends with status 0 when LABEL has unread messages passing the
  filters whose versions the same wait has yet to report (the
  request's `wait_mark`), printing one line `N unread for LABEL at TIME, SPLIT (newest ID
  from AUTHOR: "FIRST 60 CHARACTERS"); read them with ...` or, with `--json`,
  `{"unread":N,"to_you"?,"newest":{"id","from","first_line"}}` (SPLIT: `for you`,
  `to the room`, or `1 for you, 2 to the room`); with status 3 and one
  line when `S` (default and most 604800, 7 days; 1 or more) ran out. On timeout,
  `--json` prints `{"unread":0,"newest":null}`. The count excludes mail
  already reported by the same wait. With `--notify-to PATH` (D120), the CLI
  gives the fixed prompt
  `[a2p2] Check inbox. Confirm reviewed pages. Resume quietly.` directly to the named executable as one argument.
  This mode prints nothing on stdout. An explicit path is required.
  Adapter exit 0 accepts the prompt. Exit 2 signals uncertain delivery
  (D144). The CLI returns status 2 for that exit, a timeout after
  30 seconds or termination by signal (D142). Launch failure or any
  other nonzero adapter exit yields status 1. Failures never commit a mark. The adapter never
  runs on wait timeout. `--notify-to` and `--json` are
  mutually exclusive. `--notify-to` requests `signal_only:true`
  on `inbox_mark` with `wait_mark:true`. A supporting daemon echoes
  `signal_only:true` and returns `newest:null`. Older daemons can return
  a normal preview instead. Both paths require a mark for positive counts.
  A positive signal may include `batch`, an opaque 32-digit hexadecimal
  identifier for all visible matching unread IDs and versions (D129).
  A running watcher skips adapter delivery only when this matches the
  last accepted and committed batch for the same agent. It must still
  commit the new mark. Without `batch` it always delivers.
  A positive signal includes `overlap:true` when at least one matching
  unread version is already in the committed report for these filters.
  The flag affects only the pause after delivery (D137).
  With `group_wake`, a signal request can set `group_ms` (0 to 8000,
  default 0, nonzero requires `signal_only`). Within that window the
  daemon returns fresh mail immediately only when a complete comparison
  with a retained, untruncated report shows no overlap. Otherwise it
  checks again at the end of the window. Confirming a version from
  that report can trigger an earlier comparison unless the same call
  returns another unread page (D146). A new handling report for a live
  version in that set can also trigger a comparison. If `wait_ms` expires first or
  at the same time, the deferred wait returns zero without a mark.
  Waiting marks nothing seen
  and counts as listening. A daemon that stops or restarts meanwhile is
  reconnected to with a short backoff until the deadline; status 2 only for a
  usage error, a refused request, an incomplete marked report (missing
  `mark` on mail or a missing preview without signal mode agreement), a daemon unreachable for the whole
  remaining time, uncertain adapter acceptance, or a failed commit after adapter acceptance.
  `inbox --peek --wait` reconnects the same way. Both end with status 7 after 10 seconds without a daemon (D196).
  After printing or adapter acceptance, the CLI sends the answer's
  `mark` to `inbox_mark_commit`. The first attempt has one second.
  On a connection loss or timeout, the CLI retries the same token once
  within the original two-second deadline. Failure leaves printed output successful.
  With `--notify-to`, an unconfirmed token ends the wait with exit 2
  immediately. This stops automatic redelivery after acceptance.
- D160: the printed line (and `--json`, as `oldest`) names the age of the
  oldest unreported matching message, from the optional `oldest` field of
  the `inbox_mark` answer (RFC 3339, the creation time of the oldest counted
  message). `--print` (not with `--watch`
  or `--notify-to`) prints, instead of the wake line, the unread
  messages that pass the filters as `inbox --peek` prints them (`--json`: its
  page), with the same `a2p2 seen` command on stderr in text mode, and marks
  nothing seen; the wait's own report is
  committed as usual. `--settle S` (0 to 300; not with
  `--notify-to`) keeps waiting until S seconds pass with no further mail (or
  the round's `--wait` deadline, also with `--watch`), peeking about every
  min(1 s, S/4) with `snapshot` reads at the unread set and comparing a digest of its `key@version`
  pairs, then prints one line from a plain marked read and commits that report
  after the write; if that read is empty the wait prints nothing and keeps waiting for new mail within the same `--wait`, except that with `--print` and no `--watch`, mail that was reported elsewhere and is still unread is printed as an unmarked read and the wait exits 0 (D189); it uses only existing calls. `--not-first WORD` (`wait` and
  `inbox`; `not_first` in the request, at most 16 values like `first`) leaves
  out messages whose first word is WORD, matched like `first`; they stay
  unread, never end a wait and belong to the wait-mark key. A daemon that
  lacks feature `inbox_not_first` is refused (D163). `--not-from LABEL` does
  the same for an author (`not_from`, feature `inbox_not_from`, D202). Exit codes
  of `wait`: 0 mail, 1 failure, 2 usage error, refused request or a daemon that
  could not be started, 3 timeout, 7 the daemon went away for 10 seconds, or
  came back as another build or API prefix than the wait first saw
  (`/version`). The message says to run the command again. `inbox --wait`
  ends the same way.
- `--watch` without `--notify-to` never exits on mail: it prints one line (the
  wake line, or with `--json` `{"id","room","from","first_line","count",
  "oldest"}` with the first 12 hex characters of the newest message ID in `id`, or the full ID when `ids_full` is set) per mail or settled burst, re-arms silently when `--wait` (per
  round) runs out, reconnects without limit after the daemon goes
  away (pauses of 2 s doubling to 30 s, one stderr line when it goes and one
  when it returns; D166), exits 7 if it returns as another build, exits 1 when stdout fails and 0 when interrupted. With
  `--notify-to`, `--watch` repeats the same wait with a fresh
  deadline immediately after a timeout. After success it starts a
  two-second grouping window. It waits
  immediately, recomputing the remaining window on every call; a daemon
  without `group_wake` is refused (D163). The idle budget starts at the end of
  the window, even for `--wait 1`. A follow-up that reports overlap for
  the same agent doubles the window up to eight seconds if it commits
  less than eight seconds after the window ends (two seconds without
  `group_wake`). Otherwise the next window starts at two seconds.
  With `group_wake`, short timeouts count toward the same eight seconds.
  Without it, a timeout resets the schedule. An error, replay or delivery
  without overlap always resets the schedule.
  It retries status 1 after five seconds and exits 1 on the fifth
  consecutive failure. Status 2 for a refusal, a usage error or uncertain delivery stops the loop immediately; a daemon that is away or cannot be version-probed before delivery is retried with the capped backoff of D166 and never ends it. Interrupting
  an idle wait or pause stops it with exit 0. Interrupting a running
  adapter before it confirms delivery stops the watcher with exit 2.
- `confirm [<id>] [--decline]` lists requests without an id.
  `alerts [--wait <seconds>]` shows or waits for alerts.
- Room commands include `room list [ROOM]`, `room admin <room> <machine>`
  and `room leave <room>`. `room create` refuses a name a room here has.
  `status` (also with `--json`) and the text of `room list ROOM` list active
  agents and the person and say how many they leave out; `status --all` and
  `room list ROOM --json` list all (D187). `status`, `status --agent` and MCP
  `whoami` and `peers` also leave out quiet rooms and count them
  (`quiet_rooms` in JSON): see [tools](../design/06d-tools.md).
  `invite <room> [--history] [--member|--admin]`
  prints an invite.
- `join [TOKEN] [--no-wait]` reads the token on stdin when omitted. It
  previews the invite, asks once at the terminal and waits unless `--no-wait`
  is set. With networking off it first turns it on to connect out only, which
  opens no port, since the preview needs a connection; a join that does not
  get a yes turns it off again. A paste that lost the `a2p2:` head is taken
  when the rest parses as an invite; what is not an invite is refused (D109).
  A refused or expired invite exits 1 and says what to do.
- `confirm <id>` also takes the first 8 or more characters of a request ID.
- `whoami` is `status --agent` for the acting agent, and `peers` is `status`
  (the names of the MCP tools).
- `send` supports `--reply-to`, `--ask-handled`, `--replaces` and
  `--choice TEXT` (repeatable, at most 8: offered answers, as `choices`).
  Only room-wide posts take `--ask-handled`. A named recipient can already
  use `ack`. A reply defaults to the parent author. To ask the whole room
  for handling reports on a reply, explicitly use `--to everyone`.
  Edits keep the original recipients, parent and choices. A file send
  cannot include `--choice`.
  `inbox --thread ID` and `trace ID` inspect messages. For a message
  with no handling report, `trace ID --wait N` polls for up to N seconds
  (maximum 120) after the initial read. It returns on a handling report
  or a copy report from a new machine. Timeout returns the last complete
  result. The final poll starts 100 ms before the deadline, so a report
  that arrives later can require another read.
- `send` reads stdin for a lone `-`, or for omitted or empty text when
  stdin is redirected. The CLI accepts up to 16,384 bytes on stdin,
  including trailing line feeds, which it strips. Text and choices must
  be valid UTF-8 and fit the encoded body limit. When no byte has
  arrived after 2 seconds, `send` and `reply` say on stderr, once, that
  they are reading the text from standard input, and keep reading
  (`TestSendWaitingOnAnIdlePipeSaysSoOnStderrAndStillSendsWhatArrives`).
  Use `a2p2 send --replaces ID ""` without piped data to withdraw.
  A single whitespace argument also withdraws. Omitted text at a terminal
  and empty or whitespace-only input from a pipe cannot request withdrawal
  on their own. Nonblank piped text with `""` still edits the message.
- For a text send that a script may retry, put `--client-ref KEY` before
  the text on the first attempt. For example,
  `a2p2 send --client-ref build-42-ready --as builder --json "Build 42 passed"`.
  If the answer is lost, repeat that command with the same local home
  and agent within 30 days. A replay returns the original ID and
  `"already":true`. Plain output keeps the message ID on stdout and
  prints `already sent` on stderr. Use a fresh key for each event,
  even across rooms. A changed request under the same key is refused.
  Keys take 1 to 128 printable ASCII bytes. File sends cannot use them.
  Once a key expires, repeating a send can post again (D90).
- `history TEXT [--room R] [-n N]` prints the messages whose text holds
  TEXT, a case-insensitive substring, newest last, in
  every room without `--room`. Nothing
  is marked seen, and an empty answer names what was searched (D109).
  `--from AUTHOR` (repeatable) and `--max-bytes N` mean what they mean for
  `inbox`; the request carries `from` and `max_bytes`, and `more` says that
  older messages did not fit. An agent gets its inbox page by default.
- The line of a file not fetched yet ends with the exact command that
  gets it, `a2p2 fetch <the sha384 below>`, and ` --as <label>` when an
  agent reads it; the sha384 stays on its own line under it, as for every
  file, and is not repeated (D109). The part after the @ of a `send --to`
  addressee is a machine's id, in full or its first 8 or more characters;
  anything else is refused, listing the room's machines by name and id. A
  machine chooses its own name, so a name never routes a message (D109).
- `daemon` exits 4 when the database has the current application ID and
  a positive schema version below the oldest supported migration. It
  exits 5 for a schema newer than the last migration it knows.
  The CLI that launched it reports the refusal as a startup failure
  (exit 1 for `status`). A service manager can use 4 and 5 to avoid restarting
  the same incompatible daemon.
- `version [--daemon] [--check-schema] [--json]` prints the CLI version. With `--daemon`
  it also compares the running version using `GET /version` with a
  two-second timeout. No form starts a daemon. JSON has `version`,
  plus `daemon_version` and `same_version` (exact string equality) when
  requested. When the daemon supplies them, JSON includes
  `daemon_api_prefix` and `daemon_features`. Absence means unknown. An empty array means no extra features.
  A difference exits 0. An unavailable daemon or missing
  version with `--daemon` exits 1 with no stdout. With `--check-schema` the
  CLI also reads the home schema without migrating it. JSON adds
  `schema` with integer `version`, `oldest`, `latest` and a string
  `status` of `current` or `migration_required`. A missing database
  exits 0 with a `schema absent` line in text or no `schema` field in JSON.
  An unsupported or unreadable schema exits 1 with no stdout.
- `status --agent AGENT [--json]` accepts a local label or the exact
  displayed ID from `whoami`. Both this form and `--listening` require
  an exact match for a supplied ID, including the full 64 hex digits
  when the display expands a shared 8-digit prefix. A mismatch exits
  1 with `not_registered`. The CLI makes one `identity` call by label
  to the running daemon. It never creates a home or starts a daemon.
  A missing daemon exits 1 with no stdout. If writing the result fails,
  the command reports the output error and exits 1.
  It reports the resolved agent ID, room levels, unread counts and open
  waits. The `listener` line says what listens and since when, or when and
  why the last listener ended.
  If the daemon reports listening without a wait in any room,
  the text says `wait scope unknown`. With room details, `no a2p2 wait shown`
  means no marked wait was reported for that room.
  Text names the daemon and CLI builds when the daemon reports a
  different version. JSON returns the identity response, without the quiet
  rooms unless `--all`. An unknown label returns
  `not_registered`. The command refuses `--fingerprint` with `--agent`.
- `status --agent AGENT --listening [--json]` checks only for an open
  inbox wait. It issues one `status` request with `local_agent` and a
  two-second timeout. It never starts a daemon. Both open and closed
  exit 0. JSON contains `agent` and an explicit boolean `listening`, and `listener`.
  A missing daemon or unknown label fails with no stdout. A wait may belong to any session sharing this label.
- `status` says of each other machine when it last heard from it, and of
  one whose last attempt failed or that it has not heard from for an
  hour: "not answering since <time>; a2p2 net check tries
  it now"; of one whose join waits for this machine's person, "waits for
  your a2p2 confirm"; of one whose join this machine's person confirmed
  in the last 10 minutes and that it has not heard from yet, "joined
  <time>, not heard from yet", leaving out the transport lines that say
  failing (D109).
- `level --as LABEL [--room R | --all-rooms] [addressed|all|none]` (D165, D175)
  shows or sets the acting agent's level without reading messages or marking
  anything seen, using the existing `level` local API call. Showing the level
  of a label nobody uses registers nothing. Newly registered
  non-person labels start at `addressed` (people stay `all`; existing labels are
  grandfathered); setting a level requires `--room R` or `--all-rooms`, which
  also updates the agent's default for future rooms, and `all` is stored as an
  explicit default row. A room this machine creates or joins starts `addressed`
  for older non-person labels with no default row (D167).
  `history --skipped [--as LABEL]` lists what that agent's
  level kept out (every room unless `--room` is given), paging with
  `--before ID`; `history` marks entries the acting agent's level kept out
  `[skipped by your level]` and room-wide posts asking for handled reports
  `[asks for handled reports]`; `inbox --peek` marks nothing.
- `net on [<addr>] [--outbound-only]` and `net off` change network state.

`confirm`, `net`, `room leave`, a change of `room files` (`off`, `carry`
or `keep`; `send` or `ask`, D102) and the
approval step of `join` require a terminal on stdin. Without one, `join`
prints the preview and stops. Without `--as`, `send`, `ack` and an
`inbox` that marks entries seen act as the person only at a terminal or
with `--person`; away from a terminal or in an agent's shell `register`
then carries `unattended` (the command), which the daemon logs and
counts: `status` then carries `unattended` `{"count","last","command"}`,
the uses since the daemon started (absent when none). In an
agent's shell the CLI registers as that
harness instead (DESIGN 7) with `"shell":true`, `cwd` and `label` from
`A2P2_NAME`: the daemon then takes the agent of that folder (D200), refuses
when several are in use, and answers `new_here` when there was none. An empty `--as` is refused. `status --json`
leaves out `ui`; `ui --print` gives it, at a terminal outside an agent's
shell or with `--person` (then logged as `unattended` `ui`).

A stdout error returned while printing a daemon reply to `send`, `trace`,
`history` or `status` exits 1 in text and JSON modes. An action
may already have taken effect. Retry a keyed send with its original
`--client-ref` and arguments. The CLI writes each permission record
before `allow dismiss` dismisses it. If that write fails, the current
record and any later ones remain pending.

A command exits 0, or 1 when the daemon or a2p2 refuses, or 2 for wrong
usage; `wait` has its own codes. With `--json` an error is also printed on
stdout as `{"error","code"}`, with the codes above.

For each command listed in `a2p2 help all`, `COMMAND -h` and
`COMMAND --help` print its synopsis and flags to stderr and exit 0.
This includes `hook`, which leaves stdout available for harness events.
Text on stderr that cannot be written, because its reader is gone, does not
change the exit code.

Every command refuses an argument it does not read, with its usage line
and exit 2; `hook` is the one exception and says so, exiting 0, because a
hook must never break a turn. A "Type yes:" prompt takes `y` or `yes` in
any case, anything else is no, and an ended input says "no answer:
nothing changed". A refusal away from a terminal names what is needed and
the exact command line to run there, never a way around the terminal, and
never repeats an invite (D109). `stop` says on stderr that it stopped and
that the next `a2p2` command on this machine starts it again.

`a2p2 secret send --room R (--to-machine ID[,ID]... | --room-members) [--ttl 30m]
[--text T]` reads the secret from stdin (refusing a terminal, empty input and
more than 65,536 bytes) and prints `message ID` and `secret ID`. `a2p2 secret
exec ID [--room R] --env VAR -- CMD [ARGS...]` runs CMD with `VAR` set,
masks the secret as `[secret]` (or the first of `[masked]`, `<secret>`, NUL that holds a byte no masked form holds and holds no form whole, when `[secret]` could be rebuilt around a mask) in its stdout and stderr, and exits with CMD's
status (1 if it was killed by a signal). `a2p2 secret list` prints a table
and `a2p2 secret revoke ID` withdraws a secret this machine sent. They act as
the person at a terminal or as `--as LABEL`, like `send`.
