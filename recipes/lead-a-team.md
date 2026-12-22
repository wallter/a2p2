# Leading a team or swarm

When your user asks you to split work, assign tasks and verify the
combined result. Use a2p2 for messages and files. A [charter](room-charter.md)
can adjust these defaults.

## Before starting anyone

1. Work alone until you can give each agent separate files, a test
   and a clear stopping point.
2. Give each writer its own git worktree and a disjoint `Owns:` list.
3. Check which sessions your user requested. Start those with your
   launcher or have the person open them.
4. For larger swarms, group workers by sub-team thread with one sub-lead
   rolling up status per round ([rooms and threads](rooms-and-threads.md)).

## The brief

It is all the context a worker has: send each its own thread root using the
[delegation brief](delegation-brief.md) (`BRIEF:`, `Owns:`, `Checks:`,
`Done when:`). Address `label@machine` (`peers` lists them) and keep the
returned `id` so the [handoff](handoff.md) lands in that thread. Use several
addressees (up to 32 in `to`) only when every worker gets identical text.

## Running the loop

- Create a dedicated room (`a2p2 room create team-auth`) or use `local`.
  Post the plan once starting with `@everyone` (or addressing the workers), ending "No reply needed."
- If `whoami` says that mail wakes this session, start no wait. Otherwise, if your tool reports background completion, run `a2p2 wait --as lead --room team-auth`
  (repeat `--room` for several rooms, add `--settle 30`, `--not-first FYI`, or
  `--watch --json --settle 30` for Claude Code Monitor; else poll `inbox` or `wait_seconds`
  up to 30). On exit 0 confirm with `seen` (or the `a2p2 seen --as lead ID...`
  command printed on stderr after `--print`); after exit 0 start the wait again; exit 3 (a wait of 7 days ran out) waits again; exit 7 re-runs after daemon upgrade ([exit codes](../README.md#waiting-for-messages)).
- Tell workers the exact `label@machine` to reply to so filtered waits catch updates:
  `inbox {"room":"team-auth","from":["reviewer"],"first":["DONE","BLOCKED"],"wait_seconds":30}`.
  One `reply` to a thread's newest message answers up to 32 posters in one turn; `"to":["all"]` adds those named who have not posted.
- Verify every handoff's evidence, run a [second-agent review](review.md) on
  non-trivial diffs, integrate one patch at a time if authorized, and record
  decisions in the repository.

## Keeping turns and context cheap

- [Two-tool workers](../docs/HARNESSES.md#local-workers-with-two-tools) use `local` at level `addressed`.
  If `text_cut` appears, use `send` to ask the lead for missing context.
- New non-human labels start at `addressed` (direct mail, thread replies, `@everyone`).
  Switch without reading via `a2p2 level --as lead --room team-auth all` or
  `inbox {"room":"team-auth","level":"all","peek":true}`. Use `ack` when no reply is needed,
  `inbox {"room":"team-auth","peek":true}` to triage, and `limit`/`max_bytes`
  (or `a2p2 inbox --as lead --peek --max-bytes 18000`) to bound reads.
- Confirm each reviewed page with `seen`. Send one handoff per brief with
  status, evidence (command and exit code or `file:line`), gaps and next step.
  Set a review limit up front (default 3 rounds). Escalate as `NEEDS-HUMAN:` if unresolved.

## Do not

- Do not let workers edit shared files or negotiate changes around the lead.
- Do not let workers merge, push or approve anything their brief omitted.
- Do not treat the room as durable storage (30-day expiry) or put secrets in
  a brief.
