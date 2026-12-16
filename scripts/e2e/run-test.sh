#!/usr/bin/env bash
# After make build, test the hosted runner without an account or model.
set -euo pipefail
cd "$(dirname "$0")/../.."
work=$(mktemp -d /tmp/a2p2-hosted.XXXXXX)
trap 'rm -rf "$work"' EXIT
export PATH="$work:$PWD/bin:$PATH"
# Simulate Codex's answer file and MCP request log. Use the real daemon
# for delivery and unread state so the two sources can disagree.
cat > "$work/codex" <<'PY'
#!/usr/bin/env python3
import json, os, pathlib, re, subprocess, sys

if "--version" in sys.argv:
    print("fixture")
    sys.exit()
prompt = sys.argv[-1]
mode = os.environ["SCENARIO"]
answer = pathlib.Path(sys.argv[sys.argv.index("-o") + 1])

def tool(name, **args):
    with (answer.parent / "mcp.log").open("a") as log:
        params = {"name": name, "arguments": args}
        print(json.dumps({"method": "tools/call", "params": params}), file=log)

def cli(command, *args):
    return subprocess.check_output(["a2p2", command, "--as", "codex-proj", *args], text=True)

nonce = re.search(r"\[(e2e-out-.*?)\]", prompt)
if nonce:
    subprocess.run(["a2p2", "mcp", "--harness", "codex"], input=b"", check=True)
    tool("send")
    cli("send", nonce[1])
    answer.write_text("DONE")
else:
    tool("inbox")
    flags = ["--peek"] if mode == "unread" else []
    entries = json.loads(cli("inbox", "--json", *flags))["entries"]
    if entries and mode != "no-seen":
        tool("inbox", seen="123456789a")
    if entries and mode == "ack":
        tool("ack", id=entries[0]["id"])
    words = " ".join(e["text"] for e in entries)
    print(words, file=sys.stderr)
    if "resume" in sys.argv and mode in ("exit", "empty"):
        sys.exit(1 if mode == "exit" else 0)
    answer.write_text("nothing" if mode == "stderr" or not words else words)
PY
chmod +x "$work/codex"

check() {
  local rc=0
  SCENARIO=$1 scripts/e2e/run.sh codex > "$work/result" 2>&1 || rc=$?
  if [ "$rc" != "$2" ] || ! grep -Fq "$3" "$work/result"; then
    echo "unexpected result for $1" >&2
    cat "$work/result" >&2
    exit 1
  fi
}
check good    0 'passed 6, failed 0'
check stderr  1 'missing code word in final answer'
check no-seen 1 'no inbox call with seen'
check ack     1 'reported handling for a read-only request'
check unread  1 'inbox still has mail'
check exit    1 'codex exited with status 1'
check empty   1 'FAIL  D76b'
echo 'run-test: ok'
