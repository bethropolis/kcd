#!/bin/sh
# Sample one kcd process with cgroup v2 accounting when its scope is isolated,
# otherwise with /proc/<pid> so a shared terminal scope cannot inflate the
# numbers. Usage: idle-profile.sh PID [seconds] [output-directory]
set -eu

pid=${1:-}
seconds=${2:-600}
out=${3:-/tmp/kcd-profile-$(date -u +%Y%m%dT%H%M%SZ)}

if [ -z "$pid" ]; then
    echo "usage: $0 PID [seconds] [output-directory]" >&2
    exit 2
fi
case "$seconds" in
    ''|*[!0-9]*)
        echo "seconds must be a positive integer" >&2
        exit 2
        ;;
esac
if [ "$seconds" -lt 10 ]; then
    echo "seconds must be at least 10" >&2
    exit 2
fi
if ! kill -0 "$pid" 2>/dev/null; then
    echo "kcd process $pid is not running" >&2
    exit 1
fi

mkdir -p "$out"
threads=$(awk '/^Threads:/ { print $2; exit }' "/proc/$pid/status" 2>/dev/null || echo 0)
cgroup_rel=$(awk -F: '$1 == "0" { print $3; exit }' "/proc/$pid/cgroup" 2>/dev/null || true)
cgroup=""
cgroup_mode=0
if [ -n "$cgroup_rel" ] && [ "$cgroup_rel" != "/" ]; then
    candidate="/sys/fs/cgroup${cgroup_rel}"
    if [ -r "$candidate/cpu.stat" ] && [ -r "$candidate/pids.current" ]; then
        cgroup="$candidate"
        cgroup_pids=$(cat "$cgroup/pids.current" 2>/dev/null || echo 0)
        # A terminal scope can contain the whole desktop session. Only trust
        # cgroup CPU/RSS when it looks like the daemon's own systemd scope.
        if [ "$cgroup_pids" -le $((threads + 8)) ]; then
            cgroup_mode=1
        fi
    fi
fi

if [ "$cgroup_mode" -eq 1 ]; then
    cpu_source="cgroup"
    cpu_units="usage_usec"
    usage_now() { awk '/^usage_usec/ { print $2; exit }' "$cgroup/cpu.stat"; }
    mem_now() { cat "$cgroup/memory.current" 2>/dev/null || echo 0; }
    tasks_now() { cat "$cgroup/pids.current" 2>/dev/null || echo 0; }
else
    cpu_source="proc"
    cpu_units="jiffies"
    clk_tck=$(getconf CLK_TCK 2>/dev/null || echo 100)
    page_size=$(getconf PAGESIZE 2>/dev/null || echo 4096)
    usage_now() { awk '{ print $14 + $15; exit }' "/proc/$pid/stat"; }
    mem_now() { awk -v p="$page_size" '{ print $2 * p; exit }' "/proc/$pid/statm"; }
    tasks_now() { awk '/^Threads:/ { print $2; exit }' "/proc/$pid/status"; }
fi

{
    echo "pid: $pid"
    echo "started_utc: $(date -u +%Y-%m-%dT%H:%M:%SZ)"
    echo "duration_seconds: $seconds"
    echo "cpu_source: $cpu_source"
    echo "cgroup: ${cgroup:-none}"
    ps -p "$pid" -o pid=,ppid=,comm=,args=
} > "$out/identity.txt"

start_usage=$(usage_now)
start_ts=$(date +%s)
printf 'timestamp_utc\t%s\tmemory_bytes\ttasks\n' "$cpu_units" > "$out/samples.tsv"
printf '%s\t%s\t%s\t%s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$start_usage" "$(mem_now)" "$(tasks_now)" >> "$out/samples.tsv"

elapsed=0
while [ "$elapsed" -lt "$seconds" ]; do
    sleep 5
    if ! kill -0 "$pid" 2>/dev/null; then
        echo "process $pid exited during profiling" >&2
        exit 1
    fi
    printf '%s\t%s\t%s\t%s\n' \
        "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
        "$(usage_now)" \
        "$(mem_now)" \
        "$(tasks_now)" >> "$out/samples.tsv"
    elapsed=$(( $(date +%s) - start_ts ))
done

end_usage=$(usage_now)
end_ts=$(date +%s)
elapsed=$(( end_ts - start_ts ))
[ "$elapsed" -lt 1 ] && elapsed=1

if [ "$cgroup_mode" -eq 1 ]; then
    avg_cpu=$(awk -v d=$((end_usage - start_usage)) -v s="$elapsed" \
        'BEGIN { printf "%.4f", d / (s * 10000) }')
else
    avg_cpu=$(awk -v d=$((end_usage - start_usage)) -v hz="$clk_tck" -v s="$elapsed" \
        'BEGIN { printf "%.4f", (d * 100) / (hz * s) }')
fi
max_mem=$(awk 'NR > 1 && $3 > m { m = $3 } END { printf "%.1f", m / 1048576 }' "$out/samples.tsv")
max_tasks=$(awk 'NR > 1 && $4 > m { m = $4 } END { print m + 0 }' "$out/samples.tsv")

{
    echo "duration_seconds: $elapsed"
    echo "cpu_source: $cpu_source"
    echo "avg_cpu_percent: $avg_cpu"
    echo "max_rss_mib: $max_mem"
    echo "max_tasks: $max_tasks"
    if [ "$cgroup_mode" -eq 1 ]; then
        echo "cpu_max: $(cat "$cgroup/cpu.max" 2>/dev/null || echo unknown)"
    fi
    echo "samples: $out/samples.tsv"
} > "$out/summary.txt"

cat "$out/summary.txt"
