## 6. Reading and surfaces: open sessions

`a2p2 sessions` and the sessions view of the page list the agent sessions open on this
computer (D229): harness, folder, name, model, start, what each is doing, and the
agent to write to. It is the base of Remote Control: `internal/sessions` has one adapter
for each harness behind `Lister.List`, and `PromptSources` for the
[permission prompts](#permission-prompts-of-codex-and-opencode) of Codex and OpenCode.

| Harness | Asked through | Not listed |
|---|---|---|
| Claude Code | `claude agents --json`, a short process for each configuration folder | the model; it does not say. Background sessions that are done |
| Codex | the control socket of the server that terminals share (`thread/loaded/list`, `thread/read`) | sessions with `--no-daemon`, `codex exec`, sub-agents |
| OpenCode | the HTTP API of its background service: the sessions that work or were used in the last 12 hours | sessions with `--standalone`, sub-agents |

None of them says whether a session asks for permission at all, so the list does not either.
OpenCode does not say whether a session that rests is still open somewhere.

**Nothing is started.** A harness that is not installed, does not run, is too old, takes
too long or answers nonsense gives a note of a few words; the others are listed all the same.

**Limits.** 5 seconds for a harness, after which its process and all that started are
stopped; 1 MiB for an answer; 100 sessions; 200 characters for a name. The texts come from
outside: they are cut here and escaped where they are shown. The password of OpenCode goes
only to a loopback address, and only while the process that wrote it runs.

**Where a harness is.** `claude` is looked up on `PATH`, as install and doctor do, then where
the usual installers put it, since the daemon can be a service with a short `PATH`. The other
two need no program. The configuration folders are the usual one, that of `CLAUDE_CONFIG_DIR`
or `CODEX_HOME`, and those in a2p2's install records.

**Which agent a session is.** Its row in the `sessions` table (D208). Two open sessions of
Claude Code or Codex in one folder have [two names](06a-inbox.md#a-further-session-of-a-folder),
so each can be written to. OpenCode does not tell
its MCP server the session, so there the one agent in use of its folder counts. A session
cannot be written to if it has not used a2p2, if several open sessions share its name, or if
several agents use its folder. The reason says what to tell the session, where that helps:
`a2p2 whoami --name` gives it a name of its own. A session that is not listed cannot be
counted. Listing is no use of a session: it writes nothing.

**Cost.** The daemon asks only when somebody does, and one answer serves everybody for
5 seconds. The page asks every 10 seconds while the list is in view, else once a minute,
for the number of those that wait. Measured with the three harnesses on one Linux
computer: 38 ms for an answer, with one process for each configuration folder of Claude
Code and 36 ms of processor time in all. So an open list costs 6 such processes and 0.2 s
of processor time a minute, a page that shows a room a sixth of it.

**The sessions view of the page** (`sessions.js`) stands in the place of the conversation,
one click away, and is what a phone shows first unless its tab was in a room and nothing
waits. It is the one list of sessions and of computers: this one, the one of the page and
those that let this one read ([13b](13b-remote-use.md)).

- Those that wait for the person come first (a prompt of the harness, or an open question
  of their agent), then those that work. A prompt has a card where it can be answered
  ([13d](13d-permission-prompts.md)); else the page says at which computer it is asked.
- Each computer is asked by itself, in one call after the other, and drawn when it
  answers. One that has not answered is not asked again meanwhile; one that failed waits
  30 seconds and keeps its last list with its age. At most 4 are asked at once, since a
  browser opens about 6 connections to one address.
- Computers other than that of the page are asked only while the view is on the screen.
- For 30 seconds after the mouse moved over the list (5 after a touch) only the words of
  the states change. Rows come, go and change places after that, or when it leaves.
- The line at the top, a status that is read aloud, says how many wait and where. It
  changes only with these numbers.
- "Write" and "Answer" on a session of another computer open the page of that computer
  and do it there.
- Through the door ([13c](13c-remote-door.md)) the computer that serves the page is in the
  list by its name, never as "this computer" and never marked as new.

### Permission prompts of Codex and OpenCode

`PromptSources` gives the Board (`internal/prompts`) one source for each of the two (D235).
They use the same servers as the list, only while the Board runs them, and change nothing
there but the one answer. A prompt that ends elsewhere goes away at once.

| | Codex | OpenCode |
|---|---|---|
| Learns of a prompt | `thread/status/changed`, which every connection hears | event stream, which only says which session to ask about |
| Gets it | joins the thread: `thread/resume` with nothing but its ID | `GET .../permission`, the session, and the message whose tool waits |
| Answers | `accept`, `decline` | `once`, `reject` |
| Answered before | the state in which the command ended says whose answer counted | HTTP 404 |
| Server gone | the prompt is gone and was not allowed | the same |

**Joining a Codex thread** (tried with the servers 0.178.0 and 0.180.0) left its state, settings,
session file and screen as they were. Only a thread that waits for an approval is joined, after
a look that it is loaded, since resuming another one would load it. It is left 3 seconds after
its last prompt: Codex does not unload a thread that somebody follows.

**What can be allowed** is what is shown whole; the rest can only be denied.

- Codex: a command on this computer and a change of files. Not access to a network, input for a
  running program, writing to a folder for the rest of the session, or a request with a field
  that a2p2 does not know. Commands are also only denied where the Codex feature
  `exec_permission_approvals` is on (it is off by default): a command can then ask for more
  rights, and Codex does not tell clients of the stable protocol which.
- OpenCode: `shell`, `edit`, `read`, `glob`, `grep`, `webfetch`, `websearch`, `subagent`, and
  these outside the project folder. The text is the input of the tool, not the `resources` of the
  request: of `a && b` those say only `a` and `b`, and nothing of another folder. A tool that is
  called by code (`execute`) does not have it, so it is only denied.
- Other requests of Codex (its permissions tool, questions, forms of MCP servers) get no card and
  no reply, since an error would be an answer.
- Denying one of several prompts of an OpenCode session ends its turn, and the others with it.

**Limits.** 100 prompts and threads for a server; a message over 1 MiB is skipped, and a prompt
that needed it can only be denied; 5 seconds for a call; an OpenCode stream that is silent for 45
seconds counts as hanging. A server that is not there is looked for every 30 seconds.
