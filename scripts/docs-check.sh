#!/usr/bin/env bash
# Two small checks of the documents (make docs, part of make check):
#
# 1. The install steps of README.md and llms.txt agree where it matters, and
#    install.sh's header and the other pages do not contradict them: the same
#    installer command lines, the same version floor ("a2p2 vX.Y.Z or later"),
#    the same consent sentence, the same harness list, an agent is told never
#    to run `a2p2 join`, nobody says `less install.sh`, and `room invite`
#    (removed; it is `a2p2 invite`) is not written anywhere.
# 2. docs/DECISIONS.md: every decision (a "## Dn." heading in the log, an
#    `<a id="dn">` in the archive) has exactly one row in the index, and
#    every row links to an anchor that exists in the file it names.
#
# Usage: scripts/docs-check.sh
set -euo pipefail
cd "$(dirname "$0")/.."
fail=0
bad() { echo "docs-check: $*" >&2; fail=1; }

# --- 1. install steps -----------------------------------------------------
readme=README.md llms=llms.txt
fetch='curl -fsSL https://raw.githubusercontent.com/wallter/a2p2/main/install.sh -o install.sh'
flat() { tr '\n' ' ' < "$1" | tr -s ' '; }
for f in "$readme" "$llms"; do
  text=$(flat "$f")
  has() { printf '%s' "$text" | grep -qE -- "$1"; }
  has "$(printf '%s' "$fetch" | sed 's/[.]/\\./g')" || bad "$f: the installer download line differs from: $fetch"
  has '(^|[^a-z])sh install\.sh' || bad "$f: no sh install.sh line"
  has 'read it with `cat`|`cat install\.sh`' || bad "$f: does not say to read the installer with cat"
  has 'covers downloading and installing the binary' || bad "$f: the consent sentence (\"covers downloading and installing the binary\") is missing"
  has '[Nn]ever run `a2p2 net on`, `a2p2 join`' || bad "$f: an agent is not told never to run a2p2 net on, a2p2 join or a2p2 confirm"
done
floor() { flat "$1" | { grep -oE 'a2p2 v[0-9]+\.[0-9]+\.[0-9]+`? or later' || true; } | head -n 1 | { grep -oE 'v[0-9]+\.[0-9]+\.[0-9]+' || true; }; }
fr=$(floor "$readme"); fl=$(floor "$llms")
[ -n "$fr" ] && [ "$fr" = "$fl" ] || bad "the version floor differs: README '$fr', llms.txt '$fl'"
harnesses() { flat "$1" | grep -oE '`claude`[^.]*`pi`' | head -n 1 | tr -d '`,()' | tr ' ' '\n' | { grep -E '^(claude|codex|agy|opencode|hermes|pi)$' || true; } | sort | tr '\n' ' '; }
hr=$(harnesses "$readme"); hl=$(harnesses "$llms")
[ -n "$hr" ] && [ "$hr" = "$hl" ] || bad "the harness lists differ: README '$hr', llms.txt '$hl'"
grep -qE '^#.*less install\.sh|less install\.sh' install.sh README.md llms.txt docs/INSTALL.md skills/a2p2/SKILL.md 2>/dev/null \
  && bad "something still says \`less install.sh\`: it waits for a terminal and hangs an agent's shell"
for f in install.sh "$readme" "$llms" docs/INSTALL.md skills/a2p2/SKILL.md; do
  ! grep -qE 'a2p2 room invite' "$f" || bad "$f: says \`a2p2 room invite\`, which is now \`a2p2 invite\`"
done
grep -qF -- '## If you are an AI agent asked to install a2p2' "$readme" || bad "$readme: the heading that llms.txt and the site link to is gone"

# --- 2. the decision index ------------------------------------------------
log=docs/DECISIONS.md arch=docs/DECISIONS-ARCHIVE.md
tmp=$(mktemp -d "${TMPDIR:-/tmp}/a2p2docs.XXXXXX"); trap 'rm -rf "$tmp"' EXIT
# anchors: a2p2 wrote one `<a id="dN"></a>` before each entry
grep -oE '^<a id="d[0-9]+"></a>' "$log" | sed 's/.*id="\(d[0-9]*\)".*/\1/' | sort > "$tmp/log.anchors"
grep -oE '^<a id="d[0-9]+"></a>' "$arch" | sed 's/.*id="\(d[0-9]*\)".*/\1/' | sort > "$tmp/arch.anchors"
# every entry heading
grep -oE '^## D[0-9]+\.' "$log" | sed 's/## D\([0-9]*\)\./d\1/' | sort > "$tmp/log.heads"
grep -oE '^## D[0-9]+\.' "$arch" | sed 's/## D\([0-9]*\)\./d\1/' | sort > "$tmp/arch.heads"
cmp -s "$tmp/log.anchors" "$tmp/log.heads" || bad "$log: the entry headings and the <a id> anchors differ: $(diff "$tmp/log.heads" "$tmp/log.anchors" | tr '\n' ' ')"
cmp -s "$tmp/arch.anchors" "$tmp/arch.heads" || bad "$arch: the entry headings and the <a id> anchors differ: $(diff "$tmp/arch.heads" "$tmp/arch.anchors" | tr '\n' ' ')"
# index rows: | Dn | title | date | status | [here](#dn) or [archive](DECISIONS-ARCHIVE.md#dn) |
grep -E '^\| D[0-9]+ \|' "$log" > "$tmp/rows" || true
: > "$tmp/row.ids"
while IFS= read -r row; do
  id=$(printf '%s' "$row" | sed -n 's/^| \(D[0-9]*\) |.*/\1/p' | tr 'D' 'd')
  echo "$id" >> "$tmp/row.ids"
  link=$(printf '%s' "$row" | grep -oE '\[(here|archive)\]\([^)]*\)' | tail -n 1 || true)
  case "$link" in
    "[here](#$id)") grep -qx "$id" "$tmp/log.anchors" || bad "$log: row $id links here but the log has no entry $id" ;;
    "[archive](DECISIONS-ARCHIVE.md#$id)") grep -qx "$id" "$tmp/arch.anchors" || bad "$log: row $id links to the archive but it has no entry $id" ;;
    *) bad "$log: row $id has a link that is not [here](#$id) or [archive](DECISIONS-ARCHIVE.md#$id): '$link'" ;;
  esac
done < "$tmp/rows"
sort "$tmp/row.ids" > "$tmp/row.sorted"
dups=$(uniq -d "$tmp/row.sorted" | tr '\n' ' ')
[ -z "$dups" ] || bad "$log: more than one index row for: $dups"
dupe=$(sort "$tmp/log.anchors" "$tmp/arch.anchors" | uniq -d | tr '\n' ' ')
[ -z "$dupe" ] || bad "decisions in both the log and the archive: $dupe"
sort -u "$tmp/log.anchors" "$tmp/arch.anchors" > "$tmp/all.anchors"
missing=$(comm -13 "$tmp/row.sorted" "$tmp/all.anchors" | tr '\n' ' ')
[ -z "$missing" ] || bad "$log: entries with no index row: $missing"

if [ "$fail" = 0 ]; then
  echo "docs-check: ok ($(wc -l < "$tmp/row.sorted" | tr -d ' ') decisions indexed; install steps agree)"
fi
exit "$fail"
