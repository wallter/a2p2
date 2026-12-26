#!/bin/sh
# Test the release checks offline (make release-test, part of make check):
# - scripts/workflows.sh passes on .github/workflows and refuses a tag-pinned
#   action, a checkout that keeps its token, a missing top-level
#   permissions block and a write job that checks out code, and syntax it
#   does not parse;
# - scripts/verify-release.sh, run against a stub gh that serves a fake
#   release from a temporary directory, passes on an honest release and
#   fails when a binary for another system was swapped together with its
#   SHA256SUMS line, or replaced by an attested build of another tag, when
#   SHA256SUMS has an extra, missing, repeated or blank line, or when the
#   release has another asset, or when the notices or the SBOM are missing,
#   empty, unattested, for another tag or without the Go modules, or without
#   the attestation bundle;
# - scripts/licences.sh: the licence type is read from the text (MIT, BSD-2,
#   BSD-3, ISC, Apache-2.0, the SDK's mix, and a GPL text it refuses), and
#   the notices check fails on a stale file;
# - checkbuild accepts the native release build and refuses a wrong target;
# - scripts/sbom.sh on a binary built here: valid SPDX JSON with one
#   package for each module in the binary, each with a purl;
# - a release can be rebuilt: make release leaves the VCS stamp out, and
#   verify-release.sh compares a rebuild of one target from the tag;
# - the publish job's file check in .github/workflows/release.yml, taken
#   out of the file and run on fake dist/ directories.
# Usage: scripts/release-test.sh
set -eu
cd "$(dirname "$0")/.."
repo=$(pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/a2p2-release-test.XXXXXX")
trap 'rm -rf "$work"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
fail=0
ok() { if [ "$2" -eq 0 ]; then :; else echo "FAIL: $1"; fail=1; fi; }
set +e # assertions are collected by ok

# --- workflows.sh -------------------------------------------------------
scripts/workflows.sh > "$work/out" 2>&1; ok "the workflows in the tree pass" $?

sha=11d5960a326750d5838078e36cf38b85af677262
good() { # a workflow in the shape these files use
  cat <<EOF
name: t
on: push
permissions:
  contents: read
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@$sha # v4.4.0
        with:
          persist-credentials: false
      - run: make
  publish:
    needs: build
    permissions:
      contents: write
    steps:
      - uses: actions/download-artifact@$sha # v8.0.2
      - run: gh release create
EOF
}
wf() { # wf NAME: refused unless workflows.sh rejects $work/NAME.yml
  rc=0; scripts/workflows.sh "$work/$1.yml" > "$work/out" 2>&1 || rc=$?
}
good > "$work/good.yml"
wf good; ok "a pinned workflow passes" "$rc"

good | sed "s|actions/checkout@$sha # v4.4.0|actions/checkout@v4|" > "$work/tag.yml"
wf tag; [ "$rc" -ne 0 ] && grep -q "not pinned" "$work/out"; ok "an action named by tag is refused" $?

good | sed "s|actions/checkout@$sha # v4.4.0|actions/checkout@$sha|" > "$work/nocomment.yml"
wf nocomment; [ "$rc" -ne 0 ]; ok "a pin without its tag in a comment is refused" $?

good | sed "s|actions/checkout@$sha # v4.4.0|actions/checkout@11d5960 # v4.4.0|" > "$work/short.yml"
wf short; [ "$rc" -ne 0 ]; ok "a short SHA is refused" $?

good | sed "s|actions/download-artifact@$sha # v8.0.2|actions/download-artifact@main # v8.0.2|" > "$work/branch.yml"
wf branch; [ "$rc" -ne 0 ]; ok "an action named by branch is refused" $?

good | sed '/persist-credentials/d' > "$work/persist.yml"
wf persist; [ "$rc" -ne 0 ] && grep -q "persist-credentials" "$work/out"; ok "a checkout that keeps its token is refused" $?

good | sed '/^permissions:/d; /^  contents: read/d' > "$work/noperm.yml"
wf noperm; [ "$rc" -ne 0 ] && grep -q "no top-level permissions" "$work/out"; ok "a workflow without top-level permissions is refused" $?

good | sed 's/^permissions:$/permissions: write-all/; /^  contents: read/d' > "$work/writeall.yml"
wf writeall; [ "$rc" -ne 0 ]; ok "top-level write-all is refused" $?

good | sed 's/^  contents: read/  contents: write/' > "$work/topwrite.yml"
wf topwrite; [ "$rc" -ne 0 ]; ok "a top-level write scope is refused" $?

good | sed "s|      - uses: actions/download-artifact@$sha # v8.0.2|      - uses: actions/checkout@$sha # v4.4.0\\
        with:\\
          persist-credentials: false|" > "$work/writecode.yml"
wf writecode; [ "$rc" -ne 0 ] && grep -q "holds a write scope and checks out code" "$work/out"; ok "a write job that checks out code is refused" $?

good | sed "s|      - uses: actions/download-artifact@$sha # v8.0.2|      - uses: actions/setup-go@$sha # v5.6.0|" > "$work/writego.yml"
wf writego; [ "$rc" -ne 0 ] && grep -q "sets up Go" "$work/out"; ok "a write job that sets up Go is refused" $?

# A quoted write scope in the job that checks out code.
good | sed "s|^    runs-on: ubuntu-latest|    runs-on: ubuntu-latest\\
    permissions:\\
      contents: 'write'|" > "$work/quoted.yml"
wf quoted; [ "$rc" -ne 0 ] && grep -q "holds a write scope and checks out code" "$work/out"; ok "a quoted write scope is seen" $?

good | sed 's/^  contents: read/  "contents": write/' > "$work/qkey.yml"
wf qkey; [ "$rc" -ne 0 ] && grep -q "quoted key" "$work/out"; ok "a quoted key is refused" $?

good | sed "s|      - uses: actions/checkout@$sha # v4.4.0|      - {uses: actions/checkout@v4}|; /persist-credentials/d; /^        with:/d" > "$work/flow.yml"
wf flow; [ "$rc" -ne 0 ] && grep -q "flow mapping" "$work/out"; ok "a uses in a flow mapping is refused" $?

good | sed 's/^    permissions:$/    permissions: *w/' > "$work/alias.yml"
wf alias; [ "$rc" -ne 0 ] && grep -q "aliases" "$work/out"; ok "an alias is refused" $?

good | sed 's/^  build:/    build:/' > "$work/indent.yml"
wf indent; [ "$rc" -ne 0 ] && grep -q "job name at two spaces" "$work/out"; ok "a job not at two spaces is refused" $?

# The text of a run block is not structure: uses: and { in it are fine.
good | sed "s|      - run: make|      - run: \\|\\
          echo 'uses: actions/checkout@v4' { }\\
          make|" > "$work/block.yml"
wf block; ok "the text of a run block is not read as structure" "$rc"

# A .yaml file in a directory is read too.
mkdir "$work/wfdir"
good > "$work/wfdir/a.yml"
good | sed "s|actions/checkout@$sha # v4.4.0|actions/checkout@v4|" > "$work/wfdir/b.yaml"
rc=0; scripts/workflows.sh "$work/wfdir" > "$work/out" 2>&1 || rc=$?
[ "$rc" -ne 0 ] && grep -q "b.yaml:.*not pinned" "$work/out"; ok "a .yaml workflow is checked" $?

# --- verify-release.sh ----------------------------------------------------
v=v9.9.9
all="a2p2_darwin_amd64 a2p2_darwin_arm64 a2p2_linux_amd64 a2p2_linux_arm64 a2p2_windows_amd64.exe a2p2_windows_arm64.exe"
sum() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum < "$1" | awk '{print $1}'
  else shasum -a 256 < "$1" | awk '{print $1}'; fi
}
# release REL: an honest fake release in $work/REL: every file is a script
# that prints the tag, SHA256SUMS has a line for each, every file is
# "attested" from the tag (a line `<hash> refs/tags/<tag>` in
# REL.attested), and the notes hold the install block.
release() {
  d=$work/$1; rm -rf "$d"; mkdir -p "$d"; : > "$work/$1.attested"
  for b in $all; do
    printf '#!/bin/sh\necho "a2p2 %s"\n# %s\n' "$v" "$b" > "$d/$b"
    printf '%s refs/tags/%s\n' "$(sum "$d/$b")" "$v" >> "$work/$1.attested"
  done
  (cd "$d" && for b in $all; do printf '%s  %s\n' "$(sum "$b")" "$b"; done) > "$d/SHA256SUMS"
  printf '## modernc.org/sqlite v1.0.0\n' > "$d/THIRD_PARTY_NOTICES.md"
  printf '{"spdxVersion": "SPDX-2.3", "documentNamespace": "https://example/releases/%s/sbom-x", "packages": [\n"pkg:golang/github.com/wallter/a2p2@%s", "pkg:golang/golang.org/x/sys@v1.0.0", "pkg:golang/modernc.org/sqlite@v1.0.0"]}\n' "$v" "$v" > "$d/sbom.spdx.json"
  echo bundle > "$d/a2p2.sigstore.json"
  for f in THIRD_PARTY_NOTICES.md sbom.spdx.json SHA256SUMS; do
    printf '%s refs/tags/%s\n' "$(sum "$d/$f")" "$v" >> "$work/$1.attested"
  done
  scripts/release-notes.sh "$v" --install > "$work/$1.notes" || exit 1
}
mkdir "$work/ghbin"
cat > "$work/ghbin/gh" <<'EOF'
#!/bin/sh
# A stub gh serving the fake release in $REL.
case "$1 $2" in
  "run list") echo 42 ;;
  "run watch") ;;
  "repo view") echo owner/a2p2 ;;
  "release view")
    case "$*" in
      *"--json assets"*) ls "$REL" ;;
      *"--json body"*) cat "$REL.notes" ;;
      *) exit 2 ;;
    esac ;;
  "release download")
    out=""; pat=""; prev=""
    for a; do [ "$prev" = -D ] && out=$a; [ "$prev" = -p ] && pat=$a; prev=$a; done
    [ -n "$out" ] || exit 2
    if [ -n "$pat" ]; then cp "$REL/$pat" "$out"/; else cp "$REL"/* "$out"/; fi ;;
  "attestation verify")
    case "$*" in *"--repo owner/a2p2 --signer-workflow owner/a2p2/.github/workflows/release.yml"*) ;; *) exit 3 ;; esac
    if command -v sha256sum >/dev/null 2>&1; then h=$(sha256sum < "$3"); else h=$(shasum -a 256 < "$3"); fi
    # Like the real gh: without --source-ref any ref is accepted.
    ref=""; prev=""
    for a; do [ "$prev" = --source-ref ] && ref=$a; prev=$a; done
    if [ -n "$ref" ]; then
      grep -qx "${h%% *} $ref" "$REL.attested" || { echo "no attestation for $3 from $ref" >&2; exit 1; }
    else
      grep -q "^${h%% *} " "$REL.attested" || { echo "no attestation for $3" >&2; exit 1; }
    fi ;;
  *) echo "stub gh: unexpected: $*" >&2; exit 2 ;;
esac
EOF
chmod +x "$work/ghbin/gh"
# A stub go for verify-release.sh: `go version -m` lists the modules of the
# fake binaries.
cat > "$work/ghbin/go" <<'STUBGO'
#!/bin/sh
[ "$1 $2" = "env GOVERSION" ] && { echo "${STUB_GOVERSION:-go1.0}"; exit; }
[ "$1 $2" = "version -m" ] || exit 2
printf '%s: go1.0\n\tpath\tgithub.com/wallter/a2p2/cmd/a2p2\n\tmod\tgithub.com/wallter/a2p2\tv9.9.9\t\n' "$3"
printf '\tdep\tgolang.org/x/sys\tv1.0.0\th1:x\n\tdep\tmodernc.org/sqlite\tv1.0.0\th1:y\n'
STUBGO
chmod +x "$work/ghbin/go"
# The repository verify-release.sh rebuilds from: its `make release` hands
# out the file of the release named by REL, changed when REBUILD_DIFF is set.
src=$work/srcrepo
mkdir "$src"
printf 'release:\n\tmkdir -p dist; t=$(TARGETS); b=a2p2_$${t%%/*}_$${t#*/}; cp "$$REL/$$b" dist/; [ -z "$$REBUILD_DIFF" ] || echo x >> dist/$$b\n' > "$src/Makefile"
(cd "$src" && git init -q && git add Makefile &&
  git -c user.name=t -c user.email=t@example.com commit -q -m t && git tag "$v")
vr() { # vr REL: run verify-release.sh against $work/REL
  rc=0
  env PATH="$work/ghbin:$PATH" REL="$work/$1" CLONE_FROM="$src" WAIT=0 TMPDIR="$work" \
    "$repo/scripts/verify-release.sh" "$v" > "$work/out" 2>&1 || rc=$?
}

# A release candidate must install itself even when latest differs.
scripts/release-notes.sh v9.9.9-rc.1 --install > "$work/rc.notes" &&
  grep -Fq '/v9.9.9-rc.1/install.sh' "$work/rc.notes" &&
  grep -Fq 'A2P2_VERSION=v9.9.9-rc.1 sh install.sh' "$work/rc.notes"
ok "installer and binary are pinned to the candidate" $?

release wrongnotes
scripts/release-notes.sh v9.9.8 --install > "$work/wrongnotes.notes"
vr wrongnotes
[ "$rc" -ne 0 ] && grep -q 'install block' "$work/out"; ok "instructions for another release are refused" $?

release honest
# Exercise both the generator and verifier with more than a pipe buffer.
mkdir -p "$work/history/scripts"
cp scripts/changelog.sh scripts/release-notes.sh scripts/release-notes-head.md "$work/history/scripts/"
{
  printf '## [9.9.9]\n\nSummary.\n\n### Added\n'
  awk 'BEGIN { for (i=1; i<=4096; i++) print "A change described in a long release history.", i }'
} > "$work/history/CHANGELOG.md"
"$work/history/scripts/release-notes.sh" "$v" > "$work/honest.notes" &&
  grep -q 'history. 4096$' "$work/honest.notes"
ok "long release notes keep the last change" $?
vr honest; ok "an honest release passes" "$rc"
[ "$(grep -c 'matches SHA256SUMS and its attestation' "$work/out")" = 6 ]; ok "all six binaries are checked" $?
grep -q 'is identical to the published file' "$work/out"; ok "the rebuilt binary is compared" $?
REBUILD_DIFF=1 vr honest; [ "$rc" -ne 0 ] && grep -q "differs from the published file" "$work/out"; ok "a rebuild that differs fails" $?
STUB_GOVERSION=go0.9 vr honest; [ "$rc" -eq 0 ] && grep -q "skipped the rebuild" "$work/out"; ok "a missing Go version skips the rebuild" $?

# A binary for a system other than this one is swapped, and its SHA256SUMS
# line with it. Only its missing attestation shows it.
for other in a2p2_windows_arm64.exe a2p2_linux_arm64; do
  case "$(uname -s)/$(uname -m)" in
    Linux/aarch64 | Linux/arm64) [ "$other" != a2p2_linux_arm64 ] || continue ;;
  esac
  release swap
  printf '#!/bin/sh\necho "a2p2 %s"\n# swapped\n' "$v" > "$work/swap/$other"
  (cd "$work/swap" && for b in $all; do printf '%s  %s\n' "$(sum "$b")" "$b"; done) > "$work/swap/SHA256SUMS"
  vr swap
  [ "$rc" -ne 0 ] && grep -q "$other has no valid attestation" "$work/out"; ok "a swapped $other with a matching SHA256SUMS line is refused" $?
done

release nobundle
rm "$work/nobundle/a2p2.sigstore.json"
vr nobundle; [ "$rc" -ne 0 ]; ok "a release without the attestation bundle is refused" $?

release nonotices
rm "$work/nonotices/THIRD_PARTY_NOTICES.md"
vr nonotices; [ "$rc" -ne 0 ]; ok "a release without the notices is refused" $?

release nosbom
rm "$work/nosbom/sbom.spdx.json"
vr nosbom; [ "$rc" -ne 0 ]; ok "a release without the SBOM is refused" $?

release emptysbom
: > "$work/emptysbom/sbom.spdx.json"
vr emptysbom; [ "$rc" -ne 0 ] && grep -q "sbom.spdx.json is empty" "$work/out"; ok "an empty SBOM is refused" $?

release unattested
printf 'changed\n' >> "$work/unattested/sbom.spdx.json"
vr unattested; [ "$rc" -ne 0 ] && grep -q "sbom.spdx.json has no valid attestation" "$work/out"; ok "an SBOM without an attestation is refused" $?

release oldsbom
sed 's|/releases/v9.9.9/|/releases/v9.9.8/|' "$work/oldsbom/sbom.spdx.json" > "$work/oldsbom.s"; mv "$work/oldsbom.s" "$work/oldsbom/sbom.spdx.json"
printf '%s refs/tags/%s\n' "$(sum "$work/oldsbom/sbom.spdx.json")" "$v" >> "$work/oldsbom.attested"
vr oldsbom; [ "$rc" -ne 0 ] && grep -q "does not name $v" "$work/out"; ok "an SBOM for another tag is refused" $?

release nomods
sed 's|pkg:golang/||' "$work/nomods/sbom.spdx.json" > "$work/nomods.s"; mv "$work/nomods.s" "$work/nomods/sbom.spdx.json"
printf '%s refs/tags/%s\n' "$(sum "$work/nomods/sbom.spdx.json")" "$v" >> "$work/nomods.attested"
vr nomods; [ "$rc" -ne 0 ] && grep -q "does not match the modules" "$work/out"; ok "an SBOM without the Go modules is refused" $?

# Attested, names the tag and keeps SQLite, but omits another module.
release omitmod
sed 's|, "pkg:golang/golang.org/x/sys@v1.0.0"||' "$work/omitmod/sbom.spdx.json" > "$work/omitmod.s"; mv "$work/omitmod.s" "$work/omitmod/sbom.spdx.json"
printf '%s refs/tags/%s\n' "$(sum "$work/omitmod/sbom.spdx.json")" "$v" >> "$work/omitmod.attested"
vr omitmod; [ "$rc" -ne 0 ] && grep -q "does not match the modules" "$work/out"; ok "an SBOM that omits a module of the binary is refused" $?

# Not JSON, with every marker string in it.
release badjson
printf 'spdxVersion SPDX-2.3 /releases/%s/ pkg:golang/modernc.org/sqlite@v1.0.0\n' "$v" > "$work/badjson/sbom.spdx.json"
printf '%s refs/tags/%s\n' "$(sum "$work/badjson/sbom.spdx.json")" "$v" >> "$work/badjson.attested"
vr badjson; [ "$rc" -ne 0 ]; ok "an SBOM that is not SPDX JSON is refused" $?

release extra
printf '%s  a2p2_freebsd_amd64\n' "$(sum "$work/extra/a2p2_linux_amd64")" >> "$work/extra/SHA256SUMS"
vr extra; [ "$rc" -ne 0 ]; ok "an extra SHA256SUMS line is refused" $?

release missing
grep -v a2p2_darwin_amd64 "$work/missing/SHA256SUMS" > "$work/missing.s"; mv "$work/missing.s" "$work/missing/SHA256SUMS"
vr missing; [ "$rc" -ne 0 ]; ok "a missing SHA256SUMS line is refused" $?

release wrong
printf 'x\n' >> "$work/wrong/a2p2_darwin_arm64"
vr wrong; [ "$rc" -ne 0 ] && grep -q "checksum of a2p2_darwin_arm64 does not match" "$work/out"; ok "a binary that does not match its line is refused" $?

# A binary for another system replaced by an attested build of an older
# tag, with its SHA256SUMS line: the workflow matches, the tag does not.
release oldtag
printf '#!/bin/sh\necho "a2p2 v9.9.8"\n# old\n' > "$work/oldtag/a2p2_windows_arm64.exe"
printf '%s refs/tags/v9.9.8\n' "$(sum "$work/oldtag/a2p2_windows_arm64.exe")" >> "$work/oldtag.attested"
(cd "$work/oldtag" && for b in $all; do printf '%s  %s\n' "$(sum "$b")" "$b"; done) > "$work/oldtag/SHA256SUMS"
vr oldtag; [ "$rc" -ne 0 ] && grep -q "a2p2_windows_arm64.exe has no valid attestation" "$work/out"; ok "an attested build of another tag is refused" $?

release blank
printf '\n' >> "$work/blank/SHA256SUMS"
vr blank; [ "$rc" -ne 0 ]; ok "a blank SHA256SUMS line is refused" $?

# Six lines, one repeated in place of another binary's. Verify the fixture
# itself so that the missing-line case cannot pass for a duplicate.
duplicate_sum() {
  sums=$work/$1/SHA256SUMS
  awk '$2 != "a2p2_darwin_amd64" {print} $2 == "a2p2_linux_amd64" {print}' "$sums" > "$sums.tmp" &&
    mv "$sums.tmp" "$sums" &&
    awk '$2 == "a2p2_linux_amd64" {n++} END {exit !(NR == 6 && n == 2)}' "$sums"
  ok "$1 has six lines including a duplicate" $?
}
release dup
duplicate_sum dup
vr dup; [ "$rc" -ne 0 ] && grep -q "exactly one line for each" "$work/out"; ok "a repeated SHA256SUMS line in place of another is refused" $?

release more
printf 'x\n' > "$work/more/a2p2_freebsd_amd64"
vr more; [ "$rc" -ne 0 ]; ok "a release with another asset is refused" $?

# --- the publish job's file check in release.yml --------------------------
# The run block of the step that checks dist/, as bash runs it there.
awk '
  /name: the files are the six binaries/ { found = 1; next }
  found && /run: \|/ { inrun = 1; match($0, /^ */); base = RLENGTH; next }
  inrun { match($0, /^ */); if ($0 !~ /^ *$/ && RLENGTH <= base) exit; print substr($0, base + 3) }
' .github/workflows/release.yml > "$work/distcheck.sh"
grep -q 'sha256sum --strict -c SHA256SUMS' "$work/distcheck.sh"; ok "the dist/ check is found in release.yml" $?
dist() { # dist NAME: a dist/ as the build job leaves it, in $work/NAME
  d=$work/$1; rm -rf "$d"; mkdir -p "$d"
  for b in $all; do printf 'binary %s\n' "$b" > "$d/$b"; done
  (cd "$d" && for b in $all; do printf '%s  %s\n' "$(sum "$b")" "$b"; done) > "$d/SHA256SUMS"
  echo notes > "$d/notes.md"
  echo notices > "$d/THIRD_PARTY_NOTICES.md"
  printf '{"spdxVersion": "SPDX-2.3"}\n' > "$d/sbom.spdx.json"
}
dc() { # dc NAME: run the check in $work/NAME
  rc=0; (cd "$work/$1" && bash -eo pipefail "$work/distcheck.sh") > "$work/out" 2>&1 || rc=$?
}
dist dgood; dc dgood; ok "the dist/ check passes the files the build makes" "$rc"
dist ddup
duplicate_sum ddup
dc ddup; [ "$rc" -ne 0 ]; ok "the dist/ check refuses a repeated line that leaves a binary unchecked" $?
dist dblank; printf '\n' >> "$work/dblank/SHA256SUMS"
dc dblank; [ "$rc" -ne 0 ]; ok "the dist/ check refuses a blank line" $?
dist dmore; echo x > "$work/dmore/a2p2_freebsd_amd64"
dc dmore; [ "$rc" -ne 0 ]; ok "the dist/ check refuses another file" $?
dist dswap; echo x >> "$work/dswap/a2p2_linux_arm64"
dc dswap; [ "$rc" -ne 0 ]; ok "the dist/ check refuses a binary that does not match" $?

dist dnonotices; rm "$work/dnonotices/THIRD_PARTY_NOTICES.md"
dc dnonotices; [ "$rc" -ne 0 ]; ok "the dist/ check refuses a missing notices file" $?
dist dnosbom; rm "$work/dnosbom/sbom.spdx.json"
dc dnosbom; [ "$rc" -ne 0 ]; ok "the dist/ check refuses a missing SBOM" $?
dist dbadsbom; echo '{}' > "$work/dbadsbom/sbom.spdx.json"
dc dbadsbom; [ "$rc" -ne 0 ]; ok "the dist/ check refuses an SBOM that is not SPDX" $?

# --- a release can be rebuilt from its tag --------------------------------
# No VCS stamp, so the bytes do not depend on the state of the checkout.
[ "$(make -n release TARGETS=linux/amd64 | grep -c 'for t in linux/amd64;')" = 1 ]; ok "make release takes one target" $?
make -n release | grep -q -- '-buildvcs=false'; ok "make release leaves the VCS stamp out" $?

# --- licences.sh ----------------------------------------------------------
lt() { printf '%s\n' "$2" > "$work/lic.txt"; got=$(scripts/licences.sh --classify "$work/lic.txt"); [ "$got" = "$1" ]; ok "licence text classified as $1 (got $got)" $?; }
lt MIT "Permission is hereby granted, free of charge, to any person obtaining a copy. The above copyright notice shall be included"
lt ISC "Permission to use, copy, modify, and/or distribute this software for any purpose"
lt BSD-2-Clause "Redistribution and use in source and binary forms, with or without modification, are permitted provided that: 1. x 2. y"
lt BSD-3-Clause "Redistribution and use in source and binary forms, with or without modification: 3. Neither the name of the copyright holder nor the names"
lt Apache-2.0 "Apache License
 Version 2.0, January 2004"
lt "Apache-2.0 AND MIT" "Apache License Version 2.0
Permission is hereby granted, free of charge, The above copyright notice"
lt UNKNOWN "GNU GENERAL PUBLIC LICENSE Version 3, 29 June 2007"
scripts/licences.sh > "$work/out" 2>&1; ok "make licences passes on the tree" $?
# A stale notices file, and a missing one, fail.
cp THIRD_PARTY_NOTICES.md "$work/stale.md"; echo "extra line" >> "$work/stale.md"
rc=0; NOTICES="$work/stale.md" scripts/licences.sh > "$work/out" 2>&1 || rc=$?
[ "$rc" -ne 0 ] && grep -q "stale or missing" "$work/out"; ok "a stale THIRD_PARTY_NOTICES.md is refused" $?
rc=0; NOTICES="$work/none.md" scripts/licences.sh > "$work/out" 2>&1 || rc=$?
[ "$rc" -ne 0 ]; ok "a missing THIRD_PARTY_NOTICES.md is refused" $?
# A go list that fails for one target: the check fails, and --write leaves
# the committed file alone.
mkdir "$work/failgo"
realgo=$(command -v go)
cat > "$work/failgo/go" <<STUBFAIL
#!/bin/sh
case "\$*" in *list*-deps*) [ "\${GOOS:-}" != darwin ] || { echo boom >&2; exit 1; } ;; esac
exec "$realgo" "\$@"
STUBFAIL
chmod +x "$work/failgo/go"
rc=0; PATH="$work/failgo:$PATH" scripts/licences.sh > "$work/out" 2>&1 || rc=$?
[ "$rc" -ne 0 ] && grep -q "go list failed for darwin" "$work/out"; ok "a failing go list fails make licences" $?
cp THIRD_PARTY_NOTICES.md "$work/kept.md"
rc=0; PATH="$work/failgo:$PATH" NOTICES="$work/kept.md" scripts/licences.sh --write > "$work/out" 2>&1 || rc=$?
[ "$rc" -ne 0 ] && cmp -s "$work/kept.md" THIRD_PARTY_NOTICES.md; ok "a failing go list fails --write and leaves the file" $?
lt MIT-0 "MIT No Attribution Permission is hereby granted, free of charge, to any person"
# The file names every module compiled in, and the SDK's two licences.
for m in $(scripts/licences.sh --list | awk '{print $1}'); do grep -q "^## $m " THIRD_PARTY_NOTICES.md || { echo "no section for $m"; false; }; done
ok "THIRD_PARTY_NOTICES.md has a section for every module" $?
grep -q 'Apache-2.0 AND MIT' THIRD_PARTY_NOTICES.md; ok "the SDK's Apache-2.0 and MIT licences are both noted" $?

# One compiled-module inventory per run. The last target alone includes
# a second module. Neither module's local directory belongs in --list.
fixture="$work/module cache"
mkdir -p "$fixture/common" "$fixture/extra" "$work/listgo"
for mod in common extra; do
  echo 'Permission is hereby granted, free of charge, to any person' > "$fixture/$mod/LICENSE"
done
echo 'extra terms' > "$fixture/extra/NOTICE extra"
echo 'require modernc.org/libc v1.0.0' > "$fixture/common/go.mod"
cat > "$work/listgo/go" <<'STUBLIST'
#!/bin/sh
case "$1 $2" in
  "mod edit") cat "$CACHE/go.mod" ;;
  "list -deps")
    echo "$GOOS/$GOARCH" >> "$CACHE/targets"
    printf 'modernc.org/sqlite\tv1.0.0\t%s/common\n' "$CACHE"
    if [ "$GOOS/$GOARCH" = windows/arm64 ]; then
      printf 'modernc.org/libc\tv1.0.0\t%s/extra\n' "$CACHE"
    fi ;;
  *) exit 1 ;;
esac
STUBLIST
chmod +x "$work/listgo/go"
fixture_licences() {
  CACHE="$fixture" NOTICES="$work/fixture.md" PATH="$work/listgo:$PATH" scripts/licences.sh "$@"
}
echo 'module example.test/project' > "$fixture/go.mod"
fixture_licences --write > "$work/out" 2>&1 &&
  [ "$(grep -c '^## modernc.org/' "$work/fixture.md")" -eq 2 ] &&
  grep -qx 'File NOTICE extra:' "$work/fixture.md" &&
  grep -qx 'extra terms' "$work/fixture.md"
ok "notices include target-specific modules and filenames with spaces" $?
: > "$fixture/targets"
fixture_licences > "$work/out" 2>&1 && [ "$(wc -l < "$fixture/targets")" -eq 6 ] &&
  [ "$(sort -u "$fixture/targets" | wc -l)" -eq 6 ]
ok "one dependency scan per release target" $?
cp "$work/fixture.md" "$work/before.md"
printf 'exclude (\n modernc.org/libc v0.8.0\n)\nrequire (\n modernc.org/libc v0.9.0\n)\n' > "$fixture/common/go.mod"
for mode in "" --write; do
  rc=0; fixture_licences ${mode:+"$mode"} > "$work/out" 2>&1 || rc=$?
  [ "$rc" -ne 0 ] && grep -q 'requires modernc.org/libc v0.9.0, build selected v1.0.0' "$work/out" &&
    cmp -s "$work/before.md" "$work/fixture.md"
  ok "${mode:-check} refuses an incompatible SQLite and libc pair before writing notices" $?
done
echo 'require modernc.org/libc v1.0.0' > "$fixture/common/go.mod"
echo 'require example.test/extra v1.0.0' >> "$fixture/go.mod"
rc=0; fixture_licences --write > "$work/out" 2>&1 || rc=$?
[ "$rc" -ne 0 ] && grep -q 'not on the allow-list' "$work/out" && cmp -s "$work/before.md" "$work/fixture.md"
ok "refuse an unlisted direct dependency before replacing notices" $?
echo 'module example.test/project' > "$fixture/go.mod"
for reason in UNKNOWN NONE; do
  if [ "$reason" = NONE ]; then rm "$fixture/extra/LICENSE"; else echo unknown > "$fixture/extra/LICENSE"; fi
  fixture_licences --list > "$work/out" && ! grep -Fq "$fixture" "$work/out" &&
    grep -qx "modernc.org/libc v1.0.0 $reason" "$work/out"
  ok "list reports $reason without local paths" $?
  rc=0; fixture_licences --write > "$work/out" 2>&1 || rc=$?
  [ "$rc" -ne 0 ] && grep -q "$reason" "$work/out" && cmp -s "$work/before.md" "$work/fixture.md"
  ok "refuse $reason before replacing notices" $?
done

# --- sbom.sh --------------------------------------------------------------
CGO_ENABLED=0 go build -trimpath -buildvcs=false -o "$work/a2p2bin" ./cmd/a2p2; ok "a binary builds for the SBOM test" $?
# Reuse the native build on hosts in the release matrix.
os=$(go env GOOS)
arch=$(go env GOARCH)
case "$os/$arch" in
  linux/amd64|linux/arm64|darwin/amd64|darwin/arm64|windows/amd64|windows/arm64)
    go run ./scripts/checkbuild "$os/$arch" "$work/a2p2bin"; ok "native binary passes the release checks" $?
    other=amd64
    if [ "$arch" = amd64 ]; then other=arm64; fi
    rc=0
    go run ./scripts/checkbuild "$os/$other" "$work/a2p2bin" > "$work/out" 2>&1 || rc=$?
    [ "$rc" -ne 0 ] && grep -q "want GOARCH=$other" "$work/out"; ok "wrong architecture refused before checksumming" $?
    ;;
esac
SOURCE_DATE_EPOCH=1700000000 scripts/sbom.sh "$work/a2p2bin" v9.9.9 > "$work/sbom.json"; ok "sbom.sh runs" $?
python3 -I - "$work/sbom.json" "$work/a2p2bin" <<'PY'
import json, subprocess, sys
d = json.load(open(sys.argv[1]))
deps = [l.split("\t")[2] for l in subprocess.check_output(["go", "version", "-m", sys.argv[2]], text=True).splitlines() if l.startswith("\tdep\t")]
names = [p["name"] for p in d["packages"]]
assert d["spdxVersion"] == "SPDX-2.3" and d["SPDXID"] == "SPDXRef-DOCUMENT", "header"
assert names[0] == "a2p2" and names[1:] == deps, "packages are the binary's modules"
assert all(p["externalRefs"][0]["referenceLocator"].startswith("pkg:golang/") for p in d["packages"]), "purl"
lic = {p["name"]: p["licenseDeclared"] for p in d["packages"]}
assert lic["modernc.org/sqlite"] == "BSD-3-Clause" and lic["github.com/modelcontextprotocol/go-sdk"] == "Apache-2.0 AND MIT", "licences"
assert len(d["relationships"]) == len(d["packages"]), "relationships"
assert d["creationInfo"]["created"] == "2023-11-14T22:13:20Z", "SOURCE_DATE_EPOCH"
assert "/releases/v9.9.9/" in d["documentNamespace"], "namespace"
PY
ok "the SBOM is SPDX JSON with a package for each module in the binary" $?

# --- public-check.sh ------------------------------------------------------
# The caller may require the patterns file for the real check.
unset A2P2_REQUIRE_PRIVATE_PATTERNS
pcrepo="$work/pcrepo"
mkdir -p "$pcrepo"
(
  cd "$pcrepo"
  git init -q -b main
  git config user.name "Test"
  git config user.email "test@example.com"
  printf 'hello\n' > readme.txt
  git add readme.txt
  git commit -q -m "initial commit"
  git update-ref refs/remotes/origin/main HEAD
)
pcpat="$work/pc-patterns.txt"
printf '# sample untracked local patterns\n\nSECRET_HOST_TOKEN\nPRIVATE_NOTE_FILE\.md\n' > "$pcpat"

# Missing patterns file skips cleanly with gate: skip:
rc=0
(cd "$pcrepo" && A2P2_PRIVATE_PATTERNS="$work/absent.txt" "$repo/scripts/public-check.sh" origin/main..HEAD) > "$work/out" 2>&1 || rc=$?
[ "$rc" -eq 0 ] && grep -q '^gate: skip:' "$work/out"; ok "public-check skips cleanly when patterns file is absent" $?

rc=0
(cd "$pcrepo" && A2P2_PRIVATE_PATTERNS="$work/absent.txt" A2P2_REQUIRE_PRIVATE_PATTERNS=1 "$repo/scripts/public-check.sh" origin/main..HEAD) > "$work/out" 2>&1 || rc=$?
[ "$rc" -ne 0 ] && grep -q 'required private patterns file missing' "$work/out"; ok "public-check fails closed when A2P2_REQUIRE_PRIVATE_PATTERNS=1 and file is absent" $?

# Clean commit passes
(
  cd "$pcrepo"
  printf 'clean change\n' >> readme.txt
  git add readme.txt
  git commit -q -m "clean change"
)
rc=0
(cd "$pcrepo" && A2P2_PRIVATE_PATTERNS="$pcpat" "$repo/scripts/public-check.sh" origin/main..HEAD) > "$work/out" 2>&1 || rc=$?
ok "public-check passes on clean history" "$rc"

# Commit adding a secret in patch, later deleted in a subsequent commit, MUST still fail and MUST NOT leak text
bad_patch=$(
  cd "$pcrepo"
  printf 'example bob@SECRET_HOST_TOKEN here\n' > leaked.txt
  git add leaked.txt
  git commit -q -m "add doc example"
  git rev-parse --short HEAD
)
(
  cd "$pcrepo"
  git rm -q leaked.txt
  git commit -q -m "remove doc example"
)
rc=0
(cd "$pcrepo" && A2P2_PRIVATE_PATTERNS="$pcpat" "$repo/scripts/public-check.sh" origin/main..HEAD) > "$work/out" 2>&1 || rc=$?
[ "$rc" -ne 0 ] && grep -q "$bad_patch: private pattern hit in patch" "$work/out" && ! grep -q "SECRET_HOST_TOKEN" "$work/out"
ok "public-check catches deleted patch leak without printing matched text" $?

# Commit with secret in commit message fails without printing matched text
bad_msg=$(
  cd "$pcrepo"
  git commit -q --allow-empty -m "notes from SECRET_HOST_TOKEN"
  git rev-parse --short HEAD
)
rc=0
(cd "$pcrepo" && A2P2_PRIVATE_PATTERNS="$pcpat" "$repo/scripts/public-check.sh" "${bad_msg}~1..${bad_msg}") > "$work/out" 2>&1 || rc=$?
[ "$rc" -ne 0 ] && grep -q "$bad_msg: private pattern hit in message" "$work/out" && ! grep -q "SECRET_HOST_TOKEN" "$work/out"
ok "public-check catches message leak without printing matched text" $?

# Commit with secret in filename (later deleted) fails without printing matched filename
bad_path=$(
  cd "$pcrepo"
  printf 'nothing matched inside\n' > PRIVATE_NOTE_FILE.md
  git add PRIVATE_NOTE_FILE.md
  git commit -q -m "add scratch file"
  git rev-parse --short HEAD
)
(
  cd "$pcrepo"
  git rm -q PRIVATE_NOTE_FILE.md
  git commit -q -m "remove scratch file"
)
rc=0
(cd "$pcrepo" && A2P2_PRIVATE_PATTERNS="$pcpat" "$repo/scripts/public-check.sh" "${bad_path}~1..HEAD") > "$work/out" 2>&1 || rc=$?
[ "$rc" -ne 0 ] && grep -q "$bad_path: private pattern hit in path" "$work/out" && ! grep -q "PRIVATE_NOTE_FILE" "$work/out"
ok "public-check catches deleted path leak without printing matched filename" $?

if [ "$fail" -ne 0 ]; then echo "release-test: FAILED"; exit 1; fi
echo "release-test: ok"
