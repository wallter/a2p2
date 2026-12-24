## 6. Reading and surfaces

The inbox is the model's walk from each agent's cursors [R7]: winning text,
`expired`, withdraw and replace notices, `late`, and what it waits for. Only
Seen moves a cursor, confirming exactly the keys and versions a full inbox
read listed (its receipts, below); the hook prints one line, once for each piece
of news ([harness notes](../HARNESSES.md#what-the-hook-prints)).

Claude Code, Codex and Antigravity get the MCP server and a hook; OpenCode and Hermes
Agent get the MCP server only, and Pi, which has no MCP, a skill that
points its model at the CLI ([harness notes](../HARNESSES.md)). Install
records any entry named `a2p2` it replaces in `$A2P2_HOME/installs/`, and
uninstall puts it back; without a record uninstall removes nothing
(D44). Install and uninstall write a harness file only if it still holds
what they read (D60). Install approves no a2p2 tool, so whether `send` waits for the person
is the harness's own rule; it refuses a binary in a temporary directory
or one another user could replace, and Pi's skill passes message text to
bash only through a quoted heredoc ([security](../../SECURITY.md)). Replies carry
`parent_state`. The thread view lists held messages of a thread, or with
`after` only those that follow a given message of it; the branch view
follows `parent` down from the message, held or not, and misses replies
below a reply not held (G3). The inbox tool's `recent` (1 to 50) reads a
room's last messages through `history`. None of these three marks anything
seen. A reply goes to its
parent's author unless the sender names addressees (D10).

The inbox checks each message against its author's previous heads once
to mark late arrivals and update the heads for the next message. Confirming
an older message preserves any head that already follows it. If reading
a head fails, the listing or confirmation returns the error.

**When the reader has caught up.** One prepared query checks registration,
cursors, stream gaps and author visibility. An unregistered reader gets
an error even in an empty room. If no stream can yield an entry or a wait,
the query returns the current subscription without loading the member list,
room generation or stream heads. Otherwise the inbox walks the streams in
the same transaction. File decisions still have their own check. A change
to the subscription always loads the original positions.

**Reading ahead.** The inbox walks each stream in batches of 32 records.
If text is missing, the walk stops there. It can still read the stream
head separately. A fully readable backlog is scanned through the end
for ordering and counts. Within the same snapshot, the reader checks
groups of four or more candidate messages for receipts and references
in one query. Only messages with neither kind of receipt and no referring
record can skip those individual lookups. Pending confirmations still
take precedence.

**Skipping unrelated traffic.** A signed header at a held stream
position stays fixed for the lifetime of that room generation. After
decoding a message with one recipient and no ordering links, the
reader can remember a 32-bit hash of the recipient label. A different hash
rules out the message for this reader. A matching hash, a collision,
a missing hint or any other record takes the ordinary path. This also
applies when confirming a page or walking messages for a level change.
Skipping can advance the position within the walk. Only Seen can save it.

The machine shares 256 blocks of 64 positions across rooms. Each
lookup checks the room, generation, author, epoch and block number.
Rejoining changes the generation. Streams can use any free block.
As a stream grows it reuses its own block from 256 blocks earlier.
If that block is absent and the index is full, the reader replaces
a random block. This avoids repeatedly evicting the next block needed
when a walk cycles through more than 256 blocks. Eviction or restart
costs another read. The index holds no bodies, receipts, versions,
expiry decisions or levels.

**Confirming from a shell (D161).** `a2p2 inbox --peek` leaves a receipt of
what it showed, with each entry's key and version in its JSON and, short, in the
command its text prints; `a2p2 seen --as LABEL ID[@VERSION]...` confirms
exactly those versions through the same `Seen` as the MCP token and refuses
one that is not what was shown, so a script that shows the text first and
confirms afterwards loses no mail, and an edit made in between stays unread.
IDs and versions may be cut to 12 or more characters (D202, `seen_short.go`).
The daemon completes an ID among all records held, and a version against the
receipt; if another version of the message starts the same, or another
record does, it refuses that entry and names the full ones. The command
printed holds full ones then (`ids_full`). An ID alone
is the message as first sent, never an edit of it, so the command carries
a version only for an edited message.

**Finding the last brief again (D77).** An agent that restarts under its
label reads `recent` on the inbox tool, or `a2p2 history --as LABEL`: the
room's last messages, read or not, each shown with its addressees, marking
nothing seen. No other command is needed; it is the mechanism, and what a
lead tells a worker to do after a restart is policy.

**Who is working (D77).** An agent's `last_seen` is when it registered.
Registration and status return the same stored UTC millisecond. Its
`last_active` is when a call last named it: any local API request that
carries the agent, whether a tool or the CLI acting as it, and the MCP
`peers` call, which names its caller. A registration, the calls of the
wake hook (`inbox_wake`), those of `wait --watch` or a wait with an adapter, a
`snapshot` and `inbox_mark_commit` are not the agent's own and leave it alone (D205). The daemon keeps when it last wrote each agent's time and,
within a minute of that, does nothing; otherwise it writes in the
background, for at most half a second, so a read never waits for the
database's write lock, and a write that fails is tried again by the next
call. An agent's id may be written with the short or the full machine key.
The `peers` tool lists each local agent's `last_active` in `local_agents`
(at most 25 active ones, listening first, and the person;
the daemon selects the newest 25, adds the listening ones, and the shim
applies the rule of D187; `local_agents_omitted` counts the rest, D96), and the CLI `status` and the local API's
`status` show it too; a label that registered long ago and is not active
may be dead, which `last_seen` alone could not say.

**One session, one name (D208).** The MCP tools, the shell commands and the hooks
of one harness session act as one agent. `A2P2_NAME` at the start wins (`--as` on
one command, `--name` for one MCP server). Else it is the name of the session, which
the table `sessions` keeps by `<harness>:<session id>`:

| Harness | The ID in a shell | in a hook (stdin) | in the MCP server |
|---|---|---|---|
| Claude Code | `CLAUDE_CODE_SESSION_ID` | `session_id` | the variable, at its start only |
| Codex | `CODEX_SESSION_ID` | `session_id` | `_meta.sessionId` of each call |
| Antigravity | `ANTIGRAVITY_CONVERSATION_ID` | `conversationId` | not known |

- The MCP server gives the session the automatic name `<harness>-<folder>` when it
  registers, so that `peers` lists an agent that has said nothing yet (D205).
- `whoami {"name"}`, `a2p2 whoami --name` and the first `a2p2 wait` or marking
  `a2p2 inbox` with `--as X` choose another name. A later `--as Y` acts as Y for that
  command only, since a sub-agent has the session ID of its parent; so does an `--as`
  that names an agent of another harness. The last `whoami` wins.
- Claude Code gives hooks and shells a new ID at `/clear`, and none to its running
  MCP server. The daemon remembers the last ID of each Claude Code process (the
  server's parent, `CLAUDE_PID` elsewhere). A shell or hook with a new ID and no name
  takes over the name of the ID before it; a server that starts does not, because a
  process number may come back. After a daemon restart the next hook or command
  tells it again.
- The tools of Claude Code and Codex ask for the session's name before each call.
- When a session gets another name, its automatic one is taken back if it never
  sent, listed or skipped anything, has no level of its own, no open wait and no
  unread mail that names it. Else it stays, and the answer says how much mail it has
  and how to read it. Another session with that automatic name registers it again at
  its next call or hook. Mail sent to it meanwhile is not lost: a label that
  registers gets what names it.
- A shell with the variables of two harnesses, such as Codex started by Claude Code,
  is in no known session.
- A name unused for 30 days is swept.

Where the tools do not know the session (OpenCode, Hermes, Pi, Antigravity before it
has a name) the folder decides. In Claude Code and Codex a session without a name takes
only an agent with the automatic name of the folder: the others belong to other sessions.

**Which agent a folder belongs to (D200).** An agent's shell and its hooks use
one rule: `--as`, then `A2P2_NAME`, then the agent of the same harness
registered in the nearest folder from the current one upwards, never above the
folder that holds `.git` (a worktree's `.git` is a file), then a new name after
that project folder (outside a repository, after the current folder). Paths are
compared with links resolved. A shell that finds several names in that folder
takes the only one used in the last three days, and otherwise asks for `--as`
or a name for the session, and lists them. A hook that finds several takes none for
its own (D203): the wake hook does not wait, and the unread notice says only which of
them have unread mail and how much, at most five, and how to name the session. A `Stop` hook of an earlier
version stays silent then, so that no turn is started for another session's mail. A
named hook finds the agent of that label within the same folders; if there is
none, it falls back to a pure CLI registration (`harness = "cli"` with an empty
directory). `a2p2 wait` says when it starts under a new name. `a2p2 mcp` keeps
naming itself after the folder it was started in. A CLI
refresh preserves the registered harness and directory in the same database
write that updates the activity time.

**What a new agent sees (D73).** A label is registered the
first time it is used here (`send`, `inbox`, the MCP shim's first call).
The agent profile and first cursors commit together. If setup fails,
a hook cannot find a half-registered agent. Refreshing an existing
profile changes the store version but leaves idle inboxes current.
The first cursors start at the current end of every
stream of every room, so the room's history from before is not unread
for it (D35; `recent` reads it). The rule for what was addressed to it:
a message addressed to an agent is unread when the agent first registers
if it is among the newest 10,000 records this machine holds at that
moment (`store.RegisterWindow`; a record is a message, a replacement, a
withdrawal or a handled report, from any member). So a lead can brief
workers before their sessions start. Where a stream holds such a
message, the cursor starts just before the first one and `cursors.early`
(migration 15) records where; a message between `early` and `start` is
in the agent's time only if it is addressed to it (`inTime`, the same in
the delivery model's `Register`), so the walk passes the room-wide ones.
The brief is then read like any other message: its newest text, as
edited if it was replaced; nothing if it was withdrawn; an `expired`
notice if its newest text expired first, which holds back nothing; skipped at
level `none`. A brief whose text is not here yet holds back its author's
stream from there, as any missing text does, and no other stream.

**Room-wide posts are unread for three days (D201).** For an agent, a message
to nobody by name and with no parent leaves its inbox `RoomWideFor` after its
`created`, by this machine's clock at the read. `roomView.lapsed` alone
decides it, inside `decide`, so the inbox, every count, waits and hooks agree. The
walk passes such a post before it looks for the text, so a missing one holds back
nothing. An expiry is no event: it wakes nothing, and an open wait goes on.

`Seen` confirms a message at the version last shown, whatever became of it
since and wherever the cursor is (`shownMessages`). The notice of a withdrawal
goes to whom an inbox read showed the message, confirmed or not, so the order of
confirmations does not matter. So does the notice of an edit if the message
lapsed or the cursor passed it; before that the inbox shows it as edited. A lapsed post the agent was
never shown brings neither. A message withdrawn several times brings one notice: the one
shown before, else the first the walk meets; none once one is confirmed (`tellsWithdrawal`). If the clock is set back, an expired text stays expired
and a post the cursor passed stays gone; an edit of it is still told. Levels and
`history --skipped` don't look at the age.

An inbox read leaves out a listed message that the cursor passed before its receipt,
which the write of the receipts checks in its own transaction (`passed`): another
session of the agent moved the cursor, perhaps also past the message's withdrawal,
which would then never be told. If nothing is left, the read lists again.

The cursor passes lapsed posts like mail for others, so they pile up for no reader.
A plain inbox read that asks (`InboxOpts.Older`; no wait, filter or `snapshot`)
and meets some moves the cursors past them (`passLapsed`) and says how many never
shown they passed, with those its own confirmation passed (`InboxView.Older`). It is best
effort: if something else moved the cursor first, such as a plain `seen`, the line is
missing. `inbox --peek`, `wait --print` and a worker's tool, which has no history, don't ask.

**Counts say whom the mail is for (D201).** `whoami`, `peek`, the wait's line and `status --agent` count the unread mail that names
the agent apart from what is to the whole room (`Entry.ToYou`, `to_you` in
JSON, left out when 0). A notice of a change counts as its message does, and
the outcome of the agent's own file request is for it. A room at level
`none` shows no count when nothing is unread there; notices of mail shown before still count.

The window bounds the work whatever the history's size, which any member
can grow and whose headers outlive retention. Registration reads the
messages among the newest records by a seek on the records table's
rowid, the order this machine stored them in (rows are only inserted,
and nothing renumbers them), and decodes at most 10,000 headers: about
40 ms with 100,000 records held, during which the one database
connection is held. Since a stream's records are stored in position
order, `early` is at least the position just before the oldest record of its stream that the window covered, so
the agent's first inbox, a level change and `skipped` walk at most the
window too (about 65 ms each at 10,000 records). A brief older than the
window is not unread: read it with `recent`. The CLI line, the MCP note
and the recipes say "newest messages" for these newest records. A flood of briefs to a
label not yet registered is paged like any inbox (`limit`, `max_bytes`)
and is no worse than one to a registered label: any member can address
any label on this machine's key either way.

In a room whose reading frontier is known, a stream whose author has a
head of this machine's admission frontier not held yet gets no cursor at
registration: it is seeded at that head when it arrives, as for an agent
registered at the admission (`Store.RegisterWith`, read under the rooms
lock like `Prune`). Every other stream starts at the current end, those
of a room set aside included: its frontier is not known, and nothing
would seed its cursors when it opens again, so a label registered then
reads none of its earlier room-wide history, as in 0.3.0. A
machine admitted without history after a brief was sent to one of its
labels does not make that brief unread: its agents start at the
admission frontier, and the brief is before it. Registration is never
undone; a restore to a backup from before it takes it back, and
registering again applies the rule to what the restored store holds.
`send` names, in `not_registered`, the addressees on this machine never
registered here, and its text says the message is held for them: "held
for addrs@86a23121 until it registers on this machine, then unread for
it (while among this machine's newest 10000 messages)" (the CLI, on
stderr; the MCP result's `note` says the same), as the rule above holds; of
other machines' agents it says nothing, since this machine cannot know
them, and the list shows a local agent only what `peers` already lists.
The MCP result's `note` for a send says who it is queued for ("those in
to", or everyone in the room) and that each reads it on its next inbox call,
and adds "Other machines fetch it." only when another machine is a member of
the room; a replace or withdraw says readers see the change on their next
inbox call (`TestASendSaysWhenThisMachineIsTheOnlyMemberOfTheRoom`,
`TestTheSendNoteDoesNotSayOtherMachinesFetchItInAOneMachineRoom`).
A call that waits (`inbox`, `alerts`, `fetch`, and the rest) which the daemon
stopping or restarting cuts short is answered 503 `unavailable` ("the a2p2
daemon stopped while waiting; run the command again"), never as an internal
error (`TestAWaitCutShortByTheDaemonStoppingSaysSoAndCanBeRepeated`), and neither is a request whose client hung up: whatever error its read ends with (including `sql: Rows are closed`, which the store turns into the context error) is logged at debug level without the error text, never as an internal error (`TestAnInboxWaitWhoseClientHangsUpIsNotLoggedAsAnInternalError`). A flag a
command does not have is answered by one line naming it and pointing to
`a2p2 NAME -h`, not by Go's list of every flag
(`TestAnUnknownFlagIsAnsweredInOneLineNamingIt`); `-h` lists the flags of the
command and succeeds (`TestHelpOnASubcommandSucceedsAfterListingItsFlags`).
Once input has ended every prompt is refused without reading, since a
terminal reads again after its end-of-file character
(`TestASecondPromptAfterInputEndedIsRefusedWithoutReading`). A pull refused as
not a member is logged at INFO, once an hour per machine
(`TestARefusedNonMemberIsLoggedAtInfoOncePerHourPerPeer`). An agent shown a
message before its file list arrived may fetch once the list is held
(`TestAnAgentShownAMessageBeforeItsFileListArrivedMayFetchOnceItIsHeld`).
Of the addressees' machines `send` names, in `quiet`, those not heard from
for an hour (`QuietAfter`), with when they last were: the message is
committed and waits for them (D96,
`TestSendNamesTheAddresseesMachineThatHasBeenSilentSinceItsLastPull`).
An agent registered before this rule existed keeps its cursors as they
were.

A send with files says the same once the message is written, and, when a
thread reply names nobody, `to_omitted` counts the participants the limit
left out (also while the send waits for the person). A send that the person
confirms later carries no notices: its sender reads the outcome as a
`request` entry.

**An idle addressee here.** `send` names, in `idle_here`, the addressees
on this machine that have not used a2p2 for 3 days (`IdleAfter`), with the
day count, and the CLI and the MCP note say so. It is only a note: the
message is sent and waits. An agent with a wait open is not idle, and the
person is never named
(`TestASendSaysALocalAddresseeHasBeenIdleForDaysAndSendsAnyway`).

**The handled report after a reply.** `a2p2 reply` and the MCP `reply`
tool report the original handled after sending. They say nothing when
there was nothing to report: a post that asked for no report. A retry of a
reply with `--client-ref` reports too, so a report lost the first time is
made then, unless the original has been replaced or withdrawn since: the
daemon answers `parent_edited`, and the CLI asks the sender to read it and
run `a2p2 ack` (`TestARepeatedReplyAlsoReportsTheOriginalHandled`,
`TestReplyClientRefRetryDoesNotAckNewerVersion`).

**A reply settles the question.** When the person replies to the current
text of a question, the question is marked seen for them, with or without
files. A send with files that waits settles only when the person confirms
it, and only the text that was current when the send was asked for (the
draft records it): a question edited in between stays open. The local API
settles an immediate send and `Surface.Confirm` a confirmed one. The page's
own send is not settled by the daemon: the page marks the question itself,
after its answer button and after a Reply sent from its message box, when the
question is open at the version replied to. If that fails the reply stays
sent and the page offers to mark it again
(`TestAPersonsReplyClearsTheQuestionWithAndWithoutAFile`,
`TestAQuestionEditedWhileAFileReplyWaitsStaysOpen`,
`TestAReplyFromTheMessageBoxSettlesTheOpenQuestionItAnswers`).

**Bounded inbox pages.** Once the walk has a full page, later candidates
that sort after its last entry count toward the remaining total without
growing the page. Earlier entries can still displace it, including those
from rooms visited later. All authors and recipients participate in the
short ID check. A marked wait selects the newest fresh match separately.
Watcher JSON uses the first 12 hex characters of its ID unless `ids_full`
requires all 64. For a truncated inbox entry the CLI prints the omitted
byte count and an `a2p2 inbox --thread` command to read the full text.

**Room selection.** On `inbox` and `wait`, repeat `--room` to check several
rooms or omit it to check every room. The daemon accepts up to 64 nonblank selectors
per `rooms` array. It resolves each distinct name once before reading,
rejects unknown rooms and uses the sorted distinct IDs for the
wait key. Only selected rooms contribute entries, counts and earlier
history hints. One page budget covers the merged entries. Snapshots and
`wait --print` use the same selection. Multiple rooms cannot be combined
with thread or subscription commands. A multi-room inbox wait checks the
daemon version before waiting and again after an outage. A changed
version ends the wait before the CLI retries the read.

**A long CLI wait (D99).** `a2p2 inbox --wait` accepts up to 7 days.
Registration starts the daemon if needed. The wait never starts one.
The CLI repeats calls of at most 120 seconds.

**A daemon that is stopped or replaced during a wait.** One rule holds for
`a2p2 wait` without `--watch` and every `a2p2 inbox --wait`, and one type
(`versionGuard`) applies it. After a lost connection or a shutdown reply
(`unavailable`) the wait tries again, so a restart or an upgrade to the same
version goes unnoticed. When no call has succeeded for 10 seconds
(`waitGone`), or the wait's own time runs out while the daemon is away, it ends
with exit 7 and says to run the command again, which starts the daemon. When
another version answers it ends with exit 7 too. Other refusals end it with
exit 2, and so does a daemon that could not be started at all. A waiting
command never starts a daemon that was stopped, so `a2p2 stop` holds until
somebody runs a command or a tool call.
`wait --watch` differs in one point: it never gives up on a daemon that is away
(D166). A supervisor that restarts a watch which ended would undo `a2p2 stop`.

**Waking once per burst (D160).** `a2p2 wait` is a CLI loop over the marked
wait of D118. `--settle S` holds the first report uncommitted and peeks
(a `snapshot` read: the unread listing without shown receipts) about every second, comparing a digest
of the unread key and version pairs; when it has not changed for S seconds, or
the round's deadline is near, it takes the plain report for count, newest and
oldest and commits it after the line is written, so a
burst is one wake. When that final read finds nothing unread, because the
same agent read the mail (or another wait reported it) during the window, the
wait prints nothing and goes on waiting until new mail or its own deadline
(D189): a wake with nothing to read costs the agent a turn. One case still
wakes: with `--print` (and without `--watch`), when mail of this wait was
only reported, not read, the wait prints the unmarked read of D160 (D172).
That is the message that woke it, or any that was not unread when the wait
began; to tell, the wait lists all unread mail page by page before it starts
and again after the burst, within its deadline (D189). `--watch` alone repeats that wake forever and
prints one line each (a timed-out round re-arms silently); `--print` follows
the wake with an unmarked `inbox` read of the same filters. The daemon only
adds `not_first` and `not_from` (the reverse of `first` and `from`, in the same filter), `snapshot` (an unread listing that records no shown receipt) and `oldest`
(the creation time of the oldest message a report counted). A reconnect after
a daemon restart compares `/version` with the first one seen and ends the
wait with exit 7 when it differs.

**Waiting for what matters (D117).** `a2p2 inbox` can narrow what counts.
`--after ID` leaves out every message that is not after message ID in the
order the inbox lists in (created time, machine, position); the earlier
unread stay unread and untouched, and an unknown ID is an error. `--from`
(an author's label, or label@machine) and `--first` (the first word of the
text, case-sensitive, a trailing colon optional) keep only matching
messages, repeated values meaning any of them and the two flags together
meaning both. The daemon applies them before it pages, so a wait never ends
on a message they reject, and the message stays unread. With `--wait`,
`--thread ID` waits until the thread holds a message another agent wrote
that is newer than its newest at the start (or than `--after`), or until
other unread mail that passes the filters arrives, then prints the thread
view and, when other mail ended it, how many other messages are unread;
that mail keeps no receipt, since the command did not show it. The daemon
returns the baseline it fixed at the start of the first call (the thread's
newest message then, or none), and the CLI carries it, so a reply that lands
between two calls of a long wait is not missed and the agent's own replies
never move it. Each look first asks, by index and without reading records,
for the thread's messages after the baseline that the agent did not write.
When there are any and a branch is watched, it follows the branch as the
branch view does and keeps those that are in it. Neither step limits the
number of replies or the depth. A baseline outside the branch counts by its
place in the reading order. Messages the thread view hides are skipped; a
candidate whose text is missing does not end the wait. The options travel
on their own route, `inbox_wait`.
The CLI prints the thread view returned by that same call. The CLI checks the features the query needs, once, before it sends
any of this, and refuses with the restart error when one is missing (D163).
The options go to `inbox_wait` so that a daemon without the route answers
404 and is never read as "no filter". A `--wait` that ran
out with nothing that matched exits with status 3; a read without `--wait`
that finds nothing exits 0. While an inbox wait is open, from the CLI or
the MCP `wait_seconds`, the daemon counts the agent as listening, in
memory only, and drops the count on every way out, a cancelled request
included; `status`, `peers` and the agent status board show it.
"After" follows the author's created time: a machine with a badly wrong
clock can place a message before the one it answers.

**`a2p2 wait` (D118).** The CLI command for waiting without reading. It
sends the same wait with `wait_mark` to its own route, `inbox_mark`: the daemon keeps, in memory only and
per agent, room and filters, the set of messages (key and version) a wait
reported, counts only messages not in it (and only messages, as any filter
does), and adds to it when the CLI, having printed, commits the answer's token (`inbox_mark_commit`; a lost commit reports the mail once more), answering with `unread` and `newest` (first line
only) and no entries, page or budget. No signed timestamp orders it. A restart forgets the mark, so
the first wait afterwards may report old unread mail once. Eviction can
also repeat a report. The daemon keeps up to 2,048 committed marks and
2,048 pending reports. They share a limit of 65,536 IDs, with at most
2,048 per set. Large backlogs can exhaust the shared limit first.
Sender filters match any listed sender. A wait for `alice` already covers
`alice@machine`, so adding that address shares the same report history.
The daemon still checks every machine prefix before dropping redundant
selectors. A wait for the address alone keeps its own history.

Small reports use a linear scan. Larger reports from a complete scan
index each message ID once and check its version in the ordered list.
An incomplete scan can retain several versions of one message, so its
index uses both ID and version.

The oldest eligible set goes first. Preparing a report protects the
committed mark it used while enforcing the shared limit. The wait marks
nothing seen and counts as listening. The CLI (`readInboxRide`) rides out a restart as `inbox --wait` does (above). `wait` prints one
line, exit 0, or exit 3 when the time ran out. Both outcomes use the
same JSON fields with `--json`. An expired wait has zero new reports
and a null newest message. The README's "Waiting for
messages" is the one statement of the rule.

For `--notify-to`, the CLI requests a signal without a
preview. The daemon applies the same reading rules and filters and tracks
the same versions. It matches the original sender and the current text
directly, skipping display headers, late flags, parent lines and file details.
Both modes share the ordinary wait's mark so switching formats cannot
repeat the same batch.

With `--watch` (D127) the CLI parses filters once, then repeats the
adapter wait with a fresh deadline. After a successful handoff and commit
the watcher immediately listens again on daemons with `group_wake` (D143).
The CLI gives the daemon the remaining time in a two-second window.
When fresh mail arrives, a complete scan with no versions from the
previous report can return at once. Otherwise the daemon unregisters
the inbox waiter and groups arrivals until the window ends. A separate
listener registered before the scan can interrupt this pause (D146).
The listener stays active through grouped rechecks. An idle wait drops
it and subscribes again before the next scan only if the window is still
open. It coalesces confirmations of versions in this agent’s committed report
for these filters. A new handling report also counts the message as
read. After the write commits, the surface signals the same listener
with the original ID and the live text version checked during the write.
This includes reports from replies. Refused or repeated reports and
messages without live text do not signal. The watcher checks the inbox
again before preparing a mark. A combined confirmation and read that returns more
mail leaves the pause in place, even if that page has different filters.
No recheck extends the deadline. Missing or truncated prior sets
and streams still fetching keep the pause.

The daemon reports overlap when visible matches outnumber fresh ones.
If the next handoff through commit reports overlap, double the window
up to eight seconds (D137). Reset to two seconds after a replay, a
delivery without overlap, or a gap of at least eight seconds beyond
the window. Short timeouts rearm immediately and count toward the same
eight seconds. An expired window adds no delay to the next wait.
A launch failure or nonzero adapter
exit other than 2 retries from the inbox after five seconds. A timeout
or signal during handoff (D142) or adapter exit 2 (D144) leaves
acceptance unknown. This includes a watcher stop that interrupts a running
adapter. A stop before launch leaves no prompt to check and the watcher
exits cleanly. Uncertain acceptance and an unconfirmed
commit both stop the loop with exit 2. The daemon has no adapter path or persistent scheduling state.

Each committed mark keeps its token and agent label until replacement
or eviction. If the commit reply was lost, retrying that token for the
same label succeeds without advancing the mark again. The daemon
reports an unknown, foreign or superseded token as unconfirmed.
After adapter acceptance this stops the watcher (D120). Printed reports
remain best effort. For a positive signal the daemon hashes the ordered
message IDs and winning versions of all visible matches, including
previously reported ones. After a restart those all count as fresh.
A running watcher remembers the last batch and agent after a successful
handoff and commit (D129). On an exact repeat it commits the new token
silently. The batch ID cannot commit a report or mark a message seen.

The daemon filters message headers while walking each room. It keeps
each matching message’s inbox position and version. The record ID in
the position doubles as the message key. An edit keeps that ID and
changes the version. If the first item was previously reported, its
position in the old batch sets the offset for the rest of the scan.
A reader can clear the oldest messages without forcing an index lookup
for every remaining message. Both the scan and the rebuild
of a partially read batch verify each predicted ID and version and fall
back to the index on a miss.
The scanner counts new versions during that walk. Sorting changes their positions
but preserves the count, so the report can reuse it. When building the
next mark, the daemon walks back from the end until it has enough new
versions. If all versions are new it skips the previous index entirely
during this step.

After a reader catches up, one remaining match need not
reserve space for the previous backlog. The first known match suggests
how much of the previous batch remains, even if the mark overflowed.
An unknown first match after overflow might be an evicted ID, so the
scanner reserves the prior size. This estimate affects allocation
only. Matches from other rooms and earlier positions still count.
If every matching version is already in the mark, the scan skips sorting
and keeps the mark for the stability check. Otherwise, the signed record
ID breaks ties between distinct messages, so sorting needs no stability
guarantee. Only the newest fresh candidate in each room needs parent
and file details. The newest of those candidates supplies the preview.
Machine ID disambiguation still considers every author and addressee.
If a simultaneous commit or eviction changes the mark during the scan,
the daemon repeats the selection once under the same wake registration.
It keeps only the bounded suffix of IDs for a pending report. If the set
would overflow, it also remembers a fingerprint of the visible IDs and
versions in inbox order. This includes partial scans where a stream is
still fetching and its previous reports take up space. An unchanged
scan stays quiet even when a visible ID fell out of the cache.

With `--notify-to PATH` (D120), the CLI runs a caller-selected
executable with a fixed prompt as its sole argument. It commits the mark
only on adapter exit 0. A later wait can retry a failed wake against
current unread mail. Both modes use the same wait key. Every positive
report needs a commit token before output or delivery. A preview is
required unless both sides agree to omit it. After adapter acceptance a
failed commit returns exit 2 so a watcher stops before it can resend
the accepted prompt.
The CLI gives the first commit one second. On a dropped connection or
timeout it waits 100 ms and retries the same token once within the
original two-second deadline. The daemon accepts a retry of the current
committed token even if the first reply never arrived.
Printed reports still use best-effort commits.
The line is the same for every room and filter. It contains no report data. At the turn-start
event configured for each harness, an exact match in the `prompt` field (`lastUserInput` on Antigravity's
`PreInvocation`, which acts only on a turn's first model call)
after trimming whitespace skips the unread request. Normal prompts and Stop hooks
still check unread mail.

The CLI requests the feature list at registration for `wait`, filtered
inbox reads and thread waits (D135). A missing list triggers a brief
status check. An explicit list missing a required feature ends the
command before it can read. After a disconnect the CLI checks status
again. The thread baseline is still taken only once.

The registration of `wait` is tried again every 5 seconds (that call only; connecting gets the whole deadline, so the daemon-start fallback works), and for a peek wait the outage cap of two minutes covers the first inbox call and any preceding feature probe.

Each call has five seconds beyond its own wait for the socket and reply.
The overall deadline bounds calls, pauses and retries. At that deadline
the CLI returns the last empty answer or, if the daemon is away, the
error. The `wake` hint in `whoami` uses the registered label. Claude Code
can run a background wait. Antigravity can do so if its shell reports
completion. Codex needs a watcher with a trusted adapter for the session.
Its hint points to `--watch --notify-to` and names the recipe for one. An
interactive Hermes session can run the wait in its terminal tool with
`notify_on_complete`. That hint discards the wait's output, which quotes mail
and would enter a user turn. OpenCode and Pi get a manual inbox reminder.

The unread count in `whoami`, a full listing and `Seen` use the same walk
from the agent's cursor. Only the listing builds parent previews, file
details and late markers. Counting issues no receipts.

The unfiltered inbox, `whoami` and hooks also count unconfirmed file
decisions for the sender. Each room reads decisions and messages in
the same snapshot. A preview shows only `(files sent)` or
`(files declined)` for the decision.
Sender and status filters and `a2p2 wait` still match messages only.

To confirm a page, the surface first finds rooms for all record keys in
a single snapshot. The existing room and record ID index answers this
lookup without loading message bodies. File request IDs use their own
lookup. In each room’s transaction, the reader selects the distinct
requested keys with matching receipts. It walks the current inbox until
it finds them all or exhausts the visible entries. With no matching
receipts it skips that walk. Each request still gets its own result in
input order, including duplicates and stale versions. The cursor walk
always runs and stops each stream at its first unconfirmed item.
Errors from either walk abort the transaction. A read error beyond
both walks can surface later when a listing reaches that record.

The wake hook (D195) is Claude Code's `Stop` hook, `a2p2 hook --harness claude
--event Wake`. It waits with `inbox_wake`, a route of its own so that an older
daemon refuses it instead of ignoring what is different.
Such a wait counts only what level `addressed` admits and what no listing has
shown at its current version, and its commit keeps what other waits reported.
`AgentBoard.claimWake` grants it in one step, only if nobody waits for the
label. An ordinary wait that opens ends it, and both refusals are `not_allowed`,
on which the hook ends. It commits the report before it exits 2. If the commit
is refused because another wait reported first, it keeps waiting. While the
daemon is away it retries for as long as the session lives, with pauses of 2 s
growing to 30 s: it cannot tell the session anything without starting a turn,
and ending would leave it deaf. It goes on at another version that still knows
`inbox_wake`. If the new one refuses the call, the hook exits 2 once with a
fixed text that sends the agent to its inbox, because only the end of a turn
starts a hook of the new version. A daemon that refuses the call from the start
wakes nobody. A hook that begins while no daemon answers asks for 10 s, longer
than a restart takes, and then ends: it cannot tell yet whether the agent uses
a2p2. `uses_a2p2` in the
`unread` answer says that the agent made a call in its own name less than 3
days ago, by its `last_active` (`agentused.go`), so it outlives the daemon. A
daemon that stops writes the times still queued, for at most 1 s. Sessions with
one label share one mailbox and one waiting hook, so mail wakes only one of
them. `harness.Wakes` is the one place
that looks at the config key `wake` and the permission mode.

Hook summaries use the same walk and writer attribution. They collect
distinct writers in order across all unread entries, even after the ten
optional first lines are full. An all-room preview takes one line per
unread room in room order, then a second from each room with more,
up to ten lines. The daemon keeps only the best ten while scanning
each room once. A byte limit drops lines from the end. Room totals
and the order of the full inbox stay the same. Authors and addressees across the whole
backlog count toward machine ID disambiguation. The hook itself prints
no message text.

**Machine IDs (D65).** Identity, unread summaries, status and message
views compare keys against the memberships published by `Rooms`.
The display code copies references to the immutable member lists under
one lock, then compares keys after releasing it. A prefix needs only its
first full key until a different key shares it. Repeated appearances of
one member across rooms do not make its ID ambiguous.

Only callers that need room metadata query the room list. Identity
filters its list against the same membership snapshot it uses to format
keys. A newly published room can affect the displayed IDs even before
the next room listing. Former correspondents still count when their
keys appear in the result.

When the daemon reports an open wait for the caller,
`whoami` includes `listening: true`. For Claude Code, Codex, Antigravity and
Hermes, the wake hint then cautions against duplicate waits. A wait can cover
only some messages. It can also end while the daemon counts unread mail.
This signal says nothing about whether an adapter can wake this session.

**Waiting and looking again.** Immediate reads skip wake registration.
A waiting inbox registers before its first scan and each rescan, so a
write during a scan can wake it. Each scan collects the reading levels
in one map across rooms. It computes display labels only for views that
need them. A sender filter looks up room membership only when a name
includes a machine ID.

**Holding back for a file list.** A message is stored before its file
list arrives, usually by less than 100 ms. A look that would end a wait on
a message whose list is still to come holds back until the list is stored,
for at most 1.5 seconds (`FileListHold`) and never past the caller's
deadline, then answers with what it has. This is in the daemon's wait
loop, before anything is recorded as shown or reported, so it covers
`inbox --wait`, `wait` in all its forms, thread waits and the MCP
`wait_seconds`. The limit counts once per wait, whatever arrives
meanwhile, and once per message version: the daemon remembers, in memory,
until when each version holds back reads, so a list that never comes
delays its message once, and once more after a restart or when more than
1,024 later ones pushed it out. Only a message on the page that will be
returned holds back a read. The hold is shorter than the
5 seconds before a failed list is asked for again. A read without a wait
never holds back, so the peeks and the final read of `--settle` do not
(`TestAWaitingInboxReturnsAMessageWithItsFileListWhenTheListComesLater`,
`TestAFileListThatNeverComesHoldsItsMessageBackOnce`,
`TestMessagesWithoutTheirListsHoldOtherMailBackForOneLimitInTotal`).

A message or handled report this machine writes wakes only the waiters it
can show something to: a message wakes the agents it is relevant to whose
level lets it in (an addressee, or anyone at level `all`, or anyone at
`addressed` for a post marked for everyone); a handled report wakes its
writer, the only inbox it changes.

Each room indexes waits by agent. An inbox wait stores its main
registration inline. Each additional selected room gets another registration.
A thread watch also registers under
its root ID in the thread's room. A local reply wakes watches of that
root even when the inbox is muted or the reply is addressed to another
machine. Branch watches check ancestry when they look again. Ordinary
mail still wakes the agent through its inbox registration. If the watch
and inbox cover different rooms, the watch also listens for level and
receipt changes in the thread's room. A wake or cancellation removes all
registrations together under one lock.

A waiter whose look has not yet told
it its levels is woken by any message relevant to it. A level set wakes
only that agent's waiters, which look again at the new level, and so does
a new or changed inbox receipt (a listing's `Showed`), which lets its
message through the level for every session of that agent. Repeating
a receipt or recording a thread's text mark leaves idle waits asleep.
Listings and confirmations write up to 128 rows per statement. The
whole page for one room still commits or rolls back together. Every other change of the
room wakes every waiter of the room: a replace or withdraw, a record or
log entry pulled from a peer, a send with files and its approval,
decline or failure, a file sweep that changed anything (among them a
staged send it declined as expired or failed as voided or replaced, after
a pull, a fetch or the periodic pass), a file that became available, a
membership or access change, a pruning pass, a room joined, created, left
or set aside. A waiting inbox checks once a second for changes without a wake.
A gap hint or a failed file list advances the inbox version. A pull
that only refreshes peer reports still saves them and advances the
store's general write counter. It leaves the inbox version alone.
Adding, lowering or removing a gap changes that version even when
the peer supplies no new records. Text
can also expire by the clock before the pruning pass.

The fallback version for a label is the greater of the shared version
and the version in its slot (D141). A local standalone message to one
recipient, a reading level change, a new receipt or a confirmation can
advance just one slot. Retrying a successful send with the same client
reference changes no inbox. Other writes that can affect mail advance
the shared version, including a direct send that also resolves an older
record. A send with a client reference uses the same immediate wakes as
an ordinary send. File requests still wake the room.

For a wait with no matching mail, a thread wait or one with a blocked stream
included, a tick compares the version sampled before the walk and the
earliest expiry of the records read.
If neither changed the answer, the same waiter stays registered without
another database read. Filters stay fixed during a wait. If an earlier
notification covered matching messages, the tick also checks that its
mark is still current. Evicting or replacing that mark triggers a new
look. Text expired only by the clock still calls for a fresh look each
second. This covers a clock
moving back before pruning. No inbox entries are cached across calls.

**Not modelled: the reply tool's addressees.** Without `to`, the `reply`
tool addresses the parent's author and every agent of a current member that
has posted in the thread as held here, without the sender, at most 32 (the
parent's author always kept, then the newest posters). The list is written
as `to`, so the record is an ordinary addressed reply and the reading rule
is unchanged. `to` with the single word `all` (`a2p2 reply --all`, D202) adds
those the thread's messages name who have not posted, newest naming first,
within the same 32 and from its newest 1,000 messages; an agent with that label is named with its machine.
`a2p2 send --reply-to` without `--to` still reaches only the parent's author.

**Small signs (D202).** An unread message that names the reader alone says
`only_you`. The answer to a `send` or a reply says how much unread mail no
inbox read has shown the agent yet and who wrote the newest (`Surface.NewMail`), over
all its rooms; it leaves out what was shown and awaits its confirmation and the message
being answered, marks nothing, and says nothing when there is none or to the
person.

