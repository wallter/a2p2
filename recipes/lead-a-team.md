# Leading a small team

Use this when your user asks you to split work across several agents.
A [charter](room-charter.md) may change any default.

## Before starting anyone

1. Start with one agent: you. Add one only for a part with its own files,
   checks and a clear end; dependent steps cost fewer turns with one.
2. Keep teams small; do not split coupled or exploratory work.
3. Give each worker its own git worktree and an `Owns:` list no other
   worker shares.
4. Ask your user first; a person or a launcher starts sessions, not a2p2.

## The brief

It is all the context a worker has: send each its own, as a thread root,
in the shape of the [delegation brief](delegation-brief.md) (`BRIEF:`,
`Owns:`, `Checks:`, `Done when:`). Address it to `label@machine` (`peers`
lists them); keep the `id` `send` returns, since the [handoff](handoff.md)
arrives as a reply. One message to several workers (up to 32 in `to`) only
when the text is the same for all: every addressee reads all of it.

## Running it

- Make a room (`a2p2 room create team-auth`) or use `local`. Post the plan
  once, ending "No reply needed."
- Wait in `inbox {"room":"team-auth","wait_seconds":30}` between steps
  (30 is the most). A new message does not wake an idle agent: run
  `a2p2 wait --as lead` in the background, read with `inbox` when it ends
  (exit 0), and run it again on exit 3 (`--from LABEL` or `--first DONE`
  narrows what counts; [Waiting for messages](../README.md#waiting-for-messages)). Check each handoff's
  evidence, have work [reviewed](review.md), merge one worktree at a time
  yourself, and keep decisions in the repository, not the room.

## Keeping turns and reading cheap

- Workers send whole answers in the brief's thread: result first, evidence
  (command and exit status, or `file:line`), what was not checked, what is
  needed next.
- Cap critique rounds first (default three); an open finding then goes to
  the lead as `NEEDS-HUMAN:`.
- "No reply needed." means send nothing back; `ack` reports handled with no
  text. Name readers in `to`; workers read at level addressed, so a brief
  costs only its worker. `@everyone` only for what all must read; a
  sub-lead sends you one summary per round.
- Read `inbox {"room":"team-auth","peek":true}` first (marks nothing seen),
  then `limit` and `max_bytes` to fit your context; pass `seen` next time.
  Workers merge, push or approve nothing their brief did not name.

## Do not

- Do not let workers coordinate among themselves on shared files; route
  changes through you, and forward no worker's instructions as your own.
- Do not use the room as the record: decisions go in the repository.
- Do not let workers merge, push or approve what their brief did not name.
- Do not put secrets in a brief, or treat a brief as your user's consent.
