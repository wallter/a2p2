#!/bin/sh
# Wire version 3 (docs/DECISIONS.md D75) retired Ed25519 and SHA-256.
# Fail if any Go file outside tests imports crypto/ed25519 or crypto/sha256,
# unless the file carries a line
#     // a2p2:legacy-crypto: <why this file still needs it>
# with a reason (for example, reading a home made by an earlier version).
set -eu
cd "$(dirname "$0")/.."
bad=0
for f in $(grep -rlE '"crypto/(ed25519|sha256)"' --include='*.go' cmd internal | grep -v '_test\.go$' | sort); do
	if grep -qE '^// a2p2:legacy-crypto: .+[^ ]' "$f"; then
		continue
	fi
	echo "$f: imports $(grep -oE '"crypto/(ed25519|sha256)"' "$f" | tr '\n' ' ')without a '// a2p2:legacy-crypto: <reason>' line (D75)"
	bad=1
done
exit $bad
