# a2p2 developer tasks. `make check` is what CI runs.
GO      ?= go
BIN     := bin/a2p2
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: trace build test check fmt vet windows licences lint vuln fuzz e2e review clean release public-check

build:            ## build bin/a2p2
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags '$(LDFLAGS)' -o $(BIN) ./cmd/a2p2

# The race tests with -count=1 -timeout 30m. Packages whose tests take 20
# seconds or more by scripts/test-timings.tsv run as SHARDS processes of
# one compiled test binary (scripts/gotest.sh; docs/TESTING.md). SHARDS
# defaults to the number of CPUs, at most 12.
.PHONY: test-timings
test:             ## unit, property and integration tests with the race detector, slow packages sharded [SHARDS=n]
	GO=$(GO) RACE=1 scripts/gotest.sh

# Without the race detector more shards fit: most tests wait, not compute.
.PHONY: quick
quick:            ## the same tests without the race detector, for a look while changing code; make check before a merge
	GO=$(GO) RACE=0 SHARDS=$${SHARDS:-24} scripts/gotest.sh

test-timings:     ## run the tests and rewrite scripts/test-timings.tsv, by which the shards are balanced
	GO=$(GO) RACE=1 PKGS=./... TIMINGS_OUT=scripts/test-timings.tsv scripts/gotest.sh

fmt:              ## fail if any file is not gofmt-clean
	@out=$$(gofmt -l cmd internal); [ -z "$$out" ] || { echo "gofmt needed:"; echo "$$out"; exit 1; }

vet:
	$(GO) vet ./...

.PHONY: crypto-imports
crypto-imports:   ## D75: no file outside tests imports crypto/ed25519 or crypto/sha256 without a stated reason
	scripts/crypto-imports.sh

windows:          ## build and vet (test files included) for Windows on amd64 and arm64; running there is the dispatch-only CI job
	GOOS=windows GOARCH=amd64 $(GO) build ./...
	GOOS=windows GOARCH=amd64 $(GO) vet ./...
	GOOS=windows GOARCH=arm64 $(GO) build ./...
	GOOS=windows GOARCH=arm64 $(GO) vet ./...

licences:         ## requirement I4 and D84: allowed direct dependencies, only allowed licences compiled in, THIRD_PARTY_NOTICES.md up to date; scripts/licences.sh --write regenerates it
	scripts/licences.sh

lint:             ## staticcheck (run without installing; needs network)
	$(GO) run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...

vuln:             ## govulncheck (needs network)
	$(GO) run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...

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
offline-test:     ## trace a Linux session from source or A2P2_TEST_CANDIDATE=PATH (Python 3, strace and GNU timeout)
	GO=$(GO) python3 -I scripts/offline-test.py

.PHONY: install-test
install-test:     ## install.sh against a fake release in a temporary directory, offline (under a minute)
	scripts/install-test.sh

.PHONY: release-test
release-test:     ## the workflows pin every action by commit; verify-release.sh against a fake release, offline (a few seconds)
	scripts/release-test.sh

public-check:     ## scan every commit's patch, paths and message in origin/main..HEAD against $A2P2_PRIVATE_PATTERNS (skips if absent unless A2P2_REQUIRE_PRIVATE_PATTERNS=1)
	scripts/public-check.sh

.PHONY: pipeline-test
pipeline-test: export MAKE := $(MAKE)
pipeline-test:    ## gate budgets, chaos verdicts and network benchmark counts without Docker
	scripts/gate-test.sh
	scripts/gotest-test.sh
	python3 scripts/chaos/test_chaos.py
	python3 scripts/bench-net/test_bench_net.py

.PHONY: browser-test
browser-test: build ## test the console in Chrome with Node and playwright-core
	node scripts/browser-test.cjs

.PHONY: web-js
web-js:           ## the web page's script runs in Node against the real handler (skips, and says so, without node)
	scripts/web-js.sh

# The steps of check run at the same time (scripts/gate.sh): one line per
# step with its time, then the full log of any step that failed.
CHECK_STEPS := fmt vet crypto-imports windows licences trace recipes docs web-js install-test release-test demo-test test pipeline-test
check:            ## everything CI runs except lint/vuln (which need network), steps at the same time
	@scripts/gate.sh $(foreach s,$(CHECK_STEPS),$(s)='$(MAKE) --no-print-directory PKGS=./... $(s)')

fuzz:             ## short fuzz smoke run across all native fuzz targets; FUZZTIME=10m for a long one
	$(GO) test ./internal/core -run '^$$' -fuzz '^FuzzParseRecord$$' -fuzztime $${FUZZTIME:-20s}
	$(GO) test ./internal/core -run '^$$' -fuzz '^FuzzParseEntry$$' -fuzztime $${FUZZTIME:-20s}
	$(GO) test ./internal/core -run '^$$' -fuzz '^FuzzDecodeToken$$' -fuzztime $${FUZZTIME:-20s}
	$(GO) test ./internal/core -run '^$$' -fuzz '^FuzzStrictJSON$$' -fuzztime $${FUZZTIME:-20s}
	$(GO) test ./internal/core -run '^$$' -fuzz '^FuzzParseManifestAndKey$$' -fuzztime $${FUZZTIME:-20s}
	$(GO) test ./internal/node -run '^$$' -fuzz '^FuzzDecodePullWire$$' -fuzztime $${FUZZTIME:-20s}
	$(GO) test ./internal/node -run '^$$' -fuzz '^FuzzDecodeDialBackAndJoin$$' -fuzztime $${FUZZTIME:-20s}
	$(GO) test ./internal/store -run '^$$' -fuzz '^FuzzFileURI$$' -fuzztime $${FUZZTIME:-20s}
	$(GO) test ./internal/daemon -run '^$$' -fuzz '^FuzzCheckSDDL$$' -fuzztime $${FUZZTIME:-20s}
	$(GO) test ./internal/display -run '^$$' -fuzz '^FuzzEscapeDisplay$$' -fuzztime $${FUZZTIME:-20s}
	$(GO) test ./internal/display -run '^$$' -fuzz '^FuzzLabelKey$$' -fuzztime $${FUZZTIME:-20s}

# The overhead benchmark (internal/bench, build tag bench): real daemons
# from bin/a2p2 in throwaway /tmp homes, loopback only; about 30 minutes
# for two runs. BENCH_ARGS=--quick for a smoke run. Not part of check.
.PHONY: bench-local
bench-local:      ## local send, send-to-visible, MCP shim, two daemons, scale, micro parts and a profile [BENCH_ARGS=--quick]
	GO=$(GO) scripts/bench.sh $(BENCH_ARGS)

# The network benchmark (scripts/bench-net): daemons in Docker containers on
# a private network, links shaped with tc netem; about 35 minutes, or five
# with BENCH_ARGS=--quick. Results in .bench-net/ (git-ignored). Not part of check.
.PHONY: bench-net
bench-net:        ## throughput and latency between machines in Docker: delay, loss, rate, size, members, files [BENCH_ARGS=--quick]
	scripts/bench-net.sh $(BENCH_ARGS)

# The deep random differential tests at other seeds, one after another
# (about two minutes a seed). A failure logs its operations; reduce them
# with A2P2_MODEL_REDUCE=file A2P2_MODEL_MATCH=text go test -run
# TestReduceAFailingSchedule ./internal/node. Not part of check.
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

release:          ## checked binaries a2p2_<os>_<arch> (.exe on Windows) and SHA256SUMS in dist/ (VERSION=v1.2.3 to name it)
	@set -e; rm -rf dist; mkdir dist; set --; for t in darwin/arm64 darwin/amd64 linux/arm64 linux/amd64 windows/arm64 windows/amd64; do \
	  os=$${t%/*}; arch=$${t#*/}; ext=""; if [ "$$os" = windows ]; then ext=.exe; fi; \
	  out=dist/a2p2_$${os}_$$arch$$ext; \
	  CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch $(GO) build -trimpath -ldflags '$(LDFLAGS)' -o "$$out" ./cmd/a2p2; \
	  set -- "$$@" "$$t" "$$out"; \
	done; \
	$(GO) run ./scripts/checkbuild "$$@"; \
	cd dist; if command -v sha256sum >/dev/null; then sha256sum a2p2_*; else shasum -a 256 a2p2_*; fi > SHA256SUMS

# The same tests on Linux, in a container, without leaving this machine:
# the hosted CI is kept small on purpose (docs/RELEASING.md). The module and
# build caches live in named volumes so a second run is quick.
.PHONY: check-linux prerelease
GO_IMAGE ?= golang:$(shell awk '/^go /{print $$2}' go.mod)
LINUX_SHARDS ?= 8
check-linux:      ## go vet and the race tests on Linux in a container, sharded as make test (needs Docker)
	docker run --rm -v "$(CURDIR)":/src:ro -v a2p2-gomod:/go/pkg/mod -v a2p2-gocache:/root/.cache/go-build \
	  -e SHARDS=$(LINUX_SHARDS) -w /work $(GO_IMAGE) sh -c 'tar -C /src --exclude=./bin --exclude=./dist --exclude=./.chaos --exclude=./.prerelease --exclude=./.a2p2-dev --exclude=./.claude --exclude=./.git -cf - . | tar -C /work --no-same-owner -xf - && go vet ./... && scripts/gotest.sh'

# check, lint, vuln, check-linux and chaos at the same time, each to its
# own log in .prerelease/; on a pass on a clean tree it writes
# .prerelease/stamp, which make tag requires (scripts/prerelease.sh).
prerelease:       ## the local gate before a tag, steps at the same time; writes the stamp make tag needs
	@MAKE='$(MAKE)' scripts/prerelease.sh

.PHONY: tag verify-release
tag:              ## make tag VERSION=v1.2.3: refuses unless make prerelease passed on HEAD, the tree is clean and pushed, and CHANGELOG.md has the section; then tags and pushes
	@[ "$(origin VERSION)" = "command line" ] || { echo "usage: make tag VERSION=v1.2.3"; exit 2; }
	scripts/tag.sh $(VERSION)

verify-release:   ## make verify-release VERSION=v1.2.3: waits for the release workflow, checks assets, checksum and version from this machine (needs gh)
	@[ "$(origin VERSION)" = "command line" ] || { echo "usage: make verify-release VERSION=v1.2.3"; exit 2; }
	scripts/verify-release.sh $(VERSION)

clean:            ## remove bin, dist and the results of the gate, chaos, benchmark and sweep runs (.prerelease holds the stamp make tag needs)
	rm -rf bin dist .chaos .prerelease .bench-net .model-sweep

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
	python3 scripts/chaos/chaos.py run --topology $${TOPOLOGY:-mesh} $${NODES:+--nodes $$NODES} --seed $${SEED:-1} \
	  --duration $${DURATION:-90} --budget $${BUDGET:-0}
