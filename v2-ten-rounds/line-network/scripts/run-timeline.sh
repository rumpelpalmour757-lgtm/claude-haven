#!/usr/bin/env bash
set -u
export PATH=<home>/node-v22.19.0-linux-x64/bin:/usr/local/go/bin:/usr/bin:/bin
ROOT=<home>/v2-ten-rounds/line-network
RUN_ID=${1:-timeline}
VERSION=${2:-w25}
MODE=${3:-all}
PARALLEL=${4:-0}
FD_LIMIT=${5:-16384}
CPU_LIMIT=${6:-20}
ROUNDS=${7:-2}
mkdir -p "$ROOT/rounds/03/runs/$RUN_ID"
dir="<home>/r3/v2-net-$VERSION"
out="$ROOT/rounds/03/runs/$RUN_ID/$VERSION-$MODE-p$PARALLEL-fd$FD_LIMIT-cpu$CPU_LIMIT"
mkdir -p "$out"
ulimit -n "$FD_LIMIT" 2>"$out/ulimit.err" || true
export GOMAXPROCS="$CPU_LIMIT"
export CAGE_PROXY_INTEGRATION=1
export CAGE_TIMELINE=1
export CAGE_TIMELINE_ONE=$([ "$MODE" = "one" ] && echo 1 || echo 0)
export CAGE_TIMELINE_PARALLEL="$PARALLEL"
export CAGE_TIMELINE_ROUNDS="$ROUNDS"
{
  printf 'run_id=%s\nversion=%s\ncommit=%s\nmode=%s\nparallel=%s\nfd_limit=%s\ngomaxprocs=%s\nrounds=%s\nnode=%s\ngo=%s\nstart=%s\n' \
    "$RUN_ID" "$VERSION" "$(git -C "$dir" rev-parse HEAD)" "$MODE" "$PARALLEL" "$FD_LIMIT" "$CPU_LIMIT" "$ROUNDS" "$(node --version)" "$(go version)" "$(date -Ins)"
} > "$out/meta.txt"
if [ ! -x "$dir/_output/linux-deps/mihomo" ]; then
  mkdir -p "$dir/_output/linux-deps"
  cp <home>/r3/v2-net-w25/_output/linux-deps/mihomo "$dir/_output/linux-deps/mihomo"
  chmod 755 "$dir/_output/linux-deps/mihomo"
fi
sha256sum "$dir/_output/linux-deps/mihomo" > "$out/mihomo.sha256"
tmp="/tmp/v2-net-timeline-$VERSION-$$"
mkdir -p "$tmp"
cp "$dir/_output/linux-deps/mihomo" "$tmp/mihomo"
chmod 755 "$tmp/mihomo"
(cd "$dir" && go test -c -o "$tmp/managedproxy.test" ./internal/managedproxy) > "$out/build.log" 2>&1
build_code=$?
echo "build_exit=$build_code" >> "$out/meta.txt"
start_ns=$(date +%s%N)
echo "start=$(date -Ins)" > "$out/timeline.txt"
if [ "$build_code" -eq 0 ]; then
  (cd "$dir/internal/managedproxy" && "$tmp/managedproxy.test" -test.v -test.count=1 -test.run='^TestCoreCarriesEveryProtocolTimeline$') > "$out/stdout.log" 2> "$out/stderr.log"
  code=$?
else
  code=125
fi
end_ns=$(date +%s%N)
{
  printf 'exit=%s\nstart_ns=%s\nend_ns=%s\nelapsed_ms=%s\nend=%s\n' "$code" "$start_ns" "$end_ns" "$(( (end_ns-start_ns)/1000000 ))" "$(date -Ins)"
} >> "$out/meta.txt"
echo "end exit=$code $(date -Ins)" >> "$out/timeline.txt"
rm -rf "$tmp"
