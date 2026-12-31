## 13. Remote Control: who may see and write here

A person can let another computer of theirs read this one's sessions and messages and
write as them (D230). This section is about the rights. How a request arrives is not part
of it: `internal/remote` knows neither HTTP nor TLS nor SQL.

**A grant.** `a2p2 allow remote --machine ID` stores a row in `grants`: the computer's
full id, what it may do, and the date it ends (90 days unless `--for` says otherwise, at
most 365). `see` reads; `write` also writes; `approve` answers permission prompts
([13d](13d-permission-prompts.md)). Both include `see`, neither the other, and `approve` is given
only by name, to a computer and not to a phone. Only a person at a terminal can give a grant, and the two
computers must share a room at that moment. Sharing a room gives no right by itself. A phone
gets the same kind of row, without a room ([13c](13c-remote-door.md)).
Without `--machine` the command lists the computers that share a room, with their full ids, and
the person types the number of one; a name alone never chooses, since a computer picks its own.

**Every request is judged anew.** `remote.Serve` gets the id that the connection proved
and asks `grants.Book.Rights` before each operation. No grant, a stopped or expired one,
no shared room any more and a missing right all get the same answer, "not allowed". An
operation that began before the grant ended is finished.

- A grant ends with its time, `a2p2 allow stop`, a newer grant for the same computer, or
  the last shared room. The end is stored within a minute, and a clock set back does not
  undo it.
- The loss of the last shared room ends it in the same transaction that takes the
  membership away or leaves the room. Both computers must be members of the same
  room (D261). This includes a removal of this computer once it learns of it.
  The daemon logs the end after commit. While membership is being published,
  check the committed rows without holding the room state lock. This keeps
  unrelated admissions from interrupting access and makes a removal count
  as soon as it commits (`TestUnrelatedAdmissionKeepsGrantDuringPublication`,
  `TestOurRemovalFromTheLastSharedRoomEndsTerminalGrantsEvenOnReadmission`).
  Peer discovery still tracks known members to receive membership updates.
  A computer that is removed and admitted again needs
  a new grant, also when one pull brings both entries
  (`TestAComputerThatIsRemovedAndAdmittedAgainNeedsANewGrant`). A room set aside because
  its log cannot be read still counts as shared for this, but gives no right meanwhile.
- `config.json` can hold grants for a computer that a script sets up:
  `"remote": [{"computer": "FULL ID", "may": ["see", "write"], "until": "2027-03-31"}]`.
  It is read when the daemon starts; a bad entry stops the daemon with the reason, a date
  that is over does not. An entry may come before the shared room and counts while one is
  shared, also when one is shared again after a loss. `until` includes that day, in UTC; every output shows the end in the time of the computer, with the zone.
- An entry counts once. `a2p2 allow stop` ends it for good, also after a restart and when
  the same entry is written again. An entry with another date or other rights is a new
  grant. One taken out of the file ends, and counts again when it is put back.

**What can be asked.** `remote.Ops` is the whole list, each with its right and its fields.
A field that is not listed is refused, and so is an operation that is not.

| Right | Operations |
|---|---|
| `see` | `status` (short, with `may`, the asker's rights), `mail` (what waits for the person: questions and replies), `rooms`, `history`, `search`, `thread`, `trace`, `sessions`, `agents`, `requests` |
| `write` | `send` (also an answer to a question: `reply_to`, `reply_version`), `ack` |
| `approve` | `prompts`, `answer` (one prompt, once or deny) |

Nothing in it confirms a request, changes a setting or a room, gives a file's content or
gives, extends or shows a grant. `Serve` has no way to a third computer.

- **Reading marks nothing.** `see` gives what the page here shows, and no receipt and no
  "seen" is recorded: the person's mail here stays unread. `ack` and an answer do mark
  that one message, as they do on the page.
- **A message from elsewhere is a normal message of the person here.** Its record does not
  say where it was typed; the log does. It can direct agents, also those that ask for no
  permission, and the offer says so.
- **A write is done once.** Its key and the asking computer's id make the `client_ref` of
  the send ([6d](06d-tools.md)), so a repeated one gets the first result for 30 days, also
  after a restart. The same key with another text is refused.
- **Limits.** Arguments 64 KiB, a result 1 MiB less the envelope, 10 seconds. `history`, `search` and
  `thread` stop at 256 KiB of messages and say `more`; the next page is asked with
  `before` or `after`.

**The log.** `a2p2 remote log` shows when, which computer or device, the operation, the room or the
agents written to, and the result; never a text. Every write that was done and every answer to a prompt that counted has a line, also one
given at the page of this computer, which it names "this computer".
Reads, refusals and repeats have one a day for each kind, so that a page that asks every
few seconds neither wears the disk nor pushes the writes out. The last 2,000 lines are
kept. A refused computer that shares no room gets no line, and neither does a refused
`status`: a computer finds out with it whether it may ask ([13b](13b-remote-use.md)).

Grants show in `a2p2 allow list`, `a2p2 status`, the alerts and the page until the person has read them. One that the person ended or replaced is not shown again.
