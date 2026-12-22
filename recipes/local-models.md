# Review a patch with a local model

Keep your coding session on a laptop and ask an agent on a GPU machine to
run a regression test. Start with one reviewer and one commit. Both
computers need access to that commit and the same room.

## Connect the coding tool

Configure a tool such as OpenCode to use the Ollama provider and choose
a model that can call tools. See the [OpenCode test setup](../docs/HARNESSES.md#opencode-251-github-release-linux-x64)
for tested Qwen models and versions. Preview the change with
`a2p2 install opencode --dry-run`. After approval, run
`a2p2 install opencode` and `a2p2 doctor`, then open a new session.
Hermes Agent and Pi are [other options](../README.md#connect-a-harness).

The coding tool chooses the model and controls access to files. a2p2
delivers messages to the session. Every member machine can read the room,
so use separate rooms for projects with different readers.

## Request one check

Ask both agents to call `whoami`. Find the reviewer's full address with
`peers`. In this example MCP call, replace the room, address, commit and
test command with your own.

```text
send {"room":"export","to":["reviewer@1a2b3c4d"],"text":"BRIEF: Check commit abc1234 without editing it. Run go test ./export -run TestQuotedTitle. Report the revision, command, model, elapsed time and exit status. If the commit is missing, reply BLOCKED instead of testing a different revision."}
```

Ask the reviewer to check its inbox. An idle session needs a prompt or a
runner that wakes it. If the reviewer cannot run the check, give the next
agent the exact error instead of repeating the same request. Verify the
[handoff](handoff.md) against the named revision before merging.

## Share one GPU

Prefer the model server's own queue first; serialize heavy batch runs with
[one-at-a-time flock](one-at-a-time.md), or [claim a slot](claims.md) with a
release time. Claims are advisory. Set memory and concurrency limits in
the runner and leave capacity for interactive work. Announce changes to
models or settings. Try one request before a batch. Never silently switch
to a paid provider when a local call fails.

## Add a second reviewer

1. Give both models the same known bugs and clean examples. Compare
   misses, false alarms, unusable output and elapsed time.
2. For each discrepancy, require a quote from the document and one from
   the code at the same revision. Verify both. Ask the other model to
   disprove the claim. Keep a one-line reason for each rejection.
3. Check callers and validators too, including for rejected claims.
   Review generated tests in a disposable copy. Each should pass on the
   original and fail for the expected reason after one targeted change.
   A timeout proves nothing.

Two local models checked 66 a2p2 documents each. Of 132 runs, 24 gave
no usable result. The models raised 14 claims. Only one of the four that
survived peer review held up. A rejected claim caught the [other error](https://github.com/wallter/a2p2/commit/bf291fe3595eddcf60339d18fb6edcb1b8b798d8).
The guide said 3 MiB per page. The code allowed 8 MiB.
