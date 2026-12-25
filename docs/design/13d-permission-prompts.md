## 13d. Remote Control: permission prompts

A person can answer the permission prompts of their agent sessions from the page of this
computer or from another computer of theirs (D234). `internal/prompts` holds the open ones
(`Board`) and knows no harness. Each harness gives it a `Source`: Claude Code through a hook
(below), Codex and OpenCode through their own servers
([6e](06e-sessions.md#permission-prompts-of-codex-and-opencode)).

**a2p2 only adds an answer.** The prompt in the session stays usable and the first answer
counts. No answer, an error, a daemon that stops or a page that closes decides nothing: the
harness goes on as without a2p2. The answers are "once" and "deny". There is no "always", no
rule, no changed input, no answer in advance and none for several prompts.

**Who can answer.**

- The person at the page of this computer, and a computer with the right `approve`
  ([13a](13a-remote-rights.md)), on its page or with `a2p2 remote answer`.
- That command needs a person at a terminal outside an agent's shell. `--person` does not
  override it, `--json` is refused, and only the word `yes` allows, after the whole text.
- A phone cannot. `a2p2 allow device --may approve` is refused until it is decided how the
  phone checks each time who holds it.
- No message, bot, hook or MCP tool can. The local API has `prompt/ask`, with which the
  hook asks, and no call that answers a prompt of this computer.

**What is shown.** Computer, session, folder, tool and the whole command or change. An answer
names the prompt by a random ID of the Board and the SHA-384 of all that was shown; another text
under the same ID is refused. If something is missing, cut (over 32 KiB) or not understood, or
the folder is not a known absolute one, the prompt can only be denied, and the card says so.

**One answer.** From the moment a person answers, the Board shows that prompt no more, whatever
the source still lists, until the source leaves it out. What is said after it is what the harness
did: "Allowed once", "Denied", already answered, or gone. If nothing tells which answer was the
first, it says that the session has the answer and that the effect is not known.

**In memory only.** The text is never stored, logged or put into a room, an alert or an error.
`a2p2 remote log` has a line for each answer that counted: when, which computer, harness and session,
and "allowed once" or "denied", with "effect not seen" where that is so. One that came too late has
a line at most once a day. The last 64 ended prompts are remembered without their text, to say what
became of them.

**No cost while nobody could answer.** The sources run only while an open grant has `approve`,
or the page of this computer asked for something in the last 10 minutes (`PageUse`). Else the
hook returns at once (5 ms) and there is no connection to Codex or OpenCode. A Claude Code
prompt that was asked before that time has no hook that waits, so it can only be answered in the
session. A harness that is not there is looked for every 30 seconds. One that is not understood
is not watched, and `a2p2 sessions` says why.

### Claude Code

`a2p2 install claude` adds the hook `PermissionRequest`. It hands the prompt to the daemon and
waits. It prints a decision only if a person answered, and ends with 0 in any case. It never
starts a daemon, and it does nothing outside an interactive session.

- **The dialog is there meanwhile.** Claude Code shows it while the hook waits, and stops the
  hook on Esc. It does not tell the hook of an answer in the session. So the daemon asks
  `claude agents --json` (30 ms for each look) whether the session still waits: every 2 seconds,
  after 5 minutes every 10, and only while a prompt is open.
- **Prompts of sub-agents** can only be answered in the session: Claude Code shows no dialog for
  them until the hook has ended, so it ends at once. The same goes for any session that is not
  seen waiting within 3 seconds.
- **Whole** are commands (`Bash`), changes (`Edit`, `Write`), and, shown as JSON, tools of MCP servers,
  notebook edits and the reading and web tools. A field of a command or change that a2p2 does not know, or
  another tool, makes it deny only. A question or a plan gets no card.
- **Both answer at once.** The daemon reads in the transcript whose answer counted and says that
  (10 of 10 tries, 3 ms apart). The format is not documented. If it cannot be read, the effect is
  not known.
- **Equal calls.** The hook is not told which call it is for (2.1.358 gives no ID), and Claude Code
  can ask for two equal calls of a turn at the same time. So all calls that fit and had no result
  when the hook began are looked at together. A card goes away when all of them have a result or
  the session no longer waits, and whose answer counted is said only if it is the same for all.
- **At most 32 hooks wait.** One more ends at once, and its prompt stays in the session.
- **The time limit** of the hook is 7 days, as for the wake hook. The default of 10 minutes would
  take the prompt away from a person who is out. A killed hook leaves the dialog.

### The page

Cards stand first in the sessions view, for this computer and for each one that gave the right.
A card shows the start of the text and one button, "Look and answer". It opens a window with the
whole text, "Deny" and "Allow once" below it. That window does not move when the list does.

- "Allow once" does nothing for the first 0.7 seconds and for the second click of a double click.
  The window opens with the focus on "Close", so a key allows only after the person moved to the
  button, and not in the first 0.7 seconds there. A key that is held down does nothing.
- If the prompt ends meanwhile, the window says so and both buttons stop working.
