# Local message latency

How long does it take for a waiting agent to see a message? The
[M2 benchmark](https://github.com/wallter/a2p2/blob/v0.7.0/internal/bench/load_test.go#L236-L251)
starts a daemon with an empty home, registers two labels and sends
2,000 addressed 200-byte messages, one at a time. The clock starts before
the local send call and stops when the waiting inbox returns the message.
The reader confirms each page. The test repeats with the inbox filtered
to the local room.

## Results for v0.7.0

Three runs on one Linux amd64 host with an Intel Core i5-13600K and
Go 1.27.4. Times are in milliseconds. Each row describes a separate run,
so the ranges in the README are ranges of per-run medians. The rows for
all rooms use an unfiltered inbox on the same host.

| Inbox filter | Run | Messages | Median (ms) | p95 (ms) | p99 (ms) |
| --- | ---: | ---: | ---: | ---: | ---: |
| Local | 1 | 2000 | 2.744 | 4.486 | 5.333 |
| Local | 2 | 2000 | 3.435 | 4.956 | 6.066 |
| Local | 3 | 2000 | 3.201 | 4.661 | 5.628 |
| All rooms | 1 | 2000 | 2.891 | 4.523 | 5.583 |
| All rooms | 2 | 2000 | 3.222 | 4.722 | 5.491 |
| All rooms | 3 | 2000 | 3.288 | 4.831 | 5.919 |

## Repeat the measurement

In a fresh checkout of tag `v0.7.0`, run the following from the repository root.

```sh
scripts/bench.sh --only M2 --runs 3
```

The script prints the results directory. Compare the `M2 send->visible`
lines for the same inbox filter. The separate `[send call only]` lines
stop before the receiving inbox returns.

Disk latency, load and hardware affect these times. The test uses a local
socket and a waiting reader. It does not measure delivery over a network,
time to wake a session, file transfers, or model inference. For a separate
experiment with several workers, use the M8 cases in
[the benchmark script](../scripts/bench.sh).

## File fetch on the development branch

Two M10 runs used a development build based on `0e15775` on the same host.
Each started two daemons and fetched a file over loopback. The timer
starts after the recipient sees the attachment and ends when the file
is available locally. It excludes the initial send and any approval time.

| File and simulated link | Run 1 | Run 2 |
| --- | ---: | ---: |
| 256 MiB, unrestricted loopback | 0.971 s | 0.968 s |
| 16 MiB, capped at 20 Mbit/s, one waiting fetch | 7.11 s | 7.11 s |

Run `scripts/bench.sh --only M10 --runs 2` from that development revision.
For the capped case, use the elapsed time in the line for a 120-second
wait. See [the test](../internal/bench/files_test.go) for the link simulation.
These measurements describe one computer. A physical network adds latency
and contention that the simulation doesn't reproduce.
