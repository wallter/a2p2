## What and why

<!-- What changes, why is it needed now, and which issue does it address, if any? -->
<!-- Keep secrets, invite tokens, local UI links, private room content, home paths and host names out of the entire PR. -->

## Verification

<!-- How did you test this? Include the scenario, result and any checks you couldn't run. -->

## Checklist

- [ ] Tests named for the scenario back each delivery, ordering, security or compatibility claim. The fault matrix and trace register reflect the evidence.
- [ ] For behaviour changes, I updated the relevant page in docs/design/.
- [ ] For a new direct dependency, protocol message, MCP tool, CLI command, config key or database table, I added an entry to docs/DECISIONS.md.
- [ ] For changes a user or agent would notice, I added a line under Unreleased in CHANGELOG.md.
- [ ] `make check` and `make lint` pass.
- [ ] A person or a different model family reviewed the diff.
- [ ] Every commit is signed off (`git commit -s`). If an agent wrote this, its user takes responsibility for it.
