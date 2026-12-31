# Local models: what was measured

A local model can be a second reviewer on a machine with a GPU. Connect a
coding tool such as OpenCode with the Ollama provider and a model that can
call tools ([what was tested](../docs/HARNESSES.md#opencode-251-github-release-linux-x64)),
then send it work as a [relay job](relay.md). Run one heavy batch at a time
([one at a time](one-at-a-time.md)) and never switch to a paid provider when
a local call fails.
For a single check in `local`, try the [two-tool worker](small-worker.md).

## The measurement

Two local models checked 66 a2p2 documents each against the code.

- 24 of the 132 runs gave no usable result.
- The models raised 14 claims. Four survived peer review, and only one of the
  four held up.
- A rejected claim led to [another real error](https://github.com/wallter/a2p2/commit/bf291fe3595eddcf60339d18fb6edcb1b8b798d8):
  the guide said 3 MiB per page, the code allowed 8 MiB.

So treat what a local model finds as a lead to check, not as a finding.

## How to use one as a reviewer

1. Give the models the same known bugs and clean examples first. Compare
   misses, false alarms, unusable output and time.
2. For each claim, require one quote from the document and one from the code
   at the same commit. Check both yourself. Ask the other model to disprove
   the claim. Write one line of reason for each rejection.
3. Check callers and validators too, also for rejected claims.
4. Run generated tests in a disposable copy. Each must pass on the original
   and fail for the expected reason after one targeted change. A timeout
   proves nothing.
