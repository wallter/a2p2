# Releasing a2p2

How versions are numbered, what is run before a release, and the steps.
Releases are cut by a maintainer from `main`.

## Versions

- Versions follow [Semantic Versioning](https://semver.org/). Tags are
  `vMAJOR.MINOR.PATCH`, annotated (`git tag -a`), on a commit of `main`.
- While the major version is 0: a patch release fixes things and changes
  no format; a minor release may change behaviour, the tools, the local
  API or a format, and the changelog says which.
- A release candidate is `vX.Y.Z-rc.N`. It is published as a pre-release.
  It is optional: tag one only for a release that changes the wire
  protocol or the database schema, where trying the published binaries
  against an existing installation before the final tag is worth the
  extra cycle. Other releases go straight to the final tag.
- Three things have their own version numbers and change only with a
  changelog entry and a decision in [DECISIONS.md](DECISIONS.md): the wire
  version between machines ([PROTOCOL.md](PROTOCOL.md)), the database
  schema (migrations are appended, never edited), and the tool
  definitions agents see.
- A tag that has been pushed is never moved or reused. A bad release is
  followed by a new patch release, and its GitHub release is marked as
  withdrawn in its notes.

## The changelog

[CHANGELOG.md](../CHANGELOG.md) is written for people who use a2p2, not as
a list of commits. A change that a user or an agent would notice adds a
line under `[Unreleased]` in the same change. At release time that section
becomes the version's section, with the date, and the release workflow
publishes it as the release notes (`scripts/changelog.sh <tag>` prints
the section). The notes are the section's first paragraph (its summary),
then the install block from `scripts/release-notes-head.md`, then the rest.
Both the installer and the binary are pinned to the tag, including for
release candidates. Preview that block with `scripts/release-notes.sh <tag> --install`.
`scripts/release-notes.sh <tag>` prints the whole notes, and
`make verify-release` checks that the published notes contain that block.
The release is titled `a2p2 <tag>`.

Every update ends the open waits of a machine, so the notes help people skip
a version:

- The summary ends with who should update now: "Update now: ..." with the
  reason (lost or repeated mail, security, a wire or schema change), or "No
  hurry: ..." with whom the release concerns, such as only machines with
  harness hooks.
- New or changed text on stderr gets a line under Changed. Scripts that merge
  stdout and stderr read it.

Changes that nobody waits for are collected into one release.

## What is tested where

Most testing runs locally to keep hosted CI small.

The browser step needs Google Chrome and `playwright-core`: run `npm install --prefix ~/.cache/a2p2-browser playwright-core` once and set `NODE_PATH=~/.cache/a2p2-browser/node_modules`. Without them `make prerelease` fails; `make browser-test` alone says that it skips.

`make prerelease` checks that old and new still exchange messages: `make compat`
([`scripts/compat.sh`](../scripts/compat.sh), which names the versions and why)
builds them from their git tags and runs the
[two-version demo](TESTING.md#test-two-versions-on-loopback) with each, in both
listener roles.

| Gate | Where | What |
|---|---|---|
| `make check` | locally, before every push | fmt, vet, the Windows build gate, licences, the requirement register, the recipes check, the race tests, the delivery-model comparisons at small bounds without race, all at the same time ([TESTING.md](TESTING.md#how-make-check-and-make-test-run)) |
| `make prerelease` | locally, before every tag | `make public-check`, `make check`, `make lint`, `make vuln`, the same tests on Linux in a container (`make check-linux`; skipped on a Linux host whose Go is go.mod's, where `make check` has run them, unless `A2P2_PRERELEASE_LINUX_DOCKER=1`), the delivery-model tests at full bounds (`make model`), the two-version demo with earlier releases (`make compat`), the check that a2p2 makes no network call of its own (`make offline-test`; on Linux it needs `strace`, GNU `timeout`, `python3` and `sha256sum` and fails without them, elsewhere it is skipped and the stamp says `offline=skipped`), the page in Chrome (`make browser-test`), and two chaos runs at their default length: the mesh (`make chaos`) and the hub deployment (`make chaos TOPOLOGY=hub`: one listening hub, laptops that only dial out), real daemons killed and partitioned in containers. All run at the same time, each to its own log in `.prerelease/` and each within a wall-time budget past which it is stopped and fails ([TESTING.md](TESTING.md#the-release-run) says what each proves and costs). When every step passed on a clean tree it writes `.prerelease/stamp` with the commit and the time |
| `make public-check` | locally, before a push or tag (also run by `make prerelease` and `make tag`, which require the patterns file and scan everything since the last tag) | scans every commit's patch, changed file paths, and commit message in a range (default `origin/main..HEAD`; `make prerelease` and `make tag` scan since the previous `v*` tag, pushed or not) against an untracked local regex list (`$A2P2_PRIVATE_PATTERNS`, default `~/.config/a2p2/private-patterns.txt`). Exits non-zero naming only the commit and hit kind (`patch`, `path`, or `message`), never the matched text; skips with a note if the patterns file is absent unless `A2P2_REQUIRE_PRIVATE_PATTERNS=1` is set (which fails closed) |
| `make e2e-local`, `make e2e HARNESS=...` | locally, by hand, before a minor release | real harnesses; these spend model tokens or need local models |
| CI on GitHub | pull requests that touch code, and on request | one Linux job: `make check` and `make lint`. A run by hand chooses with `what`: `linux` (the default), `installer`, `windows` or `all`. The last three exercise the offline installer in Windows PowerShell and PowerShell Core. The `installer` run stops there. The full Windows job runs `go build`, `go vet` and `go test` on `windows-latest` without the deep `internal/node` schedules, with full output only for a failing package and every skipped test listed |
| Release workflow on GitHub | a pushed `v*` tag | A build job with a read-only token: `go vet`, the changelog section exists, `make licences`, build, the binary reports the tag, the notices and the SBOM. Then a publish job that holds the write scopes and runs no repository code: the files match `SHA256SUMS`, attest, publish. It does not repeat the tests: they ran in `make prerelease` on the same commit, and `make tag` refuses a commit without that stamp |

Nothing runs on GitHub for a push to `main`. macOS is covered by local
development and `make prerelease`; Linux by the container run and
pull-request CI.

The [CI workflow](../.github/workflows/ci.yml) is one Linux job. It runs
on a pull request that changes Go code, `go.mod`, `go.sum`, the
Makefile, `scripts/`, the workflows or test data, and when started by
hand. It runs `make check` and `make lint`. Nothing runs on a push to
`main`, and no job runs on macOS.

`make release` builds with `-trimpath -buildvcs=false`, so the bytes depend
on the source, the Go version and the version name only, and inspects each
binary before writing `SHA256SUMS`; `checkbuild` refuses one stamped as
built from a changed tree.
[`checkbuild`](../scripts/checkbuild/main.go) compares the Go package,
OS, architecture, CGO and path settings with the intended build and
checks the target CPU in the executable header. Linux binaries must be
static. The macOS and Windows builds import system libraries. Review any
change to the Mach-O library list or the named PE imports when upgrading
Go. These checks inspect build output and cannot enumerate libraries
loaded later at runtime.

The [release workflow](../.github/workflows/release.yml) runs when a
tag starting with `v` is pushed. A build job on Linux, with a read-only
token and without a module or build cache, runs `go vet ./...`, checks
that CHANGELOG.md has a section for the tag, runs `make release
VERSION=<tag>` and checks that the Linux binary reports the tag. A
publish job, which holds the write scopes and runs no repository code,
checks the files against `SHA256SUMS`, attests them and publishes the
binaries and `SHA256SUMS` as a GitHub release with that section as its
notes (a prerelease when the tag contains a hyphen). Every action is
pinned to a commit; `scripts/workflows.sh` in `make check` checks it.
It does
not run the tests: they ran in `make prerelease` on the same commit,
which `make tag` checks (DECISIONS, D-cycle).

The gate is enforced by `make tag`, not by GitHub. A tag made by hand
with `git tag` and `git push` skips it, and the release workflow would
publish that commit untested. Do not tag by hand.

## Steps

1. `main` is clean and pushed. Move the entries under `[Unreleased]` in
   CHANGELOG.md into a new `## [X.Y.Z] - YYYY-MM-DD` section, add the
   compare links at the bottom, commit and push.
2. For a minor release, or when a harness or the naming of sessions changed: run the real-harness
   checks (`make e2e HARNESS=claude`) by hand on the commit to release, before the tag (v0.25.0 was
   tagged first, and they found a fault), and record the versions in [HARNESSES.md](HARNESSES.md).
3. `make prerelease` (4 minutes on the maintainer's Linux host for 0.24.0, as long
   as its slowest step, `make check`; on a host where `check-linux` runs, longer;
   see the release run in [TESTING](TESTING.md)). Fix what it finds and run it again; a release does not go out on a failure
   or on an inconclusive chaos run. The log of each step is in
   `.prerelease/`.
4. `make tag VERSION=vX.Y.Z`. It refuses unless the stamp names HEAD, the
   tree is clean, HEAD is on `origin/main`, the private patterns file is there and
   `scripts/public-check.sh` finds no hit since the previous `v*` tag, CHANGELOG.md has the section
   (`scripts/changelog.sh`) and the tag exists neither here nor on
   `origin`. Then it makes the annotated tag and pushes it. If the push fails,
   it removes the local tag again: run the same command once more.
   If the publish job fails, re-run that job alone within seven days:
   the build job's files are kept that long as a workflow artifact.
   After that, re-run all jobs; GitHub allows re-runs for about 30
   days after a run. An attestation made by a failed run
   stays, and it is true: that workflow built those files from the tag.
   If a release was created in part, delete it with `gh release delete
   vX.Y.Z` (without `--cleanup-tag`, so the tag stays) before the re-run.
   None of these re-run paths has been tried.
5. `make verify-release VERSION=vX.Y.Z` (needs `gh`, signed in). It waits
   for the release workflow, checks that the release has exactly the six
   binaries, `SHA256SUMS`, `THIRD_PARTY_NOTICES.md`, `sbom.spdx.json` and
   `a2p2.sigstore.json`, downloads each of them by name into a
   temporary directory, checks that `SHA256SUMS` has exactly one line for
   each binary and no other line, checks every binary's checksum, runs
   `gh attestation verify` on every binary (pinned to this repository's
   `release.yml`, the tag with `--source-ref` and a GitHub-hosted runner;
   it fails if there is none), checks the notices, the SBOM and `SHA256SUMS`
   for an attestation too and the SBOM for SPDX 2.3, the tag and the Go modules,
   then checks that this machine's binary
   reports the tag, rebuilds that one target from a temporary clone of the
   tag with the Go version the binary names and compares the bytes (it says
   so and skips when that Go cannot be had; see
   [INSTALL](INSTALL.md#verify-or-rebuild-a-release)), and prints the asset list and the first lines of the
   notes. Read the notes once.
6. For a release candidate (wire protocol or database changes only), do
   steps 3 to 5 with `vX.Y.Z-rc.N`, try the binaries, then tag the final
   version on the same commit: its stamp still holds.
7. Start the next cycle: CHANGELOG.md already has an empty `[Unreleased]`.

## Keep the site and agent instructions in sync

The tagged README, CLI help and protocol define the published behavior.
Before tagging, search `skills/a2p2/SKILL.md`, `README.md`, `llms.txt` and
`docs/INSTALL.md` for the previous version and unreleased features. Update
the examples and permission rules together. Run `make docs recipes` and test a fresh
Pi install and an upgrade in temporary homes.
The default branch can describe upcoming changes if it clearly labels them.
After verifying a stable release, update the public site on `gh-pages` as a
single change.

1. Check the homepage install commands, the agent setup page, the examples
   and the site's `llms.txt` against the same tag. Review permissions for
   files, invitations, waiting for mail and optional network features.
   Keep the repository's `llms.txt` distinct if main has unreleased changes.
2. Make the recordings again with `make build VERSION=vX.Y.Z &&
   scripts/record-demo.sh`, look at them, and copy the dark one to the site's
   `assets/demo-full.gif`.
   Check the homepage illustration against `docs/assets/room.svg` and
   refresh the social preview if the branding changed. Point code examples
   at the release tag. Rerun benchmarks before attributing results to the
   new version, or keep the original measurements labeled separately.
3. In the site checkout, regenerate the page metadata and sitemap with
   `python3 metadata.py --write`, then check with `python3 metadata.py`.
   Inspect the diff and verify navigation, install examples and the mobile
   layout with and without JavaScript. The published HTML needs no build.
4. After publication, check the canonical URLs and agent guide on the
   project site. Check that the README and site agree on the release.

## What a release contains

Binaries `a2p2_<os>_<arch>` for Linux and macOS (darwin) on amd64 and
arm64, and `a2p2_windows_<arch>.exe` for windows on amd64 and arm64 (from
0.2.0), built by GitHub Actions from the tag with no build cache, CGO off
and `-trimpath`, and `SHA256SUMS`. From the release after 0.5.0 it also
has two files for the code inside the binaries (D84):
`THIRD_PARTY_NOTICES.md`, the licence text of every module compiled in
(the BSD, MIT and Apache-2.0 licences ask for it with a binary), and
`sbom.spdx.json`, an SPDX 2.3 SBOM of the built linux/amd64 binary from
`go version -m`. Neither is in `SHA256SUMS`, which lists the binaries only.
`a2p2.sigstore.json` is the attestation bundle of the release.

Keep `modernc.org/libc` at the [exact version SQLite requires](https://pkg.go.dev/modernc.org/sqlite#hdr-Fragile_modernc_org_libc_dependency).
Check the selected SQLite module’s `go.mod` before changing either version.
After changing dependencies, run `scripts/licences.sh --write` and
commit the updated notices. The script scans each of the six targets
once and reads the licence files from the module directories Go used.
A failed scan, a missing or unrecognized licence, or a dependency
outside the allow-list leaves the existing file untouched.
`make licences` checks the same inventory and fails on stale notices
in both `make check` and the release build.

From version 0.3.0,
the release workflow also makes a GitHub artifact attestation (SLSA build
provenance) for the binaries, `SHA256SUMS`, the notices and the SBOM before
it publishes. It is signed through the
public Sigstore instance, so each release adds a public log entry that
names the repository, the commit and the workflow. Every action in the
workflows is pinned to a full commit SHA with its release tag in a
comment; `make check` refuses a tag or branch name
(`scripts/workflows.sh`). To move an action to a new release, look up the
commit of its exact release tag (`gh api
repos/<owner>/<repo>/git/ref/tags/<tag>`, and for an annotated tag the
commit it names) and change the SHA and the comment together. The binaries are not
code-signed or notarised for macOS or Windows. Before a
release that changes Windows code, run the ci workflow by hand once with
`what` set to `windows` and read its log.
`go install github.com/wallter/a2p2/cmd/a2p2@vX.Y.Z` builds the same source.
