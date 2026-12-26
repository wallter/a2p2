# a2p2 developer tasks. `make check` is what CI runs.
GO      ?= go
BIN     := bin/a2p2
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: trace build test check fmt vet windows licences lint vuln fuzz e2e review clean release public-check

build:            ## build bin/a2p2
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags '$(LDFLAGS)' -o $(BIN) ./cmd/a2p2

.PHONY: help
help:             ## list the targets
	@awk -F':[^#]*## *' '/^[a-z0-9-]+:.*## / {printf "  %-16s %s\n", $$1, $$2}' Makefile

# The comparisons of the code with the delivery model (internal/model). check
# runs them in the model step, without the race detector, and leaves them out
# of test; make test alone runs everything under race.
MODEL_TESTS := AgreesWithThe(Delivery)?Model
FULL ?= 1

# The race tests with -count=1 -timeout 10m (scripts/gotest.sh; docs/TESTING.md).
.PHONY: fast
test:             ## unit, property and integration tests with the race detector
	GO=$(GO) RACE=1 SKIP='$(if $(APART),$(MODEL_TESTS))' scripts/gotest.sh

fast:             ## cached tests without the race detector (only changed packages re-run; make check before a merge)
	$(GO) test -timeout 10m ./...

fmt:              ## fail if any file is not gofmt-clean
	@out=$$(gofmt -l cmd internal); [ -z "$$out" ] || { echo "gofmt needed:"; echo "$$out"; exit 1; }

vet:              ## go vet, also of the load measurements, which no other check builds
	$(GO) vet ./...
	$(GO) vet -tags scale ./internal/scale

windows:          ## build and vet (test files included) for Windows on amd64 and arm64; running there is the dispatch-only CI job
	GOOS=windows GOARCH=amd64 $(GO) build ./...
	GOOS=windows GOARCH=amd64 $(GO) vet ./...
	GOOS=windows GOARCH=arm64 $(GO) build ./...
	GOOS=windows GOARCH=arm64 $(GO) vet ./...

licences:         ## requirement I4 and D84: allowed direct dependencies, only allowed licences compiled in, THIRD_PARTY_NOTICES.md up to date; scripts/licences.sh --write regenerates it
	scripts/licences.sh

lint:             ## staticcheck, and functions the program cannot reach (scripts/deadcode.sh; needs network)
	$(GO) run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...
	GO="$(GO)" scripts/deadcode.sh

vuln:             ## govulncheck (needs network)
	$(GO) run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...

trace:            ## every requirement has a row in docs/TRACE.md, and every test it names exists
	scripts/trace.sh

.PHONY: recipes
recipes:          ## requirement I3: check examples in public guides, recipes and the skill against MCP schemas and CLI help
	scripts/recipes.sh

.PHONY: docs
docs:             ## the install steps of README and llms.txt agree, every decision has one index row, and the docs' relative links resolve (scripts/docs-check.sh)
	scripts/docs-check.sh

.PHONY: demo-test
demo-test:        ## two loopback exchanges, optionally with A2P2_TEST_PREVIOUS=/path/to/previous
	scripts/demo-test.sh

.PHONY: offline-test
offline-test:     ## I6 on Linux: trace a session and the demo for network calls (strace; A2P2_TEST_CANDIDATE=PATH)
	GO=$(GO) scripts/offline-test.sh

.PHONY: compat
compat:           ## two-version demo with v0.19.0 and the newest tag, both built from git (scripts/compat.sh; under a minute)
	GO=$(GO) scripts/compat.sh

.PHONY: install-test
install-test:     ## install.sh against a fake release in a temporary directory, offline (under a minute)
	scripts/install-test.sh

.PHONY: release-test
release-test:     ## the workflows pin every action by commit; verify-release.sh against a fake release and tag.sh against a throwaway remote, offline (a few seconds)
	scripts/release-test.sh
	scripts/tag-test.sh

public-check:     ## scan every commit's patch, paths and message in RANGE (origin/main..HEAD; release: since the last tag) against $A2P2_PRIVATE_PATTERNS (skips if absent unless A2P2_REQUIRE_PRIVATE_PATTERNS=1)
	scripts/public-check.sh $(RANGE)

.PHONY: pipeline-test
pipeline-test: export MAKE := $(MAKE)
pipeline-test: build ## the gate script, chaos verdicts without Docker, and the e2e runners against fake harnesses
	scripts/gate-test.sh
	python3 scripts/chaos/test_chaos.py
	scripts/e2e/run-test.sh
	scripts/e2e/local-test.sh

.PHONY: browser-test
browser-test: build ## test the console in Chrome with Node and playwright-core (skips, and says so, without them)
	@if command -v node >/dev/null 2>&1; then A2P2_BROWSER_BINARY='$(abspath $(BIN))' node scripts/browser-test.cjs $(STAGES); \
	elif [ "$$A2P2_REQUIRE_BROWSER" = 1 ]; then echo "browser-test: node is not on PATH and A2P2_REQUIRE_BROWSER=1"; exit 1; \
	else echo "gate: skip: node is not on PATH, so the page was not tested in a browser"; fi

.PHONY: web-js
web-js:           ## the web page's script runs in Node against the real handler (skips, and says so, without node)
	scripts/web-js.sh

# The steps of check run at the same time (scripts/gate.sh): one line per
# step with its time, then the full log of any step that failed.
CHECK_STEPS := fmt vet windows licences trace recipes docs web-js install-test release-test demo-test test model pipeline-test
check:            ## everything CI runs except lint/vuln (which need network), steps at the same time
	@scripts/heavy.py scripts/gate.sh $(foreach s,$(CHECK_STEPS),$(s)='$(MAKE) --no-print-directory PKGS=./... APART=1 FULL=0 $(s)')

FUZZ_TARGETS := core.FuzzParseRecord core.FuzzNewRecordRoundTrip core.FuzzParseEntry \
  core.FuzzNewEntryRoundTrip core.FuzzDecodeToken core.FuzzStrictJSON \
  core.FuzzParseManifestAndKey wire.FuzzDecodePullWire wire.FuzzDecodeDialBackAndJoin \
  store.FuzzFileURI daemon.FuzzCheckSDDL display.FuzzEscapeDisplay \
  display.FuzzLabelKey
fuzz: $(FUZZ_TARGETS:%=fuzz-%) ## every fuzz target, FUZZTIME (20s) each; FUZZTIME=10m for a long run, -j4 side by side
# Without -fuzzminimizetime=1x Go spends up to 60 s shrinking each new input
# and counts none of it, so a short run tries almost nothing.
fuzz-%:
	$(GO) test ./internal/$(basename $*) -run '^$$' -fuzz '^$(patsubst .%,%,$(suffix $*))$$' -fuzztime $${FUZZTIME:-20s} -fuzzminimizetime=1x $(FUZZFLAGS)

# The deep random differential tests at other seeds, one after another
# (about two minutes a seed). A failure logs its operations; reduce them
# with A2P2_MODEL_REDUCE=file A2P2_MODEL_MATCH=text go test -run
# TestReduceAFailingSchedule ./internal/node, and A2P2_MODEL_DIRECT=1 for those
# of TestImplementationAgrees. Not part of check.
.PHONY: model-sweep
model-sweep:      ## make model-sweep [SEEDS="1 2 3"]: deep random differential runs per seed; exits 1 if any fails
	@mkdir -p .model-sweep; fail=0; for s in $${SEEDS:-1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20}; do \
	  if A2P2_MODEL_DEEP=1 A2P2_MODEL_SEED=$$s A2P2_MODEL_DUMP=1 $(GO) test -count=1 -timeout 60m \
	    -run '^(TestRealExchangeAgreesWithTheDeliveryModelOnRandomSchedules|TestImplementationAgreesWithTheDeliveryModelOnRandomSchedules)$$' \
	    ./internal/node > .model-sweep/seed-$$s.log 2>&1; then echo "seed $$s ok"; rm -f .model-sweep/seed-$$s.log; \
	  else echo "seed $$s FAILED (.model-sweep/seed-$$s.log)"; fail=1; fi; done; exit $$fail

e2e: build        ## real harnesses, spends model tokens: make e2e HARNESS=claude
	scripts/e2e/run.sh $${HARNESS:-all}

.PHONY: e2e-local
e2e-local: build  ## OpenCode, Hermes, Pi on local Ollama models: make e2e-local HARNESS=opencode MODELS="gemma4:e4b"
	scripts/e2e/local.sh $${HARNESS:-all} $${MODELS:-}

review:           ## independent review of uncommitted changes: make review WHO=sol
	scripts/review.sh $${WHO:-sol}

TARGETS ?= darwin/arm64 darwin/amd64 linux/arm64 linux/amd64 windows/arm64 windows/amd64
release:          ## checked binaries a2p2_<os>_<arch> (.exe on Windows) and SHA256SUMS in dist/ (VERSION=v1.2.3, TARGETS=os/arch)
	@set -e; rm -rf dist; mkdir dist; set --; for t in $(TARGETS); do \
	  os=$${t%/*}; arch=$${t#*/}; ext=""; if [ "$$os" = windows ]; then ext=.exe; fi; \
	  out=dist/a2p2_$${os}_$$arch$$ext; \
	  CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch $(GO) build -trimpath -buildvcs=false -ldflags '$(LDFLAGS)' -o "$$out" ./cmd/a2p2; \
	  set -- "$$@" "$$t" "$$out"; \
	done; \
	$(GO) run ./scripts/checkbuild "$$@"; \
	cd dist; if command -v sha256sum >/dev/null; then sha256sum a2p2_*; else shasum -a 256 a2p2_*; fi > SHA256SUMS

# The same tests on Linux, in a container, without leaving this machine:
# the hosted CI is kept small on purpose (docs/RELEASING.md). The module and
# build caches live in named volumes so a second run is quick.
.PHONY: check-linux prerelease
GO_IMAGE ?= golang:$(shell awk '/^go /{print $$2}' go.mod)
check-linux:      ## go vet and the race tests on Linux in a container (needs Docker)
	scripts/heavy.py docker run --rm -v "$(CURDIR)":/src:ro -v a2p2-gomod:/go/pkg/mod -v a2p2-gocache:/root/.cache/go-build \
	  -w /work $(GO_IMAGE) sh -c 'tar -C /src --exclude=./bin --exclude=./dist --exclude=./.chaos --exclude=./.prerelease --exclude=./.a2p2-dev --exclude=./.claude --exclude=./.git -cf - . | tar -C /work --no-same-owner -xf - && go vet ./... && scripts/gotest.sh'

# The delivery-model tests without the race detector: at their full bounds
# (make model, and prerelease), or at the small ones (FULL=0, as check does).
.PHONY: model
model:            ## the delivery-model tests at full bounds, without the race detector (under a minute alone)
	A2P2_MODEL_FULL=$(FULL) $(GO) test -count=1 -timeout 30m -run '$(MODEL_TESTS)' ./internal/node

# prerelease runs this, since check leaves the race detector out of them.
.PHONY: model-race
model-race:       ## the delivery-model tests at small bounds with the race detector
	GO=$(GO) RACE=1 PKGS=./internal/node RUN='$(MODEL_TESTS)' scripts/gotest.sh

# check, lint, vuln, check-linux, model, model-race, compat, offline-test, fuzz, browser-test and chaos at the same time, each to its
# own log in .prerelease/; on a pass on a clean tree it writes
# .prerelease/stamp, which make tag requires (scripts/prerelease.sh).
prerelease:       ## the local gate before a tag, steps at the same time; writes the stamp make tag needs
	@MAKE='$(MAKE)' scripts/heavy.py scripts/prerelease.sh

.PHONY: tag verify-release
tag:              ## make tag VERSION=v1.2.3: refuses unless make prerelease passed on HEAD, the tree is clean and pushed, and CHANGELOG.md has the section; then tags and pushes
	@[ "$(origin VERSION)" = "command line" ] || { echo "usage: make tag VERSION=v1.2.3"; exit 2; }
	scripts/tag.sh $(VERSION)

verify-release:   ## make verify-release VERSION=v1.2.3: waits for the release workflow, checks assets, checksum and version from this machine (needs gh)
	@[ "$(origin VERSION)" = "command line" ] || { echo "usage: make verify-release VERSION=v1.2.3"; exit 2; }
	scripts/verify-release.sh $(VERSION)

clean:            ## remove bin, dist and the results of the gate, chaos and sweep runs (.prerelease holds the stamp make tag needs)
	rm -rf bin dist .chaos .prerelease .model-sweep

# Chaos: real daemons in Docker containers, killed, paused, disconnected and
# partitioned from a seed (scripts/chaos). TOPOLOGY=mesh (default): every
# node listens but the last. TOPOLOGY=hub: one listening hub and laptops
# that only dial out and cannot reach each other, through scripted
# episodes (hub kills, a laptop split from the hub, a file fetched while
# the hub dies, joins across a hub restart, a removal while cut off).
# BUDGET=SECONDS stops and cleans up a run that takes longer. Needs Docker
# and minutes; not part of check. Logs and the summary go to .chaos/.
.PHONY: chaos
chaos:            ## make chaos [TOPOLOGY=mesh|hub] [NODES=3|6] [SEED=1] [DURATION=90] [BUDGET=s]; exit 1 violation, 2 run failed, 3 inconclusive
	scripts/heavy.py python3 scripts/chaos/chaos.py run --topology $${TOPOLOGY:-mesh} $${NODES:+--nodes $$NODES} --seed $${SEED:-1} \
	  --duration $${DURATION:-90} --budget $${BUDGET:-0}
