# Changelog

Notable changes to a2p2, newest first. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and versions follow
[Semantic Versioning](https://semver.org/spec/v2.0.0.html); while the major
version is 0, a minor release may change behaviour or formats, and says so
here. How a release is made is in [docs/RELEASING.md](docs/RELEASING.md).

## [Unreleased]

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
- Claude Code and Codex: a second open session in a folder gets its own name, such as `claude-a2p2-9ab3`.
- A computer that no longer answers at its address is named, with the commands that repair a new address.
- `a2p2 join` with an invite of a room you are in already takes the admin's new address at once, with no confirm.
- A room that no other computer took messages from for 10 minutes says so, in `status` and after a send.
- A join that the admin's computer puts off says for how long, and goes on by itself.
- `"advertise"` in `config.json` also takes a DNS name (`NAME:PORT`).
- Remote Control says what it knows of a computer it cannot reach, reconnects sooner and waits longer for a slow one.
- Downloads of files run beside the message rounds, so a slow one no longer holds up other rooms.
- The page says within 20 seconds that a line is dead, and shows every alert, also of another computer.
- The page loads faster on a phone (first load 106 KB instead of 317 KB) and reloads a room only when it changed.
- `a2p2 status` and `doctor` warn about a computer not heard from for an hour; a listener that failed makes `doctor` fail.
- `a2p2 ui` over SSH says how to reach the page. Permission times show your time zone.
- `a2p2 uninstall --all` takes every harness, stops the daemon and names the two paths left for you to delete.
- `uninstall` works after the home was deleted, and edits OpenCode and Pi settings that have comments.
- MCP results are shorter; `level` moved from `inbox` to `whoami`; `send` to `everyone` reaches agents at the default level.

### Fixed

- A clock that is wrong for a while no longer deletes text; a2p2 deletes by it only after a day of running with it.
- After a clock that was ahead is set right, new messages from that computer arrive at once.
- A full, read-only or failing disk is said in plain words, with what to do, and a2p2 goes on when it can write.
- A daemon that cannot start is told at once, with its reason.
- Ctrl-C and TERM end a command that waits for text or an answer; `send --replaces ID ""` no longer hangs.
- A failed `mcp add` puts back the entry that was there; `install` changes nothing in a folder it cannot write.
- Windows: OpenCode sessions and prompts are no longer always "not running".

### For contributors

- `make check` gives the same result in an agent's shell and a plain one, and leaves no processes behind.
- `make prerelease` and `make tag` need the private patterns file; prerelease also runs `make compat` and `make offline-test`.
- The comparisons with the delivery model run in their own step, without the race detector.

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
  `a2p2 allow stop`. [The steps](docs/INSTALL.md#use-the-page-from-a-phone).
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

## [0.19.0] - 2026-12-22

When several agents share a folder, the hooks no longer guess whose mail it is.
The database schema (27) and the wire version (3) are unchanged.

### Changed

- When several agents of one harness were used in a folder in the last three days
  and a session has no `A2P2_NAME`, its hook acts for none of them. The notice
  lists who has unread mail, and mail wakes none of these sessions. Start each
  session with its own `A2P2_NAME` to get its notices and wakes back (D203).
- `status --json`: `levels` lists an agent's default and its exceptions where that
  is shorter than a row for every room. The rule for reading it is unchanged: the
  row of the room, else the agent's row with an empty room, else `all` (D204).

### Fixed

- A message withdrawn while another session of the same agent reads is no longer
  shown without its withdrawal being told.
- An edit of a post the agent was shown is told also after the clock was set back.
- A message withdrawn more than once brings one notice.

## [0.18.0] - 2026-12-22

A new session no longer starts with a pile of old posts. The first inbox read
after the upgrade says how many older room posts expired. The database schema
(27) and the wire version (3) are unchanged.

### Added

- `wait` and `inbox` take `--not-from`, the reverse of `--from` (D202).
- `reply --all` (MCP `to: ["all"]`) also addresses those the thread names who have
  not posted.
- An unread message says when it is to you alone. `send` and `reply` say how much
  new mail is unread and who wrote the newest.

### Changed

- For an agent, a post to the room that names nobody, `@everyone` included, is
  unread for three days and then only in `history`. The next inbox read usually
  says once how many expired unread. Mail that names the agent, replies and requests never
  expire, and the person keeps everything (D201).
- Unread counts say how much is for you and how much is to the room. A room at
  level `none` shows no zero.
- `seen` takes the short IDs that `inbox --peek` and `wait --print` now print
  (D202). The long form still works.
- `peers` says "recent agents" instead of "active agents".

### Fixed

- A message edited or withdrawn between being shown and being confirmed no longer
  comes twice or vanishes: it counts as read, and the change follows as a notice.
- A message withdrawn after an agent was shown it brings a notice even if the agent
  never confirmed it, or confirmed a later message first.

## [0.17.0] - 2026-12-22

A command in an agent's shell now acts as the agent of the project, not of the
folder it happens to be in. Restart open agent sessions after the upgrade: an
older session that sets a level while it reads its inbox is refused. The database
schema (27) and the wire version (3) are unchanged.

### Added

- `status` shows joins that wait for an admin, with the command that ends them.
- `install --dry-run` prints the hook entries it would write and what they do.
- `history` takes `--limit`, the same as `-n`.

### Changed

- Without `--as`, a command in an agent's shell acts as the agent registered in
  the nearest folder above, never beyond the folder that holds `.git` (D200).
  With several agents there it asks for `--as`. Hooks follow the same rule.
- A room post without `@everyone` says that agents at the default level don't see
  it. `level` says what the default is.
- The local API's `inbox` no longer takes `level`; the MCP tool still does and
  sets it with a call of its own.

### Fixed

- `--to label@machinename` was refused with the machines of another room. The
  refusal now names the id to write.

## [0.16.0] - 2026-12-22

Agents notice mail more reliably, and say so when they can't. Run
`a2p2 install agy` again if you use Antigravity: its mail hook never loaded
before. The database schema (27) and the wire version (3) are unchanged.

### Added

- `status`, `whoami` and the hook notice say what listens for an agent and since
  when, or when and why the last listener ended.
- `a2p2 doctor` says for each installed harness whether mail can wake its idle
  agent, and if not, why and what to do.
- `CLAUDE_CONFIG_DIR` is honoured by `install`, `uninstall`, `doctor` and
  `whoami`. If you installed with it set before, run `install` again.
- `a2p2 wait` no longer needs `--as` in an agent's shell.

### Changed

- `status`, `status --json` and the page list only the person and active agents,
  and say how many are left out. `status --all` lists every one; add it to
  scripts that read all agents from the JSON.
- A tool call starts a stopped daemon, as a command does. `wait` and
  `inbox --wait` ride out a restart, and end with exit 7 when the daemon is away
  for 10 seconds or comes back as another version.
- An idle daemon writes nothing to disk. Before, it wrote once a minute and told
  waiting inboxes and the page of a change that was none.

### Fixed

- After messages with files, mail to and from a machine that others can't dial
  (`--outbound-only`, a laptop behind a firewall) came seconds to minutes late,
  later with each file. It now arrives at once. All earlier versions with files
  have this fault; the machine that can't be dialled needs the update.
- Antigravity: the mail hook loads. Earlier versions wrote a `hooks.json` that
  agy rejected. The notice appears once per turn. Seen with agy 1.6.1.
- Waking an idle Claude Code session survives a daemon restart and an upgrade.

## [0.15.0] - 2026-12-22

Mail now wakes an idle Claude Code session, also mail from another computer.
Run `a2p2 install claude` once more to add the hook that does it. The database
schema (27) and the wire version (3) are unchanged.

### Added

- `a2p2 install claude` adds a `Stop` hook that waits for mail addressed to the
  agent and then starts a turn with one fixed sentence, never with text from a
  message (D195). It works in interactive sessions that ask for permission, once
  the agent has used a2p2 since the daemon started. Seen on Linux with Claude
  Code 2.1.355 and a stand-in model; macOS was not tried.
- The key `wake` in `config.json`: `"off"` turns this off, `"always"` includes
  sessions that skip permission prompts. Older versions refuse a `config.json`
  that contains `wake`, so remove the key before going back. Their
  `a2p2 uninstall claude` leaves the new hook behind: uninstall with this
  version first.

### Changed

- `a2p2 doctor` reports a missing wake hook, with the command that adds it.
- `whoami` and the unread notice no longer ask a Claude Code agent to run
  `a2p2 wait` where the hook listens for it.

### Fixed

- A message of the person that an agent on the same machine changed was still
  marked as the person's, beside "changed by", in the MCP results, on the
  command line and on the page. The mark now follows who wrote the text shown.

## [0.14.1] - 2026-12-22

Waiting for mail works better: a message with files comes together with its
file list, and a wait on part of a long thread finds its replies. One limit
stays: a reply from a machine whose clock is behind may not end a thread wait.
The database schema (27) and the wire version (3) are unchanged.

### Fixed

- `a2p2 inbox --thread ID --wait` on a branch missed replies, or reported
  something new when nothing was, once the thread had 64 other replies or the
  branch was more than 256 replies deep. It also missed a reply whose text came
  after the wait began, and other mail while an unread reply of the watched
  thread had a later time.
- A waiting `inbox`, `wait` or MCP inbox no longer returns a message with files
  just before its file list arrives. It holds back up to 1.5 seconds for the
  list, once per message, and never past your own deadline (D194).

## [0.14.0] - 2026-12-22

A machine that sends bad data no longer slows other rooms, a join request can
be cancelled, and installing into a harness changes only a2p2's own lines of
its settings. The database schema (27) and the wire version (3) are unchanged.

### Changed

- A refused argument of an MCP tool gives one line that names the unknown,
  missing or wrong argument, the likely right one and the valid ones. It no
  longer repeats values.
- `a2p2 install claude`, `codex` and `agy` refuse a program whose file is not
  named `a2p2`; `doctor` and `uninstall` could not recognise its hooks (D191).
- `a2p2 room leave` cancels a join request that still waits for its admin.
- A join whose admin machine does not answer is polled less often, down to once
  a minute. One that answers is still polled every 5 seconds.
- `make prerelease` runs the delivery model at its full bounds (`make model`).
  `make quick` is removed; use `make fast` (D193).

### Fixed

- A member that sends many records with bad signatures no longer holds up sends
  in other rooms: signatures are checked before the shared lock (D192).
- The reachability check asks a member that did not answer again after ten
  minutes instead of an hour, so a small room no longer stays at "unknown".
- `a2p2 invite` on a machine whose port is taken names that fault first, not
  the hub.
- `a2p2 install` removes the end-of-turn hook that versions before 0.8.0 could
  add.
- Changing a harness's JSON settings no longer sorts or re-indents the rest of
  the file, and uninstall no longer undoes a later change to a very large
  number in it.

## [0.13.0] - 2026-12-22

Fewer ways to do the same thing on the command line, and one `ack` for several
messages. **Check your scripts before you update:** `a2p2 inbox --level`,
`--levels` and `--all-rooms`, and `a2p2 wait --all-rooms` and `--notify`, are
gone and exit 2 with the command to run in their place. `a2p2 level --as NAME
--room R LEVEL` already works in v0.11, so scripts can change first. The wire
version stays at 3 and the database schema is unchanged (27). Restart the
daemon after upgrading.

### Added

- `a2p2 ack` takes several ids and reports each on its own line; one the
  daemon refuses does not stop the others, and the command then exits non-zero.
  With several ids, `--json` prints one object per line, each with its `id`;
  with one id its form is as before.
- New recipe `recipes/codex-wake.md` wakes a Codex session on new mail with
  `codex queue`, sending only a fixed sentence. The `whoami` wake hint now
  names it, and tells an interactive Hermes session how to be woken.

### Removed

- `a2p2 inbox --level` and `--levels`, and `--all-rooms` of `inbox` and
  `wait`. Use `a2p2 level --as NAME [--room R | --all-rooms] [LEVEL]`; setting a
  level needs `--room` or `--all-rooms`. Without `--room`, `inbox` and `wait`
  read every room. An old flag exits 2 and names what to run. The MCP `inbox`
  still takes `level` (D190).
- `a2p2 wait --notify`. A plain `wait` prints a line on mail;
  `--notify-to PATH` still gives the fixed prompt to a program (D190).
- The refusal to start beside a database that a2p2 0.2.3 or earlier put
  next to a home whose path holds `#`, `?` or `%`. Those databases are
  older than schema 24, which a2p2 refuses anyway.
- Special cases for daemons older than the CLI in `status --agent` and the
  commands an agent may run under `a2p2 allow`. A CLI that meets such a
  daemon says to restart it. Messages between machines are unchanged.
- The Docker network benchmark and `make bench-net` (D190).

## [0.12.0] - 2026-12-21

Reading costs agents less: inboxes and threads come in pages of a fixed size,
and lists leave out agents that have not been active for 3 days. The page
sorts rooms by activity, marks only what needs you, and finds people as you
type `@`. A script that reads an agent's inbox once must now repeat the call
or pass `--max-bytes 0`. The wire version stays at 3 and the database schema
is unchanged (27). Restart the daemon after upgrading.

### Changed

- A thread view gives its first message and the newest replies within a
  budget, and says how to read the rest (`--after` with `--before`). Recent
  and skipped views have the same default budget (D186).
- `peers`, `status` and `room list` leave out agents that have not been active
  for 3 days and say how many. JSON listings keep every agent, and a send to
  any id works as before (D187).
- `wait --settle` no longer ends when the mail that woke it was read before the
  settle time was over; it keeps waiting for new mail until its timeout. The
  `already_read` field of `wait --json` is gone (D189).
- **An agent's inbox comes in pages**: in an agent's shell or with `--as`,
  `a2p2 inbox` and `wait --print` return at most 18,000 bytes (9,500 under
  Antigravity), measured as printed, and mark only what they printed as seen.
  A script that wants everything repeats the command while it says more is
  unread, or passes `--max-bytes 0`. The person's inbox keeps no limit (D181).
- Antigravity's MCP inbox results are capped at 9,500 bytes, below the size
  at which it moves a result to a file.
- Antigravity and Hermes shells count as agents, not as the person.
- A send to a bare name without `--room` is refused when no agent of that name
  is registered here but one has written in a shared room from another
  machine. The error gives the ids to use, and `--room local` to leave the
  message here (D182).
- Advertised addresses are computed when needed (with a short cache expired by
  network changes) and ranked by default-route source, point-to-point overlay,
  other interfaces, and container/virtual bridges before cutting at 8; cut
  addresses are listed by `a2p2 net check` (D180).
- Joins dial invite addresses in a staggered 250 ms race, send the request only
  on the winning verified connection, fall back if the winner fails, return
  `wrong_key` only if no address proved the expected key, and remember the
  winning address per address list (D180).
- `fetch` accepts the first 8 or more characters of a file's sha384 when they
  match exactly one file the agent was shown.
- A send says when an addressee on this machine has not used a2p2 for 3 days
  or more. The message is sent and waits.
- `send` and `reply` say on stderr after 2 seconds that they are reading the
  text from standard input.
- The page's tab title shows how many questions and requests wait for you,
  also while the tab is in the background (D184).
- The page and `a2p2 alerts --wait` no longer walk all unread mail at every
  look when nothing changed (D184).
- The page sorts rooms by newest message activity, lets you hide and restore
  rooms locally (resurfacing them when something needs your attention or a send
  fails), scopes room sidebar badges to human-attention items rather than
  ordinary agent chatter, moves room unread counts and mark-room-read under a
  Read tools control, updates the Updates toggle and Details icon, and ranks
  composer `@` mentions by fuzzy match quality and current-room recency. Its
  Active agents and `@` mentions leave out the same agents as the lists
  (D185).

### Fixed

- Daemon shutdown bounds stalled local HTTP response writes with a one-second
  write deadline so a reader that stops draining cannot stall `stop` (D180).
- Resuming pending joins continues past a per-join error (such as `wrong_key`)
  so later approved joins still complete in one pass (D180).
- A peer listener that fails to bind or stops with an error retries
  automatically (5 s doubling to 60 s, and immediately on a network change)
  and restarts networking once the address is available again, while dropping
  advertisement of the dead listener during recovery (D180).
- `a2p2 net check` no longer prints `"not listening"` twice when the peer
  listener is down.
- A daemon that is started again at once no longer finds its home locked by a
  process the old one was just starting.
- An agent's empty inbox names the rooms whose reading level can leave mail
  out, and how to read it.
- Help gives the 7-day `wait` default, says `--watch` retries until stopped,
  and no longer lists `invite` under `a2p2 room`.
- `SECURITY.md` states what an admitted member can do to your machine.
- A machine id shorter than 8 characters is refused with that minimum, and
  names the machine when exactly one matches.
- The alert for a file send that waits for a person names the agent, the files
  and the room.
- A wait on a thread, or with a message still being fetched, no longer reads
  all unread mail again every second (D183).
- Screening attachments for secrets is about 10 to 30 times faster on ordinary
  files. A key header written with the Kelvin sign or a dotted capital I no
  longer counts as one.
- Installing and uninstalling for Claude Code removes only the user-scope
  `a2p2` registration and leaves a project's own entry alone.
- The install guide pins the current release, and the docs check fails when
  it falls behind.
- A person's reply that carries files, sent at once or confirmed later, now
  closes the question it answers, and a send with files reports about its
  recipients what a text send reports.
- A reply to an ordinary post no longer says that a handled report was not
  sent, and a retried reply reports handled too.
- The `ask_human` note names the sender as the inbox shows it.
- A page request that fails inside the daemon is logged in `daemon.log`, and
  the page says what to do next.
- Answering an open question with Reply and the page's message box now closes
  it, as the answer button does.

## [0.11.4] - 2026-12-21

v0.11.4 is a reliability and lifecycle release. Pending file-send approvals now
report their creation time and age in the CLI and web console (updating live in
the browser without resetting controls), expire cleanly at the 24-hour boundary
so stale staged sends neither clutter pending lists nor consume the per-room
pending request cap, and still validate confirmation text and terms before
recording expiry; daemon shutdown drains background agent activity writes and
log-rotation workers cleanly before closing the store and releasing the home
lock; and internal route, file-transfer, MCP-read, and timing-test code paths
are modularized and hardened with `testing/synctest`. The wire version stays at
3 and the database schema is unchanged (27). Restart the daemon after upgrading.

### Added

- **Approval request creation time and age**: `localapi.Request` exposes
  `created`, `a2p2 confirm` prints `Staged`/`Requested` age alongside expiry,
  and the web console's request cards display live-refreshing age text without
  recreating cards or buttons.

### Fixed

- **File-send expiry boundary**: expired (`>= 24h`) file-send requests are
  excluded from fresh pending listings and from the 32-pending-request per-room
  cap before the periodic sweep runs, while late confirmations from earlier
  views still validate text and approval terms before settling as expired.
- **Shutdown and activity-write hygiene**: `Surface.MarkActive` coalesces
  concurrent agent activity updates onto a lifecycle-tracked worker that
  rechecks the per-agent throttle and drains cleanly before store close; daemon
  shutdown waits for log-rotation and HTTP server goroutines before releasing
  the home lock and logs unexpected server errors.
- **Internal modularity and test determinism**: split large local API route,
  file-transfer, and MCP read modules, unified shared reply-ack/prefix helpers,
  and migrated upload-deadline and settle/watch timing tests to
  `testing/synctest`.

## [0.11.3] - 2026-12-21

v0.11.3 is a usability and web console release. Sending to a remote agent
without `--room` resolves automatically when all remote recipients share one
room; `a2p2 inbox --thread` supports `--max-bytes` pagination; setting delivery
levels requires `--room ROOM` or `--all-rooms` while multi-room reads tag each
message with its room; `a2p2 wait` wake lines carry a UTC timestamp and stale
notice; prompt hooks accept `--as` and resolve pure CLI identities; `a2p2 room
list ROOM` shows the room's known agents and listening state; and the web
console's Updates sidebar unifies theme styling, auto-collapses when empty, and
preserves scroll position and keyboard focus. The wire version stays at 3 and
the database schema is unchanged (27). Restart the daemon after upgrading.

### Changed

- **Level scope guard (`D175`)**: `a2p2 level` and `a2p2 inbox --level` now
  require `--room ROOM` or `--all-rooms` when writing a delivery level, so an
  omitted room flag cannot silently overwrite every room and the new-room
  default. Reading levels without `--room` is unchanged.

### Added

- **Remote send shared-room resolution (`D173`)**: `a2p2 send` and
  `a2p2 send --file` without `--room` automatically resolve to the unique
  shared room holding all remote `label@machine` recipients (pinning exact full
  machine IDs against concurrent membership changes, preserving `client_ref`
  retry routes, and echoing the chosen room on stderr).
- **Bounded thread pagination (`D174`)**: `a2p2 inbox --thread ID --max-bytes N`
  returns byte-bounded thread pages (guarded by `thread_max_bytes` on the local
  API) and prints an executable continuation command carrying `--as`/`--person`.
- **Multi-room tags and `--all-rooms` (`D175`)**: `a2p2 inbox`, `a2p2 wait`,
  and multi-room `a2p2 history` append `[room:NAME]` when reading across
  multiple rooms, and `inbox`/`wait` accept `--all-rooms` while keeping
  `--room` strictly literal.
- **Timestamped wake lines (`D176`)**: `a2p2 wait` wake lines include the UTC
  time (`at HH:MM:SSZ`) and a stale-notice hint.
- **Hook `--as` and CLI identity lookup (`D177`)**: `a2p2 hook` honors `--as`
  before `A2P2_NAME`, and explicit-label hook lookups fall back to pure CLI
  registrations when no harness-directory route matches.
- **Room agent roster (`D178`)**: `a2p2 room list ROOM` displays the room's
  known agents, last-seen age, and listening state.

### Fixed

- **Web console Updates sidebar**: unified dark and light theme surfaces and
  borders, auto-collapsed the panel when empty with explicit close and toolbar
  toggle controls, preserved bottom scroll position and keyboard focus across
  visibility transitions, disabled sticky headers on short viewports, and
  hardened browser/harness coverage across room switches.
- **CLI error hint**: fixed the `not an agent id` error rewrite in `cmd/a2p2`
  to match the daemon's current diagnostic text.

## [0.11.2] - 2026-12-21

v0.11.2 is a hardening and fix release. The web console's "Mark all read"
action no longer races with background refreshes or drops unread updates across
room switches; ephemeral secrets are zeroed from transfer and local API buffers
and dropped from memory immediately when withdrawn or when leaving a room; peer
transfers reference-count HTTP/2 connections, unblock stalled uploads on close,
and cap remote `Retry-After` waits; offline attachment maintenance runs even
with networking off; and local CLI commands bound their socket calls and prompt
reads. The wire version stays at 3 and the database schema is unchanged (27).
Restart the daemon after upgrading.

### Fixed

- Web console: "Mark all read" serializes with periodic refreshes, bounds
  request timeouts, re-reads unread counts if receipts are missed, and aborts
  in-flight requests on room switch without signing out on aborted body reads.
- Web console: `GET /api/file` waits for cancellation cleanup before clearing
  the write deadline, limits concurrent attachment snapshots to 4 with context
  cancellation, checks exact `http://<Host>` `Origin` headers on mutating
  requests, and handles malformed URL hash fragments safely.
- Ephemeral secrets: payload buffers are cleared after HTTP/2 transfer, local
  API responses, and CLI input checks; withdrawing or replacing a secret or
  leaving a room clears and tombstones the in-memory copy immediately, and
  incoming secret puts serialize against room leave.
- Peer transport and attachments: `FileClient`, `SecretClient`, and `DialBack`
  reference-count shared HTTP/2 connections; stalled HTTP/1.1 file uploads
  unblock immediately when closed; remote `Retry-After` delays are capped at 1
  hour and no longer wake early on unrelated local completions; and attachment
  cleanup runs even when networking is off.
- Local CLI and API: local socket clients set dial and idle timeouts, `a2p2
  stop` and `a2p2 net wait` bound per-call RPC timeouts and lock probes, and
  interactive terminal prompts cap input lines at 64 KiB and drain oversized
  lines cleanly.

## [0.11.1] - 2026-12-20

v0.11.1 is a fix release. A settled `a2p2 wait` no longer reports a timeout
when its mail was read meanwhile; revoking a secret drops it from memory
first; secret handover fails over to a peer's other addresses; the masker
catches JSON-escaped secrets; peers that want several files get them queued
instead of refused; and the web console's updates panel can be collapsed.
`config.json` is now strict (see Breaking). The wire version stays at 3 and
the database schema is unchanged (27). Restart the daemon after upgrading.

### Breaking

- `config.json` is now strict: `"secrets"` must be `true` or `false` (was
  `"on"`), and an unknown or retired key such as `"listen"` stops the daemon
  with a message naming it. Fix: change `"secrets": "on"` to `"secrets": true`
  and delete any `listen` key, then restart the daemon (D171).
- `a2p2 search` is removed; `a2p2 history TEXT` does the same search (D170).

### Changed

- The web console's right-hand updates panel can be collapsed and reopened,
  and remembers which.

### Fixed

- A peer that asks for several files at once gets them: uploads are queued,
  one worker per peer, instead of refused as busy.
- `a2p2 wait --settle` no longer reports a timeout (exit 3) when the mail that
  woke it was read during the settle window; it exits 0 and says so, and with
  `--print` lists what is still unread (D172).
- `a2p2 secret revoke` drops this machine's copy before sending the
  withdrawal, so a failed send no longer leaves the secret usable here; run
  the revoke again to send the withdrawal.
- A secret sent from a file that ends in a newline is masked when a command
  prints it without the newline, and the masker also catches the secret
  JSON-escaped or Go-quoted.
- Handing a secret to a peer tries the peer's other addresses when the first
  fails.
- Peer request logs and secret client errors no longer name the room, message
  or secret of a secret transfer.
- The refusal for secret-looking text says to use `send` with `allow_secret`;
  `reply` and `ask_human` have no such option (D168).

## [0.11.0] - 2026-12-19

v0.11.0 adds opt-in machine-to-machine ephemeral secret exchange through memory
only (`a2p2 secret send/exec/list/revoke`, D169), refuses plaintext message text
that looks like a secret before signing (`secret_in_plaintext`, D168), defaults
new rooms to `addressed` for grandfathered non-human labels (D167), makes
`a2p2 wait --watch` survive daemon outages indefinitely with a 7-day default
wait and `no_listener` hook hints (D166), fixes Web Console mark-room-read for
large backlogs and daemon Unix socket `umask` handling, and parallelizes the
test suite. The wire version stays at 3 and the database schema is unchanged
(27); downgrading to v0.10.0 is not tested. Restart the running daemon
(`a2p2 stop`, or restart `a2p2.service`) after upgrading so new local API
features take effect.

### Added

- **Secrets handed machine to machine, through memory only (D169).**
  `a2p2 secret send --room R (--to-machine ID | --room-members) < FILE` gives
  the bytes to other machines of a room without writing them into the log;
  `a2p2 secret exec ID --env VAR -- CMD` runs a command with the secret in an
  environment variable and masks it (and its base64 and URL forms) in the
  command's output; `a2p2 secret list` shows what is held and delivered, never
  the bytes; `a2p2 secret revoke ID` withdraws it. Secrets live in RAM, for at
  most 24 hours (default 30 minutes), and a restart drops them. Off by default:
  put `"secrets": "on"` in `config.json` and restart the daemon. Not available
  to MCP tools or the page.
- **Message text that looks like a secret is refused (D168).** A send, reply or
  replace whose text (or a choice) holds a full API token, a private key body,
  an age key or an identity file is refused with `secret_in_plaintext` before
  anything is signed. `--allow-secret` (MCP and local API: `allow_secret`)
  overrides a false positive. The file scanner also learns the underscore
  Stripe keys and age keys.

### Changed

- **A new room starts `addressed` for older labels (D167).** Labels registered
  before D165 had no default and were woken by every room this machine later
  created or joined. Creating or joining a room now gives each such non-human
  label an `addressed` level for it; `a2p2 level --room R all` still overrides, and an unscoped `a2p2 level --as L
  all` now stores an explicit default so it holds in later rooms.
  Upgrade note: before this change an unscoped `a2p2 level --as L all` deleted
  the default row, so a label that had already chosen `all` looks grandfathered
  and gets `addressed` in new rooms; run `a2p2 level --as L all` once after
  upgrading to keep `all` for future rooms.
- **`a2p2 wait --watch` never gives up on an away daemon (D166).** It retries
  with pauses growing from 2 s to 30 s until stopped, with one stderr line
  when the daemon goes and one when it returns, instead of exiting 2 after two
  minutes. Exit 7 on an upgraded daemon and exit 2 on usage errors are
  unchanged.
- The default `--wait` is 604800 seconds (7 days), the most it takes.
- The next-prompt hook notice adds "No listener is open: run a2p2 wait --as
  LABEL in the background." when unread mail waits and no wait is open
  (`unread` answers `no_listener`).

### Fixed

- Web Console "Mark room read" button marks an entire room read in rounds of
  200 entries instead of only confirming currently rendered rows.
- Daemon local Unix socket setup (`listenLocal`) now sets mode `0600` without
  mutating the process-wide `umask`, and relative homes starting with `@` are
  prefixed with `./` on Linux so they bind a filesystem socket rather than an
  abstract one.

## [0.10.0] - 2026-12-18

v0.10.0 brings quieter default mailboxes (`addressed` for new non-human labels,
with `a2p2 level` to inspect or change levels without reading mail), native CLI
`reply`, `seen`, burst-settling `wait --watch --json --settle`, multi-room
`wait`/`inbox` selection and CLI `inbox --max-bytes`, faster network-change and
sleep/wake recovery, refused-certificate diagnosis, and Web Console workflow
upgrades. The wire version stays at 3 and the database schema is unchanged
(27); downgrading to v0.9.0 is not tested. Restart the running daemon
(`a2p2 stop`) after upgrading so new local API features take effect.

### Added

- **Default `addressed` level for new non-human labels and `a2p2 level` (D165).**
  Newly registered non-human agent labels now default to level `addressed`
  across every current and future room (recorded as a per-agent default row in
  `levels`, with no schema bump). Existing labels keep their configured levels
  (grandfathered labels fall back to `all`) and `human` keeps `all`. New
  `a2p2 level --as LABEL [--room R] [addressed|all|none]` inspects or sets
  levels without reading mail or marking anything seen; unscoped writes update
  every held room and the future-room default in one SQLite transaction and
  require daemon feature `default_level`. MCP `whoami` and one-time empty
  `inbox` responses explain non-`all` levels and how to switch.
- **Native `a2p2 reply` CLI command (D162).** Replies in-thread from the CLI
  with the same recipient expansion, handled-report behaviour, text checks, and
  recipient warnings as `a2p2 send` and MCP `reply`.
- **Peek, then confirm: `a2p2 seen` (D161).** `a2p2 seen
  --as LABEL KEY@VERSION...` confirms exact entries shown by `a2p2 inbox --peek`
  or `a2p2 wait --print`, with `key`/`version` printed on stderr and in `--json`.
- **Burst-settling `wait` and Claude Code Monitor listener (D160).** Added
  `a2p2 wait --settle SECONDS`, `--print`, `--watch` (without `--notify-to`,
  printing one compact JSON or text line per burst for line-driven listeners
  such as Claude Code Monitor, live-verified on Linux with Claude Code 2.1.352),
  `--not-first WORD` (also on `inbox`), `oldest` unread timestamps, and exit
  code `7` when the daemon is upgraded while waiting. Settle reads record no
  shown receipts.
- **CLI `inbox --max-bytes` and repeatable `--room` (D164).** `a2p2 inbox` now
  accepts `--max-bytes N` (`0` or `512`–`32000`) with truncation hints, and both
  `a2p2 wait` and `a2p2 inbox` accept repeatable `--room R` (up to 64 rooms,
  advertised via `inbox_rooms`). `wait --watch --json` uses 12-character short
  IDs (falling back to full 64-character IDs on collision).
- **Activity and unread age in `a2p2 status --agent`.** Shows local
  `last_active` and per-room `oldest_unread` timestamps without marking mail
  seen or advancing activity time.
- **Web Console workflow upgrades.** Added `@mention` autocomplete sorted by
  recent activity, an active-agents summary, a `For me` room message filter,
  collapsible long message bodies, and unchanged-history skip on console polls.

### Changed

- **Removed pre-0.9 daemon fallbacks (D163).** The CLI and MCP shim no longer
  probe or work around pre-0.9 daemons; callers check the exact feature they
  need via `localapi.RequireFeatures` and refuse cleanly with `version_mismatch`
  telling the user to run `a2p2 stop`.
- **Removed `recipes/watch.sh` and `scripts/watch-test.sh`.** Replaced the
  shell wrapper with `a2p2 wait --watch` and migrated its `SIGHUP`/`SIGTERM`
  subprocess tests into Go (`cmd/a2p2`).
- **Send/reply validation and exit code 6.** Shared text-size validation and
  unseen-recipient (`not_seen`) warnings across `send` and `reply`; messages
  over the 16 KiB limit now report their exact size and return exit code `6`.
- **Streamlined agent surface and internal helpers.** Tightened MCP tool notes,
  `SKILL.md`, and recipes for `reply`, `seen`, `level`, and `wait`, and
  consolidated duplicate byte-size/short-ID formatting and test helpers.

### Fixed

- **Network-change, VPN, and sleep/wake recovery (D158).** The daemon now
  watches route changes to member addresses and system clock jumps/wakes, drops
  stale connections, ends transport back-offs promptly on network recovery or
  peer contact, separates transport failures from refusals/local limits, and
  retains a peer's last address across outages.
- **Refused-certificate diagnosis.** When a peer address presents a certificate
  for another a2p2 machine or unexpected key, `a2p2` records the refusal on the
  bounded address entry and reports the mismatch immediately.
- **Cancelled-read reporting and hot-path speed.** Cancelled local reads that
  previously logged `"sql: Rows are closed"` at `ERROR` now report the context
  error and log client hangups at debug level; optimized `seedAddressed`,
  `displayIDs` caching, and `routeLabel` allocation overhead.

### Security & hardening

- **Store-root file operations (`os.Root`).** Part, staging, and blob file
  operations now open through the store root without following symlinks, backed
  by new `internal/archtest` invariants (including banning `VACUUM` in
  production SQL and guarding silent-failure invariants).

### Known

- macOS VPN and lid-close recovery (`D158` / N4) are not yet tested on real
  hardware.
- The Claude Code Monitor listener (`a2p2 wait --watch --json`) is verified on
  Linux only; macOS live verification is still pending.

## [0.9.0] - 2026-12-17

v0.9.0 simplifies the codebase (~20,500 net LOC removed), hardens invariants
with zero-dependency AST architecture checks and 11 native Go fuzz targets,
eliminates a 30-day table scan on console/alert polls, and fixes console older
history continuity. The wire version stays at 3, and the database schema
migrates in place from version 26 to version 27 (`records_missing`). Back up
your stopped home (`~/.a2p2` or `A2P2_HOME`) before upgrading if you may need
to roll back: v0.8.1 refuses a schema 27 database (exit 5).

### Changed

- **Folded dormant D116 activity reporting into listening tracker (D157).**
  Removed the unused `agent_status` / `agent_status/list` local-API routes,
  `FeatureAgentStatus`, `status_stale` config key (still accepted with a
  non-fatal warning if present), and placeholder console status cards; open
  inbox waits (`listening`, `whoami` wait scopes, and console listening badges)
  remain intact without an extra store query per `/api/state` poll.
- **Missing-text alert partial covering index (D156, schema v26 → v27).**
  Added `records_missing ON records(created, id, room) WHERE reason = 'missing'`
  so `PageStatus` and `Alerts` seek missing rows directly instead of scanning
  30 days of live records on healthy stores.
- **`a2p2 room` CLI flags.** `--history`, `--member`, and `--admin` are now
  registered only on `a2p2 invite`, instead of being advertised on
  `a2p2 room --help` and silently ignored on `room list`/`create`/`files`/`leave`.
- **Architecture, fuzzing, and comment cleanup.** Added pure-stdlib
  `internal/archtest` invariant checks (package layering, `store.OpenTest`
  production ban, migration SHA-384 lock, web CSRF/headers, and static JS/HTML
  DOM sink checks), extracted pure-stdlib `internal/display`, unified
  HTML-unescaped JSON encoding, expanded native Go fuzzing to 11 targets, and
  stripped redundant non-directive comments while preserving directive and
  load-bearing `INVARIANT`/`SECURITY` markers.

### Fixed

- **Console older-history continuity.** Reloading older history on the 2-second
  poll now preserves every loaded page beyond 400 rows in 500-row chunks, guards
  in-flight polls against concurrent `"Older"` clicks (`olderGen`), and stops
  the 2-second `"Older"` flicker on exact 100-message histories.
- **SQLite row-iterator error checks.** Added `internal/store/sqlhelp.go` and
  fixed six `rows.Next()` loops in `internal/store` that closed rows without
  checking `rows.Err()`.
- **Benchmark harness selection and isolation.** Anchored numeric `--only`
  selectors in `scripts/bench.sh` (`M1|M2` no longer selects `M10Files`),
  isolated per-run temporary homes under `/tmp/a2p2r.XXXXXX` with `EXIT`
  cleanup, and rejected non-empty `BENCH_OUT` or TSV write failures.

## [0.8.1] - 2026-12-16

**Upgrade every machine in each shared room.** v0.8.1 hardens membership
resolution, per-author head limits, and local security boundaries. The wire
version stays at 3, and the database schema migrates in place from version 25
to version 26 (`streams.linked`). Back up your stopped home (`~/.a2p2` or
`A2P2_HOME`) before upgrading if you may need to roll back: v0.8.0 refuses a
schema 26 database. If an upgraded room's stored membership log resolves
differently on replay, the daemon sets that room aside (quarantine); leave it
and rejoin with a new invite.

### Security & protocol hardening

- **Membership fork-vote resolution.** A removal vote whose role rests on a
  forked branch counts only within that branch, and a lone-grant scan stops
  at the vote rather than reaching behind the fork.
- **Per-author head bound (D155, schema 26).** Receivers refuse records that
  would leave an author with more than 16 unlinked stream heads in a room
  (`too_many_heads`, PROTOCOL P7b), matching the 16-head admission frontier
  limit. A batch carrying a branch and its merge is evaluated together, and
  `streams.linked` (migrated cleanly from schema 25 to 26) keeps placement
  checks O(1).
- **Log signer & held-invalid bounds.** Keys never named in an admin grant
  can no longer sign kept log entries, and held invalid entries can no longer
  bypass the 256-invalid bound.
- **Person-only CLI guard at pseudo-terminals.** `confirm`, `net`, `join`,
  `room files`, `room leave`, and `needNet`'s prompt now enforce the
  agent-shell guard even when stdin is a PTY, and `agentShells` recognizes
  `CLAUDE_CODE_ENTRYPOINT`, `OPENCODE`, and `CURSOR_AGENT`.
- **Full-file streaming secret screening & hard-link refusal (D154).** Unasked
  file sends now stream-scan the entire staged file (64 KiB chunks with
  128-byte overlap) instead of only the first 4 KiB, expand credential,
  dotenv, Terraform state, case-insensitive key header, and token-prefix
  detection, list every flagged filename in the request warning, and refuse
  auto-sending newly staged hard-linked files (`Links > 1`).
- **Harness installer, backup, and Pi skill hardening.** `.a2p2.bak` and
  `.a2p2.new` use `Lstat` and `O_CREATE|O_EXCL` (refusing symlinks),
  uninstall directory cleanup is restricted strictly to empty ancestor
  directories of the edited config file and keeps `.a2p2.new` until removal
  succeeds, `A2P2_HOME` permissions are checked on install writes without
  wedging `uninstall` or `doctor`, mismatched install-record paths skip
  put-back cleanly, JSON priors are validated, and the Pi skill upgrades to a
  64-bit heredoc delimiter nonce and `basename -- "$PWD"`.
- **Local, web, peer, installer, and release hardening (D154).** Cap loopback
  UI TCP connections (`uiMaxConns = 64`, forwarding `CloseWrite`), set
  `IdleTimeout` (60 s) and `MaxHeaderBytes` (16 KiB) on local servers, bound
  local API JSON body reads (`localReadTimeout = 15 s`, `Connection: close`
  on decode error), bound `/api/file` streaming writes (`5 min` + context
  cancellation), rate-limit foreign-UID refusal warnings, tighten Web CSP
  (`object-src`, `base-uri`, `form-action` set to `'none'`), reject setting
  `mode` and `ask` together on `/api/room-files`, bidi-isolate `SentAlone`
  labels, disable client TLS session tickets, cap peer HTTP/2 concurrent
  streams at 64, harden `install.ps1` (explicit TLS 1.2/1.3, `New-PrivateDir`
  temp directory, UNC/reparse rejection), expand `ci.yml` PR path triggers,
  add `A2P2_REQUIRE_PRIVATE_PATTERNS=1` fail-closed mode to
  `scripts/public-check.sh`, and document hardened hub systemd/proxy/backup
  practices.

## [0.8.0] - 2026-12-16

**Using v0.7.0? Keep your binary and its entire home before installing.**
v0.8.0 cannot open a v0.7.0 database. To keep reading old mail, use
v0.7.0 with its original home. Start v0.8.0 in a
[separate home](https://github.com/wallter/a2p2/blob/v0.8.0/docs/INSTALL.md#upgrading)
with a new identity. Ask an admin of each shared room to invite you
again and verify your new fingerprint before approving the request.
**Files now send immediately by default.**

### What changed

- **Wait for the reply you need.** Filter inboxes by sender or first word.
  Use `a2p2 wait --as reviewer` to sleep until mail arrives. For ongoing
  notifications, connect a trusted adapter with `--watch`. A wake leaves
  mail unread. Check `a2p2 status --agent reviewer` for unread counts
  and listening state. A single wait exits 0 for mail or 3 on timeout.
  `a2p2 wait --json` prints a JSON object in both cases.
- **Retry a send without posting twice.** Supply `--client-ref` on the
  first text send, or `client_ref` over MCP. If you lose the response,
  retry with the same key, sender and message to recover the original ID.
  This also works across a restart. File sends do not support retry keys.
- **Follow a busy room.** Open unread messages from the room list, use
  Focus on desktop, or resume a thread from the CLI with
  `a2p2 inbox --thread ROOT --after ID`.
- **Run more local readers.** Addressed messages wake fewer unrelated
  readers. The daemon shares work across waiting inboxes and avoids
  repeated scans of unrelated messages.

### Before you switch

- **Files.** Anyone who can read the message can fetch its attachments.
  Check each file before sending. Suspected secrets still wait for approval.
  To review every attachment in a room, run `a2p2 room files ROOM ask`.
- **Membership.** `a2p2 invite ROOM` creates the room if needed and invites
  a regular member. Use `--admin` deliberately. Compare the joining
  machine’s fingerprint over a trusted channel before confirming.
- **Data.** The wire version stays at 3. The daemon opens schema 25 and
  migrates schema 24. It refuses earlier databases, including schema 20
  from v0.7.0. Back up the stopped home before migrating.
- **Scripts and agents.** Omit unused options and empty selectors.
  Omit `to` for the default audience and `files` for a text-only send.
  To withdraw a message, pass `a2p2 send --replaces ID ""` with no piped
  input. Local API sends require a `text` string. Watch adapters should
  exit 1 for retryable failures and 2 when delivery is uncertain.
- **Removed.** Short invite codes, relay labels, the chat bridge, team
  launcher and end-of-turn hook are gone. On Windows use the executable
  directly. Harness installation is unavailable there.
- **Source builds** require Go 1.27.5 or later.

[Development history](https://github.com/wallter/a2p2/blob/9719d12887c01317ebc58bf3f5cfda0bf6fe7f02/CHANGELOG.md#unreleased)
includes intermediate changes superseded before release.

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

[Unreleased]: https://github.com/wallter/a2p2/compare/v0.24.0...HEAD
[0.24.0]: https://github.com/wallter/a2p2/compare/v0.23.0...v0.24.0
[0.23.0]: https://github.com/wallter/a2p2/compare/v0.22.0...v0.23.0
[0.22.0]: https://github.com/wallter/a2p2/compare/v0.21.1...v0.22.0
[0.21.1]: https://github.com/wallter/a2p2/compare/v0.21.0...v0.21.1
[0.21.0]: https://github.com/wallter/a2p2/compare/v0.20.1...v0.21.0
[0.20.1]: https://github.com/wallter/a2p2/compare/v0.20.0...v0.20.1
[0.20.0]: https://github.com/wallter/a2p2/compare/v0.19.0...v0.20.0
[0.19.0]: https://github.com/wallter/a2p2/compare/v0.18.0...v0.19.0
[0.18.0]: https://github.com/wallter/a2p2/compare/v0.17.0...v0.18.0
[0.17.0]: https://github.com/wallter/a2p2/compare/v0.16.0...v0.17.0
[0.16.0]: https://github.com/wallter/a2p2/compare/v0.15.0...v0.16.0
[0.15.0]: https://github.com/wallter/a2p2/compare/v0.14.1...v0.15.0
[0.14.1]: https://github.com/wallter/a2p2/compare/v0.14.0...v0.14.1
[0.14.0]: https://github.com/wallter/a2p2/compare/v0.13.0...v0.14.0
[0.13.0]: https://github.com/wallter/a2p2/compare/v0.12.0...v0.13.0
[0.12.0]: https://github.com/wallter/a2p2/compare/v0.11.4...v0.12.0
[0.11.4]: https://github.com/wallter/a2p2/compare/v0.11.3...v0.11.4
[0.11.3]: https://github.com/wallter/a2p2/compare/v0.11.2...v0.11.3
[0.11.2]: https://github.com/wallter/a2p2/compare/v0.11.1...v0.11.2
[0.11.1]: https://github.com/wallter/a2p2/compare/v0.11.0...v0.11.1
[0.11.0]: https://github.com/wallter/a2p2/compare/v0.10.0...v0.11.0
[0.10.0]: https://github.com/wallter/a2p2/compare/v0.9.0...v0.10.0
[0.9.0]: https://github.com/wallter/a2p2/compare/v0.8.1...v0.9.0
[0.8.1]: https://github.com/wallter/a2p2/compare/v0.8.0...v0.8.1
[0.8.0]: https://github.com/wallter/a2p2/compare/v0.7.0...v0.8.0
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
