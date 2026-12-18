#!/usr/bin/env bash
set -u
export PATH=<home>/node-v22.19.0-linux-x64/bin:/usr/local/go/bin:/usr/bin:/bin
ROOT=<home>/v2-ten-rounds/line-network
ORDER=${ORDER:-"w25 w24 w26 w32 w25 w26 w24 w32 w25 w26 w24 w32"}
RUN_ID=${RUN_ID:-$(date +%Y%m%dT%H%M%S%z)}
mkdir -p "$ROOT/rounds/03/runs/$RUN_ID"
printf 'run_id=%s\nstart=%s\nnode=%s\ngo=%s\nuname=%s\n' "$RUN_ID" "$(date -Ins)" "$(node --version)" "$(go version)" "$(uname -a)" > "$ROOT/rounds/03/runs/$RUN_ID/environment.txt"
for v in $ORDER; do
  dir="<home>/r3/v2-net-$v"
  [ -d "$dir" ] || continue
  mkdir -p "$ROOT/rounds/03/runs/$RUN_ID/$v"
  printf 'version=%s\ncommit=%s\nstart=%s\n' "$v" "$(git -C "$dir" rev-parse HEAD)" "$(date -Ins)" > "$ROOT/rounds/03/runs/$RUN_ID/$v/meta.txt"
  if [ ! -x "$dir/_output/linux-deps/mihomo" ]; then
    mkdir -p "$dir/_output/linux-deps"
    cp <home>/r3/v2-net-w25/_output/linux-deps/mihomo "$dir/_output/linux-deps/mihomo"
    chmod 755 "$dir/_output/linux-deps/mihomo"
  fi
  sha256sum "$dir/_output/linux-deps/mihomo" > "$ROOT/rounds/03/runs/$RUN_ID/$v/mihomo.sha256" 2>&1
  echo "start $v $(date -Ins)" >> "$ROOT/rounds/03/runs/$RUN_ID/$v/timeline.txt"
  start_ns=$(date +%s%N)
  (cd "$dir" && node scripts/test-proxy-core.mjs _output/linux-deps/mihomo --lifecycle) > "$ROOT/rounds/03/runs/$RUN_ID/$v/stdout.log" 2> "$ROOT/rounds/03/runs/$RUN_ID/$v/stderr.log"
  code=$?
  end_ns=$(date +%s%N)
  printf 'exit=%s\nstart_ns=%s\nend_ns=%s\nelapsed_ms=%s\nend=%s\n' "$code" "$start_ns" "$end_ns" "$(( (end_ns-start_ns)/1000000 ))" "$(date -Ins)" >> "$ROOT/rounds/03/runs/$RUN_ID/$v/meta.txt"
  echo "end $v exit=$code $(date -Ins)" >> "$ROOT/rounds/03/runs/$RUN_ID/$v/timeline.txt"
done
printf 'done=%s\n' "$(date -Ins)" >> "$ROOT/rounds/03/runs/$RUN_ID/environment.txt"
