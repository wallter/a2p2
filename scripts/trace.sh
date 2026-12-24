#!/usr/bin/env bash
# Check docs/TRACE.md against docs/REQUIREMENTS.md and the test suite.
# Fails if a requirement has no row, a row has no requirement, a named test
# does not exist, a row names more than three tests, or a row says "met" without naming a test of the built code
# (tests under internal/model check the rules, not the daemon). The limits of
# REQUIREMENTS section 6 and the table under them must match one to one, and
# the constants and tests the table names must exist.
set -euo pipefail
cd "$(dirname "$0")/.."
req=$(grep -oE '^- \*\*[A-Z][0-9]+ ' docs/REQUIREMENTS.md | grep -oE '[A-Z][0-9]+' | grep -v '^P' | sort -u)
rows=$(grep -oE '^\| [A-Z][0-9]+ \|' docs/TRACE.md | grep -oE '[A-Z][0-9]+' | sort)
fail=0
dup=$(printf '%s\n' "$rows" | uniq -d)
[ -z "$dup" ] || { echo "trace: more than one row for: $dup" | tr '\n' ' '; echo; fail=1; }
missing=$(comm -23 <(printf '%s\n' "$req") <(printf '%s\n' "$rows" | sort -u))
[ -z "$missing" ] || { echo "trace: requirement without a row: $missing" | tr '\n' ' '; echo; fail=1; }
extra=$(comm -13 <(printf '%s\n' "$req") <(printf '%s\n' "$rows" | sort -u))
[ -z "$extra" ] || { echo "trace: row without a requirement: $extra" | tr '\n' ' '; echo; fail=1; }
tests=$(grep -rhoE '^func (Test|Fuzz|Benchmark)[A-Za-z0-9_]+' --include='*_test.go' cmd internal scripts | awk '{print $2}' | sort -u)
# Tests in internal/model show a rule is sound, not that the daemon follows it.
built=$(grep -rhoE '^func (Test|Fuzz)[A-Za-z0-9_]+' --include='*_test.go' --exclude-dir=model cmd internal | awk '{print $2}' | sort -u)
while IFS= read -r line; do
  id=$(printf '%s' "$line" | awk -F'|' '{gsub(/ /,"",$2); print $2}')
  status=$(printf '%s' "$line" | awk -F'|' '{gsub(/^ +| +$/,"",$3); print $3}')
  named=$(printf '%s' "$line" | grep -oE '`(Test|Fuzz|Benchmark)[A-Za-z0-9_]+`' | tr -d '`' || true)
  for t in $named; do
    grep -qx -- "$t" <<< "$tests" || { echo "trace: $id names $t, which does not exist"; fail=1; }
  done
  count=$(printf '%s' "$named" | grep -c . || true)
  [ "$count" -le 3 ] || { echo "trace: $id names $count tests; keep the three most telling"; fail=1; }
  if [ "$status" = met ]; then
    ok=0
    for t in $named; do grep -qx -- "$t" <<< "$built" && ok=1; done
    [ "$ok" = 1 ] || { echo "trace: $id is 'met' without a test of the built code (model tests do not count)"; fail=1; }
  fi
  case "$status" in met|partly|untested|"not yet") ;; *) echo "trace: $id has unknown status '$status'"; fail=1 ;; esac
done < <(grep -E '^\| [A-Z][0-9]+ \|' docs/TRACE.md)
test_refs=$(grep -noE '`(Test|Fuzz|Benchmark)[A-Z][A-Za-z0-9_]*`' docs/TESTING.md) || {
  rc=$?
  [ "$rc" -eq 1 ] || exit "$rc"
}
while IFS=: read -r lineno tok; do
  [ -n "$tok" ] || continue
  t=${tok//\`/}
  grep -qx -- "$t" <<< "$tests" || { echo "trace: docs/TESTING.md:$lineno names $t, which does not exist"; fail=1; }
done <<< "$test_refs"
section=$(sed -n '/^## 6\./,/^## 7\./p' docs/REQUIREMENTS.md)
titles=$(awk '/^- \*\*/ {t=substr($0,5); open=1}
  open && !/^- \*\*/ {l=$0; sub(/^ +/,"",l); t=t " " l}
  open && index(t,"**") {sub(/\*\*.*/,"",t); gsub(/  +/," ",t); print t; open=0}' <<< "$section")
limits=$(grep '^| ' <<< "$section" | grep -v '^| Limit |')
while IFS= read -r title; do
  n=0
  while IFS='|' read -r _ name _; do
    name=${name# }; [[ "$title" == "${name% }"* ]] && n=$((n + 1))
  done <<< "$limits"
  [ "$n" = 1 ] || { echo "trace: the limit '$title' has $n rows in the table"; fail=1; }
done <<< "$titles"
[ "$(grep -c . <<< "$limits")" = "$(grep -c . <<< "$titles")" ] || { echo "trace: a row of the limits table names no limit"; fail=1; }
while IFS='|' read -r _ name consts proof _; do
  for c in $(grep -oE '[A-Za-z][A-Za-z0-9_]*' <<< "$consts" || true); do
    grep -rqw --include='*.go' --exclude='*_test.go' -- "$c" internal || { echo "trace: limit$name names $c, which does not exist"; fail=1; }
  done
  named=$(grep -oE '(Test|Fuzz)[A-Za-z0-9_]+' <<< "$proof" || true)
  [ -n "$named" ] || [[ "$proof" == *"no test"* ]] || { echo "trace: limit$name names no test and does not say 'no test'"; fail=1; }
  for t in $named; do
    grep -qx -- "$t" <<< "$tests" || { echo "trace: limit$name names $t, which does not exist"; fail=1; }
  done
done <<< "$limits"
[ "$fail" = 0 ] || exit 1
total=$(printf '%s\n' "$rows" | wc -l | tr -d ' ')
printf 'trace: %s requirements;' "$total"
for s in met partly untested "not yet"; do
  n=$(grep -E '^\| [A-Z][0-9]+ \|' docs/TRACE.md | awk -F'|' -v s="$s" '{gsub(/^ +| +$/,"",$3); if ($3==s) n++} END{print n+0}')
  printf ' %s %s;' "$n" "$s"
done
echo
