#!/usr/bin/env bash
# The personal Slack bridge end to end against a real a2p2 daemon (D95):
# builds a2p2 from this repository, starts its daemon in a throwaway home
# under /tmp (loopback only: networking stays off), reserves the relay
# label slack at a pseudo-terminal as the person would (a2p2 relay add
# slack, typing yes), then runs the bridge engine against the fake Slack
# in TestE2EAButtonAnswerReachesTheRealDaemonMarkedRelayedBySlack. Nothing
# leaves the machine; the daemon is stopped and the home removed at exit.
# Usage: bridges/e2e-relay.sh
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/.." && pwd)
command -v python3 >/dev/null 2>&1 || { echo "e2e-relay: python3 is needed" >&2; exit 2; }

unset A2P2_NAME
work=$(mktemp -d /tmp/a2p2e2e.XXXXXX)
home=$work/h
mkdir -m 700 "$home"
bin=$work/a2p2
cleanup() {
  A2P2_HOME=$home "$bin" stop >/dev/null 2>&1 || true
  n=20
  while [ "$n" -gt 0 ] && [ "$(A2P2_HOME=$home "$bin" stop 2>&1)" != "not running" ]; do
    n=$((n - 1)); sleep 0.25
  done
  rm -rf "$work"
}
trap cleanup EXIT

(cd "$root" && go build -o "$bin" ./cmd/a2p2)
export A2P2_HOME=$home
"$bin" status >/dev/null # starts the daemon, networking off
# The person's act: a terminal, outside an agent's shell. This script plays
# the person, so it clears the variables that mark an agent's shell.
env -u CLAUDECODE -u AI_AGENT -u CODEX_THREAD_ID -u CODEX_SANDBOX -u GEMINI_CLI \
  python3 -I "$root/scripts/demo_pty.py" yes "$bin" relay add slack
"$bin" relay list | grep -q '^slack ' || { echo "e2e-relay: slack was not reserved" >&2; exit 1; }

cd "$here"
A2P2_E2E_HOME=$home A2P2_E2E_BIN=$bin go test -race -count=1 \
  -run TestE2EAButtonAnswerReachesTheRealDaemonMarkedRelayedBySlack -v ./internal/bridge
