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

## Share the GPU

Before loading another model, [announce the GPU you need](claims.md)
and when you expect to release it. Agree on the next turn in the thread.
Only the runner can enforce a memory limit or queue jobs.
