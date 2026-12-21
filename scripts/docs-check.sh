#!/usr/bin/env bash
# Four small checks of the documents (make docs, part of make check):
#
# 1. The install steps of README.md, llms.txt and the skill agree where it matters, and
#    install.sh's header and the other pages do not contradict them: the same
#    installer command lines, the same version floor ("a2p2 vX.Y.Z or later"),
#    the same consent sentence, the same harness list, an agent is told never
#    to run `a2p2 join`, nobody says `less install.sh`, and `room invite`
#    (removed; it is `a2p2 invite`) is not written anywhere. The versions
#    docs/INSTALL.md pins are the release README.md links to.
# 2. docs/DECISIONS.md: every decision (a "## Dn." heading in the log, an
#    `<a id="dn">` in the archive) has exactly one row in the index, and
#    every row links to an anchor that exists in the file it names.
# 3. Every relative Markdown link in README.md, AGENTS.md, CONTRIBUTING.md,
#    SECURITY.md, SUPPORT.md, llms.txt and Markdown in docs, recipes and skills
#    (except DECISIONS-ARCHIVE.md) resolves. Each Markdown anchor is a heading or an
#    <a id> there. Links in code spans and fenced blocks are not links.
# 4. No tracked file holds the conflict markers of a merge.
#
# Usage: scripts/docs-check.sh
set -euo pipefail
cd "$(dirname "$0")/.."
fail=0
bad() { echo "docs-check: $*" >&2; fail=1; }

# --- 1. install steps -----------------------------------------------------
readme=README.md llms=llms.txt skill=skills/a2p2/SKILL.md
fetch='curl -fsSL https://raw.githubusercontent.com/wallter/a2p2/main/install.sh -o install.sh'
flat() { tr '\n' ' ' < "$1" | tr -s ' '; }
for f in "$readme" "$llms"; do
  text=$(flat "$f")
  has() { grep -qE -- "$1" <<< "$text"; }
  has "$(printf '%s' "$fetch" | sed 's/[.]/\\./g')" || bad "$f: the installer download line differs from: $fetch"
  has '(^|[^a-z])sh install\.sh' || bad "$f: no sh install.sh line"
  has 'read it with `cat`|read with `cat`|`cat install\.sh`|cat install\.sh' || bad "$f: does not say to read the installer with cat"
done
for f in "$readme" "$llms" "$skill"; do
  text=$(flat "$f")
  has() { grep -qE -- "$1" <<< "$text"; }
  has 'covers downloading and installing the binary' || bad "$f: the consent sentence (\"covers downloading and installing the binary\") is missing"
  has '[Nn]ever run `a2p2 net on`, `a2p2 join`' || bad "$f: an agent is not told never to run a2p2 net on, a2p2 join or a2p2 confirm"
done
has_llms_ptr() { grep -qE 'llms\.txt' "$1"; }
has_llms_ptr "$readme" || bad "$readme: does not point agents to llms.txt"
has_llms_ptr "$skill" || bad "$skill: does not point agents to llms.txt"
floor() { flat "$1" | { grep -oE 'a2p2 v[0-9]+\.[0-9]+\.[0-9]+`? or later' || true; } | head -n 1 | { grep -oE 'v[0-9]+\.[0-9]+\.[0-9]+' || true; }; }
latest=$(grep -oE '^## \[[0-9]+\.[0-9]+\.[0-9]+\]' CHANGELOG.md | head -n 1 | grep -oE '[0-9]+\.[0-9]+\.[0-9]+' || true)
fr=$(floor "$readme"); fl=$(floor "$llms")
[ -n "$fr" ] && [ "$fr" = "$fl" ] || bad "the version floor differs: README '$fr', llms.txt '$fl'"
[ -z "$latest" ] || [ "$fl" = "v$latest" ] || bad "version floor '$fl' lags CHANGELOG.md latest 'v$latest'"
rel=$({ grep -oE 'releases/tag/v[0-9]+\.[0-9]+\.[0-9]+[-+.0-9A-Za-z]*' "$readme" || true; } | head -n 1 | sed 's|.*/||')
pins=$({ grep -oE '(A2P2_VERSION=|wallter/a2p2/)v[0-9]+\.[0-9]+\.[0-9]+[-+.0-9A-Za-z]*' docs/INSTALL.md || true; } | sed 's|.*[=/]||' | sort -u | tr '\n' ' ')
[ -n "$rel" ] && [ "$pins" = "$rel " ] || bad "docs/INSTALL.md pins '${pins% }', README.md links the release '$rel'"
harnesses() { flat "$1" | grep -oE '`claude`[^.]*`pi`' | head -n 1 | tr -d '`,()' | tr ' ' '\n' | { grep -E '^(claude|codex|agy|opencode|hermes|pi)$' || true; } | sort | tr '\n' ' '; }
hr=$(harnesses "$readme"); hl=$(harnesses "$llms"); hs=$(harnesses "$skill")
[ -n "$hr" ] && [ "$hr" = "$hl" ] || bad "the harness lists differ: README '$hr', llms.txt '$hl'"
[ "$hr" = "$hs" ] || bad "$skill: harness list differs from README ('$hs' vs '$hr')"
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

# --- 4. no conflict markers of a merge, in any tracked file -----------------
# A marker line is seven or more < or > alone or before a space (a wider
# conflict-marker-size too); git grep exits 1 when nothing matches, and
# anything above 1 is an error of the check itself.
set +e
marks=$(git grep -nE '^(<{7,}|>{7,})( |$)')
rc=$?
set -e
case $rc in
  0) bad "conflict markers: $marks" ;;
  1) ;;
  *) bad "the conflict-marker check could not run (git grep exit $rc)" ;;
esac

# --- 3. the documents' relative links ---------------------------------------
scan_files=(README.md AGENTS.md CONTRIBUTING.md SECURITY.md SUPPORT.md llms.txt)
while IFS= read -r f; do scan_files+=("$f"); done \
  < <(find docs recipes skills -name '*.md' ! -name 'DECISIONS-ARCHIVE.md' | sort)

# the anchors of one file: heading slugs the way GitHub makes them (lower
# case, punctuation dropped, spaces to hyphens) and <a id> or <a name>
# names, outside fenced code blocks
file_anchors() {
  awk '
    function slug(h,  s) {
      s = tolower(h)
      gsub(/<[^>]*>/, "", s)
      gsub(/[^a-z0-9 \-_]/, "", s)
      gsub(/ /, "-", s)
      return s
    }
    FNR == 1 { infence = 0 }
    /^[ \t]*```/ { infence = !infence; next }
    infence { next }
    /^#+[ \t]/ {
      h = $0
      sub(/^#+[ \t]*/, "", h)
      sub(/[ \t]*#+[ \t]*$/, "", h)
      print slug(h)
      next
    }
    {
      line = $0
      while (match(line, /<a (id|name)="/)) {
        line = substr(line, RSTART + RLENGTH)
        id = line
        sub(/".*/, "", id)
        print id
      }
    }
  ' "$1"
}

# every relative link target of the scanned files
links=$(
  awk '
    FNR == 1 { infence = 0 }
    /^[ \t]*```/ { infence = !infence; next }
    infence { next }
    {
      line = $0
      gsub(/`[^`]*`/, "", line)
      while (match(line, /\]\([^)]*\)/)) {
        print FILENAME "\t" substr(line, RSTART + 2, RLENGTH - 3)
        line = substr(line, RSTART + RLENGTH)
      }
    }
  ' "${scan_files[@]}"
)

nlinks=0
: > "$tmp/anchorlinks"
while IFS=$'\t' read -r src target; do
  [ -n "$target" ] || continue
  case "$target" in
    http://*|https://*|mailto:*|//[!]*) continue ;;
  esac
  path=$target
  anchor=
  case "$target" in
    '#'*) path=; anchor=${target:1} ;;
    *'#'*) path=${target%%'#'*}; anchor=${target#*'#'} ;;
  esac
  file=$src
  if [ -n "$path" ]; then
    file=$(dirname "$src")/$path
  fi
  if [ ! -e "$file" ]; then
    bad "$src: the link ($target) names no file: $file"
    continue
  fi
  [ -n "$anchor" ] || continue
  case "$file" in
    *.md) ;;
    *) continue ;;
  esac
  nlinks=$((nlinks + 1))
  printf '%s\t%s\t%s\t%s\n' "$src" "$target" "$file" "$anchor" >> "$tmp/anchorlinks"
done <<< "$links"

# the anchors the links want, against the files that carry them
cut -f3 "$tmp/anchorlinks" | sort -u > "$tmp/linktargets"
: > "$tmp/anchors"
while IFS= read -r f; do
  file_anchors "$f" | awk -v f="$f" '{print f "\t" $0}' >> "$tmp/anchors"
done < "$tmp/linktargets"
while IFS=$'\t' read -r src target file anchor; do
  grep -qxF -- "$file"$'\t'"$anchor" "$tmp/anchors" \
    || bad "$src: the link ($target) names no heading or <a id> in $file"
done < "$tmp/anchorlinks"

if [ "$fail" = 0 ]; then
  echo "docs-check: ok ($(wc -l < "$tmp/row.sorted" | tr -d ' ') decisions indexed; install steps agree; $nlinks anchors in the docs resolve)"
fi
exit "$fail"
