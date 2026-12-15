#!/usr/bin/env bash
# Tests of scripts/gate.sh's budgets (make pipeline-test, in make check):
# a step past its budget fails even if it exits 0 or prints a skip line,
# a child left behind by a step that ends on TERM is killed, a step within
# its budget passes, and a gate without budgets keeps its old output.
set -u
cd "$(dirname "$0")/.."
tmp=$(mktemp -d "${TMPDIR:-/tmp}/a2p2gatetest.XXXXXX") || exit 2
trap 'rm -rf "$tmp"' EXIT
fail=0
bad() { echo "gate-test: FAIL: $*"; fail=1; }

# 1. Over budget: fails, whatever the exit status and log say. The step
#    leaves a child that ignores nothing and outlives its shell.
out=$(scripts/gate.sh -l "$tmp/1" \
  quick/30='echo fine' \
  slow/2='trap "echo gate: skip: pretend; exit 0" TERM; sleep 300 & echo $! > '"$tmp"'/child; while :; do sleep 1; done' \
  2>&1); rc=$?
[ "$rc" = 1 ] || bad "a gate with a step over budget exited $rc, not 1"
echo "$out" | grep -q '^ok    quick' || bad "the step within its budget did not pass: $out"
echo "$out" | grep -q '^FAIL  slow .*over its budget of 2s' || bad "the step over budget was not failed as such: $out"
echo "$out" | grep -q '^skip' && bad "a step over budget was reported as skipped"
sleep 1
child=$(cat "$tmp/child" 2>/dev/null)
if [ -n "$child" ] && kill -0 "$child" 2>/dev/null; then
  bad "the child of the step over budget is still running"; kill "$child"
fi

# 2. Over budget, the step's shell ends at once on TERM, and a child
#    with its own TERM handler needs 3 s to clean up: it gets that time
#    (within the 30 s grace) and the step still fails.
out=$(scripts/gate.sh -l "$tmp/2" \
  tidy/2='sh -c "trap \"sleep 3; touch '"$tmp"'/cleaned; exit 0\" TERM; while :; do sleep 1; done" & wait' \
  2>&1); rc=$?
[ "$rc" = 1 ] || bad "a step over budget whose child cleans up gave exit $rc"
[ -f "$tmp/cleaned" ] || bad "the child of a step over budget was killed before it had cleaned up"

# 3. No budgets: the steps pass and fail as before.
out=$(scripts/gate.sh a='true' b='exit 3' 2>&1); rc=$?
[ "$rc" = 1 ] || bad "a failing step gave exit $rc"
echo "$out" | grep -q '^FAIL  b .*(exit 3)' || bad "a failing step was not named: $out"
echo "$out" | grep -q '^ok    a' || bad "a passing step was not ok: $out"

# 4. Exercise the real recursive make calls without running the suite
# again. Local settings may narrow a targeted run, never the full gate.
mkdir "$tmp/scripts" || exit 2
cp Makefile "$tmp/" && cp scripts/gate.sh "$tmp/scripts/" || exit 2
cat > "$tmp/scripts/gotest.sh" <<'EOF'
#!/bin/sh
printf '%s %s\n' "$RACE" "$PKGS" > observed
EOF
chmod +x "$tmp/scripts/gotest.sh"
check_run() {
  rm -f "$tmp/observed"
  MAKEFLAGS= RACE=0 PKGS=./internal/web "${MAKE:-make}" -s -C "$tmp" CHECK_STEPS=test "$1" >/dev/null &&
    [ "$(cat "$tmp/observed")" = "$2" ] || bad "$1: expected RACE and PKGS of $2"
}
check_run check '1 ./...'
check_run test-timings '1 ./...'
check_run test '1 ./internal/web'
check_run quick '0 ./internal/web'

[ "$fail" = 0 ] && echo "gate-test: ok"
exit "$fail"
