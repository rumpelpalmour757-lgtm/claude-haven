#!/usr/bin/env bash
set -eu
export PATH=<workspace>/node-v22.19.0-linux-x64/bin:/usr/local/go/bin:/usr/bin:/bin
export CAGE_PROXY_INTEGRATION=1
ROOT=<workspace>/OneDrive/<docs>/deepseek-harness/default-workspace/v2-ten-rounds/line-network
DIR=<workspace>/r3/v2-net-w25
OUT=${1:-direct-original-w25-v5}
OUTDIR="$ROOT/rounds/04/$OUT"
mkdir -p "$OUTDIR"
commit=$(git -C "$DIR" rev-parse HEAD)
start_utc=$(date -u +%Y-%m-%dT%H:%M:%S.%NZ)
start_ns=$(date +%s%N)
printf 'run_id=%s\nversion=w25\ncommit=%s\nplatform=Linux Ubuntu-24.04 WSL2 x86_64\ncommand=go test -c + managedproxy.test -test.v -test.run=^TestCoreCarriesEveryProtocol$\nmode=direct-underlying-test-binary CAGE_PROXY_INTEGRATION=1\nstart_utc=%s\n' "$OUT" "$commit" "$start_utc" > "$OUTDIR/meta.txt"
sha256sum "$DIR/_output/linux-deps/mihomo" > "$OUTDIR/mihomo.sha256"
# Copy mihomo binary next to where the test will run
mkdir -p "$DIR/internal/managedproxy"
cp "$DIR/_output/linux-deps/mihomo" "$DIR/internal/managedproxy/mihomo"
chmod 755 "$DIR/internal/managedproxy/mihomo"
# Build managedproxy test binary from the managedproxy package directory
(cd "$DIR/internal/managedproxy" && go test -c -o "$OUTDIR/managedproxy.test" .) > "$OUTDIR/build.log" 2>&1 || true
# Run the test binary from its own directory with correct working dir and core beside it
cd "$DIR/internal/managedproxy" && "$OUTDIR/managedproxy.test" -test.v -test.count=1 -test.run='^TestCoreCarriesEveryProtocol$' > "$OUTDIR/stdout-full-test-v.log" 2> "$OUTDIR/stderr-full-test-v.log"
code=$?
echo "code=$code" >> "$OUTDIR/meta.txt"
end_ns=$(date +%s%N)
end_utc=$(date -u +%Y-%m-%dT%H:%M:%S.%NZ)
printf 'exit=%s\nstart_ns=%s\nend_ns=%s\nelapsed_ms=%s\nend_utc=%s\n' "$code" "$start_ns" "$end_ns" "$(( (end_ns-start_ns)/1000000 ))" "$end_utc" >> "$OUTDIR/meta.txt"
