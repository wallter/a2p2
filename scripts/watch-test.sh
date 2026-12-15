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
  a2p2 status --agent reader > "$scratch/status" &&
    grep -q 'a2p2 wait filtered' "$scratch/status"
}
for _ in {1..100}; do
  listening && break
  sleep 0.05
done
listening
stop_watcher() {
  kill "-$1" "$watcher"
  for _ in {1..100}; do
    if ! kill -0 "$watcher" 2>/dev/null; then
      wait "$watcher"
      watcher=
      return
    fi
    sleep 0.05
  done
  echo "watch-test: watcher did not exit on $1" >&2
  return 1
}
stop_watcher HUP
a2p2 send --as writer --room local --to reader 'ready to review' >/dev/null
recipes/watch.sh reader "$scratch/my adapter" --room local --first ready &
watcher=$!
for _ in {1..100}; do
  [ -s "$scratch/child" ] && break
  sleep 0.05
done
child=$(cat "$scratch/child")
stop_watcher TERM
if kill -0 "$child" 2>/dev/null; then
  echo "watch-test: adapter left behind" >&2
  exit 1
fi
a2p2 wait --as reader --room local --first ready --wait 2 > "$scratch/report"
grep -q 'ready to review' "$scratch/report"
echo 'watch-test: ok'
