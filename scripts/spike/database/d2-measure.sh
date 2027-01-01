#!/bin/sh
# usage: d2-measure.sh <pod> [seconds]  -- cgroup v2のメモリとCPU使用率(アイドル)
K="kubectl --context kind-minerva-dev -n spike-db"
P=$1; S=${2:-60}
cpu() { $K exec $P -c postgres -- sh -c "grep usage_usec /sys/fs/cgroup/cpu.stat" | awk '{print $2}'; }
a=$(cpu); sleep $S; b=$(cpu)
echo "cpu_millicores_idle=$(( (b-a)/S/1000 ))"
$K exec $P -c postgres -- sh -c 'echo mem_current_MiB=$(( $(cat /sys/fs/cgroup/memory.current)/1048576 )); echo mem_peak_MiB=$(( $(cat /sys/fs/cgroup/memory.peak 2>/dev/null || echo 0)/1048576 )); grep -E "^(anon|file|shmem) " /sys/fs/cgroup/memory.stat'
