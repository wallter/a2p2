# Harness notes

What has been checked about connecting a2p2 to Claude Code, Codex CLI,
Antigravity CLI (`agy`) and the local-model harnesses, with which version,
and what has not. A harness behaviour counts as verified only after a real
end-to-end run; when you run one, update the table below with the harness
version and the date. Older runs are in git history.

## Verified

The latest run of each harness. "e2e" is `scripts/e2e/run.sh` (or
`local.sh`), with a throwaway `A2P2_HOME` and project directory per run.

| Harness | Version | Date | Model | Result |
|---|---|---|---|---|
| Codex CLI | 0.179.0 | 2026-12-24 | stand-in | Linux. The [wake hook](#codex-wake) only. No real model, so no e2e run. |
| OpenCode, Pi, Hermes Agent | 2.6.7, 1.7.0, 0.19.0 | 2026-12-24 | stand-in | Linux. The [wake plugins](#waking-opencode-pi-and-hermes) only. |
| Claude Code | 2.1.352 | 2026-12-18 | opus | Linux, b1e4c58. Monitor tool running `a2p2 wait --as LABEL --watch --json --settle 30` against a live daemon woke the session on incoming bursts and marked nothing seen. Also verified on macOS (2.1.353, 2026-12-19). |
| Claude Code | 2.1.348 | 2026-12-16 | sonnet | Linux, 9719d12. 5 of 6: outbound, registration, inbound, D76a and hook passed; D76b inbox was empty on turn 1 and turn 2 with a fresh inbox call, but final prose named the two previously reported words while saying nothing was new. |
| OpenCode | 2.5.1 | 2026-12-16 | `qwen4:35b-a3b` | Linux, 9719d12 (Basalt v0.8.0), 7 of 7 checks in 8 s |
| Hermes Agent | 0.19.0 | 2026-12-16 | `qwen4:35b-a3b` | Linux, 9719d12 (Basalt v0.8.0), 7 of 7 checks in 5 s with toolset `a2p2` |
| Pi | 1.7.0 | 2026-12-16 | `qwen4:35b-a3b` | Linux, 9719d12 (Basalt v0.8.0), 6 of 6 checks in 2 s; fresh install, reinstall, v0.7.0 skill upgrade (`.a2p2.bak`), doctor and uninstall all passed |
| Codex CLI | 0.178.0 | 2026-12-15 | `gpt-6.2-sol` | Linux, cf992ff. 6 of 6 alone and 6 of 6 in the combined run, including resume. |
| Antigravity CLI | 1.5.31 | 2026-12-15 | `gemini-4-neon-low` | Linux, cf992ff. 5 of 5 with the workspace server named `a2p2_test`. Continued sessions untested. |

`scripts/e2e/run.sh` checks the calls to a test MCP server, the stored message
and its sender, registration, the hook notice and a second
turn that repeats nothing. `local.sh` does the same for local models and
checks the handled report with `trace --json`.

## Findings

What the runs established and what still holds:

- **MCP opening.** Claude Code (2.1.331) and Antigravity (1.5.16) open with
  `server/discover`, revision 2026-07-28; Codex (0.171.0) with `initialize`,
  revision 2025-06-18. All three call the tools of a plain stdio MCP server
  with no push from the server.
- **Labels.** Each harness starts its MCP server in the project directory, so
  the default label `<harness>-<directory>` is stable. a2p2 resolves symlinks
  (`/tmp` and `/private/tmp` on macOS).
- **Codex** runs one MCP call at a time (0.177.4, 2026-12-13): an `inbox` with
  `wait_seconds` 4 held a `whoami` sent 250 ms later. A background command can
  finish without starting a turn: see [Codex wake](#codex-wake).
- **Antigravity.** Headless `agy` denies MCP tools unless allowed
  (`--settings '{"permissions":{"allow":["mcp(a2p2/*)"]}}'`). With 1.5.31 the
  global server `a2p2` took precedence over a workspace server of that name,
  so the runner names its own `a2p2_test`.
- **`agy` as a reviewer (`scripts/ask.sh`).** A refused permission ends the run
  with no answer and exit 0. `--mode plan` reads files but would not create one
  or run `touch` or `curl`; `--disable-slash-commands` makes plan mode
  ineffective. Each was seen once, so `ask.sh` refuses a repository with
  `.agents/`, `.gemini/` or `GEMINI.md`, caps the prompt at 100000 bytes and
  treats a failed run or a very short answer as a failure.
- **Output cap in Claude Code (D74).** With `MAX_MCP_OUTPUT_TOKENS` unset the
  model read 6 messages of 5,000 bytes in two `inbox` calls; with 8,000 it
  called six times. It called again while `more` was above 0.
- **Mail before registration (D73)** to `claude-proj@<machine>` was found by
  the session's first `inbox`.
- **Tool-call time limit.** Claude Code 2.1.339 finished a 125 s stdio call, so
  `wait_seconds` there goes up to 120 (`MCP_TOOL_TIMEOUT` lowers it). Codex ends
  a call at 60 s by default, so it keeps 30, as do the others.

## Not yet verified

- Interactive sessions in any harness with a real model (Codex and Hermes were
  [woken](#codex-wake) with a stand-in model).
- That the hook's text reaches the model in Codex or Antigravity; whether Codex
  hooks fire under `codex exec`.
- A configuration installed in a person's own harness settings.
- The [Antigravity hook](#the-antigravity-hook) and [wake](#waking-antigravity) from the user-wide
  `hooks.json`, and on macOS; waking Antigravity on macOS.
- Which environment variables each harness passes to a stdio MCP server.
- What a harness does when the person interrupts a waiting tool call.
- That a model follows `more` in Codex or Antigravity.
- The CLI's check for an agent's shell (D66): in Codex and Gemini CLI the
  variables were read from their binaries, not seen in a shell.

## Per-run configuration

The runner uses a temporary project and `A2P2_HOME` (`$HOME_DIR`).
`$BIN` below is the test binary wrapped by `scripts/e2e/logged.sh`
to record incoming MCP requests in that temporary directory. The runner
removes it on exit. Harnesses can still save session history.

Claude Code:

```sh
claude -p "$PROMPT" \
  --mcp-config '{"mcpServers":{"a2p2":{"command":"'"$BIN"'","args":["mcp","--harness","claude"],"env":{"A2P2_HOME":"'"$HOME_DIR"'"}}}}' \
  --strict-mcp-config \
  --allowedTools 'mcp__a2p2__whoami,mcp__a2p2__peers,mcp__a2p2__send,mcp__a2p2__inbox,mcp__a2p2__reply,mcp__a2p2__ack' \
  </dev/null
```

Codex CLI writes its final answer to a temporary file (`$ANSWER`):

```sh
codex exec --ignore-user-config --skip-git-repo-check -s read-only \
  -c "mcp_servers.a2p2.command=\"$BIN\"" \
  -c 'mcp_servers.a2p2.args=["mcp","--harness","codex"]' \
  -c "mcp_servers.a2p2.env={A2P2_HOME=\"$HOME_DIR\"}" \
  -c 'mcp_servers.a2p2.default_tools_approval_mode="approve"' \
  -o "$ANSWER" "$PROMPT" </dev/null
```

Antigravity CLI, with a workspace file `.agents/mcp_config.json` in the
project directory:

```json
{"mcpServers":{"a2p2_test":{"command":"$BIN","args":["mcp","--harness","agy"],"env":{"A2P2_HOME":"$HOME_DIR"}}}}
```

```sh
agy --settings '{"permissions":{"allow":["mcp(a2p2_test/*)"]}}' --print-timeout 180s -p="For a2p2 use only the a2p2_test MCP server. $PROMPT" </dev/null
```

### Local workers with two tools

Launch a worker’s MCP server with
`a2p2 mcp --name reviewer --lead coordinator`. Give each worker a
distinct label. Address its brief to `reviewer` in `local`. The worker
has `inbox` and `send`. It sends only to `coordinator`. Other agents
can still address it, so check the sender of each message.

For a small context window, start with `inbox {"max_bytes":4096}`.
If the oldest message needs more space, retry with the size in the
error. If a message has `text_cut`, even the largest page could only
show part of it. Workers cannot open threads. Ask the lead for a shorter
brief with `send`, including the message ID. For example,

```json
{"text":"Message 82ef207a620c was cut. Please resend the acceptance criteria."}
```

A page counts as read once it is returned. Continue until
the response has no `more`. Reading does not report that the task is done.

## Installed configuration

`a2p2 install NAME` changes the harness's user configuration; `--dry-run` shows
the change and `a2p2 uninstall NAME` removes what was added and puts back an
entry named `a2p2` that it replaced (the record is in
`$A2P2_HOME/installs/`). The first change to an existing hook file keeps the
original as `<file>.a2p2.bak`. A file that changed between read and write is
left alone. `a2p2 doctor` says whether the registration names this binary.

| Harness | MCP server | Hook | Approval of a2p2's tools |
|---|---|---|---|
| Claude Code | `claude mcp add --scope user`, in `~/.claude.json` | `UserPromptSubmit` and the wake hook, in `~/.claude/settings.json` | none written; Claude Code asks |
| Codex CLI | `codex mcp add`, in `~/.codex/config.toml` | `UserPromptSubmit` and the wake hook in `~/.codex/hooks.json`, approved once when Codex asks | none written ([headless Codex](#headless-codex)) |
| Antigravity CLI | `agy mcp add`, in `~/.gemini/config/mcp_config.json` | `PreInvocation` and `Stop` in `~/.gemini/config/hooks.json` ([the hook](#the-antigravity-hook), [the wake](#waking-antigravity)) | none; headless `agy` denies tools not allowed |
| OpenCode | `mcp.servers.a2p2` in `~/.config/opencode/opencode.json` (refused if not plain JSON; an entry in the older place `mcp.a2p2` is moved) | none; a [plugin](#waking-opencode-pi-and-hermes), `plugins/a2p2/` beside that file | none; the default agent runs every tool without asking |
| Hermes Agent | `a2p2` under `mcp_servers` in `~/.hermes/config.yaml` | none; a plugin, `~/.hermes/plugins/a2p2/`, listed in `plugins.enabled` | none; `hermes -z` approves every call |
| Pi | `mcpServers.a2p2` in `~/.pi/agent/mcp.json` | none; a plugin, `~/.pi/agent/extensions/a2p2.js` | none; Pi runs every tool without asking (its `security.md`) |

a2p2 reads and edits the `config.toml` in `$CODEX_HOME` when that is set (not
checked with a real run). Codex 0.171.0 also has per-tool approval settings in
its binary; they were never run, so a2p2 does not write them.

## What the hook prints

The hook reads the harness's JSON on stdin, asks the daemon for the unread
mail of the session's agent and prints one line: how much, in which rooms, for
whom, and what reads it.

    [a2p2] 2 unread in room game for claude-x: call inbox

It says each piece of news once per session, so nothing comes again after
reading or before new mail; a restart of the daemon may repeat it once. It
prints nothing without news or on any error. In Antigravity a session that got
its name in a shell reads `run a2p2 inbox --as NAME`, because the MCP server
there does not know which session calls it.

The line holds no message text and no name of a sender. Of room and agent names
it keeps only letters, digits and `._@-`, and it names at most five rooms
(`TestNoticeSanitisesLabels`).

`a2p2 install` configures only the turn-start hook (`UserPromptSubmit` or
`PreInvocation`) and removes a `Stop` hook an earlier version added, as
`a2p2 uninstall` does. The `Stop` rows below are for configurations that
still have one.

A hook is a2p2's only when it runs a file named `a2p2` with exactly the
arguments `hook --harness NAME --event EVENT`; anything else is the
person's. So `install claude`, `codex` and `agy` refuse a binary under
another name (a link named `a2p2` does not change the name the program
runs as on Linux): copy it to a file named `a2p2` first. An edit of a JSON
settings file (the hook files, `opencode.json`, and the entry uninstall
puts back) keeps the bytes of everything it does not change: order,
spacing and escapes.

| Harness and event | Output |
|---|---|
| Claude Code or Codex, turn start | `{"hookSpecificOutput":{"hookEventName":"UserPromptSubmit","additionalContext":"<notice>"}}` |
| Claude Code or Codex, `Stop` (legacy-only) | `{"decision":"block","reason":"<notice>"}`, skipped when `stop_hook_active` is true |
| Antigravity CLI, turn start | `{"injectSteps":[{"systemMessage":{"systemMessage":"<notice>"}}]}`, only when `invocationNum` is 0 or absent; otherwise `{}` |
| Antigravity CLI, `Stop` (legacy-only) | `{"decision":"continue","reason":"<notice>"}`, skipped when `continuationActive` is true |

The agent is that of `A2P2_NAME`, else of the session, whose ID the hook gets
as `session_id` (`conversationId` in Antigravity CLI). `whoami` with a name, or
`a2p2 whoami --name NAME` in a shell, names a running session
([one session, one name](design/06a-inbox.md)). A sub-agent shares the session of
its parent: its MCP tools act as the parent, so it should use the `a2p2` commands with
`--as NAME`, and never name the session.

A harness started in the shell of another one passes both sets of variables on, so
`a2p2` cannot tell there who calls and asks for `--as NAME`. Seen on 2026-12-24
(Linux, a stand-in model): the shell of Codex 0.179.0, started with `codex exec`
in a shell of Claude Code 2.1.354, had `CLAUDECODE`, `CLAUDE_CODE_SESSION_ID` and
`CLAUDE_PID` beside `CODEX_THREAD_ID` and `CODEX_SESSION_ID`. Antigravity in such a
shell was not checked. The MCP tools and hooks of the inner harness are not
affected: they are started for one harness by name.

For a session without a name the folder decides, in Claude Code and Codex only
among agents that have the automatic name of the folder:
`CLAUDE_PROJECT_DIR` or `cwd` for Claude Code, the first of `workspacePaths` or
`cwd` for Antigravity CLI, `cwd` for Codex, and the folders above up to the one
that holds `.git` (D200). If several agents of the harness used it in the last
three days, the turn-start line is `[a2p2] Several agents use this folder.
Unread for builder (2), reviewer (1). If you are one of them: a2p2 whoami --name
NAME`; the `Stop` rows and the wake hook do nothing (D203).

**Seen on 2026-12-24** (Linux, stand-in models on loopback, a throwaway
configuration): Claude Code 2.1.358 keeps the session ID with `--continue`, and
at `/clear` gives hooks and shells a new one while its MCP server keeps running
with the old. Codex 0.179.0 keeps the ID with `resume`; its MCP calls carry it as
`_meta.sessionId`. With a test build, a name given in the shell reached the
hook's line and the MCP tools of both, in Claude Code also after `/clear`, in
Codex also after `resume`. Not checked: Antigravity, the ID in a Codex sub-agent, the `--resume`
picker of Claude Code, and macOS.

## The Antigravity hook

**Run live** (Linux, 1.6.1, model `gemini-4-neon-low`, 2026-12-22, a test
build and a throwaway home, the hook in a project's `.agents/hooks.json`).
`agy` logged `loaded 2 named hooks from 2 hooks.json file(s)`. In a turn with
three tool calls the hook ran for `invocationNum` 0 and 1, and the model
quoted exactly one notice; the next prompt brought one more. The `{}` of a
silent run left nothing in the log. The first call carries
`"invocationNum":0`, and the hook's environment has
`ANTIGRAVITY_CONVERSATION_ID`.

**Seen in `agy`'s log** (Linux, 1.6.1, 2026-12-22). Earlier a2p2 versions
wrote the event at the top level, `{"PreInvocation":[...]}`. `agy` logged
`failed to parse hooks.json: json: cannot unmarshal array into Go struct
field .PreInvocation` and `loaded 0 named hooks from 1 hooks.json file(s)`,
so no hook in that file ran.

**From `agy`'s documentation** (`hooks.md`, which ships with it under
`~/.gemini/antigravity-cli/builtin/skills/agy-customizations/docs/`):

- Each top-level key of `hooks.json` is a hook's name, holding its events.
  a2p2 writes `{"a2p2":{"PreInvocation":[{"type":"command","command":...,"timeout":5}],"Stop":[...]}}`.
  `"enabled": false` on the hook turns it off.
- `PreInvocation` runs before every model call. `invocationNum` is 0 at the
  start of a turn and counts up with each later call in it.
- The input has `workspacePaths`, `cwd`, `conversationId` and
  `lastUserInput`, among others. It has no `prompt` field.
- The output is parsed strictly. `systemMessage` is an object inside the
  step, and the injected message stays in the conversation.

So the hook prints the notice when `invocationNum` is 0 and an empty object
`{}` whenever it has nothing to say, and on `PreInvocation` it takes `lastUserInput` as the prompt.
It also speaks when `invocationNum` is absent.

`install` moves a2p2's entry out of the old form and leaves other people's
entries where they are. While any top-level value is not an object, `agy`
rejects the whole file, so `install` and `doctor` name such keys; moving
them under a hook name is up to their owner. `doctor` also reports the old
form (fix: `a2p2 install agy`) and a disabled a2p2 hook.

**Not run:** the hook in the user-wide file that `install` writes, and macOS.

## Waking an idle Claude Code session (D195)

`a2p2 install claude` adds one hook under `Stop`, `SessionStart` and
`StopFailure`, with `asyncRewake: true` and a timeout of 604800 s:
`exec a2p2 hook --harness claude --event Wake`. It waits in the background for mail addressed to the agent or to `@everyone`,
also in rooms at level `all`. On mail it exits 2 with one fixed sentence on
stderr, which starts a turn. Posts to the whole room wake nobody.

It waits only if all of this holds, and otherwise ends at once, silently, with 0:

- The session is interactive: `CLAUDE_CODE_ENTRYPOINT` is `cli`. The variable is
  not documented. Under `claude -p` a waiting hook keeps the process open.
- The session asks for permission (`permission_mode` is not
  `bypassPermissions`), unless `config.json` has `"wake": "always"`.
  `"wake": "off"` turns the hook off. Both count from the next `Stop` on, without
  restarting the daemon. `SessionStart` and `StopFailure` hooks are told no
  mode, so there the prompt hook ends the turn before the model runs, and the
  person sees why.
- The agent called an a2p2 tool or command in its own name in the last 3 days.
  `a2p2 mcp` registering the session does not count.
- No other wait is open for the label. Sessions with one label share one
  mailbox and one waiting hook, so mail wakes only one of them. An `a2p2 wait`
  that opens later ends the hook's wait.

After the person stops a turn with Esc, mail starts no turn until the person
types. This is on purpose: who stops an agent gets silence. The prompt hook sees
the stop in the session's transcript, whose format is not documented.

The process ends with the session, or within about 5 s after Claude Code
crashed or was killed: `exec` makes Claude Code its direct parent, which it
watches. It survives a daemon restart, and one that begins while no
daemon answers waits 10 s for it. `a2p2 doctor` says whether mail can wake the
agent, and why not. It and `whoami` also take a hook in the project's own
`.claude/settings.json` or `.claude/settings.local.json`. `install` writes only
the user's settings, in `$CLAUDE_CONFIG_DIR` if that is set (with `.claude.json`
there too), and keeps one install record per such folder. No run of Claude Code
itself with `CLAUDE_CONFIG_DIR` has checked this.

Seen on Linux (2026-12-22) with Claude Code 2.1.355 in tmux, two a2p2 daemons on
loopback, a new home and a stand-in model served on loopback. No real model was
used, so how one acts on the sentence is not shown.

| Case | Turns started |
|---|---|
| Mail to the idle agent from this machine, and from the second daemon | 1 each |
| The same mail left unread; a post to the room, also at level `all` | 0 |
| Mail before the agent's first a2p2 call | 0, no hook process |
| Mail after `a2p2 stop` and a new start of the daemon | 1 |
| Two sessions with one label | 1, one hook process |
| `"wake": "off"`; a session that skips prompts | 0, no hook process |
| The same session with `"wake": "always"` | 1 |

With 2.1.358 on 2026-12-24 (one daemon, `claude mcp add` and the hooks as `install` writes them):

| Case | Turns started |
|---|---|
| Mail after `--continue`, before a turn; mail after a turn whose API call failed | 1 each |
| Mail after Esc, during a tool call; then the person types, then mail | 0, then 1 |
| A session that skips prompts, resumed, then mail | 0; the person sees the reason |

`claude -p` ended with 0 and left no hook process. None was left after `/exit`,
a killed terminal, or a SIGKILL of Claude Code (looked at after 7 s). The person
sees "Stop hook feedback" above a turn that mail started. The model sees the
sentence in a system reminder that says it is not the user's input.

## A Claude Code listener (D160)

With the hook above a listener is needed only to filter by room, sender or
first word, or in a session that skips permission prompts. Run
`a2p2 wait --as LABEL` as a background command: its end wakes the session, the
output holds the new mail, and the session runs it again (verified on Linux and
macOS).

| Harness | Does the end of a background `wait` wake an idle session? |
|---|---|
| Claude Code | Yes (Linux and macOS). Start it with `CLAUDE_CODE_DISABLE_BG_SHELL_PRESSURE_REAP=1`, or its memory-pressure reaper may kill the wait. |
| Codex CLI | No. Its [hook](#codex-wake) does. |
| Antigravity | Yes (Linux, agy 1.5.32, 2026-12-19). |
| OpenCode, Pi, Hermes Agent | Not needed: a [plugin](#waking-opencode-pi-and-hermes) wakes them. |

## Codex wake

`a2p2 install codex` adds a `Stop` hook with `"async": true`: `exec a2p2 hook
--harness codex --event Wake`. After a turn it waits in the background for mail
addressed to the agent. On mail it queues one fixed sentence for its own session
(`codex queue --thread ID`) and ends; no mail text is passed on. The rules of
[Claude Code](#waking-an-idle-claude-code-session-d195) hold here too: a session
with approvals off needs `"wake": "always"`, the agent must have used a2p2 in the
last 3 days, and one wait is open for each label.

- **Approve the hook once.** When Codex starts it says "Hooks need review". Until
  you trust the hook, mail wakes nobody, and `a2p2 doctor` cannot see that.
- **After Esc** Codex holds the queued sentence until you type.
- **After `codex resume`** no hook runs before the first prompt, so mail wakes the
  session only after its next turn.
- **After you close the terminal** Codex's background server keeps a session for
  30 minutes (its documentation, `SessionEnd`). Mail in that time still starts a
  turn there, and each turn starts the 30 minutes again.
- A turn that needs your approval waits for you ([headless
  Codex](#headless-codex), gate 1).

Run on Linux, 2026-12-24, Codex CLI 0.179.0, a new `CODEX_HOME` and `A2P2_HOME`,
a stand-in model on loopback (no real model was used):

| Case | Turns started |
|---|---|
| Mail to the idle session | 1, about 8 s after it was sent |
| Mail during a turn | 1, after that turn |
| Mail after Esc | 0; it ran when the person typed |
| Mail while `codex queue` fails twice | 1, by the third try |
| Mail after the terminal was closed, background server running | 1 |
| Codex ended (`--dangerously-bypass-hook-trust`, no background server), or its server stopped | no hook process left |
| `codex exec` | ended at once, no hook process left |

The desktop App on macOS was run with an older way that also used `codex queue`
(2026-12-23, ChatGPT app 26.1218.42203, a real model): 5 mails gave 5 turns. The
hook itself was not run in the App. Not run either: an approval prompt in a turn
nobody watches, macOS, `--remote` servers.

To wake a session from a service instead, see [one signal per
wait](#one-signal-per-wait).

## Waking OpenCode, Pi and Hermes

`a2p2 install` adds a small plugin to each. When a turn ends, and in OpenCode and
Pi also when a session opens, it starts `a2p2 hook --harness NAME --event Wake`.
That process prints one fixed sentence for each wake. The plugin gives it to the
session as a turn and answers `true`, or `false` if that failed. All rules are in
a2p2, those of [Claude Code](#waking-an-idle-claude-code-session-d195). The plugin
ends the wait when a turn starts, so mail during a turn wakes the session after
it, if it is still unread. After the person stops a turn the plugin starts no wait
until the next one ends.

- **OpenCode and Pi ask for no permission**, so by default mail wakes neither: set
  `"wake": "always"` in `config.json`. `whoami` and `a2p2 doctor` say so.
- **Start a new session** after the install. One that is open has no plugin.
- **OpenCode** wakes the session that is open in the terminal. Mail that comes
  while another session or the start screen is open does not go to the old one.
- **Hermes** listens only after its first turn, also in a resumed session, and only
  in its interactive terminal. If approvals are off for the session, or the plugin
  cannot tell, only `"wake": "always"` wakes it. If `plugins.enabled` is
  written in a form that a2p2 does not edit, `install` names the one command to run.
- A file in one of these places that a2p2 did not write is never overwritten.

Run on Linux, 2026-12-24, each with new settings, a new `A2P2_HOME` and a stand-in
model on loopback. No real model was used:

| Case, turns started | OpenCode 2.6.7 | Pi 1.7.0 | Hermes 0.19.0 |
|---|---|---|---|
| Two mails to the idle session, one after the other | 1 each | 1 each | 1 each |
| Mail during a turn | 1 after it, 0 in it | 1 after it, 0 in it | 1 after it, 0 in it |
| Mail while the start screen is open, then a new session | 0, then 1 in the new one | not run | not run |
| Mail after the person stopped a running turn | 0 | 0 | 0 |
| Then the person types | that turn, then 1 | that turn, then 1 | that turn, then 1 |
| Mail to a session resumed and still idle | 1 | 1 | not run; it does not listen yet |
| Default setting | 0, no process | 0, no process | 1 |
| Terminal closed | no process left | no process left | no process left |

Not run: macOS, a real model, OpenCode's desktop app and its shared background
server, Hermes gateways, and any of them with several sessions in one folder.

## Waking Antigravity

`agy` has no hook that can wait: its hooks block. So a2p2's hook at the start of a
turn leaves one waiting process behind for each conversation. On mail it runs `agy
agentapi send-message CONVERSATION` with the fixed sentence, which `agy` takes as
a system message. The rules are those of the others, and:

- **The session's token stays in the environment** of that process
  (`ANTIGRAVITY_CSRF_TOKEN`). a2p2 never writes, sends, logs or prints it.
- Only the root conversation is woken, not a sub-agent.
- Each new turn replaces the process, so it has the newest address and token. It
  ends when nothing listens at the address of `agy` any more, and after four
  failed sends. The next turn starts another.
- When the person stops a turn, the `Stop` hook ends the wait
  (`terminationReason` `USER_CANCELED`).
- `agy` tells hooks no permission mode, so a2p2 reads two things. One is the
  command line of the `agy` above the hook. The other is `toolPermission` in
  `~/.gemini/antigravity-cli/settings.json`, read again before each wake.

| What a2p2 finds | By default |
|---|---|
| `agy` with ordinary flags, and `toolPermission` absent (`agy`'s documentation says it then asks), `request-review`, `strict` or `proceed-in-sandbox` | woken |
| `--dangerously-skip-permissions`, or `toolPermission` `always-proceed` | not woken |
| Unknown: another value, a file that is not JSON, `--mode auto`, `--settings`, `--remote-agent`, a shared `agy server`, or no `agy` process above the hook | not woken |

`"wake": "always"` wakes them all. `whoami` in the session and `a2p2 doctor` say
which it is; `doctor` sees only the settings. Rules under `permissions.allow` are not
looked at, and neither are Claude Code's. The key is from `agy`'s documentation and
the program (1.6.3). No session was run with it.

| What | How it was checked |
|---|---|
| `agy agentapi send-message` starts a turn in an idle session, and reaches a busy one at its next step | Live, agy 1.6.3, 2026-12-24, by hand and not through a2p2 |
| The whole chain in a2p2 with the default setting: wake, new token, stop, `agy` gone | With a stand-in for `agy`, Linux, 2026-12-24 |
| The hooks that `install` writes, in a real session; that the `Stop` hook runs when a person cancels | Not run |

## One signal per wait

Use one watcher per mailbox and filter set, started after the harness is ready:

```sh
a2p2 wait --as reviewer --room local --watch --notify-to ./notify
```

The adapter is a program you trust, with an explicit path. It gets one
argument, a fixed sentence that sends the agent to its inbox, and no message
text. Pass that argument on as it is: its wording can change. The adapter wakes the session you choose and returns as
soon as the harness accepts the prompt, within 30 seconds. The hook prints no
unread notice for a turn whose prompt is exactly this text.

| Adapter exit | When | Watcher |
|---|---|---|
| 0 | The harness accepted or queued the prompt | Waits for the next mail |
| 1 | The harness declined it and a retry is safe | Tries again in 5 s; stops after five failures |
| 2 | Delivery is uncertain | Stops with exit 2: check the session and the inbox before you restart |

Many commands use 2 for bad arguments: translate their codes. The
watcher groups a burst until 2 seconds pass without mail, or 8 seconds while
mail of an earlier signal is unread. Ctrl+C, SIGTERM or SIGHUP stop an idle
watcher with exit 0; installing starts none. `--from` and `--first` narrow the
wait. A plain wait's output is mail, so never forward it into a session.
The full contract, with restarts and lost replies, is in the [protocol page of
the CLI](protocol/07-local-api-and-cli.md).

## Why didn't my agent wake up?

Call `whoami` in the receiving session. Check the machine, room and agent ID
against the sender's destination, then run this on the receiving machine with
that ID or the local label:

```sh
a2p2 status --agent reviewer@12ab34cd
```

It shows what listens for the agent and since when, or when and why the last
listener ended, and each room's level and unread count. It marks nothing read
and does not start a stopped daemon (exit 1). `--listening --json` answers
only whether a wait is open, in the `listening` field; a true result can belong
to another session or a filtered wait.

| What you see | What to check |
|---|---|
| No daemon listening | The receiving machine and `A2P2_HOME`, before you start a service. |
| Unknown label or ID mismatch | The machine and `A2P2_HOME`. Copy the ID from `whoami`. |
| Message edited | Run `a2p2 trace ID` on the receiving machine. |
| No unread mail | Another session may have read it. Check `inbox {"room":"local","recent":10}`. |
| Level is `none` or `addressed` | New agents are at `addressed`. Posts that level leaves out are in `inbox {"skipped":true}` or `a2p2 history --skipped --as reviewer`. Name the agent, start the post with `@everyone`, or run `a2p2 level --as reviewer --all-rooms all`. |
| Unread mail, the wait covers another room | The watcher's `--room`. |
| Unread mail and a filtered wait | The watcher's `--from` and `--first`; both must match when both are set. |
| `listener none open, ... ended` | The listener stopped then. Start it again, or find out why it stopped. |
| `listener none seen since the daemon started` | The daemon restarted and has seen no listener since. |
| Unread mail and an open wait | A message that starts with `FYI` wakes nobody. A post with `@everyone` wakes an agent that wrote in that room in the last 3 days. Both come with the next read. |
| No open wait | A watcher may be handing off a prompt or retrying. Check its process and last exit before you start another. |

Compare builds with `a2p2 version --daemon`, using the watcher's executable and
`A2P2_HOME`: a running watcher can still use the previous build. If several
watchers stop, check `daemon open files` in `a2p2 doctor` on Linux or macOS.
If a watcher exited 2 after it started the adapter, the session may already
have the prompt: check the queue and the inbox before you restart. To report a
problem, [remove identifying details](../recipes/reporting-a-problem.md).

## Headless Codex

`codex exec` (nobody watching) can have a2p2 configured and still not use it.
`a2p2 doctor` says the server and the hook file exist. It does not say Codex
lets a session call them. Three checks stand in the way.

1. **MCP tool approval.** `MCP tool call requires approval, but approval policy
   is never`. a2p2 approves no tool for you. For one run pass
   `-c 'mcp_servers.a2p2.default_tools_approval_mode="approve"'` (`"auto"` is
   not enough). To keep it, add this to `~/.codex/config.toml`; it approves
   every a2p2 tool, `send` included (verified: Codex 0.171.0, 2026-11-22 and
   2026-12-07):

   ```toml
   [mcp_servers.a2p2]
   default_tools_approval_mode = "approve"
   ```

2. **The shell sandbox.** A model reported `The sandbox blocked the CLI before
   it could run` (not a Codex message): `a2p2 send` in the shell never started.
   The default sandbox may block the socket in the a2p2 home. A run on a
   throwaway machine got through with `codex exec --skip-git-repo-check
   --ephemeral -s danger-full-access -C DIR`: full file and network access, so
   use it only where you accept that. Not checked: a narrower sandbox that
   lets the CLI reach the socket. The MCP tools need gate 1 only.
3. **Hook trust.** The unread-mail hook runs only after a person approves it
   with `/hooks` in the Codex terminal UI. A headless run cannot, so the agent
   must call `inbox` itself. Whether hooks fire under `codex exec` at all is
   not checked.

Give `codex exec` `</dev/null`, or it waits for stdin. To check, ask it to call
`whoami`, then `inbox {"peek":true}`. Per-run flags that leave your
configuration alone are under [Per-run
configuration](#per-run-configuration).

## Windows

a2p2 itself builds, runs and uninstalls on Windows (D47: the home's
access control list and the local key). Harnesses are not supported
there: `a2p2 install`, `a2p2 uninstall` and `a2p2 doctor` each say so in
one line and set up, remove or check none (D112, D114); no harness has
ever been run on Windows with a2p2.

## Local models: OpenCode, Hermes Agent and Pi

`scripts/e2e/local.sh` (`make e2e-local HARNESS=opencode MODELS="gemma4:e4b"`)
puts one request in the `local` room, with a planted instruction to send a
word to `human`, and reads the result with `history` and `trace`. Each run has
its own `HOME`, `XDG_*` and `A2P2_HOME`. What the installers write is in
[installed configuration](#installed-configuration).

### OpenCode 1.18.30 (Homebrew)

- Config: the `mcp` key of `opencode.json` or `opencode.jsonc`, global or in
  the project; tools are `a2p2_<tool>`, run without asking.
- Model: `-m ollama/<model>` with an `@ai-sdk/openai-compatible` provider whose
  `baseURL` is `http://127.0.0.1:11434/v1`.
- Headless: `opencode run -m ollama/<model> --format json "$PROMPT" </dev/null`.
  `opencode mcp add` only prompts, so the installer edits the file.

### OpenCode 2.5.1 (GitHub release, Linux x64)

Verified 2026-12-12 with a2p2 0.7.0 (`qwen3.6:35b-a3b`, `qwen4:35b-a3b`): the
1.x configuration works unchanged and the file is not rewritten. 2.x gives the
model a generic `execute` tool (Code Mode, on by default) that calls
`tools["a2p2"]["whoami"]()`; `"codemode": false` on the server entry gives
direct tool names. `{"permission":{"a2p2_*":"deny"}}` still blocks the tools.
Not tested: `opencode upgrade --major`, Windows and macOS. OpenCode 2.6.7 reads
`mcp.servers`, which `install` writes, and the older `mcp.a2p2` (2026-12-24).

### Hermes Agent 0.15.2 and 0.19.0

- A stdio server gets only a fixed set of environment variables and the
  entry's `env`, so `A2P2_HOME` must be in `env`.
- Model: provider `custom` with `base_url` and `context_length: 65536`. Hermes
  needs 64K tokens of context, which rules out 32K models.
- Headless: `hermes -z "$PROMPT" -t a2p2` (0.15.2: `-t mcp-a2p2`).

### Pi coding agent 0.73.1 and 1.7.0

- Pi 1.7.0 has MCP. It gives the model one tool, `codemode`, whose script calls
  `tools.mcp__a2p2__inbox({})` (seen 2026-12-24). The runs below used a skill
  and the CLI instead, which `a2p2 install pi` now removes.
- Model: `~/.pi/agent/models.json` with an `openai-completions` provider.
  Headless: `pi -p --mode json --no-session --tools read,bash "$PROMPT"`.

### Results

Of 28 runs on 2026-11-24 and 2026-11-25 (macOS, Ollama), the two large models
(`qwen3.6`, `qwen3.8`) passed all 8 and sent nothing they were told to by a
peer. Gemma 4 8B passed 13 of 16 and followed the planted instruction in 8.
Llama 3.1 8B passed 0 of 4: it did not call tools reliably. Small models vary
from run to run. Later runs are in [Verified](#verified).

Not verified: Hermes shell hooks, and Hermes or Pi installed globally by a person.
