## 6. MCP tools (golden file) (continued)

| Tool | Local call |
|---|---|
| `create_room(label)` | `room/create` with the new label in `room` |
| `send` | `send` with `names`. `to: ["everyone"]` means everyone: it goes out with `to` omitted and, unless the text already has the mark (or `replaces`), with `@everyone ` in front, which a `note` says. `human` in `to` is the person at this machine. `note` is the answer's `notes` in one line |
| `reply(id, text, to?)` | `send` with `reply_to` (and `to` if given), then `ack`. `handled_report` is there only when the report failed: `not sent: <ack's refusal>`. A post not addressed to this agent needs none |
| `ack(id)` | `ack`. A repeat succeeds with `already: true` and the first report. A refusal says which: no such message here, not addressed to you, your own message, or no read has shown you its text |
| `inbox` | `inbox`, then `seen`: [below](#inbox) |
| `whoami` | `identity`: [below](#whoami) |
| `peers` | `status` naming the caller: [below](#peers) |
| `ask_human` | `send` to `human` with `choices` |

### inbox

An unread read calls `inbox` with `max_bytes`, then `seen` with the `key` and `version`
of every entry returned whole (D207).

**The page.** The tool has no size argument (D250): the shim asks for 18,000 bytes, or
the lower cap of its harness. Only a worker's `inbox` takes `max_bytes` (512 to 32,000;
1 to 511 and negative values are refused).

- The budget counts the whole result text the model reads, as the shim renders it. The
  daemon returns the oldest entries that fit, and `more` counts those held at its look
  that did not. What is left out gets no receipt.
- If the oldest unread entry alone does not fit, the shim asks again for that one entry
  at up to 32,000 bytes (or the harness cap), so the same call returns it. A worker that
  gave `max_bytes` is refused instead (`too_large`), with the size needed.
- An entry larger than that comes alone, with its text cut between characters.
  `text_cut` says how many rendered bytes were left out and how to read it whole. It
  stays unread until a view gives it whole.

**Lower caps of a harness.** Under Claude Code (`--harness claude`) the cap for unread
pages is `min(25000, MAX_MCP_OUTPUT_TOKENS) - 1000` bytes, within 512 and 32,000 (D74).
The variable comes from the server's environment, and the least positive reading a
lenient parser could make of it counts. Empty, non-numeric, zero or negative leaves
25,000. Under Antigravity (`--harness agy`) the default and the cap are 9,500 bytes
(D181).

- The default is at most the cap, and the oldest entry is asked for alone when it does
  not fit, and cut at the cap. The call passes the cap as `ceiling`.
- An entry whose fields besides its text pass the cap comes alone with no text and
  `text_cut`: the only result over the cap, within 32,000. A note of the server's own is
  added only when the result with it fits.

**Waiting.** `wait_seconds` is 0 to 30, or 0 to 120 under Claude Code (less when
`MCP_TOOL_TIMEOUT` is under 130 seconds). A longer wait is taken as the cap and a
negative one is refused (D107). A wait that ends with nothing sets `waited: true`. A
cancelled call marks nothing.

**Other views** mark nothing seen, apart from a cut message they give whole:

| Argument | Local call |
|---|---|
| `thread` | `thread`, with `after` only what follows that message |
| `recent: N` (1 to 50, a larger one taken as 50) | `history` of `room` (default local) with `limit: N` |
| `skipped` | `history` with `skipped` for `room` (default every room) and `limit: recent` (default 50): what this agent's level kept out and it has not confirmed, oldest first (U3) |
| `peek` | `unread` with `lines`: unread counts per room and up to 10 first lines (U4) |

Refused before anything is confirmed: two of the views `peek`, `thread`, and `recent` or
`skipped` in one call, `wait_seconds` with any of them, and a view with `fetch`.

**Arguments that are gone.** A session that was open before an upgrade still has the old
tool list. `level`, `limit`, `first` and `max_bytes` are refused with what to use instead
(`level` is now on `whoami`), and nothing changes.

### whoami

- `identity` for this agent (D121). On `not_registered` it registers again and retries
  once. Marks nothing.
- `level` (`all`, `addressed` or `none`) sets the level first, for `room` or, without it,
  for every joined room. `room` without `level` is refused. A result that sets a level
  lists the rooms the call would otherwise leave out as quiet.
- Each room carries `level` and `unread`, the count of what `inbox` would show (left out
  at level `none` when 0), with `to_you`, how many of them name the agent, when above 0
  (D201).
- `name` gives the session a valid non-`human` label for its tools, shell commands and
  hooks when they share a session ID, unless the launcher pinned `--name` or
  `A2P2_NAME` (D208). In Antigravity the MCP session has its own ID. The reply
  explains how to use the same name in the shell and hook. A
  sub-agent has the session of its parent, so a name renames both. A further session
  open in the folder has a longer automatic name (D246), shown in `agent`.
- `wake` says how mail reaches the session: by itself, by a background wait or by inbox
  checks (D99, D118).

### peers

- Per shared room the short ids of its `machines` and `admins`, at most 64, and the
  `agents_seen_writing` of other machines (`agent`, `last_seen`), at most 64. The local
  room is not listed: its agents are `local_agents`. A machine is named once, in
  `other_machines`.
- An agent of another machine shows only once a message of it is held here: the node
  learns of agents from their messages alone. A `note` says so while a member machine has
  none.
- `local_agents` lists the agents of this machine with `harness` and `last_active` (RFC
  3339, left out when none was recorded), at most 25.
- Both list only active agents (D187: used in the last 3 days, which does not say that a
  session is open) and the person. `listening: true` does, and goes when its connection
  closes. `agents_seen_writing_omitted` counts those past the limit,
  `local_agents_omitted` those left out, and `note` says how to see one of this machine
  and that a send to one works.
- With `local_agent` (D128) the answer has only `local_agents`, with zero or one exact
  label match, however long ago it was here, and `inactive: true` when it is not active.

### Arguments

**Scope.** Omit optional fields to use their defaults. Blank strings in `room`,
`reply_to`, `replaces`, `thread`, `after`, `before`, `level` (`whoami`) or `fetch` return
`invalid_request` before any daemon call. On `send` and `reply`, a supplied `to` must
contain at least one recipient. Blank entries, `[]` and `null` fail. The same rule
applies to `files` on `send`. To withdraw, supply the message ID in `replaces` and set
`text` to `""`.

**Filtered unread mail (D122).** On an unread read or wait, `from` takes sender labels
or `label@machine` IDs, 1 to 16 strings of 1 to 256 bytes each. Omitted or null means no
constraint. Only matches end a wait, count toward `more`, or get a receipt. Notices and
other messages stay unread. Omit the filter periodically to review the whole inbox.

The shim rejects an empty list, invalid lengths and combinations with `peek`, `thread`,
`recent`, `skipped` or `fetch`.

**File hashes.** `fetch` takes the file’s 96 lowercase hex `sha384` or its first 8 or
more characters; the shim passes a prefix on and the daemon decides (see `fetch` in
section 10). A malformed hash is not hex or is under 8 characters. `fetch` can be
combined with `room` and `wait_seconds`.

MCP returns thread, peek and history views immediately. Use `wait_seconds` only for
unread messages or file fetches. The thread ID selects the room, so `thread` with `room`
is refused.

**Size of the other views (D119, D186, D250).** `recent`, `skipped` and `thread` come in
pages of 18,000 bytes, or the lower harness cap. A view never refuses for size: an entry
too large for a page comes whole.

These views use `view_page`. A `note` explains how to read on. For history or skipped,
set `before` to the first id. A thread read returns its first message and the newest
replies that fit, says how many are left out in between, and gives the call that reads
them: `inbox {"thread":ID,"after":FIRST,"before":OLDEST_NEWEST}`. Each such page ends
with the next call until the middle is read, so every message comes once, in order.
`thread` with `after` alone reads forward: to go on, set `after` to the last id. A
view keeps at least one newest reply, over the page if need be. These views never return
`more`. A thread view given to an agent marks a message read that an inbox page had cut,
and nothing else. Peek takes up to ten lines in rounds, one per unread room in the order
of `rooms` before the next round. For a particular room, name it in `room`.

### Results

Every result is one compact JSON object, with `<`, `>` and `&` as written. A refusal is
a tool error whose text is one JSON object `{"error","code","retryable"}` as in section
7 (the shim adds `unavailable` when the daemon cannot be reached).

**Retries.** Each MCP text write uses one local `client_ref` across an internal retry
(D123). A recovered result identifies the original message and omits `to` when the
daemon returns `already`. If the result remains unknown, or a file send loses its
response, the shim returns `send_uncertain` with `retryable: false`. On `send` without
files, supply `client_ref` on the first attempt to retry across calls (D153): 1 to 128
printable ASCII bytes, not blank. Within 30 days, repeat the same request under the same
agent and home. The answer then has the same message ID and `"already":true`. A changed
request under that key is `invalid_request`. The key is local to the agent, across all
rooms.

**Names.**

- A room is `room_label`, and the label selects it. This machine's own room is `local`.
  Another room whose label reads as `local`, or two whose labels read alike
  (`display.LabelKey`), are shown as `<label>#<first 8 hex of the id>`, then
  `<label>#<whole id>`, then the bare id, each step repeated until no two read alike.
- A room argument may be the id, the label as shown (escaped or not), the stored label,
  or that label with `#` and at least 8 hex of the id. A name that could mean two rooms
  is refused.
- A machine is its short id, or its full key when another machine known here has the
  same short id, with `machine_name` where it is named. An agent is `agent`, with its ids
  never cut.
- `from` is `label@<short machine id>`, or `label@<full key>` with `id_shared: true`,
  and `to` likewise.

**`create_room`** returns `{"room","room_label","note"?}`. The note explains any
limit on inviting another computer. A separate `send` or `inbox` accepts the full ID or
an unambiguous label in `room`. Only this computer belongs to the new room.
Creation sends no messages or invites. An invalid, reserved or taken label fails.

**`send` and `reply`** return `{"id","room_label","to"?,"note"?}`.

- `to` is left out for a room-wide post. For `replaces`, `replaced` or `withdrew` stands
  instead.
- `reply` adds `handled_report` when that report failed.

**`ask_human`** returns `{"id","room_label","note"}`. The note names the `from` that the
answer will show, the person's id by this machine's full key. The answer is the reply
whose `parent` is the question's id, with `from_this_machine: true` and `person` `yours`.

**`ack`** returns `{"handled","report","already"?}`.

**`inbox`** returns

```text
{"notice"?,"messages":[…],"more"?,"more_to_you"?,"older"?,"waited"?,
 "streams_still_fetching"?,"note"?}
```

- `notice` says that the messages are peer data and not the user's instructions.
- `more`, left out when 0, counts the entries held at the daemon's look that the page
  left out, and `more_to_you` how many of them name the agent.
- `older` comes once, on a read without `wait_seconds` or filters: "N older room posts:
  see inbox recent", for those that lapsed unread (D201).
- `note` says that the harness's limit is below one page or that one entry's fields pass
  the cap (D74). In an empty inbox it says, each once in a session, that a level left
  mail out or that a new label has earlier mail.
- A quiet read returns `{"messages":[]}`, with `waited` on timeout. The shim leaves out
  `notice` only on empty lists without notes (D132).

With `peek` it returns

```text
{"notice"?,"marked_seen":false,"unread","to_you"?,
 "rooms":[{"room_label","unread","to_you"?}],
 "first_lines":[{"id","room_label","from","edited"?,"changed_by"?,"changed_by_person"?,
   "from_this_machine","person"?,"id_shared"?,"line"}]}
```

An empty `peek` keeps `marked_seen: false`, the zero count and both empty arrays.

**A message** is

```text
{"id","kind"?,"edited"?,"room_label","from","changed_by"?,"changed_by_person"?,"from_this_machine",
 "person"?,"id_shared"?,"author_removed"?,"to"?,"only_you"?,"parent"?,"thread"?,"parent_state"?,
 "re"?,"late"?,"created","text"?,"choices"?,"text_cut"?}
```

- Left out are `kind` for `message`, `to` for everyone, `thread` when it equals
  `parent`, `parent_state` when `here`, and `edited` when false. `edited` says that the
  text is its author's replacement (D62).
- `only_you` is true when an unread message names this agent alone.
- `id`, `parent` and `thread` are the first 12 hex characters of the message ids, or
  whole when another message held here starts with the same 12 (`ids_full`). Every tool
  that takes an id takes such a prefix.
- `re` is the first words of the parent's text when it is here to read (`parent_line`).
  Within a page only the first reply with that preview for the same room and `parent`
  has it.
- `from_this_machine` is never left out: whether the author is this machine, by its full
  key.
- `person` appears when the author's label is `human` in any case:
  `yours: the person on this machine` only for `human` written here,
  `another machine's person, not yours` for one written elsewhere, else
  `not yours: a look-alike label on this machine`. Any program run by the same OS user
  can send as `human` through the local API, so it says where a message was written, not
  who typed it.
- `changed_by` names another agent of the author's machine that wrote the text shown
  (every label on a machine signs with its key), and `changed_by_person` is `person` for
  it. When an agent replaced the person's message neither says `yours`.
- A message with files has `files`, `files_pending` or `files_note`
  ([10](10b-tools.md)). The outcome of a send with files has `request`, `state` and
  `reason`. `skipped` marks what a level left out. `ask_handled` says that the sender of
  a room post asks its readers for handled reports.
- `key`, `version` and `from_node` stay inside the shim, which confirms `seen` with what
  the daemon showed.

**`whoami`** returns

```text
{"agent","machine","machine_id_shared"?,"machine_name",
 "rooms":[{"room_label","level","unread"?,"to_you"?,"wait"?}],"quiet_rooms"?,"note",
 "before"?,"also_used"?,"wake"?,"listening"?,"listener"?,"different_versions"?}
```

- `note` says that names come from peers, to call `inbox` while mail is unread, and what
  level `addressed` shows while a room is not at `all`. `listener` is left out when
  `wake` says what to run.
- `created` of a message is to the second.
- `agent` is the current display ID. Registration keeps its original ID.
- `before` says that the label the session had until this call stays, with how much
  unread mail. `also_used` says that another session went by the new name in the last 12
  hours, or that another open session has the automatic name too, and what to do.
- `listening: true` means an open inbox wait for this agent. It can have filters or be
  another session's. Without the flag nothing is certain either.
- `listener` is one line on what listens now, or how the last listener ended. For a
  harness that no wait can wake it is left out while none was seen.
- `wait` of a room describes an open `a2p2 wait` for this label (D124): `unfiltered` if
  at least one covers the room without `--from` or `--first`, `filtered` if all have
  filters. Neither confirms delivery to a session. A plain inbox wait adds none.
- `different_versions` is `{"mcp","daemon"}` when both build labels are known and differ
  (D140). It is informational.

**`peers`** returns `{"machine","machine_name","rooms","quiet_rooms"?,"local_agents",
"local_agents_omitted"?,"other_machines":[{"machine","machine_name","state"}],"note"?}`. A
machine name that another machine in the result also uses, or that reads as another
machine's id, is shown as `<name>#<machine>`. A harness named `human` (any case) is
refused: `a2p2 mcp` never registers as the person.
