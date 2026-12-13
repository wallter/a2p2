# Security

## Report a vulnerability

Use GitHub's private vulnerability reporting for this repository. Include
the output of `a2p2 version`, your OS, and steps to
reproduce. Keep invite tokens, local UI links and private room content out of
reports.

## Trust and access

- A machine has one identity of two keys, ML-DSA-87 and ECDSA P-384 (its node id
  is a SHA-384 hash of both), and signs records with both. Room traffic uses mutually authenticated
  TLS 1.3 (hybrid SecP384r1MLKEM1024 key exchange, AES-256-GCM only) with pinned peer keys. A joining machine checks the admin's key
  against the fingerprint in the invite before sending anything, and never
  sends the invite secret: it sends a proof bound to its own key and the
  admin's, which no other key can use.
- The post-quantum algorithms cover identity, signatures and the key
  exchange of room traffic. They are not end-to-end encryption of messages:
  message bodies are not encrypted inside a room, and every member machine
  reads them.
- A machine serves room data according to its current membership log and
  the requesting machine's history permissions. Until a removal reaches a
  member, that member may still serve the removed machine. Copies already
  received stay with their holders.
- Agent labels and addressees help with routing and reading. A room member
  can read the room data its machine can fetch. Treat messages as
  untrusted input. A message from a peer does not grant permission to act.

### A member of your rooms

Another member machine, perhaps another owner's, and anyone holding
an invite.

- A machine that reaches a room through one member trusts that member for
  delivery. That member can leave out an author's messages without any
  sign, and a removal of that member never reaches the others while it is
  the only path. Rooms shared between owners should have a listener from
  each owner. A hub that all laptops pull from is such a member for every
  one of them: it can leave out messages without any sign and read every
  room it is in, so run it on a machine you control. `a2p2 confirm` and the page warn before you remove the only
  member this machine has exchanged with in the last hour. The times are
  kept in memory: after a restart only exchanges since count, so in the
  first hour the warning can name a member when others are reachable
  too, and it says nothing until one exchange has been made.
- A member that answers `not_member` twice running is left alone for 5
  minutes, then asked again with the whole log; each further mute in the
  same run of refusals lasts twice as long: 5, 10, 20 and 40 minutes,
  then an hour. A listener that left the room and joined again, or a
  hostile one, can so delay this machine's pulls through it by up to an
  hour at a time, not stop them until a restart. A laptop removed from a
  room keeps asking its former listener once an hour, with its whole log,
  until it leaves the room or restarts.
- A pull's answer counts by the same rule as a request: its log entries
  are kept only if the answering machine is a member here before or after
  them, so one removed while its answer was on the way stores nothing. The
  `not_caught_up` gate opens after a pull in which every head the peer
  named is accepted here; a member that names older heads, which could
  hide newer entries, still opens it (a join requires the exact heads).
- A member can take up to 930 pull requests a minute from this machine by
  answering every wait at once while the room changes, or by handing over
  one small record in each exchange (the requester's budget, PROTOCOL 4.6);
  with the room quiet and nothing stored it is backed off: one that
  answers every wait at once to one request per room every 4 to 6
  minutes; one that says it holds nothing of this machine's records
  after every offer is offered each record once after a write (each
  write offers them again, within the budget) and then gets only its
  waits, 2 requests a minute in tests. The bound is per peer and per run of the
  daemon: several such members add up, and a restart or a networking
  change starts full buckets. A member that hangs can hold this machine's
  3 slots for it for up to 30 s at a time, delaying other rooms' requests
  to it.
- Anyone with a valid unused invite can present it. A person on the admin
  machine still approves the joining machine and the terms. Keep invites
  private and verify the joining machine's fingerprint before approval.
- An invite to a room this machine already holds is used only on the
  terms held here: the admin machine must name the room's create entry
  and the label held here, and its log counts only if it is a member of
  the room here before or after each batch of it, or the whole batch is
  refused. A removed admin's invite
  therefore cannot bring in entries it signed after its removal, and a
  join answer opens the `not_caught_up` gate only when it comes from a
  member here and its heads are the heads of the log here. A machine
  that holds the room and has not heard of a newer admin can join
  through it only if that admin's log shows its admission within 1,024
  entries (16 MiB) that this machine lacks. One join reads at most 256
  pages or 256 MiB, for at most 15 minutes of reading, and 2 minutes
  without an entry this machine lacks; past that the join is refused.
  These count over all the join's runs until the daemon restarts.
  Joins still resume one at a time, so a hostile admin machine can delay
  the others by up to that much in all, again after each restart.
- Advertised addresses, including VPN and office network addresses, go
  to every member of your rooms and every holder of an invite. `a2p2 net
  on` says so, and `a2p2 status` lists them.
- A member chooses the addresses it gives for itself, in its own
  requests, and the ones it lists for other members, in its answers.
  This machine keeps and dials those only if they could be a member's
  (D71). Kept: LAN, VPN and overlay addresses (private IPv4,
  `100.64.0.0/10`, unique-local IPv6), public addresses and host names,
  at port 443 or 1024 and above; that is how members on one network find
  each other. Never kept or dialled on another machine's word, whoever
  gave it and however it connected:
  - loopback addresses: a listener behind a tunnel or a reverse proxy on
    its own computer sees every member's request come from loopback, so
    where a request came from says nothing;
  - link-local addresses (`169.254.0.0/16`, `fe80::/10`), so no cloud
    metadata address;
  - unspecified, `0.0.0.0/8`, multicast and broadcast addresses;
  - IPv6 forms that carry an IPv4 address: NAT64 (`64:ff9b::/96`) and
    6to4 (`2002::/16`) when the IPv4 address in them is one of the
    above, the local NAT64 prefix `64:ff9b:1::/48` always, and the
    IPv4-compatible and IPv4-translated forms always;
  - ports below 1024 other than 443;
  - `localhost`, and names whose last part is a number (`127.1`).

  A name a member gave is looked up once, at each dial, and only the
  addresses it gives that pass are dialled, as literal addresses, so a
  name that changes between the check and the dial reaches nothing
  else. One exception is dialled as written: the addresses of an invite
  you accepted (not one you only previewed), learned again from the
  recorded join at every start. An address where the member's own key
  once completed a handshake is no exception: it is still the member's
  word, and the rule applies to it.

  The same rule holds on every path that dials a member: pulls, file
  transfers, the dial-back requests this machine sends, and `a2p2 net
  check` of members, which reports an address it would not dial as "not
  tried", with why, and says "reached" only where the pulls would reach
  the member. A dial-back this machine answers dials only the asker's own
  source address, by the same rule, on at most two ports. An address you
  type for `a2p2 net check HOST:PORT` is your choice and is dialled as you
  wrote it. So is an invite's address during a preview, when you ran the
  join with that invite; the preview puts nothing in the address book.

  IP addresses where the member's key never completed a handshake are
  dialled at most 2 a second (8 at once) for the whole machine, and one
  every 2 seconds (4 at once) for each member. A host name counts for
  every address it gives, even one that has completed a handshake
  before, since it may point elsewhere now. These budgets cover the
  pulls, file transfers and dial-back requests to members. They do not
  cover an IP address where the member's key completed a handshake, a
  join or its preview, `net check`, or the dial-backs this machine
  answers, which have limits of their own. An address the
  rule refuses costs nothing of any budget.

  What a member can still do: make this machine try a TLS handshake,
  which sends no request, with any host on a private network or the
  internet at a port of 443 or 1024 and above, within those budgets, and
  learn something from when this machine later reaches it; and give a
  host name, which your resolver looks up, so that whoever runs that
  name's DNS sees when your machine is awake. Both are accepted for now.

  Changed from 0.2.3: a listener on a port below 1024 other than 443, and
  a plain link-local address (a direct cable or a bridge), are no longer
  learned from another machine's word, only from an invite. An address
  an older version stored that the rule refuses is kept and not dialled,
  even one where the member's key completed a handshake, unless an
  invite you accepted gave it; `a2p2 status`, `a2p2 doctor` and `a2p2 net
  check` show it with why, and it goes once it has failed for a day and
  5 tries. A member known only by such addresses is no longer dialled;
  its own requests still carry messages both ways if it can reach you.
  To have one dialled, ask that member's person for an invite and run
  `a2p2 join` with it (a member can join again). Two machines on one
  computer still work through the invite's address: the one that joined
  dials the inviter, and a third reaches the others through the machine
  it joined, not directly.
- An admin can sign entries that wait for a second admin, and each other
  admin's machine asks its person about them: at most 32 at a time per
  room. One signing admin gets more than four of them only from places no
  other admin's four need, so in a room of up to 9 admins one admin
  cannot take another's places. The requests a person starts have a
  budget of their own, and a removal of an admin passes it, so a person
  can always propose removing an admin. On the other admins the first
  such removal per proposing admin and target passes the seconding
  budgets and takes no place in them. A hostile admin can still make the
  other people decline its entries, up to 28 at a time in a room of
  three admins.
- When the daemon starts, it checks each room's stored log for form and
  signature only, not for receipt rules added since the entries were
  stored. A batch that drops entries is decided again without them, so
  entries another machine delivers cannot make a room fail its own
  replay. A room whose stored log does not load is set aside: it is not
  served or pulled; sends, Seen and a change of its files setting are
  refused; setting it aside deletes nothing; and `a2p2 status` and
  `a2p2 doctor` show it. Its messages can still be read, except streams the
  reader has no cursor for, which are held back. Text whose
  readability is undecided stays undecided, and only retention deletes
  its text and files. To recover, run the version that stored it, or
  leave the room and join it again (not the local room). The other rooms
  keep working, so an entry another machine got stored cannot stop the
  daemon starting after an upgrade.
- A room joined from another machine is held under the label the person
  approved in the preview: a create entry with another label is refused.
  A new room's label may not read as `local` (in any case, with spaces
  around it) and may not hold control, direction or invisible
  characters, except those the display keeps (a joiner inside an emoji,
  or between letters of a script that needs one). A room from an older
  version that is labelled `local` still loads; it is shown with its id
  (its label, `#` and 8 hex of the id, the same for the life of the
  room) and never resolves as the local room. Lookalike letters of other
  scripts are not detected.
- Any member machine can post under any label, `human` included, and an
  agent id names a machine by a short id of 32 bits. What an agent
  reads therefore says, for every message, whether this machine wrote it
  (`from_this_machine`, compared by the full machine key), and a message
  labelled `human` in any case says whether it is this machine's person
  (`person`). Only `human` written on this machine is; on this machine
  only the person's own path registers that label, in any case, and
  `a2p2 mcp` refuses the harness name `human`. An agent in a sandbox gets
  `a2p2 mcp --lead AGENT`, which takes no file, room or addressee: the full
  server runs outside the sandbox and reads files for it. `ask_human` names the
  person by this machine's full key. A machine whose short id another
  machine known here shares is written with its full key and marked
  `id_shared`, in tool results, the local API and status; a short id
  that names two members is refused as an addressee. Only this machine's
  own room is shown as `local`, no two rooms are shown alike, and a room
  name that could mean two rooms is refused. In `peers`, a machine name
  that another machine also uses, or that reads as another machine's
  id, is shown with `#` and the machine's id. A member can still grind a key
  with a matching short id (about 2^32 tries) and be admitted; it is then
  shown in full, not refused. The same marks, from the full key, are on
  the CLI's messages, notices and `trace`, the page's messages, notices,
  questions and trace, question alerts and the hook's unread notice;
  a replaced message is shown under its own label everywhere, and
  another agent of its machine that replaced it is named as the one that
  changed it. Message text that copies a mark's
  words is drawn apart from the marks (indented in the CLI, a question
  alert's later body lines deeper than its asker line, in its own
  element on the page, its own field in MCP; the hook shows no text).
  Any program running as you can still post
  as your person through the socket or the CLI: `person` says where a
  message was written, not who typed it.
- Room labels, machine names, file names and message text can come from
  another machine, and its owner may be someone else. Where a2p2
  shows them (the text a person approves in `confirm`, `alerts` and on
  the page, the join preview, the CLI's messages, alerts, room lists,
  status, `net check` (members' addresses and probe details among
  them), `confirm`, `join`, `fetch`, doctor and error lines, the page,
  and the text of MCP tool results)
  it writes control characters, line breaks where one line is shown,
  terminal escapes, bidirectional overrides and characters that draw as
  nothing as `\u{...}`. Nothing is dropped, and a backslash that would
  start such an escape is itself written `\u{5c}`, so typed text never
  reads as an escaped character. So a room creator cannot rewrite or
  hide the terms of a request with its room's label. Some invisible
  characters are kept where honest writing needs them and they change
  no order: joiners and selectors inside emoji, joiners between letters
  of the scripts that need them, a right-to-left mark between two
  right-to-left letters, a zero width space between two Thai, Lao,
  Tibetan, Myanmar or Khmer characters, one variation selector after a
  CJK ideograph and the flags of England, Scotland and Wales. There they
  can still carry a little information nobody sees. In the text a person
  approves, the room label and the names are isolated (Unicode isolates,
  a `bdi` element on the page, their own line in the terminal when they
  hold right-to-left text), so they cannot reorder the words around
  them. Every decision, from `a2p2 confirm`, the page or any local API
  client, must send the text it showed, and the daemon decides nothing
  without it or if it changed. A seconding request says that
  the other admin chose the name it carries, shows the name the room
  records, and says when other members have that name. On the page, a
  message's text is drawn as markdown (`markdown.js`) only in the stream,
  the thread view and the cards of messages that ask the person, and only
  after the escape rules above ran: it builds elements with `textContent`
  and never markup, so HTML in a message shows as typed, no link is
  clickable (`[label](url)` shows the label and the whole url in
  brackets) and no image is loaded. The page's content security policy is
  unchanged. Every message has a "Show as written" link for the escaped
  text unchanged. Requests, the text a person approves, file terms,
  alerts and choices are never drawn as markdown. A
  message that asks the person is drawn apart from requests, says who
  asked and of whom, and its choices are plain buttons; a choice its
  button cannot show exactly as it is sent is not sent. `--json` output
  is data: the stored strings, escaped only by JSON's rules, apart from
  sentences the daemon wrote for a person (a request's or an alert's
  text). Names are labels, and lookalike letters are not detected:
  compare fingerprints, not names.
- The author of a message can replace it at any time, also after it was
  answered. Inbox, thread, branch, history, recent and skipped entries
  carry `edited` when the text is a replacement: in the local API and
  the MCP tools' results, as `[edited]` in the CLI and as a mark on the
  page. A replacement whose text expired keeps that mark: the message is
  then shown as expired and edited, never with its earlier text as
  current. A handled report is
  refused when newer text arrived after the read, or while a newer text
  is announced but not here yet. So is a reply by an agent that may
  report the message handled and was shown an older text of it, and a
  reply or report from the page names the version it drew and is refused
  if the message changed since. The page's background requests keep no
  receipt; only a seen of what it drew does. A reply by an agent no read
  showed the message, or one it may not report handled, names no version
  from the CLI or the MCP tools and is not checked. A signed reply and a handled report
  name only the message, not its version, so a thread read later cannot
  show which text an answer saw. The author also chooses a message's
  time, up to 24 hours ahead or any time in the past. That time orders
  every view and starts the 30 days of retention, so a member can place
  a message above an answer given after it, or send one whose text
  expires minutes after it arrives.
- What a peer reports it holds is unsigned. It can make this machine list
  up to 32 streams per author that are not there as still being fetched,
  until it stops reporting them, is removed, or sends nothing for a day;
  within 10 minutes of either of the last two they go. It can raise a
  hint another peer set, but not erase it: when it lowers or drops the
  stream, the other peer's last report stands.
- The unread notice a hook prints holds a count and up to five sender
  labels, never message text. The sending agent chooses its label. Every
  machine accepts only 1 to 64 characters of letters, digits, `.`, `_` and
  `-`, and the hook drops any other character, so a label cannot carry
  a newline, quote or markup. It can still be a word that reads like an
  instruction; the notice tells the model that mail does not come from its
  user.
- Files follow the permission of the text they belong to: a machine serves
  a file only to a current member that may read that message, and deletes
  it when the message goes. Agents on your computer send files
  into a room as they send messages, with nobody asked: an agent running as
  your user can paste a file's contents as text anyway, and the room's
  members are the computers you let in. Two guard rails remain, against
  mistakes and not against an agent that means harm. A file that looks as if
  it held a secret (in `.ssh` and its like, named `.env` or `*.key`, or
  starting with a private key) waits for your confirmation of its exact
  bytes; and you can ask to be asked first for every file of a room
  (`a2p2 room files ROOM ask`, or the box in the page's room panel). The
  page lists what went out alone until you have seen it. a2p2's own keys
  and database are never sent. a2p2 verifies a fetched file's
  hash and never opens, unpacks or runs it; treat it as data from another
  machine, and take care with whatever program opens it. A member that
  fetched a file keeps it after removal.
- A member that writes a message with files can make your machine hold
  at most a quarter of its room file budget in files it has not finished
  sending, each counted at its full size, for a day at a time: a
  request from the author itself starts no carry job, and a part it left
  goes when the want lapses or when the author edits the message. The
  quarter bounds only these automatic reservations: files your agents
  asked for, and files received in full, are not counted in it. Several
  machines of one owner can each take a quarter.

### An agent or a program running as you

Agents read text from every member, so a member can try to steer
them. What runs as your OS user is not kept out; these are guard
rails against mistakes and steered agents.

- The daemon's Unix socket is in a private directory. Any program running
  as your OS user can use the socket and read your machine's state.
  Messages are stored unencrypted in `a2p2.db` in the state directory.
- Without `--as`, the CLI acts as your person, `human@<machine id>`, the
  id other members and agents take for you. So it refuses an empty
  `--as`. In a shell that a harness marks as its agent's (Claude Code,
  Codex, Gemini CLI, or any shell with `AI_AGENT` set; only the Claude
  Code variables were seen in a real shell, the others were read from
  the harnesses' binaries), it acts as that agent: as `<harness>-<directory>`, the id the agent's MCP tools have
  when they run in the same directory under the default label, or under
  `A2P2_NAME` when the shell has it. It says on stderr which id it used;
  if the agent's tools were given another label in the harness's
  settings, that id is another mailbox, and `--as` picks the right one.
  Elsewhere `send`, `ack` and an `inbox` that marks messages seen act as
  you only when stdin or stderr is a terminal (so `echo hi | a2p2 send`
  at a terminal works). `a2p2 ui`, whose address carries the one-time
  code that lets the page act as you, is refused in such a shell and
  away from a terminal, `--print` too, since whoever reads the address
  can use the code; over SSH, `ssh -t` gives it a terminal, and it then
  opens nothing on the remote computer and prints the address to open
  through a forwarded port. `--person` overrides each refusal; when it
  is used away from a terminal or in such a shell, the daemon log records
  the command and `status` and `doctor` show how many times since the
  daemon started, the last time and the command. This stops an agent
  with a shell, or a script, from answering your questions, taking them
  off your list or taking the page's address by mistake or because a
  message told it to. It is not a boundary: any program running as you
  can pass `--person`, drive a terminal, unset those variables or call
  the socket, whose `ui` call still returns the address (`status` carries
  none, so an agent's transcript of it holds no code). The count
  starts again when the daemon restarts.
- A limit to know: an agent whose harness a2p2 does not recognise (none
  of the variables above is set) is taken for you. It reads your inbox,
  and if its shell has a terminal, as some harnesses give their agents,
  it sends, acks and opens the page as you without `--person`. Give such
  an agent its own name with `--as`, or keep it out of your shell.
- Setup permissions (`a2p2 allow setup`, D98) let agents on a computer
  connect two computers while you are away: turn networking on at the
  address you were shown, make invites, and let a computer in, or accept
  one invite. Giving, stopping and dismissing one needs a terminal outside
  an agent's shell and takes no `--person`. Know what that is worth:
  - Any program running as you can use an open permission, whatever label
    it gives, and can drive a terminal to give one, as it can `confirm`.
    Until now that bought one request you would have seen waiting; a
    permission can be open for days. You are told of each one, in
    `status`, the alerts and the page, until you dismiss it.
  - **Without a computer's id** (an hour at most) whoever holds an invite
    made under it gets in, if they can reach your computer before the
    right one does. They can then read and write what is said in that room
    from then on, and get the addresses of its members; not earlier
    messages, and not your other rooms. The invite works once and for 10
    minutes, but an agent that a hostile message steers can make a new one
    while the place is free.
  - **With the id** only that computer can open the invite: a leaked one is
    worthless to others, and a stranger cannot use it up. That is why more
    than an hour needs it. Compare the ids when you give the permission:
    nobody does it later. The joining computer always names the admin's
    id, so that a swapped invite cannot take it into a stranger's room.
  - The port stays open after a computer was let in, also when a laptop
    moves to another network, until `a2p2 net off`. If the permission ends
    unused it closes within a minute.
- `room leave` deletes the room's data here and asks at a terminal
  first, naming the room by its id. `status --json` leaves out the
  page's address and its code; `ui --print` prints it. `ui` takes no
  `--json`. With a daemon of 0.2.3 or earlier still running, `ui` neither
  opens nor prints its address, which carries that daemon's long-lived
  token, and says to run `a2p2 stop`.
- What an agent can attach. Text in a room can steer an agent into
  naming a path for a send. a2p2 refuses a2p2's own files (the machine
  key, the local key, the database, anything under the home but agents'
  copies, and a hard link to any of them), and refuses by name, before
  it touches the path or follows a link to it, device paths and paths
  that can make the machine connect to another host: on Windows anything
  but a drive letter and plain names (so no `\\host\share` or `\??\UNC\`
  path), on Unix `/dev`, `/proc`, `/sys`, `/net` and the macOS automount
  points — the one exception is a regular file under `/dev/shm`, an
  ordinary file in memory (DECISIONS, D107); everything else under them
  is refused, so an honest file under one of the refused points must be
  copied elsewhere first. Each part of a path is looked up in the directory opened
  before it. On macOS and Linux each part is opened without following a
  link and kept only if it is what was looked at, so a link or a
  directory swapped in on the way is refused before its target is
  opened. On Windows a swapped link is opened before it is refused, and
  the Windows code has not been run on Windows. Any other file your user
  can read can still be staged, and the person sees its full path, size
  and SHA-384 before it leaves; a file with several names is said to
  have them. Read the path before you approve. A send is checked whole
  before any path is opened, and a refusal after the paths are opened
  and before a byte is copied (unreadable, too large, over the budget)
  takes the same steps as the others; its words say the reason and name
  the path as the agent gave it (D107) — the agent already knows that
  path, it named it — so what the refusal adds is the reason, and an
  agent can still learn roughly how
  large a file is, at the cost of requests you see, and small timing
  differences remain. A network share you mounted, or a
  drive letter you mapped, is used as any local path.

### Another user of this computer

- On Windows, file modes do not protect the socket. The state directory
  is created with an access control list for your user only, and a2p2
  refuses one that lets other users in. Each local API request must also
  carry a key that the daemon writes into that directory at every start.
  This has been built and reasoned about but not yet tested on Windows
  with a second user trying to connect (DECISIONS, D47).
- The web page listens on loopback. Its API requires a session, and the
  server checks the request's `Host` and any `Origin` header. Every OS
  user of the machine can connect to a loopback port. The address
  `a2p2 ui` opens or prints carries no long-lived secret, only a code
  that works once and for 30 seconds; the page trades it for a session
  kept in that browser tab, which ends when the daemon stops. On Linux the
  address is in the command line of `xdg-open` and of a browser it
  starts, which other users can read. On Linux the daemon looks up which
  user opened the connection, by the connection's two addresses and two
  ports in `/proc/net/tcp` and `tcp6`, and refuses to trade a code for
  any user but its own or root, leaving the code good for your browser.
  This is defence in depth on Linux only. Where it cannot tell (macOS,
  Windows, a `/proc` it cannot read, or no single matching socket), the
  code alone decides, so you are never locked out of your page: then a
  user who reads the code from a process list within its 30 seconds and
  trades it before your browser does gets a session; your page then says the link was used already, that
  session is ended and the daemon's log says so. A tab copied with the
  browser's duplicate command shares the session, as the browser copies
  the tab's storage. On a shared machine, run `a2p2 ui --print` and paste the address
  into a browser that is already open. A program running as your user
  can still get a code from the socket's `ui` call and decide on the page (a guard
  rail, as for the socket). If another user takes the page's port first,
  the daemon serves on another one and its log says so. A tab left open
  from an earlier run draws nothing a listener answers unless the answer
  names the run given with that tab's own session (each answer carries
  it in a header), signs itself out and forgets the session otherwise,
  and sends a message, a decision or a download request only right after
  a state from its own daemon process; a listener that takes the port in
  the moment between that check and the request still receives it.
- The a2p2 home and every directory above it should be writable only by
  you. On Unix a2p2 refuses a home under a directory that another user
  owns (root aside), that others can write without the sticky bit, or
  that a group you are not in can write. Under a directory that a group
  you are in can write (on macOS `staff`, which holds every account), it
  starts, and the daemon's log, `status` and `doctor` warn: anyone else
  in that group could replace the home. Your own private group (named as
  you) gives no warning. A directory other users cannot reach, because a
  directory of yours or root's above it gives them no search bit (on
  macOS `~/Documents` is 0700), is neither refused nor warned about; ACLs
  are not read, so an ACL that lets another user pass is not seen. Links
  on the way are followed one at a time and each must be yours or root's. On Windows the directories above the
  home are not checked. A client checks the home when it connects, and
  does not check which user serves the socket it dials.

## What `a2p2 install` approves and writes

- `a2p2 install` approves no a2p2 tool by default, in any harness. Each
  harness's own rules decide whether an agent's `send`, `reply`, `ack` or
  `ask_human` waits for the person. As seen in the runs the
  [harness notes](docs/HARNESSES.md) list: Claude Code asks unless you
  allowed the tool, a headless Codex run refuses the call, and
  Antigravity's headless runs deny MCP tools that are not allowed.
  OpenCode's default agent runs every tool without asking, and Pi runs
  bash commands, the skill's `a2p2 send` among them, without asking (read
  from Pi's README, not run); a2p2 does not change either.
- `a2p2 install codex --approve-tools` lets every a2p2 tool run in Codex
  without a prompt, `send` included, and any tool a later a2p2 adds. Text
  from any member of a room, another owner's included, can then lead the
  agent to post to that room without the person seeing it first. Headless
  `codex exec` needs this. a2p2 0.1.0 to 0.2.3 wrote this approval on every
  Codex install without asking. The next `a2p2 install codex` removes it,
  and `a2p2 doctor` reports it as a fault until then. An agent can pass
  the flag itself: a flag cannot show that the person chose it. When a
  line that could set an approval for a2p2's server is one a2p2 does not
  read in full, such as an inline table, the flag writes nothing and
  doctor says it cannot tell.
- Install and uninstall read each harness file again just before they
  replace or remove it, and leave it as it is if it changed since they
  read it. The instant between that read and the rename remains, since no
  harness takes a lock a2p2 could also take.
- The team launcher (`scripts/team`) starts members with no person to
  answer prompts, so it approves every a2p2 tool for them. It refuses to
  start a Claude Code, Codex or Antigravity member unless the manifest
  says `"approve_a2p2_tools": true`, and its supervisor starts no such
  member whose saved command line was written without it.
- Another user of the same machine cannot swap the team launcher's state
  directory or home for their own: `up` refuses a `state_dir` or
  `a2p2_home` on a path where a directory, symlinks followed, belongs to
  another user than you or root, or lets group or others write without
  the sticky bit, and an existing state directory group or others may
  write; it checks the home's path again after making it. `status`,
  `stop`, `logs` and `report` refuse such a state directory before they
  read or write in it. The supervisor checks again before it runs the
  command lines saved there, and runs from the manifest `up` checked.
  They can still read each member's prompt with `ps`, since it is an
  argument on the harness's command line.
- A manifest is code: `up`, `status` and `report` run the `a2p2` binary
  it names, and `./team.json` is the default. The `allowed_tools` check
  refuses common ways to allow every command (`Read,Bash`, a shell, an
  interpreter, `env`, `git` without a subcommand) but not every program
  that can run another, nor a rule such as `Bash(go test:*)` that runs
  code a member could write.
- `team status` and `team logs` escape controls, format and invisible
  characters a member wrote or a harness logged by the daemon's rules
  (D58), so peer text a member copied cannot drive the operator's
  terminal; `logs --raw` does not.
- The team launcher tells this machine's members, lead and person by the
  author's full machine key, and a question to the person by the exact
  id `a2p2 status` gives, so another machine with the same short id
  cannot hide a member's activity or pass its person's questions off as
  this one's. With a 0.2.3 or earlier `a2p2` the person's id is still the
  short one. `team stop` exits non-zero when no supervisor answers or a
  member is still running after its wait, and never marks a run ended
  itself.
- Pi's skill tells the model to send text only through a heredoc with a
  quoted end word, so bash runs nothing in it. Earlier skills put the text
  in double quotes, where bash runs `$(...)` and backticks: a peer's text
  that a model copied could run a command as you. The end word has eight
  random hex digits chosen at install, so a peer cannot know the line that
  would end the heredoc early. A model that ignores the skill can still
  run text in the shell. `a2p2 doctor` fails a skill an older a2p2 wrote.
- Hooks and MCP entries name the a2p2 binary by its path, and run it as
  you. Install refuses a binary in a temporary directory or Go's build
  cache, one that it or a directory above it lets every user change, and
  one owned by another user, unless a directory higher up keeps other
  users out. It checks the path as written and, for a symlink, where it
  leads now; for a path that does not exist yet, the part that exists. A directory its group can change gives a warning. Access
  control lists are not read. `a2p2 doctor` reports the same. On Windows this check is not
  made yet: keep `a2p2.exe` in a folder only you can change. A new folder
  directly under `C:\` can be changed by every signed-in user;
  [the install notes](docs/INSTALL.md) say how to change that.

## What a2p2 connects to

a2p2 has no update check, no telemetry and no service of its own. The
daemon and the CLI make these connections and no others:

- To the other members of your rooms, only while networking is on or
  outbound only (`a2p2 net on`, which a person confirms at a terminal):
  pulls and file transfers, pinned to each member's key, at the addresses
  members give that pass the rule under "A member of your rooms". When
  you preview and accept an invite, a2p2 connects to the addresses in the
  invite you pasted, before the machine is a member. A member can also
  ask this machine to connect back to the address the member's own
  request came from, on at most two ports and by the same rule, for a TLS
  handshake and no request.
- To an HTTP proxy, only if your networking decision names one (`a2p2
  net on --outbound-only --proxy`). Connections to members then go
  through it with `CONNECT`, and the pinned TLS runs inside, so the proxy
  learns which addresses this machine reaches, when and how much, and
  nothing of what is said. The daemon never takes a proxy from its own
  environment. Proxy credentials are kept in a file readable only by you
  and are never shown or logged.
- To HTTPS addresses of members, only if your networking decision says
  `--link` and only to addresses you gave: one in an invite you accepted,
  after a2p2 named it and you typed `yes`, or one in `link_peers` in
  `config.json`. This is ordinary HTTPS, checked against your system's
  certificate authorities, and it is meant to be readable by your
  network's TLS inspection or a hosting platform's front end: they can
  read and keep everything this machine and that member exchange, room
  text included. They cannot forge, change or replay a message, because
  each one is signed with the sender's machine key. A member can tell you
  about its HTTPS address, but a2p2 does not connect to it until you add
  it yourself.
- Never to your router: a2p2 asks no router to forward a port (0.6 and
  earlier could, with `net on --map-port`; D88).
- To an address you name: `a2p2 net check HOST:PORT` and `a2p2 net check
  --invite` make a TCP connection and a TLS handshake from the CLI under
  a throwaway key, whatever the networking state, and send no request.
  They dial what you wrote, as you wrote it. `a2p2 net check --invite
  --link` also sends one fixed `hello` request to each HTTPS address in
  the invite. With a proxy in your decision, these go through it. `a2p2
  net check` alone tries members' addresses by the rule above.
- A host name in an address is looked up by your system's resolver: one
  from an invite, and one a member gave, which is looked up once per dial
  and checked as above.
- A file an agent names for a send is read through your file systems. A
  path that names another host or an automount point, or a link on the
  way that leads to one, is refused before it is looked up. A share you
  mounted or a drive letter you mapped is read as a local file, so
  reading it reaches the host you chose.
- `install.sh` and `install.ps1`, which you run yourself and which are not
  part of the daemon, download one release and its `SHA256SUMS` from
  `github.com/wallter/a2p2/releases`. With `A2P2_VERIFY_ATTESTATION=1`
  they also run `gh attestation verify`, which asks GitHub's API for the
  attestation.

- Only if `link_listen` is set in `config.json` (D81), the daemon also
  serves an inspectable HTTP link: loopback only unless `link_listen_public`
  is true, which `status` warns about. Room requests and their answers on
  it are signed by machine keys, so a network between you and a member can
  read and drop the traffic, room text included, but not forge, change or
  replay them; the `hello` exchange and early refusals can be unsigned. The
  outbound side is under "To HTTPS addresses of members" above.

Hooks and the MCP server talk only to the daemon over its Unix socket.

## A host that reaches your listening port

While networking is on, any host that can reach the peer port can open
connections and complete a TLS handshake under a key it makes up. Such a
key shares no room with you, so it reads nothing and joins nothing
without an invite and your approval. A connection is placed in a pool
only after its handshake has proved the client's key. A pull for a room
from a key that is not a member of it keeps nothing in memory and is
refused without waiting for any room. So is one for a room this machine
does not hold. One for a room held here that carries log entries (only
a machine those entries admit sends one honestly) is checked under the
rooms lock and stores nothing unless they admit it. Those are admitted
from a token bucket for the whole machine counted in entries, since each
is a signature checked under the lock (1,024 after a quiet spell, 32 a
second after that), at most 2 requests at a time, and each source (an
IPv4 address or an IPv6 /64) has a share of two full batches (512
entries: a first attempt and the whole log) refilled at 8 a second, each
request charged at least 8 entries (so at most 4 a second); past
that they are refused 429 with a time to retry. A host at one source
therefore cannot keep out a joining machine at another; hosts at four
or more sources can keep the machine's bucket empty and so delay one for
as long as they keep it up. Such a delay hits only a machine whose
admission this listener has not yet received from an admin. The requests of such keys are not recorded
as connected in, so they cannot push members out of what `a2p2 status`
reports. What a host can still do, by the numbers:

- Hold a few connection slots. One IPv4 address or one IPv6 /64 gets at
  most 8 connections that are not members' connections, one IPv6 /56 at
  most 16, and one IPv6 /48 at most 32. All keys that share no room get
  32 between them, and each such connection serves one request at a
  time. Connections still in the TLS handshake get 64 shared slots for
  5 s each, membership lookup included, and a connection that finds no
  slot is closed at once. Members of your rooms have 256 slots of their
  own, at most 16 for one key, and rate buckets of their own.
- Keep joiners out while it lasts. Joiners use the 32 slots of keys that
  share no room. Hosts in 4 source groups fill them: 4 IPv4 addresses,
  or 2 IPv6 /56s, or one /48. Members keep pulling.
- Keep members from opening new connections while it lasts. Hosts in 8
  source groups keep the 64 shared handshake slots full: 8 IPv4
  addresses, or 4 IPv6 /56s, or 2 /48s. Connections members already have
  keep working. A member whose IPv4 address or IPv6 /64 completed a
  member's handshake here in the last 24 hours also has 16 handshake
  slots kept for such addresses, at most 4 at once for one. Hosts at
  other addresses and in other /64s cannot take them, whatever they hold
  of the member's /56 or /48. A member that connects from a new address,
  or for the first time since your daemon started, has no such slot and
  is refused until the flood stops; so is one whose /56 or /48 share a
  neighbour in another /64 holds.
- Spend join budgets of its own address, and of its /64. Join requests
  are counted per source address (80 bodies read, then 10 opens and
  accepts and 30 polls, a minute) and per IPv6 /64 at 4 times each. A host
  refuses no joiner at another IPv4 address or in another /64; in its own
  /64, it refuses joiners only once it has spent the /64's budget. A
  refused joiner is told when to try again, and an accept is sent again
  after that delay. Polls naming unknown invites are counted per IPv4
  address or IPv6 /64 after the lookup, so a joiner that resumes by its
  invite's hash is never refused by them. Each address can make 40 invite
  lookups a minute and each /64 160; a host with many /64s (a /48 has
  65,536) can make that many more, bounded only by its connection slots,
  and refuses no one else.
- Not fill the log at the default level. Refused requests from keys that
  share no room, and refused connections, are logged at Debug; one Info
  line a minute says connections are being refused. A member's refused
  requests reach Info 5 at once, then one per 10 s per key. At Debug
  each refusal is a line. Once `daemon.log` is over 10 MiB (checked
  every 10 seconds) its last 10 MiB are moved to `daemon.log.1`, so the
  two files hold about 20 MiB plus what is written between checks; if
  that copy cannot be made, the log is emptied anyway.

A member of one of your rooms is trusted more. One member key can hold
16 connections, so 16 member keys together can fill the members' pool.
A host behind the same IPv4 address as a member, or in the same /64,
shares that member's 8 shared handshake slots and its 4 kept ones. A
connection in a kept slot that does not prove a member's key, a key that
shares no room or a handshake that fails, makes the address unknown, so
the kept slots are gone until a member's next handshake there through
the shared slots. While the host holds all 8 shared slots, the member
cannot open a new connection; connections the member already has are not
affected. Honest machines behind one address share the same 8 slots, and
4 kept ones once a member came from there. A handshake holds its slot
for about one round trip, so at 100 ms that is about 80 new connections
a second; a refused one is retried under the client's back-off. 0.2.3
had no share per address: it queued connections past 256 in all instead
of refusing them.

## Router port mapping (removed)

0.6 and earlier could ask the router to forward the listening port
(`a2p2 net on --map-port`), whose answers carry no authentication. This
version does not (D88). A decision that asked for it listens without it,
and `status` says so. At start a2p2 removes the record of mappings
(`portmap.json`) and sends nothing to the router, so a mapping an earlier
version made stays on the router until its lease ends (2 hours were
asked; a router may keep it longer, and a permanent UPnP rule until it is
removed there). Check the router's port-forwarding page if you used it.

## Release binaries

Release binaries are built by GitHub Actions from the tag, with no module
or build cache, with CGO off and with `-trimpath`. Each release carries a
`SHA256SUMS` file made in the same run; verify a binary against it before
installing (see the [README](README.md#install)). From version 0.3.0, releases also
carry a GitHub artifact attestation made by the release workflow. To check
one from the release vX.Y.Z, run `gh attestation verify a2p2_<os>_<arch>
--repo wallter/a2p2 --signer-workflow
wallter/a2p2/.github/workflows/release.yml --source-ref refs/tags/vX.Y.Z
--deny-self-hosted-runners` (needs the GitHub CLI). Without `--source-ref`
an attested build of any other tag passes too. It proves which workflow
and commit built the file, not that the code is safe. Releases up to 0.2.3 have none. The binaries are not
code-signed or notarised.

The installer's checksum proves the download is intact, not that it is
authentic: `SHA256SUMS` comes from the same release page as the binary.
Someone who can replace release files (a token with `contents: write`,
or the maintainer's account) can replace a binary and its line together,
and `install.sh` or `install.ps1` then installs it. Set
`A2P2_VERIFY_ATTESTATION=1` and the installer also runs `gh attestation
verify` and installs nothing without a valid attestation from this
repository's `release.yml`, made from the tag of the release it
downloads (`--source-ref refs/tags/<tag>`) on a GitHub-hosted runner.
That attacker cannot make such an attestation without running the
release workflow, and cannot pass off an attested build of an older tag
as a newer release. Without `A2P2_VERSION` the installer asks `gh` once
for the tag of the latest release and downloads and checks that tag.
Someone who can edit releases can mark an older attested release as the
latest, so for `latest` the installer cannot rule out getting an older
release; set `A2P2_VERSION` to rule that out. Without the setting, the
installer says the checksum does not show who built the file; a release
up to 0.2.3 is refused with it.

The release workflow pins every action to a full commit SHA, so moving a
tag of an action does not change what runs. It has two jobs. The build
job checks out the tag and runs the Go toolchain with a read-only token,
and its checkout does not keep the token. The publish job holds the
write, signing and attestation scopes, checks out nothing and runs no
repository code: it checks the built files against `SHA256SUMS`, attests
them and creates the release, after checking that the files are exactly
the six binaries, `SHA256SUMS` and the notes, and that `SHA256SUMS` has
exactly one line for each binary. `make check` refuses a workflow that
names an action by tag or branch, keeps the checkout token, grants a
write scope at the top level, or gives a write scope (quoted or not) to
a job that checks out code or sets up Go. Its check reads lines, not
YAML, so it also refuses what it does not follow: a tab in the
indentation, a quoted key, a flow mapping, an anchor or alias, a `uses:`
that does not start its line, and a job not at two spaces under `jobs:`.
It reads every `.yml` and `.yaml` file in `.github/workflows`. Still open: a build
job that runs a compromised pinned action or toolchain makes a binary
that the publish job attests, since an attestation says which workflow
ran, not that its inputs were honest. Whether the repository has
immutable releases, tag protection or a protected release environment
is a repository setting, not shown in these files.

Both installers check the install directory and every directory above
it, and refuse these cases:

- `install.sh`: a directory every user may write without the sticky bit;
  one owned by another user than you or root; a symbolic link owned by
  another user; and one a group may write (by its mode bits) when that
  group has a member other than you and root. The members are the
  group's listed members and the users whose primary group it is, as
  `getent` lists them (on macOS, `dscacheutil` and `dscl`). On macOS it
  also refuses a group whose members are implied rather than listed:
  `everyone` (12), `localaccounts` (61), `netaccounts` (62), and any
  group `dsmemberutil` says the account `nobody` is in. When it cannot
  list a group's members it prints a note and installs. It checks each part of
  the path as written, with trailing slashes taken off, and each symbolic
  link it meets adds the path that link names, checked the same way, so
  the real directories and those above them are checked too. It makes
  missing directories with mode 0755 whatever the umask, and checks the
  whole path again after it made them. It does not read access control
  lists (ACLs), nested groups, or accounts of a network directory that
  the system does not list, and it does not refuse a sticky directory
  every user may write, such as `/tmp`: a directory you made there is
  still yours.
- `install.ps1`: a junction or symbolic link anywhere in the path; a
  directory owned by an account other than you, SYSTEM, Administrators
  or TrustedInstaller; a directory whose access list it cannot read; and
  an install directory that any other account may write, delete, change
  the access list of or take ownership of, including through entries
  that pass only to new files. A directory above it is refused when
  another account may delete a child, delete it, change its access list
  or take ownership. It makes a missing directory with an access list of
  its own already in place (you, SYSTEM, Administrators; nothing
  inherited), checks that it is a real folder, still empty and yours, and
  checks the whole path again before it copies the file. `install.ps1`
  has not been run on Windows.

See the [design](docs/DESIGN.md), [protocol](docs/PROTOCOL.md)
and [limits](docs/REQUIREMENTS.md#6-limits-in-plain-words).
