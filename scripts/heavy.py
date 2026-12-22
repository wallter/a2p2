#!/usr/bin/env python3
"""Serialize heavy repo commands behind a machine-wide advisory flock.

Path comes from HEAVY_LOCK if set, else ~/.heavy.lock (only if it exists).
An empty HEAVY_LOCK disables locking. Nested invocations with the same
resolved path skip re-locking via HEAVY_HELD.
"""

import fcntl
import os
import sys


def main() -> int:
    if len(sys.argv) < 2:
        print("heavy: usage: scripts/heavy.py COMMAND [ARGS...]", file=sys.stderr)
        return 2
    cmd = sys.argv[1:]
    env_lock = os.environ.get("HEAVY_LOCK")
    if env_lock is not None:
        if env_lock == "":
            os.execvp(cmd[0], cmd)
        lock_path = os.path.expanduser(env_lock)
    else:
        lock_path = os.path.expanduser("~/.heavy.lock")
        if not os.path.exists(lock_path):
            os.execvp(cmd[0], cmd)

    resolved = os.path.realpath(lock_path)
    if os.environ.get("HEAVY_HELD") == resolved:
        os.execvp(cmd[0], cmd)

    try:
        fd = os.open(lock_path, os.O_RDONLY)
    except OSError as exc:
        print(f"heavy: cannot open {lock_path}: {exc.strerror or exc}", file=sys.stderr)
        return 2

    os.set_inheritable(fd, True)
    try:
        fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
    except BlockingIOError:
        print(
            f"heavy: waiting for {lock_path} (see who holds it: fuser -v {lock_path})",
            file=sys.stderr,
            flush=True,
        )
        fcntl.flock(fd, fcntl.LOCK_EX)

    os.environ["HEAVY_HELD"] = resolved
    os.execvp(cmd[0], cmd)


if __name__ == "__main__":
    raise SystemExit(main())
