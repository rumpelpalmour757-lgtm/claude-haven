#!/bin/sh
set -u
printf 'uname=%s\n' "$(uname -a)"
. /etc/os-release
printf 'os_release=%s %s\n' "${ID:-unknown}" "${VERSION_ID:-unknown}"
printf 'arch=%s\n' "$(uname -m)"
printf 'cpu_logical=%s\n' "$(nproc)"
awk -F: '/model name/{print "cpu_model=" $2; exit}' /proc/cpuinfo
awk '/MemTotal|MemAvailable|SwapTotal/{print "mem_" $1 "=" $2 "kB"}' /proc/meminfo
printf 'hostname=%s\n' "$(hostname)"
printf 'disk_root\n'
df -B1 / | tail -n 1
printf 'ulimits\n'
ulimit -a
printf 'cgroup\n'
for f in /sys/fs/cgroup/cpu.max /sys/fs/cgroup/memory.max /sys/fs/cgroup/pids.max; do
  if [ -r "$f" ]; then printf '%s=%s\n' "$f" "$(cat "$f")"; fi
done
printf 'versions\n'
for x in go node python3 git; do
  if command -v "$x" >/dev/null 2>&1; then
    printf '%s=%s\n' "$x" "$("$x" --version 2>&1 | head -n 1)"
  else
    printf '%s=MISSING\n' "$x"
  fi
done
