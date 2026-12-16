#!/usr/bin/env bash
# R3 one-environment matrix: runs TestR3OneEnv at one product commit in a new
# temporary worktree that is always removed afterwards. No network (GOPROXY=off).
# Usage: run.sh COMMIT OUT_DIR [REPO=/home/claude/claude-haven]
set -euo pipefail
COMMIT_IN=${1:?commit}; OUT=${2:?out dir}; REPO=${3:-/home/claude/claude-haven}
HERE=$(cd "$(dirname "$0")" && pwd)
TESTROOT=$(git -C "$HERE" rev-parse --show-toplevel)
COMMIT=$(git -C "$REPO" rev-parse --verify "${COMMIT_IN}^{commit}")
mkdir -p "$OUT"
WT=$(mktemp -d /home/claude/r3oe-run-XXXXXX); rmdir "$WT"
cleanup() { git -C "$REPO" worktree remove --force "$WT" >/dev/null 2>&1 || rm -rf "$WT"; git -C "$REPO" worktree prune || true; }
trap cleanup EXIT
git -C "$REPO" worktree add -q --detach "$WT" "$COMMIT"
mkdir -p "$WT/internal/workbench/web"
[ -f "$WT/internal/workbench/web/index.html" ] || echo '<!doctype html>' > "$WT/internal/workbench/web/index.html"
cp "$HERE/r3_one_env_test.go.txt" "$WT/internal/workbench/zz_r3_one_env_test.go"
{
  echo "product=$(git -C "$WT" rev-parse HEAD)"
  echo "test=$(git -C "$TESTROOT" rev-parse HEAD)"
  echo "test_dirty=$(git -C "$TESTROOT" status --porcelain -- tests/r3-one-env | wc -l)"
  echo "test_file_sha256=$(sha256sum "$HERE/r3_one_env_test.go.txt" | cut -d' ' -f1)"
  echo "go=$(go version)"
  echo "started=$(date -u +%FT%TZ)"
} > "$OUT/versions.txt"
export GOPROXY=off
set +e
( cd "$WT" && timeout 900 go test ./internal/workbench/ -run '^TestR3OneEnv' -count=1 -v -timeout 600s ) > "$OUT/go-test.log" 2>&1
RC=$?
# Second pass with the race detector for the parallel-login cases.
RACE_RC=unavailable
if ( cd "$WT" && go test -race -run '^$' ./internal/workbench/ ) > "$OUT/go-test-race.log" 2>&1; then
  ( cd "$WT" && timeout 900 go test -race ./internal/workbench/ -run '^TestR3OneEnv$/^6-parallel$' -count=1 -v -timeout 600s ) > "$OUT/go-test-race.log" 2>&1
  RACE_RC=$?
else
  echo "-race unavailable on this host (see output above)" >> "$OUT/go-test-race.log"
fi
set -e
echo "finished=$(date -u +%FT%TZ)" >> "$OUT/versions.txt"
sed -i "s#$WT#<worktree>#g" "$OUT/go-test.log" "$OUT/go-test-race.log"
{
  echo "subtests_RUN=$(grep -c '^=== RUN   TestR3OneEnv/' "$OUT/go-test.log")"
  for k in PASS FAIL SKIP; do echo "subtests_$k=$(grep -cE "^ +--- $k: TestR3OneEnv/" "$OUT/go-test.log")"; done
  echo "top_level=$(grep -oE '^--- (PASS|FAIL): TestR3OneEnv ' "$OUT/go-test.log" | awk '{print $2}' | tr -d :)"
  echo "rc=$RC"
  echo "race_subtests_RUN=$(grep -c '^=== RUN   TestR3OneEnv/' "$OUT/go-test-race.log")"
  for k in PASS FAIL SKIP; do echo "race_subtests_$k=$(grep -cE "^ +--- $k: TestR3OneEnv/" "$OUT/go-test-race.log")"; done
  echo "race_data_races=$(grep -c '^WARNING: DATA RACE' "$OUT/go-test-race.log")"
  echo "race_rc=$RACE_RC"
} > "$OUT/counts.txt"
cat "$OUT/versions.txt" "$OUT/counts.txt"
