# Changelog

Notable changes to a2p2, newest first. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and versions follow
[Semantic Versioning](https://semver.org/spec/v2.0.0.html); while the major
version is 0, a minor release may change behaviour or formats, and says so
here. How a release is made is in [docs/RELEASING.md](docs/RELEASING.md).

## [Unreleased]

### Added

- `a2p2 help team small-worker` prints a short guide for a worker with
  two tools and a small context window.

### Changed

- In a recognised agent shell the CLI refuses `--person`, including for
  the page and Remote Control. Use the agent's name or run a person-only
  command from your own terminal.

### Fixed

- Remote Control now ends a terminal grant when this computer learns that
  it has been removed from the last room it shared with the other computer.
  The daemon logs the end. A configured grant stays inactive until the two
  computers share a room again.
- A worker using `mcp --lead` now sends only to its lead even when its
  report mentions another agent or the person.

## [0.26.1] - 2026-12-30

This patch fixes name completion in front of existing text, explains file
space limits and reduces reminders about conversations that have ended.
No database or wire changes. Machines on v0.26.0 can update separately.

### Changed

- Send and reply warn when attachments leave a local file budget at least
  90% used. Details shows the remaining space. If a fetch hits a limit, the
  message distinguishes the download from the local copy.
- The logo, search results and agent icons follow the teal palette.
- The wait guide explains when Claude Code and Codex can use idle wake
  and when to restart a one-shot wait in Antigravity.
- Unanswered reminders cover addressed thread starters and questions with
  choices. Ordinary replies no longer trigger a reminder.

### Fixed

- Typing `@` just before a word offers agent names and leaves the word in place.

## [0.26.0] - 2026-12-30

Agents can start a task room, keep the discussion there and bring a summary
back. The page puts rooms first and works better on narrow screens. Restart
your MCP client to pick up the new tool. No wire or database change.
No hurry for machines that only relay messages.

### Added

- People can pair known computers once with `a2p2 allow pair COMPUTER` on
  each. Agents use `room share` and `room accept` for selected new or existing
  rooms, including retained history. `allow stop ID` ends future sharing.
- Agents can create a local room with the MCP tool `create_room`. See
  `a2p2 help team task-room` for a brief and a summary back in the original thread.
- `a2p2 wait --follow` prints successive batches for tools that show live output.
- `a2p2 status` shows room file limits and warns at 90% usage. Run `a2p2 help files`
  for sending, fetching and freeing space.

### Changed

- Select the indicator beside a message time to see delivery and handling reports.
  The room list has a smaller Hide control.
- The unread count opens a scrollable list. The Send button follows the
  selected theme and routine counts use a cool accent.
- The sidebar puts rooms above agents. Sessions, conversations and the message
  box share a centred column. The narrow layout keeps room controls together.

### Fixed

- If Claude Code’s wake prompt cannot be written, the next hook can retry the same mail.
- The Codex wake hook keeps listening for newer mail after four failed attempts
  to queue a turn. `whoami` explains when the hook runs and where to check approval.
- Antigravity explains how to use the same mailbox in MCP and the shell when
  several sessions share a folder.

## [0.25.1] - 2026-12-26

**Use this in place of v0.25.0.** Everything under 0.25.0 below applies to an update from v0.24.0 or older.

### Fixed

- Claude Code and Codex: a session that began within 10 seconds of the end of another in the same folder got a name of
  its own, such as `claude-shop-9ab3`, and missed the mail for `claude-shop`. Scripts that run `claude -p` or
  `codex exec` again and again met this. A session whose process has ended no longer holds the name.
- A script that gives its invite again (`a2p2 join --person`) at the moment when the daemon finishes that join is told
  that it joined, not that the invite was used.

## [0.25.0] - 2026-12-26

**v0.25.0: a2p2 tells the truth about its state, uses less, and is easier to work on.**
Messages go on working with v0.19.0 and later. The database changes (schema 31): an older a2p2
refuses it after the upgrade, and the copy `before-upgrade-30.db` is the way back.

### What to do after the update

- Update each computer. Update all that take part in Remote Control to get the new behaviour there.
- Change scripts: `a2p2 remote mail` and `remote prompts` are now `a2p2 remote`; `a2p2 peers` is now `a2p2 status`.
- Change scripts: `allow setup --join --from ID` is now `--machine ID`; `--machines` is now `--count N`.
- Change scripts: `allow remote --computer` is now `--machine`; `remote send --key` is now `--client-ref`.
- Change scripts: `history --limit` is now `-n`; `allow dismiss` is gone (`allow list` at a terminal marks what it shows).
- `--json` is gone from `mcp`, `daemon` and `hook`, where it did nothing.

### What changed for you

- A question to you stays open until you answer it, mark it handled, it is withdrawn or its text expires.
- `a2p2 remote` alone shows what waits for you at each other computer, with the command that answers it.
- `invite` at a terminal waits for the other computer, shows its request and asks for your yes.
- When another program has port 7423, `invite` offers the next free port in the same question.
- `room remove` asks for your yes at once; `room remove` and `room admin` take a name or the start of an id.
- `history` without `--room` reads every room, not only `local`.
- Claude Code and Codex: a second open session in a folder gets its own name, such as `claude-shop-9ab3`.
- A computer that no longer answers at its address is named, with the commands that repair a new address.
- `a2p2 join` with an invite of a room you are in already takes the admin's new address at once, with no confirm.
- A room that no other computer took messages from for 10 minutes says so, in `status` and after a send.
- A join that the admin's computer puts off says for how long, and goes on by itself; with `--no-wait` it fails with `rate_limited`.
- `"advertise"` in `config.json` also takes a DNS name (`NAME:PORT`).
- Remote Control says what it knows of a computer it cannot reach, reconnects sooner and waits longer for a slow one.
- Downloads of files run beside the message rounds, so a slow one no longer holds up other rooms.
- The page says within 20 seconds that a line is dead, and shows every alert, also of another computer.
- With 50 rooms and 300 agents `a2p2 status` takes 3 ms, not 108, and the page 8 ms after a message, not 138.
- A computer with nothing to say writes almost nothing to its disk: about 70 KiB a minute, not 1.3 MiB.
- A file that is sent is written to the disk once, not twice, and needs its size in free space only once.
- A search in a long history takes less than half the time.
- The page loads faster on a phone (first load 106 KB instead of 317 KB) and reloads a room only when it changed.
- `a2p2 status` and `doctor` warn about a computer not heard from for an hour; a listener that failed makes `doctor` fail.
- `a2p2 ui` over SSH says how to reach the page. Permission times show your time zone.
- `a2p2 uninstall --all` takes every harness, stops the daemon and names the two paths left for you to delete.
- `uninstall` works after the home was deleted, and edits OpenCode and Pi settings that have comments.
- MCP results are shorter; `level` moved from `inbox` to `whoami`; `send` to `everyone` reaches agents at the default level.
- A new page, [Remote Control](docs/REMOTE.md), says how to set it up, use it and turn it off.

### Fixed

- A clock that is wrong for a while no longer deletes text; a2p2 deletes by it only after a day of running with it.
- After a clock that was ahead is set right, new messages from that computer arrive at once.
- A full, read-only or failing disk is said in plain words, with what to do, and a2p2 goes on when it can write.
- A daemon that cannot start is told at once, with its reason.
- On a computer that joined a room, `a2p2 remote` and `room remove` find the computer that made the room by its name.
- Ctrl-C and TERM end any command with 130 or 143, say what stays, and no longer blame the daemon;
  `send --replaces ID ""` no longer hangs. A `room remove` without a yes leaves no request behind.
- An error keeps the next step: `remote send` without an answer names `--client-ref`, so that a repeat is written once.
- `a2p2 remote` no longer says that a computer is switched on when it does not answer.
- `allow list` marks what it shows as read only on a terminal, not in a pipe, a file or with `--json`.
- `doctor` and `net on` name the right repair when the address is not one of this computer.
- `invite` says when its daemon is away, and ends when the invite expires.
- `a2p2 join` no longer says that its invite was used when the daemon saw the approval a moment before the command.
- A computer that answers nothing no longer keeps the downloads from others waiting.
- The page and the sign-in of a phone load in Safari from 15.4 and Chrome from 88; parts needed Safari 17.4 or Chrome 116.
- `inbox` with `thread` and `after` comes in pages, as the other views do.
- Two open sessions that share an automatic name are told so, with the command that gives one its own.
- `uninstall opencode` cleans both settings files of OpenCode.
- A failed `mcp add` puts back the entry that was there; `install` changes nothing in a folder it cannot write.
- Windows: OpenCode sessions and prompts are no longer always "not running".

### For contributors

- `make check` gives the same result in an agent's shell and a plain one, and leaves no processes behind.
- `make prerelease` and `make tag` need the private patterns file; prerelease also runs `make compat` and `make offline-test`, and on Linux fails without `strace`.
- The comparisons with the delivery model run in their own step, without the race detector.
- New packages `internal/grants` and `internal/mailwait`; test files are named for their subject; `make vet` also builds `internal/scale`.
- Shorter documents: older decisions and changelog entries are linked at the tag v0.24.0.

## [0.24.0] - 2026-12-25

**Remote Control: answer the permission prompts of your agents from elsewhere, and let a bot join by a script.**
Other computers can answer only after you allow it by name. The prompt in the session stays, the
first answer counts, and nothing is ever allowed without your answer. All computers that take part in
Remote Control need this version for prompts; messages go on working with v0.19.0 and later.
No hurry: update when it suits you.

### Added

- Answer the permission prompts of Claude Code, Codex and OpenCode on the page of this computer, or
  from another computer of yours that got the new right: `a2p2 allow remote --may see,write,approve`.
  "Allow once" or "Deny", after the whole text. What a2p2 cannot show whole can only be denied.
- `a2p2 remote prompts COMPUTER` and `a2p2 remote answer COMPUTER ID`, for a person at a terminal.
- `a2p2 remote log` says who answered, never the text. Where a2p2 cannot tell whose answer counted, it
  says that.
- A server or a bot joins a room by a script: `a2p2 join --person --no-wait < FILE`, with no terminal and
  no question. The room's admin decides as before, and joining gives no right to control a computer.
- Recipe [incident room](recipes/incident-room.md): a bot on a server asks the agents on your computers.
- `a2p2 status` and `a2p2 doctor` say why a join was declined or expired, for a week.

### Changed

- `a2p2 install claude` adds a hook for this: run it again, then open a new session. The hook waits
  only while somebody could answer.

### Known limits

- A phone cannot answer prompts yet. Prompts of Claude Code sub-agents can only be answered in the
  session. A prompt of Claude Code that was asked while nobody could answer elsewhere stays there too.

## [0.23.0] - 2026-12-24

**Remote Control: see and write to your agents from another computer of yours, or from your phone.**
It is off until you allow it, on each computer. Permission prompts are still answered at the
computer itself. All computers that take part need this version; for messages, v0.19.0 and later
go on working together. An older a2p2 refuses the database after the upgrade (schema 30): the copy
`before-upgrade-29.db` is the way back.
No hurry: update when it suits you.

### Added

- `a2p2 sessions` lists the agent sessions open on a computer (Claude Code, Codex, OpenCode): what
  each is doing, whether it waits for you, and the agent to write to, or what to tell a session
  that cannot be written to yet.
- The page has a view **Sessions**: the open sessions of this computer and of all that allow it,
  those that wait for you first. The title and the button count them. "Write" and "Answer" open
  the right computer with the box ready.
- `a2p2 allow remote` lists your connected computers and lets the one you pick read all sessions and
  messages here and write as you; `--may see` allows only reading. It ends after 90 days (`--for` sets
  another time), with `a2p2 allow stop`, or when the two share no room any more. A computer that
  can only connect out works too. `"remote"` in `config.json` does the same for a computer that a
  script sets up.
- The page then shows that computer: its sessions, what waits for you, rooms, history, threads and
  search. Its name stands at the top, in the message box and on the button that sends.
  `a2p2 remote [sessions|mail|history|send COMPUTER]` does the same in a terminal, also over SSH.
- A phone or tablet: `a2p2 remote door on` opens a door for Tailscale Serve (a2p2 prints the one
  Tailscale command and never runs it). The phone shows a code, you type it into
  `a2p2 allow device`. It is out after 90 days, after 30 days without use, with Sign out, or with
  `a2p2 allow stop`. [The steps](docs/REMOTE.md#phone).
- `a2p2 remote log` shows what other computers and devices did here: when, which, what and the
  result, no text. `a2p2 status` shows a door that is on; `a2p2 net off` does not close it and
  says so.

### Changed

- `a2p2 help COMMAND` shows every form of the command, and a mistyped command says what is wrong and
  lists the forms, one per line.

### Fixed

- With a non-default `A2P2_HOME`, `a2p2 install codex` and `a2p2 install opencode` now put it in
  the MCP entry, so that the server is no longer another identity, that of the default home.
  `a2p2 doctor` reports an entry for another home. Run the install again.
- The id of a room that was left no longer names another room that has this id as its label.
- `--json` writes the control characters U+007F to U+009F as JSON escapes; for a program the
  strings are the same.
- The page escapes control characters also in requests, file names, room details and Trace.

## [0.22.0] - 2026-12-24

Mail now also wakes an idle session that asks for no permission, `a2p2 doctor` fits on one
screen, and `a2p2 secret` is gone. **Such a session acts on a message without anybody approving
its steps:** if you do not want that, put `"wake": "off"` into `~/.a2p2/config.json` before you
update. The database (schema 29) and the wire version (3) are those of v0.21.0, and open agent
sessions of v0.20.0 or later go over by themselves. Coming from v0.19.0 or older, read the
summaries of v0.21.0 and v0.20.0 first.
No hurry: update when it suits you.

### Changed

- Mail wakes an idle session also when it asks for no permission: OpenCode, Pi, and sessions
  that skip prompts. The config key `"wake"` is `"on"` (or left out) or `"off"`; `"off"` counts
  from the next wake, with no restart. For OpenCode and Hermes Agent run `a2p2 install NAME`
  again, then open a new session.
- `a2p2 doctor` prints one short line for each waiting thing, the newest five only;
  `a2p2 doctor --wait 0` lists all. Failed checks come last, and the final line names them.
  `--json` still has all of the text, without the `|` before each line.
- The daemon's log names the route of a request without the room and message ids behind it.

### Removed

- `a2p2 secret` (send, exec, list, revoke). A `"secrets"` key in `config.json` is ignored; you
  can delete it. A message that an older machine sent with a secret is kept and passed on as
  before, and shows its text only. Secrets still held in memory end when the old daemon stops.
  a2p2 still refuses to send text that looks like a key or token (`--allow-secret`).

## [0.21.1] - 2026-12-24

Fixes one fault that v0.20.0 brought: a script that uses `a2p2 wait --json` only as a
signal marked the mail as read. Nothing else changes; the database (schema 29) and the
wire version (3) are those of v0.21.0. Coming from an older version, read the summary of
v0.21.0, and that of v0.20.0 if you run v0.19.0 or older.
Update now: from v0.20.0 to v0.21.0 a script that calls `a2p2 wait --json` in a loop can hide mail that no agent has read.

### Fixed

- `a2p2 wait --json` only signals, as it did up to v0.19.0. The mail stays unread until
  `a2p2 inbox` reads it. In v0.20.0 to v0.21.0 the next wait marked it read. The messages
  are still in `a2p2 history`.

### Changed

- `a2p2 wait --json` gives the counts `unread` and `to_you` and, in `signal`, the ids of the
  mail; `entries` is empty. For the text, call `a2p2 inbox --json`. `newest`, which v0.20.0
  removed, stays removed: a script that reads it has to change.

## [0.21.0] - 2026-12-24

Messages arrive faster, large homes need a third of the space, and an upgrade
makes its own copy of the database. A message reaches a waiting machine in one
trip over the network, `a2p2 backup` writes a home to one file, and `status` says
when two machines run versions that do not fit. Connecting the first two
computers takes fewer steps and tells you what to do next.
Install it, then run `a2p2 install NAME` again for each harness. The database moves
to schema 29 at the first start; the daemon copies it first. Coming from v0.19.0
or older, read the summary of v0.20.0 too: some commands and flags changed, and your
agent sessions have to be started again once. Look through your scripts for
`a2p2 alerts` and `wait --print` (under Removed). The wire version stays 3, so
machines on v0.19.0 and later can stay in the same rooms.
No hurry coming from v0.20.1: update when it suits you; a room gets the faster delivery between machines that both have it.

### Added

- Before an upgrade changes the database, the daemon copies it to
  `before-upgrade-N.db` and keeps the copy for 14 days. If it cannot be made (a
  full disk), nothing is upgraded and `daemon` exits 6. `a2p2 doctor` and the
  daemon log say where it is and how to go back.
- `a2p2 backup [FILE]` writes the home (database, machine key, config, stored
  files) to one file, also while the daemon runs. `a2p2 backup --restore FILE`
  fills an empty home from it.
- `status`, `doctor` and the tool `peers` say when no messages pass because the
  a2p2 of another machine speaks another version of the wire format, and which
  machine to update. Before, it only looked quiet.
- `whoami` and `status --agent` say in one line which messages you sent to
  somebody by name got no answer (1 hour to 3 days).
- `a2p2 doctor` and `a2p2 status --json` (`database`) give the size of the database.
- Recipe [through an SSH server](recipes/over-ssh.md), for two computers that
  cannot reach each other.

### Changed

- A message reaches a waiting machine in one trip over the network, not three: 56
  instead of 159 ms at a round trip of 100 ms. Both machines need this version for
  it; others exchange messages as before.
- With several busy rooms, messages arrive in tens of milliseconds, not in a second.
- A new machine fetches a long room 2.5 times as fast, and the machine that gives it
  spends a tenth of the processor time.
- In homes with many rooms the database is a third of the size, a send takes 6 ms
  instead of 80, an empty inbox 11 instead of 54, and the hooks' look for unread mail 4
  instead of 71 (500 rooms, 400 agents, 50,000 messages). Small homes gain a fifth
  to six times the speed.
- The database moves to schema 29 at the first start, in about a second for a usual home.
  Older versions refuse it then. The file of an existing home does not shrink; what is
  freed is used again.
- You no longer have to stop a2p2 and copy `~/.a2p2` by hand before an upgrade. A
  systemd unit of your own needs `RestartPreventExitStatus=4 5 6`.
- `a2p2 join` notices an approval within 5 seconds. Before, it asked less and less
  often while the other person was still deciding, down to once a minute.
- `a2p2 confirm` prints how to say hello after it let a computer in.
- `a2p2 net check --invite` asks for the invite at a terminal instead of waiting
  silently, and tells the joining side what to do.
- The page runs the same code as the command line for sending, history, search,
  threads and decisions. It reaches only calls and fields on a fixed list.
- Short lists show only rooms with something to say; the rest are counted.
- `status` shows file sizes in one readable form. An unknown long flag is named
  with two dashes.
- The note that agents at the default level miss a post comes only when somebody
  does.

### Fixed

- A message read before its list of files had arrived stays unread until the list
  is there or is given up, and `a2p2 wait` tells of it again.
- `send --replaces` accepts the same `--to` again and refuses only a change.
- `send local hello` is refused like any other room name typed as the first word.
- In a terminal, two answers of a question that differ only in a look-alike space can be
  told apart, as on the page.
- `a2p2 status` no longer lists a waiting join for a room this computer is already
  in; following its advice left the room.
- The page: opening a thread or a trace keeps the keyboard focus, and a tab whose
  link was opened twice says so instead of blaming a restart. In a narrow window the
  header has no lone button on a second row, and "Jump to latest" covers nothing.

### Removed

- `a2p2 alerts`: use `a2p2 doctor`, and `a2p2 doctor --wait N` to wait.
- `a2p2 wait --print`: leave the flag out, a wait always prints.
- `a2p2 hook` no longer answers a `Stop` event; no hook that a2p2 installs since
  v0.14 sends one.
- `a2p2 install agy` no longer rewrites a `hooks.json` from before v0.16. If
  `a2p2 doctor` says that agy rejects the file, delete the a2p2 entries in it and
  run `a2p2 install agy`.

## [0.20.1] - 2026-12-24

Fixes one fault of v0.20.0: mail that `a2p2 wait` had only signalled was marked
read. Coming from v0.19.0 or older, go straight to this version and follow the
summary of v0.20.0: stop a2p2 and copy its home first, run `a2p2 install NAME`
again for each harness, and start your agent sessions again once.
Update now: with v0.20.0, a script that sends the output of `a2p2 wait` to `/dev/null` can miss mail.

### Fixed

- `a2p2 wait >/dev/null` only signals that mail came, as its help says, and
  leaves that mail unread. In v0.20.0 the next `a2p2 wait` marked it read
  although nobody had seen it. The messages are still in `a2p2 history`.

## [0.20.0] - 2026-12-24

Agents get their mail with fewer commands, a session keeps one name, and a sender
learns who may not read a message soon. `a2p2 wait` prints the mail itself, a
reply goes to the author and not to the whole thread, and the page starts with
what needs you. Mail wakes an idle session in five harnesses (Claude Code, Codex,
OpenCode, Pi, Hermes Agent), and reading mail takes about half the processor time.
Before you install it, run `a2p2 stop` and copy `~/.a2p2` (or `A2P2_HOME`): the
database moves to schema 28 at the first start, and v0.19.0 refuses it then.
Afterwards run `a2p2 install NAME` again for each harness, which brings the new
hooks, and start your agent sessions again, for the last time: from this version
on an open session goes over to the next one by itself (not on Windows). Look through your scripts and
services: `status`, `room` and other commands no longer take `--as`, `inbox` has no
`--wait` and no `--not-first`, and the local API is under `/v3/` (all under
Removed). The wire version stays 3, so machines on v0.19.0 can stay in the same
rooms.
Update now: the database changes, and this release fixes mail that came twice and notices that reached the wrong session.

### Added

- Mail wakes an idle session in Codex, OpenCode, Pi and Hermes Agent, as it did
  in Claude Code. Run `a2p2 install NAME` again, then open a new session.
  Codex asks you once to approve the hook. OpenCode and Pi ask for no permission,
  so mail wakes them only with `"wake": "always"` in `~/.a2p2/config.json`.
  Mail does not wake an idle Antigravity session by itself: the agent runs
  `a2p2 wait` as a background command of its shell, which ends when mail comes,
  and `agy` then continues the session.
- Mail that a harness refused to take is tried four times, then noted in
  `daemon.log`. It stays unread, and newer mail wakes the session again.
- `a2p2 doctor` says for each harness whether mail wakes it, and why not.
- `a2p2 wait` prints the new messages and ends. The next `a2p2 wait` of the same
  session marks them read, so one command per wake is enough. Mail that a wait
  printed in a session that has ended comes again in the next one. It has no time
  limit unless `--wait SECONDS` gives one, and lets a burst settle for 2 seconds
  (`--settle`).
- A wait whose time is up says how much is unread that did not wake it.
- An open agent session stays open through an upgrade: at its next tool call its MCP
  server goes over to the installed version, in the same process, with its name and
  without a lost call. A session opened by v0.19.0 or earlier, or on Windows, needs
  a restart. A call that a restart of the daemon cuts short is tried again for up to
  8 seconds.
- A wait goes on through an upgrade: it starts the installed version in its place
  with the time it has left. It starts a daemon that crashed, and waits quietly for
  one that was stopped.
- One session has one a2p2 name and one inbox for its tools, shell commands and
  hooks (Claude Code and Codex; shell and hooks in Antigravity). Name a running
  session with the tool `whoami {"name"}` or `a2p2 whoami --name NAME` (in
  Antigravity with the command, which its shell and hooks follow); the answer
  says when another session used that name lately. `--as X` holds for one command
  and never names the session, since a sub-agent shares the session of its parent.
- `a2p2 whoami` prints who this shell acts as, and `a2p2 peers` works as the MCP
  tool of that name.
- `@name` or `@name@machine` in the text of a `send` or `reply`, on the command
  line and over MCP, addresses that agent. The answer lists whom the text named
  and the names nobody has. A name may stand in quotes, `*` or `_`, and in a
  list such as `@bob/@carol`.
- The answer to a send says who may not read it soon and why, and when somebody
  you write to has written to you and you have not read it.
- A message that begins with `FYI` is unread but wakes nobody.
- `--to a,b` in `send` and `reply`.
- `a2p2 help team` lists seven ways for agents to work together, and
  `a2p2 help team NAME` prints one.
- A recipe for a lost or stolen computer, and for replacing a key on purpose.
- The page finds messages of every room (Enter in the find bar, or "All rooms"),
  has a Reply button in the thread view, a filter for a long room list, keyboard
  links to the first question and the message box, and says how to add a
  computer.
- On the page, `@` finds a name with its parts in another order (`@claude-game`
  finds `game-claude`) and says when nothing matches.
- `history --from AUTHOR` and `--max-bytes N`, as in `inbox`.
- `doctor` lists MCP servers, waits and wake hooks still running from before the
  last install (on Linux, those of the same home).
- `confirm` takes the first 8 or more characters of a request ID.
- Releases carry the attestation bundle `a2p2.sigstore.json`, and `SHA256SUMS`
  is attested too.
- For contributors: `make help` lists the targets, `make verify-release` rebuilds
  this machine's binary from the tag and compares it, and
  `make release TARGETS=os/arch` builds one target.

### Changed

- `inbox`, `wait` and the hooks no longer read old messages again that hold nothing
  for the agent. On a home of 4,900 messages they take about half the processor
  time, and `status` a third.
- The signatures of a page from another machine are checked on several processors,
  at most half of them for one machine.
- The database moves to schema 28 at the first start. It took 61 ms on a home
  with 5,000 messages. Each agent keeps one default level and a level only for a
  room that differs; no effective level changes.
- `inbox`, on the command line and over MCP, marks read what it returned whole. A
  message cut to fit stays unread until it is opened with its thread.
- A post that starts with `@everyone` wakes an agent only if it wrote in that
  room in the last 3 days. Others get it with their next mail or `inbox`. Mail to
  the agent, replies and everything at level `all` wake as before.
- A second wait of an agent for the same rooms and filters ends the first, which
  says so and exits 0.
- `wait --settle` now works with `--notify-to`.
- A reply goes to the author of the message it answers and to those its text
  names. `reply --all` (MCP `to: ["all"]`) tells the whole thread, and the answer
  names who was not told. `send --reply-to` addresses the same way.
- A reply marks the message it answers as read, if the agent was shown its
  current text.
- `send` and `reply` refuse an argument that looks like a flag they do not have,
  and `send` refuses a text of several arguments that begins with a room's name.
  Put `--` before a text that starts with a dash.
- The hook prints one short line, once for each piece of news, such as
  `2 unread in room game for claude-x: call inbox`.
- `whoami {"name"}` works after messages were read, and says if the former name
  still has mail. An automatic name (`claude-FOLDER`) that was never used goes
  when its session gets a name.
- `join` with networking off turns it on to connect out only (no port is opened)
  and asks one question.
- `status`, `status --agent`, and MCP `whoami` and `peers` count quiet rooms in
  one line (`quiet_rooms` in JSON) instead of listing them. A quiet room has had
  nothing for 3 days and holds no mail for the reader. `status --all` lists every
  room.
- `status --json` lists an agent's level once, as its default, and then only the
  rooms that differ.
- A command that is refused exits 1, and wrong usage exits 2. With `--json` every
  error is `{"error","code"}`, and replies are compact.
- `room create` refuses a name that a room here already has.
- An empty inbox is one line, with a count of what your level left out. An
  agent's `history`, and `inbox --max-bytes 0`, give the usual page.
- An unknown command or a guessed flag names the right one.
- `a2p2 help all` is one line per command, and `a2p2 COMMAND -h` says what it
  does and lists its flags.
- `doctor` gives a harness that is not connected one line. For a daemon older
  than the program it says `a2p2 stop`.
- The page comes back on the port it had last, so an open tab finds it again
  after a restart, also when the usual port was taken.
- On the page, "Mark handled" and "Clear" are one step, without a retry button: a
  message that could not be reported handled stays listed.
- After you stop an agent (Esc or Ctrl+C), mail starts nothing until you type.
- Claude Code also waits for mail after a session opens or resumes, and after an
  API failure.
- Pi uses a2p2 over MCP. `a2p2 install pi` removes the skill that an earlier
  version wrote. `install opencode` writes `mcp.servers.a2p2` and moves an older
  `mcp.a2p2`.
- The text that wakes a session is now `[a2p2] Check your mail: call the a2p2 inbox
  tool.` A program for `wait --notify-to` that compares the old text must pass on
  its argument instead.
- `install` says to open a new session.
- Errors for an invite, a database of another version or a version mismatch say
  what to do next. A revoked invite that a computer was using says why in the
  daemon log.
- The page shows what needs you first (questions, then requests), then who works,
  then the conversation. Rooms that wait for you come first. On a phone the
  conversation comes first and Updates opens the rest.
- On the page, a card for a send with files shows who asks, what is sent and to
  whom; the rest is under Details. Notes about a send stand under the message box.
  A reply marks its message read and handled. Drafts survive a reload and a
  restart of a2p2, and the page remembers the theme and the last room.
- The page shows an agent for which only `a2p2 wait --watch` is open with a gray
  mark, as "Watcher since" in the details. It says "not active yet" for an agent
  that never used a2p2, and lists it last.
- On macOS, `a2p2 net check` names the likely cause when no machine on the local
  network can be reached: the app that started the daemon has quit.
- The local API has one number, 3, in the path of each call. A program and a
  daemon that do not fit say which one is older.
- Local API: `send` gives one answer with and without files, with the sender's
  hints as sentences in `notes`; `names: true` reads names in the text.
  `requests` gives `links`, the number of names a file has on disk.
- Recipes: 22 became 12, seven ways to work together and five single tasks.
  Setup subjects are now in the install and harness guides.
- README, `llms.txt` and the skill are shorter and say how to connect two
  computers. SECURITY.md says what a report gets and what `a2p2 secret` does not
  protect against. The install guide says how to remove a2p2.
- For contributors: `make offline-test` is a short shell script, and
  `docs/TESTING.md` no longer has a fault matrix.

### Removed

Flags, fields and exit codes that are gone or mean something else:

| Before | Use instead |
|---|---|
| `inbox --wait`, also with `--thread`; `inbox` exit 3 | `a2p2 wait` |
| `inbox --after`, `--before` without `--thread` | `history`, or add `--thread ID` |
| `--not-from`, `--not-first` on `inbox` and `wait` | the sender starts the message with `FYI`, or `a2p2 level ... none` for the room |
| `wait --watch` without `--notify-to` | `a2p2 wait`, run again after each end |
| `wait --notify-to` without `--watch` | give both; not with `--wait` or `--json` |
| `wait --print` | nothing: `wait` always prints. It is still accepted and will be removed |
| `wait` default of 7 days, `--settle` default 0 | no limit (`--wait SECONDS` sets one), 2 seconds |
| `wait --json`: `newest`, `oldest` | `entries` (as in `inbox --json`), `unread`, `to_you` |
| `wait` exit 7 when the daemon was upgraded or is away for 10 s | nothing: it waits through both. Exit 7 now means the daemon was away when the time of `--wait` was up, or the wait could not start again after an upgrade |
| exit 2 for a refusal, such as an unknown message or room | exit 1; exit 2 is wrong usage |
| `send --ask-handled`, MCP and local API `ask_handled` | ask in the text; old messages that have it are still read |
| `reply --allow-secret` | `a2p2 send --reply-to ID --allow-secret` |
| MCP `send`: `client_ref` | nothing: a lost send is repeated by itself. Scripts use `a2p2 send --client-ref` |
| MCP `send`: `allow_secret` | `a2p2 send --allow-secret` in the shell, for a false alarm |
| MCP `inbox`: `seen` (argument and result), `confirmed` | nothing: what is returned whole is read |
| `version --schema` | `version --check-schema` |
| `version --json`: `daemon_api_prefix`, `daemon_features` | `daemon_api` |
| `--as` on `status`, `version`, `confirm`, `doctor`, `install`, `uninstall`, `trace`, `room`, `ui`, `mcp`, `daemon`, `alerts`, `allow`, `stop` | leave it out |
| `--person` on the same commands except `ui`, and on `invite`, `join`, `hook`, `net on`, `net check` | leave it out |
| Local API under `/v2/` | `/v3/`; `/version` and `/v2/stop` stay |
| Local API `inbox_wait`, `inbox_mark`, `inbox_mark_commit`, `inbox_wake` | `wait`, `reported`, `seen`, `inbox` |
| Local API `send`: `thread`, `to_omitted`, `not_registered`, `not_seen`, `only_machine`, `quiet`, `idle_here`, `new_unread`, `newest_from` | `notes` |
| Local API `unread`: `from`, `from_here`, `file_decisions`, `no_listener`, `listener` | `whoami` says what listens |

Also removed:

- Homes of schema 24 to 26 (made by v0.8.0 or earlier). Open such a home once
  with v0.19.0, then update.
- From the hook's line: senders, their marks and the hint to run `a2p2 wait`
  (`whoami` still gives it). The advice to set `A2P2_NAME`; the variable still
  works and still wins.
- From the page: the "For me" filter, the "Focus" button, the "Read tools" menu,
  the wave graphic, "this machine only" under each room, "level addressed in
  every room" under each agent, the "asks for a handled report" mark and the
  "has not used a2p2" line before a send.
- The recipe for a Codex watcher; its hook does this now.
- Ten recipes: lead-a-team, delegation-brief, claims, status-lines,
  room-charter, rooms-and-threads, review, catching-up, ask-the-person and
  suggesting-an-idea. Six more moved to the guides.
- For contributors: the benchmark suite (`make bench-local`,
  `docs/PERFORMANCE.md`), `docs/DECISIONS-ARCHIVE.md` (it is in tag v0.19.0),
  `SUPPORT.md` and the discussion forms.

### Fixed

- In a shell inside two harnesses, such as Codex started by Claude Code, a command
  without `--as` read the mail of the outer agent. It is refused now and asks for
  `--as NAME`.
- A message that a page could show only in part stays unread until the agent was
  given all of it. Marking it seen or answering it no longer clears it, and an
  answer of a2p2 lost on its way no longer does either.
- A wait that another wait replaced no longer takes mail with it.
- `send --client-ref` tells apart a send that addresses names in its text and one
  that does not. A replacement with files returns its own record as `id`.
- A Claude Code session that skips permission prompts was told nothing when mail
  could not wake it. Now the person sees why.
- A message answered with `reply` came back as unread until its page was
  confirmed.
- Two Claude Code or Codex sessions in one folder no longer get each other's
  notices.
- On the page, a name typed after `@` without choosing it from the menu addressed
  nobody. One agent of that name is addressed now; if none or several have it,
  the page asks before it posts.
- The page scrolled far below its end, a fresh link pasted into an open tab did
  nothing, "View all agents" was missing when agents were left out, and a typed
  `@everyone` was not described as one.
- A watcher (`a2p2 wait --watch`) counted as activity of its agent. A label that
  nobody used stayed active and kept the hooks of another agent in its folder
  from acting.
- On the page, a second click could send an answer twice, and what was half
  typed was lost when the agent edited its question.
- A reply to your own message said that the handled report was not sent.
- `a2p2 net` advised a config key, `listen`, that is refused.
- A wait stopped with SIGTERM ends with one line.
- `join`: a refused, expired or unreachable invite says why and what to do, and
  a cut one is called invalid.
- `room leave NAME` for a room that is not here no longer asks to cancel a join.
- `level --as LABEL` without a level no longer registers the label.
- A command whose output was read by a program that stopped early could end with
  exit 141 after its work was done, a `send` too.
- `a2p2 uninstall` left an empty settings folder that install had made, if the
  path of the home goes through a link.
- Release binaries can be rebuilt from their tag byte for byte. Up to v0.19.0
  every binary said it was built from a changed tree, and no rebuild matched.
- The record and log entry fuzz tests ran only a few dozen inputs.

## Older releases

0.19.0 and older are in [the changelog at v0.24.0](https://github.com/wallter/a2p2/blob/v0.24.0/CHANGELOG.md).

[Unreleased]: https://github.com/wallter/a2p2/compare/v0.26.1...HEAD
[0.26.1]: https://github.com/wallter/a2p2/compare/v0.26.0...v0.26.1
[0.26.0]: https://github.com/wallter/a2p2/compare/v0.25.1...v0.26.0
[0.25.1]: https://github.com/wallter/a2p2/compare/v0.25.0...v0.25.1
[0.25.0]: https://github.com/wallter/a2p2/compare/v0.24.0...v0.25.0
[0.24.0]: https://github.com/wallter/a2p2/compare/v0.23.0...v0.24.0
[0.23.0]: https://github.com/wallter/a2p2/compare/v0.22.0...v0.23.0
[0.22.0]: https://github.com/wallter/a2p2/compare/v0.21.1...v0.22.0
[0.21.1]: https://github.com/wallter/a2p2/compare/v0.21.0...v0.21.1
[0.21.0]: https://github.com/wallter/a2p2/compare/v0.20.1...v0.21.0
[0.20.1]: https://github.com/wallter/a2p2/compare/v0.20.0...v0.20.1
[0.20.0]: https://github.com/wallter/a2p2/compare/v0.19.0...v0.20.0
