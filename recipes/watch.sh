#!/bin/sh
# One watcher per mailbox and filter set. The adapter takes one argument
# and exits 0 on acceptance, 1 to retry, 2 if uncertain. See docs/HARNESSES.md.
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

# Keep the original invocation for existing service definitions.
exec a2p2 wait --as "$label" --notify-to "$adapter" --watch "$@"
