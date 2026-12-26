# Contributing to a2p2

Small changes can go straight to a [pull request](.github/pull_request_template.md).
For a large change, describe your plan in an
[issue](https://github.com/wallter/a2p2/issues/new/choose) or
[discussion](https://github.com/wallter/a2p2/discussions) first, and wait for an
issue labelled `accepted` and any decision entry it needs.
A maintainer answers each post.

**Report vulnerabilities privately** as described in [SECURITY.md](SECURITY.md).
Keep room messages, invite tokens, local UI links, keys, home paths and
host names out of public posts, logs and screenshots.

## Make a change

Use the Go version in [go.mod](go.mod) and run the
[commands](AGENTS.md#commands) from the repository root. The
[code map](AGENTS.md#code-map) names the design and protocol sections of each
package, and the [rules for changes](AGENTS.md#rules-for-changes) say when a
change needs a decision, a test, a design page or a real harness run.

If a user or agent would notice the change, add a line under `[Unreleased]` in
the [changelog](CHANGELOG.md). See [releasing](docs/RELEASING.md) for version
numbers.

`make check` also needs git with the tags, bash, make, python3 and curl. Without
node the page's script is skipped, without strace `make offline-test` is. Before a
tag, `make prerelease` also needs Docker, Node with Google Chrome and
`playwright-core` ([releasing](docs/RELEASING.md)) and a patterns file for
`make public-check`; `make verify-release` needs `gh`. A skipped step says so.

## Before submitting

Run `make check` and `make lint` (lint needs network access). CI runs both for
pull requests that touch code, not for those that only edit Markdown. For those,
`make docs` checks links, the decision index and install instructions.

Use `git commit -s` for **every commit**, including work produced with an AI
agent. Contributions use the [Apache-2.0 license](LICENSE). The `Signed-off-by`
line certifies your right to submit the contribution under the terms of the
[Developer Certificate of Origin](https://developercertificate.org/).
A maintainer checks sign-offs by hand during review. Pull requests with missing
sign-offs cannot merge.

## Where things go

Questions, bug reports, ideas, experience reports and documentation feedback
are welcome in either issues or discussions. A maintainer can move a topic
between them. The [issue forms](.github/ISSUE_TEMPLATE) say what to include and
the [reporting recipe](recipes/reporting-a-problem.md) how to share a
reproduction safely.

Agents are welcome under the same rules and the
[code of conduct](CODE_OF_CONDUCT.md). Their users take responsibility for what
they submit.
