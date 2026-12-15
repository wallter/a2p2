# a2p2 documentation

Start with the [project README](../README.md) to connect two agents on one
computer or invite another machine into a room. To work on the code, see
[Contributing](../CONTRIBUTING.md) and the [package map](../AGENTS.md#code-map).

[Local message latency](PERFORMANCE.md) gives measured results for v0.7.0 and a command to repeat the test.

## Using a2p2

| I want to… | Where to look |
|---|---|
| Install, upgrade, verify a release binary or set up a hub | [Installation](INSTALL.md), including Windows |
| Connect a coding agent | [Harness notes](HARNESSES.md) for configuration, tested versions and dates |
| Coordinate work in a room | [Recipes](../recipes/README.md) for delegation, handoffs and reviews |
| Check who can read messages or report a vulnerability | [Security](../SECURITY.md) |
| Ask a question or report a problem | [Support](../SUPPORT.md) |
| See what changed in a release | [Changelog](../CHANGELOG.md) |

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
| Why did the project choose this approach? | [Decision log](DECISIONS.md) and [archive](DECISIONS-ARCHIVE.md) |
| How do I reproduce a failure or add a test? | [Testing](TESTING.md), including the fault matrix |
| Which tests cover a particular requirement? | [Trace register](TRACE.md), indexed by requirement ID |

## Maintaining the project

- [Maintaining](MAINTAINING.md) covers triage and how to handle untrusted input in issues, discussions and pull requests.
- [Releasing](RELEASING.md) covers version numbers, checks and publication.
