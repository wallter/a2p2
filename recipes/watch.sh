#!/bin/sh
# One watcher per mailbox and filter set. The adapter takes one argument
# and exits 0 once the harness accepts it. See docs/HARNESSES.md.
set -eu
if [ "$#" -lt 2 ]; then
  echo "usage: watch.sh LABEL ADAPTER [--room ROOM] [--from LABEL] [--first WORD] [--wait SECONDS]" >&2
  exit 2
fi
label=$1
adapter=$2
shift 2
check_filters() {
  while [ "$#" -gt 0 ]; do
    case "$1" in
      --room=?*|--from=?*|--first=?*|--wait=?*) shift ;;
      --room|--from|--first|--wait)
        case "${2-}" in ''|--*) return 1 ;; esac
        shift 2 ;;
      *) return 1 ;;
    esac
  done
}
check_filters "$@" || { echo "Expected filter and value pairs." >&2; exit 2; }
[ -x "$adapter" ] && [ -f "$adapter" ] || {
  echo "watch.sh: give the path to an executable adapter" >&2
  exit 2
}
case "$adapter" in */*) ;; *) adapter=./$adapter ;; esac

# Waiting on a child lets a service manager stop the watcher promptly
# even during a twelve-hour wait. Keep stdout separate from diagnostics.
tmp=$(mktemp -d)
child=
cleanup() {
  if [ -n "$child" ]; then
    kill "$child" 2>/dev/null || :
    wait "$child" 2>/dev/null || :
  fi
  rm -rf "$tmp"
}
trap cleanup 0
trap 'exit 0' HUP INT TERM
run() {
  "$@" </dev/null &
  child=$!
  status=0
  wait "$child" || status=$?
  child=
  return "$status"
}

prompt='[a2p2] Check inbox. Confirm reviewed pages. Resume quietly.'
printf '%s\n' "$prompt" > "$tmp/expected"
while :; do
  if run a2p2 wait --as "$label" --notify "$@" > "$tmp/output"; then
    if ! cmp -s "$tmp/expected" "$tmp/output"; then
      echo "Unexpected wait output. Check the inbox and the a2p2 version." >&2
      exit 1
    fi
  else
    rc=$?
    [ "$rc" = 3 ] && continue
    exit "$rc"
  fi
  attempts=0
  until run "$adapter" "$prompt"; do
    attempts=$((attempts + 1))
    if [ "$attempts" -ge 5 ]; then
      echo "Wake undelivered. Check the inbox on recovery." >&2
      exit 1
    fi
    echo "Wake pending. Retrying delivery." >&2
    run sleep 5
  done
done
