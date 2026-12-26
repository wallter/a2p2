#!/usr/bin/env bash
# Tests of scripts/gate.sh and its callers (make pipeline-test, in make check):
# a step past its budget fails even if it exits 0 or prints a skip line,
# a child left behind by a step that ends on TERM is killed, an interrupted
# gate leaves nothing, gotest.sh clears the agent variables, a step within
# its budget passes, and a gate without budgets keeps its old output.
set -u
cd "$(dirname "$0")/.."
tmp=$(mktemp -d "${TMPDIR:-/tmp}/a2p2gatetest.XXXXXX") || exit 2
trap 'rm -rf "$tmp"' EXIT
export TMPDIR="$tmp"  # a gate that is killed or fails here leaves its logs in our folder
unset A2P2_GATE A2P2_REQUIRE_OFFLINE  # the gates below are the outermost one, as from a shell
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

# 3a. A step that is a gate passes its skips on, with their reasons.
out=$(scripts/gate.sh a='true' in='scripts/gate.sh b="echo gate: skip: no node" c="echo gate: skip: no strace" d=true' 2>&1); rc=$?
[ "$rc" = 0 ] || bad "a gate with skips in a step exited $rc"
echo "$out" | grep -qE '^skip  in .*\(((b: no node|c: no strace)(; )?){2}\)$' || bad "the skips of an inner gate are not passed on: $out"
echo "$out" | grep -q '^gate: 1 of 2 steps passed, 1 skipped (in)' || bad "the last line hides the skips of an inner gate: $out"
out=$(scripts/gate.sh b='echo gate: skip: no node' 2>&1)
echo "$out" | grep -q '^gate: skip:' && bad "the outermost gate prints a skip line for another: $out"

# 3b. A gate that gets TERM leaves no process of a step, nor of a gate run as
# a step of it, and removes its log folder.
for nested in no yes; do
  step="sleep 300 & echo \$! > $tmp/int.child; wait"
  [ "$nested" = no ] || step="exec scripts/gate.sh inner='$step'"
  rm -rf "$tmp/int.child" "$tmp"/a2p2gate.*  # logs of the failed gates above
  scripts/gate.sh a="$step" >"$tmp/int.out" 2>&1 & gate=$!
  for _ in $(seq 100); do [ -s "$tmp/int.child" ] && break; sleep 0.1; done
  kill -TERM "$gate"; wait "$gate"; rc=$?
  [ "$rc" = 130 ] || bad "nested=$nested: an interrupted gate exited $rc, not 130"
  child=$(cat "$tmp/int.child" 2>/dev/null)
  if [ -z "$child" ]; then bad "nested=$nested: the step never started"
  elif kill -0 "$child" 2>/dev/null; then
    bad "nested=$nested: a process of an interrupted gate still runs"; kill "$child"
  fi
  left=$(find "$tmp" -maxdepth 1 -name 'a2p2gate.*')
  [ -z "$left" ] || { bad "nested=$nested: the log folder stays: $left"; rm -rf "$left"; }
done

# 3c. The Go tests see nothing of an agent session or of the person's own
# a2p2 (every marker of scripts/demo_pty.py among them); test knobs stay.
printf '#!/bin/sh\nenv\n' > "$tmp/fakego"; chmod +x "$tmp/fakego"
markers=$(sed -n '/^AGENT_SHELL_VARS/,/^)/s/^ *"\([A-Z_]*\)".*/\1/p' scripts/demo_pty.py)
[ -n "$markers" ] || bad "no agent markers read from scripts/demo_pty.py"
set --
for v in $markers CLAUDE_PID CODEX_HOME A2P2_HOME A2P2_NAME; do set -- "$@" "$v=leak"; done
out=$(env "$@" A2P2_REQUIRE_NODE=1 GO="$tmp/fakego" scripts/gotest.sh)
leak=$(echo "$out" | grep '=leak$' | tr '\n' ' ')
[ -z "$leak" ] || bad "gotest.sh passes on: $leak"
echo "$out" | grep -q '^A2P2_REQUIRE_NODE=1$' || bad "gotest.sh dropped A2P2_REQUIRE_NODE"

# 4. Exercise the real recursive make calls without running the suite
# again. Local settings may narrow a targeted run, never the full gate.
mkdir "$tmp/scripts" || exit 2
cp Makefile "$tmp/" && cp scripts/cleanenv.sh scripts/gate.sh scripts/heavy.py scripts/prerelease.sh "$tmp/scripts/" || exit 2
cat > "$tmp/scripts/gotest.sh" <<'EOF'
#!/bin/sh
printf '%s %s\n' "$RACE" "$PKGS" > observed
EOF
chmod +x "$tmp/scripts/gotest.sh" "$tmp/scripts/heavy.py" "$tmp/scripts/prerelease.sh"
check_run() {
  rm -f "$tmp/observed"
  HEAVY_LOCK= MAKEFLAGS= RACE=0 PKGS=./internal/web "${MAKE:-make}" -s -C "$tmp" CHECK_STEPS=test "$1" >/dev/null &&
    [ "$(cat "$tmp/observed")" = "$2" ] || bad "$1: expected RACE and PKGS of $2"
}
check_run check '1 ./...'
check_run test '1 ./internal/web'

# 5. FA3: make prerelease refuses -n, -i, -t and -q so an untested commit
# cannot get a passing stamp; normal runs (and -j4) still write the stamp.
pre_repo="$tmp/pre"
mkdir -p "$pre_repo/scripts" || exit 2
cp Makefile .gitignore "$pre_repo/" && cp scripts/cleanenv.sh scripts/gate.sh scripts/heavy.py scripts/prerelease.sh "$pre_repo/scripts/" || exit 2
cp scripts/offline-test.sh "$pre_repo/scripts/" || exit 2
cat > "$pre_repo/scripts/stub.sh" <<'EOF'
#!/bin/sh
exit 0
EOF
chmod +x "$pre_repo/scripts/stub.sh" "$pre_repo/scripts/heavy.py" "$pre_repo/scripts/prerelease.sh"
cat >> "$pre_repo/Makefile" <<'EOF'
public-check check lint vuln check-linux model model-race chaos build browser-test compat:
	@scripts/stub.sh
	@echo "$@ range=$(RANGE) patterns=$$A2P2_REQUIRE_PRIVATE_PATTERNS"
offline-test:
	@if [ -n "$(NO_STRACE)" ]; then PATH=$(NO_STRACE) scripts/offline-test.sh; else echo traced; fi
fuzz-%:
	@scripts/stub.sh
EOF
(
  cd "$pre_repo" && git init -q && git config user.name test && git config user.email test@example.com &&
    git add . && git commit -q -m init
) || exit 2
for flag in -n -t -q; do
  rm -f "$pre_repo/.prerelease/stamp"
  out=$(HEAVY_LOCK= MAKEFLAGS= "${MAKE:-make}" -C "$pre_repo" "$flag" prerelease 2>&1); rc=$?
  [ "$rc" != 0 ] || bad "make $flag prerelease exited 0: $out"
  [ ! -f "$pre_repo/.prerelease/stamp" ] || bad "make $flag prerelease wrote a stamp"
done
rm -f "$pre_repo/.prerelease/stamp"
HEAVY_LOCK= MAKEFLAGS= "${MAKE:-make}" -C "$pre_repo" -i prerelease >/dev/null 2>&1
[ ! -f "$pre_repo/.prerelease/stamp" ] || bad "make -i prerelease wrote a stamp"
rm -f "$pre_repo/.prerelease/stamp"
HEAVY_LOCK= MAKEFLAGS= "${MAKE:-make}" -C "$pre_repo" -j4 prerelease >/dev/null 2>&1
rc=$?
[ "$rc" = 0 ] && [ -f "$pre_repo/.prerelease/stamp" ] || bad "make -j4 prerelease failed to write stamp (rc=$rc)"
# The release gate requires the private patterns file, scans since the last
# tag, and runs the steps check leaves out.
grep -q '^public-check range=release patterns=1$' "$pre_repo/.prerelease/public-check.log" ||
  bad "prerelease public-check: $(cat "$pre_repo/.prerelease/public-check.log")"
for step in compat offline-test model-race; do
  [ -f "$pre_repo/.prerelease/$step.log" ] || bad "prerelease does not run $step"
done

# 5b. On Linux with go.mod's Go, `make check` has already run vet and the
# race tests, so check-linux is skipped; the stamp says which ran.
mkdir "$tmp/fake" || exit 2
printf '#!/bin/sh\necho "$FAKE_OS"\n' > "$tmp/fake/uname"
cat > "$tmp/fake/go" <<EOF
#!/bin/sh
[ "\$*" = "env GOVERSION" ] && { echo "\$FAKE_GO"; exit 0; }
exec "$(command -v go)" "\$@"
EOF
chmod +x "$tmp/fake/uname" "$tmp/fake/go"
printf 'module pre\n\ngo 1.2.3\n' > "$pre_repo/go.mod"
( cd "$pre_repo" && git add go.mod && git commit -q -m gomod ) || exit 2
linux_step() { # linux_step OS GOVERSION FORCE host|docker
  rm -rf "${pre_repo:?}/.prerelease"
  out=$(PATH="$tmp/fake:$PATH" FAKE_OS="$1" FAKE_GO="$2" A2P2_PRERELEASE_LINUX_DOCKER="$3" \
    HEAVY_LOCK= MAKEFLAGS= "${MAKE:-make}" -C "$pre_repo" prerelease 2>&1) || bad "$*: prerelease failed: $out"
  ran=host
  [ ! -f "$pre_repo/.prerelease/check-linux.log" ] || ran=docker
  [ "$ran" = "$4" ] || bad "$*: check-linux ran as $ran"
  grep -q " linux=$4\$" "$pre_repo/.prerelease/stamp" || bad "$*: stamp is $(cat "$pre_repo/.prerelease/stamp")"
}
linux_step Linux go1.2.3 "" host
linux_step Linux go1.2.3 1 docker
linux_step Linux go1.2.2 "" docker
linux_step Darwin go1.2.3 "" docker

# 5c. Without strace there is no stamp on Linux. Elsewhere the stamp says that
# the network calls were not traced.
mkdir "$tmp/bare" && ln -s "$(command -v sh)" "$(command -v dirname)" "$tmp/bare/" || exit 2
offline_step() { # offline_step OS NO_STRACE
  rm -rf "${pre_repo:?}/.prerelease"
  PATH="$tmp/fake:$PATH" FAKE_OS="$1" FAKE_GO=go1.2.3 NO_STRACE="$2" HEAVY_LOCK= MAKEFLAGS= \
    "${MAKE:-make}" -C "$pre_repo" prerelease 2>&1
}
offline_step Linux "" >/dev/null
grep -q ' offline=traced ' "$pre_repo/.prerelease/stamp" || bad "a traced run: $(cat "$pre_repo/.prerelease/stamp")"
out=$(offline_step Linux "$tmp/bare") && bad "prerelease passed on Linux without strace: $out"
echo "$out" | grep -q 'strace is not on PATH and A2P2_REQUIRE_OFFLINE=1' || bad "it does not say what is missing: $out"
[ ! -f "$pre_repo/.prerelease/stamp" ] || bad "a stamp on Linux without strace"
offline_step Darwin "$tmp/bare" >/dev/null || bad "prerelease failed on macOS, which has no strace"
grep -q ' offline=skipped ' "$pre_repo/.prerelease/stamp" || bad "the stamp hides the skip: $(cat "$pre_repo/.prerelease/stamp")"

# 6. FA2: scripts/heavy.py serializes commands behind HEAVY_LOCK, preserves exit
# status, allows nested calls, frees on kill -9, skips when empty or absent default,
# fails with 2 on missing explicit HEAVY_LOCK, and wraps all six heavy targets.
lock="$tmp/heavy.lock"
: > "$lock"
HEAVY_LOCK="$lock" scripts/heavy.py sh -c 'echo start1 >> "'"$tmp"'/order"; sleep 1; echo end1 >> "'"$tmp"'/order"' &
p1=$!
sleep 0.2
HEAVY_LOCK="$lock" scripts/heavy.py sh -c 'echo start2 >> "'"$tmp"'/order"' >/dev/null 2>&1
wait "$p1"
got_order=$(tr '\n' ' ' < "$tmp/order" | sed 's/ $//')
[ "$got_order" = "start1 end1 start2" ] || bad "heavy.py overlapped two runs: $got_order"

HEAVY_LOCK="$lock" scripts/heavy.py sh -c 'exit 7' >/dev/null 2>&1; rc=$?
[ "$rc" = 7 ] || bad "heavy.py exit status was $rc, want 7"

HEAVY_LOCK="$lock" scripts/heavy.py scripts/heavy.py sh -c 'exit 0' >/dev/null 2>&1; rc=$?
[ "$rc" = 0 ] || bad "heavy.py nested call failed with $rc"

HEAVY_LOCK="$lock" scripts/heavy.py sh -c 'echo $$ > "'"$tmp"'/holder.pid"; sleep 30' >/dev/null 2>&1 &
hp=$!
for _ in 1 2 3 4 5 6 7 8 9 10; do [ -s "$tmp/holder.pid" ] && break; sleep 0.1; done
kill -9 "$(cat "$tmp/holder.pid")" 2>/dev/null || true
wait "$hp" 2>/dev/null || true
HEAVY_LOCK="$lock" scripts/heavy.py true >/dev/null 2>&1; rc=$?
[ "$rc" = 0 ] || bad "heavy.py stayed stuck after kill -9 (rc=$rc)"

HEAVY_LOCK="" scripts/heavy.py sh -c 'sleep 1; echo late >> "'"$tmp"'/overlap"' &
ov=$!
sleep 0.2
HEAVY_LOCK="" scripts/heavy.py sh -c 'echo early >> "'"$tmp"'/overlap"'
wait "$ov"
got_ov=$(tr '\n' ' ' < "$tmp/overlap" | sed 's/ $//')
[ "$got_ov" = "early late" ] || bad "empty HEAVY_LOCK did not allow overlap: $got_ov"

out=$(HEAVY_LOCK="$tmp/missing.lock" scripts/heavy.py sh -c 'touch "'"$tmp"'/ran"' 2>&1); rc=$?
[ "$rc" = 2 ] && [ ! -e "$tmp/ran" ] || bad "missing explicit HEAVY_LOCK: rc=$rc ran=$(ls "$tmp/ran" 2>/dev/null)"

empty_home="$tmp/empty-home"
mkdir "$empty_home" || exit 2
env -u HEAVY_LOCK -u HEAVY_HELD HOME="$empty_home" scripts/heavy.py true >/dev/null 2>&1; rc=$?
[ "$rc" = 0 ] && [ ! -e "$empty_home/.heavy.lock" ] || bad "absent default lock created a file or failed (rc=$rc)"

for target in check check-linux prerelease chaos; do
  awk -v t="$target:" '$1 == t {found=1; next} found && /^\t/ {print; next} found {exit}' Makefile |
    grep -q 'scripts/heavy\.py' || bad "Makefile target $target does not call scripts/heavy.py"
done

[ "$fail" = 0 ] && echo "gate-test: ok"
exit "$fail"
