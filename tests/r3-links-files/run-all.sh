#!/bin/bash
# Runs the whole link matrix for two versions, new and old guest, in a private
# PID namespace so /proc/1 is this harness in the host network namespace, as
# systemd is in a real guest.
# Usage (root): run-all.sh <label-1> <worktree-1> <label-2> <worktree-2> <results.jsonl>
# The wrappers come from prepare-version.sh: <label>.wrap.txt next to this script.
set -u
H=$(cd "$(dirname "$0")" && pwd)
: >"$5"
exec unshare -pf --mount-proc bash -c '
  H=$1 L1=$2 T1=$3 L2=$4 T2=$5 R=$6
  for g in new old; do
    "$H/run-links-matrix.sh" "$L1" "$T1" "$H/$L1.wrap.txt" $g "$R" | tail -1
    "$H/run-links-matrix.sh" "$L2" "$T2" "$H/$L2.wrap.txt" $g "$R" | tail -1
  done' _ "$H" "$1" "$2" "$3" "$4" "$5"
