# Local message latency

How long does it take for a waiting agent to see a message? The
[M2 benchmark](https://github.com/wallter/a2p2/blob/v0.7.0/internal/bench/load_test.go#L236-L251)
starts a daemon with an empty home, registers two labels and sends
2,000 addressed 200-byte messages, one at a time. The clock starts before
the local send call and stops when the waiting inbox returns the message.
The reader confirms each page. The test repeats with the inbox filtered
to the local room.

## Wire v3 local overhead (v0.9.0)

Measured uncontended on one Linux amd64 host (`i5-13600K`, NVMe `ext4` via
`TMPDIR=/var/tmp`, Go 1.27.4, commit `2e2c96e`). Local Unix-socket messaging
uses no transport encryption (`ML-KEM-1024 + P-384` mTLS runs only between
machines), while every stored record is signed with `ML-DSA-87 + P-384`,
verified after signing before storage (D85), and committed with SQLite WAL
`synchronous=FULL`:

| Operation | Median / ns-per-op (NVMe `ext4`) | Command / benchmark |
| --- | ---: | --- |
| `CompositeSign` (`ML-DSA-87 + P-384`) | 0.569 ms | `go test -tags=bench -bench=BenchmarkCompositeSign ./internal/bench` (76% `ML-DSA-87`, 24% `P-384`) |
| `CompositeVerify` (uncached, first check) | 0.571 ms | `go test -tags=bench -bench=BenchmarkCompositeVerify$ ./internal/bench` (70% `P-384`, 28% `ML-DSA-87`) |
| `CompositeVerifyRemembered` (D85 memo hit) | 0.0086 ms | `go test -tags=bench -bench=BenchmarkCompositeVerifyRemembered ./internal/bench` (`0 allocs/op`) |
| Local daemon `send` (200 B, serial) | 3.44 ms | `scripts/bench.sh --only M1 --quick` (277 sends/s: ~1.18 ms sign+verify, ~0.5–0.9 ms WAL `fsync`, socket/JSON) |
| Local daemon `send -> visible` (200 B) | 4.68–4.90 ms | `scripts/bench.sh --only M2 --quick` (local room 4.68 ms; all rooms 4.90 ms) |
| Local daemon `inbox` (empty) | 0.59 ms | `go test -tags=bench -bench=BenchmarkSocketInboxEmpty ./internal/bench` (read-only) |
| Local daemon `ack` (handled record) | 3.73 ms | Signed durable record (same sign+verify+WAL `fsync` path as `send`) |
| 8-pair concurrent swarm (`send+inbox+seen+ack`) | 94.4 cycles/s | 400 full 4-step cycles over Unix socket on NVMe `ext4` in 4.24 s |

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

## Two hours with 1,400 local inboxes

A Linux development build at [`9719d12`](https://github.com/wallter/a2p2/commit/9719d12887c01317ebc58bf3f5cfda0bf6fe7f02)
delivered **72,000 of 72,000** short, addressed messages. The median
time from starting a send to observing the wake was 2.65 ms. The run
recorded no wrong wakes, repeats or transport errors.

| Development build | Send attempts | Delivered | Median | p95 | p99 | Slowest |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `fb3af86` | 48,640 | 48,639 | 26.58 ms | 160.66 ms | 454.40 ms | 29.14 s |
| `a229fcd` | 72,000 | 72,000 | 2.72 ms | 5.00 ms | 6.45 ms | 58.67 ms |
| `9719d12` | 72,000 | 72,000 | 2.65 ms | 4.73 ms | 6.19 ms | 63.08 ms |

Each row covers one two-hour run on the same host. A single sender
attempted a message every 100 ms, choosing a recipient at random.
Slow sends delayed subsequent attempts on `fb3af86`, so the sender
attempted 48,640 messages in that run. It had one failed send,
one wrong wake and five transport errors. The
[changes between builds](https://github.com/wallter/a2p2/compare/fb3af86...a229fcd)
include indexing waiting inboxes by recipient and skipping unrelated
messages on repeated reads.

The load generator used 1,400 distinct labels, with 64 process-based
readers and 1,336 local socket clients. It split them evenly across
wait, watch, peek and MCP modes. All three daemons used
`GOMAXPROCS=4` and profiling instrumentation. The first two used Go
1.27.4. The third used Go 1.27.5, with the load generator still on
Go 1.27.4. One run per build is too little to attribute small timing
differences to any particular change.
The separate load generator is outside this repository. The M2 script
above cannot reproduce this test. These timings
describe a local workload with no model inference or network transfer.
They do not establish a maximum number of agents or a release guarantee.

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
