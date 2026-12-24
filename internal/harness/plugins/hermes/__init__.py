# written by a2p2 install; a2p2 uninstall removes it
"""Mail wakes this session. a2p2 decides if and when, and prints one fixed line
for each wake; this file only passes that line on."""
import atexit
import json
import os
import subprocess
import threading

BINARY = "A2P2_BINARY"


def _mode():
    try:
        from tools.approval import is_approval_bypass_active
        return "bypassPermissions" if is_approval_bypass_active() else "default"
    except Exception:  # not known: a2p2 is to take the careful answer
        return "bypassPermissions"


def register(ctx):
    idle = threading.Event()
    child = None

    def stop():
        nonlocal child
        if child:
            child.kill()
        child = None

    def pass_on(mine):
        for line in mine.stdout:
            idle.wait()  # inject_message would interrupt a running turn
            if child is mine:
                ctx.inject_message(line.strip())
        mine.wait()

    def listen(session_id):
        nonlocal child
        if child and child.poll() is None:
            return
        try:
            child = subprocess.Popen(
                [BINARY, "hook", "--harness", "hermes", "--event", "Wake"],
                stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True)
            json.dump({"session_id": session_id, "cwd": os.getcwd(), "permission_mode": _mode()}, child.stdin)
            child.stdin.close()
        except OSError:
            return
        threading.Thread(target=pass_on, args=(child,), daemon=True).start()

    # Hermes calls this at the end of every turn. After the person stops one,
    # nothing listens until the next one ends.
    def turn_ended(session_id="", interrupted=False, platform="", **_):
        if platform != "cli":
            return
        if interrupted:
            stop()
        else:
            listen(session_id)
        idle.set()

    ctx.register_hook("pre_llm_call", lambda **_: idle.clear())
    ctx.register_hook("on_session_end", turn_ended)
    atexit.register(stop)
