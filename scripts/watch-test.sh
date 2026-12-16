#!/usr/bin/env bash
# Test wrapper arguments, then exercise cancellation with an isolated daemon.
set -euo pipefail
cd "$(dirname "$0")/.."
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
export scratch PATH="$scratch:$PATH"
cat > "$scratch/a2p2" <<'STUB'
#!/bin/sh
printf '%s\n' "$@" > "$scratch/events"
exit 2
STUB
touch "$scratch/my adapter"
chmod +x "$scratch/a2p2" "$scratch/my adapter"
printf '%s\n' wait --as reader --notify-to "$scratch/my adapter" --watch --room local --first ready > "$scratch/want"
rc=0
recipes/watch.sh reader "$scratch/my adapter" --room local --first ready || rc=$?
[ "$rc" = 2 ]
diff -u "$scratch/want" "$scratch/events"
# Filter arguments cannot override the chosen adapter or output mode.
for option in --notify-to --notify --json --watch; do
  : > "$scratch/events"
  rc=0
  recipes/watch.sh reader "$scratch/my adapter" "$option" other \
    > "$scratch/out" 2> "$scratch/err" || rc=$?
  [ "$rc" = 2 ] && [ ! -s "$scratch/events" ] || exit 1
done

# The wrapper must forward signals to the actual CLI, including while it
# runs the adapter. Never use an installed daemon or an existing mailbox.
rm "$scratch/a2p2"
go build -o "$scratch/a2p2" ./cmd/a2p2
export A2P2_HOME="$scratch/state"
mkdir -m 700 "$A2P2_HOME"
echo '{"name":"watch-test","ui":"127.0.0.1:0"}' > "$A2P2_HOME/config.json"
cleanup() {
  if [ -n "${watcher:-}" ]; then
    kill -TERM "$watcher" 2>/dev/null || :
  fi
  "$scratch/a2p2" stop >/dev/null 2>&1 || :
  rm -rf "$scratch"
}
trap cleanup EXIT
cat > "$scratch/my adapter" <<'ADAPTER'
#!/bin/sh
echo "$$" > "$scratch/pid" && mv "$scratch/pid" "$scratch/child"
exec sleep 10
ADAPTER
a2p2 inbox --as reader --room local --peek >/dev/null
recipes/watch.sh reader "$scratch/my adapter" --room local --first ready &
watcher=$!
listening() {
  # Read the entire status before matching. An early grep exit can
  # break the CLI's next write and fail this check under pipefail.
  a2p2 status --agent reader --listening > "$scratch/status" &&
    grep -q 'inbox wait open' "$scratch/status"
}
await_listening() {
  for _ in {1..150}; do
    listening && return
    sleep 0.05
  done
  echo "watch-test: no open wait" >&2
  return 1
}
await_listening
# Check scope once. Subsequent readiness checks need no inbox counts.
read -r reader_id _ < "$scratch/status"
[[ "$reader_id" == reader@* ]]
a2p2 status --agent "$reader_id" > "$scratch/status"
grep -q 'a2p2 wait filtered' "$scratch/status"
stop_watcher() {
  local code=0 expected=${2:-0}
  kill "-$1" "$watcher"
  for _ in {1..100}; do
    if ! kill -0 "$watcher" 2>/dev/null; then
      wait "$watcher" || code=$?
      watcher=
      if [ "$code" != "$expected" ]; then
        echo "watch-test: got exit $code after $1, expected $expected" >&2
        return 1
      fi
      return
    fi
    sleep 0.05
  done
  echo "watch-test: watcher did not exit on $1" >&2
  return 1
}
stop_watcher HUP
a2p2 send --as writer --room local --to reader 'ready to review' >/dev/null
recipes/watch.sh reader "$scratch/my adapter" --room local --first ready 2>"$scratch/handoff" &
watcher=$!
for _ in {1..100}; do
  [ -s "$scratch/child" ] && break
  sleep 0.05
done
child=$(cat "$scratch/child")
# Once the adapter starts it may have queued the wake before termination.
stop_watcher TERM 2
grep -q 'prompt may already be queued' "$scratch/handoff"
if kill -0 "$child" 2>/dev/null; then
  echo "watch-test: adapter left behind" >&2
  exit 1
fi
a2p2 wait --as reader --room local --first ready --wait 2 > "$scratch/report"
grep -q 'ready to review' "$scratch/report"
# An accepted batch can stay unread while the daemon restarts. Only a
# change in the matching mail should run this same watcher adapter again.
cat > "$scratch/accept" <<'ADAPTER'
#!/bin/sh
printf '%s\n' "$1" >> "$scratch/prompts"
ADAPTER
chmod +x "$scratch/accept"
recipes/watch.sh reader "$scratch/accept" --room local --first ready &
watcher=$!
a2p2 send --as writer --room local --to reader 'ready for another pass' >/dev/null
await_prompts() {
  for _ in {1..120}; do
    if [ -s "$scratch/prompts" ] && [ "$(wc -l < "$scratch/prompts")" -ge "$1" ]; then
      return
    fi
    sleep 0.05
  done
  echo "watch-test: missing wake $1" >&2
  return 1
}
await_prompts 1
await_listening
a2p2 stop >/dev/null
a2p2 status >/dev/null
await_listening
if [ "$(wc -l < "$scratch/prompts")" -ne 1 ]; then
  echo 'watch-test: restart repeated the accepted wake' >&2
  exit 1
fi
a2p2 send --as writer --room local --to reader 'ready with changes' >/dev/null
await_prompts 2
await_listening
stop_watcher TERM
[ "$(wc -l < "$scratch/prompts")" -eq 2 ]
echo 'watch-test: ok'
