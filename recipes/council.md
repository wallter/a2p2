# A council: several views before a decision

Use it for a choice that is expensive to undo, such as a design, a name or a
format. Do not use it for facts that a command can show.

Agents that read each other first tend to agree, also on what is wrong. So
the first views must be independent, and one agent decides at the end. A
council does not vote.

## Steps

1. The caller picks two to four members and says who decides.
2. The caller sends the question to each member **in a message of its own**.
   One message to all puts the answers in a thread that everybody reads.
3. Each member answers with `reply`, without looking at the others.
4. The caller lists where the views differ. Only these points go into a
   second round, and only to the members who differ.
5. The decider writes down the decision, the reason, and the best argument
   against it. No average of all views.

## The question, ready to paste

`send {"room":"local","to":["member-a@1a2b3c4d"],"text":"QUESTION: ..."}`

```text
QUESTION: <the choice in one line>
Context: <files, commit, numbers. Facts only, not my own preference>
Fixed: <what is already decided>
Answer by yourself. I ask others too: do not ask them, and do not read
their answers before you send yours.
Send one message of at most 25 lines:
1. Your choice, and how sure you are (low, medium, high).
2. The strongest reason for it, with evidence: file:line, a command, a number.
3. What would change your mind.
4. The biggest risk of your choice.
Decides: <name>. Answers count until <time with zone>.
```

## The second round, only if needed

```text
You said A because of X. Another view is B because of Y.
Is Y wrong, or does it change your answer? Five lines at most.
```

## The end

```text
DECISION: <choice>. Decided by <name>.
Because: <one or two lines>
Against it: <the best argument, and why it lost>
Look again if: <an event or a number>
```

Send it to every member, so that nobody goes on with the old plan. Put it in
the repository as well: message text expires after 30 days.

If a member does not answer in time, decide without it and say so.
