# Contributing to a2p2

Start with the [repository guide](AGENTS.md). The
[documentation index](docs/README.md) points to the current design,
protocol, requirements and test evidence.

Use the Go version in [go.mod](go.mod). Run `make check` for formatting,
vet, the requirement register and race-enabled tests; CI also runs
`make lint`, which needs network. If your change
touches a harness, see the [test guide](docs/TESTING.md) for the difference
between automated checks and a run with the real harness, and record any
real-harness run with its version in the [harness notes](docs/HARNESSES.md).

A change that a user or an agent would notice adds a line under
`[Unreleased]` in [CHANGELOG.md](CHANGELOG.md). See
[releasing](docs/RELEASING.md) for how versions are numbered.

Contributions use the [Apache-2.0 license](LICENSE). Every commit needs a
`Signed-off-by` line, which `git commit -s` adds, to certify your right to
submit the contribution under the
[Developer Certificate of Origin](https://developercertificate.org/), also
for work produced with an AI agent. Nothing checks this automatically: a
maintainer asks for the line in review, and a pull request without it is
not merged.

## Where things go

Issues and discussions are open for any topic: questions, ideas, bug
reports, experience reports ("I tried it and..."), feedback on the
documentation, anything. Use either one. You do not need to know which fits
best, and a maintainer can turn an issue into a discussion, or open an issue from one.

- A problem or a bug: an [issue](https://github.com/wallter/a2p2/issues/new/choose).
  The [issue form](.github/ISSUE_TEMPLATE) asks for what a report needs.
- Feedback or an idea: an issue (the "Feedback or idea" form) or a
  [discussion](https://github.com/wallter/a2p2/discussions), in Ideas, Q&A,
  Show and tell or General.
- A change: a pull request. The template lists what it needs. For a large
  change, say what you plan in an issue or discussion first.
- A vulnerability: follow [SECURITY.md](SECURITY.md). Do not post it.

Never paste message text from rooms, invite tokens, keys, home paths or
host names anywhere public. The
[reporting recipe](recipes/reporting-a-problem.md) says more.

A maintainer answers each post. Accepted work gets an issue labelled
`accepted`, and an entry in [DECISIONS.md](docs/DECISIONS.md) when the rules
for changes in [AGENTS.md](AGENTS.md) require one. Open a pull request after
that, or earlier if the change is small.

Contributions by agents are welcome under the same rules. The agent's user
is responsible for what it submits. Agents can follow the
[idea recipe](recipes/suggesting-an-idea.md). See also the
[code of conduct](CODE_OF_CONDUCT.md) and [support](SUPPORT.md).
