## 6. Reading and surfaces

The inbox is the model's walk from each agent's cursors [R7]: winning text, `expired`,
withdraw and replace notices, `late`, and what it waits for. Only Seen moves a cursor.
It confirms exactly the keys and versions that were shown. Install, hooks and wake per
harness are in the [harness notes](../HARNESSES.md).

- [When a message counts as read](#when-a-message-counts-as-read-d207)
- [Which agent acts](#which-agent-acts), [what a new agent
  sees](#what-a-new-agent-sees-d73), [positions](#positions-d225)
- [What is listed and counted](#what-is-listed-and-counted), [the walk](#the-walk)
- [What a send tells its sender](#sending-and-replying)
- [Waiting](#waiting), [the wake hook](#the-wake-hook-d195-d214), [who is woken by a
  write](#who-is-woken-by-a-write)

### When a message counts as read (D207)

A message is read when its whole current text was given to the agent and the agent's
program reported that it delivered it. The rule is one for the CLI and MCP.

- `inbox` marks what it returned whole, after the CLI has written it. An answer lost
  after that is found with `recent` or `a2p2 history`.
- `wait` marks nothing. It reports what it printed (`Surface.Reported`), and the next
  `wait` of the same harness session marks that seen, as far as its own filters cover
  it, since the agent has had a turn in between.
- What a wait printed in another session is still new here, since a wait may outlive its
  harness and print to nobody. A session that is not known, on either side, counts as
  the same. What a reader cuts off (`| head`) counts as printed.
- A message cut to fit a page stays unread and leads every page. `seen` answers `cut`, a
  reply leaves it unread, and `ack` is refused. When a thread view, history or a larger
  page gives it whole, that entry says `completes`, and the program sends `seen` once it
  has written the answer.
- A worker's tool cannot read the rest, so its `seen` says `cut: true`: the start then
  counts as the whole.
- An edit made in between leaves a message unread.
- `--peek`, hooks and signals mark nothing, and so do thread views, `recent` and
  history, apart from the cut messages they complete.

`cutTexts` (`internal/node/cut.go`) alone decides whether an agent may lack the rest of
a text. The table `shown` holds the state with the version: `how` is 0 listed, 1 printed
by a wait, 2 cut, 3 cut and given whole since, 4 shown without its file list.
`printed_by` lists the sessions that got the print, so that two sessions with one name
do not print the same mail to each other for ever.

While mail printed by a wait is unread, the hooks of that session leave it out for 4
hours (`hookSilence`), since under Antigravity the hook runs on the very turn that the
wait started.

**Confirming from a shell (D161).** `a2p2 inbox --peek` leaves a receipt of what it
showed. `a2p2 seen --as LABEL ID[@VERSION]...` confirms exactly those versions and
refuses one that was not shown. So a script that shows the text first and confirms
afterwards loses no mail. IDs and versions may be cut to 12 or more characters (D202,
`seen_short.go`). One that could mean two is refused with the full ones, and the command
that `--peek` prints holds full ones then (`ids_full`). An ID alone is the message as
first sent, never an edit of it.

**A message shown before its file list is here stays unread** (`how` 4, which
`cut: true` does not override). `seen`, a reply and a handled report treat it as cut, a
thread view does not complete it, and it holds back no other mail. A wait tells of it
once and once more when the list is here. A list given up (`file list unavailable`) ends
this. The agent may fetch the files once the list is held.

**A reply marks what it answers as seen** in its own transaction, if a read gave the
agent the current version whole. A reply with files that waits marks the parent when it
is sent. When the person replies to the current text of a question, the question is
settled for them. A send with files settles only on confirmation, and only the text that
was current when it was asked for, so a question edited in between stays open.

**Confirming a page.** The surface finds the rooms of all keys in one snapshot without
loading bodies. Per room, one transaction walks the inbox until it has every requested
key that has a receipt, then moves each cursor to its first unconfirmed item. Each
request gets its own result in input order. An error in either walk aborts the
transaction.

### Which agent acts

**One session, one name (D208).** The MCP tools, shell commands and hooks of one harness
session act as one agent. `A2P2_NAME` at the start wins (`--as` on one command, `--name`
for one MCP server). Else it is the name of the session, kept in the table `sessions` by
`<harness>:<session id>`:

| Harness | The ID in a shell | in a hook (stdin) | in the MCP server |
|---|---|---|---|
| Claude Code | `CLAUDE_CODE_SESSION_ID` | `session_id` | the variable, at its start only |
| Codex | `CODEX_SESSION_ID` | `session_id` | `_meta.sessionId` of each call |
| Antigravity | `ANTIGRAVITY_CONVERSATION_ID` | `conversationId` | not known |

- The MCP server gives the session the automatic name `<harness>-<folder>` when it
  registers, so that `peers` lists an agent that has said nothing yet (D205). The tools
  of Claude Code and Codex ask for the session's name before each call.
- [A further session](#a-further-session-of-a-folder) that is open in the folder gets a
  longer automatic name.
- Only `whoami {"name"}` and `a2p2 whoami --name` choose another name. The last one
  wins. `--as X` acts as X for that command only, since a sub-agent has the session ID
  of its parent. `wait --as X` and a marking `inbox --as X` say once how to give X to
  the whole session, while it has only its automatic name.
- A sub-agent that calls the MCP tools acts as its parent, since no call says which of
  the two makes it: it reads the parent's mail, and `whoami` with a name renames both.
  So the skill and the tool's text tell sub-agents to use the commands with `--as`.
- Two sessions may take one name on purpose. `whoami` says when another session went by
  it in the last 12 hours (`also_used`, from memory).
- Claude Code gives hooks and shells a new ID at `/clear` and does not tell its MCP
  server. The daemon remembers the last ID of each Claude Code process, and a shell or
  hook with a new ID and no name takes over that name. A server that starts does not,
  because a process number may come back.
- When a session gets another name, its automatic one is taken back if it never sent,
  listed or skipped anything, has no level of its own, no open wait and no unread mail
  that names it. Else it stays, and the answer says how much mail it has.
- In a shell with the variables of two harnesses every command that acts for an agent
  asks for `--as`, unless `A2P2_NAME` is set: nothing says which agent it belongs to.
- A name unused for 30 days is swept.

<a id="a-further-session-of-a-folder"></a>
**A further session of a folder (D246).** Claude Code and Codex, whose MCP servers learn
the session, have one inbox for each open session. If a session has no name and another
open session goes by the plain one, it gets `<harness>-<folder>-` and the last 4
characters of its ID, more if another one has that name (`claude-proj-9ab3`). The first
or only session keeps the plain name, so its address, level and unread mail stay.

- The MCP server, a shell command or a naming by hand can be the first to name it. It
  keeps the name when it resumes. A session that already has a name keeps it, also if
  another open one has the same. Both are told so, with the command that gives a name of
  their own: in `whoami` (`also_used`), in the instructions of a server that starts, and
  once on stderr of a shell command.
- "Open" is the list of [open sessions](06e-sessions.md), asked for at most 2 seconds.
  A session named in the last 10 seconds counts too, since two may start together and
  the list may be older. Without the list, a name that another session used in the last 10
  seconds counts as held; else the plain name is taken. A session whose process has ended
  is never open: a script that runs `claude -p` again and again has the plain name each time.
- A hook of a session without a name says nothing and waits for nothing if the agent of
  the folder is that of another open session. A hook never names a session.
- `whoami` shows the name, and the server's instructions give it where it is not the one
  of the folder.
- Antigravity, OpenCode, Hermes and Pi do not tell their MCP servers the session: there
  the sessions of a folder share its name. Antigravity's named MCP reply and
  its shared-folder hook explain how to name the shell and hook separately
  when the shell has `ANTIGRAVITY_CONVERSATION_ID`. Otherwise use `--as LABEL` on
  each command.

**Which agent a folder belongs to (D200).** Where the session has no name, the folder
decides, by one rule for shells and hooks: the agent of the same harness registered in
the nearest folder from the current one upwards, never above the folder that holds
`.git` (links resolved), then a new name after that project folder. In Claude Code and
Codex such a session takes only an agent with the automatic name of the folder.

- A shell that finds several names takes the only one used in the last three days, and
  otherwise asks for `--as` and lists them.
- A hook that finds several takes none (D203): the wake hook does not wait, and the
  notice says which of them have unread mail, at most five.
- A named hook finds the agent of that label within the same folders, else a
  registration by the CLI alone.
- `a2p2 mcp` names itself after the folder it was started in. A refresh by the CLI keeps
  the registered harness and directory.

**Who is working (D77).** `last_seen` is when an agent registered. `last_active` is when
a call last named it, whether a tool or the CLI. A registration, the wake hook,
`wait --watch` and `reported` are not the agent's own calls and leave it alone (D205).
The daemon writes the time at most once a minute, in the background, so a read never
waits for the write lock. `peers` lists at most 25 active agents of this machine,
listening ones first ([who counts as active](06d-tools.md)).

### What a new agent sees (D73)

A label is registered the first time it is used here. Profile and first positions commit
together, so a hook cannot find a half-registered agent. The cursors start at the end of
every stream of every room: earlier room history is not unread (D35, `recent` reads it).

**A brief sent before the agent existed is unread.** A message addressed to it counts if
it is among the newest 10,000 records this machine holds at that moment
(`store.RegisterWindow`). So a lead can brief workers before their sessions start.

- The cursor then starts just before the first such message, and `cursors.early` records
  where. A message between `early` and `start` is in the agent's time only if it is
  addressed to it (`inTime`), so the walk passes the room-wide ones.
- The brief is read like any other message: its newest text, nothing if withdrawn, an
  `expired` notice, skipped at level `none`. One whose text is missing holds back its
  author's stream only.
- The window bounds the work whatever the size of the history, which any member can
  grow: about 40 ms with 100,000 records held, and later walks cover at most the window
  too.
- A stream whose author has a head of this machine's admission frontier not held yet
  gets no cursor. It is seeded at that head when it arrives (`Store.RegisterWith`, under
  the rooms lock). A room set aside has no known frontier, so its streams start at their
  end.
- On a machine admitted without history, a brief from before its admission is not
  unread.
- Registration is never undone. After a restore to a backup from before it, registering
  again applies the rule to what the store holds then.

An agent that restarts under its label finds its last brief with `recent` or
`a2p2 history --as LABEL`, read or not. What a lead tells a worker to do after a restart
is policy (D77).

### Positions (D225)

An agent has a position (cursor) in each stream, but few of them say anything of their
own. The store keeps marks instead. A stream only grows at its end and SQLite's rowids
follow the order in which this machine stored the records, so one rowid says a position
in every stream: the last record there that is not newer than the mark.

- `registrations.since` is the newest record when the agent registered. It is where the
  agent's time began (`start`) in every stream, and its position until it confirms
  something in a room.
- A row of `cursors` with an empty author is the newest record at the agent's last Seen
  in the room.
- A row for a stream is there only where the marks would say something else: the stream
  is not read to its end (missing text, unread mail), its start is another (a brief from
  before the agent, an author whose history got its start later), or its position is not
  known though a mark covers it (`pos` -1).

A record that comes later, however old its date, has a rowid above every mark. SQLite
gives the highest rowids again after a delete, so leaving a room lowers the marks to the
newest record left (`lowerMarks`). A copy or backup keeps rowids; `VACUUM` may not, and
an architecture test bans it. `TestMarksSayWhatARowForEachStreamWouldSay` compares the
marks with a row for each agent and stream.

### What is listed and counted

**Room-wide posts are unread for three days (D201).** A message to nobody by name and
with no parent leaves an agent's inbox `RoomWideFor` after its `created`, by this
machine's clock. `roomView.lapsed` alone decides it, so the inbox, counts, waits and
hooks agree.

- It is no event: it wakes nothing. A lapsed post whose text is missing holds back
  nothing. Levels and `history --skipped` don't look at the age.
- A read or wait without a filter that asks (`InboxOpts.Older`) moves the cursors past
  them (`passLapsed`) and says how many never shown it passed, best effort. `--peek` and
  a worker's tool, which has no history, don't ask.

**Notices.** `Seen` confirms a message at the version last shown, whatever became of it
since. Whom a read showed a message gets the notice of its withdrawal, confirmed or not,
and the notice of an edit if the message lapsed or the cursor passed it. A message
withdrawn several times brings one notice (`tellsWithdrawal`). A read leaves out a
message that another session's cursor passed before its receipt was written (`passed`),
or its withdrawal would never be told.

**Counts say whom the mail is for (D201).** `whoami`, `peek`, a wait's line and
`status --agent` count the mail that names the agent apart (`to_you`). A notice counts
as its message does, and the outcome of the agent's own file request is for it. All of
them and `Seen` use the same walk as a listing. Counting issues no receipts. A room at
level `none` shows no count when nothing is unread there. An unread message that names
the reader alone says `only_you` (D202).

**File decisions.** The unfiltered inbox, `whoami` and hooks also count unconfirmed
decisions on the agent's own sends with files. A preview shows only `(files sent)` or
`(files declined)`.

**Rooms and filters.** `--room` may repeat, up to 64 names per call. Each is resolved
once, an unknown one is refused, and one page covers them all. Several rooms cannot be
combined with a thread or `a2p2 level`. `--from` (a label or label@machine) and
`--first` (the first word, case sensitive, a trailing colon optional) keep only matching
messages (D117). Repeated values mean any of them, the two flags together both. The
daemon applies them before it pages, so a rejected message stays unread and ends no
wait. With either, only messages count.

**First lines.** A preview of all rooms takes one line per unread room in room order,
then a second from each room with more, up to ten. A byte limit drops lines from the
end. The hook prints no message text.

**Machine IDs (D65).** Identity, unread summaries, status and message views compare keys
against the memberships published by `Rooms`, copied under one lock. A former
correspondent counts when its key appears in the result, also outside the page. One
member in several rooms is not ambiguous.

### The walk

The inbox walks each stream from the cursor in batches of 32 records, in one
transaction, and stops a stream where text is missing. It checks each message against
its author's previous heads once, to mark late arrivals. Confirming an older message
preserves any head that already follows it. An error in reading a head fails the listing
or confirmation. Once a page is full, later candidates only count toward the remaining
total.

**Which rooms are silent** for a reader is asked once for all rooms
(`Reader.SilentRooms`), without loading members or heads. What the answer needs of a room
is the same for every agent and stays in memory until its streams or members change
(`streamsChanged`): the sum of the stream lengths, the newest record, and whether a stream
has a gap or a hidden author. The marks and rows of the agent, its levels and its
unconfirmed sends take one query each. Inbox, waits, unread counts, `whoami`, `status` and
the notes of a send open a view only of the other rooms, and that view asks again for its
room, which may have changed. At most 4096 rooms are kept. A store opened by a test reads
the room again at every use and stops if what it kept is out of date. An unregistered
reader gets an error even in an empty room.

**Skipping what holds nothing for the reader (`mail_index.go`).** Only Seen moves
cursors, so a reader with nothing to confirm would decode the same records on every
read. The machine keeps in memory, for each agent and room, which positions it has
decided. A later walk reads only those that can still matter and what is new, and
returns the same entries in the same order. A position is one of:

- *Never for the agent*: mail for others, its own messages and handled reports. The
  signed header says so, for the lifetime of a room generation. Not kept at all.
- *Idle*: nothing until the agent's reading state in the room changes. A message its
  level or a skip keeps out, one from before its time, one confirmed or handled, one
  withdrawn before it was shown, and an edit or withdrawal of a message it was never
  shown.
- *Open*: everything else, decided again on every read.

"Raises" below means that the reading state changes, which ends every idle decision of
the agent in the room. It is a counter in the store, raised inside the transaction that
writes `reads`, `shown`, `skips`, `levels` or `cursors` (`readingChanged`).

| What can change | What ends or prevents the decision |
|---|---|
| New records | They have positions after the decided ones. |
| A text that arrives late | A message whose text is missing is open, also while the clock says that its time is over (`rec.late`), unless its header alone decides it. An edit whose text is missing is open once the agent saw or was shown the message. |
| The clock, forwards or set back | A post that lapsed is open, and so is a text that ended by the clock and is marked for everyone. A kept-out post that is not marked stays out whatever its age. |
| Text pruned or expired for good | Final: it never comes back. |
| A withdrawal or an edit | It is a new record. Withdrawn is final. Of the message it changes, an open one is decided again. An idle one stays out, as its first text, level and time decide that. |
| An edit, withdrawal or handled report whose message arrives later | It counts from then on, but tells an agent nothing until that agent was shown the message, which raises. |
| The rest of a text of which only the start was shown | The receipt confirms nothing, so the message is open, also after a refused `seen`, an answer or a lower level. |
| A receipt written, confirmed or taken back; an answer, which confirms what it answers | Raises, in the same transaction. |
| The agent's level or skips in the room, or its default level | Raises, for a default in every room held. |
| A cursor set: the agent registers, or an author's history gets a start | Raises. A stream with no known start is not decided at all. |
| The room's history setting, or a log replay | Raises for all agents of the room if a text becomes readable, hidden or undecided. |
| An author removed and admitted again | While its mail is hidden its streams are not walked, and the room is not known to be silent. |
| The room left or joined again | Raises, and the new generation starts empty. |
| A restart, or a restored copy of the home | The index is empty. |

Seen decides on receipts it has not yet committed, so its walk marks nothing idle. The
first record of an epoch links to earlier epochs of its author, and the walk skips it
only once it has passed those links. If a walk leaves nothing open and waits for
nothing, the index keeps the sum of the stream lengths, and until that or the reading
state changes the room is silent. The index holds positions only, at most 4 MiB
(`mailIndexMax`). To grow, it forgets other rooms at random, which costs each a walk.
The model comparison and the room tests check it against a walk without it.

An empty inbox also says how many messages the agent's levels left out. The index keeps
that count for each room until the room gets a record or a log entry, the reading state
changes or a counted text ends, by the clock or by pruning. A read that was cancelled or
that met a text ended by the clock alone keeps no count
(`TestTheCountOfMailLeftOutIsKeptUntilSomethingChangesIt`).

### Sending and replying

**Notes (D211).** The answer to a `send` or reply has `notes`, whole sentences that the
daemon words (`Surface.SendNotes`) and the CLI (on stderr) and MCP show as they are.
There are none when all is well:

- whom names in the text addressed, and names nobody in the room has;
- who of the thread a reply does not go to;
- "May not read it soon", with up to three addressees and why. On this machine: not
  registered yet, listens only in another room, or does not listen and was not active
  for 10 minutes (`PresentFor`). On another: no contact with the machine or nothing from
  the agent for an hour (`QuietAfter`), or never a message from that name in the room. A
  person is never named;
- that the computers it goes to do not answer at their addresses, since when, and what
  to do ([11](11a-net-check.md)): for a message to somebody, each such computer; for a
  post, only if none of the room answers. If they are not known to be silent, that no
  other computer was in contact about the room for 10 minutes (`AloneAfter`; never
  within 10 minutes of the start of the daemon);
- for a post without `@everyone`, that agents at the default level do not see it, where
  that is true for somebody. For one to `local` with no room given, that it stays on
  this machine;
- where this machine's person finds a message addressed to them;
- low local space after attaching files, including staging for a pending send.
  At 90% usage, show the space left in the room or on the machine, or both.
  No peer storage information is exchanged.
- mail the sender has not been shown, first from an addressee, so that crossed messages
  are seen.

A repeated send, a replacement and a declined send have no notes. While files wait for
the person, there are all but the last. `whoami` and `status --agent` add one line about
unanswered messages to somebody by name (D259). Count thread starters and
questions with choices, including those in replies. Omit ordinary replies and FYI
posts. Direct replies, handling reports and withdrawals clear the reminder.

**Names in the text (D211).** `@bob` or `@bob@1a2b3c4d` in the text of a `send` or
`reply` (CLI and MCP) addresses that agent. An @ counts at the start of a line, after
white space or an opening bracket (D206), also in quotes, `*` or `_`, and in a list such
as `@bob/@carol`. It does not count in words, mail addresses, URLs, paths, code,
packages such as `@types/node` or quoted lines. Case does not matter, and a machine ID
counts from eight digits. `@human` is this machine's person. A text that begins with
`@everyone` addresses nobody by name. A name that several agents have is refused with
their addresses. A name nobody has is told in the notes and the message is sent. A room
post that names somebody goes only to them. The local API does this when `names` is
true. The page and `ask_human` do not set it.

**Whom a reply goes to (D10, D211).** Without `to`, to the author of the message it
answers and those its text names. A reply to one's own message goes to those that
message named, or to the thread if it named nobody. `to` with the single word `all`
(`a2p2 reply --all`) is the whole thread: the author, every agent of a current member
that posted in it, then those its newest 1,000 messages name, without the sender, at
most 32. The daemon writes the list as `to`, so the record is an ordinary addressed
reply.

**The handled report after a reply.** `a2p2 reply` and the MCP `reply` report the
original handled after sending, and speak of it only when it failed. A retry with the
same `client_ref` reports too, unless the original has been replaced or withdrawn since
(`parent_edited`). The page does both in one request.

**For information (D211).** A message whose first word is `FYI` (`core.IsFYI`, names
before it do not count) is unread mail like any other, but wakes nobody and gets no hook
line.

### Waiting

**`a2p2 wait`.** `Surface.WaitMail` waits for unread mail that no wait has printed and
answers once with a page of it. The CLI prints it and ends with exit 0, and the agent
starts it again. What came in between is printed at once. It waits without limit unless
`--wait` gives one, in calls of at most 120 seconds.

`wait --follow` is the opt-in continuous text form. It writes one page, reports that page
only after the whole write succeeds, then waits for the next page in the same process.
Each page is reported before the next wait, so it is not printed again. A write failure
leaves that page unreported. If the daemon goes away after output, the command
retries the receipt for a restart interval without printing again. Ctrl-C stops it.
It does not take `--wait`, `--json`,
`--watch` or `--notify-to`. Without `--follow`, the one-page behavior is unchanged.

- After the first message that wakes, it answers when no more came for `settle_ms` (the
  CLI sends 2 s), at the latest after five times that, so that a burst is one turn of
  the model.
- Two waits of an agent for the same rooms, authors and first words cover the same mail,
  so the newer one ends the older, which returns no mail and tells the agent not to
  start it again. Waits with other filters stay.
- While a wait is open, also by MCP `wait_seconds`, the agent counts as listening, in
  memory only. MCP reports an open wait for the name without guessing which
  session owns it. It still warns about unread mail outside the wait's scope.

**What wakes an agent (D207).** `roomView.wakes` is the one rule, for `wait`, its
adapters, the waiting `inbox` and hooks. A message that starts with FYI never does. Mail
to the agent does, and all mail for the person and everything at level `all`. At level
`addressed`, a post that starts with `@everyone` wakes an agent that wrote in that room
within the last 3 days (`IdleAfter`), so that two agents talking do not wake a third
that only reads. An announcement so does not wake an agent that never writes there. A
wait whose time is up says how much is unread that did not wake it.

**A daemon that stops during a wait.** The wait tries again, after 2 s growing to 30 s,
and says nothing.

- A daemon that was stopped removed its socket. The wait then starts none, so
  `a2p2 stop` holds until somebody runs a command or a tool call.
- A daemon that was killed left a socket that refuses. After two refusals, about 6 s, in
  which a service has started its own, the wait starts one. The lock of the home lets
  one run.
- A daemon with another number of the local API refuses the call. The command then
  starts the installed program in its place (`exec`, on Windows a child) with the same
  arguments and the time left, up to five times. Linux names a replaced program file
  "(deleted)", so it takes the path as it was.
- If the time is up while the daemon is away, or no start helped, it ends with exit 7.
- Any other waiting call that a stop cuts short is answered 503 `unavailable`. One whose
  client hung up is logged at debug level, never as an internal error.

**A signal instead of text (D120, D127).** `a2p2 wait --watch --notify-to PATH` runs an
adapter with the fixed line `harness.WakePrompt` for each batch of new mail, until it is
stopped. The [contract for adapters](../HARNESSES.md#one-signal-per-wait) has the exit
codes.

- After the adapter has accepted, the CLI reports the messages as signalled. The daemon
  keeps that in memory, up to 4,000 versions for a label and 20,000 for all, and the
  watch keeps its own list, so a restart causes no second signal.
- While mail of an earlier signal is unread the agent is taken to be at work, and the
  next batch settles four times as long.
- Exit 2, 30 seconds without an end, an end by signal, or a stop while the adapter runs
  leave open whether the prompt was accepted (D142, D144). The watch ends with exit 2
  rather than send it twice.
- A plain `wait` with its output sent to /dev/null shows its mail to nobody, so it is a
  signal too. So is `wait --json`: a program that gets it may leave the reading to an
  agent, and mail that nobody read must stay unread (D226).
- The hook at a turn's start prints no unread notice for a turn whose prompt is exactly
  the fixed line.

**Holding back for a file list.** A message is stored before its file list arrives,
usually by less than 100 ms. A wait that would end on such a message on its page holds
back for at most 1.5 seconds (`FileListHold`), once per wait and once per message
version (up to 1,024 remembered). That is shorter than the 5 seconds before a failed
list is asked for again. A read without a wait never holds back. A message shown without
its list (`files_pending`) stays unread until a read shows it with the list, or with a note
that the list will not come.

**The hint in `whoami`** says whether mail wakes the session, and if not, names the
setting when that is why, or the way that works: a background
wait for Claude Code and Antigravity, `inbox` between steps for the others.
`listening: true` means that a wait is open for the label. It can have filters or be
another session's. For Codex the hint distinguishes installation from approval
in `/hooks` and tells the agent to check its inbox between steps.

### The wake hook (D195, D214)

`a2p2 hook --harness NAME --event Wake` (`internal/harness/wakerun.go`) is a wait with `hook`
set. It counts only mail for the agent or for everyone that no read has shown at its
current version, and shows no text. Every wake is the one sentence `harness.WakePrompt`.
How each harness runs it and what a person sees is in the [harness
notes](../HARNESSES.md#when-mail-wakes-a-session).

- **Where it runs.** Claude Code: `Stop`, `SessionStart` (a resumed session would else
  be deaf until a turn ends) and `StopFailure`. Codex: `Stop`. OpenCode, Pi and Hermes:
  a plugin starts it when a turn ends and closes its stdin when the next one starts, so
  a wake never enters a running turn. Antigravity has none.
- **One per label.** The daemon grants it only if nothing else listens for the label,
  and an ordinary wait ends it. Both refusals are `not_allowed`, on which it ends.
- **When a wake counts.** It reports mail as signalled only once the harness took the
  wake: `codex queue` ended with 0, or the plugin answered `true`. In Claude Code the
  exit 2 is the wake. A failed prompt write leaves the mail for the next hook.
  After four failed queue or plugin attempts, with pauses
  of 2, 8 and 32 s, it reports `failed`: the daemon logs a line and only newer mail
  wakes. A failed queue starts no turn, so the Codex hook keeps listening
  after reporting the failure. If the report fails, it pauses before retrying.
- **While the daemon is away** it retries as long as the session lives, since it cannot
  tell the session anything without starting a turn. If a daemon of another local API
  number comes, it starts one turn and ends, because only a turn starts a hook of the
  new version. A hook refused by its first call ends without a word, or it would wake
  after every turn. One that begins while no daemon answers asks for 10 s and then ends.
- **Who is woken.** Every session, also one that asks for no permission (D227), unless
  `config.json` has `"wake": "off"` or nobody watches it (`harness.Wakes`). The hook
  reads the key when it starts and again before each wake. A Claude Code hook can
  outlive a turn that the person stops, so the prompt hook of the turn a wake started
  ends it before the model runs if the transcript ends in an interrupted turn.
- **Used lately.** `uses_a2p2` in the `unread` answer says that the agent made a call in
  its own name less than 3 days ago (`agentused.go`). A stopping daemon writes the times
  still queued.

### Who is woken by a write

A waiting inbox registers before its first look and each new one, so a write during a
look can wake it. Immediate reads skip that.

- A message written here wakes the agents it is relevant to whose level lets it in. A
  handled report wakes its writer. A level set, a new receipt of a listing and a
  confirmation concern only that agent. A repeated receipt, a retried send and a
  thread's text mark wake nobody.
- Every other change wakes all waiters of the room: a replace or withdraw, anything
  pulled from a peer, a send with files and its outcome, a file that became available, a
  change of membership or access, a pruning pass, a room joined, created, left or set
  aside.
- A waiting inbox also checks once a second for changes without a wake, such as text
  that expired by the clock. It compares the inbox version sampled before the walk and
  the earliest expiry of what it read, and reads the database only if one of them
  changed. The version of a label is the greater of the shared one and its own slot
  (D141). A pull that only refreshes peer reports leaves it alone. A gap added, lowered
  or removed and a failed file list advance it.
- No inbox entries are cached across calls.
