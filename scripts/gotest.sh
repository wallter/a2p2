#!/usr/bin/env bash
# Run the Go test suite once (docs/TESTING.md, "How make check and make test run").
#
#   scripts/gotest.sh           run every test once under -race
#   RACE=0 scripts/gotest.sh    run without the race detector (make quick)
#   PKGS=./internal/node ...    run a subset of packages
#
# Under -race, third-party modernc.org packages are compiled with -d=checkptr=0
# because their generated C-to-Go unsafe.Pointer arithmetic accounts for ~35-40%
# of race-test CPU. All a2p2 packages keep full -race and default checkptr=1.
#
# Environment: GO (go), PKGS (./...), RACE (1; 0 leaves the race detector out).
set -euo pipefail
cd "$(dirname "$0")/.."
GO=${GO:-go}
PKGS=${PKGS:-./...}
TIMEOUT=30m

args=(-count=1 -timeout "$TIMEOUT")
if [ "${RACE:-1}" != 0 ]; then
  args=(-race "-gcflags=modernc.org/...=-d=checkptr=0" "${args[@]}")
fi

exec $GO test "${args[@]}" $PKGS
