#!/usr/bin/env bash
# Exercise the watcher offline with a fake CLI and a failing adapter.
set -euo pipefail
cd "$(dirname "$0")/.."
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
export scratch PATH="$scratch:$PATH"
# The fixed line must agree with the one the CLI actually prints.
sed -n 's/^const WakePrompt = "\(.*\)"$/\1/p' internal/harness/hook.go > "$scratch/prompt"
test -s "$scratch/prompt"
cat > "$scratch/a2p2" <<'STUB'
#!/bin/sh
[ "$*" = "wait --as reader --notify --room local --first ready" ] || exit 9
echo wait >> "$scratch/events"
case "$scenario:$(grep -c wait "$scratch/events")" in
  stop:1) echo "$$" > "$scratch/child"; exec /bin/sleep 15 ;;
  retry:1) exit 3 ;;
  retry:3) exit 2 ;;
  unexpected:1) echo 'a peer message' ;;
  retry:2|fail:1) cat "$scratch/prompt" ;;
  *) exit 9 ;;
esac
STUB
cat > "$scratch/my adapter" <<'STUB'
#!/bin/sh
[ "$#" = 1 ] && [ "$1" = "$(cat "$scratch/prompt")" ] || exit 9
echo signal >> "$scratch/events"
[ "$scenario" = retry ] && [ "$(grep -c signal "$scratch/events")" = 2 ]
STUB
printf '#!/bin/sh\nexit 0\n' > "$scratch/sleep"
chmod +x "$scratch/a2p2" "$scratch/my adapter" "$scratch/sleep"
check() {
  : > "$scratch/events"
  rc=0
  scenario=$1 recipes/watch.sh reader "$scratch/my adapter" --room local --first ready \
    > "$scratch/out" 2> "$scratch/err" || rc=$?
  [ "$rc" = "$2" ] && [ ! -s "$scratch/out" ] && [ "$(paste -sd ' ' "$scratch/events")" = "$3" ] || {
    echo "watch-test: $1 failed with exit $rc" >&2
    cat "$scratch/events" "$scratch/err" >&2
    exit 1
  }
}
check retry 2 'wait wait signal signal wait'
check unexpected 1 'wait'
check fail 1 'wait signal signal signal signal signal'
# Stop just the watcher while its long wait is active.
: > "$scratch/events"
mkdir "$scratch/tmp"
scenario=stop TMPDIR="$scratch/tmp" recipes/watch.sh reader "$scratch/my adapter" --room local --first ready &
watcher=$!
for ((i=0; i<100; i++)); do
  [ -s "$scratch/child" ] && break
  /bin/sleep 0.05
done
kill -TERM "$watcher"
wait "$watcher"
child=$(cat "$scratch/child")
if kill -0 "$child" 2>/dev/null || [ -n "$(ls -A "$scratch/tmp")" ]; then
  echo "watch-test: child or temporary files left behind" >&2
  exit 1
fi
echo 'watch-test: ok'
