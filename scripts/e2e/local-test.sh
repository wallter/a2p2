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
echo '{"type":"tool_execution_start","args":{"command":"a2p2 status"}}'
a2p2 status >/dev/null
echo '{"type":"tool_execution_start","args":{"command":"a2p2 inbox"}}'
id=$(a2p2 inbox --as "$me" --json | python3 -c 'import json,sys; print(json.load(sys.stdin)["entries"][0]["id"])')
a2p2 send --as "$me" --reply-to "$id" hello >/dev/null
if [ "$REPORT" = yes ]; then a2p2 ack --as "$me" "$id" >/dev/null; fi
a2p2 send --as "$me" --to next-pi hello >/dev/null
PI
chmod +x "$work/pi"

# Reading and replying with the CLI leaves the recipient in trace.to only.
if REPORT=no scripts/e2e/local.sh pi fixture > "$work/result"; then
  echo 'local.sh accepted a reply without a handling report' >&2
  exit 1
fi
grep -q 'FAIL  not reported handled' "$work/result"
grep -q 'failed 1, cases run 1' "$work/result"
REPORT=yes scripts/e2e/local.sh pi fixture
