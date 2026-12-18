#!/usr/bin/env bash
set -eu
export PATH=<workspace>/node-v22.19.0-linux-x64/bin:/usr/local/go/bin:/usr/bin:/bin
export CAGE_PROXY_INTEGRATION=1
ROOT=<workspace>/OneDrive/<docs>/deepseek-harness/default-workspace/v2-ten-rounds/line-network
DIR=<workspace>/r3/v2-net-w25
OUT=${1:-direct-original-w25-v7}
OUTDIR="$ROOT/rounds/04/$OUT"
mkdir -p "$OUTDIR"
commit=$(git -C "$DIR" rev-parse HEAD)
start_utc=$(date -u +%Y-%m-%dT%H:%M:%S.%NZ)
start_ns=$(date +%s%N)
printf 'run_id=%s\nversion=w25\ncommit=%s\nplatform=Linux Ubuntu-24.04 WSL2 x86_64\ncommand=go test -c + managedproxy.test -test.v -test.run=^TestCoreCarriesEveryProtocol$\nmode=direct-underlying-test-binary CAGE_PROXY_INTEGRATION=1\nstart_utc=%s\n' "$OUT" "$commit" "$start_utc" > "$OUTDIR/meta.txt"
sha256sum "$DIR/_output/linux-deps/mihomo" > "$OUTDIR/mihomo.sha256"
# The go test -c binary expects mihomo in same dir or ../proxy-core/
# Build test binary from managedproxy package
(cd "$DIR/internal/managedproxy" && go test -c -o "$OUTDIR/managedproxy.test" .) > "$OUTDIR/build.log" 2>&1 || true
# Place mihomo as just "mihomo" in OUTDIR (same dir as test binary)
cp "$DIR/_output/linux-deps/mihomo" "$OUTDIR/mihomo"
chmod 755 "$OUTDIR/mihomo"
# Run the test binary from OUTDIR with mihomo beside it
cd "$OUTDIR" && "$OUTDIR/managedproxy.test" -test.v -test.count=1 -test.run='^TestCoreCarriesEveryProtocol$' > "$OUTDIR/stdout-full-test-v.log" 2> "$OUTDIR/stderr-full-test-v.log" || true
code=$?
echo "code=$code" >> "$OUTDIR/meta.txt"
end_ns=$(date +%s%N)
end_utc=$(date -u +%Y-%m-%dT%H:%M:%S.%NZ)
printf 'exit=%s\nstart_ns=%s\nend_ns=%s\nelapsed_ms=%s\nend_utc=%s\n' "$code" "$start_ns" "$end_ns" "$(( (end_ns-start_ns)/1000000 ))" "$end_utc" >> "$OUTDIR/meta.txt"
