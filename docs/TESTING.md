# Testing

Before submitting a change, run `make check` and `make lint` from the
repository root. Lint needs network access. While working, use `make fast`:
no race detector, and packages that did not change come from Go's test cache.
Or run a single scenario below.

| Task | Start here |
|---|---|
| Find a test for a failure | Search the `_test.go` files for the symptom; test names say the scenario. |
| Check a guarantee | Look up its ID in the [requirement register](TRACE.md), then check the [test gaps](#test-gaps). |
| Choose where to add a test | See [coverage by package](#what-the-suite-covers) and [acceptance tests](#acceptance). |
| Try a real exchange locally | Run `make demo-test` or use [two homes on one computer](#two-homes-on-one-computer). |
| Investigate a failed check | See [parallel steps and test runs](#how-make-check-and-make-test-run), [CI](#ci) and [the release run](#the-release-run). |
| Test beyond the default suite | See [chaos runs](#chaos-runs-of-real-daemons), [optional checks](#optional-checks) and [real harness results](HARNESSES.md). |

## Run one scenario

What if the daemon stops after showing an inbox but before the reader
confirms it? Run the [restart test](../internal/node/machine_test.go) for
the [inbox rule](design/06a-inbox.md).

```sh
go test -race -count=1 -run '^TestCrashBetweenShowAndSeenShowsTheEntriesAgain$' ./internal/node
```

Bob sees three messages. After the first restart, all three appear again.
Bob confirms only the first and third with `Seen`. After the next restart,
only the second appears. This is the crash exception in
[delivery requirement D3](REQUIREMENTS.md#delivery).

## Add a scenario

Keep tests in temporary directories so they leave your a2p2 state and harness
configuration alone. Use controlled clocks and seeded randomness for tests
that need to replay the same steps.

For a delivery, ordering, security or compatibility guarantee, name the
test for the scenario: the test names are the list of what is covered.
Update the [requirement register](TRACE.md) when its evidence changes; a
row names at most three tests. Run `make trace` to check the register
against the [requirements](REQUIREMENTS.md) and named tests. This verifies
the references without running the tests. A case nothing tests goes under
[test gaps](#test-gaps).

## How make check and make test run

`make check` runs the [steps listed in the Makefile](../Makefile) in
parallel through [`scripts/gate.sh`](../scripts/gate.sh). These include Go
formatting, `go vet`, Windows builds and vetting,
dependency licences and the allow-list, the requirement register, recipes,
docs, the page script, installer, release scripts, demo and race tests.
The `pipeline-test` step checks [time budgets](../scripts/gate-test.sh)
and [chaos hub verdicts](../scripts/chaos/test_chaos.py) with synthetic
inputs, without Docker.

`make check` runs the whole Go suite with the race detector even when
the shell exports `PKGS` or `RACE=0`. Use `make test PKGS=./internal/web`
for a single package with race detection, or `make fast` for all packages
without it.

The delivery-model tests use small bounds unless `A2P2_MODEL_FULL=1` is set
(exhaustive depth 2 instead of 3, 6 random runs instead of 60, 3 extra seeds
instead of 14), so `make check` and `make fast` do not reach the full ones.
`make model` sets it and runs them without the race detector, and
`make prerelease` includes it.

The heavy targets (`check`, `check-linux`, `prerelease`, `chaos` and
`bench-local`) run through [`scripts/heavy.py`](../scripts/heavy.py). When
`~/.heavy.lock` exists on the machine, they take an exclusive advisory `flock`
on it before starting so heavy runs across worktrees and repositories take
turns; when the default file is absent, they run immediately and create
nothing. Set `HEAVY_LOCK=PATH` to point at another lock file (which must exist)
or `HEAVY_LOCK=` (empty) to skip locking. Nested calls (such as `prerelease`
running `check`) inherit `HEAVY_HELD` and do not deadlock.

The runner prints one line per step as it ends,
with its time, then the full log of every step that failed, and exits
non-zero naming each failed step. A step that exits 0 and prints a line
`gate: skip: REASON` anywhere in its log is printed as `skip  NAME  SECONDS  (REASON)`,
not `ok`, and the last line then reads, for example,
`gate: 10 of 11 steps passed, 1 skipped (web-js) in 80s`. `web-js` does
that when `node` is not on PATH. Only that exact line counts, and a
non-zero exit is a failure whatever the log says.

`make test` ([`scripts/gotest.sh`](../scripts/gotest.sh)) runs every test
once with `-race -count=1 -timeout 30m`,
`-gcflags='modernc.org/...=-d=checkptr=0'`, and `-race=false` on the
translated C runtime/engine packages `modernc.org/libc` and
`modernc.org/sqlite/lib`. Under `-race`, Go enables `checkptr`
pointer-discipline checks and TSAN instrumentation across the pure-Go
C-to-Go SQLite translation; scoping `-d=checkptr=0` to `modernc.org/...`
and `-race=false` to `modernc.org/libc` and `modernc.org/sqlite/lib` keeps
full `-race` and default `checkptr=1` enabled across every `a2p2` package
and the `modernc.org/sqlite` Go driver wrapper (whose Go-side slice/buffer
copies into SQLite remain race-checked). Do not disable `-race` on Go's
`crypto/internal/fips140/...` packages via `-gcflags`: mixing
`-race=false` crypto internals with `-race` callers causes spurious TSAN
false alarms on recycled heap addresses, drops real data-race detection on
caller signature buffers passed to `mldsa.Verify`, and saves nothing at
`-parallel 20` because `internal/node` is bound by
`modernc.org/libc.Xmalloc`'s per-process lock.

Tests within each package run in parallel via `t.Parallel()` with
per-instance hooks and a shared read-only schema fixture in
`internal/node`, so plain `go test -race ./internal/node` and
`go test -race ./...` saturate available cores without external test
sharding. Tests that mutate process-wide state (such as `t.Setenv`,
`os.Stdout`/`os.Stderr`, or package-level timeout variables) omit
`t.Parallel()`. Every listener binds port 0, every directory comes from
`t.TempDir()` or `os.MkdirTemp`, and test data under `testdata/` is only
written with `-update`.

Running the steps together loads the machine more than running them one
after another did, which exposes timing races. Two tests failed that way
in November 2026, and both are fixed:
`TestOverTLSAHeldPullGivesUpItsConcurrencySlot` was told of a hold before
the held request had given up its concurrency slot (`NextHold` now
signals after the slot is given up), and a router-mapping test (removed
with port mapping, D88) needed its fake router to answer within 30 ms.
Two rules follow for tests:

- a hook that tells a test that something happened fires after all of
  it has happened, not when it begins;
- a real-time budget a test must stay within is hundreds of
  milliseconds or more, never tens. A wait that a test expects to run
  out may be short. The dial-back tests use a 300 ms deadline and the
  TLS probe test 2 s.

## Two homes on one computer

To try rooms without a second computer, run two daemons with two homes,
which are two machines to a2p2. Each has its own `A2P2_HOME` (a new
folder, mode 0700, with a short path: a Unix socket path is limited to
about 100 bytes on macOS). Keep the daemons on loopback, and give each
command its home:

```sh
# PORT: a free port, such as 47311
A=$(mktemp -d /tmp/a2p2.XXXXXX); B=$(mktemp -d /tmp/a2p2.XXXXXX)
A2P2_HOME=$A a2p2 net on 127.0.0.1:PORT
A2P2_HOME=$B a2p2 net on --outbound-only
```

### Test two versions on loopback

Run `make demo-test A2P2_TEST_PREVIOUS=/path/to/previous` with a trusted
executable. The test builds the candidate and runs two independent rooms
in parallel. Each build takes a turn as the listening inviter and the
outbound-only joiner. The test checks the running daemon versions, the
question and reply, the handled report and the bytes of a generated file
sent from each build. With v0.7.0 the demo confirms the file request on
the sending machine. Without a previous build, both sides use the
candidate and only one room sends a file.

Both rooms start with a note. The first invite uses the default and the
second uses `--history`. Check the choice in the join preview and the
admin's confirmation. After a new question arrives, the joiner reads
room history. The question must appear in both runs and the earlier
note only in the second. The earlier note should never arrive as new mail.

Each machine gets a fresh home. This exercises the wire protocol and CLI
workflow. Use the [offline test](#optional-checks) to check database
compatibility separately.

[`scripts/demo.sh`](../scripts/demo.sh) does the whole exchange and cleans up after itself
(under `$TMPDIR`, or `/tmp`). Joins, confirms and `net on` ask a person
to type `yes` at a terminal and refuse without one, by design: that is
where the fingerprint is checked, and there is no flag that skips it.
A test types the answer on a pseudo-terminal with
[`scripts/demo_pty.py`](../scripts/demo_pty.py):

```sh
A2P2_HOME=$A python3 scripts/demo_pty.py yes a2p2 net on 127.0.0.1:PORT
```

It runs the command on a pty, types `yes` and Enter each time the output
ends with `Type yes:`, and exits with the command's status. It is a test
tool; an agent must never use it to answer for a person. Stop each daemon
with `A2P2_HOME=$A a2p2 stop` and remove the folders.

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
| `TestInstallLeavesOptionalGuidanceOut` | A dry run writes no files in the scratch home. A fresh install writes only integration files and ownership markers. Pi receives the generated CLI skill. Harness CLIs are simulated. |

### Page script checks

`make web-js` runs `static/app.js` against the real handler with a small
stand-in for the DOM. It builds elements from `static/index.html`. A
missing ID returns null and the `/app.js` script tag must exist. This
check followed a page that never rendered in 0.2.2
(`Cannot access 'roomLabel' before initialization`).

- **Message actions.** Check one Tab stop per toolbar, sender labels,
  arrow wrapping, Home and End in both visual orders, and Ctrl+End
  passing through. Change a message mark while Trace has focus, then
  while editing a draft. Focus stays on Trace and in the editor respectively.
  In a browser, Tab back to the last selected action
  and activate Skip to message editor before the history.
- **File actions.** A local copy offers Download. Pending and partial
  files offer Retry. Missing and unavailable copies offer Fetch.
  Each button names the file and calls the download handler once.
  Reorder two files during a redraw. Restore focus on the same file
  without taking it from a different button.
  Unknown states have no action. Hold the response and request the same
  file twice. Expect one request, focusable but disabled controls and an
  enabled sibling file. Retry after a pending response and a network error.
  A successful response that finishes after sign-out leaves the page closed.
- **First refresh.** Within 15 seconds the script must show the app without
  errors, hide the status line and list exactly the server's room IDs in
  the sidebar. Two rooms with the same label show their IDs. The room
  heading, alice's message in the stream and alice in the agent list must
  all appear.
- **Recipient and draft.** The test calls the script's listeners to open
  the room, select alice, reload history without alice and send. The post
  must still name alice. The local recipient list includes agents before
  they write. A draft and its recipient return together only in the original
  room, even with identical labels. If the draft loses its recipient, the
  page must explain the refusal and send nothing.
- **Search and status.** Search finds a message and resets when switching
  rooms. Synthetic status reports cover waiting, zero context and cost,
  missing token counts, snapshot replacement and a late preview after
  leaving Agents.

This test does not cover layout, styling, real clicks and typing, the
script's own polling or browser behaviour. It skips Windows, where the
harness has not been tried. Without Node, the Go test skips and
`make check` counts `web-js` as skipped. CI has Node and `make prerelease`
requires it.

### Console in Chrome

`make browser-test` builds a2p2 and runs [the browser test](../scripts/browser-test.cjs).
It needs Node with `Promise.withResolvers`, the optional `playwright-core` package, Google Chrome and Python 3 with pseudo-terminal support.
For example, with Playwright Core installed outside the checkout, run

```sh
NODE_PATH=/path/to/node_modules make browser-test
```

Two temporary daemons pair over loopback at each screen size. The CLI
creates the invite and accepts it at a pseudo-terminal. Chrome checks
the joining machine’s full fingerprint, role and history choice on the
approval card. It approves a member without earlier history on desktop
and an admin with earlier history on mobile. A message from the new
machine must appear in the room.

The remaining checks use a temporary home under /tmp and a fresh browser context
at each size. It opens the console in dark mode at 1440 × 900 and
390 × 844. A long agent ID must remain visible below the editor and in
the button’s accessible name while the controls stay on one row.
The test checks rendered Markdown, sends with the button and Enter,
answers a question that arrived during a draft, and approves a synthetic
attachment. The receiving agents check the reply parent and file digest.
With Reply focused, a burst must leave the button in view. A CLI inbox
peek checks that the last message stays unread until Jump to latest.
The unread count leads back to an earlier row. With history limited to
one message, the test opens a preview from the inbox, closes it, marks
it read and checks that an old preview cannot clear a replacement.
After the page closes, a new question must reach a CLI alert wait.
The test ran on Linux with Node 24, Playwright Core 1.62.1 and Chrome 159.
It runs separately from `make check`.

## Chaos runs of real daemons

`make chaos` (`scripts/chaos/chaos.py run`) needs Docker and a few
minutes, and is not part of `make check`. It builds the static Linux
binary into a busybox image of about 17 MB, tagged for the run, and
starts one daemon per container, each the container's main process with
its own home volume, on one user-defined network. The last node runs
`net on --outbound-only`, so it has no inbound route (N1). The room is
formed by real invites, `join` and `confirm`, answered at a
pseudo-terminal inside the containers; the driver checks each
fingerprint against the joiner's node id. The first three nodes are
invited as admins (`--admin`, D113), so the third needs both admins'
confirmations.

Every Docker object a run makes has a name with a random run id and the
label `a2p2chaos.run=<run id>`. A name already in use fails the run
instead of being reused. Cleanup removes only the objects Docker
returned to the run and those with its label, also after SIGINT or
SIGTERM, and a cleanup failure makes the exit status non-zero. `--keep`
leaves them and prints them.

While a fault schedule made from the seed runs, every node's agent sends
numbered room-wide posts, posts that ask for handled reports, replies in
threads, one replace and one withdraw, and reads its inbox and reports
handled what it may. Before replacing or withdrawing, the author waits
up to 45 seconds for another member's agent to be shown the original, so
that the notice path is exercised. The faults are `docker kill -s KILL`
and start, `docker pause` and unpause, `docker network disconnect` and
connect, and a partition into two halves (blackhole routes inside the
containers) with a kill inside it and a heal; extra kills overlap the
others. A kill waits for a driver inbox read in progress on that node
to finish, so the window between showing and confirming (D3's
exception) is not exercised. The schedule is written to `schedule.json`
before anything runs.

A fault counts only once its effect is seen: the process gone with exit
137, the container running again, paused or not, detached from the
network or back on it at its address, or the blackhole routes read back
from each running node (each pair across the split cut on at least one
side). The summary lists faults applied and not applied.

After the heal every node sends once more. The checker then requires:

- on every member, the same records with every field that every machine
  holds alike equal (`ENTRY_SHARED` in `chaos.py`: id, key, version,
  kind, room, author, addressees, parent, thread, created time, text and
  the rest); the fields that describe the reading machine
  (`ENTRY_LOCAL`: `from_this_machine`, `room_label` as shown here,
  `id_shared`, `late`, `skipped`, a page's `text_cut`, file and request
  state) left out of that comparison, and `from_this_machine` true
  exactly when the author is the reading machine; an entry field in
  neither list is a violation, and `TestChaosCheckerKnowsEveryEntryField`
  (in `make check`) keeps both lists equal to `localapi.Entry`; each
  message once; every message a sender accepted; for each, the text, author,
  creation time, parent, thread and addressees the driver sent, and no
  record whose text no workload agent tried to send;
- each author's messages in the author's order in history and in the
  order the inbox showed them; nothing marked late; nothing still waited
  for; no message shown twice; every message for the agent shown;
- every handled report in `trace` on every member;
- the withdrawn message absent from history, absent from every file of
  the store once its one-minute scrub has run (DECISIONS D43), and an
  agent shown it told it was withdrawn and shown no withdrawn text
  after; the replacement in history, last in what each agent was shown,
  and an agent shown the original told it was replaced;
- every daemon running, no exit other than the kills, no panic in any
  log.

A run is inconclusive (exit 3) when any kind of fault was never seen
applied, no applied partition had an accepted send on both sides during
it, a member had no accepted send after the last fault, the run made no
accepted reply, handled report, replace or withdraw, no reader was shown
an original before its replace or withdraw, or an inbox read failed
partway (that member's inbox cannot be checked for completeness). A
violation exits 1, a run that could not be carried out or cleaned up
exits 2. Variables: `NODES`, `SEED`, `DURATION`. Logs, the schedule, a
snapshot and `summary.txt` go to `.chaos/`.

The checker fails when it should, shown on a saved snapshot with
`chaos.py check DIR`: `--drop n3:n1` (n1's records deleted from n3's
copy) gives violations; `--corrupt` (one message's text changed the same
way on every member) gives violations; `--add-field NAME` (an entry
field the checker does not know) and `--flip-local` (one entry's
`from_this_machine` wrong) give violations; `--unverify partition` and
`--empty` (nothing got through) are inconclusive. `run --sabotage
isolate` leaves one node cut off after the heal and fails the run.

### The hub run

`make chaos TOPOLOGY=hub` runs the deployment where every laptop dials
out to one central machine: `n1` listens (the hub, the room's only
admin and no agent of its own), `n2` to `n4` are laptops that run `net on
--outbound-only` and drop each other's packets for the whole run
(blackhole routes, kept through every heal), and `n5`, `n6` are laptops
that join during the run. Everything between laptops goes through the
hub. The laptops are admitted by `--member --history` invites from the
hub. The workload is the mesh run's on every laptop that is a member.
Eight episodes run one after another, the first six in an order from
the seed, each recorded as done only when its effects were seen:

- `kill-member`: a laptop killed and started;
- `split`: one laptop's route to the hub cut for 15 to 25 s while both
  sides write, with the hub killed and started inside the cut;
- `files`: a laptop sends a 9 MiB file (two chunks; a person confirms
  at a pseudo-terminal); once every other laptop's agent was shown the
  message with its file list, the hub is killed, each agent runs `fetch
  --wait 120` while it is down, and the hub is started; each fetched
  copy is hashed on the host against the bytes sent;
- `hub-down`: the hub and a laptop killed together, another laptop
  paused, then all back;
- `hub-offline`: the hub taken off the network for 6 to 12 s;
- `joins`: two invites made; `n5` joins and its request is seen waiting
  on the hub; the hub is killed; `n6` tries to join while it is down; the
  hub is started; `n5`'s request must be listed again with the same id,
  `n6` tries again, and the hub's person approves both;
- `blip`: a laptop's route to the hub cut for 5 to 10 s with nothing
  else happening, then another laptop writes a marker; the summary says
  how long the first took to hold it (recorded, not judged);
- `removal`: a laptop's route to the hub cut, the hub's person removes it
  while it is cut off, the laptop writes two more messages, its route is
  mended and it is restarted (so that it pulls at once, as after a
  sleep), and the run waits 30 s, while every laptop keeps writing, then
  checks with the laptop's own `net check` that it reached the hub. At
  that check no member may hold a message the removed laptop wrote after
  the removal, and the removed laptop may hold no message another laptop
  sent after it. Then the hub invites it again and it must become a
  member. The hub logs a refused machine that is in none of its rooms at
  Debug only, so the run cannot show the refusals themselves; the restart
  and the window stand in for them.

After the episodes everything is healed (the laptops stay cut off from
each other), every member laptop sends once more, and the checks of the
mesh run apply to every member, with two changes: what the removed
laptop wrote or acknowledged between its cut and its return may or may
not be held at the end (but must be held alike everywhere), and an
agent must be shown every message sent from 5 to 10 seconds after it
became a member, except while it was out of the room. Beyond those, the
run is a violation if a join, the removal, the second join, a waiting
request across the restart or a fetch fails, or if any member's member
list differs from the expected one at the end; it is inconclusive if a
kill of the hub or of a laptop, the split with a send on both sides, a
fetch asked for while the hub was down, or the removed laptop's restart
was not seen. `chaos.py check DIR --leak` puts a message
sent after the removal into the removed laptop's copy at the check and
must give a violation.

A person approving on the hub after it restarted is always told
`not_caught_up`: the hub checks the room's log with another member only
by pulling from one, and every member of this room only dials out. The
run's person accepts that risk at once and the summary counts the
overrides (4 in each run on 2026-12-07). A serving-side rule (a pull from
a current member whose advertised heads are all accepted counts as caught
up) is being built separately; once it lands the count should be 0 and
can become a check.

Recorded runs on 2026-11-24, after the store gained `secure_delete` and
its one-minute scrub (DECISIONS D43); every fault of every run was seen
applied, and no withdrawn text was found in any member's files:

| Seed | Nodes | Faults for | Kills | Accepted sends | Handled reports | Notices checked (replace, withdraw) | Settled after heal | Result |
|---|---|---|---|---|---|---|---|---|
| 1 | 3 | 107 s | 8 | 175 | 85 | 2, 2 | 6 s | pass |
| 2 | 3 | 92 s | 5 | 106 | 51 | 3, 1 | 6 s | pass (a first run was inconclusive: the driver's own flag missed the notices; the checker now reads them from the inbox) |
| 3 | 3 | 96 s | 6 | 175 | 78 | 2, 2 | 0 s | pass |
| 4 | 8 | 120 s | 10 | 570 | 732 | 7, 7 | 4 s | pass |
| 5, `--sabotage isolate` | 3 | 55 s | 3 | 45 | 19 | 0, 1 | not settled in 60 s | 34 violations, exit 1 |

Not covered: a real WAN, latency or loss (`tc netem` is not used),
clock skew, a full disk, power loss (a kill -9 leaves the kernel's page
cache intact, so it does not test `synchronous(FULL)`), a crash between
showing and confirming, restores from backup, removals during faults,
and machines on different versions.

## The release run

What each step of `make prerelease` proves, what it costs, and what it
repeats. Times are from 2026-12-07 on the maintainer's Mac (18 CPUs,
Docker with 8 CPUs and 8 GB) shared with other work: "before" is the
baseline run on main at 7469005, "after" is this branch, run twice. The whole run is as long as its
slowest step, `check-linux`: 2282 s and failed before, 999 s and 1054 s
after. The budget is
the wall time past which `scripts/prerelease.sh` stops the step and
fails it (`scripts/gate.sh` `NAME/SECONDS`).

| Step | Proves | Covers | Before | After | Budget | Repeats |
|---|---|---|---|---|---|---|
| `check`: `test` | every Go test once under the race detector on macOS | D1 to D10, T1 to T10, N1 to N3, U, A, L, I rows of TRACE | 1873 s, failed (tests past their 10 s deadlines) | 756 s, passed; 900 s and stopped in a second run while two other worktrees ran their own race tests | 1500 s (whole `check`) | the last `make check` before the push, when HEAD has not moved |
| `check`: `windows`, `vet`, `fmt`, `licences`, `trace`, `recipes`, `release-test`, `web-js` | builds, vets, the register, the allow-list, workflows pinned, the page's script | I3, I4, I5, A3, A4 | 1 to 69 s each | about the same | | CI's `make check` on pull requests |
| `check`: `install-test`, `demo-test` | the installer offline, the two-daemon demo | I1, I2 | 220 s, 18 s (about 60 and 15 s unloaded; slow only because `test` starved them) | 114 s, 14 s (188, 18 s beside the other worktrees) | | `demo-test` repeats a part of the daemon loopback tests through the CLI |
| `model` | the delivery-model tests at full bounds, without the race detector | D1 to D10 | (none) | 48 s alone on the maintainer's Linux machine (2026-12-22) | 600 s | the `test` steps run the same tests at smaller bounds |
| `lint`, `vuln` | staticcheck, govulncheck | code health, known CVEs | 44 s, 25 s | about the same | 300 s each | CI's `make lint` |
| `check-linux` | `go vet` and every race test on Linux | the Linux build and system calls (`tty_linux.go`, sockets, file modes) | 2282 s, failed (the same 10 s deadlines and two 30 m timeouts) | 999 s and 1054 s, passed | 1800 s | the whole `test` step, on another OS; the delivery model and budget tests are the same code on both |
| `chaos` (mesh, 3 nodes) | real daemons kill -9'd, paused, disconnected and split; every member converges | D1, D3, D4, D6, D9, N1 (one outbound node), T9 (three admins) | 391 s: image 105 s (a Go build fighting the tests), containers 28 s, room 40 s, faults 110 s, settle 15 s, snapshot 92 s (75 s of it waiting for the scrub) | 144 s and 155 s, passed: image 4 s (cached layers), room 13 s, settle 2 s | 900 s | its message checks are repeated by the hub run; what only it covers: listeners pulling from listeners, three admins, a split into halves |
| `chaos-hub` (new, 6 nodes) | one hub, laptops that only dial out and cannot reach each other: hub kills, a laptop split from the hub, a file fetched while the hub is down, joins across a hub restart, a removal while cut off | D1 to D6, D9, N1, T3, T5, L1 through the hub alone | (none) | 223 s passed; then 230 s inconclusive (the cut laptop had not written during the split, since fixed), 184 s inconclusive (one inbox read failed, not seen again; its error is now logged), 182 s passed | 1200 s | nothing else runs this topology |

What changed and why:

- The hub run joins the release because it is the deployment the
  project is aimed at, and nothing else exercised a member that can reach
  only one other machine: removal, joins and files had been run through
  a hub only over loopback in Go tests with no faults.
- The chaos runs' fixed waits became polls: the snapshot read the stores'
  files after a fixed 75 s for the scrub and asked every node for every
  handled report again each round; it now polls the files and asks only
  what has not yet arrived, and sets up the containers and rooms in
  parallel.
- Every step has a budget, so a hung step fails the release run instead
  of holding it.
- Nothing was dropped from the release run. The mesh run is the
  candidate if one chaos run has to go: what only it covers is the
  multi-admin room and listener-to-listener pulls, which Go tests cover
  over loopback.

Not covered by any step, most important first:

- A hub restored from a backup or with its disk lost, and two hubs with
  failover; the hub's restore would also hit the not_caught_up rule
  above, which has no automatic way out in this topology.
- Outages longer than the scheduler's back-off ceiling (5 minutes): the
  runs keep every outage under 30 s, so the delay after a long hub outage
  is not measured.
- Machines on different versions in one room, a full disk, clock skew,
  power loss, and a crash between showing and confirming.
- A laptop that is an admin (an outbound-only admin removing another
  laptop through the hub).
- The real harnesses (`make e2e`), by hand before a minor release.

## Acceptance

1. [`TestTwoDaemonsOnLoopbackPairSendReplyAckAndTrace`](../internal/daemon/daemon_test.go) covers messaging with two daemons.
   [`TestJoinOverTLSBetweenTwoMachines`](../internal/peer/join_test.go) covers the join itself.
2. A message reaches three machines over loopback TLS and its handled report
   returns in [`TestOverTLSAMessageReachesThreeMachinesAndItsHandledReportReturns`](../internal/peer/pull_test.go).
3. The seven MCP tool definitions match their [fixture](../internal/mcpshim/testdata/tools.json) and fit the token budget
   in [`TestToolsGolden` and `TestToolDefinitionsFitTheTokenBudget`](../internal/mcpshim/mcpshim_test.go).

## CI

Most testing is local, and the hosted CI is kept small on purpose
([releasing](RELEASING.md#what-is-tested-where)). The
[CI workflow](../.github/workflows/ci.yml) runs one Linux job on qualifying
pull requests. A manual run can select Linux, Windows or both. The
[release workflow](../.github/workflows/release.yml) runs on a pushed
`v*` tag: the paths that trigger a run, the jobs each runs and what
they check are described in [Releasing](RELEASING.md#what-is-tested-where).

Before a tag, a maintainer runs `make prerelease` on their own machine:
`make check`, `make lint`, `make vuln`, `make check-linux`, `make model`
and two `make
chaos` runs (mesh and hub), all at the same time, each to its own
log in `.prerelease/`. It prints one line per step with its time and
exits non-zero naming every failed step; when every step passed on a
clean tree it writes `.prerelease/stamp`. `make check-linux` runs `go vet`
and the same race tests on Linux in a Docker container, so a
macOS machine also tests Linux. On a Linux host whose Go is go.mod's
version, `make check` has already run them, and `make prerelease` skips
`check-linux` unless `A2P2_PRERELEASE_LINUX_DOCKER=1`; the stamp ends in
`linux=host` or `linux=docker`. `make chaos` runs real daemons in Docker
containers through kills, pauses and network splits (see
[Chaos runs of real daemons](#chaos-runs-of-real-daemons)).

## Optional checks

- `make offline-test` checks I6 on Linux with Python 3, GNU timeout and
  `strace` installed. By default it builds from source. It traces the CLI,
  daemon and MCP server in an empty home. The candidate CLI sends a
  message with `--client-ref` and retries it after a daemon restart.
  Fresh candidate MCP sessions also repeat the send before and after
  the restart. Every retry must return the original ID with `already` set.
  The original MCP reader confirms its earlier page and receives one copy alongside
  a fresh post. A second restart tests an open CLI wait, which must
  reconnect and signal once without consuming the message. A filtered
  watcher then signals for that unread message. A third restart must
  leave the watcher quiet through the grouping window, even when a
  post outside its filter arrives. Editing the matching message must
  trigger one more signal. MCP reads and confirms both messages while
  the watcher stays open. The next matching post must wake the watcher
  again and appear once in MCP. Finally the CLI attaches a file. The test
  deletes the source and restarts the daemon. MCP checks the file metadata
  and confirms the page while fetching the file. The test compares the
  saved copy with the original, checks both results for the text and its
  base64 encoding, then verifies the empty inbox with a separate CLI peek.
  The test fails on an IPv4 or IPv6
  connection attempt or send, or a change to the executable's SHA-256.
  It covers that session only. Run it where tracing child processes is allowed.
  The test prints the SHA-256 of each executable it ran. These optional
  arguments take paths to trusted local Linux binaries. The test runs
  copies in temporary homes. You can combine all three.
  - `make offline-test A2P2_TEST_CANDIDATE=bin/a2p2` tests the specified
    build without invoking Go. Use a candidate from current main that
    supports schema checks, combined paging, CLI `--client-ref`, MCP
    `client_ref`, `--listening`
    and watcher replay suppression. Compare its printed
    digest with the file you plan to install.
  - `make offline-test A2P2_TEST_PREVIOUS=/path/to/previous` starts the
    original daemon and MCP server with a compatible build, then switches
    the daemon to the candidate. The original MCP server confirms its
    earlier page, reads both messages and fetches the attachment. It must
    support `fetch` with `seen`. Only older clients may omit the confirmation
    count on fetch.
  - `make offline-test A2P2_TEST_OLD=/path/to/v0.7.0` also creates a separate
    home with an unsupported schema. It checks that the candidate explains
    the refusal, preserves the database, log and identity, and leaves mail
    readable by the original binary.
- `A2P2_MODEL_DEEP=1 go test ./internal/members ./internal/model/delivery ./internal/node`
  uses larger search bounds and includes measurements. The last recorded
  deep membership run took 33 minutes.
- `make model-sweep SEEDS="1 2 3"` runs the deep random differential tests
  of `internal/node` once per seed (`A2P2_MODEL_SEED`), about two minutes a
  seed, and keeps the log of each failing seed in `.model-sweep/`. A
  failure logs its operations; `A2P2_MODEL_REDUCE=<file>
  A2P2_MODEL_MATCH=<text> go test -run TestReduceAFailingSchedule
  ./internal/node` shrinks them to a schedule that still fails that way.
  On 2026-11-24 the deep real-exchange test was swept over seeds 1 to 26
  and the fixed seed. Before the harness was corrected, seeds 1, 2, 4 and
  6 failed (a head counted reachable that a withholding member held; an
  offer cut by a limit of one); after each correction the sweep was run
  again and found the next mismatches of the harness (seeds 5, 7, 8, 10,
  11, 13, 15, 17, 24), each reduced to a scenario in
  `internal/node/pull_seeds_test.go`. It now passes at every one of those
  seeds except 6 (a known gap of the code against the model) and 16 (a gap
  of the comparison); both are named there. The deep implementation test
  (`TestImplementationAgreesWithTheDeliveryModelOnRandomSchedules`) passed
  at seeds 1 to 12.
- `go test ./internal/core -run '^$' -fuzz FuzzParseRecord -fuzztime 20s`
  fuzzes the record parser. Use `FuzzParseEntry` for log entries and
  `FuzzDecodeToken` for invite tokens.
- `make e2e HARNESS=claude` uses a logged-in Claude Code CLI and spends model
  tokens. The end-to-end runner also accepts `codex`, `agy` or `all`. The
  [harness notes](HARNESSES.md) list the versions and runs.
- After `make build`, run `scripts/e2e/run-test.sh` without a model.
  A stand-in for Codex tests a complete run, words printed only in logs,
  a missing token, an unnecessary handling report, unread mail and a failed
  or empty continuation.
- `scripts/e2e/local-test.sh` also runs without a model after a build.
  A stand-in for Pi reads and replies through the real CLI. The runner
  must fail only the handling check until the stand-in also calls `ack`.
  Run `make e2e-local` with local models for real harness results.

## Test gaps

- What the attachment differential test cannot catch: it has one message
  and one small file of one chunk on three machines over memory, so it
  says nothing of replacements, several files, carry and keep modes,
  uploads by an outbound-only author, budgets, restarts or a crash
  between steps; an event lands only at a fetch's first decision, never
  between two chunks of a body (the lease tests above cover that); it
  compares who received the file, not how often or from whom; and where
  the model and the code share a mistaken rule, both agree.
- [The Chrome check](#console-in-chrome) uses two desktop browser
  viewport sizes. Other browsers, touch input, on-screen keyboards,
  screen readers and light mode remain outside its coverage.
- The end-to-end runner after the delivery rewrite, interactive sessions,
  hooks inside a real session (including end-of-turn hooks and Codex and
  Antigravity models seeing hook text), and a real installed configuration.
- Two physical machines on a LAN, packet captures, and a real network with a
  machine whose clock is wrong by days.
- Power loss, a kill at arbitrary points, and a database failure during a full
  pull. Tests cover restarts at chosen points and individual store failures.
  On macOS the store's commit does not flush the drive's cache
  ([requirements](REQUIREMENTS.md), section 6), so a power cut may lose the
  last sends.
- The secrets model's random schedules run against the model, not the code.
- The chaos runs do not cut a file transfer in the middle of a chunk.
- `install.sh`: a directory or link owned by another user (needs a second
  account) and ACLs. `install.ps1`: the ownership and junction refusals.
- End-to-end throughput and memory. There are membership benchmarks and
  measurements of request and response bytes, including
  `TestPullSizesInASixtyFourMachineRoomAfterThirtyDaysOfDailyRestarts`.
  The signature memo (D85), measured on 2026-12-07 on an M5 Pro under a
  shared load of about 20 to 40, `internal/bench` before and after built
  side by side and run alternately six times (medians): a full composite
  verification 506 µs before, 512 µs after (the memo's hash and insert);
  the same bytes verified again 505 µs before, 4.9 µs after; a record's
  sign and self-check 1.04 ms and 1.05 ms; an in-process 200 B send
  1.49 ms and 1.48 ms. In counts, a peer offered back 20 of its own
  records checked all 20 in full before and none after
  (`TestRecordsOfferedBackToTheirAuthorAreNotCheckedInFullAgain`).
  `make bench-local` measures real daemons but is not in the gate. The
  gate checks only query plans, not time:
  `TestPerRecordLookupsSeekOnTheirKeyNotOnTheWholeRoom` (D56) requires
  every step over `records`, including the withdraw guard's subquery, of
  the lookups for a stored record's dependants and withdraws, what refers
  to a message, its replies, its thread and its root, to be an index
  search on the key. The pull summary no longer reads the room's records
  (`internal/store/summary.go`); its cost by history is measured, not
  gated, by `go test -tags bench -run TestBenchPullHistory ./internal/node/`.
  `TestPruningAndMissingTextSeekTheirIndexes` checks that pruning and
  `sqlMissingPairs` seek `records_expiry` and that `sqlMissingBetween` uses
  the `records_missing` partial covering index with no temp B-tree (D156).
  `TestMissingBetweenPagesByDateThenIDWithinTheWindow` checks the cursor when
  dates tie. Missing-text searches skip both live and expired history.
  Run `go test ./internal/node -run '^$' -bench '^BenchmarkPullOpening$' -benchmem`
  to measure opening response checks, observation rows and selection of
  differing authors for 4, 64 and 1,024 authors. Half have records.
  This excludes storage, transport and subsequent detail requests.
  Run `go test ./internal/node -run '^$' -bench '^BenchmarkWait(Rearm|Changed|Fingerprint)$' -benchmem`
  to measure report tracking after the inbox scan. The quiet case checks
  1,024 messages. The changed cases edit the first of 1,024 or 16,384
  messages and include preparing the next mark. Fingerprint isolates
  the batch ID calculation for 1, 16, 1,024 and 16,384 matches. Check
  that allocations stay constant as the batch grows.
  Run `go test ./internal/node -run '^$' -bench '^BenchmarkWaitMark(Fanout|Pressure)$' -benchmem`
  to measure the cache in isolation. Fanout measures a single report at
  14, 100 and 1,400 watchers. Pressure times eviction from a full cache
  when a new report displaces 1, 2, 16 or 1,400 small sets. Both exclude
  inbox reads, transport and adapter time.
  Run `go test ./internal/node -run '^$' -bench '^Benchmark(LongThread|BranchPage)$' -benchmem`
  to compare first, middle and final page costs and default recipient
  selection on a 512-message thread. The branch benchmark reads a middle
  page in both a chain and a set of direct replies. Both use a 4 KiB budget
  with a fixed allowance for metadata. MCP measures the actual JSON.
  `Writers` and the inbox's walk of unread stream tails
  still grow with a room's history or its unread backlog, and nothing
  bounds their time.
