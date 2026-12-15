#!/usr/bin/env bash
# Exercise the watcher offline with a fake CLI and a failing adapter.
set -euo pipefail
cd "$(dirname "$0")/.."
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
export scratch PATH="$scratch:$PATH"
cat > "$scratch/a2p2" <<'STUB'
#!/bin/sh
[ "$#" = 9 ] && [ "$4" = --notify-to ] && [ "$5" = "$scratch/my adapter" ] || exit 9
[ "$*" = "wait --as reader --notify-to $scratch/my adapter --room local --first ready" ] || exit 9
echo wait >> "$scratch/events"
case "$scenario:$(grep -c wait "$scratch/events")" in
  stop:1) echo "$$" > "$scratch/child"; exec /bin/sleep 15 ;;
  retry:1) exit 3 ;;
  retry:4) exit 2 ;;
  old:1) exit 2 ;;
  uncertain:1) "$5" 'fixed prompt' || exit 9; exit 2 ;;
  retry:2|retry:3|fail:*) "$5" 'fixed prompt' || exit 1 ;;
  *) exit 9 ;;
esac
STUB
cat > "$scratch/my adapter" <<'STUB'
#!/bin/sh
[ "$#" = 1 ] && [ "$1" = 'fixed prompt' ] || exit 9
echo signal >> "$scratch/events"
[ "$scenario" = uncertain ] && exit 0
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
check retry 2 'wait wait signal wait signal wait'
check old 2 'wait'
check uncertain 2 'wait signal'
check fail 1 'wait signal wait signal wait signal wait signal wait signal'
# Filter arguments cannot override the chosen adapter or output mode.
for option in --notify-to --notify --json; do
  : > "$scratch/events"
  rc=0
  scenario=old recipes/watch.sh reader "$scratch/my adapter" "$option" other \
    > "$scratch/out" 2> "$scratch/err" || rc=$?
  [ "$rc" = 2 ] && [ ! -s "$scratch/events" ] || exit 1
done
# Stop just the watcher while its long wait is active.
: > "$scratch/events"
scenario=stop recipes/watch.sh reader "$scratch/my adapter" --room local --first ready &
watcher=$!
for ((i=0; i<100; i++)); do
  [ -s "$scratch/child" ] && break
  /bin/sleep 0.05
done
kill -TERM "$watcher"
wait "$watcher"
child=$(cat "$scratch/child")
if kill -0 "$child" 2>/dev/null; then
  echo "watch-test: child left behind" >&2
  exit 1
fi
echo 'watch-test: ok'
