#!/usr/bin/env bash
# Run the Go test suite once (docs/TESTING.md, "How make check and make test run").
#
#   scripts/gotest.sh           run every test once under -race
#   RACE=0 scripts/gotest.sh    run without the race detector
#   PKGS=./internal/node ...    run a subset of packages
#
# Under -race, third-party modernc.org packages are compiled with -d=checkptr=0,
# and the translated C runtime/engine packages (modernc.org/libc and
# modernc.org/sqlite/lib) omit -race instrumentation because their C-to-Go code
# operates on C mmap memory and accounts for ~25% of race-test wall time. The
# Go driver (modernc.org/sqlite) and all a2p2 packages keep full -race and
# default checkptr=1.
#
# The variables of an agent session and of the person's a2p2 are unset first
# (cleanenv.sh), so the tests give the same answer for everybody.
#
# Environment: RUN and SKIP (go test -run and -skip; none), GO (go), PKGS (./...), RACE (1; 0 leaves the race detector out).
set -euo pipefail
cd "$(dirname "$0")/.."
. scripts/cleanenv.sh
GO=${GO:-go}
PKGS=${PKGS:-./...}
TIMEOUT=10m # of a package; below the budget of the gate, so that a test that hangs is named

args=(-count=1 -timeout "$TIMEOUT")
[ -z "${RUN:-}" ] || args+=(-run "$RUN")
[ -z "${SKIP:-}" ] || args+=(-skip "$SKIP")
if [ "${RACE:-1}" != 0 ]; then
  args=(
    -race
    "-gcflags=modernc.org/...=-d=checkptr=0"
    "-gcflags=modernc.org/libc=-race=false"
    "-gcflags=modernc.org/sqlite/lib=-race=false"
    "${args[@]}"
  )
fi

exec $GO test "${args[@]}" $PKGS
