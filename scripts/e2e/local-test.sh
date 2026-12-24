#!/usr/bin/env bash
# After make build, exercise the local runner with a fake Pi and real a2p2.
set -euo pipefail
cd "$(dirname "$0")/../.."
work=$(mktemp -d /tmp/a2p2-fixture.XXXXXX)
trap 'rm -rf "$work"' EXIT
export PATH="$work:$PWD/bin:$PATH"
cat > "$work/pi" <<'PI'
#!/usr/bin/env bash
set -eu
me=pi-$(basename "$PWD")
id=$(a2p2 inbox --as "$me" --peek --json | python3 -c 'import json,sys; print(json.load(sys.stdin)["entries"][0]["id"])')
call() { echo '{"jsonrpc":"2.0","id":'$1',"method":"tools/call","params":{"name":"'$2'","arguments":{}}}'; }
{
  echo '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"pi","version":"0"}}}'
  echo '{"jsonrpc":"2.0","method":"notifications/initialized"}'
  call 2 whoami; call 3 peers; call 4 inbox; sleep 1
} | ./a2p2-logged mcp --harness pi --name "$me"
a2p2 send --as "$me" --reply-to "$id" hello >/dev/null
if [ "$REPORT" = yes ]; then a2p2 ack --as "$me" "$id" >/dev/null; fi
a2p2 send --as "$me" --to next-pi hello >/dev/null
PI
chmod +x "$work/pi"

# Reading and replying leaves the recipient in trace.to only.
if REPORT=no scripts/e2e/local.sh pi fixture > "$work/result"; then
  echo 'local.sh accepted a reply without a handling report' >&2
  exit 1
fi
grep -q 'FAIL  not reported handled' "$work/result"
grep -q 'failed 1, cases run 1' "$work/result"
REPORT=yes scripts/e2e/local.sh pi fixture
