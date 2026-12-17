#!/usr/bin/env bash
# R3 one-environment matrix runner for product branches that already carry the
# other R3 regression tests.
#
# r3_one_env_test.go.txt is Duet's test file from test/r3-p0-lf9
# 30c1894038919dc16aedaf78c6118dc3d72a1713, kept byte-for-byte (sha256
# e32e2e1a84a60119132192de27036c4261afa238e325823825df61897a796618). Duet's own
# runner copies it into a temporary checkout as
# internal/workbench/zz_r3_one_env_test.go. On branches that also carry Duet's
# stale-login tests the package would not compile with both, because the two
# files each declare the test variable r3Owner. Neither file may be edited, so
# this runner does what Duet's run.sh does (temporary detached worktree, the
# one test file added, the same go test commands, worktree always removed) and
# in that temporary copy only moves the other internal/workbench/r3_*_test.go
# files aside. Those run in the normal package run.
#
# Usage: tests/r3-one-env/run-branch.sh COMMIT OUT_DIR [REPO=git toplevel of this script]
set -euo pipefail
COMMIT_IN=${1:?commit}; OUT=${2:?out dir}
HERE=$(cd "$(dirname "$0")" && pwd)
REPO=${3:-$(git -C "$HERE" rev-parse --show-toplevel)}
COMMIT=$(git -C "$REPO" rev-parse --verify "${COMMIT_IN}^{commit}")
TAGS=${GO_TEST_TAGS:-yq_noxml,yq_nolua,yq_noini,yq_nohcl,yq_notoml,yq_noprops,yq_nocsv,yq_nouri,yq_nobase64,yq_nosh,yq_noshell}
mkdir -p "$OUT"
OUT=$(cd "$OUT" && pwd)
WT=$(mktemp -d "${TMPDIR:-/tmp}/r3oe-run-XXXXXX"); rmdir "$WT"
cleanup() { git -C "$REPO" worktree remove --force "$WT" >/dev/null 2>&1 || rm -rf "$WT"; git -C "$REPO" worktree prune || true; }
trap cleanup EXIT
git -C "$REPO" worktree add -q --detach "$WT" "$COMMIT"
mkdir -p "$WT/internal/workbench/web"
[ -f "$WT/internal/workbench/web/index.html" ] || echo '<!doctype html>' > "$WT/internal/workbench/web/index.html"
moved=$(cd "$WT/internal/workbench" && ls r3_*_test.go 2>/dev/null || true)
for f in $moved; do rm -f "$WT/internal/workbench/$f"; done
cp "$HERE/r3_one_env_test.go.txt" "$WT/internal/workbench/zz_r3_one_env_test.go"
{
  echo "product=$(git -C "$WT" rev-parse HEAD)"
  echo "test_file_sha256=$(sha256sum "$HERE/r3_one_env_test.go.txt" | cut -d' ' -f1)"
  echo "moved_aside=$(echo $moved)"
  echo "go=$(go version)"
  echo "started=$(date -u +%FT%TZ)"
} > "$OUT/versions.txt"
set +e
( cd "$WT" && timeout 900 go test -tags "$TAGS" ./internal/workbench/ -run '^TestR3OneEnv' -count=1 -v -timeout 600s ) > "$OUT/go-test.log" 2>&1
RC=$?
( cd "$WT" && timeout 900 go test -tags "$TAGS" -race ./internal/workbench/ -run '^TestR3OneEnv$/^6-parallel$' -count=1 -v -timeout 600s ) > "$OUT/go-test-race.log" 2>&1
RACE_RC=$?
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
