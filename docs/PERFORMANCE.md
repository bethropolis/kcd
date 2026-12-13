# Performance measurements

Record measurements on the same host, with the same Go build and network
conditions before and after an idle-path change. Each scenario runs for at
least ten minutes. This document contains no baseline values until they have
been collected on a live daemon.

## Scenarios

| ID | Daemon state | Measurements to record |
|---|---|---|
| A | No paired devices; daemon idle | CPU, context switches, syscalls, wakeups/min |
| B | All paired devices connected; nothing playing | CPU, context switches, timer-related syscalls, wakeups/min |
| C | One paired device offline | Retry cadence, CPU, context switches, wakeups/min |
| D | Paired device unseen for more than 24 hours | CPU, context switches, timer-related syscalls, wakeups/min |
| E | Desktop music playing | D-Bus calls/min, CPU, context switches |
| F | Unfiltered `kcd watch` running | Same measurements as B |

| Scenario | Before | After | Date, host, build, notes |
|---|---|---|---|
| A | Pending live measurement | Pending live measurement | |
| B | Standing wakeups, discovery broadcast spin | Mean CPU: 0.02%, Peak: 2.0%, Total: ~870ms user+kernel, RSS: 8.9 MiB (peak 17.5 MiB), Ctx switch: 0.0/s | 2026-11-07, Linux 7.2.15-1-omarchy, dev/next (5a8e84c), ryuk continuous 1h 4m (3,864 samples) |
| C | Pending live measurement | Pending live measurement | |
| D | Pending live measurement | Pending live measurement | |
| E | Pending live measurement | Pending live measurement | |
| F | Pending live measurement | Pending live measurement | |

## Capture

Find the daemon PID, then run the profiler once per scenario:

```sh
pid=$(pgrep -x kcd)
scripts/idle-profile.sh "$pid" 600 /tmp/kcd-profile-scenario-a
```

The script records process identity and, when installed, `pidstat` CPU/context
switch samples and `perf trace` syscall summaries. It falls back to `strace`;
if neither syscall tracer exists, it records that omission. Run `sudo powertop`
separately when system wakeup counts are needed. For goroutine state, capture a
Go pprof goroutine dump if the daemon is running with an explicitly configured
pprof endpoint; kcd does not expose pprof by default.

Do not compare a missing tool's output as zero. Record the tool and any
permission limits alongside the measurements. Keep raw captures outside the
repository and copy only summarized values and relevant conditions here.

## Bluetooth transport (2026-12-02)

Bluetooth is opt-in and experimental. The transport adds no idle timer or
background scan; the profile is registered once and reconnect is driven by
link loss.

| Scenario | Measurement | Notes |
|---|---|---|
| BT connected, idle vs BT off | **0.0327% of one core**, **+0.73 MiB RSS**, **+0.68 MiB anon**, 11 tasks | Same host and build; production snapshot 16.4 MiB current / 19.9 MiB peak, 13 tasks; `GOMEMLIMIT=48MiB`, `MemoryMax=128M` |
| Idle RFCOMM soak | One drop after **140.93 s**, recovery **78 s / 5 attempts** | Cause not proven; a second 10-minute run was stable. Do not add a keepalive before HCI/Android captures. |
| 60-minute soak (2026-12-02) | Failed at **26.8 min**; HCI Disconnect Complete 0x08, immediate reconnect Page Timeout 0x04 | Phone stopped answering paging; no reconnect in 45 min; another BR/EDR device also timed out. No keepalive added. |
| Link teardown logging | Address, incoming/outgoing direction, lifetime, mux close cause | Added after the hardware test; use these fields in the next soak. |

### Reconnect backoff decision (2026-12-12)

Android wedges its Bluetooth accept loop for ~30 s after a mid-handshake
close (see the `defaultLinkCloseSettle` rationale in `internal/bluetooth`),
while the first reconnect retry waits only `reconnect.initial_backoff`
(default 2 s, doubling to the cap), so early retries predictably land inside
the wedge and fail. Decision: keep the backoff unchanged. The doubling
sequence (2 s, 4 s, 8 s, 16 s, 32 s) crosses the wedge window by the fifth
retry without delaying ordinary restart recovery, the classification in
`internal/bluetooth` (`ClassifyDialError`) keeps those expected failures at
debug level instead of warning per attempt, and shortening the first retry
further would only add dials against a phone that cannot accept yet. Revisit
only with a captured phone trace showing the wedge is shorter than 30 s.

### Packet and multiplexer budgets

Measured on Intel i5-6300U, Go 1.26.10, `-count=1`. The mux results below used
the historical 16 KiB credit window. The transport now uses 4 KiB to match the
Android and KDE desktop channel buffers, so current throughput is lower and
host-dependent:

| Benchmark | Result (16 KiB window) | Reference |
|---|---:|---:|
| `BenchmarkResearchReadSmallPacket` | 1,792–1,860 ns/op, 256 B/op, 7 allocs | host-specific latency, ≤300 B, ≤7 allocs |
| `BenchmarkResearchMuxStream4K` | 340–375 MB/s, 56–61 B/op, 0 allocs | ≥20 MB/s, ≤300 B, ≤3 allocs |
| `BenchmarkResearchMuxStream64K` | 337–376 MB/s, 129–215 B/op, 0 allocs | ≥20 MB/s, ≤2 KB, ≤40 allocs |

The script warms the CPU for 300 ms before measuring, then reports misses as
advisory unless `BENCH_STRICT=1` is set. Compare numbers on the same host; the
absolute throughput figures are not portable between machines.

`just bench` alone is diagnostic. On the current i5-6200U host with the 4 KiB
window it measured 8.9–12.5 µs for the small packet and 27–39 / 23–37 MB/s for
4 KiB / 64 KiB. That is still orders of magnitude above real RFCOMM throughput;
use the checker for regressions, not as a cross-host target.

### 2026-12-03 verification

| Check | Result |
|---|---|
| `scripts/bench-check.sh` | Reference (16 KiB window): small packet 2,472 ns/op, 256 B/op, 7 allocs; 4 KiB 283.9 MB/s; 64 KiB 314.6 MB/s. Current 4 KiB window on i5-6200U: 8.9–12.5 µs, 27–39 / 23–37 MB/s (advisory) |
| `go test ./...` | PASS, all packages |
| `go test -p 1 -race ./...` | PASS, all packages |
| `go vet ./...`, `golangci-lint run`, gofmt | Clean |
| Static build | Statically linked, stripped ELF; `go mod tidy` unchanged |

### Remaining reliability research

Bluetooth remains opt-in and experimental. The open gates are:

1. **Capture the RFCOMM drop cause** with root `btmon` and Android logcat.
   The 2026-12-02 trace showed HCI `Disconnect Complete 0x08` followed by
   `Page Timeout 0x04`; that points at the phone/controller becoming
   unreachable, not at kcd's read loop, but it is not yet isolated from
   Wi-Fi/coexistence or another BR/EDR service.
2. **Validate the new already-connected recovery on hardware.** BlueZ
   `br-connection-already-connected` must now resolve through
   `DisconnectProfile` + one retry without a manual re-pair.
3. **Run isolated 30–60 minute soaks** with phone Wi-Fi off/on, the unpaired
   LAN peer absent/present, and the desktop Bluetooth provider disabled/enabled.
4. **Verify IPC restart ownership on the live systemd unit** after stopping
   the old daemon; the socket must survive client reconnects and must not be
   unlinked by a superseded process.
5. **Verify MPRIS stale grace on a real client.** The last track should remain
   for 30 seconds with `stale:true`, then clear; a fresh update must clear it
   immediately.
6. **Run integration tests with UDP/TCP 1716 free** and point the Quickshell
   watch client at the same rebuilt binary as the daemon.
7. **Decide on a keepalive only after evidence.** No idle ticker, periodic
   scan, or HCI keepalive is justified without a captured trace and a recorded
   decision here.

## Profiling the daemon

`scripts/idle-profile.sh` uses cgroup v2 CPU/memory/task counters only when
the daemon's cgroup is isolated; if the daemon shares a terminal scope, it
falls back to `/proc/<pid>` jiffies, RSS and thread counts. It writes
`samples.tsv`, `summary.txt` and `identity.txt`. Run each scenario for at least
ten minutes on the same host and build; keep raw captures outside the
repository.
