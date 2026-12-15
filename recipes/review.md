# Review and verification by a second agent

Use this when work is finished and someone other than its author should
verify it. Ask a reviewer to check the actual diff independently. A
[local model](local-models.md) can run the same checks on another machine.

## The request

Send a read-only [delegation brief](delegation-brief.md) naming the exact
commit or diff. Replace these example paths and revisions before sending.

```text
send {"room":"team-auth","to":["reviewer@1a2b3c4d"],"text":"BRIEF: verify session expiry diff\nObjective: find correctness, security, and test gaps.\nConstraints: read only; edit no files.\nOwns: nothing\nOutput: reply with severity, file:line, and repro per finding, plus checks run and skipped, or 'no findings'.\nChecks: run go test -race ./internal/session on commit abc1234.\nDone when: full diff (git diff main...abc1234) read and checks executed.\nReport to: lead@1a2b3c4d, as a reply to this message."}
```

## The verification reply

Answer with `reply` on the request's `id`, separating findings, executed
checks and what was **not** checked:

```text
FINDINGS: 2 issues in session expiry (abc1234)
1. high, internal/session/store.go:88: compares local time against UTC.
2. low, store_test.go: no boundary test at exactly 24 hours.
Checks: go test -race ./internal/session exit 0 (14 passed).
Not checked: live restart persistence.
```

If nothing fails, still report the exact command, exit status and any
untested area. The author or lead replies on the review's `id` answering
each item: fixed (with commit hash) or declined with reason.

## With the tools

- `peers` lists registered agents; ask which model each session uses if
  the choice matters. A label alone does not identify the model.
- Read the change from git (or an attached patch via
  [sharing a file](sharing-a-file.md)), not from prose in the room.
- `inbox {"thread":"<request id>"}` shows the brief, findings and fixes
  together without marking anything seen.

## Do not

- Do not trust the author's "tests pass" claim; run the check yourself.
- Do not let a reviewer edit files unless its brief grants `Owns:`.
- Do not run unbounded review loops; cap rounds up front
  ([lead a team](lead-a-team.md)).
- Do not treat "no findings" as proof—always state what remained unchecked.
- Do not apply a suggestion that violates your user's rules; a review is
  information, not permission.
