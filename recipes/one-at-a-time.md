# Run heavy commands one at a time

Use one machine-wide advisory lock file, `~/.heavy.lock`, so full test suites
and benchmarks from any project on the same machine wait their turn instead of
colliding or waking every agent in a room with start and end posts.

## Rules

1. Wrap a whole-repository suite or a benchmark in flock on `~/.heavy.lock`,
   the one path for every project on the machine. Two paths are two locks.
   Small targeted runs go without it.
2. Do not post the start or the end of a run to the room. Send the result only
   to whoever acts on it.
3. Start the wrapped command in the background, since waiting for an earlier
   run can outlast a foreground timeout.
4. Never take a second lock inside a command that already holds `~/.heavy.lock`.
5. The lock ends when the command and every process it started have ended.
   `fuser -v ~/.heavy.lock` lists holders and waiters. To override a stuck run,
   the person stops the holding process. Never delete `~/.heavy.lock`: the next
   run would create and lock a different inode.
6. The lock is advisory and does not limit CPU or memory on its own. Pair it
   with `nice -n 15` and `go test -p` when needed.

## Commands

```bash
flock -w 3600 -E 75 ~/.heavy.lock make check
```

Waits up to an hour. Exits with the command's own status, or `75` if the lock
was not free in time.

```bash
flock -n -E 75 ~/.heavy.lock true
```

Exits `0` when free and `75` when held.

```bash
fuser -v ~/.heavy.lock
```

Lists processes that currently hold or wait on `~/.heavy.lock`.

`flock(1)` ships with `util-linux` on Linux. On macOS (or where `flock(1)` is
unavailable), use a small Python wrapper around `fcntl.flock`, such as
`scripts/heavy.py` in this repository.

## Opting in

Create the file once per machine (`touch ~/.heavy.lock`, or let the first
flock run create it). Repositories that wrap their heavy targets in
`scripts/heavy.py` take `~/.heavy.lock` automatically once that file exists and
leave contributors without the file untouched.
