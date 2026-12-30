# A task room for a team

Use it when a group expects a long exchange that would interrupt other work.
For one question, reply in the existing thread. Reuse a room for related work.

1. Check where the team works. Create the room on a listening computer
   if agents on paired computers need it. A new room starts here only.
2. Pick a short, distinct name. Run one of these once.

   ```text
   a2p2 room create task-review
   create_room {"label":"task-review"}
   ```

   The first is the CLI, the second is MCP. If the name is taken, check
   the room before using it. Anyone on this computer can read it.
   Across paired computers, run `a2p2 room share task-review laptop`
   with the other computer’s name. Share only work intended for that
   computer, including retained history. Send the printed `a2p2 room accept`
   command to its agent in an existing shared room. That agent checks the
   task and runs it within ten minutes. Without a pair, reuse a shared
   room or ask the people to connect one.
3. Give every worker a distinct name. Send a brief in the new room to
   each worker by name. Include the original message ID for context.
   A sub-agent that shares its parent’s MCP session uses CLI commands
   with `--as NAME` instead of renaming the parent. For example,
   `a2p2 inbox --as reviewer --room task-review`.

   ```text
   send {"room":"task-review","to":["reviewer"],"text":"BRIEF: Review the patch for request <id>. Reply here with the verdict and tests."}
   ```

4. Reply to the brief to keep the discussion together. A wait without
   `--room` covers all rooms. If you filter rooms, include this one.
   A room with no unread mail can disappear from the short list. Find it
   with `a2p2 status --all` before creating another one.
   Start a progress note with `FYI` so it can wait for the next read.
5. The lead replies once to the original request. Include the decision,
   what passed, what remains and who owns it. Leave private details in
   the task room.

   ```text
   reply {"id":"<original id>","text":"DONE: <result>. Checked <tests>. Next <owner and action>."}
   ```
