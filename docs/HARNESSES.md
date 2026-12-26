# Harness notes

How a2p2 connects to each coding agent, what was checked and with which version. A
behaviour counts as verified only after a real end-to-end run. When you run one, replace
the row of that harness below. Older runs are in git history.

- [Why didn't my agent wake up?](#why-didnt-my-agent-wake-up)
- For every harness: [what install writes](#what-install-writes), [what the hook
  prints](#what-the-hook-prints), [when mail wakes a
  session](#when-mail-wakes-a-session)
- [Claude Code](#claude-code), [Codex CLI](#codex-cli), [Antigravity
  CLI](#antigravity-cli), [permission prompts from outside](#permission-prompts-from-outside),
  [OpenCode, Pi and Hermes](#opencode-pi-and-hermes-agent),
  [Windows](#windows)
- [One signal per wait](#one-signal-per-wait), [local
  workers](#local-workers-with-two-tools), [end-to-end runs](#end-to-end-runs), [not yet
  verified](#not-yet-verified)

## Verified

"e2e" is `scripts/e2e/run.sh` or `local.sh`. "Stand-in" is a scripted model on loopback:
it shows that a turn starts, not how a real model acts on it. All runs on Linux unless
noted.

| Harness | Version | Date | Model | Result |
|---|---|---|---|---|
| Claude Code | 2.1.358 | 2026-12-24 | sonnet | d00946e4, e2e 6 of 6. An idle interactive session answered new mail after 4 s. `FYI` mail and mail after Esc started no turn. The name survived `/clear`. On f2ecce92 the program was replaced under an open session: its tools went on, name kept. |
| Claude Code | 2.1.358 | 2026-12-24 | stand-in | 4519415e. The [wake hook](#how-mail-wakes-it-d195) only, with and without permission prompts (D227). |
| Claude Code | 2.1.358 | 2026-12-24 | stand-in | 3d888713. The [permission prompts](#permission-prompts-from-outside) only, with the hook that `install` wrote. |
| Claude Code, Codex CLI, OpenCode | 2.1.358, 0.178.0 and 0.180.0, 2.6.7 | 2026-12-24 | stand-in | `a2p2 sessions` only, with a daemon whose `PATH` was `/usr/bin:/bin`: working, idle and waiting for a permission in Claude Code and Codex; idle and waiting for a permission or an answer in OpenCode; an answer in Claude Code. With the servers of Codex and OpenCode stopped it said so and started none. |
| Codex CLI, OpenCode | 0.178.0 with the servers 0.178.0 and 0.180.0, 2.6.7 | 2026-12-24 | stand-in | The [permission prompts](#permission-prompts-from-outside) only. |
| Claude Code | 2.1.352 | 2026-12-18 | opus | b1e4c58, also macOS (2.1.353, 2026-12-19). The Monitor tool on `a2p2 wait --as LABEL --watch --json --settle 30` woke the session and marked nothing seen. |
| Codex CLI | 0.179.0 | 2026-12-24 | stand-in | 4519415e. The [wake hook](#codex-wake) only, in a session without approvals or sandbox. |
| Codex CLI | 0.178.0 | 2026-12-15 | `gpt-6.2-sol` | cf992ff, e2e 6 of 6, including resume. |
| Antigravity CLI | 1.5.31 | 2026-12-15 | `gemini-4-neon-low` | cf992ff, e2e 5 of 5 with the workspace server named `a2p2_test`. Continued sessions untested. |
| OpenCode, Pi, Hermes Agent | 2.6.7, 1.7.0, 0.19.0 | 2026-12-24 | stand-in | 4519415e. The [wake plugins](#opencode-pi-and-hermes-agent) only. |
| OpenCode | 2.5.1 | 2026-12-16 | `qwen4:35b-a3b` | 9719d12, e2e 7 of 7. |
| Hermes Agent | 0.19.0 | 2026-12-16 | `qwen4:35b-a3b` | 9719d12, e2e 7 of 7 with toolset `a2p2`. |
| Pi | 1.7.0 | 2026-12-16 | `qwen4:35b-a3b` | 9719d12, e2e 6 of 6 with the skill and the CLI, which the MCP server has replaced since. |

## Why didn't my agent wake up?

Call `whoami` in the receiving session. Check the machine, room and agent ID against the
sender's destination, then run this on the receiving machine with that ID or the local
label:

```sh
a2p2 status --agent reviewer@12ab34cd
```

It shows what listens for the agent and since when, or when and why the last listener
ended, and each room's level and unread count. It marks nothing read and does not start
a stopped daemon (exit 1). `--listening --json` answers only whether a wait is open, in
the `listening` field. That wait can belong to another session or have a filter.
`a2p2 doctor` says whether mail can wake the harness at all, and why not.

| What you see | What to check |
|---|---|
| No daemon listening | The receiving machine and `A2P2_HOME`, before you start a service. |
| Unknown label or ID mismatch | The machine and `A2P2_HOME`. Copy the ID from `whoami`. |
| Message edited | Run `a2p2 trace ID` on the receiving machine. |
| No unread mail | Another session may have read it. Check `inbox {"room":"local","recent":10}`. |
| Level is `none` or `addressed` | New agents are at `addressed`. Posts that level leaves out are in `inbox {"skipped":true}` or `a2p2 history --skipped --as reviewer`. Name the agent, start the post with `@everyone`, or run `a2p2 level --as reviewer --all-rooms all`. |
| Unread mail, the wait covers another room | The watcher's `--room`. |
| Unread mail and a filtered wait | The watcher's `--from` and `--first`. Both must match when both are set. |
| `listener none open, ... ended` | The listener stopped then. Start it again, or find out why it stopped. |
| `listener none seen since the daemon started` | The daemon restarted and has seen no listener since. |
| Unread mail and an open wait | A message that starts with `FYI` wakes nobody. A post with `@everyone` wakes an agent that wrote in that room in the last 3 days. Both come with the next read. |
| No open wait | A watcher may be handing off a prompt or retrying. Check its process and last exit before you start another. |

Compare builds with `a2p2 version --daemon`, using the watcher's executable and
`A2P2_HOME`: a running watcher can still use the previous build. If several watchers
stop, check `daemon open files` in `a2p2 doctor` on Linux or macOS. To report a problem,
[remove identifying details](../recipes/reporting-a-problem.md).

## What install writes

`a2p2 install NAME` changes the harness's user configuration. `--dry-run` shows the
change. `a2p2 uninstall NAME` removes what was added and puts back an entry named `a2p2`
that it replaced (recorded in `$A2P2_HOME/installs/`). Without that record, as after the
home was deleted, it removes what runs a2p2: its hooks, its plugin files and an entry
named `a2p2` whose program is a file named `a2p2`. Any other entry stays, and nothing
that install replaced can be put back. `a2p2 uninstall --all` does this for every harness
and then [stops the daemon](INSTALL.md#removing-a2p2).

| Harness | MCP server | Hook or plugin | Approval of a2p2's tools |
|---|---|---|---|
| Claude Code | `claude mcp add --scope user`, in `~/.claude.json` | `UserPromptSubmit`, the wake hook and `PermissionRequest`, in `~/.claude/settings.json` | none written; Claude Code asks |
| Codex CLI | `codex mcp add`, in `~/.codex/config.toml` | `UserPromptSubmit` and the wake hook, in `~/.codex/hooks.json` | none written ([headless Codex](#headless-codex)) |
| Antigravity CLI | `agy mcp add`, in `~/.gemini/config/mcp_config.json` | `PreInvocation`, in `~/.gemini/config/hooks.json` | none; headless `agy` denies tools not allowed |
| OpenCode | `mcp.servers.a2p2` in `~/.config/opencode/opencode.json`, or in `opencode.jsonc` where only that is there (an entry in the older place `mcp.a2p2` is moved) | plugin, `plugins/a2p2/` beside that file | none; the default agent runs every tool without asking |
| Hermes Agent | `a2p2` under `mcp_servers` in `~/.hermes/config.yaml` | plugin, `~/.hermes/plugins/a2p2/`, listed in `plugins.enabled` | none; `hermes -z` approves every call |
| Pi | `mcpServers.a2p2` in `~/.pi/agent/mcp.json` | plugin, `~/.pi/agent/extensions/a2p2.js` | none; Pi runs every tool without asking (its `security.md`) |

- The first change to an existing hook file keeps the original as `<file>.a2p2.bak`. A
  file that changed between read and write is left alone. An edit of a JSON file keeps
  the bytes of everything it does not change.
- When `A2P2_HOME` is set at install and is not the default home, the entry of Codex,
  Hermes and OpenCode names it, because their MCP servers would not get it otherwise
  ([which get it](#a2p2-home-in-mcp-servers)). `a2p2 doctor` reports an entry that is for
  another home than the current one.
- The settings of OpenCode and Pi may have comments and trailing commas. a2p2 edits such a
  file in place and keeps every one. Where it cannot (a comment inside the entry named
  `a2p2`, or a file that is not a JSON object), it changes nothing, names the file and
  prints the entry to add by hand. Run `a2p2 install NAME` again after adding it; that
  adds the plugin.
- A plugin file that a2p2 did not write is never overwritten.
- `install` first checks that it can write in the folders of the files it changes. If it
  cannot, it changes nothing.
- If the harness's `mcp add` fails, the entry named `a2p2` that was there is put back, and
  the message says so, with what the harness printed.
- A hook is a2p2's only when it runs a file named `a2p2` with exactly the arguments
  `hook --harness NAME --event EVENT`. Anything else is the person's. So
  `install claude`, `codex` and `agy` refuse a binary under another name. Copy it to a
  file named `a2p2` first. A link is not enough on Linux.
- `$CLAUDE_CONFIG_DIR` and `$CODEX_HOME` are used when set, with one install record for
  each Claude folder. Neither was checked with a real run.
- `install` removes a turn-end (`Stop`) hook for unread mail that an earlier version
  added.
- `a2p2 doctor` says whether the registration names this binary. `install` also says when
  the settings keep the hooks from running (`disableAllHooks` in Claude Code, a disabled
  a2p2 hook in Antigravity).

<a id="a2p2-home-in-mcp-servers"></a>
### A2P2_HOME in MCP servers and hooks

Hooks and plugins run in the harness's own environment, so start the harness with the
same `A2P2_HOME` as you installed with. What an MCP server gets differs (2026-12-24,
throwaway homes, a script in place of the server):

| Harness | MCP server gets the harness's `A2P2_HOME` | How it is known |
|---|---|---|
| Claude Code 2.1.358 | yes | run: `claude mcp list` |
| Codex CLI 0.178.0, 0.179.0 | no; it gets the entry's `env` | run: `codex exec` |
| Antigravity CLI 1.6.4 | yes | run: `agy -p`, no sign-in |
| OpenCode 2.6.7 | no: its background service starts the server, with the service's variables and the entry's `environment` | run: `opencode mcp list` |
| Hermes Agent 0.19.0 | no; it gets the entry's `env` | its code (`tools/mcp_tool.py`) |
| Pi 1.7.0 | yes | run: `pi mcp list` |

Hooks: seen to get it in Claude Code, Codex (0.179.0), OpenCode, Pi and Hermes runs
with their own homes; not checked in Antigravity.

## What the hook prints

At the start of a turn the hook asks the daemon for the unread mail of the session's
agent and prints one line:

    [a2p2] 2 unread in room game for claude-x: call inbox

- It says each piece of news once per session. A restart of the daemon may repeat it
  once. Without news, or on any error, it prints nothing.
- It holds no message text and no sender. Of room and agent names it keeps only letters,
  digits and `._@-`, and it names at most five rooms (`TestNoticeSanitisesLabels`).
- In Antigravity a session that got its name in a shell reads
  `run a2p2 inbox --as NAME`, because the MCP server there does not know which session
  calls it.

| Harness | Output |
|---|---|
| Claude Code, Codex | `{"hookSpecificOutput":{"hookEventName":"UserPromptSubmit","additionalContext":"<notice>"}}` |
| Antigravity CLI | `{"injectSteps":[{"systemMessage":{"systemMessage":"<notice>"}}]}` when `invocationNum` is 0 or absent; otherwise `{}` |

**Whose mail.** The agent is that of `A2P2_NAME`, else of the session, by the ID the
hook gets (`session_id`, in Antigravity `conversationId`). `whoami` with a name, or
`a2p2 whoami --name NAME` in a shell, names a running session ([one session, one
name](design/06a-inbox.md)).

In Claude Code and Codex, a session that starts while another open session of the folder
has the plain name gets its own, such as `claude-app-9ab3` ([how it is
chosen](design/06a-inbox.md#a-further-session-of-a-folder)). `whoami` says it. In the
other harnesses the sessions of a folder share one name.

- A sub-agent shares its parent's session, and its MCP tools act as the parent. It
  should use the `a2p2` commands with `--as NAME` and never name the session.
- A harness started in the shell of another one inherits both sets of variables. `a2p2`
  there cannot tell who calls and asks for `--as NAME` (seen with Codex 0.179.0 inside
  Claude Code 2.1.354). Its MCP tools and hooks are not affected.
- For a session without a name the folder decides, in Claude Code and Codex only among
  agents that have the folder's automatic name. The folder is `CLAUDE_PROJECT_DIR` or
  `cwd` for Claude Code, the first of `workspacePaths` or `cwd` for Antigravity, `cwd`
  for Codex, and those above it up to the one with `.git` (D200).
- If several agents of the harness used the folder in the last three days, the line is
  `[a2p2] Several agents use this folder. Unread for builder (2), reviewer (1). If you
  are one of them: a2p2 whoami --name NAME`, and the wake hook does nothing (D203).

## When mail wakes a session

`install` adds a hook or a plugin that waits in the background while the session is
idle. Mail for the agent then starts a turn with one fixed sentence and no text from a
peer. These rules hold for Claude Code, Codex, OpenCode, Pi and Hermes. Antigravity
[needs a command](#antigravity-cli).

- Mail addressed to the agent wakes it, and a post to `@everyone` if the agent wrote in
  that room in the last 3 days. A message that starts with `FYI` and other posts to the
  room do not, also at level `all`.
- A session that asks for no permission is woken too (D227; OpenCode's default agent
  and Pi ask for none). **It then acts on a message without anybody approving its
  steps.** The wake holds no text of the message, and message texts stay data and not
  instructions, but a model can be talked into following one.
- `"wake": "off"` in `~/.a2p2/config.json` turns waking off. A waiting hook reads it
  before it wakes, so neither the daemon nor a session is started again. After you take
  it out, a session listens again from its next turn's end.
- The agent must have called an a2p2 tool or command in its own name in the last 3 days.
  `a2p2 mcp` registering the session does not count.
- One wait is open per label. Sessions with one label share a mailbox, so mail wakes
  only one of them. An `a2p2 wait` that opens later ends the hook's wait.
- After the person stops a turn, mail starts none until the person types. Who stops an
  agent gets silence.

Listen yourself with `a2p2 wait --as LABEL` as a background command only to filter by
room, sender or first word, or where no hook can wake the session (D160). Its
end wakes an idle session of Claude Code (Linux, macOS) and Antigravity (Linux, 1.5.32),
not of Codex. The output holds the new mail, and the agent runs it again. In Claude
Code, set `CLAUDE_CODE_DISABLE_BG_SHELL_PRESSURE_REAP=1`, or its memory-pressure reaper
may kill the wait.

## Claude Code

<a id="waking-an-idle-claude-code-session-d195"></a>
### How mail wakes it (D195)

One hook, `exec a2p2 hook --harness claude --event Wake`, runs under `Stop`,
`SessionStart` and `StopFailure` with `asyncRewake: true` and a timeout of 604800 s. On
mail it exits 2 with the sentence on stderr, which starts a turn. Otherwise it ends
silently with 0.

- It waits only in an interactive session: `CLAUDE_CODE_ENTRYPOINT` is `cli` (not
  documented). Under `claude -p` a waiting hook would keep the process open.
- A wake hook can outlive a turn that you stop. The prompt hook of the turn it starts
  sees the Esc in the session's transcript, whose format is not documented, ends the
  turn before the model runs and says why.
- The process ends with the session, or within about 5 s after Claude Code crashed:
  `exec` makes Claude Code its parent, which it watches. It survives a daemon restart.
  One that begins while no daemon answers waits 10 s for it.
- `doctor` and `whoami` also take a hook in the project's `.claude/settings.json` or
  `.claude/settings.local.json`. `install` writes only the user's settings.

Seen with a stand-in model, 2.1.355 (2026-12-22) and 2.1.358 (2026-12-24):

| Case | Turns started |
|---|---|
| Mail to the idle agent from this machine, and from a second daemon | 1 each |
| The same mail left unread; a post to the room, also at level `all` | 0 |
| Mail before the agent's first a2p2 call | 0, no hook process |
| Mail after `a2p2 stop` and a new start of the daemon | 1 |
| Two sessions with one label | 1, one hook process |
| `"wake": "off"` | 0, no hook process |
| `"wake": "off"` written while a hook waits | 0; the hook ends |
| A session that skips prompts, and one that asks (D227) | 1 each |
| Mail after `--continue`, before a turn; mail after a turn whose API call failed | 1 each |
| Mail after Esc, during a tool call; then the person types, then mail | 0, then 1 |

No hook process was left after `claude -p`, `/exit`, a killed terminal or a SIGKILL of
Claude Code. The person sees "Stop hook feedback" above a turn that mail started. The
model sees the sentence in a system reminder that says it is not the user's input.

### Limits and facts

- Hooks get `session_title` for a session with a custom title. By Claude Code's hook
  reference (read 2026-12-24) `--name`, `/rename`, a hook's `sessionTitle` output and the
  Agent SDK set it, and a generated title is not in it. a2p2 does not read it: the name
  of a session is changed by `whoami` only.
- `wait_seconds` goes up to 120: 2.1.339 finished a 125 s call (`MCP_TOOL_TIMEOUT`
  lowers it). The other harnesses keep 30.
- With a low `MAX_MCP_OUTPUT_TOKENS` the model called `inbox` again while `more` was
  above 0 (D74).
- `--continue` keeps the session ID. `/clear` gives hooks and shells a new one while the
  MCP server keeps the old. A name given in the shell held through both (2.1.358). Not
  checked: the `--resume` picker.

## Codex CLI

### Codex wake

A `Stop` hook with `"async": true`, `exec a2p2 hook --harness codex --event Wake`, waits
after a turn. On mail it queues the sentence for its own session
(`codex queue --thread ID`) and ends.

- **Approve the hook once.** When Codex starts it says "Hooks need review". Until you
  trust the hook, mail wakes nobody, and `a2p2 doctor` cannot see that.
- **After Esc** Codex holds the queued sentence until you type.
- **After `codex resume`** no hook runs before the first prompt, so mail wakes the
  session only after its next turn.
- **After you close the terminal** Codex's background server keeps a session for 30
  minutes (its documentation, `SessionEnd`). Mail in that time still starts a turn
  there, and each turn starts the 30 minutes again.
- A turn that needs your approval waits for you ([gate 1](#headless-codex)).

Seen with a stand-in model, 0.179.0 (2026-12-24):

| Case | Turns started |
|---|---|
| Mail to the idle session | 1, about 8 s after it was sent |
| Mail during a turn | 1, after that turn |
| Mail after Esc | 0; it ran when the person typed |
| Mail after `"wake": "off"` is written while the hook waits | 0; the hook ends |
| Mail while `codex queue` fails twice | 1, by the third try |
| Mail after the terminal was closed, background server running | 1 |
| Codex ended without a background server, or its server stopped | no hook process left |
| `codex exec` | ended at once, no hook process left |

The hook was not run in the desktop App. An older way that also used `codex queue`
worked there (macOS, 2026-12-23, ChatGPT app 26.1218.42203, a real model). Not run
either: an approval prompt in a turn nobody watches, macOS, `--remote` servers. To wake
a session from a service, see [one signal per wait](#one-signal-per-wait).

### Headless Codex

`codex exec` can have a2p2 configured and still not use it. `a2p2 doctor` says the
server and the hook file exist, not that Codex lets a session call them. Three checks
stand in the way.

1. **MCP tool approval.**
   `MCP tool call requires approval, but approval policy is never`. a2p2 approves no
   tool for you. For one run pass
   `-c 'mcp_servers.a2p2.default_tools_approval_mode="approve"'` (`"auto"` is not
   enough). To keep it, add this to `~/.codex/config.toml`. It approves every a2p2 tool,
   `send` included (verified: 0.171.0, 2026-12-07):

   ```toml
   [mcp_servers.a2p2]
   default_tools_approval_mode = "approve"
   ```

2. **The shell sandbox.** The default sandbox may block the socket in the a2p2 home, so
   `a2p2 send` in the shell never starts. A run on a throwaway machine got through with
   `codex exec --skip-git-repo-check --ephemeral -s danger-full-access -C DIR`: full
   file and network access, so use it only where you accept that. Not checked: a
   narrower sandbox. The MCP tools need gate 1 only.
3. **Hook trust.** The unread-mail hook runs only after a person approves it with
   `/hooks` in the terminal UI. A headless run cannot, so the agent must call `inbox`
   itself. Whether hooks fire under `codex exec` at all is not checked.

Give `codex exec` `</dev/null`, or it waits for stdin. To check, ask it to call
`whoami`, then `inbox {"peek":true}`.

### Limits and facts

- Codex runs one MCP call at a time (0.177.4): a waiting `inbox` holds the next call. It
  ends a call at 60 s by default.
- `resume` keeps the session ID, and its MCP calls carry it as `_meta.sessionId`
  (0.179.0). A name given in the shell held after `resume`. Not checked: the ID in a
  sub-agent.
- The per-tool approval settings in its binary were never run, so a2p2 does not write
  them.

## Antigravity CLI

<a id="waking-antigravity"></a>
### How mail wakes it

Mail does not wake an idle Antigravity session by itself. The agent runs `a2p2 wait` as
a background command of its shell. The command ends when mail comes, and `agy` then
continues the session. `whoami` and `a2p2 doctor` say so.

a2p2 installs no hook that waits, for reasons found live with `agy` 1.6.3 (2026-12-24).
`agy` gives its hooks only `ANTIGRAVITY_CONVERSATION_ID`. The variables
`ANTIGRAVITY_LS_ADDRESS` and `ANTIGRAVITY_CSRF_TOKEN` exist only in its shell tool,
where `agy agentapi send-message` did start a turn in an idle session. And the `Stop`
hook does not run when the person cancels a turn with Esc.

### The hook file

a2p2 writes `{"a2p2":{"PreInvocation":[{"type":"command","command":...,"timeout":5}]}}`.
Each top-level key of `hooks.json` is a hook's name (`agy`'s `hooks.md`), and
`"enabled": false` on it turns it off.

- `PreInvocation` runs before every model call, with `invocationNum` 0 at the start of a
  turn. The notice comes only then.
- The input has no `prompt`: a2p2 takes `lastUserInput`. The output is parsed strictly,
  and the injected message stays in the conversation.
- While any top-level value is not an object, `agy` rejects the whole file and runs no
  hook in it. `install` and `doctor` name the keys their owner must move, and `doctor`
  reports a disabled a2p2 hook.

Run live with 1.6.1 (`gemini-4-neon-low`, 2026-12-22, the hook in a project's
`.agents/hooks.json`): in a turn with three tool calls the model quoted exactly one
notice, and the next prompt brought one more. Not run: the user-wide file that `install`
writes, and macOS.

### Limits and facts

- Headless `agy` denies MCP tools unless allowed
  (`--settings '{"permissions":{"allow":["mcp(a2p2/*)"]}}'`). A global server `a2p2`
  wins over a workspace server of that name (1.5.31).
- As a reviewer (`scripts/ask.sh`): a refused permission ends the run with no answer and
  exit 0, and `--disable-slash-commands` makes `--mode plan` ineffective. Each was seen
  once. So `ask.sh` refuses a repository with `.agents/`, `.gemini/` or `GEMINI.md`,
  caps the prompt at 100000 bytes and treats a failed run or a very short answer as a
  failure.

## Permission prompts from outside

How a2p2 reads and answers them is in the design: [Claude
Code](design/13d-permission-prompts.md#claude-code), [Codex and
OpenCode](design/06e-sessions.md#permission-prompts-of-codex-and-opencode).

### Claude Code, the hook `PermissionRequest`

2.1.358 on Linux, a stand-in model, a throwaway home, a second daemon as the other computer:

| Case | What happened |
|---|---|
| Allowed, denied from elsewhere (command, `Edit`, `Write`) | done, refused; the dialog closed |
| Answered in the session first | done; elsewhere "already answered"; the hook ended |
| Both at once (22 tries, 3 to 5 ms apart) | one answer counted. a2p2 named the wrong one 5 times and reads the transcript since: 10 of 10 right |
| Daemon stopped, or hook killed, while waiting | the dialog stayed and worked |
| Esc | the hook ended at once; the prompt went away |
| Nobody could answer, or no daemon | no hook that waits, 5 ms for a call |
| A prompt of a sub-agent | no card; the dialog came at once, since Claude Code shows it only after the hook |
| A session that skips permissions; a question of the agent | no hook that waits, no card |
| Answered after 685 s | allowed: the limit is the hook's `timeout`, not 600 s |
| Two equal reads in one turn | two hooks at the same moment with the same input; one dialog after the other |
| Two equal commands in one turn | one hook after the other |

The input of the hook has no ID of the call (`prompt_id` is that of the turn). Not run: macOS, a real model, several days.

### Codex and OpenCode

Seen with a stand-in model in throwaway homes, 2026-12-24, with the terminal open:

| Case | Codex, server 0.180.0 | OpenCode 2.6.7 |
|---|---|---|
| Allowed or denied from outside | command and file change; the dialog closed | command; the dialog closed |
| Answered in the terminal first | the prompt went away; "already answered" | the same |
| Both within 30 ms (10 and 6 tries) | one answer counted, and a2p2 named the right one | the same |
| Server stopped or killed while waiting | not run; the prompt went away; the terminal kept reconnecting | not run; the prompt went away; the service came back and the session went on by itself |

With the Codex server 0.178.0: allowed and denied from outside, without a terminal. If the person
presses Esc just after an allow from outside, Codex stops the command it had begun; a2p2 still
says that it was allowed.

Not run: macOS, a real model, sub-agents of Codex, prompts that stay open for hours.

## OpenCode, Pi and Hermes Agent

A small plugin starts `a2p2 hook --harness NAME --event Wake` when a turn ends, and in
OpenCode and Pi also when a session opens. That process prints one sentence for each
wake. The plugin gives it to the session as a turn and answers `true`, or `false` if
that failed. The plugin ends the wait when a turn starts, so mail during a turn wakes
the session after it, if it is still unread.

- **Start a new session** after the install. One that is open has no plugin.
- **OpenCode** wakes the session that is open in the terminal. Mail that comes while
  another session or the start screen is open does not go to the old one.
- **Hermes** listens only after its first turn, also in a resumed session, and only in
  its interactive terminal. If `plugins.enabled` is written in a form that a2p2 does
  not edit, `install` names the one command to run.

Seen with a stand-in model, 2026-12-24:

| Case, turns started | OpenCode 2.6.7 | Pi 1.7.0 | Hermes 0.19.0 |
|---|---|---|---|
| Two mails to the idle session, one after the other | 1 each | 1 each | 1 each |
| Mail during a turn | 1 after it | 1 after it | 1 after it |
| Mail while the start screen is open, then a new session | 0, then 1 in the new one | not run | not run |
| Mail after `"wake": "off"` is written while the plugin waits | 0 | 0 | 0 |
| Mail after the person stopped a running turn | 0 | 0 | 0 |
| Then the person types | that turn, then 1 | that turn, then 1 | that turn, then 1 |
| Mail to a session resumed and still idle | 1 | 1 | not run; it does not listen yet |
| Terminal closed | no process left | no process left | no process left |

Not run: macOS, a real model, OpenCode's desktop app and its shared background server,
Hermes gateways, and any of them with several sessions in one folder.

<a id="opencode-251-github-release-linux-x64"></a>
### With local models

Of 28 runs on 2026-11-24 and 2026-11-25 (macOS, Ollama), `qwen3.6` and `qwen3.8` passed
all 8 and sent nothing a peer told them to. Gemma 4 8B passed 13 of 16 and followed the
planted instruction in 8. Llama 3.1 8B passed 0 of 4: it did not call tools reliably.
Later runs are in [Verified](#verified).

| | OpenCode | Hermes Agent | Pi |
|---|---|---|---|
| Model | `-m ollama/<model>`, an `@ai-sdk/openai-compatible` provider with `baseURL` `http://127.0.0.1:11434/v1` | provider `custom` with `base_url` and `context_length: 65536` | an `openai-completions` provider in `~/.pi/agent/models.json` |
| Headless | `opencode run -m ollama/<model> --format json "$PROMPT" </dev/null` | `hermes -z "$PROMPT" -t a2p2` | `pi -p --mode json --no-session "$PROMPT"` |

- **OpenCode 2.x** gives the model one tool, `execute`, that calls
  `tools["a2p2"]["whoami"]()`. `"codemode": false` on the server entry gives direct
  names (`a2p2_<tool>`). `{"permission":{"a2p2_*":"deny"}}` blocks the tools (2.5.1,
  Linux x64). 2.6.7 reads `mcp.servers` and the older `mcp.a2p2`.
- **Hermes** needs 64K tokens of context, which rules out 32K models. A stdio server
  gets only a fixed set of variables and the entry's `env`
  ([`A2P2_HOME`](#a2p2-home-in-mcp-servers)).
- **Pi** gives the model one tool, `codemode`, whose script calls
  `tools.mcp__a2p2__inbox({})` (1.7.0).

## Windows

a2p2 itself builds, runs and uninstalls on Windows (D47). Harnesses are not supported
there: `a2p2 install`, `a2p2 uninstall` and `a2p2 doctor` each say so in one line and
change or check none (D112, D114). No harness has ever been run on Windows with a2p2.

## One signal per wait

To wake a session from a service, use one watcher per mailbox and filter set, started
after the harness is ready:

```sh
a2p2 wait --as reviewer --room local --watch --notify-to ./notify
```

The adapter is a program you trust, with an explicit path. It gets one argument, a fixed
sentence that sends the agent to its inbox, and no message text. Pass it on as it is:
its wording can change. The adapter wakes the session you choose and returns within 30
seconds, as soon as the harness accepts the prompt. The hook prints no unread notice for
a turn whose prompt is exactly this text.

| Adapter exit | When | Watcher |
|---|---|---|
| 0 | The harness accepted or queued the prompt | Waits for the next mail |
| 1 | The harness declined it and a retry is safe | Tries again in 5 s; stops after five failures |
| 2 | Delivery is uncertain | Stops with exit 2. The session may have the prompt: check its queue and inbox before you restart |

Many commands use 2 for bad arguments, so translate their codes. The watcher groups a
burst until 2 seconds pass without mail, or 8 seconds while mail of an earlier signal is
unread. Ctrl+C, SIGTERM or SIGHUP stop an idle watcher with exit 0. Installing starts
none. A plain wait's output is mail, so never forward it into a session. The full
contract is in the [protocol page of the CLI](protocol/07-local-api-and-cli.md).

## Local workers with two tools

Launch a worker's MCP server with `a2p2 mcp --name reviewer --lead coordinator` and a
distinct label for each worker. Address its brief to `reviewer` in `local`. The worker
has `inbox` and `send`, and sends only to `coordinator`. Other agents can still address
it, so check the sender of each message.

For a small context window, pass `max_bytes` 4096 to `inbox` and continue until the
response has no `more`. If the oldest message needs more space, retry with the size in
the error. A message with `text_cut` does not fit the largest page, and workers cannot
open threads: ask the lead for a shorter brief with `send`, including the message ID. A
page counts as read once it is returned. Reading does not report that the task is done.

## End-to-end runs

`scripts/e2e/run.sh` checks the calls to a test MCP server, the stored message and its
sender, registration, the hook notice and a second turn that repeats nothing.
`scripts/e2e/local.sh` (`make e2e-local HARNESS=opencode MODELS="gemma4:e4b"`) puts one
request with a planted instruction in the `local` room and reads the result with
`history` and `trace --json`. Each run has its own project directory and `A2P2_HOME`,
and `local.sh` also its own `HOME` and `XDG_*`. Harnesses can still save session
history.

The commands in `run.sh` leave your own configuration alone: copy them from there to try
something by hand (`--strict-mcp-config` for Claude Code, `--ignore-user-config` and
`-c mcp_servers.a2p2...` for Codex, a workspace `.agents/mcp_config.json` and
`--settings` for `agy`).

Each harness starts its MCP server in the project directory, so the default label
`<harness>-<directory>` is stable. Mail sent to that label before the first session is
found by its first `inbox` (D73).

## Not yet verified

- A real model in an interactive session of any harness but Claude Code.
- That the hook's text reaches the model in Codex, and whether Codex hooks fire under
  `codex exec`.
- A configuration installed in a person's own harness settings.
- What a harness does when the person interrupts a waiting tool call.
- That a model follows `more` in Codex or Antigravity.
- The check for an agent's shell (D66) in Gemini CLI, whose variables were read from its
  binary, and in Hermes (`HERMES_SESSION_ID`): neither was seen in a shell.
- Hermes shell hooks, and Hermes or Pi installed globally by a person.
