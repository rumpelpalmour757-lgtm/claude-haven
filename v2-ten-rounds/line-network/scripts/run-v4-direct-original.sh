#!/usr/bin/env bash
set -u
export PATH=<workspace>/node-v22.19.0-linux-x64/bin:/usr/local/go/bin:/usr/bin:/bin
ROOT=<workspace>/OneDrive/<docs>/deepseek-harness/default-workspace/v2-ten-rounds/line-network
DIR=<workspace>/r3/v2-net-w25
OUT=${1:-v4-direct-original}
OUTDIR="$ROOT/rounds/04/$OUT"
mkdir -p "$OUTDIR"
commit=$(git -C "$DIR" rev-parse HEAD)
start_utc=$(date -u +%Y-%m-%dT%H:%M:%S.%NZ)
start_ns=$(date +%s%N)
printf 'run_id=%s\nversion=w25\ncommit=%s\nplatform=Linux Ubuntu-24.04 WSL2 x86_64\ncommand=go test -c + managedproxy.test -test.v -test.run=^TestCoreCarriesEveryProtocol$\nmode=direct-underlying-test-binary\nstart_utc=%s\n' "$OUT" "$commit" "$start_utc" > "$OUTDIR/meta.txt"
sha256sum "$DIR/_output/linux-deps/mihomo" > "$OUTDIR/mihomo.sha256"
tmp="/tmp/v4-direct-original-$$"
mkdir -p "$tmp"
cp "$DIR/_output/linux-deps/mihomo" "$tmp/mihomo"
chmod 755 "$tmp/mihomo"
(cd "$DIR" && go test -c -o "$tmp/managedproxy.test" ./internal/managedproxy) > "$OUTDIR/build.log" 2>&1
build_code=$?
echo "build_exit=$build_code" >> "$OUTDIR/meta.txt"
if [ "$build_code" -eq 0 ]; then
  (cd "$DIR/internal/managedproxy" && "$tmp/managedproxy.test" -test.v -test.count=1 -test.run='^TestCoreCarriesEveryProtocol$') > "$OUTDIR/stdout-full-test-v.log" 2> "$OUTDIR/stderr-full-test-v.log"
  code=$?
else
  code=125
fi
end_ns=$(date +%s%N)
end_utc=$(date -u +%Y-%m-%dT%H:%M:%S.%NZ)
printf 'exit=%s\nstart_ns=%s\nend_ns=%s\nelapsed_ms=%s\nend_utc=%s\n' "$code" "$start_ns" "$end_ns" "$(( (end_ns-start_ns)/1000000 ))" "$end_utc" >> "$OUTDIR/meta.txt"
rm -rf "$tmp"
