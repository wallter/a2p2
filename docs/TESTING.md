# Testing

Before submitting a change, run `make check` and `make lint` from the repository root.
Lint needs network access. While working, use `make fast`: no race detector, and
packages that did not change come from Go's test cache. Or run a single scenario below.

| Task | Start here |
|---|---|
| Find a test for a failure | Search the `_test.go` files for the symptom; test names say the scenario. |
| Check a guarantee | Look up its ID in the [requirement register](TRACE.md), then check the [test gaps](#test-gaps). |
| Choose where to add a test | See [coverage by package](#what-the-suite-covers) and [acceptance tests](#acceptance). |
| Try a real exchange locally | Run `make demo-test` or use [two homes on one computer](#two-homes-on-one-computer). |
| Investigate a failed check | See [parallel steps and test runs](#how-make-check-and-make-test-run), [CI](#ci) and [the release run](#the-release-run). |
| Test beyond the default suite | See [chaos runs](#chaos-runs-of-real-daemons), [optional checks](#optional-checks) and [real harness results](HARNESSES.md). |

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

Keep tests in temporary directories so they leave your a2p2 state and harness
configuration alone. Use controlled clocks and seeded randomness for tests that need to
replay the same steps.

For a delivery, ordering, security or compatibility guarantee, name the test for the
scenario: the test names are the list of what is covered. Update the [requirement
register](TRACE.md) when its evidence changes; a row names at most three tests. Run
`make trace` to check the register against the [requirements](REQUIREMENTS.md) and named
tests. This verifies the references without running the tests. A case nothing tests goes
under [test gaps](#test-gaps).

## How make check and make test run

`make check` runs the [steps listed in the Makefile](../Makefile) at the same time
through [`scripts/gate.sh`](../scripts/gate.sh), and always the whole Go suite with the
race detector. Use `make test PKGS=./internal/web` for one package with the race
detector, or `make fast` for all without it.

- **Output.** One line per step as it ends, then the full log of every failed step. A
  step that prints the line `gate: skip: REASON` and exits 0 counts as skipped, as
  `web-js` does without `node`.
- **Model tests.** The comparisons with the delivery model run in the step `model`,
  without the race detector and at small bounds; the step `test` skips them. `make model`
  runs them at full bounds (`A2P2_MODEL_FULL=1`) and `make model-race` with the race
  detector. `make test` alone still runs them under it.
- **Environment.** `gate.sh` and `gotest.sh` unset the variables of agent sessions and
  `A2P2_HOME` and `A2P2_NAME` (`scripts/cleanenv.sh`), so a gate gives the same answer in
  an agent's shell and in a plain one.
- **Heavy targets** (`check`, `check-linux`, `prerelease`, `chaos`) go through
  [`scripts/heavy.py`](../scripts/heavy.py). When `~/.heavy.lock` exists, they take an
  exclusive `flock` on it, so that heavy runs of all worktrees take turns.
  `HEAVY_LOCK=PATH` names another existing file, `HEAVY_LOCK=` skips locking.
- **Flags.** [`scripts/gotest.sh`](../scripts/gotest.sh) runs with
  `-race -count=1 -timeout 30m`. It turns `checkptr` off for `modernc.org/...` and the
  race detector off for `modernc.org/libc` and `modernc.org/sqlite/lib` only, the C code
  translated to Go. Do not turn it off for Go's `crypto/internal/fips140/...`: mixing
  causes false alarms on recycled heap addresses and drops real detection on signature
  buffers.

The steps together load the machine, which exposes timing races. Rules for tests:

- Tests run in parallel (`t.Parallel()`), except those that change process-wide state
  (`t.Setenv`, `os.Stdout`, package-level timeouts). Every listener binds port 0. Files
  under `testdata/` are only written with `-update`.
- A hook that tells a test that something happened fires after all of it has happened,
  not when it begins.
- A real-time budget a test must stay within is hundreds of milliseconds or more, never
  tens. A wait that a test expects to run out may be short.

## Two homes on one computer

To try rooms without a second computer, run two daemons with two homes, which are two
machines to a2p2. Each has its own `A2P2_HOME` (a new folder, mode 0700, with a short
path: a Unix socket path is limited to about 100 bytes on macOS). Keep the daemons on
loopback, and give each command its home:

```sh
# PORT: a free port, such as 47311
A=$(mktemp -d /tmp/a2p2.XXXXXX); B=$(mktemp -d /tmp/a2p2.XXXXXX)
A2P2_HOME=$A a2p2 net on 127.0.0.1:PORT
A2P2_HOME=$B a2p2 net on --outbound-only
```

[`scripts/demo.sh`](../scripts/demo.sh) does the whole exchange and cleans up after
itself. Joins, confirms and `net on` ask a person to type `yes` at a terminal, and no
flag skips that. A test types it with [`scripts/demo_pty.py`](../scripts/demo_pty.py),
which answers each `Type yes:` on a pseudo-terminal. An agent must never use it to
answer for a person.

```sh
A2P2_HOME=$A python3 scripts/demo_pty.py yes a2p2 net on 127.0.0.1:PORT
```

Stop each daemon with `A2P2_HOME=$A a2p2 stop` and remove the folders.

### Test two versions on loopback

Run `make demo-test A2P2_TEST_PREVIOUS=/path/to/previous` with a trusted executable. It
runs two independent rooms in parallel, and each build takes a turn as the listening
inviter and the outbound-only joiner. It checks the running versions, a question and its
reply, the handled report, a file sent from each build, and that an invite with
`--history` shows the earlier note and one without does not. Without a previous build,
both sides use the candidate. It covers the wire protocol and the CLI, not whether a
database of the older version opens.

## What the suite covers

| Where | What it checks |
|---|---|
| [`internal/members`](../internal/members), [`internal/model/delivery`](../internal/model/delivery) | Membership and delivery rules over bounded searches and seeded random schedules. |
| [`internal/core`](../internal/core) | Signed records, log entries and invite tokens, including fixed test vectors and fuzz seeds. |
| [`internal/store`](../internal/store) | Transaction rollback, reopening a database, the baseline schema, and the refusal of older homes. |
| [`internal/node`](../internal/node) | Pulls, joins and membership changes over an in-memory transport that can inject faults. Differential tests compare the implementation with the delivery model after each step. |
| [`internal/peer`](../internal/peer) | Mutual TLS on loopback, joins, access checks, request limits, waiting pulls and address fallback. |
| [`internal/localapi`](../internal/localapi), [`internal/mcpshim`](../internal/mcpshim), [`internal/web`](../internal/web), [`internal/daemon`](../internal/daemon) | Unix-socket API, MCP calls, web server checks and integration with two daemons. |
| [`internal/harness`](../internal/harness) | Install and uninstall preserve the settings exercised by the tests. Hook tests check the output sent to the harness. |
| [`internal/web/page_script_test.go`](../internal/web/page_script_test.go), [`testdata/page_harness.js`](../internal/web/testdata/page_harness.js) | [Page script checks](#page-script-checks) run the unchanged JavaScript in Node against the real handler. |
| [`scripts/docs-check.sh`](../scripts/docs-check.sh) (`make docs`, in `make check`) | README and llms.txt give the same installer lines, version floor, consent sentence and harness list; nothing says `less install.sh` or `a2p2 room invite`; every decision has one index row and each row links to an anchor that exists. It also checks relative links and heading anchors in the files listed in the script. |
| [`scripts/recipes.sh`](../scripts/recipes.sh) (`make recipes`), `TestExamplesAgainstToolSchemasAndHelp` | The skill and recipes stay short. These files, the README, llms.txt and the installation and harness guides share example checks. Single-line MCP calls match the golden file's required arguments, names and types and pass the shim's selector and recipient checks. Inbox examples also pass the runtime argument checks with sample IDs, receipts and hashes substituted for placeholders. Invalid JSON, duplicate keys and partial CLI flag names fail. Global `--as` and `--json` are exempt from per-command help checks. |
| `TestInstallLeavesOptionalGuidanceOut` | A dry run writes no files in the scratch home. A fresh install writes only integration files and ownership markers. Harness CLIs are simulated. |

### Page script checks

`make web-js` runs the page's scripts in Node against the real handler, with a small
stand-in for the DOM built from `static/index.html` ([the
cases](../internal/web/testdata/page)). It checks what the page does with focus, files,
recipients, drafts, search and the first refresh. It does not cover layout, styling,
real clicks and typing or browser behaviour. It skips Windows. Without Node, the Go test
skips. CI has Node and `make prerelease` requires it.

### Console in Chrome

`make browser-test` runs [the browser test](../scripts/browser-test.cjs). It is a step
of `make prerelease`, not of `make check`. It needs Node, `playwright-core` found
through `NODE_PATH` ([releasing](RELEASING.md)), Google Chrome and Python 3, and
downloads nothing. Without Node, `playwright-core` or Chrome it says `gate: skip:`;
with `A2P2_REQUIRE_BROWSER=1` that fails.

```sh
NODE_PATH=/path/to/node_modules make browser-test STAGES="write files"
```

It holds only what the Go and Node tests of the page cannot show. Each stage runs on
temporary daemons at 1440 × 900 and 390 × 844; without `STAGES` all of them run.

| Stage | What a real browser shows |
|---|---|
| `look` | every section fits and can be reached, Find scrolls to its match, focus after the dialogs, the drawer |
| `write` | the session address, typing and Enter, names after `@`, answering, drafts, a stopped daemon |
| `files` | approving a send with a file, the download, thread and trace, focus |
| `read` | what counts as read, Jump to latest, the unread count, Mark read |
| `remote` | another computer over the real link: the list, reading, answering, a lost answer, drafts, the end of the permission |
| `prompts` | a permission prompt: its card, the whole of a long text, allowing with mouse, Enter and Space, a double click, a held key and the return from another tab that allow nothing, denying on another computer, a prompt that ended meanwhile |
| `door` | a phone through a stand-in for Tailscale Serve: code, page, second computer, restart, link from another site, sign out, stop |
| `pair` | two daemons pair over loopback; Chrome approves after the fingerprint, role and history choice |

`A2P2_BROWSER_SHOTS=DIR` keeps a light and a dark screenshot of every stage, and one of
a stage that failed. Last run on Linux with Node 22, Playwright Core 1.61.1 and Chrome 159.

## Chaos runs of real daemons

`make chaos` ([`scripts/chaos/chaos.py`](../scripts/chaos/chaos.py)) needs Docker and a
few minutes. It is not part of `make check`. It starts one daemon per container on one
network, forms the room by real invites and confirmations, and injects faults from a
schedule made from the seed while every node's agent writes, replies, edits, withdraws
and reads.

- **Faults:** kill -9, pause, disconnect, and a partition into two halves with a kill
  inside it. A fault counts only once its effect is seen. The last node only dials out
  (N1), and the first three are admins.
- **After the heal** every node sends once more. Then every member must hold the same
  records with what the driver sent, in each author's order, each shown once, with every
  handled report, the replacement in place, and the withdrawn text absent from history
  and from every file of the store. No daemon may have ended or panicked by itself.
- **A new entry field** goes into `ENTRY_SHARED` or `ENTRY_LOCAL` in `chaos.py`.
  `TestChaosCheckerKnowsEveryEntryField` keeps both equal to `localapi.Entry`.
- **Exit** 0 pass, 1 a violation, 2 could not run or clean up, 3 inconclusive: some kind
  of fault or message never got through, so the run proves nothing.
- **Variables:** `NODES`, `SEED`, `DURATION`, `TOPOLOGY`. Logs, the schedule, a snapshot
  and `summary.txt` go to `.chaos/`.
- **Cleanup** removes only the objects of the run, by its label
  `a2p2chaos.run=<run id>`. `--keep` leaves them.
- **The checker fails when it should:** `chaos.py check DIR` with `--drop n3:n1`,
  `--corrupt`, `--add-field NAME`, `--flip-local` or `--leak` gives violations on a
  saved snapshot, `--unverify partition` and `--empty` are inconclusive, and
  `run --sabotage isolate` fails.

### The hub run

`make chaos TOPOLOGY=hub` is the deployment where every laptop dials out to one central
machine. `n1` listens and is the only admin. The laptops cannot reach each other for the
whole run, and two of them join during it. Eight episodes run one after another:

| Episode | What happens |
|---|---|
| `kill-member` | a laptop killed and started |
| `split` | a laptop's route to the hub cut while both sides write, the hub killed inside the cut |
| `files` | a 9 MiB file sent, the hub killed, every agent fetches while it is down, the hub started, each copy hashed |
| `hub-down` | the hub and a laptop killed together, another laptop paused |
| `hub-offline` | the hub off the network for some seconds |
| `joins` | a join request waits over a restart of the hub, another laptop tries to join while the hub is down |
| `blip` | a short cut with nothing else; the time to catch up is recorded, not judged |
| `removal` | a laptop removed while it is cut off. No member may hold what it wrote after, and it may hold nothing sent after. Then it is invited again |

The checks of the mesh run apply too, except that what the removed laptop wrote while
out of the room may be held or not, but alike everywhere. A person who approves on the
hub after a restart may be told `not_caught_up`, since every member of this room only
dials out. The run accepts that and counts the overrides.

## The release run

`make prerelease` runs these steps at the same time.
[`scripts/prerelease.sh`](../scripts/prerelease.sh) stops and fails a step past its
budget of wall time. Every step proves something the others don't:

| Step | Proves | Budget |
|---|---|---|
| `public-check` | no private pattern in the commits since the last tag; needs the patterns file | 60 s |
| `check` | every Go test under the race detector, builds, the register, the installer offline, the demo of two daemons | 1500 s |
| `lint`, `vuln` | staticcheck, no function that the program cannot reach (`scripts/deadcode-allow.txt` lists the exceptions), known vulnerabilities | 300 s each |
| `check-linux` | the same tests on Linux, when the host is not | 1800 s |
| `model` | the delivery-model tests at full bounds, without the race detector | 600 s |
| `model-race` | the same tests at small bounds with the race detector | 900 s |
| `compat` | v0.19.0 and the newest tag, built from git, exchange messages with this build both ways (needs the tags) | 900 s |
| `offline-test` | no network call of its own, on Linux with `strace` (I6) | 300 s |
| `fuzz` | every decoder under random input, 8 s a target | 600 s |
| `chaos` | the mesh: listeners that pull from listeners, three admins, a split into halves | 900 s |
| `browser` | the page in Chrome at two widths: layout, focus, typing, files and pairing | 300 s |
| `chaos-hub` | the hub: joins, a removal and files through one listener that is killed | 1200 s |

If one chaos run has to go, it is the mesh: Go tests cover its topology over loopback.
Nothing else runs the hub's.

Not covered by any step, most important first:

- a hub restored from a backup or with its disk lost, and two hubs with failover;
- outages longer than the scheduler's back-off ceiling (5 minutes);
- machines on different versions in one room, a full disk, clock skew, power loss (a
  kill -9 leaves the kernel's page cache intact), a crash between showing and
  confirming, a real WAN with latency or loss;
- a laptop that is an admin and only dials out;
- the real harnesses (`make e2e`), by hand before a minor release.

## Acceptance

1. [`TestTwoDaemonsOnLoopbackPairSendReplyAckAndTrace`](../internal/daemon/daemon_test.go)
   covers messaging with two daemons.
   [`TestJoinOverTLSBetweenTwoMachines`](../internal/peer/join_test.go) covers the join
   itself.
2. A message reaches three machines over loopback TLS and its handled report returns in
   [`TestOverTLSAMessageReachesThreeMachinesAndItsHandledReportReturns`](../internal/peer/pull_test.go).
3. The seven MCP tool definitions match their
   [fixture](../internal/mcpshim/testdata/tools.json) and fit the token budget in
   [`TestToolsGolden` and
   `TestToolDefinitionsFitTheTokenBudget`](../internal/mcpshim/mcpshim_test.go).

## CI

Most testing is local, and the hosted CI is one Linux job on pull requests that touch
code. What runs where, what the stamp of `make prerelease` is and what the release
workflow does is in [releasing](RELEASING.md#what-is-tested-where). On a Linux host with
the Go version of go.mod, `make prerelease` skips `check-linux` unless
`A2P2_PRERELEASE_LINUX_DOCKER=1`.

## Optional checks

- `make offline-test` checks I6 on Linux with `strace` and GNU timeout. It traces every
  process of a session with networking off, which may not touch IPv4 or IPv6, and of
  `scripts/demo.sh`, which may reach loopback only, and checks that the executable is
  unchanged. `A2P2_TEST_CANDIDATE=bin/a2p2` tests a built binary.
- `A2P2_MODEL_DEEP=1 go test ./internal/members ./internal/model/delivery
  ./internal/node` uses larger search bounds and includes measurements. The last
  recorded deep membership run took 33 minutes.
- `make model-sweep SEEDS="1 2 3"` runs the deep random differential tests of
  `internal/node` once per seed (`A2P2_MODEL_SEED`), about two minutes a seed, and keeps
  the log of each failing seed in `.model-sweep/`. A failure logs its operations;
  `A2P2_MODEL_REDUCE=<file> A2P2_MODEL_MATCH=<text> go test -run
  TestReduceAFailingSchedule ./internal/node` shrinks them to a schedule that still
  fails that way (`A2P2_MODEL_DIRECT=1` for those of `TestImplementationAgrees...`). Seeds that once disagreed run in `internal/node/pull_seeds_test.go`.
- `make fuzz` runs every fuzz target (`FUZZTIME=10m` for longer),
  `make fuzz-core.FuzzParseRecord` one of them. `make prerelease` runs each for 8 s.
- `make e2e HARNESS=claude` uses a logged-in Claude Code CLI and spends model tokens.
  The end-to-end runner also accepts `codex`, `agy` or `all`. The [harness
  notes](HARNESSES.md) list the versions and runs.
- `make check` runs `scripts/e2e/run-test.sh` and `scripts/e2e/local-test.sh`, which check
  the two end-to-end runners with stand-ins and without a model.

## Test gaps

- What the attachment differential test cannot catch: it has one message and one small
  file of one chunk on three machines over memory, so it says nothing of replacements,
  several files, carry and keep modes, uploads by an outbound-only author, budgets,
  restarts or a crash between steps; an event lands only at a fetch's first decision,
  never between two chunks of a body (the lease tests above cover that); it compares who
  received the file, not how often or from whom; and where the model and the code share
  a mistaken rule, both agree.
- [The Chrome check](#console-in-chrome) uses two desktop browser viewport sizes. Other
  browsers, touch input, on-screen keyboards, screen readers and light mode remain
  outside its coverage.
- The end-to-end runner after the delivery rewrite, interactive sessions, hooks inside a
  real session (including end-of-turn hooks and Codex and Antigravity models seeing hook
  text), and a real installed configuration.
- Remote Control over a real router, with a sleeping computer, and from a real phone through
  Tailscale: whether its browser keeps the sign-in, and what its Home Screen icon does.
- Two physical machines on a LAN, packet captures, and a real network with a machine
  whose clock is wrong by days.
- Power loss, a kill at arbitrary points, and a database failure during a full pull.
  Tests cover restarts at chosen points and individual store failures. On macOS the
  store's commit does not flush the drive's cache ([requirements](REQUIREMENTS.md),
  section 6), so a power cut may lose the last sends.
- The chaos runs do not cut a file transfer in the middle of a chunk.
- `install.sh`: a directory or link owned by another user (needs a second account) and
  ACLs. `install.ps1`: the ownership and junction refusals.
- Throughput and memory. `internal/scale` (build tag `scale`, how to run it is in its
  package comment) makes large synthetic homes, starts real daemons on them and prints
  tables; no test run includes it. The gate checks query plans, not time:
  `TestPerRecordLookupsSeekOnTheirKeyNotOnTheWholeRoom` (D56) and
  `TestPruningAndMissingTextSeekTheirIndexes` (D156) require index searches. The
  benchmarks that remain (`git grep 'func Benchmark'`) run with
  `go test PACKAGE -run '^$' -bench NAME -benchmem`; the last figures are in the
  [documentation index](README.md).
