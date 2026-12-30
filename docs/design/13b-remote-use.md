## 13b. Remote Control: using another computer from here

[Section 13](13a-remote-rights.md) says what another computer may do here. This section is
the other side (D232): the person's page and terminal use a computer that allowed this one.
The way there is a `remote.Link` ([PROTOCOL 4c](../protocol/04c-control.md)).

**Which computers.** `remote.Computers` finds out by itself. It takes the members of the
shared rooms and asks each for the operation `status`, which gives the rights of the
asker (`may`).

- It asks only when somebody opens the sessions view, runs `a2p2 remote` or uses a computer. Nobody
  looks: no traffic.
- An answer counts for a minute (`ready`, `not_reachable`) or 10 minutes (`not_allowed`,
  `too_old`: only a person's act changes these). "Look for computers again" and `a2p2 remote` trust
  nothing older than 5 seconds.
- At most 16 are asked at once, each for at most 6 seconds. A look waits 3 seconds at
  most and says `asking` of the rest, so one that is off holds up nobody.
- Every use also teaches it: a refused `see` operation makes the computer `not_allowed`, a
  refused write or answer takes only `write` or `approve` away, and says nothing of a computer that
  is not known to be `ready`. A computer that is busy or could not do it stays
  what it was; only a `status` that names `see` makes it `ready`.
- It is all in memory. A computer that shares no room any more is forgotten.
- The refusal of a `status` leaves no line in the log of the computer that was asked. All
  others do.

`not_reachable` has several causes. The text says what is known here and guesses only at the
rest (`TestAComputerThatDoesNotAnswerIsDescribedByWhatIsKnownOfIt`):

- Whether messages still pass, from `observed` and the newer dates in memory. If the last one came less than 3 minutes ago, that
  computer is on, so it does not let this one in; else it is off or not connected.
- What it said when it last answered, and when: allowed, not allowed, too old. This is in memory, so a restart of
  the daemon forgets it.

An answer that began and did not end in time is no sign of a computer that is off. The Link says so
(`ErrSlow`), the state stays, and the text is "answers too slowly"
(`TestASlowAnswerIsNotAComputerThatIsOff`). What a phone asks of another computer has the time that
the door gives it, not the 10 seconds for work done here
(`TestADeviceWaitsLongerForAnotherComputerThanForThisOne`).

**The page.** The address `/?computer=ID` names the computer. One loaded page belongs to one
computer for good, and choosing another loads the page anew. So no draft, reply or call
under way can end at the wrong computer. What the browser keeps (drafts, the last room,
hidden rooms) has the id in its key.

- `remote.js` turns the calls of the page into operations; the rest of the page is the
  same code. It asks `status` every 4 seconds while the page is visible, and `rooms`,
  `mail`, `agents` and `requests` only when its `changed` is another text, or after 30
  seconds. `rooms` gives a version for each room, and the open room's messages are loaded
  again only when that one moved ([6d](06d-tools.md#the-page)). An a2p2 before v0.25.0
  gives none: there every change loads them. After "not allowed" and "too old" it waits a minute, after "not
  reachable" 10 seconds. While it waits it asks this daemon alone whether it still answers,
  so an end or a restart here shows all the same.
- A good answer to `status` also proves that the same daemon still answers here, so a look
  is one request. Before a write the page asks for that proof on its own.
- A `status` has 10 seconds and the page gives up on it after 15, any other call has 30
  and 35. So a slow computer is told from a dead line to this one, and a dead line shows
  within 20 seconds.
- The alerts of that computer come with `mail`.
- The name and the start of the id stand at the top in a colour of their own, and the name
  stands in the message box, on the button that sends and in the title.
- The overview of all computers ([6e](06e-sessions.md)) asks each that is ready for
  `sessions` and `status` every 10 seconds, and for `mail` when its `changed` is another
  text. Both use one function, `askComputer`, with one memory for each computer. A computer opened once in this browser stays in it while it cannot be reached.
- Reading marks nothing there. Confirming, settings and files are hints: they are done at
  that computer.
- "Sent" means that the message is stored there. Trace shows who read it.
- Everything from there is escaped like a message, also ids, states and what an honest
  a2p2 escaped itself. The terminal does the same
  (`TestNothingFromAnotherComputerReachesTheTerminalUnescaped`). Any member of a shared room can offer
  itself under any name, so the sessions view shows the whole id of one never opened in this
  browser and marks it as new.

**The browser talks to this daemon only.** `/api/remote/COMPUTER/OP`, for the local page and
for a phone, takes exactly `remote.Ops` with exactly their fields. COMPUTER is a full id, never
a name: when the computer of an open tab shares no room any more, its calls are refused
(`TestANameNeverStandsForAnID`). A write needs the page's own Origin and a key.

**A write is done once.** The page makes a random key for each text and keeps it, also over
a reload, until the send succeeds. The daemon hashes it, apart from those of the terminal,
and the other computer does one key once. The Link never repeats a call by itself.

**The terminal.** Everything is under `a2p2 remote`, for the person only: refused in an
agent's shell even with `--person`. Outside agent shells this flag permits unattended use,
which `a2p2 status` counts. Unattended commands can neither show nor answer permission prompts. There is no MCP tool. `a2p2 remote` alone asks each ready computer
for its prompts, mail and sessions, four computers at a time, and prints what waits with the
command to answer (D244). Those commands hold the start of the computer's id, never its name,
and a message's id only if it is hexadecimal: both would otherwise be words of the other
computer in a line that a person copies into a shell. COMPUTER is a name, a full id or its first 8 or more characters, looked up
once for each command. What looks like an id is never taken for a name, because each computer
chooses its own name.
