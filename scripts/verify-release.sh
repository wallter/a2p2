#!/usr/bin/env bash
# Check a published release from this machine (docs/RELEASING.md).
#
#   scripts/verify-release.sh v1.2.3        (make verify-release VERSION=v1.2.3)
#
# Waits for the release workflow run of the tag, then: the release has
# exactly the six binaries, SHA256SUMS, THIRD_PARTY_NOTICES.md,
# sbom.spdx.json and the attestation bundle a2p2.sigstore.json; each of those
# ten is downloaded by name into a temporary directory, which then holds
# those ten and nothing else; SHA256SUMS is exactly six lines `<sha256>  <name>`,
# one for each binary (no blank, repeated or other line); every binary
# matches its line and has a GitHub artifact attestation (`gh attestation
# verify`) made by this repository's release.yml from this tag
# (--source-ref refs/tags/<tag>) on a GitHub-hosted runner; only then is
# the notices, the SBOM and SHA256SUMS have an attestation too (SHA256SUMS
# also against the bundle), the SBOM is SPDX, names the tag
# and lists exactly the modules `go version -m` finds in the linux/amd64
# binary, and the notices are not empty; only then is
# the binary for this machine run, and its `version` must report the tag, and
# (after v0.19.0) rebuilt from the tag, it must be the same bytes. The
# attestation is required: releases up to v0.2.3 have none, and this script
# is only run for new tags. Prints the asset list and the first lines of the
# notes. Exits non-zero on any mismatch. Needs gh, signed in.
#
# Environment: REPO (default: the repository of the current directory, from
# `gh repo view`),
# WAIT (seconds to wait for the run to appear, 300),
# CLONE_FROM (what to rebuild from, default the repository on GitHub).
set -euo pipefail
v=${1:?usage: verify-release.sh vX.Y.Z}
WAIT=${WAIT:-300}
no() { echo "verify-release: FAIL: $*" >&2; exit 1; }
command -v gh > /dev/null || no "gh is not installed"

# The run the tag push started.
id=""; waited=0
while :; do
  id=$(gh run list ${REPO:+--repo "$REPO"} --workflow release.yml --branch "$v" --event push --limit 1 \
    --json databaseId --jq '.[0].databaseId // empty' 2>/dev/null || true)
  [ -n "$id" ] && break
  [ "$waited" -lt "$WAIT" ] || no "no release workflow run for $v after ${WAIT}s"
  sleep 5; waited=$((waited + 5))
done
echo "verify-release: waiting for run $id"
gh run watch ${REPO:+--repo "$REPO"} "$id" --exit-status --interval 10 > /dev/null || no "release workflow run $id did not succeed (gh run view $id --log-failed)"

want="SHA256SUMS
THIRD_PARTY_NOTICES.md
a2p2.sigstore.json
a2p2_darwin_amd64
a2p2_darwin_arm64
a2p2_linux_amd64
a2p2_linux_arm64
a2p2_windows_amd64.exe
a2p2_windows_arm64.exe
sbom.spdx.json"
got=$(gh release view ${REPO:+--repo "$REPO"} "$v" --json assets --jq '.assets[].name' | LC_ALL=C sort)
echo "verify-release: assets of $v:"; printf '  %s\n' $got
[ "$got" = "$want" ] || no "the assets are not exactly the six binaries, SHA256SUMS, the notices, the SBOM and the bundle"

case "$(uname -s)" in Darwin) os=darwin ;; Linux) os=linux ;; MINGW*|MSYS*|CYGWIN*) os=windows ;; *) no "unknown system $(uname -s)" ;; esac
case "$(uname -m)" in arm64|aarch64) arch=arm64 ;; x86_64|amd64) arch=amd64 ;; *) no "unknown machine $(uname -m)" ;; esac
ext=""; [ "$os" = windows ] && ext=.exe
asset=a2p2_${os}_${arch}${ext}

dir=$(mktemp -d "${TMPDIR:-/tmp}/a2p2rel.XXXXXX")
trap 'rm -rf "$dir"' EXIT
# Each expected file by name, so an asset added after the listing is never
# fetched; then the directory must hold exactly those files.
for f in $want; do
  gh release download ${REPO:+--repo "$REPO"} "$v" -p "$f" -D "$dir" || no "cannot download $f"
done
[ "$(ls -A "$dir" | LC_ALL=C sort)" = "$want" ] || no "the downloaded files are not exactly the six binaries, SHA256SUMS, the notices, the SBOM and the bundle"
repo=${REPO:-$(gh repo view --json nameWithOwner --jq .nameWithOwner)} || no "cannot work out the repository"
bins=$(printf '%s\n' "$want" | grep '^a2p2_')
# SHA256SUMS, one to one: every line is `<64 hex>  <name>` (so no blank
# line), and the names, sorted, are the six binaries, each once.
[ "$(grep -Evc '^[0-9a-f]{64}  a2p2_[a-z0-9_]+(\.exe)?$' "$dir/SHA256SUMS")" = 0 ] || no "SHA256SUMS has a line that is not '<sha256>  <binary>'"
[ "$(sed 's/^[0-9a-f]*  //' "$dir/SHA256SUMS" | LC_ALL=C sort)" = "$bins" ] || no "SHA256SUMS does not have exactly one line for each of the six binaries"
# Every binary, not only this machine's: a user on another system installs
# one of the others. A swapped file with a matching SHA256SUMS line has no
# attestation, and an attested build of another tag has none from this tag.
for b in $bins; do
  line=$(grep -E "^[0-9a-f]{64}  $b\$" "$dir/SHA256SUMS")
  if command -v sha256sum > /dev/null; then sum=$(sha256sum "$dir/$b"); else sum=$(shasum -a 256 "$dir/$b"); fi
  [ "${sum%% *}" = "${line%% *}" ] || no "the checksum of $b does not match SHA256SUMS"
  gh attestation verify "$dir/$b" --repo "$repo" --signer-workflow "$repo/.github/workflows/release.yml" \
    --source-ref "refs/tags/$v" --deny-self-hosted-runners > /dev/null \
    || no "$b has no valid attestation from $repo/.github/workflows/release.yml for $v"
  echo "verify-release: $b matches SHA256SUMS and its attestation (built by $repo release.yml from $v)"
done
# The notices, the SBOM and SHA256SUMS are attested like the binaries; the
# first two are not listed in SHA256SUMS. The SBOM is SPDX for this tag and lists the Go modules.
for f in THIRD_PARTY_NOTICES.md sbom.spdx.json SHA256SUMS; do
  [ -s "$dir/$f" ] || no "$f is empty"
  gh attestation verify "$dir/$f" --repo "$repo" --signer-workflow "$repo/.github/workflows/release.yml" \
    --source-ref "refs/tags/$v" --deny-self-hosted-runners > /dev/null \
    || no "$f has no valid attestation from $repo/.github/workflows/release.yml for $v"
done
gh attestation verify "$dir/SHA256SUMS" --bundle "$dir/a2p2.sigstore.json" --repo "$repo" \
  --signer-workflow "$repo/.github/workflows/release.yml" --source-ref "refs/tags/$v" > /dev/null \
  || no "a2p2.sigstore.json does not attest SHA256SUMS"
grep -q '"spdxVersion": "SPDX-2.3"' "$dir/sbom.spdx.json" || no "sbom.spdx.json is not SPDX 2.3"
grep -q "/releases/$v/" "$dir/sbom.spdx.json" || no "sbom.spdx.json does not name $v"
# SPDX that parses, with exactly the modules `go version -m` finds in the
# published linux/amd64 binary (needs the go tool).
command -v go > /dev/null || no "go is not installed (needed to read the module list of the binary)"
"$(dirname "$0")/sbom-check.sh" "$dir/a2p2_linux_amd64" "$dir/sbom.spdx.json" || no "sbom.spdx.json does not match the modules in a2p2_linux_amd64"
grep -q 'modernc.org/sqlite' "$dir/THIRD_PARTY_NOTICES.md" || no "THIRD_PARTY_NOTICES.md does not carry the module licences"
echo "verify-release: the notices, the SBOM and SHA256SUMS are attested"
chmod +x "$dir/$asset"
out=$("$dir/$asset" version) || no "$asset version failed"
[ "$out" = "a2p2 $v" ] || no "$asset reports '$out', not 'a2p2 $v'"
echo "verify-release: $asset version: $out"

# Rebuild this machine's binary from the tag, with the Go version it names
# and the tag's own Makefile, and compare. GOENV and GOFLAGS of this machine
# must not change the bytes.
rebuild() {
  if [ "$(printf '%s\n' "$v" v0.19.0 | sort -V | tail -n 1)" = v0.19.0 ]; then
    echo "verify-release: no rebuild: releases up to v0.19.0 were built from a changed checkout and cannot match"
    return
  fi
  unset GOFLAGS GOAMD64 GOARM64 GOEXPERIMENT GOFIPS140
  export GOENV=off GOWORK=off
  gv=$(go version -m "$dir/$asset" | sed -n '1s/.*: //p')
  if [ "$(GOTOOLCHAIN=$gv go env GOVERSION 2>/dev/null)" != "$gv" ]; then
    echo "verify-release: skipped the rebuild: $gv, which built $v, is not available here"
    return
  fi
  git clone -q --depth 1 --branch "$v" "${CLONE_FROM:-https://github.com/$repo}" "$dir/src" 2> /dev/null || no "cannot clone $v"
  GOTOOLCHAIN=$gv make -s -C "$dir/src" release VERSION="$v" TARGETS="$os/$arch" > "$dir/build.log" 2>&1 ||
    { cat "$dir/build.log" >&2; no "the rebuild of $asset failed"; }
  cmp -s "$dir/src/dist/$asset" "$dir/$asset" || no "$asset rebuilt from $v with $gv differs from the published file"
  echo "verify-release: $asset rebuilt from $v with $gv is identical to the published file"
}
rebuild
notes=$(gh release view ${REPO:+--repo "$REPO"} "$v" --json body --jq .body | tr -d '\r')
head=$("$(dirname "$0")/release-notes.sh" "$v" --install)
case "$notes" in
  *"$head"*) ;;
  *) no "the notes of $v do not contain the install block for $v" ;;
esac
echo "verify-release: the notes contain the install block"
echo "verify-release: notes of $v (first lines):"
printf '%s\n' "$notes" | sed -n '1,20s/^/  /p'
echo "verify-release: $v ok"
