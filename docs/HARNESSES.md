# Harness notes

How a2p2 connects to each coding agent, what was checked and with which version. A behaviour
counts as verified only after a real end-to-end run. When you run one, replace the row of that
harness below. Older runs are in git history.

- [Why didn't my agent wake up?](#why-didnt-my-agent-wake-up)
- For every harness: [what install writes](#what-install-writes), [what the hook
  prints](#what-the-hook-prints), [when mail wakes a session](#when-mail-wakes-a-session)
- [Claude Code](#claude-code), [Codex CLI](#codex-cli), [Antigravity CLI](#antigravity-cli),
  [permission prompts from outside](#permission-prompts-from-outside),
  [OpenCode, Pi and Hermes](#opencode-pi-and-hermes-agent), [Windows](#windows)
- [One signal per wait](#one-signal-per-wait), [local workers](#local-workers-with-two-tools),
  [end-to-end runs](#end-to-end-runs), [not yet verified](#not-yet-verified)

## Verified

"e2e" is `scripts/e2e/run.sh` or `local.sh`. "Stand-in" is a scripted model on loopback: it shows
that a turn starts, not how a real model acts on it. All runs on Linux unless noted.

| Harness | Version | Date | Model | Result (commit) |
|---|---|---|---|---|
| Claude Code | 2.1.358 | 2026-12-30 | sonnet | e2e 6 of 6, including resume, and a message to Codex (Round 9 working tree on b8f557e6) |
| Codex CLI | 0.179.0 | 2026-12-30 | `gpt-6.2-sol` | e2e 6 of 6, including resume, and read the message from Claude Code (same build) |
| Antigravity CLI | 1.6.6 | 2026-12-30 | `gemini-4-neon-low` | e2e 5 of 5, continued sessions untested (same build) |
| Claude Code | 2.1.358 | 2026-12-26 | sonnet | e2e 6 of 6; 18 sessions one after another kept one name, two at once got two (d0c9056f); idle session answered new mail after 4 s (d00946e4) |
| Claude Code | 2.1.358 | 2026-12-24 | stand-in | wake hook and permission prompts only (4519415e, 3d888713) |
| Codex CLI | 0.178.0 | 2026-12-26 | the configured default | e2e 6 of 6, resume included (d0c9056f) |
| Codex CLI | 0.179.0 | 2026-12-24 | stand-in | wake hook only (4519415e) |
| Antigravity CLI | 1.5.31 | 2026-12-15 | `gemini-4-neon-low` | e2e 5 of 5; continued sessions untested (cf992ff) |
| OpenCode | 2.5.1 | 2026-12-16 | `qwen4:35b-a3b` | e2e 7 of 7 (9719d12) |
| Hermes Agent | 0.19.0 | 2026-12-16 | `qwen4:35b-a3b` | e2e 7 of 7, toolset `a2p2` (9719d12) |
| Pi | 1.7.0 | 2026-12-16 | `qwen4:35b-a3b` | e2e 6 of 6 with the CLI and a skill, which the MCP server has replaced (9719d12) |
| OpenCode, Pi, Hermes | 2.6.7, 1.7.0, 0.19.0 | 2026-12-24 | stand-in | wake plugins only (4519415e) |

`a2p2 sessions` was checked with Claude Code 2.1.358, Codex 0.178.0 and 0.180.0 and OpenCode 2.6.7
(stand-in, 2026-12-24, daemon with a bare `PATH`): working, idle, waiting for a permission or an
answer, and a stopped server, which it named and did not start.

## Why didn't my agent wake up?

Call `whoami` in the receiving session. Check the machine, room and agent ID against the
sender's destination, then run this on the receiving machine with that ID or the local
label:

```sh
a2p2 status --agent reviewer@12ab34cd
```

It shows what listens for the agent and since when, or when and why the last listener ended,
and each room's level and unread count. It marks nothing read and does not start a stopped
daemon (exit 1). `--listening --json` answers only whether a wait is open. That wait can belong
to another session or have a filter. `a2p2 doctor` says whether mail can wake the harness at all,
and why not.

| What you see | What to check |
|---|---|
| No daemon listening | The receiving machine and `A2P2_HOME`, before you start a service. |
| Unknown label or ID mismatch | The machine and `A2P2_HOME`. Copy the ID from `whoami`. |
| Message edited | Run `a2p2 trace ID` on the receiving machine. |
| No unread mail | Another session may have read it. Check `inbox {"room":"local","recent":10}`. |
| Level is `none` or `addressed` | New agents are at `addressed`. What that level leaves out is in `inbox {"skipped":true}` or `a2p2 history --skipped --as reviewer`. Name the agent, start the post with `@everyone`, or run `a2p2 level --as reviewer --all-rooms all`. |
| Unread mail, the wait covers another room | The watcher's `--room`. |
| Unread mail and a filtered wait | The watcher's `--from` and `--first`. Both must match when both are set. |
| `listener none open, ... ended` | The listener stopped then. Start it again, or find out why it stopped. |
| `listener none seen since the daemon started` | The daemon restarted and has seen no listener since. |
| Unread mail and an open wait | A message that starts with `FYI` wakes nobody. A post with `@everyone` wakes an agent that wrote in that room in the last 3 days. Both come with the next read. |
| No open wait | A watcher may be handing off a prompt or retrying. Check its process and last exit before you start another. |

Compare builds with `a2p2 version --daemon`, using the watcher's executable and `A2P2_HOME`: a
running watcher can still use the previous build. If several watchers stop, check `daemon open
files` in `a2p2 doctor` on Linux or macOS. To report a problem, [remove identifying
details](../recipes/reporting-a-problem.md).

## What install writes

`a2p2 install NAME` changes the harness's user configuration; `--dry-run` shows the change.
`a2p2 uninstall NAME` removes what was added and puts back an entry named `a2p2` that it
replaced (recorded in `$A2P2_HOME/installs/`). Without that record, as after the home was
deleted, it removes what runs a2p2: its hooks, its plugin files and an entry named `a2p2` whose
program is a file named `a2p2`. `a2p2 uninstall --all` does this for every harness and then
[stops the daemon](INSTALL.md#removing-a2p2).

| Harness | MCP server | Hook or plugin | Approval of a2p2's tools |
|---|---|---|---|
| Claude Code | `claude mcp add --scope user`, in `~/.claude.json` | `UserPromptSubmit`, the wake hook and `PermissionRequest`, in `~/.claude/settings.json` | none written; Claude Code asks |
| Codex CLI | `codex mcp add`, in `~/.codex/config.toml` | `UserPromptSubmit` and the wake hook, in `~/.codex/hooks.json` | none written ([headless Codex](#headless-codex)) |
| Antigravity CLI | `agy mcp add`, in `~/.gemini/config/mcp_config.json` | `PreInvocation`, in `~/.gemini/config/hooks.json` | none; headless `agy` denies tools not allowed |
| OpenCode | `mcp.servers.a2p2` in `~/.config/opencode/opencode.json`, or in `opencode.jsonc` where only that is there (an entry in the older place `mcp.a2p2` is moved) | plugin, `plugins/a2p2/` beside that file | none; the default agent runs every tool without asking |
| Hermes Agent | `a2p2` under `mcp_servers` in `~/.hermes/config.yaml` | plugin, `~/.hermes/plugins/a2p2/`, listed in `plugins.enabled` | none; `hermes -z` approves every call |
| Pi | `mcpServers.a2p2` in `~/.pi/agent/mcp.json` | plugin, `~/.pi/agent/extensions/a2p2.js` | none; Pi runs every tool without asking (its `security.md`) |

- The first change to an existing hook file keeps the original as `<file>.a2p2.bak`. A file that
  changed between read and write is left alone, and an edit of a JSON file keeps the bytes of
  everything else.
- Settings of OpenCode and Pi with comments or trailing commas are edited in place. Where a
  comment would be lost, or the file is not a JSON object, a2p2 changes nothing, names the file
  and prints the entry to add by hand; run `a2p2 install NAME` again after that.
- Uninstall takes the entry out of both files of OpenCode, and leaves one that does not run a2p2.
- A plugin file that a2p2 did not write is never overwritten.
- `install` first checks that it can write in the folders it changes, and changes nothing if not.
  If the harness's `mcp add` fails, the entry that was there is put back.
- A hook is a2p2's only when it runs a file named `a2p2` with exactly the arguments
  `hook --harness NAME --event EVENT`. So `install claude`, `codex` and `agy` refuse a binary
  under another name; copy it to a file named `a2p2` (a link is not enough on Linux).
- `$CLAUDE_CONFIG_DIR` and `$CODEX_HOME` are used when set, one install record for each Claude
  folder. Neither was checked with a real run. When `A2P2_HOME` is set at install and is not the
  default, the entry of Codex, Hermes and OpenCode names it.
- `a2p2 doctor` says whether the registration names this binary and home. `install` also says
  when the settings keep the hooks from running (`disableAllHooks` in Claude Code, a disabled
  a2p2 hook in Antigravity).

<a id="a2p2-home-in-mcp-servers"></a>
### A2P2_HOME in MCP servers and hooks

Hooks and plugins run in the harness's own environment, so start the harness with the same
`A2P2_HOME` as you installed with. Claude Code, Antigravity and Pi pass it to the MCP server.
Codex, Hermes and OpenCode do not: their entry names it (2026-12-24, with Claude Code 2.1.358,
Codex 0.178.0 and 0.179.0, `agy` 1.6.4, OpenCode 2.6.7, Hermes 0.19.0, Pi 1.7.0; Hermes read in
its code, the others run). Hooks got it in every harness that was run except `agy`, where it was
not checked.

## What the hook prints

At the start of a turn the hook asks the daemon for the unread mail of the session's agent and
prints one line:

    [a2p2] 2 unread in room game for claude-x: call inbox

It says each piece of news once per session, holds no message text and no sender, and prints
nothing without news or on an error. Of room and agent names it keeps only letters, digits and
`._@-`, and it names at most five rooms (`TestNoticeSanitisesLabels`). In Antigravity a session
that got its name in a shell reads `run a2p2 inbox --as NAME`. Claude Code and Codex get the line
as `additionalContext` of `UserPromptSubmit`, Antigravity as a `systemMessage` of `PreInvocation`
when `invocationNum` is 0.

**Whose mail.** The agent is that of `A2P2_NAME`, else of the session, by the ID the hook gets.
`whoami` with a name, or `a2p2 whoami --name NAME` in a shell, names a running session ([one
session, one name](design/06a-inbox.md)). In Claude Code and Codex, a session that starts while
another open session of the folder has the plain name gets its own, such as `claude-app-9ab3`
([how it is chosen](design/06a-inbox.md#a-further-session-of-a-folder)). In the other harnesses
the sessions of a folder share one name. A session without a name is told by its folder; if
several agents of the harness used the folder in the last 3 days, the line says so and names
them, and the wake hook does nothing.

- A sub-agent shares its parent's session, and its MCP tools act as the parent. It should use the
  `a2p2` commands with `--as NAME` and never name the session.
- A harness started in the shell of another one inherits both sets of variables; `a2p2` there asks
  for `--as NAME` (seen with Codex 0.179.0 inside Claude Code 2.1.354).

## When mail wakes a session

`install` adds a hook or a plugin that waits in the background while the session is idle. Mail
for the agent then starts a turn with one fixed sentence and no text from a peer. These rules
hold for Claude Code, Codex, OpenCode, Pi and Hermes. Antigravity [needs a
command](#waking-antigravity).

- Mail addressed to the agent wakes it, and a post to `@everyone` if the agent wrote in that room
  in the last 3 days. A message that starts with `FYI` and other posts do not, also at level `all`.
- A session that asks for no permission is woken too (OpenCode's default agent and Pi ask for
  none). **It then acts on a message without anybody approving its steps.** The message stays data
  and not instructions, but a model can be talked into following one.
- `"wake": "off"` in `~/.a2p2/config.json` turns waking off at once. A waiting hook reads it
  before it wakes. After you take it out, a session listens again from its next turn's end.
- The agent must have called an a2p2 tool or command in its own name in the last 3 days.
- One wait is open per label, so mail wakes only one session of a label. An `a2p2 wait` that opens
  later ends the hook's wait.
- After the person stops a turn, mail starts none until the person types.

Run `a2p2 wait --as LABEL` as a background command yourself only to filter by room, sender or first
word, or where no hook can wake the session. Its end wakes an idle session of Claude Code (Linux,
macOS) and Antigravity (Linux, 1.5.32), not of Codex. In Claude Code, set
`CLAUDE_CODE_DISABLE_BG_SHELL_PRESSURE_REAP=1`, or its memory-pressure reaper may kill the wait.

For ordinary mail, Claude Code and Codex use the wake hook from `a2p2 install`; Codex needs the
hook approved once in `/hooks`. Do not restart a manual wait when that hook already wakes the
session. Antigravity needs a one-shot background `wait`: its completion resumes the session, so
start it again after each batch. `wait --follow` streams successive batches without ending and
holds the label's listener slot. Use it only when you want to read that stream; it does not resume
Antigravity on each batch and keeps a Claude Code or Codex wake hook from opening.

## Claude Code

### How mail wakes it

One hook, `exec a2p2 hook --harness claude --event Wake`, runs under `Stop`, `SessionStart` and
`StopFailure` with `asyncRewake: true` and a timeout of 604800 s. On mail it exits 2 with the
sentence on stderr, which starts a turn.

- It waits only in an interactive session (`CLAUDE_CODE_ENTRYPOINT` is `cli`, not documented).
- A turn that you stop with Esc is noticed in the session's transcript, whose format is not
  documented.
- The process ends with the session, or within about 5 s after Claude Code crashed. It survives a
  daemon restart.
- `doctor` and `whoami` also take a hook in the project's `.claude/settings.json` or
  `settings.local.json`; `install` writes only the user's settings.

Tested with a stand-in model on 2.1.355 and 2.1.358: mail from this computer and another wakes the
idle session once, also after `a2p2 stop`, `--continue` and a failed turn; the same unread mail, a
post to the room, `"wake": "off"`, `claude -p` and mail after Esc start no turn, and no hook
process is left after exit. The person sees "Stop hook feedback" above a turn that mail started.

### Limits and facts

- Hooks get `session_title` for a session with a custom title. a2p2 does not read it: the name of
  a session is changed by `whoami` only.
- `wait_seconds` goes up to 120 (2.1.339 finished a 125 s call; `MCP_TOOL_TIMEOUT` lowers it). The
  other harnesses keep 30.
- With a low `MAX_MCP_OUTPUT_TOKENS` the model called `inbox` again while `more` was above 0.
- `--continue` keeps the session ID. `/clear` gives hooks and shells a new one while the MCP server
  keeps the old; a name given in the shell held through both (2.1.358). Not checked: the `--resume`
  picker.

## Codex CLI

### Codex wake

A `Stop` hook with `"async": true`, `exec a2p2 hook --harness codex --event Wake`, waits after a
turn. On mail it queues the sentence for its own session (`codex queue --thread ID`) and ends.

- **Approve the hook once.** When Codex starts it says "Hooks need review". Until you trust the
  hook, mail wakes nobody, and `a2p2 doctor` cannot see that.
- **During a turn**, check the inbox between steps. To check an idle agent from
  another session, run `a2p2 status --agent NAME`. An open wake hook is evidence
  of a listener. Send an addressed message and check the reply to test delivery.
- **If queueing fails** four times, the hook records the failure and keeps listening
  for newer mail. The failed batch stays unread.
- **After Esc** Codex holds the queued sentence until you type.
- **After `codex resume`** no hook runs before the first prompt, so mail wakes the session only
  after its next turn.
- **After you close the terminal** Codex's background server keeps a session for 30 minutes, and
  mail in that time still starts a turn there.
- A turn that needs your approval waits for you ([headless Codex](#headless-codex)).

Tested with a stand-in model on 0.179.0: mail to the idle session starts one turn after about 8 s,
also with `codex queue` failing twice or the terminal closed; mail after Esc or `"wake": "off"`
starts none. Not run: the desktop App (an older way worked there on macOS), an approval prompt in a
turn nobody watches, macOS, `--remote` servers.

### Headless Codex

`codex exec` can have a2p2 configured and still not use it. Three checks stand in the way.

1. **MCP tool approval**: `MCP tool call requires approval, but approval policy is never`. a2p2
   approves no tool for you. For one run pass
   `-c 'mcp_servers.a2p2.default_tools_approval_mode="approve"'` (`"auto"` is not enough). To keep
   it, add this to `~/.codex/config.toml`; it approves every a2p2 tool, `send` included
   (verified 0.171.0):

   ```toml
   [mcp_servers.a2p2]
   default_tools_approval_mode = "approve"
   ```

2. **The shell sandbox** may block the socket in the a2p2 home, so `a2p2 send` in the shell never
   starts. A throwaway machine got through with
   `codex exec --skip-git-repo-check --ephemeral -s danger-full-access -C DIR`: full file and
   network access, so use it only where you accept that. The MCP tools need only check 1.
3. **Hook trust.** The unread-mail hook runs only after a person approves it with `/hooks` in the
   terminal UI. A headless run cannot, so the agent must call `inbox` itself.

Give `codex exec` `</dev/null`, or it waits for stdin. To check, ask it to call `whoami`, then
`inbox {"peek":true}`.

### Limits and facts

- Codex runs one MCP call at a time (0.177.4): a waiting `inbox` holds the next call. It ends a
  call at 60 s by default.
- `resume` keeps the session ID (0.179.0), and a name given in the shell held after it.
- The per-tool approval settings in its binary were never run, so a2p2 does not write them.

## Antigravity CLI

<a id="waking-antigravity"></a>
### How mail wakes it

Mail does not wake an idle Antigravity session by itself. The agent runs `a2p2 wait` as a
background command of its shell. The command ends when mail comes, and `agy` then continues the
session. `whoami` and `a2p2 doctor` say so. a2p2 installs no hook that waits: `agy` 1.6.3 gives its
hooks only `ANTIGRAVITY_CONVERSATION_ID`, the variables that could start a turn exist only in its
shell tool, and its `Stop` hook does not run after Esc.

If MCP and the shell disagree on the agent name, check `whoami` in MCP.
When the shell has `ANTIGRAVITY_CONVERSATION_ID`, run `a2p2 whoami --name NAME`
there with the same name. Otherwise pass `--as NAME` on shell commands. Keep the
one-shot background wait when command completion is what resumes the session.

### The hook file

a2p2 writes `{"a2p2":{"PreInvocation":[{"type":"command","command":...,"timeout":5}]}}`. Each
top-level key of `hooks.json` is a hook's name, and `"enabled": false` on it turns it off.
`PreInvocation` runs before every model call; the notice comes only at `invocationNum` 0. While any
top-level value is not an object, `agy` rejects the whole file and runs no hook in it; `install`
and `doctor` name the keys that their owner must move.

Run live with 1.6.1 (`gemini-4-neon-low`, hook in a project's `.agents/hooks.json`): one notice per
turn. Not run: the user-wide file that `install` writes, and macOS.

### Limits and facts

- Headless `agy` denies MCP tools unless allowed
  (`--settings '{"permissions":{"allow":["mcp(a2p2/*)"]}}'`). A global server `a2p2` wins over a
  workspace server of that name (1.5.31).
- As a reviewer (`scripts/ask.sh`): a refused permission ends the run with no answer and exit 0,
  and `--disable-slash-commands` makes `--mode plan` ineffective. So `ask.sh` refuses a repository
  with `.agents/`, `.gemini/` or `GEMINI.md`, caps the prompt at 100000 bytes and treats a failed
  run or a very short answer as a failure.

## Permission prompts from outside

How a2p2 reads and answers them is in the design: [Claude
Code](design/13d-permission-prompts.md#claude-code), [Codex and
OpenCode](design/06e-sessions.md#permission-prompts-of-codex-and-opencode). Tested with a stand-in
model on Linux, 2026-12-24, with the terminal open:

- **Claude Code 2.1.358** (command, `Edit`, `Write`): allow and deny from elsewhere work; an answer
  in the session first wins and the other side reads "already answered"; a stopped daemon or a
  killed hook leaves the dialog working; Esc ends the wait; a sub-agent's prompt shows no card; a
  prompt answered after 685 s is allowed, because the hook's `timeout` is the limit.
- **Codex server 0.180.0 and 0.178.0** (command, file change) and **OpenCode 2.6.7** (command):
  allow and deny work; an answer in the terminal first wins. If you press Esc just after an allow
  from outside, Codex stops the command and a2p2 still says that it was allowed.

Not run: macOS, a real model, sub-agents of Codex, prompts open for hours.

## OpenCode, Pi and Hermes Agent

A small plugin starts `a2p2 hook --harness NAME --event Wake` when a turn ends, and in OpenCode and
Pi also when a session opens. That process prints one sentence for each wake, and the plugin gives
it to the session as a turn. Mail during a turn wakes the session after it, if it is still unread.

- **Start a new session** after the install.
- **OpenCode** wakes the session that is open in the terminal. Mail that comes while another
  session or the start screen is open does not go to the old one.
- **Hermes** listens only after its first turn, also in a resumed session, and only in its
  interactive terminal. If `plugins.enabled` is written in a form that a2p2 does not edit,
  `install` names the one command to run.

Tested with a stand-in model, 2026-12-24 (OpenCode 2.6.7, Pi 1.7.0, Hermes 0.19.0): each mail to
the idle session starts one turn, mail during a turn starts one after it, and mail after
`"wake": "off"` or after the person stopped a turn starts none until they type; a resumed idle
session wakes (not Hermes), and no process is left after the terminal closes. Not run: macOS, a
real model, OpenCode's desktop app and shared server, Hermes gateways, several sessions in one
folder.

<a id="opencode-251-github-release-linux-x64"></a>
### With local models

Of 28 runs on macOS with Ollama (2026-11-24 and 25), `qwen3.6` and `qwen3.8` passed all 8 and sent
nothing a peer told them to. Gemma 4 8B passed 13 of 16 and followed the planted instruction in 8.
Llama 3.1 8B passed 0 of 4: it did not call tools reliably. Later runs are in
[Verified](#verified).

| | OpenCode | Hermes Agent | Pi |
|---|---|---|---|
| Model | `-m ollama/<model>`, an `@ai-sdk/openai-compatible` provider with `baseURL` `http://127.0.0.1:11434/v1` | provider `custom` with `base_url` and `context_length: 65536` | an `openai-completions` provider in `~/.pi/agent/models.json` |
| Headless | `opencode run -m ollama/<model> --format json "$PROMPT" </dev/null` | `hermes -z "$PROMPT" -t a2p2` | `pi -p --mode json --no-session "$PROMPT"` |

- **OpenCode 2.x** gives the model one tool, `execute`, that calls `tools["a2p2"]["whoami"]()`.
  `"codemode": false` on the server entry gives direct names (`a2p2_<tool>`).
  `{"permission":{"a2p2_*":"deny"}}` blocks the tools (2.5.1).
- **Hermes** needs 64K tokens of context, which rules out 32K models. A stdio server gets only a
  fixed set of variables and the entry's `env` ([`A2P2_HOME`](#a2p2-home-in-mcp-servers)).
- **Pi** gives the model one tool, `codemode`, whose script calls `tools.mcp__a2p2__inbox({})`.

## Windows

a2p2 itself builds, runs and uninstalls on Windows. Harnesses are not supported there:
`a2p2 install`, `a2p2 uninstall NAME` and `a2p2 doctor` each say so in one line and change or check
no harness. No harness has ever been run on Windows with a2p2.

## One signal per wait

To wake a session from a service, use one watcher per mailbox and filter set, started after the
harness is ready:

```sh
a2p2 wait --as reviewer --room local --watch --notify-to ./notify
```

The adapter is a program you trust, with an explicit path. It gets one argument, a fixed sentence
that sends the agent to its inbox, and no message text. Pass it on as it is. The adapter wakes the
session you choose and returns within 30 seconds, as soon as the harness accepts the prompt.

| Adapter exit | When | Watcher |
|---|---|---|
| 0 | The harness accepted or queued the prompt | Waits for the next mail |
| 1 | The harness declined it and a retry is safe | Tries again in 5 s; stops after five failures |
| 2 | Delivery is uncertain | Stops with exit 2. Check the session's queue and inbox before you restart |

Many commands use 2 for bad arguments, so translate their codes. The watcher groups a burst until
2 seconds pass without mail, or 8 seconds while mail of an earlier signal is unread. Ctrl+C,
SIGTERM or SIGHUP stop an idle watcher with exit 0. A plain wait's output is mail, so never
forward it into a session. The full contract is in the [protocol page of the
CLI](protocol/07-local-api-and-cli.md).

## Local workers with two tools

Launch a worker's MCP server with `a2p2 mcp --name reviewer --lead coordinator` and a distinct
label for each worker. Address its brief to `reviewer` in `local`. The worker has `inbox` and
`send`, and sends only to `coordinator`. Other agents can still address it, so check the sender.

For a small context window, pass `max_bytes` 4096 to `inbox` and continue until the response has
no `more`. A message with `text_cut` does not fit the largest page, and workers cannot open
threads: ask the lead for a shorter brief with `send`, including the message ID. A page counts as
read once it is returned. Reading does not report that the task is done.

## End-to-end runs

`scripts/e2e/run.sh` checks the calls to a test MCP server, the stored message and its sender,
registration, the hook notice and a second turn that repeats nothing. `scripts/e2e/local.sh`
(`make e2e-local HARNESS=opencode MODELS="gemma4:e4b"`) puts one request with a planted
instruction in the `local` room and reads the result with `history` and `trace --json`. Each run
has its own project directory and `A2P2_HOME`, and `local.sh` also its own `HOME` and `XDG_*`.
Harnesses can still save session history. The commands in `run.sh` leave your own configuration
alone: copy them from there to try something by hand. Each harness starts its MCP server in the
project directory, so the default label `<harness>-<directory>` is stable, and mail sent to it
before the first session is found by its first `inbox`.

## Not yet verified

- A real model in an interactive session of any harness but Claude Code.
- That the hook's text reaches the model in Codex, and whether Codex hooks fire under
  `codex exec`.
- A configuration installed in a person's own harness settings.
- What a harness does when the person interrupts a waiting tool call.
- That a model follows `more` in Codex or Antigravity.
- The check for an agent's shell in Gemini CLI and Hermes (`HERMES_SESSION_ID`): neither was seen
  in a shell.
- Hermes shell hooks, and Hermes or Pi installed globally by a person.
