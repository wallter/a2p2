## 7. Trust changes

**While admins are offline (T4).** Reachable members can exchange signed
membership entries, messages, replies and handled reports. Authority is
per room. A machine that administers another room still gets
`not_allowed` when it tries to invite, promote or remove a member here
without admin rights. A pending request is checked again at confirmation.

**Not modelled: join (T3).** The token holds a secret, the admin key's
fingerprint and addresses (PROTOCOL 5). The joiner checks the admin's TLS
key against the fingerprint and stops on a mismatch; sends the invite's id
and a proof made with the secret for its own key and the admin's, never
the secret itself, so a reader of the traffic cannot use the invite for
another key (D78); the admin machine, which keeps the secret only while the
invite can be opened, checks the proof, binds the invite to the joiner's
key (single use), keeps that key with it, and answers with a preview of
room, role, history and its own name (display only, which the joiner
records so status names the room's creator); a person on the joiner confirms
and the joiner accepts; the admin machine raises a request naming the
joiner's fingerprint, label, role and history; a person confirms; the
daemon revalidates, then stores the approval and the signed grant in one
transaction; the joiner polls. An invite is previewed, accepted, signed,
refused or expired (PROTOCOL 5.3). Once signed, `poll` returns the log,
expired invite or not, until the joiner is removed, which `poll` then says.
A machine that left locally but is still listed needs a fresh invite and
its person's yes to the preview. No choice means no history.

**A member that joins again** is not asked about on the admin's side: its key was
let in before, its role and history stay as they are, and nothing is signed. The
request is stored as approved, for the record. This is how a computer that connects
out only learns the new address of the one it dials: `a2p2 invite ROOM` there,
`a2p2 join` here. Why that sends nobody to a wrong machine is in
[Protocol 5.3](../protocol/05-join.md#53-states). `join --person` in a script
works the same.

**Background joins.** The daemon checks for pending joins at startup
and every five seconds. An empty scan stays valid until the store’s
write counter changes. The scan samples the counter before reading, so
a concurrent write can only cause another check. Active joins still poll
the admin, less often the longer it does not answer (once a minute after
ten minutes); time alone never ends one, because a joiner that slept
while the admin approved must still get the log. `status` and `doctor` list one waiting join for each room, and none
for a room this machine is a member of. If the newest join of a room failed, they say why, until
seven days after its accept. Startup restores addresses from the recorded joins once.
Accepting an invite and completing a join each teach the address book
only the admin addresses recorded for that invite. An idle check or
a join with a different admin leaves dropped addresses alone.

A signed join page restores the approved address if the admin belongs
to the room. The scheduler sees the membership and route together, even
if it removed the address while approval was pending. Both admission and
cleanup change the address book under the room membership lock and
release it before saving. The address
book serializes each snapshot with its write, so a delayed removal
cannot erase an address learned after the member rejoined.

**Room sharing between known computers (D258).** At each terminal a person
runs `allow pair COMPUTER` and checks the full key in the offer. Only a
unique match in a shared room is eligible. The confirmation is checked
against a fresh offer. A pair is a local allowance of kind `pair` naming
one key, with no room, place limit, networking grant or expiry. A new pairing
for the same key replaces it. Its id starts with `p_pair_`, so even a join
that resumes after a restart checks the terms of a paired join. A downgrade
to a version that knows only setup will end the permission at its zero expiry.

An agent explicitly selects a shareable room and a peer. The sharing computer
must be the only admin and must already listen. Local rooms and current or
former members are excluded. Up to five invitations per pair may be open for
ten minutes each. Only the named TLS key may bind one. The reference carries
the admin's short id and the random invitation value. The accepting agent
uses the corresponding local pairing and known addresses to construct the
ordinary token. Both computers still need a shared room. No automatic action
follows from receiving a reference in a message.

The same transaction checks as for setup apply, with one difference in
membership terms. Only a member with retained history is allowed. Neither
an admin role nor Remote Control is granted. `allow list` shows the latest ten
uses and `allow stop ID` stops further use. The decision to accept is made
when the join is recorded. A join already accepted can finish. Stopping does
not remove members, revoke copies or end other permissions.

**Setup permissions: a confirmation given in advance (D98).** A person may
allow, at a terminal on each computer, that agents connect them while
nobody is there. A permission is a row of the local table `allowances`: for
one room whose only admin is this machine, or for one join from one named
admin machine; with the machines named (required over one hour), the places,
the networking it may turn on from off, and the date and time it ends. What
it covers is decided by pure functions (`internal/node/allow_rules.go`) that
the store runs inside the transaction that acts:

- An invite made under it carries its id and is for an ordinary member,
  without history, for 10 minutes. The admin
  machine compares the key TLS proved with the machines named before it
  binds the invite.
- After the accept is stored, the admin machine approves the request by
  itself if the permission covers it: the checks, the place taken, the
  approval and the signed `add` are one transaction. Anything else leaves
  the request waiting for the person, and the place free. `not_caught_up`
  is never overridden. Waiting joins are decided again at start and every
  minute.
- The joining machine compares the admin the token names before it dials,
  the preview's role and history before it accepts, and what the signed log
  gives it before it keeps the room. Its place is taken when the join
  completes; until then it accepts no other, and keeps its networking, since
  the admin may have signed while it was away.
- A permission ends with its time, its last place, a clock more than two
  minutes behind the latest time it saw, a newer one for the same, the
  person's `a2p2 allow stop`, `net off`, `room remove` or `room leave`.
  Networking it turned on goes back to off if it ended unused.
- Its record is shown in `status`, the alerts and the page until a person
  has read the state they saw: with `a2p2 allow list` at a terminal, which marks what it
  wrote, or Dismiss on the page. An end that the person brought about is no news, unless
  a use of the permission is still unread; `allow stop` prints and marks both.

Nothing of it is on the wire: the entry is signed as for a person.

The joiner pins the label the person approved: a create entry whose
label is not the preview's is refused, and so is a new room whose label
reads as `local` (`display.LabelKey`) or holds a character the display
would escape (`DisplayHidden`). Rooms already stored are not checked; one
labelled `local` that is not this machine's local room is shown as its
label, `#` and the first 8 hex of its id (`Rooms.ShownLabel`, which
depends on that room alone, so request texts stay the same as rooms
arrive; agents see the same through `ShownLabels` unless another room's
label reads as it) and never resolves as `local`. For a room it
holds already, the joiner refuses a preview naming another create entry
or label, and takes each batch of the answer only as a pull takes it
(T4): if the admin machine is a member here before or after it. The
same holds for a join that pinned the room in an earlier run once this
machine is a member, and a join recorded by an older version under a
label other than the one held is refused, the room kept. Pages are kept
in memory until they make the admin machine a member, up to 1,024
entries or 16 MiB that this machine does not hold; otherwise nothing is
stored and the join is refused. Kept entries are given again once 64
more are kept, on the last page, or before a limit ends the join, so a
page of one entry does not check them all again. A page with more than
256 entries or 8 MiB, or one marked `more` that does not move past the
last, ends the join, and so does a join that reads more than 256 pages
or 256 MiB, or pages for 15 minutes, or for 2 minutes without an entry
this machine lacks (`ReasonJoinTooLong`). These bounds, the cursor and
the kept entries carry over the join's runs in memory until it ends or
the daemon restarts; the next run goes on from the last page read. Results show a room's label through `Rooms.ShownLabel`: room
info, unread counts, levels, request texts and quarantine. A join lifts the
`not_caught_up` gate only if its last page lists heads, all accepted
here, that are exactly the heads of the log here, and the admin machine
is a member here.

**Not modelled: requests for a person (P3), narrowed.** Signing log
entries, and sending a file that looks like a secret or goes into a room
where the person wants to be asked (D102), wait for a recorded confirmation
naming exactly what is approved, given on the local page or by `a2p2 confirm` in a
terminal (always-on machines are often headless). `a2p2 invite` and `a2p2 room
remove` at a terminal ask that same question themselves, so the person who
started the step answers it where they are (D249). `invite` waits for the
request made with its invite, and drops what was typed before the question, so
an early `yes` approves nothing. Turning networking on
and accepting a join invite are decided at a terminal, by `a2p2 net on`
and `a2p2 join`, each with a typed `yes` that the daemon records; the page
offers neither. `join` on a machine with networking off turns it on to
connect out only before the yes, to read the terms, and off again without one.
Pasting the invite is the way the CLI asks for, so the
secret stays out of the shell's history; `a2p2 join TOKEN` at a terminal
works too. After the yes, `join` waits up to 30 minutes for the admin
machine's person and says on stderr once a minute that it is still
waiting and that stopping is safe: the daemon keeps checking, and `a2p2
room list` shows the room once it is approved. No decision goes through agent tools. A same-user agent
set on bypassing it can; an OS-separated approver may come later.

**A join by a script (D236).** `a2p2 join --person`, away from a terminal, joins
a server or a bot without a question. The invite comes on standard input only.
It turns networking on to connect out only, as `join` does, and accepts
an invite for an ordinary member; one for an admin is refused, and networking
goes off again. It is refused in an agent's shell, since text the agent read could
bring the invite. The daemon logs and counts it like each use of `--person`.
Nothing changes at the admin machine: a person confirms, or allowed it
before (D98). The new member gets no grant (section 13), so it neither sees
sessions nor answers prompts
(`TestAServerJoinsByAScriptAndGetsNoRemoteRights`). An invite whose join is
complete previews as joined while this machine is a member, so a start script
may run again. Nothing retries a failed command but the script itself.

**The CLI and the person's identity.** Without `--as` the CLI acts as
`human@<own id>`, the id other members and agents take for the person.
An explicitly empty `--as` is refused. In a shell whose environment shows
a harness's agent (`CLAUDECODE`, `CLAUDE_CODE_ENTRYPOINT`, `CODEX_THREAD_ID`,
`CODEX_SANDBOX`, `GEMINI_CLI`, `OPENCODE`, `CURSOR_AGENT`,
`ANTIGRAVITY_AGENT`, `HERMES_SESSION_ID`, `AI_AGENT`) it acts
as that agent (by the name of its session, D208 in
[the inbox](06a-inbox.md); `A2P2_NAME` first when the shell has it), and says
on stderr which id it used. With the variables of two harnesses and no `A2P2_NAME`
it refuses and asks for `--as`. Person-only decisions (`confirm`, `net`, `join`, `room files`,
`room leave`, `allow`, and `needNet`'s prompt) refuse in an agent's shell even
when stdin is a pseudo-terminal. Elsewhere `send`, `ack` and an `inbox` that marks
entries seen act as the person only with stdin or stderr a terminal; `inbox
--peek`, `--thread`, `history` and `fetch` need no terminal. `a2p2 ui`,
whose address carries a one-time code that opens the page as the person, is refused in an agent's shell
and away from a terminal, with `--print` too. `--person` overrides the refusals of the commands that take
it (`confirm`, `net` and `allow` do not, and `join` not in an agent's shell); used away
from a terminal or in an agent's shell, the daemon logs it as a warning
and counts it in memory, and `status` and `doctor` show the count, the
last time and the command. These
are guard rails against mistakes and injected instructions: a program
running as the user can pass `--person`, drive a terminal or call the
socket.

A request's text is built from local facts and escapes every string that
can come from another machine (`EscapeDisplay`, PROTOCOL 10.8): the room
label a remote creator chose and the names in entries, each also isolated
(`Isolate`: U+2068 and U+2069; a `bdi` element on the page, its own line
in the terminal when it holds right-to-left text). Its line cannot be
cleared, reordered or split by them. A seconding request says the name
it carries was written by the admin who signed the first entry, shows
the name the room records for the machine, and names other members with
the name shown, compared without case, up to three by fingerprint and
the rest counted; the page and `confirm` no longer say the machine chose
it. Because the text depends on the room's members, every decision, an
approval or a decline, from the page, `a2p2 confirm` or any local API
client, carries the text it showed; the daemon (`Surface.Confirm`)
refuses one without it, one for a request not waiting (decided already,
or unknown), and one whose text changed, and compares the text again
under the decision lock.
The stored label and entries are not checked or changed: logs signed
before keep loading. The alert that this machine may have been removed
from a room, and the CLI's join preview, escape and isolate the room's
label the same way.

On the page, room labels, machine names, agent ids, message text,
notices, thread entries, reply previews and choices are escaped when
drawn (`escapeDisplay`, `escapeText`, `escapeChoice` in `escape.js`, the
same tables as the daemon's). Two rooms whose labels may be drawn the
same (escaped, in Unicode normal form C, with each run of Unicode white
space or blank braille as one space, without the invisible characters
the rules keep, and without case) are shown with their ids; `status`
does the same without NFC (`display.LabelKey`). The CLI's output and the text of MCP tool results
escape what other machines wrote the same way; `--json` prints the
stored strings, with the control characters U+007F to U+009F as JSON
escapes. What has the form of a room id names only the room with that id,
never one that has it for a label
(`TestALabelNeverStandsForTheIDOfARoom`). After that escaping, the page draws the text of a message
in the stream, in the thread view and in the cards of messages that ask the
person as markdown (`static/markdown.js`, served at `/markdown.js` under the
same content security policy): paragraphs, headings (styled divs with
`role=heading` below the page's own, no larger than a message's header
line), lists with one level of nesting, quotes, fenced and inline code,
bold, italic, rules and simple pipe tables, all built as elements with
`textContent`, never markup. HTML shows as typed; `[label](url)` shows the
label and the whole url in brackets, never a link; no image is loaded;
anything malformed or unclosed shows as typed (a fence is closed only by a
line of at least as many backticks and blanks, and shows its info string; a
link url keeps balanced parentheses). Quotes nest to 4 and inline
marks to 2, and one budget of 8 scan steps per character (and a floor)
bounds the work, after which the rest of the text shows as typed. A "Show as written"
link in each message's meta line (beside the buttons of a card) shows the
escaped text unchanged, as plain pre-wrapped text, the choice kept per view
(stream, thread, card); replying uses the raw text. Requests, file terms,
alerts and choices stay literal text, and the CLI and MCP output do not
change. The stream keeps what it drew for a message at its version, so a
redraw does not render it again. A message that asks the person (choices, or addressed
to `human`) is drawn under its own heading, apart from requests, with who asked, from which machine as
that room records it, and whether it was asked of the person or of
everyone; its choices are plain buttons, and the card says that they approve
nothing.
A choice whose button would not show it exactly as it is sent (a hidden
character, a line break, a blank other than U+0020, a space at either
end or next to another) is not sent: the person types the reply instead.
An emoji sequence in a choice is shown and sent as it is.

The editor names the destination below the message box. For a room post,
it explains how to include agents on the addressed level with `@everyone`.
For a single recipient, it shows the agent ID and reminds the sender that
everyone in the room can read the message. The selector and message box
both refer to this description. Room labels and agent IDs are escaped
and isolated as elsewhere on the page.

A reply defaults to the original author (D10). An explicit choice overrides
that default. The button reads “Post to room”, “Send” or “Reply”. For a
single recipient, its accessible name also includes the displayed agent ID.
Changing rooms restores the destination of that room’s own draft.

| Change | Entries | Confirmed on |
|---|---|---|
| Add a machine | one `add` by any admin [M3] | that admin and the joiner, or in advance (D98) |
| Remove a non-admin | one `remove` [M3] | that admin |
| Make an admin, one admin so far | one `admin` [M4] | that admin (and a new joiner) |
| Make an admin, more admins | matching `admin` from two [M4] | both |
| Remove an admin | matching `remove` from two, own vote not counted [M4, M5]; one, if the target signed a fork [M12] | each signer |
| Remove a machine being made an admin concurrently | matching `remove` from two [M4] | both |

`a2p2 room admin` replaces a lost admin (T9); the other admin sees the
first entry as a request [M4].

**Request budgets.** Requests this machine started (proposals, invite
accepts and sends with files) wait at most 32 per room, checked again in
the transaction that stores one. A proposal to remove an admin passes
that budget, once per target. Requests raised to second another admin's
entry have their own budgets, counting only requests whose entry still
waits: 32 in all per room, and 4 per signing admin. A signing admin past
its 4 takes only a spare place: one left after every other admin of the
room but this machine keeps the places of its 4 that it has not used. The
first removal of an admin per signing admin and target passes both
budgets and takes no place in them. So one admin that signs many waiting
entries takes the spare places on each other admin but not the 4 of
another admin (while the room has at most 9 admins: 8 others times 4 is
32), and cannot stop a removal of itself from being proposed or raised;
removals waiting do not crowd out other requests. With more admins, those
under their 4 can fill the 32 together. A pending request whose entry no
longer waits (another admin seconded it, or a later entry changed its
effect) is closed as
failed; if the entry waits again it is raised again. The flooder's
further entries stay in the log; each waiting entry without a request is
raised when a decision frees a place, after each batch, and at the next
start, a removal of an admin first, then in arrival order. If raising
fails after a decision or at start, the room's next batch or pull tries
again, and the start goes on.

**Admins by request (D113).** An invite makes a member unless it asks
for an admin (`--admin`): removing an admin takes two admins' votes (one,
if the admin signed a fork [M12]), so two admins cannot remove each other,
and silence is never a vote (T10). A room whose only admin's key is lost
keeps its members, but its admins cannot change. A stolen admin key keeps
its authority until two other admins remove it: with fewer, its holder can
still remove members and make admins. Either way, the way out is a new
room, invited afresh, with fingerprints checked another way. Nothing is copied into it: history and
files stay in the old room. Three admins let two remove a lost one.

**Three admins.** With `--admin`, the second machine gets one `admin`
entry; the third an `add` (it joins at once) plus `admin` entries from both
admins, confirmed on both and on the joiner. The model test
`TestFirstThreeMachinesBecomeAdminsWithTwoAdminConfirmations` covers only
resolution; `TestBootstrapFirstThreeMachinesBecomeAdminsWithBothAdminsConfirmingTheThird`
covers the daemon's code. A daemon never co-signs alone.

**Leaving.** A vote on one's own removal does not count [M5], so `a2p2 room
leave` (otherwise a machine cannot stop carrying a room) is local: the
room's data is deleted and its generation changes, so no late response
applies. Its files are deleted after the rooms lock is released, so
leaving a room with many files does not stall the other rooms' pulls and
approvals (other file work still waits for the deletions). Rejoining
needs a new invite; an admin removes it from the list. Since nothing
undoes it, the CLI asks at a terminal for a typed `yes`, and says first
when this machine is the room's only member or its only admin.

