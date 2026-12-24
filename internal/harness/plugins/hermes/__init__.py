# written by a2p2 install; a2p2 uninstall removes it
"""Mail wakes this session while it is idle. a2p2 decides if and when, and prints
one fixed line for each wake; this file passes that line on and answers true or
false. Closing the pipe ends the wait."""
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
    except Exception:
        return ""  # not known


def register(ctx):
    lock = threading.Lock()  # so that an answer is written before the pipe closes
    child = None

    def stop(**_):
        nonlocal child
        with lock:
            if child:
                try:
                    child.stdin.close()
                except OSError:
                    pass
            child = None

    def pass_on(mine):
        for line in mine.stdout:
            with lock:
                if child is not mine:
                    break
                try:
                    took = ctx.inject_message(line.strip())
                except Exception:
                    took = False
                try:
                    mine.stdin.write("true\n" if took else "false\n")
                    mine.stdin.flush()
                except OSError:
                    break
        mine.wait()

    def listen(session_id):
        nonlocal child
        stop()
        try:
            mine = subprocess.Popen(
                [BINARY, "hook", "--harness", "hermes", "--event", "Wake"],
                stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True)
            mine.stdin.write(json.dumps({"session_id": session_id, "cwd": os.getcwd(), "permission_mode": _mode()}) + "\n")
            mine.stdin.flush()
        except OSError:
            return
        child = mine
        threading.Thread(target=pass_on, args=(mine,), daemon=True).start()

    # Hermes calls this at the end of every turn. After the person stops one,
    # nothing listens until the next one ends.
    def turn_ended(session_id="", interrupted=False, platform="", **_):
        if platform != "cli":
            return
        if interrupted:
            stop()
        else:
            listen(session_id)

    ctx.register_hook("pre_llm_call", stop)  # inject_message would interrupt a running turn
    ctx.register_hook("on_session_end", turn_ended)
    atexit.register(stop)
