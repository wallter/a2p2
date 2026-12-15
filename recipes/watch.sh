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
# even during a twelve-hour wait.
child=
cleanup() {
  if [ -n "$child" ]; then
    kill "$child" 2>/dev/null || :
    wait "$child" 2>/dev/null || :
  fi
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

# The CLI commits only after the adapter accepts the prompt. A fresh
# wait after failure can coalesce new mail or skip mail already read.
attempts=0
while :; do
  if run a2p2 wait --as "$label" --notify-to "$adapter" "$@" >/dev/null; then
    attempts=0
    # Wake immediately, then let the harness drain a burst. The next
    # wait reports only the messages that still need attention.
    run sleep 2
    continue
  else
    rc=$?
  fi
  case "$rc" in
    3) attempts=0; continue ;;
    1) attempts=$((attempts + 1)) ;;
    *) exit "$rc" ;;
  esac
  if [ "$attempts" -ge 5 ]; then
    echo "Five consecutive failures. Check the errors above and restart the watcher." >&2
    exit 1
  fi
  echo "Wait or delivery failed. Retrying in five seconds." >&2
  run sleep 5
done
