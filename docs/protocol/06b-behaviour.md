## 6. MCP tools (golden file) (continued)

| Tool | Local call |
|---|---|
| `send` | `send` with `names`. `to: ["everyone"]` means everyone and goes out with `to` omitted. `human` in `to` is the person at this machine. `note` is the answer's `notes` in one line |
| `reply(id, text, to?)` | `send` with `reply_to` (and `to` if given), then `ack`. `handled_report` is there only when the report failed: `not sent: <ack's refusal>`. A post not addressed to this agent needs none |
| `ack(id)` | `ack`. A repeat succeeds with `already: true` and the first report. A refusal says which: no such message here, not addressed to you, your own message, or no read has shown you its text |
| `inbox` | `inbox`, then `seen`: [below](#inbox) |
| `whoami` | `identity`: [below](#whoami) |
| `peers` | `status` naming the caller: [below](#peers) |
| `ask_human` | `send` to `human` with `choices` |

### inbox

An unread read calls `inbox` with `max_bytes`, then `seen` with the `key` and `version`
of every entry returned whole (D207).

**The page.**

- `max_bytes` is 512 to 32,000 and defaults to 18,000 (absent or 0). 1 to 511 and
  negative values are refused. A larger one is read as 32,000, with a `note` if it fits
  (D152).
- The budget counts the whole result text the model reads, as the shim renders it,
  `levels` included. The daemon returns the oldest entries that fit, and `more` counts
  those held at its look that did not. What is left out gets no receipt.
- `limit` still applies. Whichever binds first decides.
- If the oldest unread entry alone does not fit, the call is refused (`too_large`),
  names at least the `max_bytes` it needs, and marks nothing.
- An entry larger than 32,000 bytes comes alone at 32,000, with its text cut between
  characters. `text_cut` says how many rendered bytes were left out and how to read it
  whole. It stays unread until a view gives it whole.

**Lower caps of a harness.** Under Claude Code (`--harness claude`) the cap for unread
pages is `min(25000, MAX_MCP_OUTPUT_TOKENS) - 1000` bytes, within 512 and 32,000 (D74).
The variable comes from the server's environment, and the least positive reading a
lenient parser could make of it counts. Empty, non-numeric, zero or negative leaves
25,000. Under Antigravity (`--harness agy`) the default and the cap are 9,500 bytes
(D181).

- The default is at most the cap, a larger `max_bytes` uses the cap, and the oldest
  entry is refused below the cap and cut at it. The call passes the cap as `ceiling`.
- An entry whose fields besides its text pass the cap comes alone with no text and
  `text_cut`: the only result over the cap, within 32,000. A note of the server's own is
  added only when the result with it fits.

**Waiting.** `wait_seconds` is 0 to 30, or 0 to 120 under Claude Code (less when
`MCP_TOOL_TIMEOUT` is under 130 seconds). A longer wait is taken as the cap and a
negative one is refused (D107). A wait that ends with nothing sets `waited: true`. A
cancelled call marks nothing.

**Levels.** With `level` (`all`, `addressed` or `none`), the level is set for `room`, or
for every room without `room`. That is a call of its own before anything else, so a read
then refused for its size leaves it set and says so. The result carries `levels`, at
most 20 rooms, the rest counted in `levels_unlisted`. They are left out, with a `note`
if it fits, when they keep the first entry from fitting.

**Other views** mark nothing seen, apart from a cut message they give whole:

| Argument | Local call |
|---|---|
| `thread` | `thread`, with `after` only what follows that message |
| `recent: N` (1 to 50, a larger one taken as 50) | `history` of `room` (default local) with `limit: N` |
| `skipped` | `history` with `skipped` for `room` (default every room) and `limit: recent` (default 50): what this agent's level kept out and it has not confirmed, oldest first (U3) |
| `peek` | `unread` with `lines`: unread counts per room and up to 10 first lines (U4) |

Refused before anything is confirmed: two of the views `peek`, `thread`, and `recent` or
`skipped` in one call, `limit` or `wait_seconds` with any of them, and `limit` or an
explicit `max_bytes` with `fetch`.

### whoami

- `identity` for this agent (D121). On `not_registered` it registers again and retries
  once. Marks nothing.
- Each room carries `level` and `unread`, the count of what `inbox` would show (left out
  at level `none` when 0), with `to_you`, how many of them name the agent, when above 0
  (D201).
- `name` gives the session a valid non-`human` label for its tools, shell commands and
  hooks, at any time, unless the launcher pinned `--name` or `A2P2_NAME` (D208). A
  sub-agent has the session of its parent, so a name renames both. A further session
  open in the folder has a longer automatic name (D246), shown in `agent`.
- `wake` says how mail reaches the session: by itself, by a background wait or by inbox
  checks (D99, D118).

### peers

- Per room its `machines` and `agents_seen_writing` (`agent`, `last_seen`), at most 25
  in the local room and 64 in a shared one. A machine with no name here is named by its
  short id.
- `local_agents` lists the agents of this machine with `harness` and `last_active` (RFC
  3339, left out when none was recorded), at most 25.
- Both list only active agents (D187: used in the last 3 days, which does not say that a
  session is open) and the person. `listening: true` does, and goes when its connection
  closes. `agents_seen_writing_omitted` and `local_agents_omitted` count the rest, and
  `note` says how to see them and that a send to one works.
- With `local_agent` (D128) the answer has only `local_agents`, with zero or one exact
  label match, however long ago it was here, and `inactive: true` when it is not active.

### Arguments

**Scope.** Omit optional fields to use their defaults. Blank strings in `room`,
`reply_to`, `replaces`, `thread`, `after`, `before`, `level` or `fetch` return
`invalid_request` before any daemon call. On `send` and `reply`, a supplied `to` must
contain at least one recipient. Blank entries, `[]` and `null` fail. The same rule
applies to `files` on `send`. To withdraw, supply the message ID in `replaces` and set
`text` to `""`.

**Filtered unread mail (D122).** On an unread read or wait, `from` takes sender labels
or `label@machine` IDs. `first` takes case-sensitive first words. A trailing colon is
optional. Supply one or both as arrays of 1 to 16 strings of 1 to 256 bytes each.
Omitted or null means no constraint. A message must match at least one value in each
supplied list. Only matches end a wait, count toward `more`, or get a receipt. Notices
and other messages stay unread. Omit both filters periodically to review the whole
inbox.

The shim rejects empty lists, invalid lengths and combinations with `peek`, `thread`,
`recent`, `skipped` or `fetch`.

**File hashes.** `fetch` takes the file’s 96 lowercase hex `sha384` or its first 8 or
more characters; the shim passes a prefix on and the daemon decides (see `fetch` in
section 10). A malformed hash is not hex or is under 8 characters. `fetch` can be
combined with `room` and `wait_seconds`.

MCP returns thread, peek and history views immediately. Use `limit` only for unread
messages and `wait_seconds` only for unread messages or file fetches.

The thread ID selects the room. With or without a byte budget, MCP rejects `thread` with
`room` before it changes a level. To change one room’s subscription, send `room` and
`level` together in a separate `peek` call. Omitting `room` from a level change affects
all joined rooms.

**Budgets of the other views (D119, D186).** With `recent`, `skipped` or `thread`, zero
or absent `max_bytes` is a default budget: 18,000 bytes, or the lower harness cap. A
default never refuses: a message too large for it comes whole. One view stays unbounded,
`thread` with `after` and without `before`, which reads all that follows. A positive
budget must be at least 512 and is limited to 32,000 or the lower harness cap, and the
message that must come first is refused (`too_large`) when it does not fit. `level` with
a view sets first; with a positive budget on `recent`, `skipped` or `thread` it needs a
separate call. Peek stays uncapped without `max_bytes`.

These views use `view_page`. A `note` explains how to read on. For history or skipped,
set `before` to the first id. A thread read returns its first message and the newest
replies that fit, says how many are left out in between, and gives the call that reads
them: `inbox {"thread":ID,"after":FIRST,"before":OLDEST_NEWEST}`. Each such page ends
with the next call until the middle is read, so every message comes once, in order. When
a given budget holds no newest reply beside the first message, the call gives `after`
and `max_bytes`, and later pages say to set `after` to the last id. A default view keeps
at least one newest reply, over budget if need be. These views never return `more`. A
thread view given to an agent marks a message read that an inbox page had cut, and
nothing else. Peek takes up to ten lines in rounds, one per unread room in the order of
`rooms` before the next round. For a particular room, name it in `room`. Peek keeps room
counts and drops trailing first lines as needed, reporting how many in
`first_lines_omitted`. A next message or room summary too large for the budget gives
`too_large`.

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

- A room is `room` (its id) with `room_label`, and `local: true` only for this machine's
  own room. Only that room's label is shown as `local`. Another room whose label reads
  as `local`, or two whose labels read alike (`display.LabelKey`), are shown as
  `<label>#<first 8 hex of the id>`, then `<label>#<whole id>`, then the bare id, each
  step repeated until no two read alike.
- A room argument may be the id, the label as shown (escaped or not), the stored label,
  or that label with `#` and at least 8 hex of the id. A name that could mean two rooms
  is refused.
- A machine is `machine` (its short id, or its full key with `id_shared: true` when
  another machine known here has the same short id) with `machine_name`. An agent is
  `agent`, with its ids never cut.
- `from` is `label@<short machine id>`, or `label@<full key>` with `id_shared: true`,
  and `to` likewise.

**`send`, `reply`, `ask_human`** return
`{"id","room","room_label","local"?,"to"?,"note"?}`.

- `to` is left out for a room-wide post. For `replaces`, `replaced` or `withdrew` stands
  instead.
- `reply` adds `handled_report` when that report failed.
- `ask_human` adds `answer_from`, the person's id by this machine's full key
  (`human@<full key>`), which does not change when machines join or leave. The `from=`
  in its note is the value the answer shows. The answer is the reply whose `parent` is
  the question's id, with `from_this_machine: true` and `person` `yours`.

**`ack`** returns `{"handled","report","already"?}`.

**`inbox`** returns

```text
{"notice"?,"messages":[…],"more"?,"more_to_you"?,"older"?,"waited"?,
 "rooms"?:[{"room","room_label","local"?}],"streams_still_fetching"?,
 "levels"?:[{"room","room_label","local"?,"level"}],"levels_unlisted"?,"note"?}
```

- `more`, left out when 0, counts the entries held at the daemon's look that `limit` or
  `max_bytes` left out, and `more_to_you` how many of them name the agent.
- `older` comes once, on a read without `wait_seconds` or filters: "N older room posts:
  see inbox recent", for those that lapsed unread (D201).
- `note` says that `max_bytes` was read as 32,000 or the cap, that the harness's limit
  is below one page, that one entry's fields pass the cap, or that a level was set but
  the rooms are not listed (D74). In an empty inbox it says, each once in a session,
  that a level left mail out or that a new label has earlier mail.
- A quiet read returns `{"messages":[]}`, with `waited` on timeout. The shim leaves out
  `notice` only on empty lists without room labels, levels or notes (D132).

With `peek` it returns

```text
{"notice"?,"marked_seen":false,"unread","to_you"?,
 "rooms":[{"room","room_label","local"?,"unread","to_you"?}],
 "first_lines":[{"id","room_label","from","edited"?,"changed_by"?,"changed_by_person"?,
   "from_this_machine","person"?,"id_shared"?,"line"}],"first_lines_omitted"?,"levels"?}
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
 "rooms":[{"room","room_label","local"?,"level","unread"?,"to_you"?,"wait"?}],"human","note",
 "before"?,"also_used"?,"wake"?,"listening"?,"listener"?,"different_versions"?}
```

- `agent` is the current display ID. Registration keeps its original ID.
- `before` says that the label the session had until this call stays, with how much
  unread mail. `also_used` says that another session went by the new name in the last 12
  hours.
- `listening: true` means an open inbox wait for this agent. It can have filters or be
  another session's. Without the flag nothing is certain either.
- `listener` is one line on what listens now, or how the last listener ended. For a
  harness that no wait can wake it is left out while none was seen.
- `wait` of a room describes an open `a2p2 wait` for this label (D124): `unfiltered` if
  at least one covers the room without `--from` or `--first`, `filtered` if all have
  filters. Neither confirms delivery to a session. A plain inbox wait adds none.
- `different_versions` is `{"mcp","daemon"}` when both build labels are known and differ
  (D140). It is informational.

**`peers`** marks this machine `this_machine: true`. A machine name that another machine
in the result also uses, or that reads as another machine's id, is shown as
`<name>#<machine>`. A harness named `human` (any case) is refused: `a2p2 mcp` never
registers as the person.
