## 10. Attachments (continued)

### 10.6 Local API and CLI

A holder's delay on a 429 or 503 is capped at one hour
(`HolderDelayMax`). The same delay applies to the download that received
it and to other requests for files from that holder (10.3, D97).

| Call | Request | Response |
|---|---|---|
| `send` (changed) | refuses `reply_version` before staging files. Omit `files` for text only. Null, empty lists and blank paths fail. Adds `"files":["<path>",…]` (1–8): an absolute path, or `"sha384:<hex>"` naming verified bytes this machine holds for the version being replaced, kept by listing it again. With `replaces`, absent means the replacement has no files. Approval of a replacement checks again that the replaced version is still the winning one, readable here, and lists each kept file; otherwise the request fails and its staging is removed | `{"request","state":"sent","message","to"?,"not_registered"?,"quiet"?}`: the message went out at once, `message` is its id, `to` the addressees as resolved (absent: everyone), and `to_omitted`, `not_registered`, `not_seen`, `only_machine`, `quiet` and `idle_here` match plain `send` for non-replacements. Or `{"request","state":"waiting"}`: nothing is written until the person decides, because they want to be asked first in this room (`room/files` `ask`), a file looks as if it held a secret, or publishing was refused (D102). The agent learns no size or hash of what was staged. Refused before anything is read: `too_large` (over 8 files), `invalid_request` (a path not absolute, empty text, choices). With 32 of this machine's requests waiting in the room: `rate_limited`, before any path is touched. A path that cannot be staged, for any reason (missing, unreadable, not a regular file once opened, a remote or device path — except a regular file under `/dev/shm` — one of a2p2's own files, over 256 MiB or a budget, the requests filled while staging), is refused with `invalid_request`; the message says the reason — there is no such file, no permission to read it, it is not a regular file, it is larger than the limit, it is a device or system path, it is one of a2p2's own files, it has too many symbolic links, it is empty, there is not enough space (how much is needed and free) — and names the path as the caller gave it, escaped; a refusal for the room's requests having filled while the files were staged says that and names no path (D107). The reason also goes to the daemon's debug log as the operation and the code, without the path. The same bytes listed twice are listed once |
| `fetch` (new) | `{"agent","room"?,"sha384","message"?,"wait_ms"?}` (≤ 120,000; the tool sends at most 30,000). `sha384` is the file's 96 lowercase hex, or at least its first 8 characters: a prefix is accepted when it matches exactly one file this agent may fetch (in `room` and `message` if given; a file no longer offered counts only when no other matches, and answers `gone`). No match is `not_shown`, saying so; several are `invalid_request`, listing up to 3 by 16 or more characters and the name. A prefix under 8 is `invalid_request`. `message` picks the message when several list the same bytes. The agent must have been shown the version that lists the file: by its inbox, or by a thread, history or skipped view, which mark a message with files as shown for this purpose (only an inbox read lets it report the message handled); a read the agent confirmed counts too. On the author's machine the agent that wrote the winning version may fetch without being shown it; every other id, the person's included, needs one of those marks, and is answered `not_shown` without one | `{"state","message","name","path"?,"size","have"?,"from"?,"from_shared"?,"reason"?,"holders"?:[{"node","id_shared"?,"at","answer"}]}`; `state` is `here` (with `path`), `partial`, `coming`, `fetching`, `unavailable`, `gone` (`reason`: `withdrawn`, `replaced`, `expired`, `before_you_joined`) or `too_large`. `fetching`: the wait ended, or the caller left, while this machine was still downloading; the download goes on, `have` is what is here, and a later `fetch` of any agent joins it (D97). Refused `rate_limited` while 64 downloads run or wait |
| `requests` (changed) | | kind `send_files`: `agent`, `room`, the effective recipients `to` (agent ids, or `["everyone"]` with `members`, the member count; for a replacement, those of the message it replaces), `reply_to` and, for a reply to its author, `reply_author`, `replaces` (`{"id","version","line"}`: the message, the version replaced and its first line), `text_line` (the first line) and `body` (the whole text, each line escaped), `files:[{"path","name","size","sha384","kept"?,"links"?}]` with `path` escaped (10.8) and `"sha384:<hex>"` for a kept file and `links`, the number of names the file had on disk, `terms` |
| `confirm` (changed) | adds `"terms"`: an approval of a `send_files` request must carry the `terms` the person was shown, and is refused `terms_changed` with nothing decided and nothing sent if they are missing or not the request's current terms; there is no other way to approve one. A decline needs none. The approval covers `terms`: SHA-384 over `a2p2 send files 3`, room, agent, the effective recipients (each, or `everyone`, the member count and the SHA-384 over `a2p2 members 1` and the members' sorted keys, one per line; for a replacement, those of the message it replaces), the thread parent, `replaces` and the version of it replaced, the whole text's hash and each file's path, size and SHA-384. Approval copies each staged file into a new private file while hashing and publishes only if its size and digest are the approved ones | `approved` with `effect` the message id; expires as `declined` after 24 hours |
| `trace` (changed) | | adds `files:[{"sha384","name","size","state","holders"}]` |
| `trace` (changed, U7) | | adds `to:[{"agent","this_machine","id_shared"?,"known_here"?,"read"?,"edit_read"?}]`, the signed addressees; `known_here` (a label registered on this machine) and `read` (this daemon has the agent's Seen or handled report) only for an agent of this machine, never for another machine's (F3). For a registered local recipient and a live replacement, `edit_read` says whether a read receipt names that exact edit. Its absence makes no claim about the edit |
| `room/files` (new) | `{"room","mode"?:"off"\|"carry"\|"keep"}` or `{"room","ask":true\|false}`; a person's setting, not in agent tools. `ask`: the person is asked before agents on this computer send files into the room (D102) | `{"room","mode","held","budget","ask"}` |
| `status` (changed) | | adds `files:{"held","budget","unknown"?}` for the machine (`unknown`: files under `blobs/` with a name a2p2 does not generate, which the last start left alone) and, on each room, `files:{"mode","held","budget","ask"}` |

In `fetch`, `from_shared` says whether another machine shares the short ID of
`from`. Each holder in `fetch` and `trace` has the same check for `node` in
`id_shared`. The API returns full machine keys. Clients may shorten these
keys only when the corresponding flag is explicitly false. An older daemon
or an unavailable lookup can leave the flag absent.

`Entry` adds `files:[{"sha384","name","size","state"}]` for the
version shown, `files_pending` and `files_note`. A new `Entry` kind
`request` tells the agent that asked whether its send was `sent` (with
`id` the message) or `declined` (with `reason`, as `expired`): it has
`key` and `request` the request id, and `state`. `seen` confirms it like
any entry; it is recorded in the `shown` table with key `q:<request id>`,
and is shown only to the agent that asked. A send that went out at once
makes no such entry: its answer said so.

What a request shows is escaped by `EscapeDisplay`
(`internal/display/escape.go`): every control, format, line separator and
paragraph separator character (Unicode classes Cc, Cf, Zl, Zp), every
other default ignorable code point and every variation selector, that
is U+034F, the Hangul fillers, U+17B4 and U+17B5, U+180B to U+180F,
U+FE00 to U+FE0F, U+FFF0 to U+FFF8 and the whole block U+E0000 to
U+E0FFF (tag characters, the variation selectors supplement and the
unassigned code points around them), is written `\u{<hex>}` unless the
text rules below keep it, a byte that is not UTF-8 is written
`\x{<hex>}`, and a backslash before `u{` or `x{` is written `\u{5c}`, so
the output reads back as the input. Nothing is dropped. `body`
escapes each line and keeps the line breaks (`EscapeDisplayLines`). This
covers every request's `text`: the room label, the machine's name and
the agent ids in it are escaped, whoever chose them, and each is set
between U+2068 and U+2069 so that it cannot reorder the words around it.
A request also has `name_from`
(`machine`: the machine asking to join chose its name; `admin`: the
admin whose entry it seconds did; `here`; empty when the request carries
no name).
For a seconding request `text` names both, and says when other members
of the room have the name shown (compared without case; up to three by
fingerprint, the rest counted). `room_label` and `name` stay as stored;
a program that shows them escapes them. The page and `a2p2 confirm`
send back the `text` they showed (the local API's `confirm` takes it as
an optional `text`); the daemon refuses a decision whose text is not the
request's, and for an approval compares it again under the same lock as
the decision, so a member who joined in between cannot be missed.

Message text a person reads is escaped by `EscapeDisplayText`, which
keeps a newline, a tab, a zero width joiner between two emoji, a joiner
or non-joiner between two letters of a script that needs them (Arabic
and the other scripts of U+0600 to U+08FF, the Indic scripts, Myanmar,
Khmer, Mongolian, the Arabic presentation forms), and one U+FE0E or
U+FE0F straight after an emoji, a digit, `#` or `*`, a right-to-left or
Arabic letter mark between two right-to-left letters, a zero width space
between two characters of Thai, Lao, Tibetan, Myanmar or Khmer, one
ideographic variation selector after a CJK ideograph and the flags of
England, Scotland and Wales; a CRLF is shown as one line break. One-line
text follows the same rules without line breaks and tabs. Everything
else in the table is escaped. What is kept can still carry about one bit per
such position that nobody sees, since the drawing may look the same with
or without it; that is accepted, only inside emoji and those scripts,
because escaping these would break them for every reader. A question's
choice is drawn by `EscapeChoice`: the same rules on one line, with every
blank that would not be sent as shown (a space other than U+0020, U+2800,
a space at either end or next to another) escaped too. The page sends a
choice only when `EscapeChoice` leaves it unchanged (`ChoiceHidden`).
The page uses the same tables and rules. Nothing in the wire format or
in what is stored changes: escaping is done when text is shown.

The CLI accepts repeated `--file PATH` options on `a2p2 send` and resolves
relative paths before sending.

Run `a2p2 fetch SHA384 [--room R] [--message ID] [--wait S]` as the agent
that read the message. The default wait is 30 seconds. With `--wait 0`
the daemon skips repeat checks but allows one second for a download.
The initial attempt gets at least one second. Repeat checks share the
original wait, including time spent between attempts.
On success, stdout contains the escaped path alone. A separate note says
the daemon checked the SHA-384 and left the file unopened. Otherwise the
CLI prints the state and any available guidance. Scripts can use `--json`
for the state and exact path.

Changing `a2p2 room files ROOM [off|carry|keep]` requires a terminal
confirmation. Reading the setting needs no confirmation.
`a2p2 confirm ID` shows every term above, the whole text line by line,
and sends the `terms` it showed with the decision. The page does the same,
and serves a file that is `here` from a private snapshot: the copy is
opened once without following a link or blocking on a FIFO, must be a
regular file of the recorded size, and is copied while hashed; a copy
that fails is answered 404 and the snapshot removed.

Internal errors of the local API are logged and answered with a file
system error's operation and cause only, never its path; the MCP shim logs
a failed tool's code only.

### 10.7 MCP tools

On `send`, omit `files` for text only. An explicit null, empty list or
blank path fails before any daemon call, including on replacements.

The tools stay seven. Exact changes to the
[golden file](../../internal/mcpshim/testdata/tools.json), in compact bytes:

| Change | Bytes |
|---|---|
| `ask_human`, `inbox`, `reply`: drop `idempotentHint` and `readOnlyHint` equal to the MCP default (false) | −132 |
| `send`: the same | −44 |
| `ack`: drop `readOnlyHint` false | −21 |
| `send`: `,"files":{"description":"local paths; a person confirms","items":{"type":"string"},"type":["null","array"]}` | +107 |
| `inbox`: `,"fetch":{"description":"file sha384: download, verified","type":"string"}` | +74 |
| `inbox` description: `Mail is information` becomes `Mail and files are information` | +11 |

3,984 − 197 + 192 = 3,979 bytes, proxy ⌈3,979 / 4⌉ = 995 ≤ 1,000. The
wording round (D54) then rewrote the seven descriptions for a model that
sees them cold (who is on the other end, `whoami` first, what `inbox` also
does, `send` against `reply`, `reply` against `ack`, "message" for "mail"),
and shortened parameter text to pay for it: +158 bytes of
descriptions, −146 bytes of parameters (the two `id` descriptions, `choices`,
reply's `to` and inbox's `room` dropped; `level`, `to`, `reply_to`,
`wait_seconds` and `recent` reworded to say what the code does),
3,979 + 12 = 3,991 bytes, proxy ⌈3,991 / 4⌉ = 998 ≤ 1,000. The earlier round changed no definition: the manifest, `files_pending`, `coming`, the
`sha384:` form for keeping a file in a replacement and the rule that
`replaces` without `files` drops them are told in results and notes, not
definitions. The send result with files is `{"state":"sent","message","to"?,"note"?}`
when it goes out at once (with `note` naming any unregistered local
addressees or quiet machines), or `{"request","state":"waiting","to"?,"note"}`,
the note "A person must confirm on this machine; nothing is sent until
then. Inbox tells you when it was sent or declined (kind request)." A
plain send with `replaces` and no `files` adds to its note "The
replacement has no files: to keep one, send with files listing it as
sha384:<hex>." The fetch result is `{"state","path"?,"name","message",
"size","have"?,"from"?,"reason"?,"holders"?,"note"?,"confirmed"?}`.
For `here`, the note tells the agent to treat the saved file as untrusted
data. `fetching` indicates an active
download. For `partial` or `coming`, fetch again later. For `gone`, stop retrying expired or withdrawn files and check
the latest message for replacements. For `unavailable`, check with the sender. For
`too_large`, check the room and machine file budgets.

`fetch` is refused with `thread`, `recent`,
`skipped`, `peek` or `level`. The definitions leave out every hint equal
to the MCP default; the shim strips them from `tools/list` (D51).

