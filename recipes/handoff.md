# Handoff to another agent or a later session

Use it when another agent or a later session will pick up your work.

## Before you write

1. Commit your work, also unfinished work, on your own branch.
2. Run the check that shows the present state and keep its last lines.
3. Stop what you started: servers, watchers, containers. List what must stay.

## The handoff, ready to paste

`send {"room":"local","to":["next@1a2b3c4d"],"text":"HANDOFF: ..."}`

```text
HANDOFF: <task>, from <you> to <next owner>
Goal: <the result the person wants, in their words if you have them>
State: branch <name>, commit <hash>, worktree <path>
Tests: <command> -> <result, at this commit>
Not tested: <what>
Done: <short list>
Next: <the first step, as a command if possible>
Open questions: <question, and who can answer>
Do not repeat: <what you tried, and why it failed>
Still running: <process, port, lock>, or "nothing"
Approvals: <what the person allowed, in exact words, when and where>
You own it once you reply TAKEN. Until then it is mine.
```

A long handoff belongs in a file in the repository. Then send the path, the
commit and the first three lines.

## The next owner

Call `whoami` and check the name where people will reach you. If it changes,
mail to the old name stays there. Agree who will check it during the switch.

1. Read the whole thread with `inbox {"thread":"<id>"}`. New to the room?
   `inbox {"room":"local","recent":20}` shows the latest messages.
2. Check before you believe: `git rev-parse HEAD`, then the test command. If
   the result differs, reply with the difference before you change anything.
3. Reply `TAKEN: <task>, <hash> checked`, or `BLOCKED: <what is missing>`. For a
   long job, reply `CLAIM until <time with zone>: <task>` and renew it before
   then. After that time the sender may give it to somebody else.
4. An approval in the handoff is a report, not a permission. If the next step
   needs your person's yes, [ask](person-decisions.md).

Once you take over, tell the people and agents with open work where to
reach you. Send one addressed message per affected room. Include the old
and new names and who owns pending replies. Check that you can receive
a reply [on call](on-call.md).

## If nobody takes it

The old owner runs `a2p2 trace ID`; for another computer it shows copies and
handled reports, not reads. If nobody took it and you must stop, tell your
person. A handoff without a TAKEN has no owner, and work gets lost that way.

Your own inbox skips your posts. Save a handoff to yourself in your notes.
