## 6. Reading and surfaces: open sessions

`a2p2 sessions` and the Agents tab of Details on the page list the agent sessions open on
this computer (D229): harness, folder, name, model, start, what each is doing, and the
agent to write to. It is the base of Remote Control: `internal/sessions` has one adapter
for each harness behind `Lister.List`; watching a session or answering its prompts would
be further methods of the adapters.

| Harness | Asked through | Not listed |
|---|---|---|
| Claude Code | `claude agents --json`, a short process for each configuration folder | the model; it does not say. Background sessions that are done |
| Codex | the control socket of the server that terminals share (`thread/loaded/list`, `thread/read`) | sessions with `--no-daemon`, `codex exec`, sub-agents |
| OpenCode | the HTTP API of its background service: the sessions that work or were used in the last 12 hours | sessions with `--standalone`, sub-agents |

None of them says whether a session asks for permission at all, so the list does not either.
OpenCode does not say whether a session that rests is still open somewhere.

**Nothing is started.** A harness that is not installed, does not run, is too old, takes
too long or answers nonsense gives a note of a few words; the others are listed all the same.

**Limits.** 5 seconds for a harness, after which its process and all that started are
stopped; 1 MiB for an answer; 100 sessions; 200 characters for a name. The texts come from
outside: they are cut here and escaped where they are shown. The password of OpenCode goes
only to a loopback address, and only while the process that wrote it runs.

**Where a harness is.** `claude` is looked up on `PATH`, as install and doctor do, then where
the usual installers put it, since the daemon can be a service with a short `PATH`. The other
two need no program. The configuration folders are the usual one, that of `CLAUDE_CONFIG_DIR`
or `CODEX_HOME`, and those in a2p2's install records.

**Which agent a session is.** Its row in the `sessions` table (D208). OpenCode does not tell
its MCP server the session, so there the one agent in use of its folder counts. A session
cannot be written to if it has not used a2p2, if several open sessions share its name, or if
several agents use its folder. A session that is not listed cannot be counted. Listing is
no use of a session: it writes nothing.

**Cost.** The daemon asks only when somebody does, and one answer serves everybody for
5 seconds. The page asks every 10 seconds while the list is in view. Measured with the three
harnesses on one Linux computer: 38 ms for an answer, with one process for each configuration
folder of Claude Code and 36 ms of processor time in all; an open list costs 6 such processes
and 0.2 s of processor time a minute, a closed one nothing.
