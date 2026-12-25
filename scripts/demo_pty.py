#!/usr/bin/env python3
"""Run a command on a pseudo-terminal and type an answer at its prompts.

    demo_pty.py ANSWER COMMAND [ARG...]

a2p2 asks for a person's decision only at a terminal, so `net on`, `join`,
`confirm` and `send --file` cannot be driven through a pipe. This runs the
command with a terminal as its input and types ANSWER and Enter each time
the output ends with "Type yes:", and $DEMO_PTY_CODE at the prompt for the
code of a device. The command's output goes to stdout with
the terminal's carriage returns removed; the exit status is the command's.
Used by scripts/demo.sh and the browser test.
"""
import os
import pty
import select
import sys

# Harness agent-shell variables (kept in sync with agentShells in
# cmd/a2p2/person.go by TestDemoPTYClearsEveryAgentShellVar): demo_pty plays
# the person at a terminal, so agent-shell markers inherited from a developer
# or CI agent session must be cleared before invoking a2p2.
AGENT_SHELL_VARS = (
    "CLAUDECODE",
    "CLAUDE_CODE_ENTRYPOINT",
    "CODEX_THREAD_ID",
    "CODEX_SANDBOX",
    "GEMINI_CLI",
    "OPENCODE",
    "CURSOR_AGENT",
    "ANTIGRAVITY_AGENT",
    "HERMES_SESSION_ID",
    "AI_AGENT",
)

if len(sys.argv) < 3:
    sys.exit("usage: demo_pty.py ANSWER COMMAND [ARG...]")
answer, cmd = sys.argv[1], sys.argv[2:]

pid, fd = pty.fork()
if pid == 0:
    for var in AGENT_SHELL_VARS:
        os.environ.pop(var, None)
    try:
        os.execvp(cmd[0], cmd)
    except OSError as e:
        sys.stderr.write("demo_pty: %s: %s\n" % (cmd[0], e))
        os._exit(127)

pending = b""
out = sys.stdout.buffer
while True:
    ready, _, _ = select.select([fd], [], [], 0.3)
    if ready:
        try:
            data = os.read(fd, 4096)
        except OSError:
            break
        if not data:
            break
        out.write(data.replace(b"\r\n", b"\n"))
        out.flush()
        pending += data
    elif pending.rstrip().endswith(b"device shows:"):
        os.write(fd, (os.environ.get("DEMO_PTY_CODE", "") + "\r").encode())
        pending = b""
    elif pending.rstrip().endswith(b"Type yes:"):
        os.write(fd, (answer + "\r").encode())
        pending = b""

_, status = os.waitpid(pid, 0)
sys.exit(os.waitstatus_to_exitcode(status))
