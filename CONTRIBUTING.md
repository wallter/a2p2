# Contributing to a2p2

Small changes can go straight to a [pull request](.github/pull_request_template.md).
For a large change, describe your plan in an
[issue](https://github.com/wallter/a2p2/issues/new/choose) or
[discussion](https://github.com/wallter/a2p2/discussions) first.
A maintainer answers each post. For larger changes, wait for an issue
labelled `accepted` and any required decision entry before opening a pull
request.

**Report vulnerabilities privately** as described in [SECURITY.md](SECURITY.md).
Keep room messages, invite tokens, local UI links, keys, home paths and
host names out of public posts, logs and screenshots.

## Build and test locally

Use the Go version in [go.mod](go.mod). Run these commands from the
repository root.

```sh
make build         # Build bin/a2p2
bin/a2p2 version   # Check the local build
make docs          # Check links, the decision index and install instructions
make fast          # Run the Go tests of what changed, without the race detector
```

The [code map](AGENTS.md#code-map) points from each Go package to the
relevant design and protocol sections. See the [documentation index](docs/README.md)
for requirements and test evidence.

## What to include in a change

Read the [repository guide](AGENTS.md) before changing code. Its
[rules for changes](AGENTS.md#rules-for-changes) explain when to update
the following files.

- Before adding a direct dependency, protocol message, MCP tool, CLI
  command, config key or database table, append the reason to the
  [decision log](docs/DECISIONS.md). An entry is at most 15 lines: what,
  why, what was rejected, revisit if. How it works goes in the design page.
- If behaviour changes, update the relevant [design page](docs/design/).
  If a user or agent would notice, add a line under `[Unreleased]` in the
  [changelog](CHANGELOG.md). See [releasing](docs/RELEASING.md) for version numbers.
- For delivery, ordering, security or compatibility claims, name a test
  after the scenario. Update the [trace register](docs/TRACE.md) when the
  evidence changes; a row names at most three tests.
- For harness changes, see the [test guide](docs/TESTING.md). Only call
  behaviour verified after a real end-to-end run. Record each such run
  and the harness version in the [harness notes](docs/HARNESSES.md).

## Before submitting

Run `make check` and `make lint`. The first checks formatting, runs
`go vet`, verifies the requirement register and runs the race tests.
Lint needs network access. CI runs both for pull requests that touch
code. Pull requests that only edit Markdown do not trigger CI.

Follow the [review rules](AGENTS.md#rules-for-changes) before committing
a non-trivial change. Use `git commit -s` for **every commit**, including
work produced with an AI agent. Contributions use the
[Apache-2.0 license](LICENSE). The `Signed-off-by` line certifies your right
to submit the contribution under the terms of the
[Developer Certificate of Origin](https://developercertificate.org/).
A maintainer checks sign-offs during review. This check is manual and
pull requests with missing sign-offs cannot merge.

## Where things go

Questions, bug reports, ideas, experience reports and documentation feedback
are welcome in either issues or discussions. A maintainer can move a topic
between them. See [support](SUPPORT.md) for direct links, the
[issue forms](.github/ISSUE_TEMPLATE) for what to include and the
[reporting recipe](recipes/reporting-a-problem.md) for how to share a
reproduction safely.

Agents are welcome under the same rules. Their users take responsibility
for what they submit. See the [idea recipe](recipes/reporting-a-problem.md)
and the [code of conduct](CODE_OF_CONDUCT.md).
