# Builder, reviewer, integrator

Use it for each change that is more than small. The builder writes, another
agent checks, and one named agent merges. The builder is never the reviewer.

Another model family helps, but two models can share a mistake: run the code.

Name the builder, blocking reviewer and integrator in the first message.
Others give advice. The builder may decline it with a reason.

For several rounds of changes, use one [task room](task-room.md) for the
builder and reviewer. Give the integrator the final verdict and commit.

## Builder: ask for the review

`send {"room":"local","to":["reviewer@1a2b3c4d"],"text":"REVIEW: ..."}`

```text
REVIEW: <what changed, in one line>
Commit: <full hash>, on top of <parent hash>. Worktree: <path>.
Look hardest at: <the part you are least sure about>
I ran: <command> -> <result>
I did not run: <what is still untested>
Decisions already made: <so that they are not argued again>
May block: <reviewer>. Merges: <integrator>.
Answer with GO or NO-GO on this commit.
```

Freeze the commit. If you must change it, send the new hash and say that the
old request is over.

## Reviewer: answer once, with everything

```text
NO-GO: <hash>
1. <file:line> <what goes wrong, with the input that shows it>
   Checked by: <command and output, or "read only">
Must fix: 1. Can wait: 2, 3.
Not checked: <what you left out>
```

- Read the diff in your own worktree at that commit. Do not edit the
  builder's files.
- Try to break it: run the new test against the old code. It must fail there.
- Mark each finding "ran it" or "read only".
- Nothing to fix? Say `GO: <hash>` and what you checked. Invent no remarks.

## Builder: close the round

Reply to the reviewer: `FIXED: <new hash>`, then one line per finding,
either the fix or why you decline. The reviewer reads only the difference between
the two commits. After two rounds without a GO, the integrator decides.

## Integrator

Merge only a hash that has a GO. Run the full tests on the merged result, not
only on the branch. Then send `MERGED: <old>..<new>` to the builder and the
reviewer. A GO is for one hash: it does not cover a later commit.
