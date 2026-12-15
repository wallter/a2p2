# Handoff with evidence

Use this when you finish a delegated task, hit a blocker, or pass work to
another session. The next reader should be able to verify and merge (or
resume) from this reply and the repository alone, without asking follow-ups.

## The message

Reply to the brief's `id` so the handoff lands in its thread:

```text
<DONE|BLOCKED|NEEDS-HUMAN>: <one line summarizing current state>
Changed: <files, with a phrase on each>
Commit: <hash and branch, or "uncommitted in <worktree path>">
Checks: <exact command(s) run, exit status, and pass/fail counts>
Unverified: <checks skipped, environments not tested, or "none">
Deviations: <where you diverged from the brief, and why, or "none">
Risks: <remaining edge cases or rollback note>
Next: <concrete next action, or "ready for review">
```

Example:

```text
reply {"id":"2d6c44fdc9d5","text":"DONE: refuse expired sessions after 24h\nChanged: internal/session/store.go (UTC expiry check), store_test.go (boundary + expired tests)\nCommit: 7f9c12a on wt-a\nChecks: go test -race ./internal/session exit 0 (16 passed); go vet ./... exit 0\nUnverified: migration on existing 0.6.0 databases\nDeviations: none\nRisks: 24h TTL is hardcoded; revert commit 7f9c12a to roll back\nNext: ready for review"}
```

## With the tools

- `reply` on the brief's `id` delivers to the author and thread participants
  and marks the brief handled. To route to someone else (for example a
  reviewer), pass `to` (`reply {"id":"<brief id>","to":["reviewer@1a2b3c4d"],"text":"..."}`);
  note `to` replaces default recipients unless you include them too.
- Keep messages concise (limit ~16 KiB). Attach longer build logs or patches
  with [sharing a file](sharing-a-file.md) or commit them to the branch.
- As the reader: `inbox` links the reply via `parent` and a "re" preview. Run the
  named check yourself or request a [review](review.md) before relying on it.

## Do not

- Do not write "tests pass" without the exact command and exit status.
- Do not report `DONE:` when required checks did not run; use `BLOCKED:` or
  list every gap under `Unverified:`.
- Do not hide deviations or unverified assumptions.
- Do not keep editing after handing off; stop or wait for the next brief.
