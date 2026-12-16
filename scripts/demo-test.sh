#!/bin/sh
# Test scripts/demo.sh: two runs at the same time, one plain and one with
# --file and --history. A mixed pair sends files both ways. Each run has its own free
# loopback port and its own throwaway homes.
# Checks the exit status, the lines that show each step worked, that the
# output holds neither this host's name nor this user's home path, and that
# afterwards the folders are gone and the daemons are not alive. Builds its
# own binary, so it can run beside make build and the other tests.
# Usage: [A2P2_TEST_PREVIOUS=/path/to/previous] scripts/demo-test.sh
set -u
caller=$PWD
CDPATH= cd "$(dirname "$0")/.." || exit 2
GO=${GO:-go}
command -v python3 >/dev/null 2>&1 || { echo "demo-test: python3 required"; exit 1; }

work=$(mktemp -d "${TMPDIR:-/tmp}/a2p2-demo-test.XXXXXX") || exit 2
trap 'rm -rf "$work"' EXIT
CGO_ENABLED=0 $GO build -trimpath -ldflags "-X main.version=demo-candidate" -o "$work/a2p2" ./cmd/a2p2 || { echo "demo-test: build failed"; exit 1; }

# With a previous build, reverse the listener and joiner for the second
# exchange. Each CLI must use its own home, including during cleanup.
current=$work/a2p2
previous=${A2P2_TEST_PREVIOUS:-$current}
if [ -n "${A2P2_TEST_PREVIOUS:-}" ]; then
  case $previous in /*) ;; *) previous=$caller/$previous ;; esac
  [ -f "$previous" ] && [ -x "$previous" ] || { echo "demo-test: previous binary is not executable"; exit 1; }
  previous_version=$(A2P2_HOME="$work/version" "$previous" version) || exit 1
  previous_version=${previous_version#a2p2 }
  case "$previous_version" in ''|demo-candidate) echo "demo-test: expected a distinct previous version"; exit 1 ;; esac
else
  previous_version=demo-candidate
fi

# Two free loopback ports, found by the OS.
ports=$(python3 -I -c '
import socket
a, b = socket.socket(), socket.socket()
a.bind(("127.0.0.1", 0)); b.bind(("127.0.0.1", 0))
print(a.getsockname()[1], b.getsockname()[1])') || exit 2
port_a=${ports% *}
port_b=${ports#* }
# Let each walkthrough stop its own daemons before removing the binaries.
p1= p2=
interrupt() {
  trap '' INT TERM
  for pid in "$p1" "$p2"; do
    [ -n "$pid" ] && kill -TERM "$pid" 2>/dev/null
  done
  wait
  exit "$1"
}
trap 'interrupt 130' INT
trap 'interrupt 143' TERM

set --
[ "$previous" = "$current" ] || set -- --file
A2P2_BIN=$previous A2P2_BIN_B=$current A2P2_DEMO_PORT_A=$port_a scripts/demo.sh "$@" > "$work/plain.out" 2>&1 & p1=$!
A2P2_BIN=$current A2P2_BIN_B=$previous A2P2_DEMO_PORT_A=$port_b scripts/demo.sh --file --history > "$work/file.out" 2>&1 & p2=$!
wait "$p1"; rc1=$?; p1=
wait "$p2"; rc2=$?; p2=

fail=0
bad() { echo "FAIL: $*"; fail=1; }
[ "$rc1" = 0 ] || bad "demo.sh exited $rc1"
[ "$rc2" = 0 ] || bad "demo.sh --file --history exited $rc2"

expect() { # expect FILE REGEX WHAT
  grep -Eq "$2" "$work/$1.out" || bad "$1: missing: $3"
}
check_pair() {
  grep -Fxq "alpha: daemon $2" "$work/$1.out" || bad "$1: unexpected listener version"
  grep -Fxq "beta: daemon $3" "$work/$1.out" || bad "$1: unexpected joiner version"
}
check_pair plain "$previous_version" demo-candidate
check_pair file demo-candidate "$previous_version"
for f in plain file; do
  expect $f '^  created "design-review"' "room created"
  expect $f '^  joined room .* as member' "joined"
  expect $f '^      Is the migration finished\?' "message read on beta"
  expect $f '^      Yes, it is finished[.]' "reply read on alpha"
  expect $f '^    by reviewer@[0-9a-f]+ at ' "handled report traced"
  expect $f 'Both daemons are stopped and both folders are removed; nothing is left running' "clean stop"
done
expect plain 'By default, beta sees the new question without the earlier note' "default history"
expect file 'With --history, beta can read the earlier note' "shared history"
expect file 'The bytes fetched on beta are equal to the file sent from alpha' "file bytes equal"
if [ "$previous" = "$current" ]; then
  grep -q 'bytes fetched' "$work/plain.out" && bad "plain run fetched a file"
else
  expect plain 'The bytes fetched on beta are equal to the file sent from alpha' "file bytes equal"
fi

# No real host name or home path.
host=$(hostname 2>/dev/null); short=${host%%.*}
for name in "$host" "$short"; do
  case $name in ''|localhost|?|??|???) continue ;; esac
  grep -Fiq -- "$name" "$work/plain.out" "$work/file.out" && bad "the host name \"$name\" appears in the output"
done
if [ -n "${HOME:-}" ] && [ "$HOME" != / ]; then
  grep -Fq -- "$HOME" "$work/plain.out" "$work/file.out" && bad "the home path appears in the output"
fi

# Nothing left: the folders named in the output, and the daemons whose pids it shows.
folders() { sed -n 's/^[a-z]*: *folder \(\/[^ ]*a2p2demo\.[A-Za-z0-9]*\)$/\1/p' "$@"; }
for f in plain file; do
  for d in $(folders "$work/$f.out"); do
    [ -e "$d" ] && bad "$d still exists"
  done
  for pid in $(grep -Eo '  pid [0-9]+' "$work/$f.out" | grep -Eo '[0-9]+' | sort -u); do
    kill -0 "$pid" 2>/dev/null && bad "pid $pid is still alive ($f)"
  done
done
n=$(folders "$work/plain.out" "$work/file.out" | wc -l)
[ "$n" -eq 4 ] || bad "expected 4 folders in the output, found $n"

if [ "$fail" != 0 ]; then
  echo "--- plain run"; cat "$work/plain.out"; echo "--- file run"; cat "$work/file.out"
  exit 1
fi
echo "demo-test: ok (demo-candidate and $previous_version, both listener roles)"
