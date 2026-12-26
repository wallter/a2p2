# Testing

Before submitting a change, run `make check` and `make lint` from the repository root.
Lint needs network access. While working, use `make fast`: no race detector, and
packages that did not change come from Go's test cache. Or run a single scenario below.

Test names say the scenario, so search the `_test.go` files for the symptom. To check a
guarantee, look up its ID in the [requirement register](TRACE.md) and then the [test
gaps](#test-gaps). Results with real harnesses are in the [harness notes](HARNESSES.md).

## Run one scenario

What if the daemon stops after showing an inbox but before the reader confirms it? Run
the [restart test](../internal/node/machine_test.go) for the [inbox
rule](design/06a-inbox.md).

```sh
go test -race -count=1 -run '^TestCrashBetweenShowAndSeenShowsTheEntriesAgain$' ./internal/node
```

Bob sees three messages. After the first restart, all three appear again. Bob confirms
only the first and third with `Seen`. After the next restart, only the second appears.
This is the crash exception in [delivery requirement D3](REQUIREMENTS.md#delivery).

## Add a scenario

Keep tests in temporary directories, so that they leave your a2p2 state and harness
configuration alone. Use controlled clocks and seeded randomness where a test needs to
replay the same steps. For a delivery, ordering, security or compatibility guarantee, name
the test for the scenario: the test names are the list of what is covered. Update the
[register](TRACE.md) when its evidence changes (a row names at most three tests) and run
`make trace`, which checks the references without running the tests. A case nothing tests
goes under [test gaps](#test-gaps).

## How make check and make test run

`make check` runs the [steps listed in the Makefile](../Makefile) at the same time
through [`scripts/gate.sh`](../scripts/gate.sh), and always the whole Go suite with the
race detector. Use `make test PKGS=./internal/web` for one package with the race
detector, or `make fast` for all without it.

- **Output.** One line per step as it ends, then the full log of every failed step. A step
  that prints `gate: skip: REASON` and exits 0 counts as skipped, also in a gate inside a gate.
- **Model tests** (the comparisons with the delivery model) run in the step `model`,
  without the race detector and at small bounds; `test` skips them. `make model` runs
  them at full bounds (`A2P2_MODEL_FULL=1`), `make model-race` with the race detector.
- **Environment.** `gate.sh` and `gotest.sh` unset the variables of agent sessions,
  `A2P2_HOME` and `A2P2_NAME` (`scripts/cleanenv.sh`), so a gate answers the same in an
  agent's shell and in a plain one.
- **Heavy targets** (`check`, `check-linux`, `prerelease`, `chaos`) take turns across
  worktrees: with `~/.heavy.lock` present, [`scripts/heavy.py`](../scripts/heavy.py) takes
  an exclusive `flock` on it. `HEAVY_LOCK=` skips it.
- **Flags.** [`scripts/gotest.sh`](../scripts/gotest.sh) runs `-race -count=1 -timeout 30m`.
  It turns `checkptr` off for `modernc.org/...` and the race detector off for
  `modernc.org/libc` and `modernc.org/sqlite/lib` only (C translated to Go). Do not turn it
  off for Go's `crypto/internal/fips140/...`: that hides real races.

The steps load the machine, which exposes timing races. So tests run in parallel
(`t.Parallel()`) except those that change process-wide state; every listener binds port 0;
files under `testdata/` are only written with `-update`; a hook that tells a test that
something happened fires after all of it happened; and a time budget a test must stay
within is hundreds of milliseconds or more, never tens.

## Two homes on one computer

Two daemons with two homes are two machines to a2p2. Give each its own `A2P2_HOME` (a new
folder, mode 0700, with a short path: a socket path is limited to about 100 bytes on
macOS), keep the daemons on loopback, and give each command its home:

```sh
A=$(mktemp -d /tmp/a2p2.XXXXXX); B=$(mktemp -d /tmp/a2p2.XXXXXX)
A2P2_HOME=$A a2p2 net on 127.0.0.1:PORT      # PORT: a free port, such as 47311
A2P2_HOME=$B a2p2 net on --outbound-only
```

[`scripts/demo.sh`](../scripts/demo.sh) does the whole exchange and cleans up after
itself. Joins, confirms and `net on` ask a person to type `yes` at a terminal, and no flag
skips that. A test types it with [`scripts/demo_pty.py`](../scripts/demo_pty.py)
(`A2P2_HOME=$A python3 scripts/demo_pty.py yes a2p2 net on 127.0.0.1:PORT`). An agent must
never use it to answer for a person. Stop each daemon with `A2P2_HOME=$A a2p2 stop`.

### Test two versions on loopback

`make demo-test A2P2_TEST_PREVIOUS=/path/to/previous`, with an executable you trust, runs
two rooms in parallel, and each build takes a turn as the listening inviter and the
outbound-only joiner. It checks the running versions, a question and its reply, the handled
report, a file from each build, and an invite with and without `--history`. It covers the
wire protocol and the CLI, not whether an older database opens.

## What the suite covers

| Where | What it checks |
|---|---|
| [`internal/members`](../internal/members), [`internal/model/delivery`](../internal/model/delivery) | Membership and delivery rules over bounded searches and seeded random schedules. |
| [`internal/core`](../internal/core), [`internal/store`](../internal/store) | Signed records and tokens with fixed vectors and fuzz seeds; transactions, reopening, the baseline schema and the refusal of older homes. |
| [`internal/node`](../internal/node), [`internal/peer`](../internal/peer) | Pulls, joins and membership over an in-memory network that injects faults, compared with the delivery model; mutual TLS on loopback, access checks and limits. |
| [`internal/localapi`](../internal/localapi), [`internal/mcpshim`](../internal/mcpshim), [`internal/web`](../internal/web), [`internal/daemon`](../internal/daemon) | Socket API, MCP calls and their golden definitions, web server checks, two daemons together. |
| [`internal/harness`](../internal/harness) | Install and uninstall keep the settings the tests use; hook output. |
| `make web-js` | The page's scripts in Node against the real handler with a stand-in DOM: focus, files, recipients, drafts, search, first refresh. Not layout or real input. Skips without Node; `make prerelease` needs it. |
| `make docs`, `make recipes` | [`docs-check.sh`](../scripts/docs-check.sh): README and llms.txt agree, every decision number resolves, links and anchors work. [`recipes.sh`](../scripts/recipes.sh): commands, flags and MCP examples of the guides match `a2p2 help all` and the tool definitions, and recipes stay short. |

### Console in Chrome

`make browser-test` runs [the browser test](../scripts/browser-test.cjs), a step of
`make prerelease`. It needs Node, `playwright-core` through `NODE_PATH`
([releasing](RELEASING.md)), Google Chrome and Python 3, and downloads nothing; without them
it says `gate: skip:` (with `A2P2_REQUIRE_BROWSER=1` it fails). Each stage runs on temporary
daemons at 1440 × 900 and 390 × 844: `look`, `write`, `files`, `read`, `remote`, `prompts`,
`door` and `pair`. It holds only what the Go and Node tests of the page cannot show.

```sh
NODE_PATH=/path/to/node_modules make browser-test STAGES="write files"
```

`A2P2_BROWSER_SHOTS=DIR` keeps light and dark screenshots of each stage and of a failed one.

## Chaos runs of real daemons

`make chaos` ([`scripts/chaos/chaos.py`](../scripts/chaos/chaos.py)) needs Docker and a few
minutes. It starts one daemon per container, forms the room by real invites, and injects
faults from a schedule made from the seed while every agent writes, replies, edits,
withdraws and reads: kill -9, pause, disconnect and a partition with a kill inside it. The
last node only dials out. After the heal every member must hold the same records in each
author's order, with every handled report and replacement, and no withdrawn text in history
or in any file of the store.

`make chaos TOPOLOGY=hub` is one listening hub that is the only admin, with laptops that
only dial out. Its episodes kill and cut laptops and the hub, move a 9 MiB file while the
hub is down, hold join requests over restarts, and remove a laptop while it is cut off,
then invite it again. A person who approves on the hub after a restart may be told
`not_caught_up`; the run counts those overrides.

- **Exit** 0 pass, 1 a violation, 2 could not run or clean up, 3 inconclusive (a kind of
  fault or message never got through). Variables: `NODES`, `SEED`, `DURATION`, `TOPOLOGY`.
  Logs and `summary.txt` go to `.chaos/`. Cleanup removes only the run's own objects.
- **A new entry field** goes into `ENTRY_SHARED` or `ENTRY_LOCAL` in `chaos.py`
  (`TestChaosCheckerKnowsEveryEntryField`).
- **That the checker fails when it should:** `chaos.py check DIR` with `--drop n3:n1`,
  `--corrupt`, `--add-field NAME`, `--flip-local` or `--leak` gives violations.

## The release run

`make prerelease` runs these steps at the same time.
[`scripts/prerelease.sh`](../scripts/prerelease.sh) stops and fails a step past its budget
of wall time:

| Step | Proves | Budget |
|---|---|---|
| `public-check` | no private pattern in the commits since the last tag | 60 s |
| `check` | every Go test under the race detector, builds, register, offline installer, the two-daemon demo | 1500 s |
| `lint`, `vuln` | staticcheck, dead code, known vulnerabilities | 300 s each |
| `check-linux` | the same tests on Linux, when the host is not | 1800 s |
| `model`, `model-race` | the model tests at full bounds; at small bounds with the race detector | 600 s, 900 s |
| `compat` | v0.19.0 and the newest tag, built from git, exchange messages with this build both ways | 900 s |
| `offline-test` | no network call of its own, with `strace`; needed on Linux (`A2P2_REQUIRE_OFFLINE=1`), skipped elsewhere and said in the stamp | 300 s |
| `fuzz` | every decoder under random input, 8 s a target | 600 s |
| `chaos`, `chaos-hub` | the mesh and the hub runs above | 900 s, 1200 s |
| `browser` | the page in Chrome | 300 s |

Not covered by any step, most important first:

- a hub restored from a backup or with its disk lost, and two hubs with failover;
- outages longer than the back-off ceiling (5 minutes);
- machines on different versions in one room, a full disk, clock skew, power loss (a
  kill -9 keeps the page cache), a crash between showing and confirming, a real WAN with
  latency or loss;
- a laptop that is an admin and only dials out;
- the real harnesses (`make e2e`), by hand before a minor release.

## CI

Most testing is local, and the hosted CI is one Linux job on pull requests that touch
code. What runs where, what the stamp of `make prerelease` is and what the release
workflow does is in [releasing](RELEASING.md#what-is-tested-where). On a Linux host with
the Go version of go.mod, `make prerelease` skips `check-linux` unless
`A2P2_PRERELEASE_LINUX_DOCKER=1`.

## Optional checks

- `make offline-test` checks I6 on Linux with `strace`: a session with networking off may
  not touch IPv4 or IPv6, `scripts/demo.sh` may reach loopback only, and the executable is
  unchanged. `A2P2_TEST_CANDIDATE=bin/a2p2` tests a built binary.
- `A2P2_MODEL_DEEP=1 go test ./internal/members ./internal/model/delivery ./internal/node`
  uses larger bounds (the membership run took 33 minutes). `make model-sweep SEEDS="1 2 3"`
  runs the deep random differential tests once per seed (`A2P2_MODEL_SEED`) and keeps the
  log of a failing seed in `.model-sweep/`; `A2P2_MODEL_REDUCE=<file>
  A2P2_MODEL_MATCH=<text> go test -run TestReduceAFailingSchedule ./internal/node` shrinks
  it. Seeds that once disagreed run in `internal/node/pull_seeds_test.go`.
- `make fuzz` runs every fuzz target (`FUZZTIME=10m` for longer).
- `make e2e HARNESS=claude` (or `codex`, `agy`, `all`) spends model tokens. `make check`
  runs the two e2e runners with stand-ins and no model.

## Test gaps

- The attachment differential test has one message and one one-chunk file on three machines
  over memory: nothing about replacements, several files, carry and keep, uploads by an
  outbound-only author, budgets, restarts or a crash between steps. Where the model and the
  code share a mistaken rule, both agree.
- [The Chrome check](#console-in-chrome) has two desktop viewport sizes: no other browsers,
  touch, on-screen keyboard, screen reader or light mode.
- Interactive sessions, hooks inside a real session, and a real installed configuration.
- Remote Control over a real router, with a sleeping computer, and from a real phone.
- Two physical machines on a LAN, and a machine whose clock is wrong by days.
- Power loss, a kill at arbitrary points, and a database failure during a full pull. On
  macOS the store's commit does not flush the drive's cache ([requirements](REQUIREMENTS.md),
  section 6).
- The chaos runs do not cut a file transfer in the middle of a chunk.
- `install.sh` with a directory or link of another user, and ACLs; `install.ps1`'s ownership
  and junction refusals.
- Throughput and memory. `internal/scale` (build tag `scale`, see its package comment)
  makes large homes and prints tables (`SCALE_DELAY_MS` adds a delay between the machines);
  no test run includes it, and `make vet` builds it. The gate checks query plans
  (D56, D156), not time. Benchmarks (`git grep 'func Benchmark'`) run with
  `go test PACKAGE -run '^$' -bench NAME -benchmem`.
