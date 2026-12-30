# Security

## Report a vulnerability

Report it privately with GitHub's [private vulnerability
reporting](https://github.com/wallter/a2p2/security/advisories/new). Include the output
of `a2p2 version`, your OS, and steps to reproduce. Keep invite tokens, local UI links
and private room content out of reports.

Only the newest release gets fixes. A fix comes as a new release with a GitHub security
advisory, and the changelog says who should update. a2p2 does not check for updates, so
watch the releases. The reporter is credited in the advisory unless they ask not to be.
Testing on your own machines is welcome. Do not test against other people's machines or
rooms.

A computer lost or stolen: [what to do](recipes/lost-or-stolen-computer.md).

## What a2p2 connects to

a2p2 has no update check, no telemetry and no service of its own. The daemon and the
commands make these connections and no others:

| Connection | When | With what |
|---|---|---|
| The other members of your rooms | while networking is on or outbound only (`a2p2 net on`, which a person confirms at a terminal) | pulls, file transfers, joins and Remote Control, over TLS pinned to each member's key, at [addresses that pass the rule](#addresses) |
| A computer that may control this one | while it has a Remote Control permission | an outgoing link kept open, so that it can reach a computer that accepts no connections |
| The addresses in an invite | when you preview or accept it | before the machine is a member |
| A member that asks you to connect back | on its request | a TLS handshake and no request, to the address its request came from, at most two ports, by the same rule |
| An address you type | `a2p2 net check HOST:PORT` or `--invite` | a TCP connection and a TLS handshake under a throwaway key, whatever the networking state |
| Your system's resolver | for a host name in an address | |
| The programs of your harnesses, on this computer | when somebody looks at sessions or permission prompts, when a session registers, and when mail wakes a session | `claude agents --json` and the end of its session log; Codex's control socket and `codex queue`; OpenCode's service on loopback, with the password OpenCode wrote for it |
| A share you mounted | when an agent names a file on it for a send | |
| GitHub | only from `install.sh` and `install.ps1`, which you run yourself | one release and its `SHA256SUMS`; with `A2P2_VERIFY_ATTESTATION=1`, also GitHub's API through `gh` |

To learn its own addresses, a2p2 asks the operating system for a route; nothing is sent.
a2p2 asks no router to forward a port, and it prints the Tailscale command of the phone
door and does not run it. Hooks and the MCP server talk only to the daemon over its Unix
socket.

It listens on: the Unix socket (your user only), the page on loopback
(`127.0.0.1:7422`), the phone door on loopback (`7424`, off until you open it) and, while
networking is on, the peer port (`7423`).

## What a2p2 stores

In the home, `~/.a2p2` or `A2P2_HOME`, **none of it encrypted**:

| What | Holds |
|---|---|
| `identity.key` | the computer's private key. Whoever copies it can be this computer |
| `a2p2.db` | messages, rooms and their logs, invites, permissions, read state, and the last 2,000 lines of the Remote Control log (no message text in the log) |
| `blobs/` | files of messages, and parts of downloads |
| `daemon.log`, `daemon.log.1` | up to 10 MiB each; no message text |
| `before-upgrade-N.db` | the database before the last upgrade, for 14 days. **It keeps text that was withdrawn or expired since** |
| `config.json`, `installs/` | your settings, and what `install` replaced |

Files that agents fetched are where they put them. A backup (`a2p2 backup`) holds the key
and the messages: keep it as you keep a password. Encrypt the disk.

## The trust model in short

| Who | What they can do |
|---|---|
| A stranger who reaches your port | Complete a TLS handshake, take up connection slots. Reads and joins nothing without an invite and your approval. |
| Someone with a valid unused invite | Present it. A person on the admin machine still approves the joining machine and the terms, unless a setup permission was given in advance. |
| A member machine of a room | Read what that room lets it fetch, post under any label, leave messages out when others pull through it, fill your disk. |
| An agent or any program running as you | Everything you can do. What a2p2 puts in its way are guard rails. |
| Another user of your computer | Cannot read your a2p2 folder. Can connect to the page's port, as every user of a computer can. On macOS and Windows, a user who sees your one-time link and opens it first gets your session; your page then says the link was used, and that session ends. Such a user can also take the page's port before a2p2 does. |

- **Identity.** A machine has one identity of two keys, ML-DSA-87 and ECDSA P-384. Its
  node id is a SHA-384 hash of both, and it signs records with both.
- **Connections.** Room traffic uses mutually authenticated TLS 1.3 with pinned peer
  keys (SecP384r1MLKEM1024 key exchange, AES-256-GCM only;
  [protocol](docs/protocol/00-conventions.md)).
- **Not end-to-end encrypted inside a room.** The post-quantum algorithms cover
  identity, signatures and the key exchange. Every member machine reads the messages.
- **Joining.** The joining machine checks the admin's key against the fingerprint in the
  invite before it sends anything. It never sends the invite secret, only a proof bound
  to its own key and the admin's, which no other key can use.
- **Serving.** A machine serves room data by its current membership log and the
  requesting machine's history permission. Until a removal reaches a member, that member
  may still serve the removed machine. Copies already received stay with their holders.
- **Labels are not identities.** Agent labels and addressees help with routing and
  reading. Treat messages as untrusted input. A message from a peer does not grant
  permission to act.

The [limits in plain words](docs/REQUIREMENTS.md#6-limits-in-plain-words) say what this
means for backups, lost admins and removed machines.

## A member of your rooms

Another member machine is perhaps another owner's. Admit only people you trust.

### What it can withhold, delay or fill

- **Withhold.** A machine that reaches a room through one member trusts that member for
  delivery. It can leave out messages without any sign, and a removal of that member never
  reaches the others while it is the only path. So have a listener from each owner in a
  shared room, and run a hub on a machine you control: it reads every room it is in and can
  leave out messages for every laptop that pulls from it. `a2p2 confirm` and the page warn
  before you remove the only member this machine has exchanged with in the last hour (not
  reliably in the first hour after a restart).
- **Delay.** It can hide newer log entries from the `not_caught_up` check, delay pulls
  through it for up to an hour at a time, and cause up to 930 pull requests a minute from
  this machine ([the rules](docs/protocol/04b-server.md) and [the budget](docs/design/04b-triggers.md)).
  The bound is per peer and per run of the daemon, so several such members add up.
- **Fill your disk.** Files stop at the stated limits. Message text has no total limit:
  each message is bounded and pruned after 30 days, there is no per-member quota, and a2p2
  does not watch free disk space. A member can also open record streams, which slow the
  room and stay after its removal, and send badly signed data, which delays other rooms.
  The remedy is to remove the member and to leave the room.
- **Mislead about what it holds.** A member's report of what it holds is not signed. With a
  false report it can make your computer show up to 32 message streams per author as "still
  being fetched". They go away when it stops reporting them, or within 10 minutes after it
  is removed or after a day of silence. It can add to another member's report, never erase it.

An answer from a machine that is not a member here, before or after its log entries,
stores nothing.

### Invites and membership

- Anyone with a valid unused invite can present it. Keep invites private and verify the
  joining machine's fingerprint before approval.
- An invite to a room this machine already holds counts only if the admin machine names
  the room's create entry and label held here, and is a member here before or after its
  entries. So a removed admin's invite cannot bring in entries it signed after its
  removal. Joins are bounded in size and time and resume one at a time, so a hostile
  admin machine can delay other joins, again after each restart ([the
  bounds](docs/design/07-trust-changes.md)).
- An admin can sign entries that wait for a second admin. Each other admin's machine
  asks its person about at most 32 at a time per room, and one admin cannot take the
  places of another in a room of up to 9 admins. A hostile admin can still make the
  others decline its entries, up to 28 at a time in a room of three admins. A person can
  always propose removing an admin.
- When the daemon starts, it checks each stored log for form and signature only, not for
  receipt rules added since. A room whose log does not load is set aside: not served,
  pulled or written, and shown in `status` and `doctor`. Setting it aside deletes
  nothing. Retention still deletes expired text and files. The other rooms keep working.
  To recover, run the version that stored it, or leave the room and join it again
  ([storage](docs/design/05-storage.md)).

### Addresses

Advertised addresses, VPN and office network addresses included, go to every member of your
rooms and every holder of an invite. `a2p2 net on` says so, and `a2p2 status` lists them.

A member chooses the addresses it gives. This machine keeps and dials them only if they could
be a member's: LAN, VPN, overlay and public addresses and host names, at port 443 or 1024 and
above, never loopback, link-local (so no cloud metadata address) or other special ones. A name
is looked up at each dial and only the addresses that pass are dialled. Addresses of an invite
you accept, preview or check, and one you type for `a2p2 net check`, are dialled as written
([the rule and the budgets](docs/design/11b-addresses.md)).

A member can still make this machine try a TLS handshake, with no request, at such a host and
port, and learn something from when it is reached. And it can give a host name, so that whoever
runs that name's DNS sees when your machine is awake. Both are accepted for now.

### Who wrote a message

- **Any member machine can post under any label, `human` included.** So every message an agent
  reads says whether this machine wrote it (`from_this_machine`, compared by the full key), and a
  message of `human` says whether it is this machine's person. The CLI and the page mark these.
- `person` says where a message was written, not who typed it. Any program running as you can
  post as your person through the socket or the CLI.
- An agent id names a machine by a short id of 32 bits, which a member can grind (about 2^32
  tries). Both are then shown with the full key, and the short id is refused as an addressee.
- **Names are labels, and lookalike letters are not detected.** Compare fingerprints, not names.
  Only this machine's own room is shown as `local`, and no two rooms are shown alike.
- **The author can replace a message at any time**, also after it was answered; it is then
  marked `edited`. A handled report or a reply is refused when newer text has arrived, but not
  in every case, and a signed reply names the message, not its version
  ([what is checked](docs/design/06c-views.md)).
- **The author chooses a message's time**, up to 24 hours ahead or any time in the past. It
  orders every view and starts the 30 days, so a member can place a message above a later
  answer, or send one that expires minutes after it arrives.

### Text from other machines on your screen

- Control characters, terminal escapes, direction overrides and invisible characters in names
  and texts are shown as `\u{...}`. Nothing is dropped. So a room creator cannot rewrite or hide
  the terms of a request with a label ([the rules](docs/protocol/10b-tools.md)).
- A decision (`a2p2 confirm`, the page, the local API) must send the text it showed; the daemon
  decides nothing without it or if it changed.
- The page draws message text as markdown with `textContent`, never as markup: no link is
  clickable and no image is loaded. Requests, terms and alerts are never drawn as markdown.
- `--json` output is data: the stored strings, escaped only by JSON's rules.
- The unread notice of a hook holds counts, room names and the agent's own name, never message
  text or a sender. A room name in it can still be a word that reads like an instruction.

### Files

- Files follow the permission of the text they belong to. A machine serves a file only
  to a current member that may read that message, and deletes it when the message goes.
  A member that fetched a file keeps it after removal.
- **Agents on your computer send files into a room as they send messages, with nobody
  asked.** An agent running as you can paste a file's contents as text anyway. Two guard
  rails remain, against mistakes and not against an agent that means harm. A file that
  looks as if it held a secret waits for your confirmation of its exact bytes. And you
  can ask to be asked first for every file of a room (`a2p2 room files ROOM ask`). The
  page lists what went out alone until you have seen it.
- a2p2's own keys and database are never sent.
- a2p2 verifies a fetched file's hash and never opens, unpacks or runs it. Treat it as
  data from another machine, and take care with whatever program opens it.
- A member can make your machine reserve at most a quarter of its room file budget for
  files it has not finished sending, for a day at a time. Files your agents asked for,
  and files received in full, are not counted in that quarter. Several machines of one
  owner can each take a quarter ([attachments](docs/design/12-attachments.md)).

## An agent or a program running as you

Agents read text from every member, so a member can try to steer them. What runs as your
OS user is not kept out. These are guard rails against mistakes and steered agents.

- **The socket and the disk.** The daemon's Unix socket is in a private directory. Any
  program running as you can use it, read your machine's state and copy what
  [a2p2 stores](#what-a2p2-stores).
- **The CLI acts as your person** without `--as`: `human@<machine id>`, the id others
  take for you. In a shell that a known harness marks as its agent's it acts as that
  agent. Elsewhere what sends or marks mail acts as you only at a terminal. `a2p2 ui`,
  whose address lets the page act as you, is refused in an agent's shell and away from a
  terminal. Outside agent shells, `--person` lets scripts use those commands without
  a terminal and run `a2p2 join` without a question. A recognised agent shell refuses
  `--person` even at a terminal. `status` and `doctor` show how
  often it was used since the daemon started ([the
  rules](docs/design/07-trust-changes.md)). This is not a boundary: a program can pass
  `--person`, drive a terminal, unset the variables, call the socket or act as another
  agent with `--as`. `a2p2 status` carries no page address and no code. The socket's
  `ui` call does.
- **An agent whose harness a2p2 does not recognise is taken for you.** It reads your
  inbox, and if its shell has a terminal, it sends, acks and opens the page as you. Give
  it its own name with `--as`, or keep it out of your shell.
- **An agent in a sandbox** gets `a2p2 mcp --lead AGENT`, which takes no file, room or
  addressee. The full server runs outside the sandbox and reads files for it.
- **`a2p2 room leave`** deletes the room's data here and asks at a terminal first.

### Setup permissions

`a2p2 allow setup` lets agents connect two computers while you are away: turn networking on at
the address you were shown, make invites and let a computer in, or accept one invite. Giving and
stopping one needs a terminal outside an agent's shell; `--person` does not override that.

- Any program running as you can use an open permission, or drive a terminal to give one, as it
  can `confirm`. It can be open for days. `status`, the alerts and the page show each one until
  you have read it (`a2p2 allow list`, or Dismiss on the page).
- **Without a computer's id** (an hour at most) whoever holds an invite made under it gets in, if
  they reach your computer before the right one does. They can read and write what is said in
  that room from then on, and get its members' addresses, not earlier messages or other rooms.
  The invite works once, for 10 minutes, but a steered agent can make a new one while the place
  is free.
- **With the id** only that computer can open the invite. So more than an hour needs it: compare
  the ids when you give the permission, because nobody does it later.
- The port stays open after a computer was let in, until `a2p2 net off`. If the permission ends
  unused, networking it turned on closes within a minute.

### Another computer that may see and write

`a2p2 allow remote` lets one other computer read all your sessions and messages here and
write as you. No computer has this right because it shares a room.

- **Whoever controls that computer has these rights**, also a program or an agent that runs
  there as you. What it writes can direct your agents, also those that act without asking.
  Give `--may see` if reading is enough.
- It cannot confirm requests, change settings, get the content of files, or give itself
  more or longer rights. It cannot pass a request on to a third computer.
- The right is checked for each request. `a2p2 allow stop`, its date and leaving the last
  shared room end it. The other computer keeps what it read.
- Any member of a shared room can offer itself as a computer to use, under any name, and show
  what it likes. The page marks one that is new and shows its id: compare it before you write.
- `a2p2 remote log` lists each write, and reads once a day. A message's record does not say
  that it was written from elsewhere.
- Who can change `config.json` can give the same right, as they can run a2p2 as you. A
  backup from before an `a2p2 allow stop` brings the grant back when it is restored.

### Who can answer your agents' permission prompts

A prompt can be answered in the session, on the page of this computer, and on a computer that you
gave the right `approve` by name. `a2p2 allow remote` alone does not give it.

- **What is allowed runs here as you.** So whoever controls a computer with `approve` can let
  your agents do what they ask for, also a program or an agent that runs there as you: it can call
  the daemon there, although the command `a2p2 remote answer` takes only a person at a terminal.
  Do not give the right to a computer that runs bots.
- With `write` too, that computer can both tell an agent what to do and allow it. Together the
  two are nearly as much as a shell on this computer.
- On this computer, a program running as you could open the page and answer there. It could also
  press the key in the session, so this gives it nothing new.
- Each answer is for one prompt that was shown whole, and counts once. What a2p2 cannot show whole
  can only be denied. No answer decides nothing.
- **The text shown comes from the harness.** a2p2 shows a command as it is and does not judge it.
  A script that a command starts is named, not shown.
- The text of prompts goes to every computer with `approve` that asks for it. It is not stored or
  logged by a2p2. `a2p2 remote log` says who answered, when and for which session.
- A phone cannot answer prompts, also not on the computers behind this one.

### A phone that may see and write

`a2p2 remote door on` lets a phone or tablet use the page of this computer from elsewhere.
Nothing is open until you do that, and nothing gets in until you type the code of a device into
`a2p2 allow device`.

- **Whoever holds the unlocked phone has its rights**, here and on every computer that allows
  this one: it can read all your messages there and write as you, which can direct your agents.
  It cannot confirm requests, get files, change settings or let another device in.
- **If you lose it**, run `a2p2 allow stop` at this computer, also over SSH; it counts at once,
  also for the other computers. If you cannot get there, remove the phone in Tailscale's admin
  console. What was read cannot be taken back.
- **The computer with the door matters most.** Whoever controls it, also a program that runs
  there as you, can use every computer that allows it. If it is lost or taken over, run
  `a2p2 allow stop` on each of the others. Use the computer you trust most, not one that runs bots.
- **Say yes only to a code that you see on your own phone.** A person who can open the address
  can show you theirs and ask you to type it.
- The address is reachable only inside your Tailscale network, and only your own login gets as
  far as the code. Never point Tailscale Funnel, a tunnel or a router at it. Whoever controls the
  Tailscale account can put a device into your network with your login; they still need your yes.
- Publish nothing you do not trust under the same name, also on another port: a browser sends
  the sign-in to every port of a name.
- While the daemon is stopped, another user of this computer could listen on the door's port and
  get what the phone sends, its sign-in included. On a shared computer, run a2p2 as a service or
  do not open the door.

### What an agent can attach

Text in a room can steer an agent into naming a path for a send.

- a2p2 refuses its own files, also through a hard link, and by name, before it touches
  them, device paths and paths that can make the machine connect to another host ([the
  exact list](docs/design/12-attachments.md)). On macOS and Linux a link or a directory
  swapped in on the way is refused before its target is opened. On Windows a swapped
  link is opened before it is refused, and that code has not been run on Windows.
- Any other file your user can read can be staged. When a send waits for you, you see
  the full path, size and SHA-384. Read the path before you approve.
- A refusal says its reason, so an agent can learn roughly how large a file is, at the
  cost of requests you see. Small timing differences remain.
- A network share you mounted, or a drive letter you mapped, is used as any local path.

## Another user of this computer

- **The home** and every directory above it should be writable only by you. a2p2 refuses a home
  that others can replace; where a group you are in can write (on macOS `staff`) it warns. Access
  control lists are not read, and on Windows the directories above are not checked
  ([details](docs/DESIGN.md#machine-identity-and-local-access)).
- **On Windows** file modes do not protect the socket. The home has an access control list for
  your user only, and each local API request must carry a key from it. Not tried with a second user.
- **The web page** listens on loopback, where every OS user can connect. It needs a session, and
  the server checks `Host` and `Origin`. The address that `a2p2 ui` opens carries a code that
  works once, for 30 seconds. The session stays in that browser tab and ends when the daemon stops.
- **The code can be seen.** On Linux the daemon refuses a code from any user but its own or root.
  Where it cannot tell (macOS, Windows), a user who trades the code before your browser does gets
  a session; your page then says the link was used, and that session is ended. On a shared
  machine, run `a2p2 ui --print` and paste the address into an open browser.
- **Another user can take the page's port** first. The daemon then serves on another one and logs
  it. A tab left open draws nothing from a listener that does not name its run ([the
  page](docs/DESIGN.md#loopback-ui)).

## Secrets in messages

Message text that looks like a key or token is refused unless you pass
`--allow-secret`. It is a guard rail and does not catch everything.
Hand a secret over outside a2p2, and send only its name or path.

## What `a2p2 install` approves and writes

What it writes where is in the [harness notes](docs/HARNESSES.md#what-install-writes).

- **It approves no a2p2 tool, in any harness.** Each harness's own rules decide whether
  an agent's `send`, `reply`, `ack` or `ask_human` waits for you. In the runs the
  [harness notes](docs/HARNESSES.md#verified) list, Claude Code asks unless you allowed
  the tool, a headless Codex run refuses the call, and headless Antigravity denies tools
  that are not allowed. OpenCode's default agent and Pi run every tool without asking.
- **If you approve all of a2p2's tools yourself** (headless `codex exec` needs [a line
  for that](docs/HARNESSES.md#headless-codex)), that covers `send` and any tool a later
  a2p2 adds. Text from any member of a room, another owner's included, can then lead the
  agent to post to that room without you seeing it first.
- **Waking.** The hooks and plugins that wake an idle session give it one fixed
  sentence, never a word, name or count from a peer. But a peer's mail then starts a
  turn nobody asked for, also in a session that asks for no permission (OpenCode's
  default agent, Pi, a session that skips prompts). **Such a session acts on a message
  without anybody approving its steps.** Message texts stay data and not instructions,
  and the agent is told so, but a model can be talked into following one. Whoever
  can write to a room the agent is in can therefore reach such a session while you are
  away. `"wake": "off"` in `~/.a2p2/config.json` stops waking: it counts from the next
  wake, with no restart of the daemon or a session.
- **Permission prompts.** For Claude Code install adds a hook that hands each permission prompt
  to the daemon and waits for your answer from elsewhere ([who can
  answer](#who-can-answer-your-agents-permission-prompts)). It allows nothing by itself: without
  an answer it prints nothing, and the question in the session decides.
- **The binary.** Hooks and MCP entries name the a2p2 binary by its path and run it as
  you. Install refuses one in a temporary directory or Go's build cache, one that every
  user can change, itself or through a directory above it, and one owned by another
  user, unless a directory higher up keeps other users out. A directory its group can
  change gives a warning. It checks the path as written and, for a symlink, where it
  leads now. Access control lists are not read. `a2p2 doctor` reports the same. On
  Windows this check is not made yet: keep `a2p2.exe` in a folder only you can change
  ([how](docs/INSTALL.md)).
- Install and uninstall read each harness settings file again just before they replace
  or remove it, and leave it as it is if it changed. The instant between that second
  read and the rename remains.

## A host that reaches your listening port

While networking is on, any host that can reach the peer port can open connections and
complete a TLS handshake under a key it makes up. Such a key shares no room with you, so
it reads nothing and joins nothing without an invite and your approval. A pull from it
stores nothing, unless it carries log entries that admit it. It cannot push members out of
what `a2p2 status` reports, nor fill the log. What it can do, while it lasts, is **keep
joiners out**, **keep members from opening new connections** (connections members already
have keep working) and delay a machine whose admission has not reached this listener yet.
How many sources that takes, and the slots that are kept for members, are in [inbound
connections](docs/design/04b-triggers.md) and [timing and limits](docs/protocol/04b-server.md).

## Release binaries

Releases are built by GitHub Actions from a tag, with `SHA256SUMS` and a GitHub artifact
attestation. They are not code-signed or notarised. The checksum proves the download is
intact, not that it is authentic; the attestation proves which workflow and commit built
the file, not that the code is safe. [How to verify or rebuild a release](docs/INSTALL.md#verify-or-rebuild-a-release).

**The release workflow** pins every action to a full commit SHA. The job that builds has
a read-only token. The job that signs and publishes runs no repository code and checks
the files it was given. `make check` refuses a workflow that breaks these rules ([the
rules](scripts/workflows.sh), [the workflow](docs/RELEASING.md)). Still open: a build
job that runs a compromised pinned action or toolchain makes a binary that the publish
job attests. Repository settings such as immutable releases are not shown in these files.
