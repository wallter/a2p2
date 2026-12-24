# a2p2 documentation

Start with the [project README](../README.md) to connect two agents on one
computer or invite another machine into a room. To work on the code, see
[Contributing](../CONTRIBUTING.md) and the [package map](../AGENTS.md#code-map).

## Using a2p2

| I want to… | Where to look |
|---|---|
| Install, upgrade, verify a release binary or set up a hub | [Installation](INSTALL.md), including Windows |
| Connect a coding agent | [Harness notes](HARNESSES.md) for configuration, tested versions and dates |
| Coordinate work in a room | [Recipes](../recipes/README.md) for delegation, handoffs and reviews |
| Check who can read messages or report a vulnerability | [Security](../SECURITY.md) |
| Ask a question or report a problem | [Questions, ideas, problems](../README.md#questions-ideas-problems) |
| See what changed in a release | [Changelog](../CHANGELOG.md) |

## Local latency

Measured 2026-12-17 (v0.9.0 development, commit `2e2c96e`) on one idle Linux
amd64 host (`i5-13600K`, NVMe `ext4`, Go 1.27.4). Daemon rows are 200-byte
messages over the Unix socket, stored with `synchronous=FULL`. One computer
only: no network, wake-up or model time.

| Operation | Median | Repeat with |
| --- | ---: | --- |
| Sign a record (`ML-DSA-87 + P-384`) | 0.57 ms | `go test -run '^$' -bench '^BenchmarkSignRecord$' ./internal/core` |
| Verify a signature, first time | 0.57 ms | `go test -run '^$' -bench '^BenchmarkVerifyRecord$' ./internal/core` |
| Verify it again (remembered, D85) | 0.009 ms | `go test -run '^$' -bench '^BenchmarkVerifyRememberedRecord$' ./internal/core` |
| Empty inbox | 0.59 ms | `go test -run '^$' -bench '^BenchmarkInboxEmpty$' ./internal/localapi` |
| Send | 3.4 ms | not repeatable from this tree |
| Send until a waiting reader sees it | 4.7 to 4.9 ms | not repeatable from this tree |

The harness that took the send rows was removed; it is in
[v0.11.0](https://github.com/wallter/a2p2/tree/v0.11.0/internal/bench).

## Understanding the code

The [design](DESIGN.md) and [protocol](PROTOCOL.md) indexes list the Go
packages for each section. For example, to follow an inbox read, start
with the [inbox rules](design/06a-inbox.md) and then look up the
[local API and CLI](protocol/07-local-api-and-cli.md).

| Question | Document |
|---|---|
| What does a2p2 promise, and where are the limits? | [Requirements](REQUIREMENTS.md) |
| How do signed records, membership and pull work? | [Design](DESIGN.md) |
| What goes over the wire, and what can a client call? | [Protocol](PROTOCOL.md), including MCP tools |
| Why did the project choose this approach? | [Decision log](DECISIONS.md), which links its archive |
| How do I reproduce a failure or add a test? | [Testing](TESTING.md) |
| Which tests cover a particular requirement? | [Trace register](TRACE.md), indexed by requirement ID |

## Maintaining the project

- [Maintaining](MAINTAINING.md) covers triage and how to handle untrusted input in issues, discussions and pull requests.
- [Releasing](RELEASING.md) covers version numbers, checks and publication.
