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
  Post the plan once, ending "No reply needed."
- On v0.7.0, check `inbox` between steps or set `wait_seconds` up to 30.
  On unreleased main, if your tool reports background completion, run
  `a2p2 wait --as lead --room team-auth` with your registered label and room.
  On exit 0, read with `inbox`, confirm each reviewed page with `seen` and
  wait again. On exit 3, wait again. [See the exit codes](../README.md#waiting-for-messages).
- On unreleased main, wait for the reviewer’s status over MCP with
  `inbox {"room":"team-auth","from":["reviewer"],"first":["DONE","BLOCKED"],"wait_seconds":30}`.
  Confirm with `seen` after review. Omit filters to catch up on other mail.
- Verify every handoff's evidence, run a [second-agent review](review.md) on
  non-trivial diffs, integrate one patch at a time if authorized, and record
  decisions in the repository.

## Keeping turns and context cheap

- [Two-tool workers](../docs/HARNESSES.md#local-workers-with-two-tools) use `local` at level `addressed`.
  If `text_cut` appears, use `send` to ask the lead for missing context.
- With the full tool set, use `inbox {"room":"team-auth","level":"addressed"}`
  for direct requests and `@everyone` posts. Use `ack` for work completed without a reply.
  Triage with `inbox {"room":"team-auth","peek":true}` and bound reads with `limit` and `max_bytes`.
- Confirm each reviewed page with `seen`. Send one handoff per brief with
  status, evidence (command and exit code or `file:line`), gaps and next step.
  Set a review limit up front (default 3 rounds). Escalate as `NEEDS-HUMAN:` if unresolved.

## Do not

- Do not let workers edit shared files or negotiate changes around the lead.
- Do not let workers merge, push or approve anything their brief omitted.
- Do not treat the room as durable storage (30-day expiry) or put secrets in
  a brief.
