## 6. Reading and surfaces (continued)

**Command help.** Each top-level command in `a2p2 help all` shares its
synopsis between `a2p2 help COMMAND` and `a2p2 COMMAND --help`. The latter
adds the flags and writes to stderr so help stays out of harness output.

MCP tools stay seven (PROTOCOL 6): `send` with `reply_to`, `replaces` and
`files` (text that looks like a secret is refused as `secret_in_plaintext`,
D168; the refusal names the one way past a false alarm, `a2p2 send
--allow-secret` in the shell); `inbox` with `thread`, `after`, `before`, `recent`,
`from`, `first`, `level`, `peek`, `skipped`, `wait_seconds` and `max_bytes`; `reply` and `ack` taking `id`; `peers` showing each room's
machines and the agents seen writing there; `ask_human` sending to `human`.
Each tool carries annotations: `whoami` and `peers` are read-only; `send`
is destructive, since `replaces` rewrites or withdraws a message; `ack` is
idempotent. The inbox tool waits at most 30 seconds, except under Claude Code,
which takes the daemon's 120 (less when `MCP_TOOL_TIMEOUT` is set under 130
seconds). The cap is in the tool's description; a wait over it is taken as
the cap and said nowhere — the answer says how long it waited — while a
negative wait is refused (D107). The local API allows
120 seconds per call. Codex ends a tool call after 60 seconds by default, and no other
harness's timeout is cited, so a longer wait there would risk a cut call. It says when a wait ended with nothing, and a cancelled wait
marks nothing seen. Results are compact JSON with `<`, `>` and `&` as
written. Copy and handled reports stay in `a2p2 trace` and the page.

A dry run of `install` for `claude`, `codex` or `agy` prints the `mcp add`
command, each hook entry it would write and one sentence on what the hooks do,
so a person with self-managed settings can add them.

**Harness checks.** `doctor` reads each MCP registration without running
the configured command. It checks the executable and first argument, and
reports explicit disable flags in the supported JSON and TOML entries.
A broken or disabled registration still counts as present when deciding
whether to keep an uninstall record. A relative settings folder in the
environment is made absolute first. Uninstall changes nothing, and keeps the
record, if the record names another file than the harness uses now. A harness whose command is not on `PATH`
is `not_checked`, not `ok`. Each installed harness has a line on whether mail
wakes its idle agent (`wakecheck.go`): `ok`, `no` with the reason and the next
step, or failed when the wake hook runs a missing or another program. For
Claude Code it reads the user's settings and the project's own
`.claude/settings.json` and `settings.local.json`; it cannot see a session's
permission mode. Lines with a `status` (`no`, `not_checked`) have `ok: false`
in JSON but do not make the command fail. For OpenCode,
Pi and Hermes it compares the plugin with the one this version writes.

**MCP scope.** The SDK gives omitted and empty strings the same Go
value. Check the supplied selectors before the handler confirms a page,
changes subscriptions or posts. An explicit empty or null recipient
list must never select the default audience. Keep empty message text
available for a deliberate withdrawal.

The local API and MCP check recipient and attachment lists together.
An explicit null or empty file list cannot fall through to a text-only
send. On edits, omitting the list still removes previous attachments.
In Go, a nil slice omits `to` or `files`. The typed client refuses a
non-nil empty slice before connecting to any daemon. The daemon
checks raw requests before posting or staging files. The example checker
runs the MCP selector checks after validating the schema.

**Refused arguments.** The SDK checks a call against the tool's schema
before the handler runs, and its message repeats values, which can be
message text. The shim replaces it with one line, built from the same
schema: each unknown argument, the one valid name it evidently means if
there is one, each wrong type with the type expected, each missing
argument, and, for an unknown or missing one, the valid names. No value is
repeated, and an unknown key that does not look like a name is not either.
A call the SDK cannot decode at all, such as one whose tool name is a
number, never reaches the shim, and the SDK's answer to its caller can
quote it.

**CLI scope.** Reject a blank selector while parsing flags. Otherwise
a missing shell variable can turn a thread view into an inbox read that
marks mail seen, change one room's subscription in every room, or turn a
reply or edit into a new post. Only an omitted flag takes its default.
When moving flags ahead of positional text, leave a final flag with
a missing argument at the end for the parser to diagnose.

**Local API sends.** Keep the supplied room, parent, edit ID, version and
retry key distinct from omitted fields. An empty edit ID could otherwise
publish a new message, and an empty retry key could create duplicates.
A key can contain spaces, so validate it without trimming (D90).
Reject reply options without a parent. File approval records the parent
ID without the requested version, so refuse versioned file replies
before staging files.

Decode `text` separately on the receiving side so
a missing field or JSON null cannot silently withdraw a message. The
Go client always sends the string, including an explicit empty value.

**Piped edits.** An upstream command can exit without writing any text.
The CLI requires a single explicit blank argument for withdrawal. With
an empty argument and redirected stdin, preserve the existing rule that
nonempty input supplies the text. Reject whitespace-only input. Check the
raw input limit before trimming trailing line feeds, since a newline at
the cutoff can hide a suffix. Validate text and choices before JSON
encoding can replace invalid UTF-8. Both `send` and `reply` check the
encoded body size before contacting the daemon and exit 6 with the
sizes when over the limit; the daemon still enforces the size of the
encoded body.

**Send flags.** Before reading stdin or contacting the daemon, the CLI
rejects incompatible flags for edits, attachments and recipients. A reply
defaults to the parent author. For an unscoped send (`room`, `reply_to` and
`replaces` empty) with remote `label@prefix` addressees, the daemon validates
recipient limits first, verifies each remote prefix names at most one machine
across all held rooms, and auto-resolves a unique matching shared room (D173).
Without a remote addressee it uses the local room, unless a bare name is known
only on another machine: that send is refused (D182, [6c](06c-views.md)).

**A lost flag or room name in a text (D211).** In `a2p2 send` and `a2p2 reply`
flags may follow the text, and words such as `-x` in it are text. An argument
before `--` that is a lone `-m` or `--word`, with or without `=value`, and no
flag of the command, is refused, since the text `--body ok` would reach its
readers; a text of several arguments that begins with the name of a shared
room is refused too when no `--room` is given. Both say what to write instead
(`TestSendAndReplyRefuseWhatLooksLikeAFlagInTheirText`,
`TestSendRefusesATextThatBeginsWithARoomName`).

**Local client, CLI polling, and interactive input bounds.** `localapi.NewClient`
uses a 5-second Unix dial timeout (`clientDialTimeout`) and a 30-second idle
connection timeout (`clientIdleTimeout`), with `Close` closing idle connections.
`a2p2 stop` and `netWait` bound each RPC attempt to the lesser of `stopCallTimeout`
(2 seconds) and the remaining wait deadline, check context cancellation between
polls, and wait for the daemon lock to release using nonblocking context-aware
probes instead of blocking without cancellation. Interactive prompts in `ask`
cap each line at `maxAskLineBytes` (64 KiB), draining oversized lines to the
next newline rather than buffering unbounded piped stdin.

**Console mark-room-read serialization and download deadlines.** In `read.js` and `app.js`,
`markRoomRead` and periodic `refresh` serialize so background polling cannot
overlap `/api/state` or `/api/seen` batches during a multi-round clear: `refresh`
skips while `readingRoom` is set, and `markRoomRead` awaits any in-flight
`refreshDone` before starting, sets `fresh = false` before confirming a batch so
lost receipts trigger a fresh count, bounds each request with
`READ_ROOM_REQUEST_TIMEOUT_MS` (15 seconds), and aborts in-flight requests
(including `checkRun`) on room switch without clearing session state on aborted
body reads. On `GET /api/file`, the handler waits for any started
`context.AfterFunc` cancellation callback before clearing the connection write
deadline.

**Old processes.** `doctor` lists MCP servers, waits and wake hooks that
started before the running binary was installed (`ps`; on Linux the process's
own executable tells another installation apart), with what to do about each.
On Linux those of another `A2P2_HOME` are left out; elsewhere the line says they
may be of one. Windows lists none.

**Daemon open files (D145).** `doctor` asks for the daemon’s soft
file descriptor limit and current usage in its existing status request.
Linux counts entries in `/proc/self/fd` and macOS uses `/dev/fd`.
The sample excludes the directory opened to take it. Only counts cross
the local API. Ordinary status calls skip this work. Without a finite
limit or a usable sample, the check is omitted. If opening the directory
fails because the process or system is at its limit, identify which
limit was reached and omit the count.

Warn at 80% usage or fewer than 32 free descriptors. These thresholds
leave room for bursts, including on a daemon with a small limit. The
warning leaves the exit status unchanged. The count can change while
the daemon is measuring it.

**Local agent lookup (D128).** With `local_agent`, `peers` names the caller
for activity as usual and asks for a single registered label. The daemon
looks it up by ID, checks whether to expand the machine ID and adds the
open wait flag. It leaves the target's registration and mailbox alone.
The shim selects the exact label. It skips the age and roster limits for this lookup.

**Agents that are long gone (D187).** A machine collects a label for every
session and worker it ever had, and a list of all of them offers an agent
dozens of names that will not answer. `peers`, `status` (text and `--json`),
the page and the text of `room list ROOM` list only active agents. An agent is active when a wait
is open for it, or it used a2p2 (an agent of this machine) or wrote in the
room (any other, whose messages are the only sign) within the last 3 days
(`node.IdleAfter`, the time after which a send notes that an agent is
idle). The person is always listed. Each list says how many it leaves out
and how to see them. A list with a limit keeps the listening agents first, so
one that only waits is not cut for others that called lately. Nothing is
deleted or refused: an inactive agent is
addressed by its id as before and is listed again as soon as it is back.
The rule is `node.AgentActive`; the daemon marks each writer in its reply.
`status` and the page carry levels for the listed agents only. Unread mail
does not keep an agent listed. `status --all` lists every agent, and the JSON
of `room list` every writer.

**Quiet rooms (`node/quiet_rooms.go`).** A list of rooms prints a line only
for a room that says something, and counts the others in one. A room says
nothing for an agent (`whoami`, `status --agent`) if it has no unread mail, no
wait names it and the agent reads it at its usual level. `status` and `peers`
also list every room shared with another machine and one that waits for the
person. The local room is always listed. `--all` lists every
room; the JSON of a short list has the count (`quiet_rooms`). A quiet room
works as before.

**Quiet inbox checks (D132).** An empty read, peek or history view
needs the local room ID only if it lists subscription levels. The shim skips
the status lookup otherwise. The daemon still reserves the peer notice
in its byte budget. The shim omits it only when no messages, rooms,
levels or notes are shown. An empty inbox says in one note how many messages
the reading level left out and how to read them, and in one about a new label where earlier
mail is, each once in a session.

**Session startup (D121).** The stdio launcher builds either the regular
server or the two-tool worker server. It reuses the machine and local
room IDs from the daemon readiness check. If either ID is missing,
the first operation that needs them requests both. The shim still
validates the lead before registering a worker. Both modes register before serving so peers and
hooks can find the mailbox. The first tool call reuses the registered ID
or retries registration if startup failed.

After registration, `whoami` makes one `identity` call. The daemon resolves duplicate room names before excluding
rooms set aside. It checks each remaining inbox once for both the reading
level and count, skipping the stream walk when the reader has caught up.
Different rooms can reflect different instants. The shim keeps the machine key and local room ID so the next inbox can
identify local messages without requesting machine status.
If the daemon reports `not_registered`, the shim registers again and
retries identity once. Other errors reach the caller.

On each `whoami`, compare the running MCP version with the daemon
version in that identity response (D140).
Only include `different_versions` when both are known and differ.

**Open waits (D124).** After counting mail, the daemon takes one snapshot
of the label’s open waits under the activity board lock. Each `a2p2 wait`
counts against its resolved room ID or all rooms. For each room, look
for an unfiltered wait in either scope before checking filtered waits.
A plain inbox wait affects only `listening`. Ending a wait removes its
own count, including on cancellation. The board keeps no filter values.

If any room has unread mail, the `whoami` note tells the agent to read
the inbox now and confirm after review. A previous wait may already
have reported that mail. When the same room has unread mail and only
filtered marked waits, both `status --agent` text and the `whoami` wake
hint for Claude Code, Codex, Antigravity and Hermes suggest checking `--from`
and `--first`. They suggest checking `--room` when a room with unread
mail has no marked wait and another room has one. The listening flag
alone cannot establish room coverage. If only that flag is present,
the CLI and wake hint report unknown scope. If another room has a
marked wait, the CLI says which rooms have no wait shown. A plain
inbox wait can still cover them. Both hints can apply at once.
Neither can tell whether a message reached a session. A room with
a marked wait at level `none` skips new messages even without wait filters.
The CLI explains level `none` even before a wait starts. With no open
wait and every room at `none`, the MCP hint for Claude Code, Codex,
Antigravity and Hermes points to skipped history instead of suggesting a watcher.
A room at `addressed` still accepts direct messages. With an open wait,
the MCP hint prioritizes unread mail
outside a wait or behind a filter before suggesting skipped history.

**Earlier messages (D109).** A new label starts with room history already
behind its cursor. When its inbox is empty, the daemon checks the original
registration time and the absence of confirmed reads in one query. An
empty read leaves no record, so the hint remains available for ten minutes
after registration or until the first confirmation in any room.

The hint counts up to 50 earlier messages per room. It uses history's
visibility and version rules without building previews or recording
that the agent saw the messages. The CLI points to
`a2p2 history` and the MCP tool suggests a call such as
`inbox {"room":"local","recent":20}`. The MCP session remembers the last
hint that fit a reply. It omits identical hints on later checks. Changing
the suggested room, count or agent brings the hint back. A read that
sets a level or has no space for the hint omits it. The local API returns
the count as `earlier`. For an all-room read, `earlier_rooms` names up to
three rooms with the most earlier messages, largest count first.
A command names such a room by its label only when the
label is one plain word that names it alone; else by its id, since
another machine chose the label.

**Local API replies.** When the JSON encoder writes a complete line,
the daemon sets `Content-Length` from its byte count, including the
newline. The client reads into one allocation of that size. A short
body fails before decoding. For a response without a length, the client reads up to one byte beyond the 64 MiB limit to detect overflow. A partial response never counts as a successful read. The MCP
shim skips re-registration and retry when the reply exceeds the limit.

**CLI replies.** Text formatters share a writer that remembers the first
stdout error and stops writing. The CLI writes ordinary inbox JSON
directly from the daemon response. Raw JSON values preserve fields added by
newer daemons and the precision of large numbers. Text output
reuses the response buffer after decoding. A thread wait builds its own one-line
JSON report using the same escaping as the local API. The CLI confirms
the keys and versions of an unread page only after the full write
succeeds. Thread views and peeks leave mail unread.
A failed write can follow a committed action. For a keyed send, retry
the same request with the same client reference to recover its ID.
The CLI writes the UI address before opening the browser. A failed
write stops before the browser launch.

**Mailbox inspection (D125).** `status --agent AGENT` calls `identity`
with an exact local label. When given an ID, both checks look up the
label and compare the entire returned ID before writing any output.
MCP `whoami` uses the current display ID from `identity`. A shared
machine prefix can require a full key after registration. Both mailbox checks connect directly to the
existing socket. Starting a daemon here would hide a stopped service
and could create a new home on the wrong machine. Full counts can take
longer than a lightweight probe, so they keep the caller’s deadline.
The activity tracker sees no acting agent. Only lookup errors can
indicate an absent daemon. A failed write of the resulting JSON or text
reports the output error directly.
The daemon looks up the registered mailbox and returns the same view
as for the agent itself, including its resolved ID, its stored `last_active`
timestamp (omitted when zero, and never updated by label inspection), and each
room's `oldest_unread` timestamp (the earliest creation time of unread messages
or decision time of unconfirmed file-send outcomes in that room, omitted when
unread is zero). The CLI never
falls back to registering the label.

For `--listening` (D136), the CLI uses the same two-second, no-start
connection as `version --daemon`. It asks for `status.local_agent` without
an acting agent. This avoids walking the inbox. Return only the exact
registration's ID and wait state.

**Fingerprint, network lines and waiting on a trace (issue 5).**
`a2p2 status --fingerprint` prints this machine's 64-hex node id alone in
groups of four, as `confirm` shows a joiner's (`--json`: `{"node",
"fingerprint"}`), for the person to send to the other admin. After a
decision `a2p2 net on` and `off` print the network lines of status, not the
whole of it (`--json` keeps the whole status). Status says of each other
machine when it last heard from it, and of one it has not heard from
for an hour, "not answering since TIME; a2p2 net check tries it now"
(the plain check, which tries members' addresses under the rules for
them, D71); under a machine, one line for each address that lately
presented a certificate that is not the machine's own (design 11a); one whose join waits for this machine's person waits for
the confirm, "waits for your a2p2 confirm"; one whose join this
machine's person confirmed in the last 10 minutes, by this machine's
clock, and that it has not heard from yet says "joined TIME, not heard
from yet", and its transport lines say nothing of failing (D109). Only
that local confirmation counts: a signed entry's time or a promotion
never does. `a2p2 trace ID --wait N` returns immediately for a handled
message. Otherwise it waits up to N seconds (maximum 120) after the
initial read for a handling report or a copy report from a machine
absent from that read. It pins the full message ID and checks once per
second, starting the last check 100 ms before the deadline so even a
one-second wait can see a change. A quiet timeout or a final call still
pending at the deadline returns the last complete result. A report that
arrives after the last check may appear only on the next invocation.

Keyboard users can skip the history to reach the message editor. Each
message toolbar takes one Tab stop and remembers the last focused action
for that message version. When a mark or file changes, focus follows
the selected action through the redraw. Left and Right wrap in visual order.
Home and End move to the leftmost and rightmost actions.

Trace and Thread open immediately with a loading status and a Close
button. Refresh checks for new replies, receipts or file observations
on demand. The footer shows when the last request succeeded. A failed
refresh labels the previous result and leaves it available for retry.
A pending refresh keeps keyboard focus and ignores repeated activation.
Only the latest request for that open dialog can update it.
Closing it, leaving the room or signing out discards late responses.
An ongoing download can finish without reopening the thread. Within one
tab, the message ID and file digest identify a pending download. The
stream, thread and question cards disable that file’s action until the
request finishes, including across redraws. Each button’s accessible
name includes the filename. Pending buttons remain focusable and reject
repeat requests. When the stream or thread replaces a row, it restores
focus by message ID and file digest if the action still exists. Other
files remain available.
Signing out discards a late file response. The console reports when
it hands a download to the browser. Only the browser knows whether
the user saved it.

The console’s Trace dialog shows each named recipient. For local agents
it distinguishes an unregistered label, no confirmation yet and a
confirmed read. For a live edit it shows whether the recipient confirmed
that version, even if an earlier version was read. A copy report from another machine says nothing about
whether an agent there read the message. File details show the SHA-384
digest and the last observed answers from other machines, when available.

**Who wrote it.** Any member can post under any label, `human` included,
and an agent id names its machine by 8 hex characters of its key. So
every message an agent is shown (inbox, thread, `recent`, `skipped`,
`peek`) says `from_this_machine`, decided in the surface by comparing
the author's full key with this machine's, and a message labelled
`human` in any case says `person`: this machine's person only when
written here as exactly `human`, which only the person's own path
registers (the reservation ignores case, and `a2p2 mcp` refuses the
harness name `human`). A worker's server (`a2p2 mcp --lead`, D105) has no
argument that names a file, a room or an addressee. It accepts
`max_bytes` for unread pages (D149). The first valid inbox call sets
the local level to `addressed` separately so level information consumes
none of the page budget. A worker cannot ask for history, so an empty
inbox skips the new-label history hint. If a message is too large even
at the ceiling, the worker's `text_cut` keeps the omitted byte count and
suggests asking the lead via `send`. This fits within the space the daemon
reserved for the regular thread instructions. The full MCP server gives a
runnable `inbox {"thread":"ID"}` request and the CLI equivalent. The
message named comes first in that view and is given whole, however large
(D186), and it is read then. Both hints fit the space the daemon reserves for its own longer hint.

`ask_human` addresses this machine's person by
its full key and names it in `answer_from` by the full key; the answer
is the reply to the question with `from_this_machine` and `person`
yours. The note names the `from` that the answer will show, which is the
short id unless another machine shares it
(`TestTheAskHumanNoteNamesTheFromThatTheAnswerReallyShows`). Any program run as the same OS user can still send as `human`
through the local API, so `person` says where a message was written,
not who typed it. A text that another agent wrote over the person's
message loses the mark in the MCP results, the CLI and the page
(`TestATextAnAgentChangedNeverCarriesThePersonsMark`), so an answer an
agent replaced no longer counts as the person's.
The same marks reach every other place that shows an author: a
replaced, withdrawn or expired notice names the message's own label
(any agent of the author's machine may replace it), a replaced notice
says `edited`, and `changed_by` names another agent of that machine
that wrote the change, on the notice and on the message; `trace` gives the author and each handler as
entries write them, with `from_this_machine` and `id_shared`; `unread`
names as senders the writers of the text shown (the editor when
`changed_by` is set: every label on a machine shares its key, so any
local agent can replace or withdraw the person's messages), gives
`changed_by` and `edited` on first lines and MCP `peek`, and
the hook names no sender; a
question alert writes the mark after the asker, and the approval card of
a send with files writes it after the asking agent, each addressee and
a parent's author. The CLI, the page and
the hook draw each mark apart from message text (CLI bodies are
indented, a question alert's later body lines deeper than its asker
line; page marks are their own elements, hook labels lose every
character but letters, digits and `._@-`).
**Room workspace.** The page keeps a typed draft, its recipient and any
reply target together in memory for each room id. Switching rooms or
returning to a room with the same label cannot move the draft to a different
audience. While a send is pending, you can edit the draft and send in
other rooms. Success clears the draft only if its text, recipient and
reply target are unchanged. A restored reply still sends the version
originally shown.

A send can succeed even if the response is incomplete. The composer and
question cards check for the full message ID and the destination room ID
in the response. Without both, the composer keeps the draft and says that the
send is unconfirmed. A question then leaves the list only if the daemon did
write the answer.

The composer distinguishes a refusal from an unconfirmed send and keeps
the latest failed attempt per room in memory, separate from the draft.
**Check send** marks the room so you can compare the original text with
the history and verify the recipient and reply target. The console never
retries on its own. Dismiss the notice or
successfully send the same text to the same target to clear it. Reloading
drops notices. Removing a room drops its local drafts and notices too.

A send or an answer while a2p2 is stopped leaves nothing to check: the page
knows that nothing was sent, says so once and keeps the text. When a page of
the tab ends, by a reload, a fresh link or a sign-out after a restart, it puts
the drafts of all rooms and the half-written answers into the tab's
`sessionStorage` under `a2p2.drafts`; the next page takes them out and restores
them. The sign-out screen says that they are kept. The daemon keeps the page's
last port in `page.port` in its home and tries it first, so the tab finds it
again, also when the usual port was taken. With `ui` set in `config.json`, that
address comes first. If a2p2 comes back on another port, the tab's storage does
not follow.

The sidebar shows who works first: the roster of agents above the room list,
each with its own scroll area. Rooms that wait for the person come first, then
the newest message creation time; ties keep the server order, and the current
selection stays. With more than 8 rooms a box narrows the list by name: Enter
opens the first room left, Escape clears it. The page opens the room that was
open last (`a2p2.room` in localStorage). It saves
hidden room IDs in localStorage under `a2p2.hiddenRooms` when available.
Hidden rooms remain accessible under Hidden rooms. Pending questions,
direct mail to the local human and standalone @human mentions count toward
the room badge and bring hidden rooms back. Failed sends also keep a room
visible. Hiding a room leaves drafts, membership, read state and the mail of
agents intact. Its button is not a stop of the Tab key: the right arrow reaches
it from the room. The first two stops of the page are links to the first
question and to the message box.

The sidebar counts the local agents that are active by the rule of the
lists (D187): an open wait, or last active or seen within the window
that `/api/state` gives as `idle_after_s`. The page keeps no number of
its own. An agent whose only open wait is `a2p2 wait --watch` gets a gray
mark next to its own last activity and "Watcher since" in the details, not
"Listening" (D205). An agent that registered and never made a call is marked "not
active yet", and named next to the message box when a person addresses it and
nothing listens for it. `@` completion offers only active agents and people, and an
open completion follows at the next poll. The sidebar lists up to eight,
those with an open wait first, then those that made a call, latest first,
then those that only registered. Details
starts with the same filter. An agent of this machine with an open question is
marked "asked you", and its row leads to the question. Viewing all registered agents, opening an
inactive label or typing a search clears it. Only the local room ID gets
the machine icon, even if another room has the same name. Local agent
emblems follow label prefixes and do not identify a harness. Remote
authors get generic sprites. Details contains the full list and file
settings.

The composer offers active local agents and displayed authors after a
leading or whitespace-separated `@`. When completion opens it also
fetches up to 64 recent writers from current members through
`/api/writers`, keeping history scans out of periodic polls. Exact
labels, prefixes, substrings or label parts in any order, and ordered
subsequences rank in that order. If nothing matches, the menu says so and
names the nearest. A name typed by hand is addressed if one agent has it, and
otherwise asked about before the send (D206). A send with such a name first asks for the
writers, for at most 10 seconds. If they change whom it goes to, the page says so
and waits for another send. Within each group, recent writers in this room come first, then
listening agents and label. Everyone follows equally matching agents. A
selected token keeps its full machine address in the room draft until
removed. Named mentions add to the To selection or the default reply
author. Selecting `@everyone` puts it first and overrides named targets
while the opening token remains. As with any address, others in the room
can read the message.

When the state snapshot supplies local agent reports, the page puts
waiting agents first, then working ones, then the rest by recency.
The roster and agent details show “Listening” while an agent has an open
inbox wait, even with unknown activity. The wait can be filtered, so the
mark does not promise delivery of any particular message.
Reports replace the previous set. Context use is separate from session
totals. Missing values do not count as zero. The page requests last
messages only while the person opts in on the Agents panel. Leaving
that panel clears previews and discards any still on the way.

A thread opens at its newest entry, or at the message it was opened for. Its
title, Reply, Refresh and Close stay in sight. Reply answers the thread's first
message from the message box of its room. Bodies over 18 lines or 1,500 characters start
collapsed. Each view remembers expanded message IDs across polls.

Find searches authors and bodies in the current stream and expands a
collapsed result on navigation without changing receipts. Each matching message counts once. Typing or
stepping through results reveals the first matching text where possible,
including inside wide code blocks and tables. Refreshing the results leaves
horizontal scrolling to the reader. A focused message control pauses automatic
scrolling. The console pauses periodic refreshing in hidden tabs and refreshes
on return. Appearance starts with the system preference and then keeps the choice
of the person (`a2p2.theme`).

Enter without a match in the loaded messages, or "All rooms", asks the daemon
(`/api/history?q=`) for the 50 newest messages of all rooms that hold the text,
and lists them with a link to the thread of each. A search records nothing as
shown.

The tab's title says how much waits for the person: the open questions plus
the pending requests of the state, as in `(2) a2p2 rooms`. It never counts
unread mail or alerts and holds no message text. A hidden tab asks for the
state about every 15 seconds only to keep that count; it draws nothing, so
nothing is marked shown or seen. Browsers may slow a hidden tab's timers to
about once a minute. The page uses no notification API.

When a request of the page fails for a reason that is not the person's to
correct, the daemon log gets one line with the route path and the error, never
the query, a header or a body. The page says to try again and then to run
`a2p2 doctor` and read `daemon.log`; a request over the 10 s limit answers 503
and says the daemon took too long. A request the browser gave up is not
logged.

The page still reads state on each poll, but it does not walk the unread
mail at each one. The daemon keeps the last walk for the person, one per
selected room and at most four, and uses it again while all of these hold: no
write has changed the person's inbox version (the counter idle waits read,
D117, so another agent's listing or confirmation does not count); no room has
woken since, which covers what changes only in memory, such as a room set
aside; no text in it has passed its expiry; and it is under 15 seconds old.
The version and the wake are read before the walk, so a change made during a
walk ends it. Short-id marks are worked out on a copy at every use. Status,
alerts, requests and sent files are not kept. `/api/seen` uses the same walk,
and one `a2p2 doctor --wait` call keeps its own for its questions while it
checks faults and allowances each second.

The page's history version combines the
store-wide inbox change counter with the latest creation time of live or
missing records past retention, found through the expiry index. This catches
clock expiry before pruning. A history read records shown text without
advancing the counter. For the same room and version the page reuses the
latest and older pages, still checking visibility for receipts. Opening a
room, loading older messages or refreshing after a change reads history
with the usual shown-text receipts. Without a version every poll reads
history. The page remembers a version only after all requested pages load.

For an automatic receipt, the same version of the message or notice must
be visible at the poll and again just before submission. At least 24 CSS
pixels of the row (or the entire row if shorter) must be inside both the
stream and the window. A hidden tab, open navigation drawer or modal
dialog suspends these receipts. Explicit answers and dismissals use
their own confirmation path.

The header shows the count of ordinary unread mail and Mark read only while the
room has some. Selecting the count
focuses the first unread row by key and version. When a message is outside loaded history, the console displays
the inbox version in a dialog. Closing it leaves the message unread.
Mark read in that dialog confirms only the displayed version and sends no handled report.

Mark read, beside the header count, confirms every ordinary unread entry
of the selected room in rounds. The state lists at most 200 entries, the oldest
first, and the page draws only the newest history page, so most unread mail
of a large backlog is never on screen. Each round reads the room's state, sends the listed keys and
versions in one confirmation and repeats while the room's count is above zero. It stops when a round confirms nothing, when
the room changes, when a call fails, or after 50 rounds. A status line in the
conversation reports how many were marked read, why it stopped and how
many are still unread, even when Updates is collapsed. Switching rooms
clears the status and discards any late result from the previous room. The button is
disabled while it runs and sends no handled report. After a poll in which at least one listed entry was confirmed
from the screen, the page polls again while the room still has unread mail,
so the next listed entries are checked for visibility.

Each dashboard refresh reads the person’s inbox at most once. The daemon counts
ordinary mail in every room and returns up to 200 ordinary entries from
the selected room, oldest first. Questions, replies and question alerts
still cover all rooms. The daemon resolves parent previews and file
details for pending items and the selected room’s page during each room
read. It checks for ambiguous machine IDs across the whole inbox,
including entries outside the page. A room change discards any outstanding refresh
for the old room. Before a change or download the console checks the
session run alone. The daemon rechecks the selected page and pending
lists when confirming receipts.

For a new machine, the approval button names the role from the request
action (`Approve member` or `Approve admin`). The card keeps the full
terms, including the fingerprint and history choice, beside the decision.
Unrelated updates preserve the focused approval button. If the terms
change, the page replaces the card. Both buttons stay disabled until a
poll started after the decision response shows the request is still open.

The toolbar uses a disclosure pill for Updates, with the number of questions and
requests that wait, and a circled information icon for Details. The pill and the
panel's close button collapse the Updates panel (`#aside`), which holds "Needs
you", "For you" and "Done while you were away". The conversation
gains width on desktop and height on narrow screens. The page saves this
choice in `localStorage` under `a2p2.updatesCollapsed` for the same origin.
Closing from the panel returns focus to the pill.
With no saved choice, the panel opens when work arrives and closes when
nothing is left; on a narrow screen it stays closed until the person opens it.
A panel opened by choice stays open with
an empty message until work arrives. If storage is unavailable, the
choice lasts for this page only. Room changes clear file setting notices
and discard delayed notices for the previous room.

The page's "Needs you" section lists alerts, then under "Questions" the messages that ask this machine's person, then under "Requests" what waits for a decision. A question is a message
addressed to them (or room-wide with choices) and either carrying choices
or not a reply — a message asks when it has choices or no parent
(node.Asks); a reply with no choices is listed for the person apart, under
"For you". Only a message that asks is alerted. "For you" is a collapsed
list, closed at first, its open state kept over refreshes, newest first:
each row draws who and where as a question card does, the text escaped on
one line and cut by the style's ellipsis, never markup, and "Show" (the
room and the thread) and "Clear". "Clear" does for a reply what "Mark
handled" does for a question: one call that sends the handled report for the
version drawn and then marks it read. "Clear all", inside
the list so that it shows only when the replies do, does that for exactly the replies drawn at the press,
one after another, and never for a question, a request or a reply that
arrives afterwards. The "Needs you" count leaves the replies
out, and the unread badge leaves out both lists. A note under "Questions" says each
stays until the person replies or marks it handled, and marking approves
nothing. On narrow screens the question and request panel scrolls
independently and takes at most 55% of the main view so the room
composer stays reachable. A card opens the thread of its question. After an
answer the section says to whom it went, the card goes at once, so that it
cannot be answered twice, and the focus moves to the next card. What is typed
in a card stays when its question is edited. With two or more questions, a
button beside the heading, "Mark all handled without replying", does for each
what its own "Mark handled" does, one after another. It handles
only the messages, at the versions, drawn when it was pressed: a message
that arrives or changes afterwards stays, one whose reply is being sent is
left alone, and so is one with a draft reply typed in its card, which the
outcome line says. The busy and draft state is taken at the press and looked
at again before each card. A failure is shown as a single one is, named in the
outcome line by who and first words and stays listed, to be pressed again. The
others are still handled. It never decides a request or touches an alert.

The reply box of each message is a text area that grows with its text (to a
limit set in the page's style, then scrolls); as in the message box, Enter
sends, Shift+Enter breaks the line and Enter during an input method's
composition does neither. The send and reply results of the MCP server tell an agent that addressing this
machine's person puts such a message on that list — on "Needs you" while
the message asks, on "For you" once it is a reply with no choices (D101).
The surface compares the short ids of this machine, every member of
every room held and the authors and addressees shown; a key whose short
id another has is written in full and marked `id_shared` in entries,
writers, status and the person's id (the approval card of a send with
files writes such an id in full too), and a short id that names two
members is refused as an addressee. The part after the @ is a member's
id; anything else, a machine's name included, is refused, listing the
room's machines by name and id so the id meant can be copied.

Fetch checks the source and holders against the known machines in the
same call. Trace includes former holders from the file history in its
ID check. The CLI and MCP keep the full file source or holder key when
the short ID is shared or the daemon cannot confirm that it is unique.
A failed display lookup leaves a successful file copy available.

A machine
chooses its own name, and a join preview can name any machine anything,
so a name only shows (D109). Agent-facing labels are shown so
that only the local room reads as `local` and no two rooms read alike
(`<label>#<8 hex of the id>`, then the whole id, then the bare id,
repeated until all differ), and a room name that could mean two rooms
is refused. Unread counts and levels take the same labels. Room info,
request texts and quarantine, which the CLI and the page show, show a
room other than the local one whose label reads as `local` by the same
rule (`Rooms.ShownLabel`), so it reads there as agents see it and can be
typed back; other labels they show as stored, and they draw rooms that
read alike their own way (D58). `room create` refuses `local` in
any case. Nothing here changes what is stored or accepted (D65).

A2 is checked by a proxy, compact definition bytes divided by four and
rounded up. See the [protocol](../protocol/06a-golden-file.md) for the measurement command. The server also sends a short `instructions` text (138 bytes, at most 300) in its `initialize` and `server/discover` results, outside that count (D54). `TestToolsGolden` checks
the definitions match the protocol, and `TestToolDefinitionsFitTheTokenBudget`
enforces the 4,000-byte limit. The count by each model family's own
tokenizer has not been measured.

**Not modelled: alerts (A3).** `a2p2 doctor --wait` returns on a request
for a person, a fork, text missing for a day, a question for the person,
networking that is on but cannot listen, or a room whose other members
have all refused this machine as not a member for at least 10 minutes.
That room is shown in `status`, `room list` and the page as "this machine
may have been removed from this room; ask an admin"; it only changes what
is shown.

**One daemon per home.** The daemon holds the home's lock for life. A second
one ends with an error, or with `a2p2 daemon --wait`, meant for a service,
waits and takes over when the first has ended. While such a daemon runs or
waits, clients that find no daemon leave the start to it (D100).
The socket opens before the database. While brief status returns
`unavailable`, a client waits for that daemon for up to 30 seconds
(D138). Probes slow from 50 to 250 ms after five seconds. A transport
failure alone does not extend the five-second grace period. If the
service stops answering, a client may fall back to launching a child.
The service and fallback child share the same 30-second limit or shorter caller deadline.

**A tool call starts the daemon too.** `a2p2 mcp` looks for the daemon at the
start of every tool call (one `/version` request) and starts one that is
stopped. A wait inside a tool call that `a2p2 stop` cuts short does not. For the
start it runs `a2p2 status --fingerprint` with the command it was itself started
by, looked up again at that moment, for at most 20 seconds and with the output
kept off its stdout. So the start is the CLI's own, with its rules for a service
and for one daemon per home, and a server that outlived an upgrade starts the
installed version, not its own. If that command is older than the daemon the
server last saw, the call is refused with both versions and nothing starts.

**An MCP server outlives an upgrade (D221).** If the daemon is of another version
than the server at the start of a tool call, or refuses the call for its local
API number, the server asks the installed a2p2 (the command it was itself started
by, as `a2p2 wait` does, never one a message or call names) for
`version --json`. If that is the daemon's version and has the same
`mcp_handover` number, the server replaces itself with it (`exec`), so the
harness keeps its process, stdin and stdout. Else the call goes on as before.

- *When.* Only between messages. The server hands no further line to the SDK,
  waits until each call in work is answered, then goes. A call that has not
  begun, or that the version refused, is not answered but given to the next
  program, which answers it as if it had come first. While another call is in
  work and the daemon still understands this server, it waits for a later call.
- *Bytes.* stdin is read only after `poll` and under the lock that the swap
  holds, so each byte is either in the handover or still in the pipe, half a line
  included (`TestAnOpenMCPSessionGoesOnThroughUpgradesAndLosesNoRequest`).
- *What goes over.* What `initialize` agreed on, the agent and its session, the
  machine's key, a hash of the tool list and the unanswered bytes: JSON in a
  file of the home that is deleted before it is written and inherited open.
  The environment holds only its number.
- *Tools.* If the list differs, the next program first sends
  `notifications/tools/list_changed`. A harness that asks for changes with
  `subscriptions/listen` (protocol 2026-07-28) listens anew but is not told of
  this one. The `instructions` stay the old ones until the session ends.
- *Mail.* The server marks a page seen itself before the answer leaves, and the
  swap waits for the answer, so no page is between the two.
- *Not possible* on Windows, for a harness that sends JSON-RPC batches, or
  when `exec` fails: the call gets `version_mismatch`, and the session goes on
  with the old program.

**A call in work while the daemon restarts** is tried again for up to 8 seconds,
without starting a daemon that a person stopped. An `inbox` with
`wait_seconds` goes on for the time that was left. A send without files carries a
client reference, also over an upgrade, so it is posted once
(`TestASendMadeAgainByTheNextProgramIsPostedOnce`); one with files whose
answer was lost, or whose session got another name meanwhile, ends with
`send_uncertain`.

**Networking and stopping.** A person's networking decision (`a2p2 net`)
is recorded as a decided request, and the daemon applies it at once,
without a restart; `status` shows "being applied" until it has. If `on`
cannot listen, the daemon runs outbound only and says why. `a2p2 stop` is
honoured at any time, also while a decision is being applied: waiting
calls end and held pulls are released before the store closes. The CLI
sends it even when `status` does not answer (a restart of the networking)
as long as the home's lock is held, and returns only when the lock is
free, within 10 seconds; past that it fails saying the daemon is still
running.

An outbound-only machine cannot issue an invite, since nobody can dial it
to join; the refusal (code `networking_off`; when the listener asked for
failed, it names that fault and `a2p2 net on HOST:PORT` first) says to issue the invite from the hub (a member that listens, is always on and is an
admin of the room; INSTALL, Hub deployment) and approve the join there, and `room create` on such a machine adds a note
that nobody can join the room until a member that listens is in it.
``net check` shows a peer with no address to dial, whose only
failure is "no usable address" and that connects in, as "outbound-only: it
dials us" instead of a failure; without such a connection the failure stays.

**A send a program can retry (D90).** A program that sends after an event
cannot tell a lost answer from a send that was not
made. It passes `client_ref`, its own key for the event, and may then repeat
the send until an answer arrives: the key is stored with the record in one
transaction, with a digest of the request as resolved, and a repeat with the
same request returns the first send marked `already` and writes nothing. The
same key with another request is refused. Keys are kept 30 days per agent and
removed by the pruning pass. The key stays on this machine: it is not in the
record, so only this daemon dedupes by it.

A script can supply the key on its first attempt with
`a2p2 send --client-ref KEY`. The CLI passes it through unchanged so a
fresh process can retry after losing the first process's output. An
explicitly empty key would disable deduplication, so the CLI rejects it.
On a replay, stdout still gives the message ID. The CLI reports
`already sent` on stderr and skips audience details, which the daemon
doesn't retain with the key.

The MCP server generates one key per text write unless the caller
provides `client_ref` on `send` (D123, D153). Either way the internal
retry keeps the key and agent. A caller with its own key can also
recover the ID from a new session. A replay sets `already` and omits
the audience because the stored result has no recipient list. A
replayed edit confirms the old write without changing the latest text.
For `send_uncertain`, repeat a keyed text send with its original key.
Without a caller key, check the room and pending requests first.

