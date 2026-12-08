#!/usr/bin/env bash
# Run the steps of a gate at the same time, each to its own log.
#
#   scripts/gate.sh [-l DIR] NAME[/SECONDS]=COMMAND ...
#
# Prints one line per step as it ends, with its time; then the full log of
# every step that failed, and a last line naming every failed step. Exits 0
# only if every step exited 0. With -l the logs are kept in DIR; otherwise
# they go to a temporary directory that is removed at the end.
#
# A step given as NAME/SECONDS has a budget: past it the step's process
# group is sent TERM and, 30 seconds later, KILL (also when its first
# process has ended by then), and it fails as "over budget". Only when some
# step has a budget does each step get its own process group; otherwise
# the steps stay in this script's group, so a gate run as a step of
# another gate is signalled with it.
set -u
logdir=""
if [ "${1:-}" = -l ]; then logdir=$2; shift 2; fi
[ "$#" -gt 0 ] || { echo "usage: gate.sh [-l DIR] NAME=COMMAND ..." >&2; exit 2; }
own=0
if [ -z "$logdir" ]; then logdir=$(mktemp -d "${TMPDIR:-/tmp}/a2p2gate.XXXXXX") || exit 2; own=1; fi
mkdir -p "$logdir" || exit 2

names=(); pids=(); done_=(); budgets=(); over=()
t0=$(date +%s)
groups=0
for arg in "$@"; do
  n=${arg%%=*}; case $n in */*) groups=1 ;; esac
done
[ "$groups" = 1 ] && set -m  # each step its own process group
for arg in "$@"; do
  name=${arg%%=*}; cmd=${arg#*=}
  budget=0
  case $name in */*) budget=${name#*/}; name=${name%%/*} ;; esac
  ( sh -c "$cmd" > "$logdir/$name.log" 2>&1 ) &
  names+=("$name"); pids+=($!); done_+=(0); budgets+=("$budget"); over+=(0)
done
set +m  # the groups are made; no job notices from here on
stop() {
  # Ctrl-C or a TERM to this script is passed on to every step (its group
  # when steps have their own).
  for p in "${pids[@]}"; do
    if [ "$groups" = 1 ]; then kill -TERM -- "-$p" 2>/dev/null; else kill -TERM "$p" 2>/dev/null; fi
  done
  echo "gate: interrupted"; exit 130
}
trap stop INT TERM

failed=""; skipped=""; left=${#pids[@]}
while [ "$left" -gt 0 ]; do
  for i in "${!pids[@]}"; do
    [ "${done_[$i]}" = 0 ] || continue
    if kill -0 "${pids[$i]}" 2>/dev/null; then
      el=$(( $(date +%s) - t0 ))
      b=${budgets[$i]}
      if [ "$b" -gt 0 ] && [ "$el" -ge "$b" ] && [ "${over[$i]}" = 0 ]; then
        over[$i]=$el
        echo "gate: ${names[$i]} is over its budget of ${b}s: stopping it" >> "$logdir/${names[$i]}.log"
        kill -TERM -- "-${pids[$i]}" 2>/dev/null
      elif [ "${over[$i]}" != 0 ] && [ "$el" -ge $(( over[$i] + 30 )) ]; then
        kill -KILL -- "-${pids[$i]}" 2>/dev/null
      fi
      continue
    fi
    wait "${pids[$i]}" 2>/dev/null; rc=$?
    # A step stopped for its budget may leave processes of its group
    # behind once its first process ended (a chaos run removing its
    # containers): they get the rest of the 30 s grace, then KILL.
    if [ "${over[$i]}" != 0 ]; then
      while kill -0 -- "-${pids[$i]}" 2>/dev/null && [ $(( $(date +%s) - t0 )) -lt $(( over[$i] + 30 )) ]; do
        sleep 1
      done
      kill -KILL -- "-${pids[$i]}" 2>/dev/null
    fi
    done_[$i]=1; left=$((left - 1))
    secs=$(( $(date +%s) - t0 ))
    if [ "${over[$i]}" != 0 ]; then
      printf 'FAIL  %-12s %4ss  (over its budget of %ss)\n' "${names[$i]}" "$secs" "${budgets[$i]}"
      failed="$failed ${names[$i]}"
    elif [ "$rc" = 0 ] && grep -q '^gate: skip: ' "$logdir/${names[$i]}.log"; then
      # A step that could not run prints "gate: skip: REASON" on a line of its
      # own, anywhere in its log (make echoes its recipe first). Only that
      # line counts, and only with exit 0: a failure is a failure.
      printf 'skip  %-12s %4ss  (%s)\n' "${names[$i]}" "$secs" "$(grep -m1 '^gate: skip: ' "$logdir/${names[$i]}.log" | sed 's/^gate: skip: //')"
      skipped="$skipped ${names[$i]}"
    elif [ "$rc" = 0 ]; then
      printf 'ok    %-12s %4ss\n' "${names[$i]}" "$secs"
    else
      printf 'FAIL  %-12s %4ss  (exit %s)\n' "${names[$i]}" "$secs" "$rc"
      failed="$failed ${names[$i]}"
    fi
  done
  [ "$left" -gt 0 ] && sleep 1
done

for n in $failed; do
  echo; echo "=== $n (full log: $logdir/$n.log)"; cat "$logdir/$n.log"
done
total=$(( $(date +%s) - t0 ))
if [ -n "$failed" ]; then
  echo; echo "gate: FAILED after ${total}s:$failed"
  exit 1
fi
[ "$own" = 1 ] && rm -rf "$logdir"
if [ -n "$skipped" ]; then
  set -- $skipped
  echo "gate: $(( ${#names[@]} - $# )) of ${#names[@]} steps passed, $# skipped ($(echo $skipped | sed 's/^ //; s/ /, /g')) in ${total}s"
else
  echo "gate: all $# steps passed in ${total}s"
fi
