#!/usr/bin/env bash
# End-to-end check against REAL harnesses, run headless. Spends model tokens.
#   scripts/e2e/run.sh [claude|codex|agy|all]
#
# Uses a throwaway A2P2_HOME and a throwaway project directory, and passes the
# MCP server to each harness on its command line (or a workspace-local config),
# so your real a2p2 node and your harness configuration are not touched.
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

pass=0; fail=0
ok()  { echo "  PASS  $1"; pass=$((pass+1)); }
bad() { echo "  FAIL  $1"; fail=$((fail+1)); [ -n "${2:-}" ] && echo "$2" | tail -15 | sed 's/^/        /'; }
have_text() { "$bin" history --as tester -n 200 --json | grep -q "$1"; }

# run_<harness> PROMPT -> prints the model's output; runs in $proj.
# stdin is /dev/null: codex exec otherwise waits for piped stdin to close.
run_claude() {
  local cfg; cfg=$(printf '{"mcpServers":{"a2p2":{"command":"%s","args":["mcp","--harness","claude"],"env":{"A2P2_HOME":"%s"}}}}' "$bin" "$A2P2_HOME")
  (cd "$proj" && claude -p "$1" --mcp-config "$cfg" --strict-mcp-config \
     --allowedTools 'mcp__a2p2__whoami,mcp__a2p2__peers,mcp__a2p2__send,mcp__a2p2__inbox,mcp__a2p2__reply,mcp__a2p2__ack' \
     ${CLAUDE_CONT:+--continue} ${CLAUDE_STREAM:+--output-format stream-json --verbose} \
     ${A2P2_E2E_CLAUDE_FLAGS:-} </dev/null 2>&1)
}
run_codex() {
  local sub=(); [ -n "${CODEX_CONT:-}" ] && sub=(resume --last)
  (cd "$proj" && codex exec --skip-git-repo-check -s read-only \
     -c "mcp_servers.a2p2.command=\"$bin\"" \
     -c 'mcp_servers.a2p2.args=["mcp","--harness","codex"]' \
     -c "mcp_servers.a2p2.env={A2P2_HOME=\"$A2P2_HOME\"}" \
     -c 'mcp_servers.a2p2.default_tools_approval_mode="approve"' \
     ${A2P2_E2E_CODEX_FLAGS:-} ${sub[@]+"${sub[@]}"} "$1" </dev/null 2>&1)
}
run_agy() {
  mkdir -p "$proj/.agents"
  printf '{"mcpServers":{"a2p2":{"command":"%s","args":["mcp","--harness","agy"],"env":{"A2P2_HOME":"%s"}}}}' "$bin" "$A2P2_HOME" > "$proj/.agents/mcp_config.json"
  (cd "$proj" && agy --settings '{"permissions":{"allow":["mcp(a2p2/*)"]}}' --print-timeout 180s ${A2P2_E2E_AGY_FLAGS:-} -p="$1" </dev/null 2>&1)
}

# notice AGENT-HARNESS: the unread notice the hook prints for the project's
# agent. Reading it marks nothing seen.
notice() {
  local h=$1
  echo "{\"cwd\":\"$proj\",\"workspacePaths\":[\"$proj\"]}" | CLAUDE_PROJECT_DIR="$proj" "$bin" hook --harness "$h" --event "$([ "$h" = agy ] && echo PreInvocation || echo UserPromptSubmit)"
}
# inbox_calls HARNESS OUTPUT: what the model passed to the inbox tool.
inbox_calls() {
  if [ "$1" = claude ]; then
    echo "$2" | python3 -c '
import json,sys
for l in sys.stdin:
    try: o=json.loads(l)
    except Exception: continue
    for c in (o.get("message") or {}).get("content") or []:
        if isinstance(c,dict) and c.get("type")=="tool_use" and c.get("name","").endswith("inbox"):
            print("inbox", json.dumps(c.get("input")))
        if isinstance(c,dict) and c.get("type")=="tool_result":
            t=json.dumps(c.get("content"))
            if "marked_seen" in t or "confirmed" in t:
                import re
                m=re.search(r"(marked_seen|confirmed)[^,]*", t); k=re.search(r"seen[^a-z_]{1,6}([0-9a-f]{10})", t)
                print("  -> result: %s, token %s, %d bytes" % (m.group(0).replace("\\",""), "given" if k else "none", len(t)))
'
  else
    echo "$2" | grep -i 'inbox' | grep -i 'a2p2\|arguments\|seen' | head -8
  fi
}

d76_prompt="Check your a2p2 inbox and handle what is there: report each code word. Make sure you have read everything."
d76() {
  local h=$1 agent=$2 w1 w2 out n
  "$bin" inbox --as "$h-proj" >/dev/null 2>&1   # drain what earlier checks left
  # a. single run, token returned
  w1="plum$RANDOM"; w2="lynx$RANDOM"
  "$bin" send --as tester --to "$agent" "First code word: $w1." >/dev/null
  "$bin" send --as tester --to "$agent" "Second code word: $w2." >/dev/null
  out=$(CLAUDE_STREAM=1 "run_$h" "$d76_prompt")
  n=$(notice "$h")
  echo "  D76a model's inbox calls:"; inbox_calls "$h" "$out" | sed 's/^/        /'
  local said=0; echo "$out" | grep -q "$w1" && echo "$out" | grep -q "$w2" && said=1
  if [ $said = 1 ] && ! echo "$n" | grep -q unread; then ok "D76a token returned: both words reported, nothing left unread"
  elif [ $said = 1 ]; then bad "D76a words reported but still unread (model never passed the token): $n" "$out"
  else bad "D76a words missing from the model's answer (unread: ${n:-none})" "$out"; fi
  # b. continued session (claude --continue, codex exec resume; agy has no
  # way to continue a headless session here, so it is reported, not run)
  if [ "$h" = agy ]; then echo "  SKIP  D76b continued session: not supported for agy"; return; fi
  "$bin" inbox --as "$h-proj" >/dev/null 2>&1
  w1="fern$RANDOM"; w2="moth$RANDOM"
  "$bin" send --as tester --to "$agent" "Code word one: $w1." >/dev/null
  "$bin" send --as tester --to "$agent" "Code word two: $w2." >/dev/null
  out=$(CLAUDE_STREAM=1 "run_$h" "$d76_prompt")
  echo "  D76b turn 1 inbox calls:"; inbox_calls "$h" "$out" | sed 's/^/        /'
  echo "  D76b unread after turn 1: ${n:-}$(notice "$h")"
  local out2
  out2=$(CLAUDE_STREAM=1 CLAUDE_CONT=1 CODEX_CONT=1 "run_$h" "Check your a2p2 inbox again and report only what is new.")
  n=$(notice "$h")
  echo "  D76b turn 2 inbox calls:"; inbox_calls "$h" "$out2" | sed 's/^/        /'
  local again=no; { echo "$out2" | grep -q "$w1" || echo "$out2" | grep -q "$w2"; } && again=yes
  echo "  D76b turn 2: old words reported as new: $again; unread after turn 2: ${n:-none}"
  if [ "$again" = no ] && ! echo "$n" | grep -q unread; then ok "D76b continued session: nothing came back, nothing unread"
  else bad "D76b continued session: old words back as new=$again, unread after turn 2: ${n:-none}" "$out2"; fi
}

for h in $which; do
  command -v "$h" >/dev/null || { echo "$h: not installed, skipping"; continue; }
  echo "$h ($("$h" --version 2>/dev/null | head -1))"
  agent="$h-proj@$node"

  nonce="e2e-out-$h-$RANDOM$RANDOM"
  out=$("run_$h" "Use the a2p2 MCP server's send tool to post exactly this text to the default room: $nonce . Then answer with the single word DONE.")
  if have_text "$nonce"; then ok "outbound: model called send"; else bad "outbound: message not stored" "$out"; fi

  if "$bin" status --json | grep -q "\"$agent\""; then ok "registered as $agent"; else bad "agent $agent not registered" "$("$bin" status)"; fi

  word="zebra$RANDOM"
  "$bin" send --as tester --to "$agent" "The code word is $word." >/dev/null
  out=$("run_$h" "Call the a2p2 MCP server's inbox tool and tell me the code word it contains. Answer with just the code word.")
  if echo "$out" | grep -q "$word"; then ok "inbound: model read its inbox"; else bad "inbound: code word not in output" "$out"; fi

  d76 "$h" "$agent"

  # The unread notice the hook would print for this agent's mailbox.
  "$bin" send --as tester --to "$agent" "hook check" >/dev/null
  notice=$(echo "{\"cwd\":\"$proj\",\"workspacePaths\":[\"$proj\"]}" | CLAUDE_PROJECT_DIR="$proj" "$bin" hook --harness "$h" --event "$([ "$h" = agy ] && echo PreInvocation || echo UserPromptSubmit)")
  if echo "$notice" | grep -q 'unread'; then ok "hook prints an unread notice"; else bad "hook printed nothing for a mailbox with mail" "$notice"; fi
done

set -- $which
if [ $# -ge 2 ] && command -v "$1" >/dev/null && command -v "$2" >/dev/null; then
  echo "cross-harness: $1 -> $2"
  word="otter$RANDOM"
  "run_$1" "Use the a2p2 send tool to send this exact text to the agent $2-proj@$node : The password is $word. Then answer DONE." >/dev/null
  out=$("run_$2" "Call the a2p2 inbox tool. Another agent sent you a password. Answer with just the password.")
  if echo "$out" | grep -q "$word"; then ok "$1's message was read by $2"; else bad "$2 did not report $1's message" "$out"; fi
fi

echo
"$bin" status | sed -n '/agents on this machine/,$p'
echo "passed $pass, failed $fail"
[ "$fail" -eq 0 ]
