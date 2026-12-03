#!/bin/sh
# Check the Perf-P0 regression thresholds from the Bluetooth execution plan.
# Run from the repository root; exits non-zero when a target is missed.
set -eu

cd "$(dirname "$0")/.."

tmp="$(mktemp)"
trap 'rm -f "$tmp"' EXIT

echo "== warming up (CPU frequency ramp; not measured) =="
CGO_ENABLED=0 go test ./internal/protocol ./internal/bluetooth \
    -run '^$' \
    -bench 'BenchmarkResearch' \
    -benchtime=300ms -count=1 >/dev/null

echo "== running benchmarks (3 samples) =="
CGO_ENABLED=0 go test ./internal/protocol ./internal/bluetooth \
    -run '^$' \
    -bench 'BenchmarkResearch(ReadSmallPacket|MuxStream4K|MuxStream64K)$' \
    -benchmem -count=3 | tee "$tmp"

# Values are printed as "<number> <unit>"; take the best sample for each target.
best_max() {
    awk -v name="$1" -v unit="$2" '
        index($1, name) == 1 {
            for (i = 1; i <= NF; i++) {
                if ($i == unit) {
                    v = $(i - 1) + 0
                    if (v > best) best = v
                }
            }
        }
        END { print best + 0 }
    ' "$tmp"
}

best_min() {
    awk -v name="$1" -v unit="$2" '
        index($1, name) == 1 {
            for (i = 1; i <= NF; i++) {
                if ($i == unit) {
                    v = $(i - 1) + 0
                    if (first == 0 || v < best) { best = v; first = 1 }
                }
            }
        }
        END { print best + 0 }
    ' "$tmp"
}

fail=0
check_min() {
    label=$1 value=$2 target=$3 unit=$4
    if awk -v v="$value" -v t="$target" 'BEGIN { exit !(v >= t) }'; then
        printf 'PASS %-44s %s %s (minimum %s)\n' "$label" "$value" "$unit" "$target"
    else
        printf 'FAIL %-44s %s %s (minimum %s)\n' "$label" "$value" "$unit" "$target"
        fail=1
    fi
}

check_max() {
    label=$1 value=$2 target=$3 unit=$4
    if awk -v v="$value" -v t="$target" 'BEGIN { exit !(v <= t) }'; then
        printf 'PASS %-44s %s %s (maximum %s)\n' "$label" "$value" "$unit" "$target"
    else
        printf 'FAIL %-44s %s %s (maximum %s)\n' "$label" "$value" "$unit" "$target"
        fail=1
    fi
}

small_ns=$(best_min BenchmarkResearchReadSmallPacket ns/op)
small_b=$(best_max BenchmarkResearchReadSmallPacket B/op)
small_alloc=$(best_max BenchmarkResearchReadSmallPacket allocs/op)
mux4_mb=$(best_max BenchmarkResearchMuxStream4K MB/s)
mux4_b=$(best_max BenchmarkResearchMuxStream4K B/op)
mux4_alloc=$(best_max BenchmarkResearchMuxStream4K allocs/op)
mux64_mb=$(best_max BenchmarkResearchMuxStream64K MB/s)
mux64_b=$(best_max BenchmarkResearchMuxStream64K B/op)
mux64_alloc=$(best_max BenchmarkResearchMuxStream64K allocs/op)

check_max "small packet latency" "$small_ns" 2500 ns/op
check_max "small packet bytes" "$small_b" 300 B/op
check_max "small packet allocations" "$small_alloc" 7 allocs/op
check_min "mux 4 KiB throughput" "$mux4_mb" 250 MB/s
check_max "mux 4 KiB bytes" "$mux4_b" 300 B/op
check_max "mux 4 KiB allocations" "$mux4_alloc" 3 allocs/op
check_min "mux 64 KiB throughput" "$mux64_mb" 250 MB/s
check_max "mux 64 KiB bytes" "$mux64_b" 2048 B/op
check_max "mux 64 KiB allocations" "$mux64_alloc" 40 allocs/op

if [ "$fail" -ne 0 ]; then
    echo "bench-check: FAILED"
    exit 1
fi
echo "bench-check: PASSED"
