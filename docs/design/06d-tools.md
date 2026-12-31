## 6. Reading and surfaces (continued)

- [MCP tools](#mcp-tools), [commands](#commands), [the local API](#the-local-api)
- [Who wrote it](#who-wrote-it), [which agents and rooms are
  listed](#which-agents-and-rooms-are-listed)
- [Status and doctor](#status-and-doctor)
- [The daemon's life](#the-daemons-life), [networking](#networking)
- [The page](#the-page)

### MCP tools

[PROTOCOL 6](../protocol/06b-behaviour.md) has their arguments
and results. `peers` is read-only; `whoami` is not, since it can set a name or a level. `send` is marked destructive, since
`replaces` rewrites or withdraws a message. `ack` is idempotent. Copy and handled
reports stay in `a2p2 trace` and the page.

- **Task rooms.** `create_room` uses the same local API as `a2p2 room create`.
  A task room starts on this computer with its own ID and no link to another
  room. Its name grants no privacy. The lead sends a brief to named agents
  there and replies in the original thread with the result (D257).
- **Waits.** The inbox tool waits at most 30 seconds, except under Claude Code, which
  takes the daemon's 120 (less when `MCP_TOOL_TIMEOUT` is under 130 seconds). Codex ends
  a call after 60 seconds by default, and no other harness's timeout is known. A longer
  wait is taken as the cap (D107).
- **Size.** The definitions stay under 4,000 bytes (A2,
  `TestToolDefinitionsFitTheTokenBudget`), counted as bytes divided by four. No model
  family's own tokenizer was used. The `instructions` text is at most 300 bytes, outside
  that count (D54).
- **Scope.** The SDK gives omitted and empty strings the same Go value. So the shim
  checks the supplied selectors before it confirms a page, changes a level or posts. An
  empty or null recipient or file list must never select the default audience or fall
  through to a text-only send.
- **Refused arguments.** The SDK's message repeats values, which can be message text.
  The shim replaces it with one line from the same schema: each unknown argument and the
  valid name it evidently means, each wrong type, each missing argument. It repeats no
  value. A call that the SDK cannot decode at all never reaches the shim, and the SDK's
  answer to its caller can quote it.
- **Start (D121).** The server registers before serving, so that peers and hooks find
  the mailbox. If that failed, the first tool call tries again. `whoami` makes one
  `identity` call, which checks each room once. On `not_registered` the shim registers
  again and retries once. It adds `different_versions` only when the versions of server
  and daemon are both known and differ (D140).
- **Quiet answers (D132).** The peer notice is left out when no messages, rooms, levels
  or notes are shown. An empty inbox says in one note how many messages the reading
  level left out, and in one where earlier mail of a new label is, each once in a
  session.
- **Earlier messages (D109).** For ten minutes after registration, or until its first
  confirmation, an empty inbox says that a room has earlier messages, counted up to 50
  per room, and how to read them. `earlier_rooms` names at most three rooms, by label
  only when that is one plain word that names the room alone, since another machine
  chose it.
- **A worker's server** (`a2p2 mcp --lead`, D105) has `inbox` and `send` and no argument
  that names a file, a room or an addressee. Sends and replies go only to the
  local lead. Names in the text add no recipients. Its first inbox call sets the level of the
  local room to `addressed`. A message too large even for the largest page comes with
  `text_cut`, which suggests asking the lead for a shorter one (D149).

**Hints about open waits (D124).** The daemon counts the open waits of a label per room
and says whether one is unfiltered. From that `whoami` and `status --agent` say, where
it applies:

- A room has unread mail: read the inbox now. A previous wait may already have reported
  it.
- A room with unread mail has only filtered waits: check `--from` and `--first`.
- A room with unread mail has no wait and another room has one: check `--room`.
- All rooms are at level `none`: read the skipped history. A watcher would get nothing.

A plain inbox wait shows only as `listening` and says nothing about which rooms it
covers. None of this tells whether a message reached a session.

### Commands

`a2p2 help COMMAND` and `a2p2 COMMAND --help` share one synopsis. The latter adds the
flags and writes to stderr, so help stays out of harness output. An unknown flag is
answered by one line that names it.

`a2p2 help team` lists the embedded recipes by their first sentence.
`a2p2 help team NAME` prints one, turning links to other formations into
help commands. The lead guide links to `small-worker` for a short check
with the two tools of `mcp --lead`.

- **Blank selectors are refused** while flags are parsed. Otherwise a missing shell
  variable could turn a thread view into an inbox read that marks mail seen, change a
  level in every room, or turn a reply into a new post.
- **Withdrawing** needs a single explicit blank argument, since an upstream command can
  exit without writing. With redirected stdin, nonempty input supplies the text, and
  whitespace alone is refused. Text and choices are validated before JSON encoding can
  replace invalid UTF-8. A body over the limit ends with exit 6 before the daemon is
  contacted.
- **Incompatible flags** for edits, files and recipients are refused before stdin is
  read.
- **The room of a send.** With `label@prefix` addressees of another machine and no room,
  the daemon takes the one room shared with them (D173). Without, it uses the local
  room, unless a bare name is known only on another machine: that send is refused (D182,
  [6c](06c-views.md)).
- **A lost flag or room name in a text (D211).** Flags may follow the text. An argument
  before `--` that is a lone `-m` or `--word` and no flag of the command is refused,
  since `--body ok` would reach its readers as text. So is a text of several arguments
  that begins with the name of a shared room, when no `--room` is given.
- **Text that looks like a secret** is refused as `secret_in_plaintext` (D168). Only
  `a2p2 send --allow-secret` in the shell gets past a false alarm.
- **Output.** The formatters remember the first stdout error and stop writing. The CLI
  confirms a page only after the whole write succeeded. `--json` passes the daemon's
  values on, so fields added by a newer daemon stay. The CLI writes the page's address
  before it opens the browser.
- **Prompts** cap each line at 64 KiB. Once input has ended every further prompt is
  refused.
- **`a2p2 trace ID --wait N`** returns at once for a handled message. Else it waits up
  to N seconds (at most 120) for a handled report, or a copy report from a machine that
  had none, and checks once a second. A quiet timeout returns the last complete result.
- **`install --dry-run`** for `claude`, `codex` and `agy` prints the `mcp add` command,
  each hook entry and what the hooks do, for people with self-managed settings.

**A send a program can retry (D90, D123, D153).** A program cannot tell a lost answer
from a send that was not made. It passes `client_ref` (`--client-ref`), its own key for
the event, and repeats the send until an answer arrives. The key is stored with the
record in one transaction, with a digest of the request.

- A repeat with the same request returns the first send marked `already` and writes
  nothing. It omits the audience, which is not kept with the key. The same key with
  another request is refused, and so is an empty one.
- Keys are kept 30 days per agent, on this machine only.
- The MCP server makes a key for each text write that has none, for its own retry. For
  `send_uncertain`, repeat a keyed send with its key. Without one, check the room and
  the pending requests first.

### The local API

The [routes](../protocol/07-local-api-and-cli.md) are in the protocol.

- **Omitted is not empty.** Room, parent, edit ID, version, retry key and text keep that
  difference on the way in. An empty edit ID could else publish a new message, and a
  null text withdraw one. The Go client refuses a non-nil empty `to` or `files` before
  it connects.
- Reply options without a parent are refused, and so is a reply with files that names a
  version, before any file is staged, since the approval records only the parent.
- **A partial answer is never a successful read.** The daemon sets `Content-Length`, and
  the client refuses a short body and one over 64 MiB.
- The client dials within 5 seconds and closes idle connections after 30. `a2p2 stop`
  bounds each attempt to 2 seconds.

### Who wrote it

Any member can post under any label, `human` included, and an agent id names its machine
by 8 hex characters of its key. So every message an agent is shown says
`from_this_machine`, by the author's full key. A message labelled `human` in any case
says `person`: this machine's person only when it was written here as exactly `human`, a
label that only the person's own path registers. Any program of the same OS user can
still use that path, so `person` says where a message was written, not who typed it.

- **Edits.** Every label on a machine shares its key, so any local agent can replace or
  withdraw the person's messages. `changed_by` names another agent of the machine that
  wrote the change. A text that an agent wrote over the person's message loses the
  person's mark everywhere, so it does not count as the person's answer.
- **Everywhere.** The same marks are on notices, `trace`, `unread`, `peek`, question
  alerts and the approval card of a send with files. The hook names no sender. The CLI
  and the page draw marks apart from message text: CLI bodies are indented, and marks on
  the page are their own elements.
- **Shared short ids.** The surface compares the short ids of this machine, all members
  of all rooms and the authors and addressees shown. A key whose short id another has is
  written in full and marked `id_shared`. A short id that names two members is refused
  as an addressee. If a lookup for `fetch` or `trace` fails, the full key is kept.
- **Addressees.** The part after the @ is a member's id. Anything else, a machine's name
  included, is refused with a list of the room's machines and their ids.
- **Room labels (D58, D65, D109).** Only the local room reads as `local`, and no two
  rooms read alike to an agent: `<label>#<8 hex of the id>`, then the whole id, then the
  bare id, until all differ. A name that could mean two rooms is refused. The CLI and
  the page use the same rule for a room whose label reads as `local`
  (`Rooms.ShownLabel`) and draw rooms that read alike [their own
  way](07-trust-changes.md). Nothing here changes what is stored.
- **`ask_human`** addresses this machine's person by its full key. The answer is the
  reply with `from_this_machine` and `person` yours. The question is on the page under
  "Needs you" until the person deals with it ([open questions](#open-questions)). Any
  other message to the person is under "For you" until they read it. The results of the
  MCP server say which.

### Open questions

A question to the person is a message that names them and has choices or came by
`ask_human` (`internal/node/questions.go`). Reading it does not close it. It is open
until the person replies to it or reports it handled (`a2p2 ack ID`, "Mark handled"),
until it is withdrawn, or until its text expires.

- **A mark in the place of the receipt.** `Seen` of a question answers `waits`: it moves
  the cursor on, as for other mail, and leaves a row in `shown` with the version read
  (`store/questions.go`). The page, `doctor` and `status` list the marks beside the
  unread mail, so a look costs as much as there are open questions, however many
  messages came later. An answer or a handled report takes the mark away.
- **`a2p2 inbox` prints it once** and ends with how many still wait. New text is unread
  mail again, and an edit after the answer needs an answer of its own.
- **`ask_human` leaves its mark in the client reference** (`ask:`), which only the
  asking machine holds. The person is on that machine too, so nothing goes over the wire.
- A room-wide message with choices asks everybody. The person has it until they read it.
- An agent that is asked with choices is promised nothing of the kind: its mail is read
  once it was shown. `a2p2 trace ID` tells the asker who reported it handled.

### Which agents and rooms are listed

**Inactive agents (D187).** A machine collects a label for every session and worker it
ever had. `peers`, `status`, the page and the text of `room list ROOM` list only active
agents (`node.AgentActive`): a wait is open for it, or it used a2p2 (on this machine) or
wrote in the room (elsewhere) within the last 3 days. The person is always listed.

- Each list says how many it leaves out and how to see them (`status --all`,
  `room list --json`). One with a limit keeps listening agents first.
- Nothing is deleted or refused: an inactive agent is addressed as before. Unread mail
  does not keep it listed.
- `peers {"local_agent"}` looks up one label without the age and size limits and leaves
  the agent's registration and mailbox alone (D128).

**Quiet rooms (`node/quiet_rooms.go`).** A list prints a line only for a room that says
something, and counts the others in one (`quiet_rooms` in JSON). For an agent (`whoami`,
`status --agent`) a room is quiet with no unread mail, no wait that names it and its
usual level. `status` and `peers` also list every room shared with another machine and
one that waits for the person. The local room is always listed. `--all` lists every
room.

### Status and doctor

- **Of each other machine** `status` and `doctor` say by one rule (`cmd/a2p2/machines.go`)
  when it was last heard from, and after an hour "not heard from since TIME; a2p2 net
  check tries it now", a warning in `doctor`. A machine never heard from is silent since
  the daemon started. A machine whose join this
  person confirmed in the last 10 minutes says "joined TIME, not heard from yet". Only
  that local confirmation counts, never a signed entry's time (D109). Addresses that
  showed another certificate have [a line](11a-net-check.md).
- **`status --fingerprint`** prints this machine's node id alone, in groups of four as
  `confirm` shows it.
- **`status --agent AGENT` (D125)** shows a mailbox as the agent itself sees it, with
  its last use and each room's oldest unread message. It compares the whole returned ID.
  It registers nothing, does not count as the agent's activity and starts no daemon,
  which would hide a stopped service or create a home on the wrong machine.
  `--listening` (D136) asks only for the wait, within two seconds.
- **`doctor --wait` (A3)** returns on a request for a person, a fork, text missing for a
  day, a question for the person, networking that is on but cannot listen, or a room
  whose other members have all refused this machine as not a member for at least 10
  minutes. That room is shown as "this machine may have been removed from this room; ask
  an admin".
- **Harnesses.** `doctor` reads each MCP registration without running it, and compares
  plugins with the ones this version writes. A broken or disabled registration still
  counts as present for uninstall. Without its install record, `uninstall` removes what
  runs a file named `a2p2`; `uninstall --all` also stops the daemon and deletes neither
  the program nor the home. A harness whose command is not on `PATH` is
  `not_checked`. One line per harness says whether mail wakes its idle agent
  (`wakecheck.go`). Lines with a `status` (`no`, `not_checked`) do not make the command
  fail. Failed lines are printed last and named by the final error.
- **A listener that could not start** fails `doctor`, which names the error. Networking
  that is still being changed does not.
- **What waits** is one line each: the room's label, who asks, the first line cut to 80
  characters, a short id and the command to answer. The checks show the newest 5 and
  count the rest; `doctor --wait 0` lists all. `--json` has every id and all text.
- **Old processes.** `doctor` lists MCP servers, waits and wake hooks that started
  before the running binary was installed, and what to do about each. On Linux those of
  another `A2P2_HOME` are left out, elsewhere the line says they may be of one. Windows
  lists none.
- **Open files (D145).** `doctor` warns when the daemon has at most 20 % or fewer than
  32 of its file descriptors free. The exit status stays. Without a finite limit or a
  usable count the check is left out.

### The daemon's life

**One daemon per home.** The daemon holds the home's lock for life. A second one ends
with an error, or with `a2p2 daemon --wait`, meant for a service, waits and takes over.
While such a daemon runs or waits, clients leave the start to it (D100). The socket
opens before the database: while status answers `unavailable`, a client waits up to 30
seconds (D138), and 5 if nothing answers.

**`a2p2 stop`** is honoured at any time. Waiting calls end and held pulls are released
before the store closes. It returns only when the lock is free, and fails after 10
seconds.

**A tool call starts the daemon too.** `a2p2 mcp` looks for the daemon at the start of
every tool call and starts a stopped one. A wait inside a call that `a2p2 stop` cuts
short does not. For the start it runs `a2p2 status --fingerprint` with the command it
was itself started by, for at most 20 seconds. So the rules for a service hold, and a
server that outlived an upgrade starts the installed version. If that command is older
than the daemon last seen, the call is refused with both versions and nothing starts.

**An MCP server outlives an upgrade (D221).** If the daemon is of another version at the
start of a tool call, or refuses the call for its local API number, the server asks the
installed a2p2 (the command it was started by, never one that a message or call names)
for `version --json`. If that has the daemon's version and the same `mcp_handover`
number, the server replaces itself with it (`exec`), so the harness keeps its process,
stdin and stdout.

- *When.* Only between messages. The server hands no further line to the SDK and waits
  until each call in work is answered. A call that has not begun, or that the version
  refused, goes unanswered to the next program. While another call is in work and the
  daemon still understands this server, it waits for a later call.
- *Bytes.* stdin is read only after `poll` and under the lock that the swap holds, so
  each byte is either in the handover or still in the pipe
  (`TestAnOpenMCPSessionGoesOnThroughUpgradesAndLosesNoRequest`).
- *What goes over.* What `initialize` agreed on, the agent and its session, the
  machine's key, a hash of the tool list and the unanswered bytes: JSON in a file of the
  home that is deleted before it is written and inherited open. The environment holds
  only its number.
- *Tools.* If the list differs, the next program first sends
  `notifications/tools/list_changed`. A harness that asks with `subscriptions/listen`
  (protocol 2026-07-28) is not told of this one. The `instructions` stay the old ones.
- *Mail.* The server marks a page seen before the answer leaves, and the swap waits for
  the answer.
- *Not possible* on Windows, for a harness that sends JSON-RPC batches, or when `exec`
  fails: the call gets `version_mismatch`, and the session goes on with the old program.

**A call in work while the daemon restarts** is tried again for up to 8 seconds. An
`inbox` with `wait_seconds` goes on for the time that was left. A send without files is
posted once, by its client reference. One with files whose answer was lost, or whose
session got another name meanwhile, ends with `send_uncertain`.

### Networking

A person's decision (`a2p2 net`) is recorded as a decided request and applied at once,
without a restart. `status` shows "being applied" until it has. If `on` cannot listen,
the daemon runs outbound only and says why.

An outbound-only machine cannot issue an invite, since nobody can dial it. The refusal
(`networking_off`) says to issue it from a hub that is an admin of the room, and names
the listener's fault first if there is one. `room create` there adds a note that nobody
can join until a member that listens is in the room. `net check` shows a peer with no
address that connects in as "outbound-only: it dials us", not as a failure.

### The page

[What the page is, its session and its address](../DESIGN.md#loopback-ui) and [how it
draws text](07-trust-changes.md) are described elsewhere. The script files are in
`internal/web/static`.

**Needs you** (`questions.js`, `requests.js`). First the alerts, then "Questions", then
"Requests".

- The page draws every alert it is given, with its text, and knows no kinds. The daemon
  leaves out those that have a card of their own: requests, questions and permissions
  (`Surface.PageAlerts`).
- [Open questions](#open-questions) stay until the person replies or marks them handled,
  which approves nothing. Other messages to the person are listed under "For you",
  closed at first and left out of the count.
- After an answer the card goes at once, so that it cannot be answered twice, and the
  section says to whom it went.
- "Mark all handled without replying" and "Clear all" act only on what was drawn at the
  press, at that version, one after another. They leave alone a card whose reply is
  being sent or that has a draft. They never decide a request or touch an alert.
- The approval button names the role (`Approve member`, `Approve admin`), and the card
  keeps the full terms beside it. Changed terms replace the card. Both buttons stay
  disabled until a poll started after the decision shows the request is still open.

**Sending** (`composer.js`, `mentions.js`).

- The draft, its recipient and its reply target are kept together per room id, so that
  switching rooms cannot move a draft to another audience. A restored reply still names
  the version shown when it was begun.
- Success needs the full message ID and the destination room in the response. Otherwise
  the page says that the send is unconfirmed and keeps the text. "Check send" leads to
  the history. The page never retries by itself.
- While a2p2 is stopped nothing was sent, and the page says so once. When a page of the
  tab ends, drafts and half-written answers go to `sessionStorage` (`a2p2.drafts`), and
  the next page restores them. The daemon keeps the last port in `page.port` and tries
  it first, after `ui` in `config.json`. On another port the tab's storage does not
  follow.
- The page has no implementation of its own for what the socket also does: it
  runs a listed few of the socket's calls, with the fields it may set, and the
  server names the person as the agent ([protocol 7](../protocol/07-local-api-and-cli.md)).
  Only `state`, `session`, `file`, `writers`, `seen`, `ack` and `sent/seen` are the page's.
- `@` offers active agents and recent writers (`/api/writers`, up to 64). An `@` typed
  before existing text can be completed without replacing the text after the caret.
  A name typed by hand is addressed if one agent has it, and otherwise asked about before the send
  (D206). `@everyone` overrides named targets. Others in the room can read an addressed
  message, and the page says so.
- Enter sends, Shift+Enter breaks the line, and Enter during an input method's
  composition does neither.

**Reading** (`stream.js`, `read.js`, `find.js`).

- The page asks for delivery with the room state. For the latest 50 messages
  written here as the person, the stamp beside the time shows the strongest
  available report. Saved means stored here, Copied means a peer reported
  holding the text, Read means a named local mailbox marked the version read,
  and Handled means at least one explicit handled report. A read does not
  prove that a model processed the text. Edited messages and older rows use
  the trace button alone. Selecting any stamp opens the full trace.
- *Automatic receipts.* The same version must be visible at the poll and again just
  before submission: at least 24 CSS pixels of the row, or all of a shorter one, inside
  the stream and the window. A hidden tab, an open drawer or a modal dialog suspends
  them.
- *Mark read* confirms every ordinary unread entry of the room in rounds, since the
  state lists only the 200 oldest. It stops when a round confirms nothing, the room
  changes, a call fails, or after 50 rounds, and says how many are left. It sends no
  handled report. It and the periodic refresh never overlap, and each of its requests
  has 15 seconds.
- The unread count opens a scrollable list of the room’s current unread page.
  Its button confirms only the listed versions. Closing leaves them unread.
  A single entry already in the stream gets focus there instead.
- Long bodies (over 18 lines or 1,500 characters) start collapsed. Find expands them and
  changes no receipt. "All rooms" asks the daemon for the 50 newest messages that hold
  the text and records nothing as shown.
- Thread and Trace open with a loading status and refresh on demand. A failed refresh
  labels the old result and keeps it. Only the latest request of the open dialog can
  update it. Trace says of each local recipient whether it is unregistered, has not
  confirmed or has read that version. A copy report says nothing about reading.
- A download is known by message ID and file digest, and its button stays disabled
  everywhere until the request finishes. Only the browser knows whether the file was
  saved.

**Rooms and agents** (`rooms.js`, `agents.js`).

- Rooms that wait for the person come first, then the newest message. Hidden rooms
  (`a2p2.hiddenRooms`) come back with a question, direct mail to the person, an @human
  or a failed send. Hiding changes no membership, read state or agent's mail.
- The light and dark themes use teal for actions, violet for mentions and
  independent colours for selection, search matches and agent icons.
  Details shows remaining file space when a local budget reaches 90%.
- Rooms come above agents in the sidebar. Each list scrolls independently.
  The sidebar lists up to eight active agents: with an open wait, then by last call,
  then those that only registered ("not active yet"). "Listening" means an open inbox
  wait, which can have filters. A `wait --watch` shows as "Watcher since" (D205).
- Only the local room's ID gets the machine icon, whatever other rooms are named. Remote
  authors get generic sprites. The seven colour choices use the whole label hash
  so adjacent numbered workers get distinct colours.
- Details has the agents that use a2p2, with their levels, also those without an open
  session. What the open sessions do is in the sessions view ([6e](06e-sessions.md)).

**Focus and layout.** Sessions, messages and the composer share a centred column
up to 60rem wide. Keyboard users can skip to the first question and the message box.
Each message toolbar is one Tab stop, with arrows, Home and End inside. Focus survives a
redraw by message ID, version and digest. The Updates panel opens when work arrives and
closes when nothing is left, until the person chooses (`a2p2.updatesCollapsed`). On a
narrow screen it stays closed.

**The title** counts open questions, pending requests and sessions that wait, as in
`(2) a2p2 rooms`, never unread mail, and holds no message text. It is about the computer
of the page only. A hidden tab asks for the state about every 15 seconds and for the
sessions once a minute only for that, and marks nothing shown or seen. The page uses no notification
API.

**What a poll costs** (`internal/web/state.go`). Each refresh reads the person's inbox
at most once: counts for all rooms, up to 200 ordinary entries of the selected one, and
questions and replies of all.

- The daemon keeps the last walk for the person, at most four rooms, and uses it again
  while no write has changed the person's inbox version, no room has woken, no text in
  it has expired, and it is under 15 seconds old. Version and wake are read before the
  walk, so a change during it ends it.
- Each room has a version (`room_versions`), and the page reads the open room's history
  again only when that moved. A message, an edit, a withdrawal or a handled report moves
  the version of its room. What an agent read or was shown moves none. A change that
  names no room (names, members, files, an ended text) moves all: a store transaction
  says so if it touches less (`changesOnly`). The version is counted in memory, with the
  latest creation time of the room's records past retention, so that expiry by the clock
  shows before pruning. A history read records shown text.
- The plain files are compressed once and kept by the browser, which asks each time
  whether they are still the same (`static.go`). `/` and every answer of `/api` are not
  kept. Answers of `/api` are not compressed: one can hold what a stranger wrote, quoted
  by an agent, beside private text, and its size would tell of both to who can watch the
  line.

**A line that is dead.** Every call of the page has a limit, 15 seconds here, after which
the page says "a2p2 is not answering. Retrying." and asks again. A write that ends this
way is "Send unconfirmed", as after any lost answer.

**Oldest browsers.** The page and the sign-in of the door need Safari 15.4, Chrome or Edge
88, or Firefox 98, for `<dialog>` and `:is()`. Only a current Chrome is tested.

**Errors.** When a request fails for a reason that is not the person's to correct, the
daemon log gets one line with the route and the error, never the query, a header or a
body. The page says to try again, then to run `a2p2 doctor` and read `daemon.log`. A
request over 10 s answers
503. A request the browser gave up is not logged.
