## 7. Local API and CLI

The socket is `$A2P2_HOME/sock` (default `~/.a2p2/sock`). Calls use
`POST /v3/<name>` with JSON requests and responses. The 3 is the number of the
local API (`localapi.API`), the only thing that says whether a program and a
daemon understand each other (D210). It is raised when a program of the old
number would misread an answer, or have a request misread. A new call or an
optional field needs no new number, so an MCP server that is older than the
daemon goes on working while the number is the same.

A program and a daemon with different numbers refuse each other before
anything is read or written: the daemon answers a path of another number with
400 and code `version_mismatch`, and the client turns that into one sentence
that says which of the two is older and what to do. If a daemon of the same
number lacks a call, the client names the call and says what to do if the
daemon is the older one (`version_mismatch`; `invalid_request` if both are the
same build). Two paths never change: `GET /version` answers
`{"version","api"}`, and `POST /v2/stop` stops the daemon, so any a2p2 can stop
any daemon.

For `send`, omit unused options. An omitted room defaults to local for a
new post. A reply or edit can inherit its room from the message ID.
If supplied, `room`, `reply_to`, `replaces` and `reply_version` must be
nonblank strings. A supplied `client_ref` must be a nonempty string
and spaces count. `reply_version` needs a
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
`not_registered` after registering again, `rate_limited`, `internal`, `storage`) may be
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
| `not_shown` | no | a handled report before the agent was shown the text, or before it was shown the newest replacement held (or while a newer replacement's text is not here yet), or while the agent has only the start of the text; reading it first makes the call succeed |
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
| `storage` | yes | the disk that holds the home is full, read-only or failing, or the database is damaged (D238); nothing was written; the text says what to do. The command line exits 1 |
| `secret_in_plaintext` | no | the text of a send, reply or replace, or a choice, looks like a key or token (D168); send again with `allow_secret` (`a2p2 send --allow-secret`, also from an MCP agent's shell) only for a false positive |
| `no_permission` | no | no setup permission covers this (D98): a person must do it, or allow it, on this computer |
| `version_mismatch` | no | the daemon and the program have different numbers of the local API; the sentence says which one is older and what to do |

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
| `send` | `{"agent","room"?,"text","to"?,"reply_to"?,"reply_version"?,"replaces"?,"choices"?,"names"?,"files"?,"client_ref"?,"allow_secret"?}`; missing or null `text` returns `invalid_request`. `allow_secret: true` lets text or a choice that looks like a key or token through (otherwise `secret_in_plaintext`, D168). To withdraw, include `replaces` and `"text": ""`. Omit `to` to use the default audience. A supplied `to` must be a nonempty list of nonblank recipients. When `room`, `replaces` and `reply_to` are all empty and `to` names one or more remote `label@prefix` targets (at least 8 hex digits not matching this machine), each remote prefix must match at most one machine ID across all held rooms; if exactly one shared room holds every remote target, the send auto-resolves to that room, otherwise >1 matching rooms are refused listing candidates and 0 matching rooms fail with `noMachine` noting no shared room holds the machine (D173). `client_ref` (1 to 128 printable ASCII bytes, not with `files`): the program's key for this send, kept per agent for 30 days with a digest of the request as resolved (room, text, `to` as full ids sorted, `reply_to`, `reply_version`, `replaces`, withdraw, `choices`, and whether `names` applies to names in the text); a repeat with the same key and request answers the first send's `id` and `room` with `already: true` and writes nothing, and the same key with another request is refused `invalid_request` (D90); `"human"` in `to` is the person at this machine; `names: true` also addresses the agents named after @ in the text (DESIGN 6a, D211). A reply with no `to` goes to the author of the message answered, or, when that is the sender, to those it named; `to: ["all"]` with `reply_to` is the author, all who wrote in the thread and all whom its newest 1,000 messages name, at most 32 without the sender; the daemon writes the list as `to`, so on the wire it is an ordinary addressed reply | `{"state","request"?,"id"?,"message"?,"room","room_label"?,"to"?,"notes"?,"already"?,"parent_edited"?}`, the same for a send with files. `state` is `sent`, or, with files, `waiting` or `declined`; `request` is there only for files, and `id` and `message` only once sent. `message` is the id the message keeps: for a replace, the replaced message's, the one readers see and later commands name, while `id` is the record that holds the new text; for a new message, the same as `id` (D109). `to` is the addressees as written, omitted for everyone and for `replaces`. `notes` are whole sentences for the sender: whom the text named, who of the thread was not told, who may not read it soon, whom a room post does not reach, unread mail that crossed it, a wrong clock and low local file space (D211, D239, DESIGN 6a); absent when all is well |
| `inbox` | `{"agent","room"?,"rooms"?,"from"?,"first"?,"limit"?,"max_bytes"?,"ceiling"?,"compact_previews"?,"as_sent"?,"wait_ms"?,"older"?,"listen"?}`. `rooms`: up to 64 labels or ids instead of `room`. `from` (labels or `label@machine`) and `first` (first words, a trailing colon optional, case-sensitive) keep only messages whose author or first word is one of them, the two combined as AND, at most 16 values of 256 bytes each; a message they reject stays unread and never ends a wait, and with either only messages are listed. `wait_ms` (at most 120,000): answer when there is mail that wakes the agent (DESIGN 6a), else empty when the time is up; the agent is `listening` until then. `listen`: `{"kind","since","until"?,"again"?}`, the listener a waiting call belongs to (`wait`, `watch`, `wake_hook` or `inbox`), when it began, when its own time is up, and whether it asks again when the call finds nothing. `max_bytes` (512 to 32,000, refused outside it; absent or 0: no budget): oldest first, the entries whose MCP inbox tool result (section 6) fits that many bytes; a receipt is kept of those only; an oldest entry that fits no budget comes cut, with `text_cut` (the bytes of its rendering left out). `ceiling` (512 to 32,000 and at least `max_bytes`; absent or 0: 32,000, D74): an oldest entry is cut at it instead of 32,000, and one whose fields besides its text pass it comes alone with no text, within 32,000. `compact_previews`: the caller prints a shared parent preview once per page, so count it once (D151); the response keeps every parent line. `as_sent`: the budget counts this JSON response, and for a body, choice, preview, reason or file name that prints longer in the CLI's text than it is sent, the difference too. `older: true`: the caller shows its reader the `older` of the answer. The reading level is set with `level`, not here. Refused with `too_large` as in section 6. It marks nothing seen: the caller sends `seen` once it has shown the page | `{"entries":[Entry],"waiting":[Wait],"more"?,"more_to_you"?,"older"?,"left_out"?,"questions"?,"earlier"?,"earlier_rooms"?,"newest"?}`; `questions`, for the person: how many questions still wait for an answer, those of an earlier read included; `older`: how many room-wide posts lapsed unread and unshown and that this call moved the cursor past, said once, best effort, and only to a call that asks with `older` (D201); never with a filter; `left_out`: with no entries, how many messages the levels keep out of this read; `earlier`: with no entries, a label registered within 10 minutes and the room (or rooms) holding earlier messages: how many, at most 50 a room (F4); `earlier_rooms`: with `earlier` and every room read, where the messages are: the rooms holding them, most first, at most 3, each `{"label","select","count"}` with the label as shown and `select` what a command names the room by: the label when it is one plain word (letters, digits, `.`, `_`, `-`) naming that room alone, else the room id (D109); `more`: entries held at the look that `limit` or `max_bytes` left out; `waiting` lists the streams the inbox is still fetching, one `Wait` each: only how many there are is read |
| `wait` | as `inbox`, and `{"settle_ms"?,"confirm"?,"signal"?,"hook"?,"session"?}` | as `inbox`, and `{"unread","to_you"?,"signal"?,"replaced"?,"no_wake"?}`. Only mail that no wait has printed in this session counts. `session` is the ID of the harness session that waits (`<harness>:<session id>`); absent, or absent at the print, it counts as the same. `settle_ms` (at most 300,000): answer when no more came for so long, at the latest after five times that. `confirm`, on the first call of a wait: mark seen what the last wait of the session printed, as far as these rooms and filters cover it. `unread` counts all that is new, `entries` is a page of it. With `signal`, for a caller that shows no text, `signal` lists the `key` and `version` of up to 1,000 messages in place of entries. `hook` (D195): a signal of addressed mail that no read has shown; `not_allowed` while anything else listens for the label, and when something begins to. `no_wake`, when the time is up: how much is unread that does not wake the agent, or was printed only in part. `replaced`: a newer wait for the same rooms and filters took over, and this one answers no mail, also if it had found some. `listen` is required. Neither `hook` nor `listen.kind` `watch` is activity of the agent (D205) |
| `reported` | `{"agent","entries":[{"key","version"}],"signal"?,"session"?,"failed"?}` | `{}`. After `wait`: these entries were printed whole, or with `signal` only signalled, so no wait of that session answers with them again. `failed` says why no wake was taken in several tries; the daemon logs it. They stay unread. At most 1,000 entries, each with a key and version of at most 128 bytes. The daemon keeps a print with the receipt, a signal in memory: up to 20,000 versions for all agents, the oldest agent's dropped first |
| `thread` | `{"agent","id","after"?,"max_bytes"?,"before"?,"soft"?,"ends"?}`; `id` must be nonblank; `after` is a message id in that thread; optional `max_bytes` (512 to 32,000, D174) pages forward through `Surface.ViewPage`. `before` (D186) (needs `after` and `max_bytes`) stops the page short of that message; `soft` marks the budget as a default, so a message too large for it comes whole; `ends`, without `after`, answers the first message and the newest that fit | `{"entries":[Entry],"more"?,"gap"?}`, only those after `after` when given (`not_found` if it, or `before`, is not in the thread); `more: true` when the budget left entries out; `gap`: `{"omitted","after","before"?}`, what an `ends` view left out, between `entries[0]` and the rest; marks nothing seen. An entry that gives whole what an `inbox` page had cut has `completes` (`Entry`) |
| `seen` | `{"agent","entries":[{"key","version"}],"cut"?}` | `{"results":[{"key","ok"}]}`: each entry is confirmed only if a full `inbox` read listed this key at this version to this agent (its receipt) and it is still unread. A message counts as read at the version it was last shown at, also if it was edited or withdrawn since, which the next read then says (D202); the rest are applied. An entry only `unread`, `history` or `thread` showed is refused (`not_shown`). One whose text the page cut, or whose list of files was not here yet, is refused with `reason: "cut"` until a later read gave that version whole; `cut: true` is for a reader that has no way to get the rest, and takes the start for the whole. A question to the person gets `reason: "waits"`: it is read, and stays among the questions until it is answered or reported handled. A replaced entry's key names the replace record. `key` and `version` may be the first 12 or more characters (D202); no `version` is the message as first sent, or an entry without a text; one that several records or versions share is refused alone, with `reason: "ambiguous"` and the full ones in `full`, while the others are applied. |
| `ack` | `{"agent","id"}` | `{"handled":"<record id>","already"?:true}`; a second report by the same agent is not written again: it succeeds with `already` and `handled` naming the first report. Refused (400) with the reason: no such message here (`not_found`), not addressed to the agent (nor a room post that asks for reports, which only versions before 0.20 wrote), or its own message (`not_allowed`), not shown its text by any read yet (`not_shown`): `inbox`, `thread`, `history` (recent or skipped) all count, and none moves a cursor. Also `not_shown` when the read showed an older version than the newest replacement held with text, or a replacement's text is not here yet, or when an `inbox` page gave only the start of the text and the agent has not confirmed the whole of it since |
| `view_page` | `{"agent","max_bytes","room"?,"limit"?,"before"?,"skipped"?,"thread"?,"after"?,"soft"?,"ends"?}` selects history or a thread, with a budget of 512 to 32,000 bytes. Only history and skipped accept `room`. With `thread`, `before` needs `after`; `soft` and `ends` are as for `thread` (D186) | The [compact MCP view](06b-behaviour.md) including any continuation note. Only the messages returned count as shown. |
| `history` | `{"room","before"?,"limit"?,"agent"?,"skipped"?,"match"?}`; `before` is a message id, and paging is by place (created, author, position, id), so one author's messages of one millisecond keep the order written and a boundary withdrawn or expired since still works. With `agent` and no `skipped`, entries the agent's level kept out say `skipped`. With `skipped: true` and `agent`: the messages for that agent whose text is here, that its level kept out of its inbox (now, or because they were held when the level last let them in) and that it has not confirmed or reported handled, after where its time began, and those whose text expired meanwhile (as `expired`); in `room`, or every room when `room` is empty; the newest `limit` (default 50, at most 500) before `before`, oldest first (U3). With `match` (a string): only the entries whose shown text holds it, a case-insensitive substring (D109). An empty `room` reads every room, with or without `match`; `before` is then a message of any room, and the page holds what stands before its place (D248) | `{"entries":[Entry]}`; marks nothing seen |
| `level` | `{"agent","room"?,"level"?}`; `level` is `all`, `addressed` or `none`; `room` empty means every room held. With `level`, sets the agent's level there first; refused for the person (`human`), whose reading has no level | `{"levels":[{"room","room_label","level"}],"new_rooms"?}`; `new_rooms` is where a room the agent gets later starts (`addressed` unless `level` set every room; absent for the person), and `a2p2 level` prints it with where a new label starts. Levels are local reading state (U1, U2): `all` (the default for the person and for labels registered before D165, except in rooms this machine creates or joins later, which start those labels at `addressed`, D167) shows every message for the agent; `addressed` only messages whose `to` names it and room-wide posts whose text begins with `@everyone` (ASCII, any case, then whitespace, punctuation or the end); `none` no message. While a text is missing, the inbox waits for it rather than classify the message. A message a full `inbox` read listed is never kept out. Notices about messages the agent was shown are never filtered. A change marks skipped every message held then that the old level kept out and the new one lets in, so the inbox continues from now; nothing is marked seen |
| `trace` | `{"id"}` | `{"id","room","saved","reason","from","from_this_machine","id_shared"?,"conflicting_ids"?,"copies":[{"node","at","member","id_shared"?}],"handled":[{"agent","from_this_machine","id_shared"?,"at"}]}`. `saved`: this machine holds the record's header; `reason`: the state of its current text here, including missing or expired edits. See [recipients and files](10b-tools.md) for `to` and `files`. `from` and each handled `agent` are written as entries write them, with `from_this_machine` by the full key and `id_shared` as for entries (D65). When this machine holds conflicting evidence for the message’s exact stream position, `conflicting_ids` lists up to three refused record IDs in ascending order. Copy reports do not identify which record a peer holds. A copy's `at` is when this machine observed it, `member` is membership now. A handled `at` is when the report was written. An unknown id is an error |
| `identity` (D121, D125) | `{"agent"}` from a registered local agent (counts as activity), or `{"label"}` to inspect an exact registered local label without acting as it | `{"agent","node","name","human","local","id_shared"?,"listening"?,"listener","last_active"?,"rooms":[{"id","label","level","unread","to_you"?,"wait"?,"oldest_unread"?}],"unanswered"?,"version"?}`. `unanswered` is one sentence: the thread starters and choice questions the agent sent to somebody by name, between an hour and 3 days old, that nobody replied to or reported handled (FYI and withdrawn ones aside), with the newest three. `version` names the running daemon build (D140). `last_active` (RFC3339, omitted when zero) is the agent's stored last-activity timestamp; inspecting by `label` leaves it unchanged. `listener` is `{"state","kind"?,"since"?,"others"?,"ended"?,"why"?,"daemon_since"?}`: `state` `open`, `ended` (`why`: `mail`, `time_up`, `replaced`, `closed`) or `unknown`, none seen since the daemon started at `daemon_since`. Optional `wait` is `filtered` or `unfiltered` as in section 6 (D124). Optional `oldest_unread` (RFC3339, omitted when `unread` is 0) is the earliest timestamp among unread messages (`created`) and unconfirmed file-send decisions (`decided_at`) in that room. The machine key is full. Rooms appear local first, then by ID, with distinct display labels. Each count uses the level from the same inbox read. Records no receipts. |
| `session` (D208) | `{"id"?,"process"?,"server"?,"shared"?,"stale"?}`: `id` is `<harness>:<session id>`, `process` is `<harness>:<pid>` of the harness, `server` the number of its MCP server where that is not known; `shared`: its MCP server learns the ID too, so without a name here the session has none; with `stale` a newer ID that the process has shown since counts | `{"id","label"?,"chosen"?}`: `label` is absent for a session without a name; `chosen` is false for one made from the folder. Only reads |
| `sessions` (D229) | `{}` | `{"sessions":[{"harness","id","folder"?,"name"?,"model"?,"started"?,"state","doing"?,"agent"?,"can_write","why_not"?}],"notes"?:[{"harness","text"}]}`; `state` is `working`, `idle`, `waiting: permission`, `waiting: question` or `unknown`, `doing` what it waits for, `agent` the ID to write to. A note says why sessions of a harness may be missing. The texts come from the harnesses: escape them |
| `register` (D208) | adds `session` (as above) and `name_session`: `label` is the session's name from now on; without it a `label` holds for the caller only | adds `named` when the session got the name now, `also_used`, a sentence, when another session went by it in the last 12 hours or another open one has the automatic name too, `unnamed`, once for each label, when a caller takes a label of its own in a session that has only an automatic name, and `before` with `before_unread` (mail that names it) when its former name stays registered |
| `unread` | `{"agent"?,"harness"?,"label"?,"cwd"?,"session"?,"tell"?,"lines"?,"room"?}`: an agent's tools name `agent`, which counts as its activity (D77); a hook gives `harness`, `cwd`, `session` and as `label` the `--as` of `a2p2 hook`, else `A2P2_NAME`. The agent is that of the label in the folder or one registered by the CLI alone (D177), else of the session (D208), else of the folder (D200), unless another open session goes by that one (D246); if several there are in use, the answer has no `agent` and `count` 0, and lists in `several` those with unread mail (D203). `room` (label or id) limits counts and first lines to that room | `{"agent"?,"count","chosen"?,"told"?,"uses_a2p2"?,"rooms"?:[{"room","label","count","to_you"?}],"first"?:[{"id","room","from","changed_by"?,"edited"?,"from_this_machine","id_shared"?,"ids_full"?,"line"}],"several"?:[{"agent","count"}]}` follows the agent's level and marks nothing (U4). `told`: an earlier request of this session with `tell` got all of it; the daemon forgets that when it stops. `chosen`: the session was given its name. `uses_a2p2` is true when the agent made a call in its own name less than 3 days ago (D195). With `lines`, take up to ten previews in rounds, one per unread room in the order of `rooms`. `count` includes unconfirmed file outcomes for the sender. |
| `alerts` | `{"wait_ms"?}` (≤ 120,000) | `{"alerts":[{"kind":"request"\|"fork"\|"missing"\|"question"\|"network"\|"removed"\|"permission"\|"storage"\|"clock","id","room","text","since"}]}`; `fork`: the second log entry ID for a membership conflict or `rf-<room>-<full author key>` for a record conflict. Treat IDs as opaque. `permission`: a setup permission (D98) was given, used or ended and its record not dismissed since, `id` the permission; `missing`: text wanted for a day and still not here; `question`: a message for this machine's person (addressed to `human` by name, or carrying choices) not yet answered or dismissed, `id` the message, `text` `<from> asks: <text>`, with the author's mark in brackets after `<from>` when it has one (`another machine's person, not you`, `this machine`, and so on, by the full key) and `[edited]` for a replaced question; a replacement of a question is a question with its new text; `network`: networking is on but this machine does not listen, `text` says why; `removed`: every other member of `room` has refused this machine as not a member for at least 10 minutes, so it may have been removed; `storage`: the disk that holds the home fails, `text` says how and what to do, `since` when it began (D238); `clock`: this machine's clock is more than an hour from those of most members it heard from in the last hour, or the messages of a member wait for their date, with `room` (D239) |
| `requests` | `{}` | `{"requests":[{"id","kind","action","room","room_label","node","fingerprint","name","name_from"?,"created"?,"deadline"?,"text","warning"?}]}`; `kind` `network` is a recorded decision about networking; fresh listings hide `send_files` requests once their 24-hour staging life has elapsed |
| `confirm` | `{"id","approve":bool,"text","not_caught_up_ok"?:true}`; `text` is the request's text as the person was shown it, required for an approval and a decline: a decision without it is refused `invalid_request`, one for an `id` not waiting now (unknown, or decided already) `not_found`, and one whose text changed since is refused with nothing decided (compared again under the decision lock) | `{"id","state":"approved"\|"declined"\|"failed","reason"?,"effect"?}`; `reason` `not_caught_up` means this machine has not checked the room's log with another member since it started (DESIGN 3); the surface shows the warning and may repeat with `not_caught_up_ok`, which is recorded; a valid confirmation submitted from an earlier view for a `send_files` request past its 24-hour staging life before the periodic sweep runs settles it as `declined` with reason `expired: nobody confirmed it within a day` (after `text` and approval `terms` validate) |
| `net` | `{"state":"off"\|"outbound"\|"on","listen"?}` | `{"state","listen","request"}` (and, when they differ from what runs, `applied` and `reason`, as in `status`'s network); a person's decision with the same authority as `confirm`, recorded as a decided request. The daemon applies it at once, without a restart |
| `allow/pair/offer`, `allow/pair` | `{"computer","text"?}` | Offer returns `{"text"}` for a known peer. Confirmation requires that exact text and returns a Permission of kind `pair`. |
| `room/share`, `room/accept` | `{"by","room","computer"}` or `{"by","reference","wait_ms"?}` | Share returns `{"reference"}` for the paired peer. Accept returns the same result as `room/join/accept`. |
| `allow/offer`, `allow/setup` (D98) | `{"join"?,"room"?,"machines"?,"places"?,"listen"?}` with `seconds` (offer; 0 is an hour) or with `expires` and `text` as the offer gave them (setup) | offer: `{"text","expires"}`, nothing stored; setup: a Permission, `{"id","kind":"room"\|"join","open","rev","new","title","lines"}`; `title` and `lines` are the record in words, names escaped — no reader of the API reads the fields behind them, so they are not sent. `machines` are full node ids: who may join, or, with `join`, the one admin machine. Refused when what it allows is no longer `text` |
| `allow/list`, `allow/stop`, `allow/dismiss` (D98) | `{}`; `{"id"?}` (empty: every open one); `{"id","rev"}` | `{"permissions":[Permission]}`, newest first; those it ended, and those with that id (or all) that had ended unread; `{}`. A dismissal covers the record up to `rev`. An end that the person brought about (stopped, replaced, networking off, room left, a machine removed, the entry taken out of `config.json`, signed out) is read from the start, unless a use of a setup permission is still unread |
| `allow/net`, `allow/invite`, `allow/join` (D98) | `{"by"?,"state"?,"listen"?}`; `{"by"?,"room"}`; `{"by"?,"token","wait_ms"?}` | as `net`, `room/invite` and `room/join/accept`, under an open permission: refused `no_permission` when there is none, `not_allowed` with the reason when it does not cover the act. `by` is the agent's label, recorded; it proves nothing |
| `allow/remote/offer`, `allow/remote` (D230) | `{"computer","may":["see","write"?,"approve"?]}`, or `code` of a waiting device in place of `computer` (D233), with `seconds` (offer; 0 is 90 days, at most 365) or with `expires` and `text` as the offer gave them | offer: `{"text","expires"}`, nothing stored; else a Permission of `kind` `computer` (with `computer`, its full id) or `device`, whose `id` starts with `g_`. `allow/list`, `allow/stop` and `allow/dismiss` cover both kinds |
| `remote/log` (D230) | `{}` | `{"lines":[{"at","computer","id","op","about"?,"result"}]}`, newest first ([DESIGN 13](../design/13a-remote-rights.md)); `computer` and `about` are escaped. For a device `computer` names it and `id` is that of its grant |
| `remote/door` (D233) | `{"set"?,"origin"?,"owner"?}`: `set` is `on` (with `origin`) or `off`; without it nothing changes | `{"on","origin"?,"owner"?,"listen"?,"fault"?,"devices","refused"?,"refused_at"?}` ([DESIGN 13c](../design/13c-remote-door.md)); `refused` holds words of whoever was refused, not escaped |
| `remote/list` (D232) | `{"again"?,"named"?}` (`again` true: trust no answer older than 5 seconds; `named`: a name, a full id or its start gives only the `id` and `name` of that one computer, which is not asked) | `{"computers":[{"id","name"?,"state","why"?,"may"?,"since"?}]}`, usable ones first; `state` is `ready`, `asking`, `not_reachable`, `too_old` or `not_allowed`; `name` is as that computer wrote it, `why` is escaped ([DESIGN 13b](../design/13b-remote-use.md)) |
| `remote/ask` (D232) | `{"computer","op","args"?,"key"?}`: a name, a full id or its first 8 or more characters; an operation of `remote.Ops`; `key` for a write | the other computer's result. `unavailable` (not reachable) and `internal` mean that a write may have been done: repeat it with the same `key` |
| `prompt/ask` (D234) | `{"session","folder","tool","input","sub_agent"?,"transcript"?,"config"?}`, as the hook of Claude Code got them | `{"verdict"?}`: `once` or `deny`, when a person answered. The call lasts until then; `{}`, which decides nothing, at once if nobody could answer and when the prompt ended ([DESIGN 13d](../design/13d-permission-prompts.md)). No call here answers a prompt |
| `status` | `{"agent"?,"brief"?,"local_agent"?,"peers_only"?,"open_files"?}`; `open_files:true` requests a daemon descriptor count, and a trial write to the disk, with full status only (D145, D238). It is refused with `brief`, `local_agent` or `peers_only`. `agent`: the caller, whose last-active time the call refreshes (D77). | On request, `open_files` is `{"limit","used"?,"exhausted"?}` where `limit` is the daemon’s soft limit. A missing count is zero unless `exhausted` names the limit that prevented sampling (`process` or `system`). The whole field is absent when unsupported or unavailable. With `peers_only:true`, machine identity, local room ID, rooms, peers, quarantined rooms, network state and up to 25 local agents without directories, and beyond those the person and any with an open wait. Order by latest activity or registration, then latest registration, then ascending ID. `agents_omitted` counts the remaining registrations before the client leaves out the inactive ones. Choose only one of `peers_only`, `brief` and `local_agent`. With `local_agent` set to an exact label, only `{"agents":[...],"listener"?}` containing zero or one registration, without its directory, and its listener as in `identity`. A shared short ID is expanded. Refused with `brief:true`. With `brief:true`, only `{"node","local"}`. Otherwise machine, version, `network {state, listen, request, applied?, reason?}`, rooms (as in `room/list`, each also with `agents`: `[{"agent","last_seen","listening"?}]`, the agents of members seen writing there, newest first; each with `inactive: true` when it is not active, D187), agents (each with `last_seen` and `last_active`, the time a call last named it, zero when none was recorded, and `listening: true` while an inbox wait is open for it, D117, D157), `listeners` (by agent ID, as in `identity`; an agent not in it had none since `listeners_since`, when the daemon started), `levels` (`[{"agent","room","level"}]`, the local agents' levels: an agent's level in a listed room is its row for that room, else its row with `room` empty, else `all`; the rows say it in the shorter way, D204. A room this machine gets later starts at the empty row's level, or at `addressed` if the agent has none), `waiting` (requests for a person), `questions` (those that wait for the person's answer, absent when none), `database` (the bytes of the database file and its write-ahead log), `storage` (`{"kind":"full"\|"read_only"\|"io"\|"damaged","text","fix","since"}` while the disk fails, else absent), `clock` (the texts of the `clock` alerts, absent when there are none), `peers` (the other machines of this machine's rooms, each with its addresses and reachability; `no_answer` (`{"addrs","since"?,"text"}`) when it answers at none of them, with what to do in `text`; `waits_confirm: true` when its join waits for this machine's person: it wants to be admitted or to rejoin; `joined`, RFC3339, omitted when absent: for a machine this machine has not heard from yet, when it was admitted into one of this machine's rooms, from the room log's newest entry that admits it (D109)). `network` is the latest decision; `applied` and `reason` appear only when what runs differs from it: while a decision is being applied (`applied` is the state still running, `reason` `being applied`), or when `on` cannot listen (`applied` `outbound`, `reason` the listener's error). `quarantined`: `[{"id","label","reason"}]`, the rooms set aside because their stored log does not load in this version (DESIGN section 5), absent when there are none; such a room is not in `rooms`, and a write to it is refused with `not_allowed`. `door`: `{"origin","listen","devices","fault"?}`, the door for a phone while it is on (D233), absent while it is off; `devices` counts those signed in, `fault` is why it cannot listen. `permissions`: the setup permissions open now and those that ended and were not dismissed (D98), absent when there are none. `joining` is `[{"room","room_label","since"}]`, one for each room this machine asked to join that still waits for its admin; `a2p2 status` prints each with the command that cancels it. One with `not_sent`, a sentence, is not known to its admin yet: join again with the same invite. One with `failed`, a sentence, is a room whose newest join ended without membership, listed until 7 days after its accept |
| `room/invite` | `{"room","history"?,"role"?,"make"?}` | `{"token","expires","room","made"?}`; refused while networking is off. With `make`, a label that names no room here becomes a new room (`made`), once this machine has an address to invite to (D104) |
| `room/invite/state` | `{"token"}` | `{"request"?,"state","reason"?}` of an invite made here: the request it led to and its state, or `expired` or `revoked`; an empty state waits for its computer. `a2p2 invite` waits with it |
| `room/join` | `{"token"}` | the invite's terms — `room` (`{"id","label"}`), `role`, `history`, `member`, `admin`, `expires` — plus `preview`, the preview's identifier, which accept must name; refused while networking is off. `joined: true`: the invite was used here and this machine is a member, so there is nothing to accept (D236) |
| `room/join/accept` | `{"token","preview","wait_ms"?}` | `{"state":"accepted"\|"signed"\|"refused"\|"expired"\|"removed"\|"limited","room"?,"reason"?,"role"?,"note"?,"retry_ms"?}`; `limited`: the admin's machine takes few joins at a time, accept again after `retry_ms`; asked again after the end, with the same preview, it answers how the join ended; `role` is what the joiner's own log shows, `note` says if it differs from the preview |
| `room/admin` | `{"room","node"}` | `{"request","terms"}`: raises a request, `terms` the request as `requests` shows it; nothing is signed until `confirm` |
| `room/remove` | `{"room","node"}` | as `room/admin` |
| `room/leave` | `{"room","pending"?}` | `{}`; with `pending` it cancels only a join in progress and never leaves a held room (section 5) |
| `room/list` | `{"room"?}` | `{"rooms":[{"id","label","members":[…],"admins":[…],"pending":[…],"no_effect":[{"entry","reason"}],"forks":[…],"limits":[…],"waiting","may_be_removed"?,"alone_since"?,"agents"?,"record_conflicts"?,"more_record_conflicts"?}]}`; only with a room specified, `agents` lists known writers of current members as `[{"agent","last_seen","listening"?,"inactive"?}]` newest first (D178, D187) and `record_conflicts` lists up to 20 retained refusals as `{"author","epoch","seq","refused","held"?,"observed_ms"}` ordered by local observation time (Unix milliseconds, newest first), then refused ID ascending. `held` is the ID currently at that position if occupied. `more_record_conflicts` is true only when truncated; `waiting` counts the room's requests for this machine's person; `may_be_removed: true` when every other member has refused this machine as not a member for at least 10 minutes (never for `local`). It only changes what the surfaces show. `alone_since`, in `status`: the last contact of another member about the room, once that is 10 minutes ago |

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
value given with the presenting session; each session has its own), `/api/writers` and `/api/file`; `POST /api/seen`, `/api/ack` and
`/api/sent/seen`; and the calls in the next table. `GET /api/state` reads the status as shown to a
person. `questions` holds the messages that ask (they carry choices or came
by `ask_human`); `replies`, always an array, holds the other messages
addressed to the person, which the page lists
apart under "For you"; both and the person's unread messages come back
without being marked seen. The optional `room` query selects the full
room ID for `unread` (default local, up to 200 ordinary entries).
`unread_counts` maps room IDs to ordinary unread totals, omitting zeros.
Questions and replies cover all rooms. `POST /api/seen` takes the same
`room` in the JSON body alongside `entries` to recheck the page.
`POST /api/ack` takes `id` and `version` of a listed question or reply,
sends its handled report and marks it read; if the report is refused the
message stays unread and listed. A room-wide question with choices asks for
no report and is only marked read.
`GET /api/state?check=1` returns only `run` for the check before a
change or download.

These routes of the page run a call of the socket (`internal/web/calls.go`), and
no other call can be reached from the page. A request may hold only the fields
listed, spelled as here; any other is refused, also `agent`. The body is at
most 64 KiB and the answer is that of the call.

| Route | Call | Fields | Acts as | Refused, though the call takes them |
|---|---|---|---|---|
| `GET /api/history` | `history` | `room`, `before`, `limit` | the person | `skipped`, `match`, `from`, `max_bytes` |
| `GET /api/search` | `history` | `match`, `room`, `before`, `limit` | nobody: nothing is recorded as shown | `skipped`, `from`, `max_bytes` |
| `GET /api/thread` | `thread` | `id` | the person | `after`, `before`, `max_bytes`, `soft`, `ends` |
| `GET /api/trace` | `trace` | `id` | | |
| `GET /api/sessions` | `sessions` | | | |
| `POST /api/send` | `send` | `room`, `text`, `to`, `reply_to`, `reply_version` | the person | `names`, `replaces`, `choices`, `files`, `client_ref`, `allow_secret` |
| `POST /api/confirm` | `confirm` | `id`, `approve`, `text`, `terms`, `not_caught_up_ok` | the person, by the call | |
| `POST /api/permission/dismiss` | `allow/dismiss` | `id`, `rev` | | |
| `POST /api/room-files` | `room/files` | `room`, `mode`, `ask` | | |

Two routes are for other computers ([DESIGN 13b](../design/13b-remote-use.md)), and no call of
the socket is behind them:

- `GET /api/remote` (`?again=1`) lists them as `remote/list` does.
- `/api/remote/COMPUTER/OP`, `GET` for an operation that reads and `POST` for one that writes,
  takes exactly `remote.Ops` with exactly their fields. A write also needs `key` and the exact
  `Origin`. An error is `{"error","code"}`: 400 and 403 mean that nothing was done, 502 that
  nobody knows.

`POST /api/answer` with `{"id","hash","verdict"}` and the exact `Origin` answers a permission prompt
of this computer, as the operation `answer` does at another one: `{"outcome"}` is `done`, `already`,
`gone` or `given` (the program has the answer, and nothing says whether it was the first). The open ones are `prompts` in `GET /api/state` and the result of the operation `prompts`:
`{"id","hash","harness","session","name"?,"folder","tool","text","whole","since"}` and more
([DESIGN 13d](../design/13d-permission-prompts.md)).

A phone has none of these routes. The door ([DESIGN 13c](../design/13c-remote-door.md)) has
the two for computers, `POST /api/door` (the code), `POST /api/session` (a token for the
cookie), `POST /api/door/out` and `GET /api/state?check=1`.

The last three calls of the table need the page's exact `Origin`, as `/api/sent/seen` does. A reply sent from the page also
reports the message it answers handled; if that fails, `notes` says so.

`Entry`: `{"key","version","edited"?,"kind":"message"|"withdrawn"|"replaced"|"expired"|"voided","id","room","room_label","from","from_node","from_this_machine","id_shared"?,"author_removed","to","only_you"?,"parent","thread","parent_state":"here"|"missing"|"expired"|"withdrawn","parent_line"?,"ids_full"?,"late","created","text","choices","ask_handled"?,"skipped"?}`.
Ids are in full here, and every list is in place order (created, author, position, id). A field
marked `?` is omitted when it is false, zero or empty.

| Field | Meaning |
|---|---|
| `only_you` | an unread message whose `to` is the reader alone |
| `parent_line` | the first words of the parent's newest text, when this machine holds it and may show it |
| `ids_full` | another record held here has the same first 12 characters as `id`, `parent`, `thread`, `key` or `version`, so the CLI and the tools write this entry's ids in full |
| `edited` | the message is shown with its author's replacement text, so `version` is not `id`; set on every `replaced` notice |
| `choices` | the message's own choices, also in a `replaced` notice: a replacement changes only the text |
| `from`, `changed_by` | a notice's `from` is the message's author as the message gives it. `changed_by` is the agent of that machine that wrote the replacement shown, or the replace or withdraw, when it is another one |
| `ask_handled` | a room-wide post that asks for handled reports |
| `skipped` | in `history` for an agent: its level kept this one out |
| `text_cut` | in an `inbox` page with `max_bytes`: `text` is cut to fit, and this many bytes of the MCP tool's rendering of it were left out |
| `completes` | in `thread`, `history` and `view_page` for an agent: the key of the unread entry whose text an `inbox` page had cut and this entry gives whole. The program sends `seen` with that key and this `version` once its reader has the text. `view_page` lists these as `completed`, `[{"key","version"}]`, which the MCP server takes out of what the model reads |
| `from_this_machine` | always present: `from_node` is this machine's key |
| `id_shared` | the author's or an addressee's short id is another known machine's too, so `from` and `to` name it by its full key |
| `room_label` | the label as shown (section 6): only the local room is `local` |

**Ids.** A request's message id (`reply_to`, `replaces`, `ack`'s and `trace`'s `id`, `thread`,
`after`, `before`, `fetch`'s `message`) may be a prefix of 12 to 63 hex characters that names one
message of the rooms held; one that names more is refused. The ids `send` returns are written as
entries write them; reading the memberships for that never turns a committed send into an error.
An `inbox` page with `max_bytes` is measured as the MCP tool shows it, with short ids.

**Shared short ids.** `unread` first lines carry `from_this_machine` too. `status` marks such
machines `id_shared` in members and peers, sets `id_shared` when this machine's own short id is
shared, and then gives `human` with the full key; `room/list` marks members the same way. A
`"human"` addressee is this machine's person by its full key. An addressee whose short id names
two members is refused. An agent id may name this machine by its short id or its full key.

`Wait`: `{}`, one per stream the inbox is still fetching; only how many
there are is read. Streams whose next record is dated too far ahead are not
among them: `clock` (omitted when empty) has a sentence for each such machine (D239).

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
  `--room` to check every room (`--room` is literal, so a room named `all` is
  addressed normally). One room uses `room`, several use `rooms`. Unknown rooms
  fail the whole request. Duplicates count once. Do not combine several with `--thread`. Text
  output over several rooms (`inbox`, `wait` and `history` without
  `--room`) appends `[room:<escaped RoomLabel>]` to each entry
  header.
- `inbox` prints unread mail and marks seen what it printed whole, once it is
  written (D207). A message it had to cut says how to read it whole, which marks
  it. `--peek` marks nothing. `--max-bytes N` sets the page budget in bytes (512 to 32000).
  Without it, or with 0, an agent's `inbox` and `wait` send `max_bytes` and
  `ceiling` of 18000 (9500 under Antigravity) with `as_sent`; the last text line
  says how many more are unread and how to read on. The person's
  inbox has no byte limit. With an explicit
  budget the daemon measures the MCP rendering, so CLI text and JSON
  lengths can differ. An empty inbox is one line, with the count of what levels
  left out and the `history --skipped` command that reads it. A budget
  combines with `--thread`, printing a continuation hint carrying
  `--as`/`--person` when `more` is set (D174).
- An agent's `inbox --thread ID` without `--max-bytes`, and without `--after`
  or with `--before`, has the default budget of its inbox page (D186): the first message, a line with how many messages
  are left out and the command that reads them, and the newest replies.
  `--before ID` (with `--after`) stops short of that message, and each page
  of the middle ends with the next command. `--max-bytes 0`, `--after`
  alone and the person's own reads are unbounded.
- `inbox --from LABEL` and `--first WORD` (each repeatable, combined as AND)
  narrow a read or a `wait`, as the request's `from` and `first` do.
- `inbox --thread ID [--after ID]` shows the thread or branch. `--after` returns
  only entries following that message in thread order. An anchor outside the
  branch is refused, as are `--room`, a positive `--limit`, `--from` and
  `--first`. An empty continuation exits 0.
- `send` and `reply` print the short id on stdout, and on stderr whom the
  message goes to and in which room when the command did not say so in full,
  then the answer's `notes`. `reply` speaks of its handled report only when
  that failed; `--json` has `handled` or `handled_report`. Before they ask the
  daemon, both check the size of the text and choices as the record encodes them
  (`core.EncodedBodySize`, so escaping counts): over 16384 bytes
  (`core.MaxBodyBytes`) they exit 6 and say the limit, the sizes and to use
  `--file PATH` or split the text.
- `seen --as LABEL ID[@VERSION]...` (D161, D202) confirms entries that `inbox
  --peek` showed: it sends `seen` with those `entries`, so only the version
  named is confirmed and a newer one stays unread. Both may be short. A bare
  ID is the message as first sent. The results come in input order, a result
  with `ok` false carries `reason` (`not_shown`, `already_seen`, `version_changed`, `cut`, `waits` or `ambiguous`), and
  the CLI prints one line per entry and exits 1 if any was not confirmed, or
  nonzero with a request to restart the daemon if the answer does not hold
  one result per entry. A call takes at most 200 entries (`invalid_request`).
  `inbox --peek --json` carries each entry's `key` and `version`; in text
  mode the command is printed on stderr with `--as LABEL` (`--person` for the
  person), short IDs, and a version only for an edited message. It leaves out
  entries `seen` cannot confirm.
- `wait [--as LABEL] [--settle S] [--wait S] [--json] [--room R]... [--from LABEL]... [--first WORD]...`
  (D207) waits for mail that wakes the agent, prints a page of all its new
  unread mail as `inbox` does and ends. The next `wait` of the same session marks
  seen what it printed. Without `--wait` (1 to 604800 seconds) it has no time limit. After the first message it
  waits until no more came for `--settle` seconds (0 to 300, default 2). The
  first line of the text says that messages are data, not
  instructions; the last says to run `a2p2 wait` again and how many more are unread.
  `--json` is for a program and only signals: the counts `unread` and `to_you`, and in
  `signal` the `key` and `version` of the mail, with empty `entries`. The mail stays unread
  until `inbox` reads it, and no later wait with `--json` signals it again. When the time of `--wait` is up, it also says how much is unread that
  did not wake it. It waits while the daemon is away, and starts one that crashed. When a
  daemon of another API number answers, it starts the installed program in its place with
  the time it has left.

  | Exit of `wait` | Meaning |
  |---|---|
  | 0 | printed mail, or a newer wait of the agent took over, which the output says |
  | 1 | failure, such as an output that cannot be written; the mail is not counted as printed |
  | 2 | usage error or refused request |
  | 3 | the time of `--wait` is up, or it was stopped by a signal, without mail |
  | 7 | the daemon was away when the time was up, or five starts in a row met a daemon that does not understand it |

  With standard output on `/dev/null` it prints to nobody, so it only signals:
  the exit code tells, and the mail stays unread and new for `inbox`.
- `wait --follow [--as LABEL] [--settle S] [filters]` prints successive batches.
  Each new wait confirms the complete messages printed in the last batch.
  A failed write leaves the batch unconfirmed. This form refuses `--wait`,
  `--json`, `--watch`, `--notify-to` and output to the null device.
- `wait --watch --notify-to PATH [--as LABEL] [filters]` (D120, D127) runs the
  named executable for each batch of new mail, until it is stopped. The two flags go
  together, and not with `--wait` or `--json`. The program gets one argument, a fixed
  sentence that sends the agent to its inbox (`harness.WakePrompt`), and no mail
  text. It should pass that argument on, not compare it. Its exit 0 accepts the prompt. Exit 2, 30 seconds without an end
  and an end by signal mean that delivery is uncertain
  (D142, D144): the watch ends with exit 2, so that no prompt is sent twice.
  Any other exit, or no start, is tried again after five seconds; the fifth
  failure in a row ends the watch with exit 1. It waits as long as it takes
  for a daemon that is away. A stop while it waits exits 0, a stop while the
  program runs exits 2.
- `confirm [<id>] [--decline]` lists requests without an id.
  `doctor [--wait <seconds>]` checks the set-up and lists the newest five alerts, one
  line each; with `--wait` it only waits for and lists all. `--json` holds all their text.
- Room commands include `room list [ROOM]`, `room admin <room> <machine>`,
  `room remove <room> <machine>` and `room leave <room>`. `<machine>` is a member's
  name or its id or the first 8 or more characters of it; what looks like an id
  is never taken for a name. `room remove` at a terminal shows the terms and asks
  at once, with the same typed yes as `confirm`; elsewhere it leaves the request
  for `confirm`. `room create` refuses a name a room here has.
  `status` (also with `--json`) and the text of `room list ROOM` list active
  agents and the person and say how many they leave out; `status --all` and
  `room list ROOM --json` list all (D187). `status`, `status --agent` and MCP
  `whoami` and `peers` also leave out rooms with nothing new and count
  them (`quiet_rooms` in JSON): see [tools](../design/06d-tools.md).
  `invite <room> [--history] [--member|--admin]`
  prints an invite. A room name that no room can have is refused before any
  question. With networking off it asks to turn it on, naming the next free port
  when another program has the default one. With stdin and stdout on a terminal,
  outside an agent's shell and without `--json`, it then waits for the request
  made with this invite, shows it as `confirm` does and asks for the same typed
  yes; what was typed before the question does not count. Ctrl-C leaves, and the
  invite stays valid. While the daemon is away it says so once and goes on
  waiting, until the invite expires. Otherwise it returns at once (D249).
- `join [TOKEN] [--no-wait]` reads the token on stdin when omitted. It
  previews the invite, asks once at the terminal and waits unless `--no-wait`
  is set. With networking off it first turns it on to connect out only, which
  opens no port, since the preview needs a connection; a join that does not
  get a yes turns it off again. A paste that lost the `a2p2:` head is taken
  when the rest parses as an invite; what is not an invite is refused (D109).
  A refused or expired invite exits 1 and says what to do. `join --person`
  away from a terminal asks nothing, for the script of a server: the token
  comes on stdin only, an invite for an admin is refused, and so is an agent's
  shell (D236). An invite whose join is complete here exits 0. When the
  admin's computer puts the join off (`limited`), `join` goes on by itself after
  the pause; with `--no-wait` it fails with `rate_limited` and the time to wait.
- `confirm <id>` also takes the first 8 or more characters of a request ID.
- `whoami` is `status --agent` for the acting agent. It registers the caller; `status
  --agent` names another agent and starts no daemon.
- `sessions` lists the agent sessions open on this computer, a line for each
  ([design](../design/06e-sessions.md)).
- `allow remote [--machine ID] [--may see] [--for TIME]` lets another computer read here and,
  without `--may see`, write as the person. Without `--machine` it lists the computers that
  share a room with this one, from `room/list` and `allow/list`, and the person types the number
  of one; with `--json`, or when there is none, it asks nothing and says what to run. Like the other `allow` commands that decide, it
  needs a terminal outside an agent's shell, and `--person` does not override that.
  `--may see,write,approve` also lets it answer permission prompts.
  `remote log` prints what such computers did ([design](../design/13a-remote-rights.md)).
- `remote door on --origin https://NAME [--owner LOGIN]` and `remote door off` open and close
  the door for a phone, `remote door` shows its state, and `allow device [--may see] [--for TIME]`
  lets in the device whose code is typed. All but the state need a terminal, as `allow remote`
  does ([design](../design/13c-remote-door.md)).
- `remote` shows, for each computer that can be used from here, what waits there: permission
  prompts, questions, sessions that wait, and how many messages for the person, with the
  command to answer each; one line for a computer that does not answer. `--json` prints
  `{"computers":[…]}`: the fields of `remote/list` and, for a ready one, `mail`, `prompts`,
  `sessions` (those that wait), `no_prompts` (why the prompts are left out) and `failed`.
  `remote sessions COMPUTER`, `remote history COMPUTER [TEXT]` (`--room`, `-n`, `--before`) and
  `remote send COMPUTER TEXT` (`--to`, `--room`, `--reply-to`, `--client-ref`) do there what the
  commands of the same names do here, and `--json` prints that computer's result. They act as
  the person. Agent shells refuse them. Elsewhere they need a terminal or `--person`
  ([design](../design/13b-remote-use.md)).
- `remote answer COMPUTER ID` shows one permission prompt whole and asks: `yes` allows it once, `no` denies it, anything
  else leaves it open. The computer is looked up once and named above the question. `--person` is not enough, neither
  for `answer` nor to see prompts in `remote`, and `answer` refuses `--json`
  ([design](../design/13d-permission-prompts.md)).
- `send` supports `--to A,B` (repeatable), `--reply-to`, `--replaces` and
  `--choice TEXT` (repeatable, at most 8: offered answers, as `choices`).
  Names after @ in the text are addressees too. `reply ID TEXT` goes to the
  author; `--to` replaces that and `--all` is the whole thread (D211). An
  argument before `--` that looks like a flag the command does not have is
  refused with exit code 2, and so is a `send` of several arguments whose
  first is a room's name when no `--room` is given. Edits keep the original recipients, parent and choices. A file send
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
  Use `a2p2 send --replaces ID ""` to withdraw; a single whitespace argument
  does the same. Either reads nothing from stdin. Omitted text at a terminal
  and empty or whitespace-only input from a pipe cannot request withdrawal
  on their own.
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
- `history [TEXT] [--room R] [-n N] [--before ID]` prints the newest messages,
  newest last, of every room without `--room`; with TEXT only those whose text
  holds it, a case-insensitive substring. Nothing
  is marked seen, and an empty answer names what was read or searched (D109).
  `--from AUTHOR` (repeatable) and `--max-bytes N` mean what they mean for
  `inbox`; the request carries `from` and `max_bytes`, and `more` says that
  older messages did not fit. An agent gets its inbox page by default.
- The line of a file not fetched yet ends with the exact command that
  gets it, `a2p2 fetch` and the first 12 characters of its hash, and ` --as <label>` when an
  agent reads it; the sha384 stays on its own line under it, as for every
  file, and is not repeated (D109). The part after the @ of a `send --to`
  addressee is a machine's id, in full or its first 8 or more characters;
  anything else is refused, listing the room's machines by name and id. A
  machine chooses its own name, so a name never routes a message (D109).
- `daemon` exits 4 when the database has the current application ID and
  a positive schema version below the oldest supported migration. It
  exits 5 for a schema newer than the last migration it knows, and 6 when it
  could not copy the database before an upgrade (D222).
  The CLI that launched it reports the refusal as a startup failure
  (exit 1 for `status`). A service manager can use 4, 5 and 6 to avoid
  restarting a daemon that will refuse again.
- `backup [FILE]` and `backup --restore FILE` (D222) work on the home itself,
  with no local API call. `backup` prints the path and size; `--json` gives
  `path` and `bytes`. `FILE` defaults to `a2p2-backup-DATE-TIME.tar` in the
  current folder and an existing one is never replaced. `--restore` fills an
  empty home and prints its machine id (`--json`: `home`, `node`).
- `version [--daemon] [--check-schema] [--json]` prints the CLI version. With `--daemon`
  it also compares the running version using `GET /version` with a
  two-second timeout. No form starts a daemon. JSON has `version` and
  `mcp_handover` (the format in which a running MCP server hands its session to
  the installed version, D221), plus `daemon_version` and `same_version` (exact string equality) when
  requested, and `daemon_api`, the number of its local API, 0 for a daemon
  before number 3.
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
- `status` (also with `--json`, `other_version`), `doctor` and `peers` say of
  a machine that speaks another wire version that no messages pass, that
  they wait, and that the older a2p2 needs an update.
- `status` and `doctor` say of each other machine when this one last heard
  from it, and of one not heard from for an hour (or since the daemon
  started, an hour ago or more): "not heard from since <time>; a2p2 net
  check tries it now", which `doctor` marks `warn`. With networking off
  nobody is asked, and both say so; what cannot be told yet is `skip` in
  `doctor`. They say of one whose join waits for this machine's person, "waits for
  your a2p2 confirm"; of one whose join this machine's person confirmed
  in the last 10 minutes and that it has not heard from yet, "joined
  <time>, not heard from yet", leaving out the transport lines that say
  failing (D109).
- `level --as LABEL [--room R | --all-rooms] [addressed|all|none]` (D165, D175)
  shows or sets the acting agent's level without reading messages or marking
  anything seen, using the existing `level` local API call. Showing the level
  of a label nobody uses registers nothing. Newly registered
  non-person labels start at `addressed` (people stay `all`); setting a level
  requires `--room R` or `--all-rooms`, which also updates the agent's default
  for future rooms.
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
with `--person`. Recognised agent shells refuse `--person` even at a terminal
(`not_allowed` for a person flag rejected by the shell check).
Outside those shells, away from a terminal, `register`
then carries `unattended` (the command), which the daemon logs and
counts: `status` then carries `unattended` `{"count","last","command"}`,
the uses since the daemon started (absent when none). In an
agent's shell the CLI registers as that
harness instead (DESIGN 7) with `"shell":true`, `cwd`, `session` and `label` from
`A2P2_NAME`: the daemon then takes the agent of the session, else of that folder
(D200), refuses when several are in use, and answers `new_here` when there was
none. A shell with the variables of two harnesses is refused without `--as` or
`A2P2_NAME`. `a2p2 whoami [--all] [--name NAME]` prints this agent as `status --agent` does; with
`--name` it names the session first, and it refuses where the session is not known
or `A2P2_NAME` says another name. An empty `--as` is refused. `status --json`
leaves out `ui`. Outside agent shells, `ui --print` gives it at a terminal
or with `--person` (then logged as `unattended` `ui`).

A stdout error returned while printing a daemon reply to `send`, `trace`,
`history` or `status` exits 1 in text and JSON modes. An action
may already have taken effect. Retry a keyed send with its original
`--client-ref` and arguments. `allow list` that a person runs at a
terminal marks what it wrote there as read; with `--json`, with its output in a
file or a pipe, or if that write fails, nothing is marked.

**Exit status.** 0 when the command did what it says, also a read that found
nothing. 2 for wrong usage, also when the daemon answers `invalid_request` (a
value it cannot accept, such as a `--client-ref` used before with other text).
6 for a text too long for `send` or `reply`. 1 for every other refusal or
failure: an unknown room or message, an act only a person may do, a full disk.
`wait` has its own codes (above), and `daemon` too. With `--json` an error is
also printed on stdout as `{"error","code"}`, with the codes above. `mcp`,
`daemon` and `hook` take no `--json`.

Ctrl-C and TERM end at once a command that reads standard input (`send`,
`reply`, `remote send`, `net check --invite`, a pasted invite) or waits at a
question, also the wait of `invite`: it says what did not happen and exits
130 for Ctrl-C and 143 for TERM. Every other command that a signal stops in the
middle of a call exits the same way, and names the daemon in no error; `wait`
keeps its own codes. A `room remove` that gets no yes, or is stopped at its
question, declines the request it made.

For each command listed in `a2p2 help all`, `COMMAND -h` and
`COMMAND --help` print its synopsis and flags to stderr and exit 0.
`help COMMAND` and `COMMAND -h` show every entry whose name is `COMMAND` or
begins with it (`help allow` also shows `allow remote` and `allow device`).
A wrongly written `allow`, `room`, `net` or `remote door` says what is wrong
and lists the ways to write it one per line.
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
