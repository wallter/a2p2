## 6. Reading and surfaces (continued)

**Room selection.** A thread ID already identifies its room. Rejecting
a second room selector in MCP prevents one call from reading a thread
in one room and changing the subscription in another. The daemon also
checks bounded views for older clients. A CLI thread wait can still
scope the independent unread check to a room.

**View budgets (D119, D186).** An agent's history, skipped and thread
reads have a budget by default, the one an unread page has: a long thread
read whole filled an agent's context, and read forward in pages gave it
only the oldest part. For a bounded read, the daemon resolves labels and short ids before measuring
the compact MCP response. Like unread mail, it measures one message
and its room, then adds only new array elements. The first page includes
a continuation hint when more messages are available. A complete page
drops that hint. For sizing, one copy of a repeated parent preview costs
the same whichever sibling holds it. Rendering always puts the preview
on the first matching reply in reading order.
History and skipped take the newest suffix. A thread takes its first
message, which says what it is about, and the newest replies, which say
where it stands, and names the call that reads the messages between
(`after` and `before`), page by page, so that each comes once and in
order. A thread that fits whole comes whole. `after` and `before` must name
messages of the thread or branch read; any other is refused. Paging with
`after` alone goes forward as before. A default budget
never refuses: a message too large for it comes whole.
Each response stays in reading order. A bounded recent history read
still checks all candidate senders and recipients for ambiguous IDs.
Once a lower bound on the encoded size exceeds the budget, older
messages need no file lookups, parent previews or skipped flags.
As with threads, an oversized first message needs one more visible
message to determine whether to include the continuation hint.
Only the final slice reaches
`Showed`. A missing `view_page` route gives a version hint. Retrying
through the old route could record more messages than the caller sees.

**A bare name (D182, amends D108 and D173).** A send that names no room,
has no `reply_to` or `replaces`, and whose `client_ref` was not sent
before stays in the local room when no addressee names another machine.
It is refused there, and nothing is sent, when one bare name is a clean
label other than `human` or `everyone`, no agent of that name is
registered on this machine, and one has written in a shared room from
another machine that is a member now. Rooms set aside are not looked at.
The refusal gives each `label@machine` id with its rooms, and `--room
local`, which holds the message here as before. When a named machine is
in more than one room, it asks for `--room ROOM` too. a2p2 does not
choose the room itself: that could send text to another machine on a
guess. A name known in no such room is still held (D73). A machine
id shorter than 8 characters is refused with that minimum and, when
exactly one machine matches, its id. A machine's name after the `@` is
refused too, since machines choose their own names: when exactly one member
of the shared rooms has that name, the refusal gives the `label@id` to write,
and the room when the send's room does not hold that machine.

**Alerts for file sends.** The alert names the agent, the files and the
room. It comes from the stored request alone, so one request always reads
the same.

**Reading stored records.** Inbox and level scans, along with lookups of
edits, withdrawals and handled reports, load headers and bodies with
the length of each stored signature. The decoder runs
the same S3 through S9 and V1 checks as a full reload. Signature
verification still happens on receipt. A peer page needs the original
bytes, so a full read fills them in even for a cached position.

History, search, threads and branches use indexed lookups. They load
membership and the room generation in the same snapshot as the entries.
This preserves the visibility check and lets `Showed` reject receipts
after a leave and rejoin. Counting earlier messages and locating a
skipped-page anchor also skip stream heads. The count for a new label
reads only message positions until a reference could change the visible
text. It then resumes the history walk in the same snapshot. Both paths
check author visibility and expiry. With level `all` and no saved
skips, the skipped page returns before loading streams. Reading a subscription level
checks registration and the level in one transaction. Changing a level
still walks streams to identify skipped messages.

**Reading an inbox page.** The
reader first checks each stream against the agent’s cursor in the same
transaction. If every cursor covers its contiguous prefix, no gap is
known and every remote author is still admitted, the stream walk is
empty. The reader still checks registration, the subscription and any
applicable file decisions. A hidden author can require a voided notice
even after the agent has read the message.
The store prepares the cursor and file decision queries once after
migration. Each check runs the applicable queries in its read
transaction and reuses only the SQL statements.

Only a listing that needs late markers or a confirmation needs the
agent’s read heads. A plain read at level `all` with no saved skips
can also omit listing receipts. Level changes and confirmations still
load them.

When a walk is needed, the reader visits all unread positions for
the count, stream waits and late markers. It filters headers and keeps
the oldest matches in batches. A match past a room’s limit cannot make
the combined page. Only the remaining candidates need parent previews
and file details, read in the same room snapshot. Machine IDs still
account for every unread sender and recipient. The final byte budget
adds any further omissions to `More`. Thread watches, notification marks
and the person’s questions still use the full listing.

**Reading a thread or branch.** The daemon makes the view, so the CLI and
MCP agree: an agent's `inbox --thread ID` shows the same first and newest
messages and prints the command for the rest (D186). The CLI uses the same
continuation as MCP for an immediate `inbox --thread ID --after ID
[--max-bytes N]` read (D174;
with `--max-bytes`, it prints a resume
command carrying `--as`/`--person` when more entries remain). The message
selects the room.

The surface checks the starting message in the same snapshot it reads
for display. A reply selects its branch. A message without a thread ID
selects the full thread. A hidden author's record can determine which
query to run but cannot supply text for display.

For a full thread, one query reads the root and replies and checks
whether anything in the room refers to each message. The reader leaves
signatures in SQLite and fetches reference records only for messages
that have them. It caches the messages before resolving parent previews,
then sorts the visible entries once.

For a continuation or a byte-limited page,
the reader checks the anchor and its successors in one snapshot. The
anchor must still be visible in this thread. Checking its current version
does not require loading its parent preview or file details. SQLite orders message keys
by the same fields as the full read, starting after the anchor. The
reader decodes candidates until even a lower bound on the result exceeds
the budget. When the first message alone is too large, one more visible
message tells the reader whether the retry size must include a continuation
note. The exact rendered size still decides what fits. Sorting keys can
touch the whole thread.

For a branch, SQLite follows parent links before applying the time
cutoff. An older reply can link a newer descendant to the branch.
A withdrawn message still connects its replies. A hidden author on the
path breaks it. If the starting message is missing, direct replies
naming it can still appear (D10). The ordered keys include the anchor
for one check before the reader skips it. A sibling in the same thread
cannot serve as a continuation.

For default reply recipients, the reader looks up the parent's author
and reads writer ids in descending creation time. Ties follow author,
epoch and sequence, preserving the previous stable ordering at the
recipient limit. Selecting recipients needs no other message bodies.

**Handled reports.** Only an agent shown the text can report it handled
[R7]. An agent that has only the start of a cut text is refused until it has
the whole (6a, D207). Every read that shows an agent a message's text counts: `inbox`, a
thread or branch view, `recent` and `skipped`. Those other views record
that in `shown` as a text mark (key `s:` and the message id), which moves
no cursor and marks nothing seen; only an agent the addressee rule allows
gets one. `reply` sends the report after the reply; a later `ack`
of the same message, or a second `ack`, succeeds without a second report
and names the first. An `ack` that is not allowed is refused with the
reason: no such message, not addressed and no `ask_handled`, the agent's
own message, or not yet shown its text by any read. Unless the message
was withdrawn, the read must also have shown the version reads show now:
its newest replacement held with text, or the message itself while its
text is live. A replacement since the read is refused as `not_shown`
until a read shows it, and so is a replacement whose text is not here
yet, which the inbox and thread also wait for. An expired message with
no live replacement is not checked, and neither is an expired message
the agent confirmed no text of: only the inbox's replace notice, shown
after a confirmed read, shows such an agent the replacement. A message
whose newest replacement's text expired has no version to check.
`Draft.ReplyVersion` (local API `reply_version`) applies the same rule
to a reply that names the version answered, and the page sends the
version it drew with a reply and an `ack`. A reply that names none,
from the CLI or the MCP reply tool, is held to the `ack` rule when the
agent may report the message handled and a read showed it some text of
it; otherwise it is not checked. The page's state request keeps no
receipt; its seen keeps one for each entry it drew that the inbox still
lists at that version. A message entry
whose text is its author's replacement says `edited` (node `Entry` and
local API), in the inbox, thread, branch, history, `recent` and
`skipped` views; MCP inbox messages carry it too, the CLI prints
`[edited]` and the page draws an `edited` mark. A replacement whose
text expired still counts: when it is the newest, every view shows the
message as expired with `edited`, never an earlier text. The CLI and the page
also mark beside the author a message this machine wrote and one from
`human` on another machine ("another machine's person, not you"), from
`from_this_machine`. The reply and ack
tools name the message `id`. Entries say `ask_handled` when a room-wide
post of a version before 0.20 asks for handled reports; no command sets it now.

**Reading order.** Every view (inbox, history, `recent`, `skipped`,
thread and branch) orders messages by place: `created`, then the author
machine, then the position in its stream, then the id. One author's
messages of one millisecond therefore come in the order written, and a page
boundary (`before`) is a place, so paging neither repeats nor drops a
message written in the same millisecond as the boundary. The store keeps
an index in that order (`records_reading`).

History starts with the requested page size. If it needs older rows,
it reads at least 32 at a time so a one-result search can cross a long
gap. Each row includes an indexed check for references in the same
room. When none exist, no edit could change the text, so a nonmatching
message can leave the scan without entering the room cache. For a
referenced message the reader checks the current version first. The
cursor advances for every scanned row, including hidden messages.

**Search (D109).** `a2p2 history TEXT` reads
history filtered to the messages whose shown text holds TEXT, a
case-insensitive substring of the newest version's text: the newest limit
of them, newest last as history prints. Without `--room` every room is
read, for history as for search, and `--before` takes a message of any of
them: its place (time, author, position, id) is one order for all rooms
(D248). Search compares the current text before loading file
details or a parent preview. After each room it keeps the newest page
across the rooms read so far, in the same order as history. It retains
correspondent IDs from each room's page to detect ambiguous short IDs.
History and search take room IDs and display labels from one room list.
For a word of plain ASCII without quotes, `\` and `/`, the store first looks for it in the
stored bytes, in small letters, and decodes only the messages that may hold it. Text with `\u`
escapes, K (U+212A) or İ, and edited messages are always decoded.
Only the final page gets shown-text receipts, and only when the caller
names an agent (on the CLI, `a2p2 history` without `--as LABEL`
or `--person` run anonymously and create no shown-text receipt, so a later `ack`
or `fetch` returns `not_shown` until the agent reads with `--as`, `--person`, or
`inbox`).
Nothing is marked seen, and an empty answer names what was searched.
Search follows the same reading rules as history.

**Inbox argument checks.** MCP shares the daemon’s checks for short
hex prefixes and file hashes. It runs them before confirming a page or
changing a subscription. The daemon still resolves valid prefixes and
checks non-hex keys such as request IDs against its current records.

**Short message ids.** A message id is 64 hex characters. The text of
the CLI and of the MCP tools shows its first 12 (`node.ShortID`): an
entry's id, `parent` and `thread`, `a2p2 send`'s output, the `send`,
`reply`, `ack` and peek results. JSON (`--json` and the local API) keeps
full ids, and so does `a2p2 trace`, which shows where a short id led.
Every surface that takes a message id (`reply_to`, `replaces`, `ack`,
`thread`, `after`, `before`, `trace` and a fetch's `message`, in the CLI,
the local API and the tools) also takes a prefix of 12 to 63 hex
characters, in either case. The daemon resolves it in one place
(`Surface.resolveID`), before the exact lookup: among the messages (kind
`message`) of the rooms held now, whose author is not hidden, through a
range on the records' primary key. The lookup reads candidate IDs,
authors and room membership in one snapshot. It needs no message bodies
or stream heads. No match is left to the exact lookup,
which says the message is not held; more than one is refused ("names more
than one message here: give more of its characters"), naming none of
them, and so is a prefix that 16 messages of one room start with, so
that hidden ones cannot keep a second visible match out of the count;
fewer than 12 characters is refused. A room left is not searched, as its
full ids are not. An id is shown short only when the one held message
that starts with its short id is that message itself: two held messages
whose short ids are the same (about one chance in 2^48 a pair, but a
member can hash headers to make one), or a parent not held whose short id
a held message has, mark the entry `ids_full`, and the CLI and the tools
then show its ids in full, so a shown id never leads elsewhere.
The display check groups up to 256 distinct IDs per query. It looks
for a different held message with the same prefix, including messages
by hidden authors. A missing parent with no other match stays short.
The inbox checks this only for the entries within its limit, before it
measures the page; thread, history, skipped and peek's first lines check
what they list. An inbox page with `max_bytes` is measured with short
ids, as the MCP server shows it. `ack`, `replaced` and `withdrew` echo
the id as the caller gave it.

**One number for the local API (D91, D210).** The path of every call
starts with the number of the local API, now `/v3/`. A program and a daemon
with different numbers refuse each other before anything is read or written,
with one sentence that says which of the two is older and what to do. Builds
with the same number work together; `status` and `doctor` still say when the
daemon is another build. `GET /version` and `POST /v2/stop` keep their paths
for ever, so any a2p2 can name and stop any daemon. During an upgrade, `version --daemon`
uses only the existing `GET /version` route. It checks the state directory
without creating it and never starts a daemon or queries room state.
Its answer holds the build and the API number.
The optional `--check-schema` flag reads local metadata independently of
the daemon (D130, [storage](05-storage.md)). Installers run it on the staged
executable after verification and before replacement. Its exit code decides whether to proceed.
Both installers refuse a directory at the executable path. Otherwise
the move could put the staging file inside that directory and report
success without installing an executable at the requested path.
The build comparison
is exact, including suffixes. When the daemon is newer
or the versions cannot be ordered, status and doctor avoid suggesting
a switch to a potentially older binary.

`status` carries no address of the page: only
the `ui` call makes a one-time code, so a status an agent runs into its
transcript holds none.

Connection checks and local ID lookups request
`status` with `brief:true`. The daemon returns the full machine ID and
local room ID from memory. This checks that the
local API responds. It says nothing about the health of the store.

**Console refresh.** Each poll reads pending requests once with their
invite deadlines. The cards keep creation order across rooms. Status
and alerts group the same requests by room and use the same permissions.
The daemon builds alerts from recorded member names before adding
display names to the room list. The browser receives agent labels and
activity without the working directories used for local hook routing.
The recipient picker uses the local directory and the displayed messages.
Only full status and peer discovery scan room history for writers.

**What the person has unread (D254)** is kept for each room (`page_look.go`) until a counter of
the room moves, a text of it ends or a minute has passed. The page, its alerts, status, doctor
and Remote Control share these parts.

**What listens for an agent.** `Surface.Listener` gives one state per label:
`open` with the kind (`wait`, `watch`, `wake_hook`, `inbox`) and since when,
`ended` with when and why (`mail`, `time_up`, `replaced`, `closed`), or
`unknown` with the start of the daemon. It is kept in memory only, so a daemon
that has just started says that it has seen none, not that one was lost. A
listener makes many calls of at most 120 s; `listen` in the request says which
one a call belongs to, since when, and whether it asks again. Between two calls
it counts as open for 10 s, then as ended because its connection closed.
`Listener.Text` words the state for `status` and `whoami`.

**Which local agents are listening (D157).** The daemon tracks open inbox waits
per registered local agent in memory, never stored, replicated or logged, and
keeps that tracker across Surface restarts (D117, D157). While an agent has at
least one inbox wait open, `status.agents[].listening` and `peers` report
`listening: true`; the console renders listening marks directly from
`status.agents` without an extra store query or separate activity board. The
earlier dormant `agent_status` / `agent_status/list` routes and `status_stale`
config key from D116 were folded away in D157.

**What a reply answers.** An entry whose parent's text this machine holds
and may show carries `parent_line`: the first words of the parent's text
(its first line with words, at most 8 words and 60 characters, `...`
when cut). Replies to the same parent share one preview within a read.
Each new read checks the parent again. MCP shows the escaped preview
as `re` once per room, parent and distinct preview on each page. Every reply keeps its
`parent` ID. The CLI shows an escaped `re:` line under each header. A parent
withdrawn, expired, missing or not readable here has none, and so has a
parent that was ever replaced: which text the reply answered is not
known, and words written after an answer must not read as what it agreed
to (D62).
It lets an agent with several questions open match each answer to its
question without reading the thread. For unread mail the MCP server sets
`compact_previews` (D151). The daemon charges for the first copy of each
preview on a page. It returns all parent lines and the MCP server removes
duplicates when rendering. Without that flag the daemon reserves space
for every copy. For budgeted history and thread views the daemon renders
the result itself and measures it with duplicates removed.

**Branch view under an unheld message.** The replies to a message name it,
so the branch under a message this machine does not hold, or holds only as
a header, still lists them, their parent marked missing (D10). A reply
below a reply that is not held is still not reached: gap G3.

Reasons shown (A4). `a2p2 trace ID` needs a message whose header this
machine holds (an unknown id is an error) and prints the state of its text
here: available, waiting for a copy, outside this machine's permitted room
history, withdrawn or expired. For a live original, trace uses the same
edit selection as the inbox. A missing edit means the reader is waiting
for a copy. If the winning edit expired, the original cannot stand in
for it. A later edit cannot extend the original’s retention period.
Trace reads the text state and attachments from one room snapshot.
It loads membership for the same visibility check as the inbox, then
looks up the target by ID without reading unrelated stream heads.
The target lookup checks the reference index to skip a second query
when there are no edits, withdrawals or handled reports.
If neither the original nor any replacement names a manifest, the
headers already read for the trace rule out attachments. Otherwise
the store resolves the winning file list, even when only an edit
added files. The same read transaction returns the copy reports and
conflicting record IDs, so a newly observed copy cannot appear alongside
an older snapshot of the evidence. Each report retains its observation time.

Trace names each addressee and, for an agent
of this machine only, whether its label is registered here and whether the
daemon has its Seen (or handled report): "recipient known here: yes; read".
One indexed query checks registrations and both read keys (message
and expiry notice) for the local labels in the signed recipient list.
For a live edit it also checks the exact winning version under either
the original message key (first read) or the replacement key (notice).
A previous read or a handling report alone cannot confirm this edit.
The trace folds in local handling reports from the same room snapshot.
An agent of another machine gets no read state, even when its label
matches a local recipient, since none crosses machines.

Trace checks the original message’s position in the same snapshot as
the message. When the store has conflicting records for that room,
author, epoch and sequence, trace lists up to three refused IDs in sorted
order. A copy report confirms a stream position. It cannot distinguish
records at that position. The warning remains after the room alert
expires. A conflict at a different position, including a replacement’s
position, stays out of the message trace.

The reasons a log entry has no effect (every `members.Resolve` reason,
including a fork refused) and the entries waiting for a second admin show
in `room list` and the page. A record refused on receipt (does not
verify, not the next position, fork, author never admitted, dated ahead, a
17th head of one author)
is not stored (it is no longer counted per peer: the `refusals` table is
never written, D89), and the second record of a forked stream is kept in the
`forks` table. Fork evidence of a
record stream raises one `fork` alert per author machine and room (D87),
derived from the `forks` table and not stored, as the `network` alerts are:
it names the machine, the room and the number of
positions (evidence is a record that conflicts with the chain the author
signed: a second record at a position, or one whose predecessor differs),
tells what to ask its person (restored from a backup, or its
folder copied to another computer) and says that otherwise its key may be
stolen and it should be removed from the room. It is shown for 24 hours
after the newest evidence of that author in that room was recorded, in
`a2p2 doctor` and on the page. The console computes alerts and counts from
one query grouped by room, author, epoch and sequence. Each record fork
alert ID includes the full author key. For both record and membership log
forks, the text expands a short machine ID when it matches another current
member or another author in the evidence. Peer discovery skips this query. `a2p2 status` (and `status --json`, as `record_forks` of each
room) counts positions. After an alert expires, `a2p2 room list ROOM`
still shows up to 20 recent refused records, including multiple records at
one position. Each row identifies the author, epoch, position, refused ID and
any ID currently held there. A predecessor mismatch can leave the position
empty. Only a named room listing reads these details. Headers, signatures
and bodies stay out of the report. Passing the evidence on to other members
is not built
(`TestRecordStreamForkRaisesAlertForADay`,
`TestForkPositionsCountsPositionsNotRecordsAndOnlyOfTheRoom`,
`TestStatusCarriesTheRecordForkCountOfEachRoom`). A fork of a log key is shown: in
`room list` as conflicting membership entries, settled or unresolved, and
while unresolved as a `fork` alert (`a2p2 doctor`, the page). Every
refusal of the local API and the tools is a sentence, one of a few stable
codes and whether repeating the call later may succeed (PROTOCOL 7).

