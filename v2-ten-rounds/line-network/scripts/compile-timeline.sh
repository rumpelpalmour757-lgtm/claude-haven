#!/usr/bin/env bash
set -u
export PATH=<home>/node-v22.19.0-linux-x64/bin:/usr/local/go/bin:/usr/bin:/bin
ROOT=<home>/v2-ten-rounds/line-network
RUN_ID=${1:-compile-check}
shift || true
mkdir -p "$ROOT/rounds/03/runs/$RUN_ID"
for v in "$@"; do
  dir="<home>/r3/v2-net-$v"
  out="$ROOT/rounds/03/runs/$RUN_ID/$v-compile.log"
  echo "compile $v $(date -Ins)" > "$out"
  (cd "$dir" && go test ./internal/managedproxy -run '^$' -count=1) >> "$out" 2>&1
  echo "exit=$? $(date -Ins)" >> "$out"
done
