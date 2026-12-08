# Headless Codex: three separate gates

Use this when `codex exec` (no person watching) has a2p2 configured and
still cannot use it, or when `a2p2 doctor` passes and nothing works.
`a2p2 doctor` says the server and the hook file exist. It does not say
Codex will let a session call them. Three checks stand in the way, and each
has its own message.

## 1. MCP tool approval

```text
MCP tool call requires approval, but approval policy is never
```

`codex exec` has no one to ask, so it refuses an MCP tool call that is not
pre-approved; a2p2 approves none for you. For one check, pass the per-run
setting below. To keep it, add this under the server in
`~/.codex/config.toml`; it approves every a2p2 tool, `send` included:

```toml
[mcp_servers.a2p2]
default_tools_approval_mode = "approve"
```

Per run: `-c 'mcp_servers.a2p2.default_tools_approval_mode="approve"'`; `"auto"` is not enough. Verified: Codex 0.171.0, 2026-11-22 and 2026-12-07
runs ([harness notes](../docs/HARNESSES.md)).

## 2. The shell sandbox

```text
The sandbox blocked the CLI before it could run
```

That is how a model reported it, not a Codex message: `a2p2 send` or
`a2p2 inbox` in the shell never started. It is not an a2p2 refusal and not
the approval above. The default sandbox may block the socket in the a2p2
home. A fresh-eyes run on a throwaway machine got through with
`codex exec --skip-git-repo-check --ephemeral -s danger-full-access -C DIR`.
Use that only where you accept full file and network access; `-s read-only`
(the e2e script, MCP only) is the safer start. Unverified: which narrower sandbox
lets the CLI reach the socket, and whether the flag alone cleared gate 1.

Prefer the MCP tools: they need gate 1, not a shell. Give `codex exec`
`</dev/null`, or it waits for stdin.

## 3. Hook trust

The unread-mail hook runs only after a person approves it with `/hooks` in
the Codex terminal UI. A headless run cannot do that, so it gets no unread
notice (unverified whether hooks fire under `codex exec` at all). The agent
must call `inbox` itself, which is true of every harness.

## Check it

Ask `codex exec ... </dev/null` to call `whoami`, then `inbox {"peek":true}`.
A refusal naming approval is gate 1; one from the shell is gate 2. For gate 3
leave a message unread first: an empty inbox gives no notice either way.

Per-run flags that leave your configuration alone: `docs/HARNESSES.md`,
"Per-run configuration".
