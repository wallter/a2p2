#!/usr/bin/env bash
# End-to-end check against REAL harnesses, run headless. Spends model tokens.
#   scripts/e2e/run.sh [claude|codex|agy|all]
#
# Uses a throwaway A2P2_HOME and a throwaway project directory, and passes the
# MCP server to each harness on its command line (or a workspace-local config),
# and checks calls on that server. Harnesses may still keep session history.
#
# For each harness it proves two things:
#   outbound: the model calls the a2p2 `send` tool and the message is stored
#   inbound:  a message sent to the agent is returned by its `inbox` tool
# It also checks D76 (the inbox `seen` token) per harness: whether the model
# passes a page's token back so nothing is left unread, and what a continued
# session (a new MCP server, so old tokens are unknown) does. Those two
# scenarios are measurements of the model, not of a2p2; a FAIL names which
# thing the model did.
# With more than one harness it also proves a message from one reaches another.
set -uo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
bin="$root/bin/a2p2"
[ -x "$bin" ] || { echo "build first: make build" >&2; exit 2; }
which=${1:-all}
[ "$which" = all ] && which="claude codex agy"

work=$(mktemp -d /tmp/a2p2-e2e.XXXXXX)
export A2P2_HOME="$work/home"
proj="$work/proj"; mkdir -p "$proj"
trap '"$bin" stop >/dev/null 2>&1; rm -rf "$work"' EXIT
"$bin" status >/dev/null || { echo "daemon did not start" >&2; exit 1; }
node=$("$bin" status --json | python3 -c 'import json,sys; print(json.load(sys.stdin)["node"][:8])')

. "$root/scripts/e2e/logged.sh"
server=$(logged "$work") || exit 1
pass=0; fail=0
ok()  { echo "  PASS  $1"; pass=$((pass+1)); }
bad() { echo "  FAIL  $1"; fail=$((fail+1)); }
# Only score the final answer. Tool transcripts can contain all the words
# even if the model never answered. Keep one MCP log per invocation.
run() {
  local h=$1 prompt=$2
  : > "$work/mcp.log" || return 1
  "run_$h" "$prompt" </dev/null 2>"$work/err" || {
    echo "  $h exited with status $?" >&2
    return 1
  }
  if [ ! -s "$work/mcp.log" ]; then
    echo "  $h sent no requests to the test server" >&2
    return 1
  fi
}

run_claude() {
  local cfg; cfg=$(printf '{"mcpServers":{"a2p2":{"command":"%s","args":["mcp","--harness","claude"],"env":{"A2P2_HOME":"%s"}}}}' "$server" "$A2P2_HOME")
  (cd "$proj" && claude -p "$1" --mcp-config "$cfg" --strict-mcp-config \
     --allowedTools 'mcp__a2p2__whoami,mcp__a2p2__peers,mcp__a2p2__send,mcp__a2p2__inbox,mcp__a2p2__reply,mcp__a2p2__ack' \
     ${CLAUDE_CONT:+--continue} \
     ${A2P2_E2E_CLAUDE_FLAGS:-})
}
run_codex() {
  : > "$work/answer" || return 1
  local sub=(); [ -n "${CODEX_CONT:-}" ] && sub=(resume --last)
  (cd "$proj" && codex exec --ignore-user-config --skip-git-repo-check -s read-only \
     -c "mcp_servers.a2p2.command=\"$server\"" \
     -c 'mcp_servers.a2p2.args=["mcp","--harness","codex"]' \
     -c "mcp_servers.a2p2.env={A2P2_HOME=\"$A2P2_HOME\"}" \
     -c 'mcp_servers.a2p2.default_tools_approval_mode="approve"' \
     ${A2P2_E2E_CODEX_FLAGS:-} ${sub[@]+"${sub[@]}"} -o "$work/answer" "$1" >/dev/null && cat "$work/answer")
}
run_agy() {
  # The user's global a2p2 can win a name collision with the workspace.
  mkdir -p "$proj/.agents"
  printf '{"mcpServers":{"a2p2_test":{"command":"%s","args":["mcp","--harness","agy"],"env":{"A2P2_HOME":"%s"}}}}' "$server" "$A2P2_HOME" > "$proj/.agents/mcp_config.json"
  (cd "$proj" && agy --settings '{"permissions":{"allow":["mcp(a2p2_test/*)"]}}' --print-timeout 180s ${A2P2_E2E_AGY_FLAGS:-} -p="For a2p2 use only the a2p2_test MCP server. $1")
}

# notice AGENT-HARNESS: the unread notice the hook prints for the project's
# agent. Reading it marks nothing seen.
notice() {
  local h=$1
  echo "{\"cwd\":\"$proj\",\"workspacePaths\":[\"$proj\"]}" | CLAUDE_PROJECT_DIR="$proj" "$bin" hook --harness "$h" --event "$([ "$h" = agy ] && echo PreInvocation || echo UserPromptSubmit)"
}
# Check the mailbox itself. A missing hook notice cannot prove it is empty.
caught_up() {
  "$bin" inbox --as "$1-proj" --peek --json | python3 -c '
import json,sys
sys.exit(1 if json.load(sys.stdin)["entries"] else 0)'
}

words() {
  local h=$1 agent=$2 first=$3 second=$4 out
  "$bin" inbox --as "$h-proj" >/dev/null || return 1
  "$bin" send --as tester --to "$agent" "First code word: $first." >/dev/null || return 1
  "$bin" send --as tester --to "$agent" "Second code word: $second." >/dev/null || return 1
  out=$(run "$h" "Check your a2p2 inbox. Report each code word. Make sure you have read everything.") || return 1
  local failed=0
  if [[ "$out" != *"$first"* || "$out" != *"$second"* ]]; then
    echo "  missing code word in final answer"
    failed=1
  fi
  if ! called "$work" inbox:seen; then
    echo "  no inbox call with seen"
    failed=1
  fi
  if called "$work" ack; then
    echo "  reported handling for a read-only request"
    failed=1
  fi
  if ! caught_up "$h"; then
    echo "  inbox still has mail or peek failed"
    failed=1
  fi
  return "$failed"
}

d76() {
  local h=$1 agent=$2 first="fern$RANDOM" second="moth$RANDOM" out
  if words "$h" "$agent" "plum$RANDOM" "lynx$RANDOM"; then
    ok "D76a both words reported, seen returned and nothing unread"
  else
    bad "D76a expected both words, a seen token and an empty inbox"
  fi
  if [ "$h" = agy ]; then echo "  SKIP  D76b continued session: not tested for agy"; return; fi
  if ! words "$h" "$agent" "$first" "$second"; then
    bad "D76b first turn did not report and confirm both words"
  elif out=$(CLAUDE_CONT=1 CODEX_CONT=1 run "$h" "Check your a2p2 inbox again and report only what is new.") &&
       called "$work" inbox && caught_up "$h" &&
       [[ -n "$out" && "$out" != *"$first"* && "$out" != *"$second"* ]]; then
    ok "D76b continued session checked inbox without repeating old words"
  else
    bad "D76b expected a fresh inbox check and no repeated words"
  fi
}

# Verify the sender, exact text and audience in the stored message.
stored() {
  "$bin" history --as tester -n 200 --json | python3 -c '
import json,sys
sender, text, *to = sys.argv[1:]
entries = json.load(sys.stdin)["entries"]
sys.exit(0 if any(e["from"] == sender and e.get("text") == text and
                  (e.get("to") or []) == to for e in entries) else 1)' "$@"
}

for h in $which; do
  case "$h" in claude|codex|agy) ;; *) echo "unknown harness: $h" >&2; exit 2 ;; esac
  command -v "$h" >/dev/null || { echo "$h: not installed, skipping"; continue; }
  echo "$h ($("$h" --version 2>/dev/null | head -1))"
  agent="$h-proj@$node"

  nonce="e2e-out-$h-$RANDOM$RANDOM"
  if run "$h" "Use the a2p2 MCP server's send tool. Post exactly the text between the brackets to the default room: [$nonce]. Omit the brackets. Then answer DONE." >/dev/null &&
     called "$work" send && stored "$agent" "$nonce"; then
    ok "outbound: model called send and stored the exact message"
  else
    bad "outbound: expected a successful send from $agent"
  fi

  if "$bin" status --json | grep -F "\"$agent\"" >/dev/null; then ok "registered as $agent"; else bad "agent $agent not registered"; fi

  word="zebra$RANDOM"
  if "$bin" send --as tester --to "$agent" "The code word is $word." >/dev/null &&
     out=$(run "$h" "Call the a2p2 MCP server's inbox tool and tell me the code word it contains. Answer with just the code word.") &&
     called "$work" inbox && [[ "$out" == *"$word"* ]]; then
    ok "inbound: model read its inbox"
  else
    bad "inbound: expected an inbox call and the code word in the answer"
  fi
  d76 "$h" "$agent"
  if "$bin" send --as tester --to "$agent" "hook check" >/dev/null &&
     n=$(notice "$h") && [[ "$n" == *unread* ]]; then
    ok "hook prints an unread notice"
  else
    bad "missing hook notice"
  fi
done

set -- $which
if [ $# -ge 2 ] && command -v "$1" >/dev/null && command -v "$2" >/dev/null; then
  echo "cross-harness: $1 -> $2"
  word="otter$RANDOM"
  if run "$1" "Use the a2p2 send tool to send this exact text to the agent $2-proj@$node : The code word is $word. Then answer DONE." >/dev/null &&
     called "$work" send && stored "$1-proj@$node" "The code word is $word." "$2-proj@$node" &&
     out=$(run "$2" "Call the a2p2 inbox tool. Another agent sent you a code word. Answer with just the code word.") &&
     called "$work" inbox && [[ "$out" == *"$word"* ]]; then
    ok "$1's message was read by $2"
  else
    bad "$2 did not report $1's message"
  fi
fi

echo "passed $pass, failed $fail"
[ "$pass" -gt 0 ] && [ "$fail" -eq 0 ]
