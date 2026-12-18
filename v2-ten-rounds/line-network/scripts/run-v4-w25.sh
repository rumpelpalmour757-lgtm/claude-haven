#!/usr/bin/env bash
set -u
export PATH=<workspace>/node-v22.19.0-linux-x64/bin:/usr/local/go/bin:/usr/bin:/bin
ROOT=<workspace>/OneDrive/<docs>/deepseek-harness/default-workspace/v2-ten-rounds/line-network
DIR=<workspace>/r3/v2-net-w25
START=${1:-1}
END=${2:-7}
ORDER_LOG="$ROOT/rounds/04/w25-cold-order.tsv"
mkdir -p "$ROOT/rounds/04"
printf 'order_index\trun_id\tversion\tcommit\tmode\tstart_utc\tend_utc\telapsed_ms\texit\tstdout_summary\n' > "$ORDER_LOG"
for i in $(seq "$START" "$END"); do
  run_id="v4-w25-cold-$i"
  out="$ROOT/rounds/04/$run_id"
  mkdir -p "$out"
  commit=$(git -C "$DIR" rev-parse HEAD)
  start_utc=$(date -u +%Y-%m-%dT%H:%M:%S.%NZ)
  start_ns=$(date +%s%N)
  printf 'run_id=%s\norder_index=%s\nversion=w25\ncommit=%s\nplatform=Linux Ubuntu-24.04 WSL2 x86_64\ncommand=node scripts/test-proxy-core.mjs _output/linux-deps/mihomo --lifecycle\nmode=independent-cold-start\nstart_utc=%s\n' "$run_id" "$i" "$commit" "$start_utc" > "$out/meta.txt"
  sha256sum "$DIR/_output/linux-deps/mihomo" > "$out/mihomo.sha256"
  echo "start $start_utc" > "$out/timeline.txt"
  (cd "$DIR" && node scripts/test-proxy-core.mjs _output/linux-deps/mihomo --lifecycle) > "$out/stdout.log" 2> "$out/stderr.log"
  code=$?
  end_ns=$(date +%s%N)
  end_utc=$(date -u +%Y-%m-%dT%H:%M:%S.%NZ)
  elapsed=$(( (end_ns-start_ns)/1000000 ))
  printf 'exit=%s\nstart_ns=%s\nend_ns=%s\nelapsed_ms=%s\nend_utc=%s\n' "$code" "$start_ns" "$end_ns" "$elapsed" "$end_utc" >> "$out/meta.txt"
  echo "end $end_utc exit=$code" >> "$out/timeline.txt"
  summary=$(tr '\n' ' ' < "$out/stdout.log" | sed 's/  */ /g')
  printf '%s\t%s\tw25\t%s\tindependent-cold-start\t%s\t%s\t%s\t%s\t%s\n' "$i" "$run_id" "$commit" "$start_utc" "$end_utc" "$elapsed" "$code" "$summary" >> "$ORDER_LOG"
done
