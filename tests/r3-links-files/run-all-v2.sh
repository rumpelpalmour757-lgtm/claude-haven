#!/bin/bash
# v2 of run-all.sh: one matrix run in a private PID namespace (so /proc/1 is
# the harness in the host network namespace, as systemd is in a real guest).
# Usage (root): run-all-v2.sh <results.jsonl> -- <run-links-matrix-v2.sh arguments without results>
set -u
H=$(cd "$(dirname "$0")" && pwd)
R=$1; shift; [ "$1" = -- ] && shift
exec unshare -pf --mount-proc "$H/run-links-matrix-v2.sh" "$@" "$R"
