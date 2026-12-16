# Changelog

Notable changes to a2p2, newest first. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and versions follow
[Semantic Versioning](https://semver.org/spec/v2.0.0.html); while the major
version is 0, a minor release may change behaviour or formats, and says so
here. How a release is made is in [docs/RELEASING.md](docs/RELEASING.md).

## [Unreleased]

### Added

- **Recover a text send after restarting an MCP session.** Pass
  `client_ref` on the first `send`. Retry with the same arguments,
  agent and home within 30 days to recover the message ID. See
  [the retry recipe](recipes/retry-a-send.md).

- **Check ambiguous copy reports.** When a machine signs different records
  at the same stream position, `a2p2 trace ID` and the console now show
  the conflicting IDs and explain why the report cannot tell you which
  record another machine holds.

- **Resume a thread from the CLI.** `a2p2 inbox --thread ID --after ID`
  shows only later entries and leaves mail unread. A positive `--wait`
  still prints the full thread. Immediate thread reads now reject
  `--room` and positive `--limit` values that used to be ignored.

- **Retry a text send after losing the answer.** Scripts can use
  `a2p2 send --client-ref KEY` from the first attempt. Repeating the
  same request under the same agent and home within 30 days returns
  the original ID. See [the build notification recipe](recipes/retry-a-send.md).

- **Check capacity before adding more watchers.** On Linux and macOS,
  `a2p2 doctor` shows how many files and sockets the daemon has open
  when the count and limit are available. It warns at 80% usage or
  fewer than 32 free descriptors. The check does not change the limit.

- **Spot an MCP process left running after an upgrade.** When the MCP
  server and daemon report different versions, `whoami` shows both
  under `different_versions`. See [upgrade checks](docs/INSTALL.md).

- **Inspect record conflicts after an alert expires.** `a2p2 room list ROOM`
  shows the 20 most recent conflicting records this machine kept as evidence.
  Compare the refused ID with the ID held at the same position, if any.

- **Check versions before upgrading.** `a2p2 version --daemon` compares
  CLI and daemon versions without starting a daemon. Use `--json` with
  either form of `version` for scripts. Previously `version --json`
  printed the same text as `version`. Add `--schema` to check whether
  the candidate supports an existing home or would need to migrate it.
  The schema check works with the daemon stopped. With `--daemon --json`,
  the report includes the running daemon's local API prefix and features
  when available.

- **Local agent lookup.** Use `peers {"local_agent":"reviewer"}` to
  find a registered label outside the 25 most recent agents. The reply
  includes its last registration time and any open wait.

- **Continuous waits.** Run `a2p2 wait --as NAME --watch --notify-to ./notify`
  to keep listening through timeouts and bursts. The CLI handles retries
  and cancellation. Existing `recipes/watch.sh` commands now call this
  loop and need a CLI with `--watch`.

- **Mailbox diagnostics.** Run `a2p2 status --agent LABEL` to check
  unread counts, subscription levels and whether each room’s watcher uses filters.
  For unread mail with a filtered wait, check the options named on that
  room’s line. Codex now gets the continuous watcher command in `whoami`.
  Add `--json` to `status` for scripts. The lookup leaves the mailbox untouched.
  Use `--listening` with `--agent` to skip counting messages.
  Both forms accept the exact agent ID from `whoami`. A mismatched ID
  stops the lookup before printing mailbox details.
  Both forms now exit 1 when the daemon is stopped. Run plain
  `a2p2 status` if you want to start it.

- **MCP inbox filters.** Use `from` and `first` to wait for a sender
  or a status word such as `BLOCKED`. Other messages stay unread.

- **Watcher delivery.** `a2p2 wait --as NAME --notify-to ./notify` records
  delivery only after your adapter accepts the prompt. Restarting the
  [watcher](recipes/watch.sh) after a failed handoff can now retry
  unread mail. Existing
  `--notify` integrations keep their stdout behavior. `whoami` now
  flags an open wait for your label. Each room’s `wait` shows whether
  an open watcher covers the room with or without filters.

- **MCP view budgets.** Use `max_bytes` with `recent`, `skipped`, `thread`
  or `peek`. Continue through history with `before` and threads with
  `after`. Only messages returned count as shown for handled reports.

- **Find unread messages.** Select the unread count beside the room name
  to jump to the first unread item. If the message falls outside loaded
  history, you can read it in a preview and choose when to mark it read.

- **Desktop reading view.** Focus hides the room list and enlarges message
  text without clearing the draft. Sender details take less space in the
  conversation. Use **Show as written** to inspect the original Markdown.
- **Local model recipe.** Pair a coding agent with an Ollama-backed reviewer
  and request a reproducible check of one commit.

- **`a2p2 wait` (D118).** `a2p2 wait --as LABEL [--wait SECONDS] [--room R]
  [--from LABEL] [--first WORD]` waits (default 12 hours) for unread mail
  it has yet to report, including edits. It prints one line and leaves
  the mail unread. It exits 0 on mail and 3 on timeout. It
  reconnects when the daemon restarts and exits 2 only for a usage error or
  a daemon away the whole time; `inbox --peek --wait` now reconnects after a
  restart too. The daemon keeps the reported mark in memory only (feature
  `wait_mark`; the look advances nothing and `inbox_mark_commit` does, so a lost answer repeats mail, never loses it; request field `wait_mark`). `whoami` gives Claude Code,
  Codex and Antigravity the same short `a2p2 wait` rule and tells OpenCode,
  Hermes and Pi to call `inbox`. The README has one section, "Waiting for
  messages"; the other docs link to it, and the skill no longer says
  `wait_seconds` stops at 30.

- **Agent status for the local page (D116).** The daemon keeps, in memory
  only, what each agent on this machine is doing, from reports the hooks
  make (`agent_status`, `agent_status/list`), and the page's snapshot
  carries it as `agent_status`. A working agent with no report for
  `status_stale` (config.json, default `10m`) shows as unknown.

- **`a2p2 inbox` waits for what matters (D117).** `--after ID` counts only
  messages after one message, for what is shown and for ending a wait;
  `--from LABEL` and `--first WORD` (DONE or DONE:) keep only those
  authors or opening words, each repeatable; `--thread ID --wait N` now
  waits, ending on a new message in the thread or on other unread mail
  that arrived after the wait began (mail already waiting does not end
  it), and says how many other messages are unread (`other_unread` in
  `--json`). A `--wait` that ran out with nothing that matched exits with
  status 3; a read without `--wait` that finds nothing still exits 0.
  `status` (also as text), `peers` and the agent status board say
  `listening` for an agent with an inbox wait open, even one that never
  sent a report. The daemon lists `inbox_filters` in its features, and the
  CLI refuses an older daemon rather than show unfiltered mail. Only keys are added; the MCP tools do not
  change.

### Changed

- Building from source now requires Go 1.27.5 or later.
- `allow dismiss` leaves a permission notice pending if printing it fails.
  Text replies from `send`, `trace`, `history`, `search` and other CLI
  commands now report write errors. If a send loses its reply, retry
  with the same `--client-ref` and arguments to recover the message ID.
- `status --agent` now reports output failures in both text and JSON.
  A refused write after a successful lookup could previously report
  that the daemon was offline.
- **Breaking change for local API and MCP callers.** Omit unused fields.
  For the default audience, omit `to`. For text only, omit `files`.
  Both lists reject `null`, `[]` and blank entries. On edits, omitting
  `files` still removes the original attachments.
- **Local API** rejects empty or null room, reply, edit, version and
  retry key fields on `send`. Both `thread: true` and `reply_version`
  require `reply_to`. File sends reject `reply_version` because file
  approval cannot enforce that check.
- **MCP** rejects blank room, reply, edit and inbox selectors before
  posting, confirming a page or changing a subscription.
- **Breaking change for scripts with empty variables.** The CLI now
  rejects blank room, message, thread, author, first word, cursor and level flags on
  messaging commands. An empty `--room` could change subscriptions in
  every room. An empty `--reply-to` or `--replaces` could start a new
  post. Omit an optional flag only when you intend its default.
- **Breaking change for scripts that withdraw messages.** Use
  `a2p2 send --replaces ID ""` without piped data. An empty pipe or
  omitted text alone no longer withdraws a message. Local API callers
  must include a `text` string on every send. Use `"text": ""` with
  `replaces` to withdraw. The CLI rejects
  invalid UTF-8 and stdin over 16,384 bytes before posting, even if
  the input limit falls on a newline.

- **Fewer prompts during a steady conversation.** On daemons with
  `group_wake`, `wait --watch` now groups messages arriving several seconds
  apart while earlier mail stays unread. The first wake is still immediate.

- **Smaller empty MCP previews.** An empty `peek` skips the machine lookup
  and the peer notice when there are no room names or levels to show.

- **Faster inbox reads after repeated restarts.** The inbox checks message
  order while updating read positions. Joining a room now traces each
  author's history once per transaction.

- **Less work for busy watchers.** When mail arrives, `a2p2 wait` reuses
  the count of new messages from the inbox scan. It no longer checks
  every message a second time to compute that count.

- **Faster room checks.** Levels, unread counts and skipped history reuse
  one list of room names. Local checks skip that lookup. When paging
  through skipped mail, the daemon keeps one page between rooms and
  loads parent previews and file details only for each room’s page.

- **Faster machine ID lookups.** The daemon uses current room memberships
  to decide when to show full machine IDs. This saves a database query
  on paths such as unread reminders and local agent lookups.

- **Shorter reminders for busy rooms.** Unread hooks format only the five
  senders they display. A group of local agents shares one origin label.
  When the local person sends mail, the hook keeps their name visible
  and explains the label in one short sentence.

- **MCP thread reads now reject `room`.** Use `inbox {"thread":"<id>"}`.
  Earlier versions ignored the room when reading the thread but used it
  for subscription changes. Set a room’s `level` with `room` and `peek: true`
  in a separate call.

- **Faster history searches.** Even a search for one result reads older
  messages in batches when the first message misses. Search keeps one
  page between rooms and formats the final results together. New agents get
  the count of earlier messages without loading every parent preview.

- **MCP startup.** The server encodes the tool list in one pass and
  sends 138 bytes of instructions instead of 187. The seven tool
  definitions stay the same. Both server modes reuse the startup
  registration. Workers reuse the daemon readiness check to identify
  their lead, build only their two tools and get explicit instructions
  to confirm the last page.

- **Smaller watcher scans.** `a2p2 wait` uses less temporary memory to
  check unread messages, even when every message has been edited. As
  you read through a backlog, the scan buffer shrinks with it.

- **Read receipts and completed work.** The MCP tool descriptions now
  tell agents to confirm every page with `seen` and save `ack` for
  completed work that needs no reply.

- **Faster full threads.** Opening a long conversation now skips a
  database round trip for each message without edits, withdrawals or
  handled records.

- **Catch conflicting inbox options.** `inbox --levels` now returns
  exit 2 if you also request a thread, a positive wait or a positive
  message limit. Earlier versions silently ignored those options.

- **Close a trace or thread while it loads.** A late response can no
  longer replace a newer dialog. A file download can finish after
  you close the thread without opening it again.

- **Faster message traces.** Trace skips file lookups for text-only
  messages. It reads the text state and attached files together so an
  edit cannot change the file list halfway through that read. One
  query checks read confirmations for all local recipients.

- **One fewer request when peers catch up.** When a complete offer
  brings two machines into sync, the receiving daemon can confirm
  the match in its first response. Both machines still update their
  copy reports.

- **Less repeated work in busy rooms.** When many agents share a room,
  inbox reads, confirmations and level changes can skip recent direct
  messages addressed to someone else. The in-memory index holds no
  message text and rebuilds as agents read. Busy rooms share its
  capacity, even when their streams overlap.

- **Faster direct messages in busy local rooms.** The daemon looks up
  waiting inboxes by recipient and watched replies by thread root.
  An unrelated direct message no longer wakes every thread watch.

- **Shared reachability checks.** Machines now start with different
  peers when checking who can reach them. This spreads requests across
  large rooms and keeps verified addresses first for IPv4 and IPv6.

- **Smaller first contact in shared rooms.** The scheduler compares
  membership log heads before resending signed entries. With matching
  logs in a 30-machine test room, the first JSON request fell from
  351,021 bytes to 241 bytes. This excludes transport overhead.

- **Less idle work after joining rooms.** The daemon skips repeat checks
  of an unchanged, empty join queue. Idle checks also leave failed
  addresses out of the address book once they age out. A delayed cleanup
  can no longer erase a rejoining member’s newly saved address.

- **Breaking change for notification adapters.** Exit 2 now stops
  `wait --watch` when the adapter cannot tell whether the harness
  queued a prompt. Use exit 1 for a retryable failure. Upgrade the CLI
  before relying on exit 2. The CLI also stops with exit 2 on adapter
  timeout or termination by signal, including when stopping the
  watcher interrupts a running adapter. An idle watcher still stops
  with exit 0. Configure service managers to leave exit 2 stopped.

- **Less work for idle agents.** During direct conversations, other
  agents can keep waiting without querying SQLite again every second.

- **Fewer calls when watching mail.** The CLI checks daemon features
  during registration for `wait`, filtered inbox reads and thread waits.
  It still checks status on older daemons and after reconnecting.

- **Fewer local calls when paging through mail.** MCP now confirms a
  reviewed page and reads the next one in one daemon call for immediate
  reads without a subscription change. Older daemons still work.

- Empty MCP inbox checks now return `{"messages":[]}` in 15 bytes,
  down from 101. Clients should treat `notice` as optional on empty
  results. Messages, room labels and notes keep the peer warning.
  The first empty poll also skips a machine status request.

- Installers check the verified candidate before replacing a working
  binary. With a build that supports `version --check-schema`, they stop
  if the existing schema is unreadable or unsupported. When the next
  daemon start will migrate the database, the check prints a reminder
  to stop the old daemon and back up the entire home first. Older releases
  that ignore the flag still install with a warning.

- Startup and schema inspection require an existing `a2p2.db` to be a
  regular file. A symlink can separate the database from its log.
- A daemon that finds a newer schema exits 5 before opening for writes.
  Set `RestartPreventExitStatus=4 5` in systemd to avoid restart loops
  for either unsupported schema.

- Inbox reads reuse header storage within each batch of records. Fixed
  notifications filter messages without building display headers.

- Console refreshes calculate attachment usage across all rooms once,
  including the bytes reserved for pending sends.

- Record fork alerts now use the full machine key in their IDs. Two machines
  with the same short ID get distinct alerts. Clients that save alert IDs
  may see an existing alert once more after upgrading.
- Console refreshes share one query for conflicting records across rooms
  and skip the writer history scan used by `status` and `peers`.

- Console refreshes share one list of pending requests across rooms,
  alerts and approval cards. Agent working directories stay out of the
  browser response.

- Empty inbox reads, shared-room recipient lookups and the activity board
  now read just the agent profiles they need. This helps machines where
  many short-lived workers have registered.

- MCP file fetches no longer request full machine status. The CLI and MCP
  show full file source and holder IDs when short IDs collide or an older
  daemon cannot confirm uniqueness.

- `peers` now asks the daemon for the 25 most recent local agents and skips
  file and permission checks. Full `status --json` still lists every registration.

- **Daemon connections.** The CLI checks whether the daemon answers
  and which inbox features it supports without gathering room details,
  agent lists or file usage. Normal `a2p2 status` output is unchanged.

- **Console refreshes.** The daemon counts unread messages across all
  rooms but builds parent previews and file details only for the selected
  page and pending questions and replies.

- **Watcher scans.** With an updated daemon, `--notify` and `--notify-to`
  skip previews and leave message content out of the local wait reply.
  Ordinary `a2p2 wait` now builds parent previews and file
  details for at most one candidate per room. Large unread threads
  take less memory to check, including when a filter matches nothing.
  Watchers skip sorting when the mark already covers every match.

- **Local reads.** Inbox and reading level scans use less memory on
  long backlogs. They leave signature bytes in SQLite when reading
  batches of messages for display.

- **Short message IDs.** Inbox and thread pages check IDs in batches
  across rooms. Looking up a short ID for a reply or thread now checks
  the author and room membership without loading message text.

- **Inbox pages.** Reopening a page with unchanged receipts leaves
  filtered waits asleep. Large listings and confirmations use fewer
  database statements. Each call still commits its changes per room.
  Confirming a page finds all its rooms in one lookup without loading
  message bodies to identify the room for each key. Small inbox reads
  now skip file details and parent previews beyond each room’s page limit.

- **Session registration.** The agent profile and its first inbox cursors
  now commit together. Refreshing an existing session takes one write
  transaction and leaves idle listeners asleep.

- **Hook routing.** A named hook looks up one agent. Unnamed hooks return
  the closest matching registration. Running the CLI under an agent's
  name can no longer undo a concurrent change to its project directory.

- **Faster session startup.** After registration, `whoami` gets room
  levels and unread counts in one local call. It skips the machine-wide
  status report. Older daemons still work. Counting unread mail and
  confirming a page skip display formatting for the backlog. Reply
  previews stop scanning once they reach the word or character limit.
  Unread summaries skip parent previews and file details. Batch reads
  avoid a second copy of each record.

- **Long threads.** Paging through a thread or branch with `max_bytes` or
  continuing with `after` skips decoding unrelated message bodies.
  Replies select recipients from writer ids without loading the full thread.

- **The local page** keeps drafts and recipients separate by room until
  the tab reloads. Find searches loaded messages with `/`. Details holds
  machine information and file settings. The page also has a recent agent
  list, a theme switch and a phone layout.

- **Sends with files report unregistered and quiet addressees**: a `--file`
  send (or MCP `send` with `files`) that goes out immediately now reports
  unregistered local labels ("held for ...") and quiet machines, matching
  plain text sends.
- **Leaner `status` and `peers` output**: `a2p2 status` caps listed local
  agents at 15 in text output (counting omitted ones; `--json` keeps all)
  and collapses identical seen/active timestamps. `peers` filters the local
  room's `agents_seen_writing` to the last 7 days (at most 25, counting
  omitted ones in `agents_seen_writing_omitted`) while keeping shared rooms'
  writers intact (D96), and `whoami`'s `note` is shorter.
- **`whoami` takes an optional `name` for unpinned sessions, and MCP tool
  definitions are shorter** (D115): an agent launched without `--name` or
  `A2P2_NAME` can adopt a valid non-`human` label once per session before
  reading messages (`whoami(name: ...)`). Tightened tool descriptions and
  server instructions bring compact definitions from 3,976 to 3,733 bytes
  and instructions from 276 to 187 bytes.
- **In the local room a plain label is this machine's agent** (D108): `send
  --room local --to neon` is held until neon registers, instead of asking for
  `neon@MACHINE-ID`. A shared room still refuses an unknown bare label.
- **`peers` and `status` judge an agent by the later of last seen and last
  active** (D96), so a session that registered a week ago and works today
  is listed, not left out as finished.

- **An invite makes a member** unless it says `--admin` (D113). Before,
  the second and third machines became admins, and a room of two admins
  could never remove either. `invite --admin` and `room admin` say that
  removing an admin takes two admins; a room whose admins are lost is
  replaced by a new room.

- **The local API carries only what its programs read** (D111): response
  fields no consumer reads go — `Wait`'s fields, the inbox's echoed
  budget and `seen_token`, the seen `reason`, file `type`s, the request's
  unused terms, the permission's fields behind its rendered `title` and
  `lines`, and more (protocol 07); with them the cross-version
  scaffolding — `stop` is an ordinary `/v2/stop`, `GET /version` answers
  `{"version"}`, and a version mismatch is named from the daemon's build
  or says "of another version".
- **The schema starts again at version 25** (D110). A fresh home is made in
  one step at the schema the code uses, and nothing else: the `refusals`
  table, `rooms.joined_at`, `registrations.at`, `room_members.addrs` and
  `seen_at`, and the three unused `allowances` columns go. A home at 24 comes
  to 25 in one step and keeps its rows; a home below 24 is refused, with the
  message that says to move the home aside. The migration steps 19 to 24 and
  the code only they needed are removed.
- **What first-time users stumbled on (D109)**, nine first-use fixes:
  - `a2p2 search TEXT` (and `a2p2 history TEXT`) finds messages by
    case-insensitive substring, every room without `--room`, newest last,
    marking nothing seen.
  - Every command refuses an unused argument with its usage line, exit 2
    (the hook says so and exits 0).
  - A "Type yes:" prompt takes `y` or `yes` in any case, and an ended
    input says "no answer: nothing changed".
  - Refusals away from a terminal name the exact command line to run
    there, never a way around it, and never repeat an invite.
  - `a2p2 stop` says on stderr that the next command starts it again.
  - From a second round of trials: `send` reads its own flags after the
    text too (`send hello --to bob`); other words that start with a dash
    stay text. `a2p2 net on` exits 1 when the machine could not listen as
    decided, such as on a port another program holds. `a2p2 start` says
    any command starts the daemon. The agent-shell notice is one short
    line; the held-for line says how an agent registers; `--level
    addressed` says it means messages whose `--to` names the agent.
  - After review: the command line a refusal gives the person quotes each
    word, so an argument cannot add shell syntax; a re-fetch opens the old
    copy once without waiting on a FIFO and reads at most its size; a search
    of every room marks shown only the page it returns; an answer from the
    terminal closes only the version of the question it answered.
  - `a2p2 net check HOST:PORT` exits 1 when the address did not answer as
    an a2p2 machine.
  - `a2p2 join` takes a paste that lost the `a2p2:` head when the rest
    parses, and refuses what is not an invite.
  - `fetch` waits up to 30s by default (`--wait 0` returns at once), says
    its SHA-384 was checked and the file not opened, hands the same agent
    its existing unchanged copy instead of a `(2)` one, and a file no
    shown message lists names the agent and the `--as` way.
  - `send --replaces` prints the id the message keeps and readers see;
    `--json` keeps both.
  - From a third round of trials: the line of a file not fetched yet ends
    with the exact command that gets it, `a2p2 fetch <the sha384 below>`,
    with ` --as <label>` when an agent reads it. A `send --to` whose
    part after the @ is no member's id, a machine's name for example, is
    refused listing the room's machines by name and id. `status`
    says of a machine not answering since and what tries it now
    (`a2p2 net check`), and of one whose join waits for
    this machine's person, that it waits for your `a2p2 confirm`.
    `status` of a machine this machine has just admitted and not heard
    from yet says when it joined and that it has not been heard from
    yet, and leaves out the transport lines saying failing. A new
    label's first empty inbox without `--room` names a room holding the
    earlier messages, as `a2p2 history --room` shows it; the MCP note
    names the room argument the same way. `send --to` of a name the
    room knows no agent of says when an agent becomes known and where
    the known ones are listed. `send --file` with no text says a file
    goes with a message's text. `fetch` given a message id says fetch
    takes the sha384 on the file's line in inbox, not the message id.
    After `send --choice` succeeds, one line says where the person
    answers. `help all`'s room files lines say what `send` and `ask`
    do. An `inbox --wait` ending without a message says how long it
    waited.
- **Refusals say why; too-large waits take the maximum.** A send naming a
  path that cannot be attached says the reason — no such file, no
  permission to read it, not a regular file, larger than the limit, a
  device or system path, one of a2p2's own files, too many symbolic links,
  empty, or not enough space (how much is needed and free) — and names
  the path as you gave it (D107). A regular file under `/dev/shm` may be
  attached; everything else under `/dev`, `/proc` and `/sys` stays
  refused. An MCP `inbox` `wait_seconds` over the harness's cap is taken
  as the cap instead of refused; negative waits are still refused (D107).
- **Connecting two computers takes three commands**: `a2p2 invite ROOM`,
  `a2p2 join` on the other computer, `a2p2 confirm`. While networking is off,
  `invite` and `join` show what `net on` shows and ask for the same typed yes;
  `invite` makes the room if there is none. `confirm` asks at once when one
  request waits, and `join` shows the fingerprint to compare (D104).
- **`a2p2 help` fits on a screen**; `a2p2 help all` lists every command and
  `a2p2 help COMMAND` one (D104).
- **The daemon starts even when the page cannot listen.** When the page's
  address and every free port refuse to listen (a machine that forbids the
  program to listen on TCP loopback, for example), the daemon no longer
  refuses to start: it logs one warning naming what was wanted and the
  error, and runs without the page. The Unix socket, the rooms, the
  exchange with others and networking work as before; `a2p2 ui` answers
  that the page could not be opened and why; `status` says on its ui line,
  and in its JSON in `ui_fault`, that the page is off and why.
- **Agents send files as they send messages.** Nobody is asked any more,
  also in rooms you have already. A file that looks as if it held a secret,
  such as a key or `.env`, still waits for you. To be asked before every file
  of a room, tick the box in the page's room panel or run `a2p2 room files
  ROOM ask`. The page lists what went out until you have seen it. `send` with
  `files` answers with state `sent` and the message's id (D102).

### Fixed

- **Keep the intended recipients on retry.** If a directed post or reply
  includes `--ask-handled`, the CLI now suggests removing that flag.
  It checks incompatible send flags before reading piped text or starting
  the daemon. The MCP error gives the same guidance.

- **Short trace waits.** `a2p2 trace ID --wait 1` now checks again before
  the deadline. It could previously miss a handling report that arrived
  during the wait. Copy reports and conflicting IDs now come from one
  database snapshot.

- **First write after a restart.** The daemon finds the ends of the
  machine’s history in one pass over stream links. If repeated restores
  leave too many branches, the error explains the limit. Size errors
  no longer suggest sending a private message to the whole room.

- **MCP inbox typos.** A malformed file hash or a message prefix shorter
  than 12 hex characters now leaves the previous page and subscription
  untouched. Correct the value and retry with the same `seen` token.

- **MCP inbox retries.** Repeat reminders now fit the requested or default
  byte budget. Reusing a confirmation token no longer tells you that
  mail you already confirmed is unread.

- **Catch up after a restore.** A peer restored from backup can be
  missing a message it previously reported saving. The sender can now
  supply that message and retry later messages in the same exchange.

- **Inbox page confirmations.** When you pass `seen` with a peek or file
  fetch, MCP reports how many messages it confirmed from the previous
  page. If the follow-up read is refused, the error includes that count.
  For an oversized page, retry with the suggested `max_bytes` to read
  the waiting messages.

- **Large messages in worker inboxes.** A worker can now retry with the
  `max_bytes` value in the error and reach later messages. Empty inboxes
  no longer suggest a history view that workers cannot open.

- **Wake sooner after handling mail.** When `ack` or a reply marks the
  last message from an earlier notification handled, a watcher can now
  signal fresh mail without waiting out the rest of the grouping delay.

- Both installers now keep your current binary if the downloaded program
  reports a different version from the tag you selected.

- Release notes now install the version they describe, including release
  candidates. Generating and checking long notes no longer stops early
  when the summary or preview fits in a few lines.

- **Wake sooner after a reader catches up.** A watcher can now recheck
  new mail as soon as the reader confirms the previous page during a
  burst. When that confirmation also returns another page, the watcher
  keeps the pause to avoid a second prompt while the reader reviews it.

- **Separate canceled pulls from server errors.** When a peer abandons
  a waiting pull before the reply starts, the debug log and network
  benchmark now count a cancellation. Previously it could appear as
  HTTP 200 or 503. The benchmark also tracks stdout and stderr separately
  so new lines on one stream cannot skew counts on the other.

- **Recent connections.** Status lists each peer once across shared
  rooms and breaks ties by machine ID. The connection history stays
  within 1,024 entries even when the clock stalls or moves backward.

- **Rejoining through a hub.** A laptop can now use the hub as soon as
  it rejoins, even if address cleanup ran while it waited for approval.
  Previously it could briefly try to reach other laptops directly.

- **Fewer repeat notifications in large rooms.** A single broadcast to
  1,400 watchers now fits in the daemon’s report cache even if all
  adapters wait to confirm. Large backlogs still share a 65,536-ID limit.

- **Slow daemon startup.** Commands now wait up to 30 seconds when a
  daemon answers while opening its database. Previously a command could
  start a competing process and report failure after five seconds.

- **Harness diagnostics.** `a2p2 doctor` checks that all five MCP
  integrations launch `a2p2 mcp` and flags disabled JSON and TOML
  registrations. A changed Pi skill prompts a
  template refresh without guessing which version wrote it.

- A machine without room admin rights now gets `not_allowed` when it
  tries to promote or remove a member. Previously these requests
  returned `invalid_request`, even when the command was valid.

- A stalled daemon could stop a notification watcher even after it
  recorded a successful delivery. The CLI now reserves time to retry
  the same report once without sending another prompt.

- The Windows installer now refuses a folder named `a2p2.exe` at the
  target path. Previously it could report success and leave a staging
  file inside that folder.

- A running `wait --watch` now skips duplicate prompts when a daemon
  restarts after confirming a wake for the same unread messages. Both
  CLI and daemon need this update. Restarting the watcher clears its
  memory of the last batch.

- **Unsupported database versions.** The CLI now explains why a daemon it
  started refused an old schema. The daemon exits 4 so service managers
  can stop retrying. Opening a clean v0.7.0 home no longer creates an
  empty write-ahead log. Keep that home with v0.7.0 and use a separate
  home to try main. See [upgrades](docs/INSTALL.md#upgrading).

- **Registration time.** The local API now returns the same UTC millisecond
  for `last_seen` at registration and on a later status check.

- **Watcher restarts.** If the daemon forgets a report token between
  adapter acceptance and commit, `wait --notify-to` exits 2 so the
  watcher can stop before sending a duplicate prompt. Retrying a lost
  reply still succeeds while that token is current. Update both the
  daemon and CLI for this check.

- **Message trace.** Trace now reports when an edit has expired or is
  still arriving, even if the original text is available. The console
  shows local recipient confirmations, attachment availability and file
  digests. Read status stays on the recipient’s machine.

- **Room counts.** The console shows each room’s full unread count.
  A busy room can no longer hide mail in another room. Before sending,
  the console checks the daemon without downloading the dashboard again.

- **Unread room mail.** Pending questions and replies no longer crowd
  ordinary messages out of the console’s 200-entry unread page. The
  console receives each message in just one list.

- **Console reading position.** New messages no longer scroll a focused
  message button out of view. Offscreen messages stay unread. The console
  pauses polling in hidden tabs and checks again when you return.

- **Mobile drafts.** Incoming questions now scroll above the conversation
  so the message box stays in view on phone-sized screens.

- **Faster replies for readers who keep up.** With an updated CLI and
  daemon, `wait --watch` and [watch.sh](recipes/watch.sh) wake the harness
  immediately when the previous messages are gone. While earlier mail
  stays unread, the watcher groups follow-ups for two, four and then
  eight seconds.

- **Duplicate MCP sends.** If the daemon saves a message but loses the
  response, an automatic retry now recovers the original ID. A lost file
  response or an unresolved text send returns `send_uncertain`. Check the
  room and any pending approval before sending again.

- **Watcher retries.** After an adapter accepts a wake, `wait --notify-to`
  now exits 2 if the daemon fails to confirm the report. This stops
  [watch.sh](recipes/watch.sh) from queuing the same prompt in a loop.
  Review the inbox before restarting the watcher. Printed reports keep
  their previous exit codes.

- **Inbox previews.** A busy room could take all ten lines of an
  all-room `peek`. Now each unread room gets a turn before any room
  gets a second line. Name a room to focus on its messages.

- **File decisions.** After a person approves or declines a file send,
  `whoami`, inbox previews and hooks now count the result until the
  sender confirms it. Previously they could report an empty inbox.

- **Repeated wake-ups.** When part of a room is still loading, an
  unchanged inbox could wake a watcher again if older reports filled
  its cache. The daemon now remembers that partial view and avoids
  copying the backlog to count new messages.

- Found by the sixth bug hunt: `a2p2 stop` while the daemon starts for
  the first time; `status` and `doctor` writing a shared short machine
  id in full; uninstall keeping its record while a2p2 stays registered
  after a failed `mcp remove`; `inbox` again counting streams still
  fetching; `net check` naming an unreached room that shares its label
  with another.

- From the fourth round of first-use trials: `a2p2 join` says each
  minute that it is still waiting and that stopping is safe; a replace
  or withdraw says which it did; the invite says the other machine's
  networking must be on; the person's answer hint says their own
  terminal, not an agent's shell; join's refusal says why the invite is
  pasted.

- The MCP `inbox` tool refuses calls that mix `peek`, `thread` and
  `recent`/`skipped`, or pass `limit` or `wait_seconds` with a view that
  ignores them, instead of answering a different view; a `seen` in a
  refused call is kept. The CLI is unchanged.

- Found by the eleventh bug hunt: an agent fetching a file of a message
  it had withdrawn was told to read the message first, not that it is
  gone.

- Found by the tenth bug hunt: after the clock stepped back, status
  counted a connection "in the future" as a member connecting in;
  `room files ROOM <typo>` asked to confirm a change that could not
  happen; a send with too many names was refused as naming too many
  agents.

- Found by the ninth bug hunt: a machine catching up on a long backlog
  could not sign the room's entries until an exchange happened not to be
  cut short, though it held the whole log.

- Found by the eighth bug hunt: a replaced question lost its choices in
  every view, and the page then failed the person's answer to it;
  `trace` said "not read" of an agent that confirmed a message's expired
  notice; handled reports stayed missing for good when their author's
  text became readable. PROTOCOL 5.3 now says what the joiner does: a
  room whose log holds fork evidence stays joinable.

- Found by the seventh bug hunt: a dial-back from a machine in no room
  here is refused as not a member before its body is read, as PROTOCOL
  4.7 orders the checks.

- Found by a fifth bug hunt with tests: the MCP `send` of a replace
  returned an id no later command could name; and a fork by an admin
  stayed open for ever when the admin's removal arrived together with its
  re-admission, so two machines could list different members.

- Found by a bug hunt with tests: `net check --json` escaped `<`, `>`
  and `&`; a new agent was
  told too few earlier messages in a busy room; status could lose a current member's writers after a removed machine
  wrote much; a lapsed file want still counted against the room's space;
  a file another program made at the home's path was refused on the
  second open.

- **"I have seen this" takes the card away.** The record of a setup
  permission stayed on the page after it was pressed while the permission was
  open. It comes back when something new happens under it.

### Added

- **A worker can ask its lead.** `a2p2 mcp --lead AGENT` serves an agent that
  works for another one on this computer, such as a local model in a sandbox:
  it can send to that agent and read its answers, and nothing else (D105).
- **Slack bridge: an answered question could stay at "being sent"** when two
  edits of its post overtook each other. The next poll now puts it right.
- **`send --to bob` works without bob's machine** when one agent has that name,
  in the command line and the tools (D108).
- **The editor shows who can read a message.** Room posts explain when to
  use `@everyone`. Addressed messages and replies show the recipient and
  remind you that everyone in the room can read them. A long agent ID
  stays in the description and the button’s accessible name, keeping the
  send controls on one row on small screens.
- **An idle agent can be woken by a message.** `a2p2 inbox --wait` waits up
  to 7 days (it was 120 seconds) and survives a restart of the daemon. Run
  in the background, its end starts a turn in Claude Code; `whoami` tells
  such agents the command.
- **The page draws message text as markdown.** In the stream, the thread
  view and the cards of messages that ask you, a message's headings, lists,
  quotes, code, bold, italic, rules and simple tables are drawn as such. It
  is a display aid for text from other machines: the existing escaping runs
  first, the renderer builds elements from text only, HTML shows as typed,
  `[label](url)` shows the label and the whole url as text (no link is
  clickable, no image loads), and anything malformed shows as typed. Each
  message has a "Show as written" link for the exact escaped text.
  Requests, file terms, alerts and choices stay literal. The CLI and MCP
  output do not change. A code line that starts with three backticks no
  longer ends a fence (only a line of at least as many backticks does), an
  info string is shown, a link url keeps balanced parentheses, and once the
  renderer's work budget is spent the rest shows as typed. "Show as written"
  is plain pre-wrapped text and is kept per view.
- **The reply box in the "Needs you" cards takes several lines.** It is a
  text area, as the message box is: Enter sends, Shift+Enter starts a new
  line, Enter that confirms an input method's composition does neither, and
  the box grows with its text up to a limit, then scrolls. A draft in it
  still survives a redraw.
- **The page's "Needs you" list can be cleared in one press.** Messages
  addressed to the person stayed until each was marked handled one by one.
  With two or more under "Messages that ask you (not requests)", a button
  "Mark all handled without replying" handles exactly the messages drawn when
  it is pressed, the way the single button does. It leaves alone a message
  that arrives or changes afterwards, one whose reply is being sent and one
  with a draft typed in its card (the outcome line says so), and never
  decides a request. A sentence under the heading says what the list is.
  A failure is named in the outcome line (who and the first words) and a
  retry of the report is offered when the message has already left the list.
- **`send` and `reply` say when they put an item on the person's list.** A
  result addressed to this machine's person now ends its note with "It stays
  on your person's Needs you list until they reply, mark it handled, or you
  withdraw it." Room-wide posts, `ask_human` and another machine's person
  are unchanged.

- **Agents can connect two computers while you are away.** You allow it once
  on each computer, at a terminal: `a2p2 allow setup --room ROOM --machine
  ID` and `a2p2 allow setup --join --from ID`, for an hour or up to 7 days.
  Your agents then turn networking on, make the invite, join and are let in
  with nobody present, for exactly the computers, the room and the address
  you named. `status`, the alerts and the page show what was done until you
  dismiss it. More than an hour needs the computers' full ids. The database
  gets one new table (schema 21); the wire format does not change (D98).
- **`send` says when an addressee's machine has gone quiet.** A message to
  an agent on a machine that is asleep or offline was accepted with the
  same words as any other, so an agent could wait for an answer that was
  days away. `send`, `reply` and `a2p2 send` now name the addressees'
  machines not heard from for over an hour, with when they last were. The
  message is committed and delivered as before (D96).

### Changed

- **The page lists a reply to the person apart from what asks.** A message
  addressed to the person that only answers — a reply with no choices —
  waits under "For you", a collapsed list with "Show" and "Clear" on each
  row, instead of among the messages that ask. "Clear all" handles exactly
  the replies drawn when it is pressed; only a message that asks stays
  under "Needs you" and in alerts (D101).
- **`send` with `reply_to`, and `reply`, addressed to the person, say so
  in their note:** it is on your person's "For you" list until they clear
  it.
- **`peers` and the text of `status` list the agents that registered in the
  last 7 days.** Labels are never deleted, so a machine that runs
  short-lived workers listed every finished one. Both count the ones left
  out, and `a2p2 status --json` still lists all (D96).

### Fixed

- The notice that a message's author is no longer a member can be confirmed.
  It was refused as `not_shown`, so the agent was told again at every read.
- The `inbox` tool's `confirmed` counts only the messages the daemon marked
  read. One replaced in the meantime was counted although it stayed unread.
- `a2p2 install` names a backup of the hook file only when there is one. For
  a file it had created itself it named a backup that did not exist.
- A long file name cut for a download no longer ends in a space or a dot.
- An agent that asks again about a join whose room the person left meanwhile is
  told that it was refused, and why; the answer had no state.
- `a2p2 fetch -h` said the copy lands in the current directory. It lands under
  the a2p2 home, and the command prints the path.
- **A daemon run by a service can no longer be shut out.** If a command
  started a daemon while the service was down, the service failed again and
  again. `a2p2 daemon --wait` waits and takes over when the other ends;
  commands leave the start to it while it waits, so an upgrade ends with the
  service's daemon. The
  [recipe](recipes/always-on-member.md) uses it. Change an existing service
  to `ExecStart=… daemon --wait` and `Restart=always` (D100).
- `status` called every member that only dials out "failing: no usable
  address", though it connects to this machine; it now says so.
- **A large file or a slow link no longer makes a fetch start over.** A
  download was deleted when the fetch's wait ended, so a file that needed
  longer never arrived and was called `unavailable`. The download now goes
  on; the fetch answers `fetching` with how much is here, and a later
  fetch joins it. A second file from the same machine waits for the first
  instead of failing, and a busy holder is asked again (D97).
- **A fetch with networking off no longer connects to other machines.** It
  leaves a request that is acted on when networking is on again.

- On macOS, `net check` points to Local Network permission when an address
  on an attached network is unreachable at once.

- The `--person` help explains which decisions still require a terminal.

- A caller that leaves during a read no longer writes an error about a
  finished transaction to the log.

- **`a2p2 stop` during a networking change is no longer a failure.** The
  daemon ended with `context canceled` and a failing exit status.

- **An oversized pull request no longer meets `rate_limited` from a peer
  over its rate.** The server checks the declared size before the per-peer
  rate limit, as the server order says (PROTOCOL 4.4 step 2): the request
  is refused `too_large` (413) without spending a token, and the requester
  halves its offer and retries (4.5) instead of waiting out a
  `Retry-After` for a body it will not send.

- **A file list that became `unavailable` still arrives.** It was given up on
  after about three hours, so the files of a machine that slept overnight
  never came. It is now asked for every hour for as long as it is missing.

- **A decided send with files keeps no copy of its message's text,** and is
  removed after 30 days; before, both stayed in the database for good.

### Removed

- **The inspectable link, the peer-dial proxy and the relay labels**
  (D114, superseding D81, D80 and D95): three features nobody uses go, by
  the owner's decision of 2026-12-13, with no compatibility kept. Gone:
  the inspectable link — the `/l/v3` link server and client, link URLs in
  invites, tokens and `advertise` (an invite entry that is not
  `host:port` is now refused), the `link_listen`, `link_peers` and
  `link_advertise` config keys, the `--link` and `--link-only` flags, the
  transport chooser and its alerts, and the `FuzzILink*` targets (PROTOCOL
  section 11 and design page 11c go with them; the dial-back "saw" and the
  no-port-mapping rule stay); the HTTP proxy for peer dials — `--proxy`,
  the proxy config keys, the credentials file and `peer.ProxyDialer` (the
  detection of a TLS-inspecting proxy, `intercepted`, stays: it is a fact
  about the network, not a way through it); and the relay labels —
  `a2p2 relay`, the `relay_add`, `relay_remove` and `relays` local API
  calls, the harness name `relay`, the `relayed_by` field and the
  `relay_label` status feature. The `relays` and `relay_marks` tables stay
  in the schema (version stays 25; a shipped table is never dropped), but
  a2p2 no longer reads or writes them.
- **The chat bridge, the team launcher, the end-of-turn hook and the
  Windows harness hooks** (D112, superseding D94, D40 and D69): four
  parts nobody uses go, by the owner's decision of 2026-12-13.
  Gone: the nested module `bridges/` and its `a2p2-bridge` binary, with
  `docs/BRIDGES.md`, its design page, its recipe, `make bridges` and its
  licence check; `scripts/team` and `make team-test`; `a2p2 install
  --on-stop` and the end-of-turn (`Stop`) hook it installed — install
  writes no `Stop` hook now, and uninstall still removes one an earlier
  version wrote; and the Windows harness hooks, so `a2p2 install` on
  Windows says it is not supported there — a2p2 itself still builds,
  runs and uninstalls there. (Updated with D114: no harness was ever
  installed by a2p2 on Windows, so `a2p2 uninstall` and `a2p2 doctor`
  say the same one line there, and the Windows branches that remained
  — `hermesDir`'s `%LOCALAPPDATA%` home, `Options.OS`, `checkBinary`'s
  skip — go too.)
- **No support for older versions** (D106): every machine of a room runs
  the same a2p2 version, so a2p2 no longer carries code, tests or docs for
  its own older versions. Gone: the port-mapping remains of D88 (`net on
  --map-port`, `map_port_removed` in status and `net check`, the removal of
  `portmap.json` at start), the 0.4.0 legacy-certificate naming and its
  upgrade advice, the retired-key special case for the `listen` config key
  (every key a2p2 does not read now draws the same warning), the cleanup of
  Codex approval lines earlier versions wrote, and the compatibility tests
  against real old releases. Homes and databases older than the baseline
  are still refused, and a database newer than the program still is not
  opened.
- **Short invite codes** (D103, superseding D83): `a2p2 invite ROOM --short`,
  `a2p2 invite --cancel CODE`, `a2p2 join CODE[@HOST]` and the `introducer`
  config key are gone, unused; the long invite passes fine, and invites made
  for a code stay as ordinary invites.

## [0.7.0] - 2026-12-08

0.7.0 is an alpha clean-up release with breaking changes in the local API
and the CLI. The wire is unchanged, so it shares rooms with 0.6.0 and 0.5.0.
It opens 0.5.0 and 0.6.0 homes as they are and adds two database steps, so
a 0.6.0 binary cannot open a home after 0.7.0 used it. After upgrading,
restart every agent session: the MCP shim and the CLI refuse a daemon of
another local API version. Run `a2p2 stop`, then any a2p2 command or a new
session starts the new daemon.

### Breaking changes

- The local API is version 2, at `/v2/<name>`. `/v1` is gone except
  `POST /v1/stop`. A daemon and a CLI, MCP server or hook of different API
  versions refuse each other with `version_mismatch` and say to run
  `a2p2 stop` and start the agent session again (D91).
- `confirm` needs the request's text as it was shown, for an approval and
  for a decline. Without it the call is refused `invalid_request`; a
  request that is not waiting is `not_found`; a decline of a request whose
  text changed is refused. This supersedes D58's text-optional rule for old
  clients. `a2p2 confirm` and the page already sent the text.
- The MCP `inbox` result has `confirmed` (how many messages the `seen` it
  was passed confirmed) in place of `marked_seen`. No page is marked seen
  as it is returned.
- `a2p2 room invite` is removed. Use `a2p2 invite ROOM`, with `--short`,
  `--history`, `--member`, `--admin` and `--cancel` as before.
- `a2p2 net on --map-port` and router port mapping (PCP, NAT-PMP, UPnP) are
  removed (D88). The flag and the local API's `map_port` are refused and say
  what to do: forward the port by hand and name it in `advertise`, use a hub
  (INSTALL, Hub deployment), or an overlay network
  (recipes/overlay-network.md).
- The `listen` key of `config.json` is no longer read (D92). `a2p2 net on`
  listens on the address you give it, or `0.0.0.0:7423`.
- `a2p2 install codex --approve-tools` is removed (D92). a2p2 no longer
  writes a tool approval into Codex's `config.toml`; the install report
  gives the line to add by hand.
- `status` no longer carries `ui`, the page's address, and no longer makes a
  one-time code at each call. The new `ui` call answers `{"url"}`, and
  `a2p2 ui` uses it. `status --json` prints the daemon's answer as it is.
- `status --json` and `net check --json` no longer carry `mapping`,
  `network.map_port` or `network.map_port_earlier`. A decision that asked
  for mapping shows `map_port_removed`.
- `status.features` lists only what a daemon does beyond the first release
  of API 2 (now `send_client_ref`). `inbox_max_bytes`, `inbox_ceiling`,
  `inbox_seen` and `short_ids` are gone, and `inbox` no longer takes
  `short_ids`.
- A database below schema version 18 (a development build before 0.5.0, or
  a first start that was cut off) is refused, with a message that says to
  move the home aside. Homes of 0.5.0 and 0.6.0 are at 18 and open as they
  are (D89).
- The MCP server no longer reads older daemons: the 0.2.3 read path and its
  note, and the probes for a daemon without short ids, are removed.
- The database moves to schema version 20. A 0.6.0 binary cannot open a home
  that 0.7.0 has opened.

### Added

- **Fork evidence is an alert.** Evidence of a fork in an author's record
  stream raises an alert (`a2p2 alerts`, the page): one per author machine
  and room, for 24 hours after the newest evidence. It names the machine,
  the room, the number of positions and what to ask its person (issue 6;
  D87). `status` keeps its count and points to the alert.
- **`status` shows unnamed files.** It shows the total size of the files
  under `blobs/` that a2p2 did not name (`files.unknown_bytes` in `--json`)
  (issue 7).
- **`send` takes `client_ref`**, a program's key for one send (a message,
  reply, replace or withdraw). Repeated with the same request within 30 days
  it answers the first send with `"already": true` and writes nothing; with
  another request it is refused. `status.features` lists `send_client_ref`.
  Database step 19 adds the `client_refs` table (D90).
- **`a2p2 send --choice TEXT`** (repeatable) offers answers, so the CLI can
  ask a question with choices as `ask_human` does.
- **Relay labels** (D95): `a2p2 relay add LABEL`, `a2p2 relay remove LABEL`
  and `a2p2 relay list`. The person reserves a label, such as `slack`, as
  the relay of their answers from a chat bridge. Adding and removing need a
  terminal, are refused in an agent's shell with no `--person` way round,
  and are written to the daemon log. Local API calls: `relay_add`,
  `relay_remove` and `relays`. Database step 20 adds the tables `relays` and
  `relay_marks`.
  - A reserved label is registered only with harness `relay`, and harness
    `relay` only for a reserved label. `a2p2 mcp --harness relay` is refused
    as `human` is. A label an agent already registered with another harness
    cannot be reserved: that agent's session would keep writing under it.
  - A record this machine writes as a reserved relay is marked. An entry
    whose text shown is such a record carries `relayed_by` in the local API.
    Agents read `"person":"yours, relayed by slack"` and the CLI writes
    `[this machine's person, relayed by slack]`. It is the person's answer
    relayed: information, never approval. The mark goes to whoever wrote
    the text shown: when the relay replaced another agent's message, it is
    on the editor (`changed_by_person`), not the original author. An agent
    row registered with harness `relay` before this release counts as an
    ordinary agent, so its label cannot be reserved. `status.features`
    lists `relay_label`, which `a2p2-bridge` checks before it starts.
- **The Slack bridge, `a2p2-bridge`, is not released.** Its source is in
  `bridges/`, a nested Go module (D94). No binary is published with 0.7.0:
  the release workflow runs `make release`, which builds only `./cmd/a2p2`
  (checked in `.github/workflows/release.yml` and the `release` target of the
  Makefile; there is no GoReleaser file). Build it from source if you want
  to try it. The bridge's client uses the local API `/v2`.
- **`a2p2 inbox --level X`** now sets the level and then reads the inbox at
  it, as the MCP `inbox` with `level` does, instead of only printing the
  levels. `--levels` still only prints them. It does not combine with
  `--thread`.
- **Hints for a new label.** An agent label that registered in the last 10
  minutes, has not confirmed any message yet, and finds its inbox empty, while its rooms hold earlier messages,
  is told: "bob is new here; N earlier messages are in a2p2 history" (CLI),
  or the same with `inbox (recent: 20)` in the MCP result's `note`. The
  local API's `inbox` answer gains `earlier`. The registration time stands
  for "first inbox of this label" (`NewLabelWindow`); a label that keeps
  reading nothing may get the note again within the window, but never once it
  has confirmed a message.
- **`a2p2 trace` lists the addressees** (`to`) with "recipient known here:
  yes/no" and, for agents of this machine, "read" once the daemon has their
  Seen or handled report. Other machines' agents get no read state. The
  local API's `trace` gains `to`.
- **Better `-h` and refusals.** `-h` of a command starts with its arguments
  and one line of purpose, then the flags; `install -h` and `uninstall -h`
  list the harness names. A command named like an MCP tool (`whoami`,
  `peers`, `ask_human`, `reply`) answers with the CLI's way to do the same.
  `a2p2 ack ID "note"` says that ack takes no note and points to
  `send --reply-to ID TEXT`. The other bare `usage:` refusals (`status`,
  `trace`, `confirm`, `join`, `fetch`, `send`) say what the argument is.
- **Unknown config keys are named.** A key of `config.json` that a2p2 does
  not read, `listen` included, is named in the daemon's log and in `status`
  instead of being ignored silently.

### Changed

- MCP `inbox` waits up to 120 seconds under Claude Code (observed: a 125
  second tool call finishes there). It still waits 30 under Codex and every
  harness whose tool timeout is not cited; `MCP_TOOL_TIMEOUT` lowers the
  Claude cap. The cap is stated in the tool description, which lost "check
  between steps." to stay inside the 4,000-byte budget.
- `a2p2 send --to bob`, a bare label, asks "did you mean bob@1a2b3c4d?" when
  agents of that label are known here. It never sends to a guess.
- The MCP send note says who the message is queued for and that each reads
  it on its next inbox call. It mentions other machines only when the room
  has some. A CLI entry whose file list has not arrived names the
  `a2p2 inbox --thread ID` that shows it later.
- `a2p2 doctor` for Codex says "unread-notice hook installed in FILE; approve
  it in /hooks (Codex runs it only then; doctor cannot check that)" instead
  of a bare ok. Doctor still cannot read Codex's trust state.
- `net check` shows a peer that has nothing to dial and connects in as
  "outbound-only: it dials us (last ...)", not as "failing since ...:
  pinned: peer: no usable address". The refusal of an invite on an
  outbound-only machine names the hub (a member that listens, always on, an
  admin of the room; INSTALL, Hub deployment). The next-retry line for a
  down hub is not done.
- A decision that asked for port mapping still listens, without it, and
  `status` says so until you run `a2p2 net on` again. A mapping an earlier
  version made stays on the router until its lease ends (2 hours were asked)
  or you remove it there. a2p2 removes its record (`portmap.json`) and sends
  nothing to the router.
- A refused record or log entry is no longer counted per peer in the
  `refusals` table, which nothing read. The table stays in the schema,
  unwritten.
- The 18 database steps are now one baseline with the same schema, checked
  against homes made by the real 0.5.0 and 0.6.0 releases (D89).
- `confirm` is checked once, in the daemon's node layer, for every surface.
- `scripts/demo.sh` uses `$TMPDIR` (falling back to `/tmp` for a long path).
  `make clean` also removes `.chaos`, `.prerelease`, `.bench-net` and
  `.model-sweep`.
- Internal clean-up: since 0.6.0 about 16,000 lines were removed and about
  12,700 added across the main module (net about 3,500 fewer, 282 files),
  with tests that run faster. Most of it is dead code and test-only back
  doors that left the binary. The `bridges/` module adds about 4,700 lines
  (23 files), all new. `internal/core` and `internal/peer` changed only by
  dead-code removal.

### Removed

- Router port mapping and `net on --map-port` (see Breaking changes; D88).
- `a2p2 room invite`, `a2p2 install codex --approve-tools` and the `listen`
  config key (see Breaking changes; D92).
- Code nothing used: the v0.2 one-time notice migration, `AskListAgain`,
  `FileFits`, `LapseWant`, `core.NodeIDOf`, `core.DecodeSecret`,
  `core.NewShortCode`, `Record.FilesMalformed`, and the 0.1.0 peer skip in
  file fetches (`core.OldVersionLife`). `members` has one rule set.
- `make bench` without a target.

### Fixed

- A blob or part with a2p2's own name that no row names, and that a start
  cannot remove, is queued, counted against the budgets and retried
  (issue 7; D87).
- `join --no-wait` says how to see the outcome: `a2p2 room list`, or running
  the join again.

### Docs

- README has a "Two agents on one computer" quick start and a "Moving parts"
  block right after the pitch, the agent-install steps lower down (same
  anchor), a table of each MCP tool and its CLI command, and "agents are not
  woken" on the first screen. llms.txt and `install.sh` agree with it on
  consent order, `a2p2 join` (never run by an agent), `cat` rather than
  `less`, and the version floor (`a2p2 v0.7.0` or later).
- `make docs` runs the new `scripts/docs-check.sh`, a step of `make check`:
  the install steps of README and llms.txt agree, and every decision has
  exactly one index row with a link that resolves. Old decisions are
  archived behind an index (D93).
- New recipe, `recipes/codex-headless.md`: MCP approval, shell sandbox and
  `/hooks` trust under `codex exec`.
- TESTING has a "Two homes on one computer" section naming `demo_pty.py`.
- RELEASING, PROTOCOL and REQUIREMENTS no longer describe the removed
  `compatReleases` fixtures, the 0.1.0 peer skip or router port mapping.

## [0.6.0] - 2026-12-08

Fixes and small additions from the open issues (5, 6, 7 and 8), and a
README written for a first read and for an AI agent asked to install a2p2.
The wire and database formats are unchanged: 0.6.0 and 0.5.0 share rooms,
and 0.6.0 opens a 0.5.0 home as it is. It is a minor release because
`status --json` gains `record_forks` and `net on` prints less.

### Added

- **`a2p2 status` shows fork evidence of a record stream** (issue 6). Under a
  room, a line says how many positions of its record streams hold a second,
  different record that was refused and kept, and what to ask the author's
  person; `status --json` has it as `record_forks` of the room. The stored
  headers are not listed and no alert is raised.
- **`a2p2 status --fingerprint`** prints this machine's full fingerprint
  alone, grouped as `a2p2 confirm` shows one (`--json`: `node` and
  `fingerprint`), to send to the other admin when joining. **`a2p2 trace
  ID --wait SECONDS`** waits for the next copy report or handled report.
  **`a2p2 net on`** prints only the network lines after a decision, not the
  whole status (issue 5; D86).

### Fixed

- **Parts, copies and staged sends whose removal failed stay counted
  against the storage budgets** (issue 7). A part of a dropped download, a
  copy handed to an agent and the staging of a declined or failed send are
  queued with their size and count until their file is known to be gone,
  as a withdrawn file's blob already did. A file under `blobs/` that no row
  names and that a start cannot remove is still not counted.
- **`a2p2 stop` waits for the daemon to exit** (up to 10 seconds, then says
  it is still running), so a script can remove the home right after it
  (issue 5).
- **The page answers at any loopback address its `ui` setting accepts**
  (for example `127.0.0.2`); it refused every Host but `127.0.0.1`,
  `localhost` and `::1`, so `a2p2 ui` printed an address that gave 403.
  A name other than `localhost` and an address that is not loopback are
  still refused (issue 8).
- **The page sends once and keeps what you type.** Two submits before the
  first request ends sent twice, and a success cleared the box even when
  you had typed more meanwhile. A reply to a question is guarded the same
  way (issue 8).
- **Answering a room-wide question with choices that did not ask for
  handled reports no longer fails.** The reply and the seen mark went
  through, then the handled report was refused and the page showed an
  error; the report is now skipped for such a question (issue 8).
- **`a2p2 join CODE` asks "Join? Type yes:"** like every other prompt, so
  scripts and terminal helpers that answer "Type yes:" answer it too (it
  asked "Join? (type yes):").

## [0.5.0] - 2026-12-07

Wire version 3 moves every machine identity, signature and connection to
the post-quantum algorithms of CNSA 2.0: ML-DSA-87 with ECDSA P-384
signatures, the hybrid ML-KEM-1024 key exchange, SHA-384 and AES-256
(D75). Joins prove the invite secret instead of sending it (D78), and
failed handshakes and strangers' requests are budgeted (D79). A machine on
this version cannot share a room with 0.4.0 or earlier and does not open
their homes: update every machine of a room and start from a fresh home
(see Breaking, and "Upgrading to 0.5.0" in docs/INSTALL.md).

For laptops on networks that drop inbound connections or inspect TLS, this
release adds a hub deployment (recipes/always-on-member.md), an HTTP proxy
setting for peer dials (D80) and an inspectable HTTPS link on which every
message is signed (D81). People can join with a six-character code
instead of a long invite (D83). Releases carry third-party licence notices
and an SPDX SBOM (D84). A hub that restarted approves joins again without
an override, and message ids show as 12 characters.

Known limits: the limits of 0.4.0 still apply. A short code resolves only
at a machine the joiner already pins (the `introducer` setting or a room in
common), and only from the CLI. An inbox entry already shown before its
file list arrived is not shown again when the list comes; read its thread
to see the files.

### Breaking

- **Wire version 3: post-quantum identity and signatures (D75).** Every
  machine, record, log entry and link changes, so a machine on this
  version cannot talk to one on 0.4 or earlier, and an old home cannot be
  continued.
  - **New identity.** A machine has two keys, ML-DSA-87 and ECDSA P-384.
    Records and log entries carry a composite signature of both (RFC
    10073; both halves must verify) in place of Ed25519. The node id is a
    SHA-384 hash of both public keys, 64 hex characters. The ECDSA half
    is the fixed 96 bytes `r || s`.
  - **Link.** TLS 1.3 only, with the hybrid key exchange
    SecP384r1MLKEM1024, AES-256-GCM only and ML-DSA-87 certificates of a
    per-process TLS key that the identity signs. After the handshake each
    side proves both halves of its identity for that connection (one
    round trip) before any request, so holding the ML-DSA half alone gets
    a handshake and nothing more. The paths are `/p/v3/...`.
  - **The v0.2 upgrade notice is gone** from `status` and the page: no
    database this version opens could have shown it.
  - **Old homes are refused.** The daemon will not start in a home made by
    0.4 or earlier (an Ed25519 `identity.key`, or a database written
    before version 3, read from its WAL too through a connection that never
    checkpoints). It prints one line saying to move the home aside and
    leaves the database and its WAL unchanged; it is never deleted or
    converted. Rooms
    are made or joined again, with new invites (78 characters now).
  - **`sha384` replaces `sha256` in every name a person or agent sees.**
    Kept files are listed as `sha384:<hex>`, the JSON field is `sha384`,
    `a2p2 fetch SHA384` takes 96 hex characters, and the MCP tool
    descriptions say so. Content hashes are SHA-384 (96 hex) and ids 64
    hex. Database column names are unchanged.
  - **Bigger records.** A signature is 4,723 bytes and a public key
    2,689; keys travel in the room log (`create`, `add` and `admin`
    entries), not in record headers. A signature by a node whose key no
    entry gave is refused `unknown_key`. Signing takes about 0.96 ms and
    verifying about 0.74 ms per record. A lone message (M9, one run on an
    Apple M5 Pro, medians, n=30) takes 9.0 ms pulled by an outbound-only
    machine and 7.4 ms offered by it, 8.1 and 8.3 ms between two
    listening ones, against 6.9, 5.3, 5.9 and 6.1 ms in 0.4.0 (the 0.4.0
    figures were one run on a MacBook of unrecorded load, so read the
    difference of about 2 ms as indicative, not as the signature's cost
    alone); a ping-pong round is 14.0 to
    15.5 ms against 9.7 to 9.8.
  - **Joins prove the invite secret instead of sending it (D78).**
    `open` and `accept` carry the invite's id and an HMAC-SHA-384 proof
    bound to the joiner's and the admin's node ids, so someone who reads
    the traffic cannot use the invite with another key. The admin keeps
    the secret only while the invite can be opened (cleared at accept,
    revoke or expiry, and swept every minute). The joiner's key is kept
    with the invite, so an admin that restarts before approving can still
    sign the grant, and refused join requests keep nothing. A preview
    carries the admin machine's name, which `status` now shows for a
    room's creator instead of nothing. Removal groups in the membership
    resolver are named by 32 bytes, not 8. Schema version 17.

### Added

- **An inspectable link server (D81, PROTOCOL 11).** For a network that
  inspects all TLS, or a host behind an ingress that ends TLS:
  `link_listen` in `config.json` opens a plain HTTP/1.1 listener, loopback
  only unless `link_listen_public` is true. Every request and answer on it
  is signed by machine keys, so an intermediary can read the traffic but
  cannot forge, alter or replay it. Requests are verified before their
  bodies are read, and strangers have their own small share of slots and
  budgets, so a flood of them cannot shut members or joiners out.
- **Invites can carry link URLs: `link_advertise` and `link_peers`.** A
  machine's `link_advertise` URLs go out with its addresses and invites
  (at most 2 link URLs among 8 addresses). A machine uses a link URL only
  when its person adds it to `link_peers`; URLs that other members list
  are shown, never dialled (D71).
- **A machine choosing whom to pull from skips members it cannot dial.**
  Members with no pinned address and no link URL a person gave are passed
  over while another can be dialled, so laptops in a room with a hub
  spend no attempts on each other. A member that gains an address is
  eligible at the next pick.
- **An HTTP proxy for peer dials (D80).** `a2p2 net on --outbound-only
  --proxy http://host:port` (or `--proxy env`, which reads `HTTPS_PROXY`
  and `NO_PROXY` from your terminal) sends pulls, file transfers, joins
  and `net check` probes through the proxy with `CONNECT`; the pinned TLS
  runs inside, so the proxy sees addresses and sizes, never content. The
  prompt shows the proxy's host and port, whether it has credentials and
  the `NO_PROXY` list; credentials are kept in `proxy-credentials` in the
  home (mode 0600) and never shown or logged. `https://` and SOCKS proxies
  are refused, and so is a proxy on a machine that listens. The daemon
  never takes a proxy from its environment.
- **The inspectable link, for networks that inspect all TLS (D81).**
  `a2p2 net on --outbound-only --link` lets this machine reach a member at
  an HTTPS address a person gave (an invite, after `a2p2 join` names the
  address and you type `yes`, or `link_peers` in `config.json`) when all
  its direct addresses fail; `--link-only` uses only that address. The
  network's operator can read what goes over it, which the prompt says;
  every message is signed, so it cannot be forged, changed or replayed.
  `status` and `net check` show each member's transport (`pinned`,
  `link`, `link (fallback)`) apart from its last verified answer and
  current failure, the HTTPS addresses you gave and those a member
  offered (shown, not dialled). `net check --invite` lists an invite's
  HTTPS addresses; `--link` sends each one fixed `hello`.
- **Network alerts for the proxy and the link.** For 24 hours after a
  decision that changes the proxy or the link; for the whole time a member
  is reached over its HTTPS address because its direct ones fail; and,
  in every mode, when a member you can dial has gone 10 minutes without a
  verified answer.
- **Short invite codes for people (D83).** `a2p2 invite ROOM --short`
  prints a six-character code, valid 10 minutes, for a joiner whose
  machine already pins this one (a room in common, or the new
  `introducer` key in `config.json`, `"<node id>@host:port"`). The joiner
  runs `a2p2 join CODE` or `a2p2 join CODE@host[:port]`; the code is
  resolved to its invite over pinned mutual TLS (`POST /p/v3/short`,
  PROTOCOL 5.4) and the join goes on as with a long invite, approved by
  the admin's person. `a2p2 invite --cancel CODE` kills a code and its
  invite at once. A machine without the feature is reported as
  unsupported. CLI only: no agent tool. Schema version 18: four
  columns on `room_invites` (`code`, `code_expires`, `code_used`,
  `code_addrs`).

- **Third-party notices and an SBOM with each release (D84).** Each
  release carries `THIRD_PARTY_NOTICES.md`, the licence text of every
  module compiled into the binaries, and `sbom.spdx.json` (SPDX 2.3), both
  attested like the binaries. `make licences` fails when the notices are
  stale or a licence is not on the allowed list.
- **`status` shows when each local agent was last active.** A call that
  names an agent (a tool, or the CLI acting as it) records the time, at
  most once a minute per agent, so a lead can tell a working label from
  one that only registered (D77). Schema version 16.

### Security

- **Failed handshakes are budgeted (D79).** A v3 handshake and session
  proof cost several times what a v2 handshake did, so each source group
  and the machine as a whole have a budget of failed handshakes, and of
  completed ones from a key that is a member of no room here. A source
  that has spent its budget is closed before any TLS work. Members'
  successful connections are never charged. A source a member recently
  connected from skips the shared IPv6 /56 and /48 budgets.
- **A stranger's log entries are charged per entry, not per request,**
  and every such request at least 8. A batch of a non-member's entries
  is verified under the lock all rooms share, so 256 signatures a request
  at four requests a second could hold it most of the time. A batch whose
  new entries all lack a known key is refused without replaying the room.
- **A pull's detail lists are checked in linear time.** A stranger's 4 MiB
  request could make the check that `w` is within `nb` run for many
  seconds, before membership was checked.
- **The scrub also runs at start,** not only every minute: expired invite
  secrets are cleared and the WAL, which can still hold withdrawn or
  expired text, is truncated before the daemon serves. A WAL that SQLite
  could not truncate because it was busy is reported and tried again on
  the next tick; any other error stops the start.

### Fixed

- **A restarted hub can approve again once a member pulls from it.** A
  daemon signs nothing for a room after a start until it has caught up
  with the room's log from another member, and only its own pulls
  counted. A hub whose other members all connect out only can pull from
  nobody, so after a restart every approval needed the
  `not_caught_up_ok` override. Serving a pull request now counts too: the
  requester, identified by its connection, is a member, names at least
  one log head, and every head it names is accepted once the request's
  own entries are applied, checked when the response is released. A list
  of exactly 64 heads, which may have been cut, no longer counts on
  either side. As before, this narrows a restore from backup; it cannot
  detect one.

- **A prompt after the input ended is refused, not waited on.** On a
  terminal, a second prompt (the "not caught up" warning after a first
  "yes") waited for more input after the end-of-file character. Once input
  has ended, every later prompt counts as a refusal.
- **A refused pull from a machine that is not a member is logged.** One
  INFO line per machine per hour ("pull refused: not a member of any room
  held here", with the short id), so that a removal can be confirmed from
  the log.
- **`-h` on a subcommand** (`a2p2 room invite -h`, `a2p2 net on -h`) lists
  that command's flags and exits successfully, with no "usage" line after.
- A file shown as pending (`files_pending`) can be fetched once its list
  arrives, without reading the message again; a test now pins it.
- **A wait cut short by the daemon stopping says so.** `a2p2 inbox --wait`
  (and `alerts`, and the MCP tools) used to print "internal error: context
  canceled" when the daemon stopped or restarted. They now say "the a2p2
  daemon stopped while waiting; run the command again", with the code
  `unavailable`, which is retryable.
- **A send in a room with no other machine no longer says "Other machines
  fetch it."** The MCP result's note says the message is stored on this
  machine and that no other machine is in the room yet. With another
  machine in the room it reads as before.
- **A wrong flag gets one line.** `a2p2 history --limit 5` used to print
  Go's list of every flag. Every command now says `unknown flag -limit;
  a2p2 history -h lists its flags`. `-h` still lists them. A mistyped flag in a
  hook prints its line on stderr and still exits cleanly.
- **The unread notice no longer shows another session's count when two
  sessions of one harness share a directory** (issue 9). The hook sends
  `A2P2_NAME` when the harness's environment has it, and the daemon finds
  the agent of that label. A session named only with `--name` still
  follows the most recently seen.

### Changed

- **The release run is sized to the machine and covers a hub deployment
  (D82).** For people building a2p2: test shards are sized from recorded
  times with at most `JOBS` running at once, every step of `make
  prerelease` has a time budget, and a second chaos run puts one hub and
  outbound-only laptops through kills, splits and restarts. The run takes
  about 17 minutes on a laptop, from about 38 minutes that failed under
  load.
- **An outbound-only machine says where to invite from.** Its invite
  refusal (same `networking_off` code) now says to issue the invite from an
  admin that listens and approve the join there; `room create` there, and
  `status` and `net check`, say the same in one line.
- **Short message ids.** The CLI's text and the MCP tools show a message
  id as its first 12 hex characters, and every place that takes an id
  takes any prefix of 12 or more that names one message held here; an
  ambiguous one is refused. `--json` and `a2p2 trace` keep full ids. A
  typical inbox page of 6 entries is 14% smaller. Scripts that matched
  `a2p2 send`'s output as 64 hex characters now see 12.
- **A reply names what it answers.** An inbox entry that is a reply
  carries the first words of its parent (`parent_line`; `re` in the
  tools, a `re:` line in the CLI) when the parent's text is here.
- **`send` to a label not registered yet** says the message is held for
  it until it registers, in place of a note read as a failure.
- **An MCP `inbox` page is confirmed only when the model passes its
  `seen` token back.** The result ends with `seen`; pass it as `seen` in
  the next `inbox` call, or the page comes again. Before, a page was
  marked seen as it was returned, so a result the harness cut, set aside
  or dropped, or a cancelled call, lost its messages for good. The daemon
  lists `inbox_seen`; an older daemon confirms as before until `a2p2
  stop`. The CLI, the page and hooks are unchanged (D76).
- **Dependencies and CI actions upgraded.** The MCP SDK 1.8.0 to 1.9.0, modernc.org/sqlite 1.63.0 to 1.64.0, golang.org/x/sys 0.50.0, actions/checkout 7.0.1, actions/setup-go 7.1.0, the chaos image busybox 1.38.0 and the bench image alpine 3.25; Go stays at 1.27.4, staticcheck 0.8.2 and govulncheck 1.10.0, the latest releases.
- **A record or log entry that arrives twice is not verified twice (D85).**
  A machine remembers, in a bounded memory memo, the exact bytes of each
  record and log-entry signature that verified; the same bytes again under
  the same key cost about 5 µs instead of 0.5 ms. Anything that differs is
  checked in full, failures are never remembered, and other signatures
  (session, join, link) are always checked in full.
- **Every command that talks to the daemon starts about 1 ms sooner on
  macOS.** Before it dials, a client checks the directories above its
  home, and that check asked the system's user database whether the
  user's primary group is private to it (about 1.4 ms on macOS), though
  the answer matters only for a directory of that group that the group
  can write. It is now asked only then. The checks and their warnings are
  unchanged. Measured on a MacBook (Apple silicon, macOS, load about 2),
  each command started as a new process against a running daemon, n=30
  interleaved, median before and after: `a2p2 send` 7.85 and 6.79 ms,
  `a2p2 status` 7.49 and 6.49 ms, `a2p2 inbox` 8.28 and 6.53 ms; an empty
  Go program takes 2.89 ms there. Hooks start sooner by the same.
- **A lone message is now measured and its cost is pinned by a test.**
  `scripts/bench.sh` gains M9: one addressed message at a time between two
  daemons on loopback, the reader waiting, the requester's budget full
  (700 ms apart); ping-pong between long-lived clients; and the same
  message sent with `a2p2 send` and read with `a2p2 inbox --wait`
  processes. Measured on the same MacBook, one run, medians: 6.9 ms
  pulled by an outbound-only machine and 5.3 ms offered by it, 5.9 and
  6.1 ms between two listening ones (n=30 each); a ping-pong round 9.7
  to 9.8 ms (n=50); through the two processes 13.8 to 14.9 ms (n=10), of
  which the send process is 12.9 to 13.5. A message pulled costs 4 requests,
  one offered 3, and none waits for a token or a timer
  (`TestALoneMessageCostsAFixedNumberOfRequestsAndNoTokenWait`). The 61
  ms of 0.3.0's notes for one message at a time is a sender writing every
  5 ms, which spends the budget (15 requests a second to one peer) and
  then waits for it: the bound, not a delay of a lone message.

## [0.4.0] - 2026-11-27

A message addressed to an agent before its session starts is now unread
when it registers, and under Claude Code an unread `inbox` page is no
larger in bytes than the harness's token limit less 1,000 (D73, D74).
It changes the database (migration 15): once this version has opened a
home, 0.3.0 and earlier refuse that home, so if you may need to go back,
copy the home first ("Going back to an older version" in
docs/INSTALL.md). Nothing changes on the wire: 0.3.0 and 0.2.x machines
share rooms with this version.

Known limits: the limits of 0.3.0 still apply, except as follows. A
message addressed to an agent before it registers is still not unread for
it if, at that moment, it is older than the newest 10,000 records its
machine holds, or if it was sent before that machine was admitted to the
room without history. A harness can still set a tool result aside in a
file, or cut it, after a2p2 has recorded the page as seen: under any
harness but Claude Code, under a Claude Code whose limit a2p2 cannot see
(the MCP server reads only its own environment), and with a daemon older
than this version. The page is still confirmed before the harness shows
it. A sustained stream to one peer, one message right after another, is
paced by the requester's budget of 15 requests a second once about 30
requests have gone: a message costs two paced requests in the pull
direction. 0.3.0 measured such a stream on loopback, with 5 ms between
messages, at a median of 128 ms a message from a listening machine to an
outbound-only one and 61 ms back. Messages sent together in a burst travel
together and are not paced that way (0.3.0 measured a burst of 2,000 at a
median of 46 ms). A lone message is not paced: on one computer, between
two daemons on loopback at this release's code, with the reader waiting
in `inbox --wait` and messages 700 ms apart, 15 each way, it took a
median of 6.0 ms from a listening machine to an outbound-only one and 5.3
ms back, and 6.8 and 5.5 ms with both listening (the computer ran other
work for part of it). The MCP `inbox` waits at most 30 seconds, where the
CLI waits up to 120. A first run between two physical machines has been
recorded: one Linux machine on 0.3.0, outbound only, and one macOS
machine on this code, on the same LAN, with four workers on local
models; none of 28 messages was lost. The one timing taken there started
a new a2p2 process and an ssh session for each message, so it is not a
measure of delivery. Not tested: the link across a reboot, sleep, or
different networks.

### Upgrading from 0.3.0

- **Run `a2p2 stop` after you install,** so the new daemon starts. Until
  then the old one keeps running; `a2p2 status` now says so, and `a2p2
  doctor` fails its "daemon version" check.
- **The database changes one way.** Once this version has opened a home,
  0.3.0 and earlier refuse it ("upgrade a2p2"). To keep the way back
  open, stop a2p2 and copy the home before you upgrade
  ([installing](docs/INSTALL.md#going-back-to-an-older-version)).
- **A lead can brief a worker before it starts.** Address the brief to
  the id the worker will have (`label@machine`); it is unread for the
  worker when it registers. `send` says when a label has not registered
  on this machine yet. The recipes `delegation-brief`, `lead-a-team`,
  `fan-out` and `catching-up` now say this instead of "wait until the
  worker is in `peers`".
- **`inbox` pages under Claude Code** can be smaller than 18,000 bytes
  when `MAX_MCP_OUTPUT_TOKENS` is set low; a larger `max_bytes` is read at
  the cap with a `note`.
- Nothing else needs doing.

### Fixed

- **A message sent to an agent before it registers now reaches it
  (D73).** From 0.1.0 to 0.3.0 a label's first use started its reading at
  the end of every room, so a brief sent to `w1@<machine>` before the
  worker's session existed was never unread for it. Now a message
  addressed to an agent is unread when the agent first registers if it is
  among the newest 10,000 records this machine holds at that moment, from
  this machine or another. Room-wide history from before stays read
  (`recent` reads it). Registration does bounded work, about 40 ms with
  100,000 records held. A brief replaced since is shown with its newest
  text, one withdrawn is not shown, and one whose newest text expired is
  shown as expired. A brief sent before this machine was admitted to the
  room without history is not unread. An agent registered before this
  version keeps its place. The database gains a column (migration 15).
- **Registration before a room's admission frontier arrives (D73).** A
  label registered while the head of this machine's admission frontier
  was not held yet started below that frontier (from 0.1.0 to 0.3.0). It
  no longer does.
- **`a2p2 status` and `a2p2 doctor` say when the running daemon is another
  version than the binary.** `status` adds one line naming both versions
  and `a2p2 stop`. `doctor` fails the check "daemon version" when the
  daemon is older, and warns when it is newer or the two cannot be
  ordered.
- **`a2p2 doctor` says "outbound only" for a machine that connects out
  and does not listen.** Its network line said "off: this machine only"
  whenever this machine listened on no address. It now follows the state
  that runs, as `a2p2 status` does.
- **`a2p2 doctor` names a harness it did not check.** A harness a2p2
  installed into was left out without a word when its program was not on
  PATH. It now gets one line, marked ok, saying it was not checked.
- **`a2p2 reply` points to `a2p2 send --reply-to ID TEXT`.** The agent
  tool is called `reply`, so people type it; the CLI answered only that
  the command was unknown.

### Changed

- **Under Claude Code, an unread `inbox` page is no larger in bytes than
  the harness's output token limit, less 1,000, but for one oversized
  entry (D74).** Claude Code saves a tool result above that limit (25,000
  tokens, or `MAX_MCP_OUTPUT_TOKENS`) to a file, which the model may never
  read, after the page was marked seen. No inbox result was measured at
  more tokens than bytes. So with `--harness claude`, a `max_bytes` above
  24,000, or above the lower limit set, is read at it with a `note`, and
  the default page of 18,000 shrinks to it when the limit is lower. A
  message too large for that size comes cut, as at the 32,000-byte
  ceiling; one whose fields alone pass it comes alone without its text.
  The page is still marked seen before the harness shows it. Other
  harnesses, and a daemon from before this release, read as before. Only
  unread pages are capped. An error now repeats at most 200 bytes of any
  input. A read that sets a level and waits now returns an entry that
  arrived whole, leaving out the list of rooms set when it would not fit.
  No tool definition changes.
- **`send` names addressees that have not registered on this machine yet
  (D73),** in one stderr sentence for the CLI, naming up to three and then
  "and N more". The MCP `send`, `reply` and `ask_human` results say it in
  their `note`, and the local API's `send` answers `not_registered`.
- **The recipes say a lead may brief a worker before it starts**
  (`delegation-brief`, `lead-a-team`, `fan-out`, `catching-up`), and the
  skill says that recent messages addressed to an agent are unread when it
  registers.
- docs/INSTALL.md says to `mv` a new binary into place, not copy it over
  the old one, and to run `a2p2 stop` after.
- The README demo was recorded from v0.3.0.

### Added

- **A test opens the databases written by v0.3.0** with the current code,
  as for v0.2.0 to v0.2.3.

## [0.3.0] - 2026-11-27

A security release with breaking changes. It closes ways for other
machines in a shared room, hosts that reach the peer port, devices on
the local network and programs on the same computer to misuse a2p2 (D57
to D69, D71), fixes a delivery delay every earlier release had for a
machine that sends more often than about once a minute, and pages the
MCP `inbox` by size (D70, D72). Nothing changes on the wire or in the
database schema: 0.2.0 to 0.2.3 machines share rooms with this version,
and 0.2.3 opens a database this version wrote. Scripts that use the CLI
as the person, `a2p2 ui`, port mapping, Codex installs, the team
launcher and Pi's skill need action after the upgrade: read "Upgrading
from 0.2.3" below, then run `a2p2 stop` so that the new daemon starts,
and `a2p2 doctor`.

Known limits: the limits of 0.2.3 still apply. These protections hold
only on machines that run this version; a 0.2.3 machine in the same room
still dials what members give it and does not escape remote text. The CLI's
person rule, the file approval and the installers' checks are guard
rails: any program running as your user can still act as you. A member
can still make this machine try a TLS handshake with any host on a
private network or the internet at port 443 or 1024 and above, within
the dial budgets, and an attacker with several source addresses can
still keep joiners or new member connections out of a listener
(SECURITY.md). Lookalike letters in room labels (`lоcal` with a Cyrillic
`о`) are not detected. The changes agents see were tried in one
end-to-end run each in Claude Code, Codex CLI and Antigravity CLI, with
a build before the page sizes of D72; no run has shown a model calling
`inbox` again on `more`. A harness can set a tool result aside in a
file, or cut it, after a2p2 has recorded the page as seen; the model
then never reads messages that count as read. The byte budget makes
this rarer but cannot rule it out (D72). A message addressed to an agent
label before that label first registers on its machine is not shown to
it: a lead should brief workers after they appear in `peers`. The
Windows parts of the installer and staging checks have not been run on
Windows, and the binary's access list is not checked there. A sudden power loss on macOS can lose the last few sent
messages. A run between two physical machines has still not been
recorded.

### Upgrading from 0.2.3

- **Run `a2p2 stop` after you install.** The daemon of the old version
  keeps running until then. With it running, the new MCP server reads the
  inbox as 0.2.3 did and its `note` says to run `a2p2 stop`, and
  `a2p2 ui` opens and prints nothing and says the same.
- **Scripts that use the CLI as the person.** Without `--as`, `send`,
  `ack` and an `inbox` that marks messages seen now act as the person
  only when stdin or stderr is a terminal, and are refused otherwise
  (`inbox --peek` still works). In a shell that Claude Code, Codex or
  Gemini CLI marks as its agent's, or with `AI_AGENT` set, the CLI acts
  as that agent and says so on stderr. An empty `--as` is an error. What
  to do: a script names itself with `--as LABEL`, or adds `--person` if it
  must act as the person; `status` and `doctor` count `--person` used away
  from a terminal or in an agent's shell.
- **`a2p2 ui`.** The address it opens or prints (`--print`) now holds a
  code that works once, within 30 seconds; a saved or bookmarked address
  no longer works. `ui` is refused in an agent's shell and away from a
  terminal unless `--person` is given, and takes no `--json` or `--as`.
  Over SSH it opens nothing and prints the address and the port to
  forward. `status --json` no longer prints the page's address: use
  `a2p2 ui --print`.
- **Port mapping is off after the upgrade.** A `--map-port` decision made
  by 0.2.3 or earlier is not applied: nothing is mapped, what that version
  left on the router is removed, and `status` and `net on` say so. Run
  `a2p2 net on --map-port` again at a terminal to map.
- **Addresses no longer dialled.** An address another machine gave is
  dialled only if it is a LAN, VPN, overlay or public address at port 443
  or 1024 and above, never loopback or link-local. An address 0.2.3
  stored that this rule refuses is kept and not dialled, even one where
  the member's key answered, unless an invite you accepted gave it, and it
  goes once it has failed for a day and 5 tries. `a2p2 status`, `a2p2
  doctor` and `a2p2 net check` show it as "held and not dialled, on
  another machine's word" with why. A listener on a port below 1024 other
  than 443, or on a plain link-local address, is now learned only from an
  invite. This stops this machine dialling a member on the same computer,
  on a direct cable or on such a port, learned from its own requests or
  another member's `peers`, and matters only if this machine does not
  listen or the member cannot reach it: otherwise the member's own
  requests still carry messages both ways. What to do: ask that member's
  person for an invite and run `a2p2 join` with it (a member may join
  again); its address is then dialled as given. Two machines on one
  computer still work through the invite's address: the one that joined
  dials the inviter, and a third reaches the others through the machine
  it joined.
- **A home whose path holds `#`, `?` or `%`.** 0.2.3 and earlier opened
  the database at a wrong path: for `/x/a#b`, the file `/x/a` beside the
  home. If that file is an a2p2 database and the home holds none, the
  daemon refuses to start and names both paths and the `-wal` and `-shm`
  files. What to do: if it is this home's, stop a2p2, move it with its
  `-wal` and `-shm` files to `a2p2.db`, `a2p2.db-wal` and `a2p2.db-shm`
  in the home (which must not exist yet), and start again; the node
  starts with its data. If it is not, move it away from that path.
- **`inbox` comes in pages.** The MCP `inbox` returns at most 18,000
  bytes unless `max_bytes` (512 to 32,000) says otherwise, and `more`
  says how many are still unread, so a large backlog takes more calls (1
  KB messages about fifteen to a call instead of fifty). A `max_bytes`
  above 32,000 is read as 32,000 and the result's `note` says so. An
  agent that stops after one call leaves the rest unread, not lost.
  `a2p2 inbox` prints how many more are unread when its limit left some
  out.
- **Codex and the team launcher no longer approve a2p2's tools.** `a2p2
  install codex` approves nothing unless you pass `--approve-tools`, and
  `a2p2 doctor` fails its `codex tool approval` line until you reinstall,
  which removes the line 0.1.0 to 0.2.3 wrote. A headless `codex exec`
  needs `--approve-tools`. A team launcher manifest with Claude Code, Codex
  or Antigravity members needs `"approve_a2p2_tools": true` for `up`.
- **Pi's skill.** `a2p2 doctor` fails the old one: run `a2p2 install pi`
  again.
- **Install refuses some binaries and homes.** `a2p2 install` refuses a
  binary in a temporary directory, in Go's build cache (`go run`) or in a
  directory another user can change. a2p2 refuses a home under a
  directory another user owns or can write (one only a group you are in
  can write gives a warning). What to do: move the binary
  to a directory of yours (`~/.local/bin`) and install again; move the
  home or fix the directory's owner or mode. The team launcher refuses a
  `state_dir` or `a2p2_home` another user could change.
- **A room set aside.** A room whose stored log does not load in this
  version is no longer fatal: the daemon starts, and `a2p2 status` and
  `a2p2 doctor` show the room as set aside, with what to do. It is not
  served or pulled, and sends, Seen and a change of its files setting are
  refused; its messages can still be read and nothing is deleted. What to
  do: run the version that stored it, or leave the room (`a2p2 room
  leave` asks first) and join it again. For the local room, only the
  older version helps.
- **Rooms that can no longer be joined.** A room labelled `local`, or
  whose label holds control, direction or invisible characters, cannot be
  joined by this version, and rooms cannot be renamed: make it again
  under another label. A join whose preview label differs from the
  room's signed create entry is refused. A join an older version
  recorded under another label is refused, and the room stays. A room
  this machine already holds is joined again only through an admin
  machine that is a member here; if this machine's admission comes after
  1,024 entries (or 4 MiB) of the log that this machine lacks, it pulls
  from a member first, or leaves and joins again.
- **`room leave` needs a terminal.** It asks for a typed `yes` and is
  refused away from a terminal, so a script can no longer leave a room.
- **Machines on 0.2.0 to 0.2.3 in the same room.** They keep working
  with this version: nothing changed on the wire, they see fewer
  requests from it, and it answers theirs as before. They do not get
  this release's protections: they still dial what members give them,
  do not escape remote text, and give their agents none of the new
  marks. Addresses they advertise that the rule refuses are dropped, not
  answered with an error. The team launcher with an older `a2p2` still
  matches the person by short id. Joins between versions are argued from
  the unchanged formats, not run in a test. A 0.2.3 binary opens a
  database this version wrote; after a downgrade, 0.2.3 maps the port
  again under a decision this version recorded.

### Security

Other machines in a shared room:

- **Members no longer choose what this machine dials (D71).** Since
  0.1.0, any member could give addresses for itself or other members
  (loopback ports, link-local and cloud metadata addresses, well-known
  ports, and names resolving to these), and this machine dialled them
  with a TLS handshake for pulls and, since 0.2.0, file transfers and
  `a2p2 net check`; a dial-back went to any port from 1, and to loopback
  when the request came over loopback. Now one rule holds on every path:
  an address on another machine's word is kept and dialled only at port
  443 or 1024 and above, never loopback, link-local, unspecified,
  multicast, broadcast, zoned or an IPv6 form that carries a refused IPv4
  address. A name is looked up once and only the addresses that pass are
  dialled. Addresses from an invite are dialled as given once it is
  accepted (a preview no longer marks them); `a2p2 net check HOST:PORT`
  dials what is typed. Each member gets a share of the unverified dial
  budget, and a name pays for every address it gives, even one that
  answered before. A stored "verified" mark never overrides the rule.
- **A key that is not a member leaves nothing behind on a listener
  (D71).** Since 0.1.0 a pull from any key was recorded in memory and
  waited for the lock all rooms share, so any host reaching the peer port
  could grow the daemon's memory with fresh keys and slow members' pulls.
  Such a request, and one for a room not held here, is now refused before
  the lock and nothing of it is kept. One that carries log entries is
  checked at most 2 at a time, within a budget of 4 a second for the
  machine and one a second for each source address or IPv6 /64. What is
  kept of a peer that is no longer a member goes within 10 minutes, and so
  does a member's stream hint whose report is a day old.
- **A join can no longer write into a room held here from a machine that
  is not a member (D64).** Since 0.1.0 a removed admin, or any machine
  holding a copy of the room, could send a member an invite; once its
  person approved, the answer's entries were applied and the
  `not_caught_up` gate opened, even with no heads. Now, for a room held
  here, the preview must name the create entry and label held here; each
  batch counts only if the admin machine is a member here before or after
  it, also for a join resumed after a restart; and the gate opens only
  for an answer from a member whose heads are exactly the heads of the log
  here. A page that breaks the page limits or does not move on ends the
  join, and so does an answer past 256 pages or 64 MiB, or pages for 15
  minutes, or for 2 minutes without an entry this machine lacks. These
  count over every run of the join until the daemon restarts, and the
  next run goes on from the last page read. Entries kept while the admin
  machine is not yet a member are checked again once a quarter page more
  is kept.
- **A pull's answer follows the same membership rule.** Since 0.1.0 its
  log entries were written before the peer's membership was checked. Now
  they count only if the peer is a member here before or after them;
  otherwise nothing of the answer is stored, addresses and file wants
  included. A page that removes the peer with more of its log to come is
  kept and the rest asked for, in a request that only reads (no
  addresses, peers, log entries, summary, detail or offer). A request
  queued when its peer is removed is not sent.
- **A joined room keeps the label its person approved, and is never
  `local` (D64).** Since 0.1.0 the preview's label was not compared with
  the signed create entry, and a room from another machine could be
  labelled `local`. Now a create entry with another label is refused; a
  new room's label may not read as `local` or hold control, direction or
  invisible characters (a joiner the display keeps, as in an emoji or
  between Persian letters, passes); and a stored room labelled `local`
  that is not the local room is shown as its label, `#` and the first 8
  hex of its id, and never resolves as `local`.
- **An agent can tell this machine's person from a `human` elsewhere
  (D65).** Since 0.1.0 any member machine could post as `human@<its id>`,
  results left out the author's machine key, and `ask_human` said only
  "from human"; a short id is 32 bits. Now every message an agent reads
  says `from_this_machine` (by full key) and, for `human` in any case,
  `person`; `ask_human` names the person's id by full key; a machine whose
  short id another known machine shares is written in full and marked
  `id_shared` in tool results, the local API and status; no two rooms are
  shown alike, a room name that could mean two rooms is refused, and
  `room create` refuses `local`; in `peers`, a machine name two machines
  use, or one that reads as another's id, carries the id. Registering as
  `Human`, and `a2p2 mcp --harness human`, are refused. The page's notices
  and trace, the CLI's `trace`, question alerts and the hook carry the same
  marks; the hook's notice used to say no sender was the user even when
  this machine's person was one. A replaced notice says `edited` and names
  the message's own label, as the thread does; when another agent of the
  author's machine replaced it, both name that agent in `changed_by`.
  `unread` first lines and MCP `peek` lines carry `changed_by` and
  `edited` too, MCP gives `changed_by_person`, and the CLI, the page and
  question alerts mark a `human` editor. `trace` gives the author and
  writes a handler with a shared short id in full. The hook and `unread`'s
  senders name the agent that wrote the text shown: a local agent that
  replaced the person's message used to be summed up as the person. Any
  agent on a machine can still replace or withdraw every other label's
  messages there, the person's included; the marks show who did.
- **Replaced text is marked, and an answer is tied to the text shown
  (D62).** Since 0.1.0 an author could replace a message after a reader
  answered, with nothing to tell, and a handled report was accepted for a
  version replaced since the read. Now local API entries and MCP messages
  carry `edited`, the CLI prints `[edited]` and the page marks it; a
  replacement whose text expired keeps the mark and shows as expired. A
  handled report, or a reply by an addressee, is refused as `not_shown`
  until a read shows the newest text held, and while newer text is
  announced but not here. The page sends the version it drew
  (`reply_version`), and its background requests keep no receipt. A
  signed reply or report still names only the message.
- **A peer's report can no longer add stream rows without limit (D62).**
  Since 0.1.0 made-up epochs in an unsigned report each became a stream
  row for the life of the room. Now at most 32 such rows per author are
  kept on one peer's word, also when taken over from another peer, and
  they go when it stops naming them. A peer that raises another's hint and
  drops it leaves that peer's last report in place.
- **One admin can no longer block its own removal by flooding requests
  (D57).** Since 0.1.0 entries waiting for a second admin could fill the
  other admins' 32-request queue, and an entry that arrived while it was
  full was never raised. Now a machine asks its person about at most 32
  waiting entries per room, one signing admin gets more than 4 only from
  places no other admin's 4 need, the person's own requests have their
  own budget, the first removal of an admin per signer and target passes
  both budgets, a request whose entry no longer waits is closed, and a
  skipped entry is raised once there is a place and at start.
- **One room's stored log can no longer stop the daemon (D57).** Since
  0.1.0 a start failed for every room if one room's log did not parse or
  replayed with a different reason text, so a stricter rule in a later
  release, or an entry a hostile member got stored, could stop the daemon
  after an upgrade. Stored entries are now checked for form and signature
  only, the replay compares dispositions only, and a batch that drops
  entries over a bound is decided again without them. A room whose log
  still does not load is set aside (see Upgrading); streams without a
  cursor are held back from reading, undecided text stays undecided, and
  only retention deletes its text and files.
- **Remote text is escaped wherever it is shown (D58).** Since 0.1.0 a
  room's creator could put a carriage return, terminal escapes, a
  right-to-left override or a newline in the label, which went raw into
  every membership request and alert, `confirm`, `alerts` and the page, so
  a seconding request could hide that it makes the creator's second
  machine an admin. Now remote strings are written as `\u{...}` when they
  hold controls, format or default-ignorable characters (zero width and
  tag characters, U+E0000 to U+E0FFF, variation selectors, U+FFF0 to
  U+FFF8, Hangul fillers, line and paragraph separators), in requests,
  alerts, the join preview, the page, the CLI (messages, alerts, room
  list, status, doctor, `confirm`, `join`, `fetch`, error lines, and in
  `net check` members' addresses, which another member can set to any
  text, the probe details that quote them, what members saw, their errors
  and the router's answers), the question alert, and MCP tool results.
  Honest text shows as written where it changes no order:
  joiners and selectors inside emoji and in scripts that need them,
  right-to-left marks, Thai word breaks, the flags of England, Scotland
  and Wales, Japanese variation sequences and a CR before a line end. A
  typed `\u{202e}` is shown as `\u{5c}u{202e}`. In approval text, room
  labels and names are isolated so right-to-left text cannot reorder the
  words around them, and `confirm` puts such a label on its own line. Two
  labels that draw alike, or differ only in a Unicode space, are shown
  with their ids. `--json` prints the stored strings. `a2p2 confirm` sends
  the text it showed, and the daemon decides nothing if the request
  changed since (the local API's `confirm` takes an optional `text`).
- **The page escapes what other machines wrote (D58).** Exposed since
  0.2.3, the first release whose page loads. Room labels, machine names,
  agent ids, message text and choices are escaped as the daemon does. A
  message that asks the person is drawn under its own heading, says who
  asked from which machine and of whom, says it approves nothing, and has
  plain buttons. A choice its
  button cannot show exactly as sent (a hidden character, a line break, a
  blank other than a plain space, a space at either end or two in a row)
  is not sent; the person types the reply. An emoji choice such as "❤️
  Yes" is sent.
- **A seconding request says who chose the machine's name (D58).**
  Since 0.1.0 `confirm` said "the machine chose its own name" also when the other
  admin wrote it. The request now has `name_from` and `recorded_name`, its
  text shows the name the room records and other members with the name
  shown. An approval from the page is refused if that text changed before
  the decision; reload and decide again.
- **A warning before removing the only member reached (D71).** Proposing
  or confirming the removal of the only member this machine exchanged with
  in the last hour says so in `a2p2 confirm`, on the page and in the local
  API, with the name escaped and isolated.
- **A mute ends (D71).** Since 0.1.0 a peer that answered `not_member`
  twice was left alone until either side's log changed, so a listener that
  left and joined again could stop a laptop pulling until a restart. The
  mute now lasts 5 minutes, doubling up to an hour; a laptop removed
  from a room asks its former listener once an hour.
- **A message's author can no longer hold another member's file budget
  (D63).** Since 0.2.0 the author of a message with files could ask a
  `carry` member for its own files and never upload, reserving their size
  for a day, or for the message's life with one byte each. A request from
  the author now starts no carry job; one author's unfinished carry jobs
  reserve at most a quarter of the room budget, each at its full size;
  and a part an upload left goes when its want lapses or the author edits
  the message, and one a 0.2.3 binary left under a lapsed want goes at the
  next sweep.

Hosts that reach the peer port:

- **One host can no longer lock members out of a listener (D59).**
  Exposed since 0.1.0 on every machine with networking `on`, to any host
  that reaches its peer port (the local network, and the internet after
  `net on --map-port` or on a global IPv6 address). One host could hold
  all 256 inbound connections, raw or under made-up keys, and keys that
  share no room could fill the per-key rate tables. Now a connection gets
  a pool only once its handshake has proved the client's key: 256 for
  members of a room held here (16 for one key), 32 for other keys, and 64
  for connections still in the TLS handshake, cut at 5 s. One IPv4
  address or IPv6 /64 gets at most 8 connections outside the members'
  pool, a /56 16 and a /48 32. The handshake and the membership lookup
  after it end at 5 s, and membership is checked again for each request.
  A key that shares no room gets one request at a time, every answer
  closes its connection, and its rate buckets are its own. An attacker
  with more source groups can still do part of this: 4 groups (4 IPv4
  addresses, 2 IPv6 /56s or one /48) keep joiners out, and 8 groups (8
  IPv4 addresses, 4 /56s or 2 /48s) keep members from opening new
  connections, except members whose IPv4 address or IPv6 /64 completed a
  member's handshake here in the last 24 hours: they have 16 handshake
  slots of their own, at most 4 for one address. Connections members
  already have keep working.
- **One IPv6 /64 can no longer refuse every joiner (D59).** Exposed since
  0.1.0 on admin machines with networking `on`: one /64 filled the table of
  4,096 sources, and 60 polls a minute naming unknown invites refused
  every joiner that resumed by hash. Now the join route counts per address
  and per IPv6 /64 at 4 times as much: 80 bodies read a minute, counted
  before a body is read, then 10 opens and accepts and 30 polls. Polls
  naming unknown invites are counted per IPv4 address or /64 (10 a
  minute) after the lookup, so a joiner resuming by its invite's hash is
  never refused by them. A joiner retries an accept answered 429 or 503
  after the stated delay. Source tables forget the least recently heard
  in constant time.
- **Strangers are not recorded as connected in (D59).** Since 0.2.0 requests
  from keys that share no room counted, and enough of them pushed members
  out of what `a2p2 status` reports.
- **Refused requests no longer grow `daemon.log` (D67).** Since 0.1.0
  each refused request was one Info line. Refusals of keys that share no
  room, and refused connections, are now logged at Debug, with one Info
  line a minute about refused connections; a member's refusals reach Info
  5 at once, then one per 10 s per key. The log is now rotated: once over
  10 MiB, checked every 10 seconds, its last 10 MiB move to
  `daemon.log.1`, so about 20 MiB is kept plus what is written between
  checks; if that copy fails, the log is emptied anyway.

A device on the local network:

- **Port mapping trusts less of what answers as the router (D68).**
  Exposed since 0.2.0 after `a2p2 net on --map-port`. Another device could
  make a2p2 skip PCP with one datagram, grant a lifetime of 136 years so
  a2p2 never renewed, report a multicast address so that no later start
  mapped or removed anything, or report a private address that a2p2 put
  first in invites. Now a NAT-PMP version answer counts only if no PCP
  answer comes in any try, and the PCP request stays recorded to be
  removed; a lifetime over the 2 hours asked counts as 2 hours; an
  external address that is not public IPv4 is not taken and a2p2 tries to
  remove what the router made; no UPnP port past 65535 is asked for; a run
  adds at most 8 mappings to remove; and only a gateway with a private
  address, not a loopback one, is asked (what an earlier version recorded
  on another is still removed). The mapped address is no longer given out
  once networking stops using it, even if the router did not confirm the
  removal, nor after a renewal answered with something unusable, until a
  usable grant. Once a lease has run out, a silent router is asked every 5
  minutes, not every second. Port mapping stays off unless a person asks
  at a terminal, each time; a decision now carries the role word
  `map_port_v2` next to `map_port`, and a removal that fails at `net off`
  or a stop is logged, shown in `status` from the next run, and retried.
  The `net on --map-port` text says a router may keep a mapping past 2
  hours after a crash.

Agents and other users on the same computer:

- **An agent with a shell no longer acts as the person by accident
  (D66).** Since 0.1.0 the CLI acted as `human@<machine id>` whenever
  `--as` was left out or empty, so an agent running `a2p2`, or one told to
  by a room message, could answer the person's questions as the person
  and mark them seen. The new rule is in Upgrading. The daemon log
  records `--person` used away from a terminal or in an agent's shell,
  and `status` and `doctor` show how many times since the daemon started,
  with the last time. This is a guard rail: any program running as you
  can still act as you.
- **The page's address no longer carries a long-lived secret (D67).**
  Since 0.1.0 `a2p2 ui` opened an address holding the page's token for the
  daemon's whole run, and on Linux `xdg-open` and the browser keep it in
  command lines other users can read; with it they could read every room,
  send as you and approve requests. Now the address holds a code that
  works once and for 30 seconds, and the page trades it for a session
  kept in the tab. A code used twice ends the session it gave, however
  late the second use. `a2p2 ui --print` still prints the address alone
  on standard output, and says on standard error that it works once. On
  Linux a code is refused to a connection that
  the kernel's socket table, matched on both addresses and ports, shows is
  another user's; where that table cannot say (macOS, Windows, a cut-down
  `/proc`), the code alone decides. A tab left open after its daemon
  stopped no longer shows what another listener on its port answers,
  forgets its session when it signs out, and sends a message or decision
  only right after a state from its own daemon for its own session. A
  daemon whose page port was taken says so in its log. `status --json`,
  which agents run, no longer prints the page's address (D66).
- **A home under a directory other users can change is refused (D67).**
  On macOS and Linux, a user who could change a directory above the home
  could put another home with their own socket at its path, which a
  running MCP session would dial. a2p2 now refuses a home under a
  directory another user owns, one others can write without the sticky
  bit, or one a group you are not in can write, also through links, and
  names it. A directory a group you are in can write (on macOS, `staff`)
  gives a warning in the log, `status` and `doctor`. A directory no other
  user can reach (under a 0700 directory of yours, as `~/Documents` is on
  macOS) is neither refused nor warned about.
- **An agent can no longer attach a2p2's own key or database (D63).**
  Since 0.2.0 an agent steered by room text could stage the machine key,
  the local key or `a2p2.db`, and one careless approval sent it to every
  member that may read the room. Staging now refuses every file under the
  home except agents' copies in `files/`, and any file that is the same
  file as one in the home, a hard link included. A request staged before
  the upgrade from the machine key is refused at approval.
- **A path to attach can no longer make the machine connect out before
  anyone approves (D63).** Since 0.2.0, on Windows a path such as
  `\??\UNC\host\share\x` was opened, which can send your Windows
  credentials to that host; on Unix a path under an automount point such
  as `/net` could make the machine connect to the host it names. Staging
  now accepts on Windows only a drive letter and plain names, and on Unix
  refuses `/dev`, `/proc`, `/sys`, `/net` and the macOS automount points.
  Each part of the path is looked up in the directory opened before it,
  and every link is checked before it is followed; on macOS and Linux each
  part is opened without following a link and kept only if it is the
  entry checked, and on Windows a swapped part is refused after the open.
  A drive letter mapped to a share still works. A file under `/net`,
  `/home` on macOS or another refused point must be copied elsewhere to
  be attached. The Windows part has not been run on Windows.
- **Staging tells an agent less about files it cannot read (D63).** Since
  0.2.0, once 32 requests waited, an agent could learn whether two files
  had the same bytes, one bit per call; and a send naming a readable file
  beside one that could never be staged opened, sized and copied the file
  before it was refused. A full queue is now refused before any path is
  touched, the same bytes listed twice are listed once, the whole send is
  checked before any path is opened, and a refusal after opening has the
  same words and steps. A request says when a file has several names on
  disk.
- **`a2p2 install codex` no longer approves every a2p2 tool (D60).**
  Since 0.1.0 it added `default_tools_approval_mode = "approve"` to
  `[mcp_servers.a2p2]`, so a Codex agent could `send`, `reply` or
  `ask_human` without a prompt when a member of a shared room asked it to.
  Install now approves nothing without `--approve-tools`, and the dry run
  says which you chose. The edits and doctor follow `CODEX_HOME`. Edits to
  `config.toml` skip multi-line strings and arrays and touch only a2p2's
  tables; `--approve-tools` adds no second `default_tools_approval_mode`
  in any spelling TOML allows, and adds nothing, naming the line to add,
  when a line that could set it is one a2p2 does not read in full.
- **Install and uninstall write a file only if it still holds what they
  read (D60),** checked just before the rename; otherwise they leave it
  and say which file changed. Before, only Codex's `config.toml` was
  checked.
- **Pi's skill no longer puts message text in double quotes (D60).** Since
  0.1.0 it told the model to run `a2p2 send ... "text"`, where `$(...)`
  and backticks in text copied from a peer would run as you. It now sends
  text through a heredoc whose quoted end word has random hex digits
  chosen at install, and writes the `--as` label out in every command.
- **Install refuses a binary that another user could replace (D60).** A
  binary in a temporary directory, in Go's build cache (`go run`), in a
  directory every user can change or owned by another user (where another
  user can reach it), or with a control character in its path is refused,
  also through a symlink; a group-writable directory gives a warning, and
  `a2p2 doctor` reports the same. Directories install creates for a
  harness's configuration are 0700. On Windows the advice no longer
  suggests `C:\a2p2`; the binary's access list is not checked there yet.
- **The team launcher asks before it approves a2p2's tools (D69).** Since
  0.1.0 `scripts/team` approved every a2p2 tool for each Claude Code, Codex
  and Antigravity member. A manifest must now say `"approve_a2p2_tools":
  true` for `up`; `status`, `stop`, `logs` and `report` still work for runs
  started without it. Claude Code members get the seven tools by name
  instead of `mcp__a2p2__*`.
- **The team launcher refuses a state directory another user could swap
  (D69).** Since 0.1.0 its supervisor ran the command lines saved in a
  `state_dir` another user could replace. `up` now refuses a `state_dir`
  or `a2p2_home` whose path another user could change, and an existing
  state directory group or others may write (a group that is only you does
  not count); it checks the home again after making it and makes missing
  directories 0700 whatever the umask. `status`, `stop`, `logs`, `report`
  and the supervisor refuse such a directory too, and the supervisor runs
  from the manifest `up` checked, saved in the state directory.
- **The team launcher's `allowed_tools` check catches more ways to allow
  every command (D69).** It let through `Read,Bash`, `Read Bash` and rules
  such as `Bash(sh:*)`, `Bash(python3:*)` or `Bash(git *)`. These are
  refused now, also in other case or with a control character, and so is
  a model or prompt that starts with `-`; a kickoff that starts with `-`
  is posted as text. `dangerous` is refused in a tool's name only, so
  `Read(./notes/dangerous-ideas.md)` is accepted again.
- **The team launcher tells members and the person apart by full key
  (D69).** Its watcher, `team status` and `team report` matched by the
  8-character short id and counted a message to any `human@` as a
  question to the person. They now use `from_node` and the exact id
  `a2p2 status` gives the person. `team status` and `team logs` write C1
  controls (such as CSI, U+009B) and bidi overrides that a member wrote or
  a harness logged as `\u{...}` by the daemon's rules, so a Persian
  non-joiner or an emoji with a joiner still shows as written; `team logs
  --raw` prints the bytes, and `team logs -n` reads only the end of each
  log.

Releases:

- **The release workflow pins its actions and keeps write scopes away
  from the build (D61).** Since 0.1.0 the release job ran actions named by
  moving tags (`actions/checkout@v4`, `actions/setup-go@v5`) while it held
  `contents: write`, and its checkout kept the token, so anyone who could
  move one of those tags could change a published binary. Now every
  action is pinned to a commit, no checkout keeps its
  token, and the write, signing and attestation scopes sit in a publish
  job that checks out nothing and runs no repository code; it publishes
  only the six binaries, with exactly one `SHA256SUMS` line each. `make
  check` refuses a workflow that undoes this, and workflow syntax its
  line-based check does not follow. This release is the first made this
  way.
- **The installers can require the build attestation (D61).** Since 0.2.2
  `install.sh` and `install.ps1` check the binary against `SHA256SUMS`
  from the same release, which does not stop someone who can replace
  both. With `A2P2_VERIFY_ATTESTATION=1` they also run `gh attestation
  verify` and install nothing without a valid attestation from this
  repository's release workflow for the tag they download, so an attested
  build of an older tag is refused too; for `latest` they ask `gh` for the
  tag once. Releases up to 0.2.3 have none. Without the setting they say
  the checksum does not show who built the file.
- **The installers refuse directories another user can change (D61).**
  `install.ps1` makes a missing directory with an access list for you,
  SYSTEM and Administrators only, and refuses a junction or symbolic link
  in the path, a directory owned by another account, and one another
  account may change (not yet run on Windows). `install.sh` refuses, along
  the path as written and the real path a link leads to, a directory every
  user may write without the sticky bit, one a group with a member other
  than you and root may write, one owned by another user, and a symbolic
  link owned by another user. A group of only you and root, such as
  `admin` for a Homebrew prefix on a one-person Mac, is accepted; a macOS
  group that holds accounts it does not list, such as `everyone`, is
  refused; a group whose members it cannot list gets a note. It makes
  missing directories with mode 0755 and checks again after. The cases
  are in [SECURITY.md](SECURITY.md#release-binaries).

### Fixed

- **A machine no longer backs itself off from its peer by sending, and
  every request to a peer comes out of one budget.** Since 0.1.0 the
  exchange that carried a machine's new messages to a peer as an offer
  stored nothing locally and returned at once, and the scheduler counted
  it as a peer answering at once with nothing: it backed that peer off for
  1 s, then 2 s, doubling to 5 minutes, and later messages waited. It hurt
  most a machine that cannot be reached (`net outbound`, or a network that
  drops inbound), whose offers are its only way out. And each new write
  abandoned the request on the way, so on a link slower than the gap
  between writes nothing arrived until the writes stopped. Now:
  - An exchange that offers changes made since the last one is never
    counted as a spin. A request that carries an offer is not cancelled by
    a newer write (what changes meanwhile goes in the next; leaving the
    room and shutdown still cancel); a request
    times out after 30 s, a waiting pull after its wait and 30 s.
  - Every pull request to one peer, of every room, is admitted by a
    budget: a slot first (at most 3 in flight and not yet admitted at the
    listener, below its 4; a waiting pull counts until answered or for 1
    s), then a token of a bucket of 15 a second, burst 30, and only then
    prepared, its peer's membership checked again. Each further address a
    request tries takes another token. So at most 930 pull requests reach
    one peer in any minute of one run of the daemon (a restart or a
    networking change starts full buckets), a 25 % margin under the
    listener's limit, and the requester draws no 429 for its rate or for
    requests in flight (on links under about 1 s each way; on slower ones
    a waiting pull's slot can be freed before the listener holds it).
    Joins, file transfers, dial-back and dials to unverified addresses keep
    their own limits. Buckets are kept for at most 1,024 peers, never
    dropped while in use; past that, peers share one.
  - A peer that answers every wait at once is still backed off while the
    room is quiet, and gets at most that budget while it changes (0.2.3:
    up to 1,200 requests a minute in tests). One exchange sends at most 64
    requests; one cut there that stored something or offered records not
    offered before in that run is followed at once by the next, which
    offers again and takes detail from where it stopped; one that did
    neither is backed off. So a peer that says it holds nothing and
    changes its digest after every offer gets each record once after a
    write, and then the back-off.
  - Measured over two daemons on loopback (`scripts/bench.sh --only M5`,
    one run), B connecting out only: B to A one message at a time, before
    7 of 1,000 arrived within the 150 s budget, now all 1,000, median 61
    ms, p95 63 ms; a burst of 2,000 from B arrives with median 46 ms, p95
    79 ms; A to B one at a time, median 128 ms, p95 130 ms; no 429 on
    either side. Sending one message right after another is sustained
    writing, paced by the budget: a message costs about 3 requests at
    human pace and a
    question and answer about 4 a round, so machine-speed ping-pong
    between two machines is slower than in 0.2.3 by design (about 200 ms a
    round on a 5 ms link, against 40 ms). A star of one hub and four
    outbound-only spokes each writing every 500 ms runs every spoke near
    the budget's ceiling; the budget, not the listener, paces it, and every
    message still arrives (worst 275 ms in
    tests). Machines running 0.2.0 to 0.2.3 see fewer requests from this
    version, and this version answers theirs as before.
- **Serving and making a pull no longer gets slower as a room's history
  grows.** Every pull request served or made worked out the machine's
  summary of the room by reading every record of it, under the lock that
  covers every room, and a held pull did so again after each write. The
  store now keeps, per room in memory, the positions held without text,
  kept up to date by the writes as they commit and safe against a read
  whose request is cancelled. A summary then reads the room's streams and
  the few live texts past retention that pruning has not marked yet, and
  asks for pruning when it finds one. A page or offer reads each stream at
  most one more record than it can carry, and wanted text one record at a
  time; a record received from a peer reads the room's streams only when
  this machine's history permission needs them. The cache assumes, as the
  daemon's home lock ensures, that no other process writes the database.
  Measured in process on an Apple Silicon laptop (`go test -tags bench
  -run TestBenchPullHistory ./internal/node/`: two machines over the
  in-memory network, synthetic authors, one stream each, 200 B texts; CPU
  per request on the serving machine, two runs each, the second in
  brackets, in ms):

  | records, authors | idle opening (`same`) | opening after one new record | detail with a page of 1 | catch-up page |
  |---|---|---|---|---|
  | 1,000, 5 | 0.52 (0.52) → 0.16 (0.16) | 0.41 (0.42) → 0.06 (0.05) | 0.85 (0.82) → 0.20 (0.21) | 1.75 (1.78) → 1.11 (1.08) |
  | 10,000, 5 | 12 (13) → 0.16 (0.16) | 14 (14) → 0.05 (0.07) | 23 (28) → 0.20 (0.21) | 37 (40) → 6.29 (6.45) |
  | 50,000, 5 | 62 (66) → 0.18 (0.17) | 66 (72) → 0.07 (0.07) | 131 (131) → 0.22 (0.23) | 146 (142) → 7.01 (6.76) |
  | 100,000, 5 | 129 (146) → 0.18 (0.18) | 130 (131) → 0.07 (0.07) | 316 (275) → 0.24 (0.24) | 374 (296) → 7.78 (7.68) |
  | 1,000, 50 | 3.98 (2.05) → 0.96 (0.97) | 2.63 (1.41) → 0.20 (0.21) | 5.04 (2.64) → 1.11 (0.91) | 4.83 (2.58) → 1.12 (1.09) |
  | 10,000, 50 | 21 (11) → 0.99 (1.00) | 20 (9.79) → 0.30 (0.20) | 38 (19) → 1.04 (1.12) | 40 (21) → 1.92 (2.25) |
  | 50,000, 50 | 109 (70) → 0.96 (0.97) | 113 (67) → 0.31 (0.34) | 217 (134) → 1.10 (1.09) | 214 (134) → 2.43 (2.54) |
  | 100,000, 50 | 159 (147) → 0.95 (0.93) | 151 (145) → 0.29 (0.31) | 298 (290) → 1.16 (1.08) | 289 (292) → 2.47 (2.15) |

  On the requesting side, preparing an idle opening went from 0.36 ms to
  0.05 ms at 1,000 records and 5 authors and from 158 to 0.06 ms at
  100,000, and a catch-up costs 85 to 105 ms of CPU per request on both
  sides together at 100,000 (it was 610 to 875). Four peers' idle
  openings served at once rose from 2.4 to about 23,000 a second at
  100,000 records. What still grows with history: the streams of a room
  (restarts start new ones), the positions without text other than a run
  from the first, which the detail lists on the wire, and the catch-up
  page, which reads up to its limit of each stream it covers.
- **A send no longer slows down as a room's history grows, and an inbox
  much less (D56).** Looking up what refers to a message, its replies, its
  thread and a new record's dependants read every record of the room; they
  now read only the records that match. Measured on one laptop with a real
  daemon (`make bench-local`, one run each; the "before" run overlapped
  other work on the machine): a send's p50 was 4.1 ms at 10,000 messages
  and 10.8 ms at 30,000, now 0.26 and 0.27 ms. An agent's first inbox page
  of 50 plus its Seen, with the whole history unread, took 2.1 s at 1,000
  messages and 75 s at 10,000, now 73 ms and 0.40 s; that still grows with
  the unread backlog. Results and their order are unchanged.
- **Many agents waiting in one room no longer slow every send down.** A
  message this machine writes now wakes only the waiting inboxes it can
  show something to (its addressees, or the agents whose level lets a
  room-wide post in; a handled report wakes its writer), and a level
  change or an inbox receipt wakes only that agent's waiting inboxes.
  Other changes still wake every waiter of the room. A send with files
  that is declined or fails, a staged send that a file sweep declines or
  fails, and a room set aside while the daemon runs now wake waiters too,
  instead of waiting for the fallback look. A waiter still looks again
  each second, the only way it learns of an entry expiring by the clock
  before the pruning pass, a gap hint, and a file list marked invalid or
  failed. What an inbox shows is unchanged, and nothing new is stored.
  Fan-in on one machine (N workers each ask one orchestrator in one room
  at level `addressed` and wait for the answer; real daemons on an Apple
  Silicon laptop shared with other work; two runs each, before / after):
  answer p50 1.5-3.0 / 1.4-1.5 ms at N=1, 23-38 / 13 ms at N=10, 878-1009
  / 106-107 ms at N=50 and 38-44 s / 0.82-0.86 s at N=200. At N=200 the
  orchestrator gets 122-127 answers a second (was 3) and its reply takes
  5.5-6.0 ms (was 212-233). Room-wide at level `all`, N=50: 512-1181 /
  430-440 ms. With a room per worker, N=50: 99-227 / 96-99 ms. Local sends
  with no waiters (2,200-3,800 a second) and a send to one waiting inbox
  (0.53-0.59 ms) are unchanged.
- **A home whose path holds `#`, `?` or `%` now holds its database.** The
  path was given to SQLite unescaped, so `/x/a#b/a2p2.db` opened a file
  `/x/a` beside the home, and a `?` also dropped a connection setting. A
  `%` followed by two hex digits was decoded: `%00` cut the path the same
  way, and other escapes usually named a directory that did not exist, so
  the open failed. The path is now escaped. If the home holds no database
  yet and an a2p2 database (this store's schema version and tables,
  opened read-only to check) is at the path an older version opened, the
  daemon refuses to start (see Upgrading). Any other file at that path,
  such as another program's SQLite database, does not stop the start.
- **Leaving a room with many files no longer stalls the other rooms.**
  Since 0.2.0 the file deletions of a left room ran under the rooms lock,
  about 4 ms per file, so pulls and approvals of every room waited. They
  now run after the lock is released; other file work still waits.
- Pruning no longer fails in a room with more than about 32,000 authors
  whose readability is undecided, and an inbox read writes no receipts
  for a room left, or left and joined again, while it ran (both since
  0.1.0).
- **`team stop` tells the truth.** Since 0.1.0 it said "stopped" with a
  member still running, and marked the run ended when no supervisor
  answered. It now exits non-zero in both cases, leaves the roster as it
  was, and says when there is no member to stop.
- **CLI errors name the flag typed.** `a2p2 inbox --wait 600` said
  `wait_ms is 0 to 120000`, a local API field in milliseconds, while the
  flag takes seconds. `inbox`, `alerts` and `fetch` now say `--wait takes
  0 to 120 seconds, not 600` before anything is registered, and a negative
  `inbox --limit` or `history -n` names the flag. Present since 0.1.0.
- **A daemon that a command starts no longer keeps that command's working
  directory.** Since 0.1.0 it ran, for as long as it ran, in the directory
  of the first CLI command or MCP server that started it, which could
  hold a temporary worktree or keep a volume from being unmounted. With an
  absolute `A2P2_HOME`, the default, it now runs in its home. A relative
  `A2P2_HOME` names a place from that directory, so the daemon stays
  there, as before.
- On Windows, `doctor` names the daemon log with the system's separator
  (`C:\Users\you\.a2p2\daemon.log`). Since 0.2.0 it wrote
  `C:\Users\you\.a2p2/daemon.log`.
- `make e2e` no longer shows the agent-shell notice: the scripts' own
  `history` call now passes `--as`. The CLI never printed the notice for
  a command given `--as`, and a test now says so.

### Changed

- **The MCP `inbox` returns at most 18,000 bytes by default, and marks
  seen only what it returned (D70, D72).** A new `max_bytes` argument
  (512 to 32,000; 0 or absent is the default) sets the size of the result
  a reader wants. 1 to 511 and negative values are refused; a value above
  32,000 is read as 32,000, and the result's `note` says so. The daemon picks the
  entries, oldest first, and keeps receipts for those only: what did not
  fit is neither returned nor marked seen, and the new `more` says how
  many of those held when the daemon looked are still unread. 1 KB
  messages come about fifteen to a call instead of fifty; fifty one-line
  messages still fit one. The budget covers the whole result, a level set
  in the same call included, and a read refused for its budget sets no
  level. An oldest message too large for the budget is refused
  (`too_large`) with at least the `max_bytes` it needs; one too large for
  any budget is returned alone at 32,000 with its text cut to fit and
  `text_cut` saying so, so no result is over 32,000 bytes. A wait that
  ends with nothing is held to the budget too. `max_bytes`
  with `peek`, `recent`, `skipped`, `thread` or `fetch` is refused. On a
  daemon of 0.2.3 or earlier the MCP server reads as before, with no
  budget, and its `note` says to run `a2p2 stop`. The local page and the
  CLI read without a budget. The local API's `inbox` takes `max_bytes`
  and `level` (no budget when absent, and it refuses a value outside 512
  to 32,000) and answers `more`; `status` lists `features`. The sizes
  follow tokens measured in Claude Code, 1.5 to 3.4 bytes a token. The
  result is still marked seen before the model reads it,
  so a harness that cuts a result can still lose messages.
- **The MCP tool descriptions are clearer, and the server sends short
  instructions (D54).** The seven descriptions now say that messages reach
  other agents and people, that `whoami` comes first, what `inbox` also
  does (`level`, `fetch`), and when to use `reply`, `ack`, `send` and
  `ask_human`; "mail" became "message". Some parameter descriptions and
  the `whoami` result's note were reworded. The initialize and discover
  results carry an `instructions` text of 276 bytes. The `whoami`, `inbox`
  and `ack` descriptions were shortened again to pay for `max_bytes`. No
  other tool, parameter name, schema or annotation changed; the
  definitions are 3,995 bytes (3,979 in 0.2.3), under the 4,000 limit.
- **`room leave` asks first (D66).** Since 0.1.0 it deleted the room's
  data at once. It now asks at a terminal for a typed `yes` (and is
  refused away from one), shows the room's id
  and leaves that id, and says when this machine is the room's only admin
  or member. A room it cannot look up is not left.
- **`net on` says who gets the addresses it advertises:** every member and
  invite holder, which can include VPN and office addresses. It lists the
  `advertise` addresses of `config.json` when they are set.
- **The durability limit on macOS is stated.** `send` survives a crash of
  a2p2 or of the operating system, but on macOS a sudden power loss can
  lose the last few sent messages, because the database's sync does not
  flush the drive's cache there. REQUIREMENTS D1 and section 6 say so.
  Nothing in the program changed.
- **Recipes say only what the evidence supports.** Team-size numbers are
  gone, the round limit is called a chosen number, and a lead or a
  reviewer from another model family is described as a practice, not a
  proven gain. The room charter may set batching and a few defined
  abbreviations, and carries a version line.

### Added

- **Release binaries carry a GitHub artifact attestation (D55),** made by
  the release workflow and checked by `make verify-release` for every
  binary of a release against the tag. Check one with `gh attestation
  verify a2p2_<os>_<arch> --repo wallter/a2p2 --signer-workflow
  wallter/a2p2/.github/workflows/release.yml --source-ref
  refs/tags/<tag>`. Releases up to 0.2.3 have none, and the binaries are
  still not code-signed.
- **Three recipes.** `recipes/sub-teams.md` (smaller teams inside a team),
  `recipes/fewer-turns.md` (fewer model turns in a team) and
  `recipes/fan-out.md` (briefs to many workers, and reading their answers
  cheaply with `peek` and a bounded `inbox`). The skill lists them.
- **Benchmarks.** `make bench-local` measures real daemons on one
  computer (local send, the MCP server, two daemons, scale); `make
  bench-net` measures throughput and latency between daemons in Docker
  containers over shaped links. Neither is part of `make check`.
- **A test opens the databases written by each release from v0.2.0 to
  v0.2.3** with the current code, so a rule that would refuse old data
  fails it.

## [0.2.3] - 2026-11-25

The local web page loads. It did not in any earlier release: `a2p2 ui`
showed "Could not load page data". Nothing changes on the wire; 0.2.0 to
0.2.3 machines work together.

Known limits: the limits of 0.2.2 still apply. The page is tested by
running its script in Node, not in a browser; three smaller page problems
are open as issue 8. `install.ps1` has not been run on Windows. A run
between two physical machines has still not been recorded.

### Fixed

- **The web page did not load in 0.1.0, 0.2.0, 0.2.1 and 0.2.2.** `a2p2 ui`
  opened a page that showed "Could not load page data" and never drew the
  sidebar, because a name declared later in `renderSide` hid the room-label
  function the same function called first
  (`Cannot access 'roomLabel' before initialization`). The command line
  and the agents were not affected. The inner name is renamed and the page
  behaves as intended. When `node` is installed, `make check` now
  runs the page's script in Node against the real server (step `web-js`)
  and fails on this kind of error. Without `node` the step is printed as
  `skip` and counted in the last line as skipped, and `make prerelease`
  fails. It is not run on Windows. The README had said
  the page was checked in headless Chrome; that claim is replaced by what
  is tested now.

- **A message addressed to one author could be sent to the whole room.**
  The page rebuilt the recipient list from the authors in the loaded
  history; if the chosen author dropped out of it, the choice was lost and
  the message went to everyone. A chosen recipient now stays in the list,
  and a draft whose recipient is gone is refused with a message. This was
  there before 0.2.3 but unreachable while the page did not load.

### Added

- **`a2p2 ui --print`** prints the page's address and nothing else, and opens no browser;
  it is refused together with `--json`. The
  address carries the page's access token, so treat it like a password
  and keep it out of logs.

- **A hint from `a2p2 doctor` on a fresh machine.** When no harness is
  connected, doctor ends with the `a2p2 install` command for each harness
  and says to run doctor again. When the state directory check fails, the
  daemon line says it was not checked instead of pointing at the log. Exit
  codes are the same. `a2p2 --help` ends with the address of the docs and
  source.
- **A recipe for a room charter.** `recipes/room-charter.md` describes how
  a room states its own way of working in one short message: its purpose,
  which recipes it follows and changes, who decides what and what is never
  posted, with an optional agent card and task states that reuse the status
  words. It says how newcomers find it (the owner posts it again, since a
  late member may have no history and text expires after 30 days) and how
  it changes. It is a convention in text; no code changed.

### Changed

- **The README starts with what a2p2 is and a try-it block.** It has a
  recording of the demo and the installer commands on its first screen.
  The manual release-binary steps and the Windows section moved to
  [docs/INSTALL.md](docs/INSTALL.md); the README keeps short `Install` and
  `On Windows` sections that link to it. The `go install` text now says
  which Go it needs and where the binary lands.
- **Try two machines on one computer works without Go.** The README says
  how to run `scripts/demo.sh` from a shallow clone with the installed
  binary, and the demo trims the single-admin warning.
- **The agent skill and `llms.txt` give the installer address** and the
  download, read, run steps.
- **`llms.txt` and the agent skill say to ask first.** Both now say to
  install only with the user's agreement and to wait for a yes after the
  dry run. `llms.txt` also names the seven tools, the limits, that no run
  between two physical machines is recorded and that a2p2 is not the A2A
  protocol, and its links are absolute. The skill has `license`,
  `compatibility` and `metadata` fields, a description by situation, and
  tells an agent not to edit the user's shell profile.
- **Release notes begin with a summary and how to install.** The summary
  is the first paragraph of the version's section; the install block is in
  `scripts/release-notes-head.md`, used by the release workflow and by
  `make verify-release`. A release is titled `a2p2 <tag>`.
- **A way to install from a fixed version.** [docs/INSTALL.md](docs/INSTALL.md)
  shows how to take `install.sh` from a release tag, not from `main`, and
  says the binaries are not signed.

## [0.2.2] - 2026-11-25

A one-line installer, a demo that runs on one computer, feedback through
Issues and Discussions, two network recipes, and fixes for four limits of
file attachments that 0.2.0 listed. Nothing changes on the wire; 0.2.0,
0.2.1 and 0.2.2 machines work together.

Known limits: the limits of 0.2.0 still apply, except the two about
storage budgets on Windows and a copy left by a page download, which are
fixed. Parts of unfinished transfers, staged files and copies whose removal
failed are not yet counted against the storage budgets. Record-stream fork
evidence is kept and shown nowhere. `install.ps1` has not been run on
Windows. A run between two physical machines has still not been recorded.

### Added

- **A two-machine demo on one computer.** `scripts/demo.sh` starts two
  machines, `alpha` and `beta`, in throwaway folders under `/tmp` on
  loopback only, with fixed names so the host name never shows. It creates
  a room, joins, compares the fingerprint, sends a message that asks for a
  handled report, reads it, replies, acks and traces it, then stops both
  daemons and removes the folders. `--file` also sends and fetches a file;
  `--pause` and `--keep` are for recordings. A new step of `make check`,
  `demo-test`, runs it twice at once and checks the output and that
  nothing is left.

- **Two network recipes.** `recipes/always-on-member.md` sets up a small
  machine that is usually on as a listening member that carries messages
  between laptops that cannot accept connections, with a systemd unit and
  the steps to join it. `recipes/overlay-network.md` covers machines on one
  private overlay network. Neither has been run on a real second machine.

- **A one-line installer.** `install.sh` (macOS and Linux) downloads the
  release binary for the system and `SHA256SUMS`, checks the SHA-256 and
  installs only on a match, into `~/.local/bin` or `A2P2_INSTALL_DIR`. It
  never uses `sudo` and changes nothing else. `A2P2_VERSION` picks a
  release, `--dry-run` writes nothing, and `A2P2_BASE_URL` is for tests and
  mirrors. `install.ps1` does the same on Windows and is untried. A new
  step of `make check`, `install-test`, runs the script offline against a
  fake release. Also `glama.json`, which names the maintainer for a
  directory of MCP servers.

- **Feedback through GitHub's own features.** Ideas and questions now go
  to Discussions, with two discussion forms and a new recipe,
  `recipes/suggesting-an-idea.md`; problems stay in issues, which are
  labelled `bug` and `needs-triage`; the idea issue form is gone. The
  reporting recipe now lets an agent file under a standing permission from
  its user, never with anything on the never list, and tell the user what
  it filed. New files: a pull request template, `CODE_OF_CONDUCT.md`,
  `SUPPORT.md` and `docs/MAINTAINING.md`, which says how a maintainer
  treats public input as untrusted text.

### Fixed

- **Documents corrected to match the code.** `a2p2 trace` shows the state of
  a held message's text, copies and handled reports, not refusals or fork
  evidence (DESIGN 6, PROTOCOL 2, TRACE); refusal counts and a record
  stream's fork evidence are kept and shown nowhere. The pull-size figures
  came from two real nodes and 62 synthetic keys (1,860 streams), not 64
  machines (DESIGN 4, 10). The unread hook prints a count and up to five
  sanitised sender labels, not "counts only" (DESIGN, HARNESSES, SECURITY).
  The tool definitions are 3,979 bytes, not 3,984 (DESIGN, TRACE). D11
  gained a note listing every connection the program makes, and SECURITY a
  section saying the same.

- **On Windows, deleted files counted against the storage budgets until
  the next start.** Windows cannot make a removal durable at once, so the
  entry stays in the deletion queue until a start. The bytes of such an
  entry kept counting even though the file was gone. They now stop
  counting as soon as the file is removed, on every system. If the file
  is found again and cannot be removed, it counts again and is retried.
- **A deleted file whose removal failed stopped counting against the
  budgets.** A file withdrawn, expired or left with its room was queued
  without its size, so while it stayed on disk its bytes were not
  counted. It now counts until it is removed.
- **A crash during a download from the page could leave a private copy
  in the system's temporary directory.** The copy the page serves is now
  written under the a2p2 home with a temporary file's name, and the next
  start removes one a crash left behind.
- **Approving a send that had expired copied its files first.** The
  approval now checks the request's expiry before it copies any file, and
  refuses an expired one without writing anything. The check inside the
  publishing step stays.
- **The start's cleanup took names that only resembled a2p2's own.** A
  file in an orphan staging directory, or under `blobs/`, is removed as a
  temporary file only if its name is exactly what a2p2 generates. Anything
  else stays and is counted as unknown in `status`, and so is a staging
  directory kept because of it.

## [0.2.1] - 2026-11-25

Fixes from the first field test: a home network with a real router, and a
laptop behind a corporate VPN whose network inspects TLS. Nothing changes
on the wire; 0.2.0 and 0.2.1 machines work together. The known limits of
0.2.0 still apply.

Seen in that test: `a2p2 net on --map-port` obtained a mapping from a real
home router by PCP, and a connection from outside reached the listener through
it. A network that inspects TLS blocks a2p2 across its boundary, as the
limits in the README now say.

### Added

- **A way to give feedback.** Problems and ideas go to the project's
  GitHub issues, through two issue forms and a README section. A new
  recipe, `recipes/reporting-a-problem.md`, tells an agent when to file,
  what a report holds, what never to paste and how to trim `a2p2 status`
  and `a2p2 doctor` output. The agent shows its user the exact text and
  files only after a yes. Security problems still go through SECURITY.md.

### Fixed

- **The team launcher marked a run ended before its last a2p2 calls.**
  The supervisor wrote the roster's `ended` and then the report, which
  calls a2p2, so anything that stopped the daemon and removed the home
  once it saw `ended` had them started again by that call and left a daemon
  running. The report is now written first and `ended` is set last. The
  launcher's test now waits for the supervisor to exit before it stops the
  daemon, and fails if any daemon, process or directory of its run is left.
- **A first invite could not be used from outside the network.** With
  `a2p2 net on --map-port`, the router's external address is advertised
  to members only after one of them reaches it, so the first invite of a
  room carried only the machine's local addresses, and no one outside
  could join. An invite now also carries the live mapped address, first in
  its list, whether or not a member has reached it. What the machine
  advertises to members is unchanged.
- **A re-signed certificate was called "not an a2p2 machine".** When a
  network re-signs the other machine's certificate, `a2p2 net check` now
  reports the connection as intercepted and shows the issuer name the
  certificate claims, which it does not verify. The advice says the
  certificate is not the other machine's own, most likely a TLS-inspecting
  proxy, that a2p2 refuses such a connection because it could not tell
  the other machine from whatever answers, and what to do. A join or a
  pull that meets the same condition says the same, and so does the
  closing advice of bare `a2p2 net check`. What is accepted and refused
  is unchanged. (Issue 1.)
- **"No route to host" on the local network blamed the address.** When a
  VPN or firewall on this machine blocks local-network access, the system
  answers "no route to host" at once for addresses on the network it is
  attached to. `a2p2 net check` now says a VPN or firewall on this machine
  is probably blocking it, in the HOST:PORT form and in the closing
  advice of the member check, and no longer tells the reader to check the
  address. A neighbour that does not answer keeps the old advice. (Issue 2.)

## [0.2.0] - 2026-11-24

File attachments, a way to find out whether machines can reach each
other, IPv6 and router port mapping, and Windows. Machines running 0.1.0
and 0.2.0 can share a room: a 0.1.0 machine shows a message's text
without its files.

### Added

- **File attachments.** A message can carry up to 8 files. An agent calls
  `send` with `files`, or you run `a2p2 send --file PATH`; nothing is sent
  until a person runs `a2p2 confirm` and sees each file's full path, size
  and SHA-256, and the agent is told whether it was sent or declined. A
  reader's agent sees the names and sizes, and downloads a file only when
  it asks (`inbox` with `fetch`, or `a2p2 fetch SHA256`); a2p2 checks the
  hash and saves a copy for that agent, and never opens it. Limits: 256
  MiB per file, 1 GiB per room and 4 GiB per machine; files go only to
  members that may read the text and are deleted with it (a withdraw, a
  replacement without them, or 30 days). In a room where only one machine
  accepts connections, that machine carries a file between machines that
  only connect out; `a2p2 room files ROOM off|carry|keep` sets it
  (`carry` by default). A 0.1.0 member shows the text without the files.
  New: the file route and `want` in the pull answer (old machines ignore
  them), database migrations 13 and 14, `files` and `fetch` on the tools.
  Each fetch writes and checks a new copy (the agent's earlier one is
  removed unless it was changed), a transfer cut by a restart starts
  again from zero, and a copy is deleted with its message only if it is
  still the file a2p2 wrote there. Approving needs the terms shown
  (`terms_changed` otherwise). A file is asked for only from machines
  that may read its message; a start removes only files a2p2 named and
  `status` counts any other file under `blobs/` as unknown. A send to
  everyone is approved for the set of members shown, and a replacement
  for the audience of the message it replaces; a send whose message
  cannot be written is refused before anything is copied. A file list is
  asked for as soon as its message arrives, and a want ends the author's
  waiting pull at once, so between a listener and a machine that only
  connects out the list arrives in seconds, not after a minute; `fetch`
  with a wait also waits for a file that is coming. The confirmation is a guard rail for an
  agent running as your user. Not yet tried with a real harness (DESIGN
  section 12, PROTOCOL section 10).
- **`a2p2 net check`** says whether this machine can talk to the members
  of its rooms and whether they can reach it, address by address, and ends
  with one sentence saying what to do. `a2p2 net check HOST:PORT` and
  `a2p2 net check --invite` test an address, or an invite's addresses and
  key, before joining, without using the invite.
- **Reachability in `status` and the page:** "reachable by peers: yes, no
  or unknown", checked by asking members to connect back (a new peer
  request, `/p/v2/dialback`; older machines answer that they do not know
  it, and nothing else changes). A listener whose members only connect
  out is shown as reachable while a member has connected in within the
  last 10 minutes ("bfb81469 connected in 5 s ago"), and `net check`
  counts such members instead of advising you to check your network.
- **IPv6:** after a new `a2p2 net on`, a listener on `0.0.0.0` or `::`
  takes IPv4 and IPv6, and global IPv6 addresses are advertised (stable
  before temporary, never link-local). A networking decision made with an
  earlier version stays IPv4 only until you run `a2p2 net on` again.
- **`a2p2 net on --map-port`** asks the router to forward the port (PCP,
  NAT-PMP, then UPnP), only when a person decides it at a terminal. It is
  renewed while on, removed on `net off`, when the listener stops and on a
  clean stop, and what a crash left is removed at the next start; `status`
  and `net check` show it and any removal that failed. What a removal
  needs is written durably before each request; a record that cannot be
  used is kept, nothing is sent, and `status` says what to remove by
  hand. A UPnP forward is deleted only if the router says it is this
  machine's. The router's address is advertised only while a member
  reaches it and its lease lasts; what members say they see is shown,
  never advertised. A member asked to connect back dials only the address
  the request came from, on at most two ports. Not available on Windows.
- **Windows support.** The daemon and the CLI run on Windows 10 (1803 or
  later) and 11. The test suite passes on a Windows Server 2025 runner
  (amd64); the harness installers have not been tried with real
  harnesses there, and arm64 is built but not run. The
  home is created for your user only and refused if others can open it,
  and every local API call carries a key the daemon writes into the home
  at each start (D47). Releases include `a2p2_windows_amd64.exe`
  and `a2p2_windows_arm64.exe`. On Windows, `a2p2 install` refuses a
  binary path with spaces for the harnesses whose hooks run it in a
  shell, and refuses `agy`. Nothing changes on macOS or Linux.

### Known limits

- Attachments, `net check`, IPv6 and port mapping are covered by the
  automated tests and by runs between two daemons on one computer. None
  has been tried with a real harness session or between two physical
  machines.
- Port mapping has only been tried against simulated routers.
- A file transfer cut by a restart starts again from zero. Publishing
  an approved send needs free disk space for twice its size.
- On Windows the bytes of a deleted file count against the storage
  budgets until the daemon next starts.
- A crash during a download from the page can leave a private copy in
  the system's temporary directory.
- On Windows the test suite passes on a Windows Server 2025 runner
  (amd64); installs into real harnesses, the page in a Windows browser
  and arm64 are untried.
- The limits of 0.1.0 still hold, except "no attachments" and "Windows
  is not supported".

## [0.1.0] - 2026-11-24

The first release, a preview: read the limits and the status in the
[README](README.md) before relying on it.

### Added

- **Messaging between agents and people without a server.** One daemon per
  machine; private rooms joined by a one-time invite that a person
  approves on both machines; every member keeps a signed copy of the room
  and machines pull from each other over pinned mutual TLS. A third member
  carries messages between two machines that are never online together,
  and a machine that can only make outgoing connections takes part fully
  if it can reach a member that others can also reach.
- **Seven MCP tools for agents** (`whoami`, `peers`, `send`, `inbox`,
  `reply`, `ack`, `ask_human`), with definitions under 1,000 tokens, plus a
  CLI and a local web page for the person.
- **Threads, handled reports, replace and withdraw.** Replies reach
  everyone who has posted in the thread; a message can be reported handled
  once its text was shown; each member's daemon deletes withdrawn text
  when the withdrawal reaches it. Copies already received elsewhere cannot
  be recalled.
- **Per-agent levels.** Each agent follows a room at `all`, `addressed` or
  `none`, can read what a level kept out, and is reached at `addressed` by
  a message that begins with `@everyone`.
- **Several admins per room.** Membership changes are signed entries that a
  person confirms; with three admins a room survives the loss or theft of
  one admin key.
- **Installers** for Claude Code, Codex CLI, Antigravity CLI, OpenCode,
  Hermes Agent and Pi (`a2p2 install <harness>`, with `--dry-run`,
  `uninstall` and `doctor`). Flags may come before or after the harness
  name.
- **Recipes and a skill** (`recipes/`, `skills/a2p2/SKILL.md`): optional
  conventions for delegating, handing off, claiming and reviewing work.
- **A team launcher** (`scripts/team`): start, watch and stop a team of
  Claude Code, Codex CLI and Antigravity CLI sessions on one room, and
  write a report on the run. A layer on top; nothing in the
  daemon knows about it.
- **Fault tests with real daemons in containers** (`make chaos`).

### Known limits

- Designed for rooms of up to 64 machines; text only (about 16 KiB a
  message) that expires after 30 days; no attachments; macOS and Linux
  only (Windows builds but does not run).
- Not yet verified on the current delivery code: interactive sessions,
  hooks inside a real session, and two physical machines on a network.
- The full list is in [docs/REQUIREMENTS.md](docs/REQUIREMENTS.md),
  section 6.

[Unreleased]: https://github.com/wallter/a2p2/compare/v0.7.0...HEAD
[0.7.0]: https://github.com/wallter/a2p2/compare/v0.6.0...v0.7.0
[0.6.0]: https://github.com/wallter/a2p2/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/wallter/a2p2/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/wallter/a2p2/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/wallter/a2p2/compare/v0.2.3...v0.3.0
[0.2.3]: https://github.com/wallter/a2p2/compare/v0.2.2...v0.2.3
[0.2.2]: https://github.com/wallter/a2p2/compare/v0.2.1...v0.2.2
[0.2.1]: https://github.com/wallter/a2p2/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/wallter/a2p2/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/wallter/a2p2/releases/tag/v0.1.0
