#!/usr/bin/env bash
# Runs the product's own account-isolation tests (acceptance point 10) at one
# product commit, in a new temporary copy that is removed afterwards.
# Usage: run-product-tests.sh <full product commit> <out dir> [repo]
set -euo pipefail
COMMIT=${1:?commit}; OUT=${2:?out}; REPO=${3:-/home/claude/claude-haven}
HERE=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$OUT"
WT=$(mktemp -d /tmp/r3lf9-prod-XXXXXX); rmdir "$WT"
cleanup() { git -C "$REPO" worktree remove --force "$WT" >/dev/null 2>&1 || true; git -C "$REPO" worktree prune || true; }
trap cleanup EXIT
git -C "$REPO" worktree add -q --detach "$WT" "$COMMIT"
cd "$WT/internal/workbench"
mkdir -p web; [ -f web/index.html ] || echo '<!doctype html>' > web/index.html
GOFILES=$(ls account_confine_test.go account_isolation_test.go account_namespace_mask_test.go \
  environment_isolation_test.go account_environment_isolation_ext_test.go 2>/dev/null || true)
{
  echo "product=$(git rev-parse HEAD)"
  echo "test=$(git -C "$HERE" rev-parse HEAD) dirty=$(git -C "$HERE" status --porcelain -- . | wc -l)"
  echo "kernel=$(uname -r)"; echo "go=$(go version)"; echo "python=$(python3 --version)"
  echo "started=$(date -u +%FT%TZ)"
  echo "go_files=$(echo $GOFILES)"
} > "$OUT/versions.txt"
P=$(grep -hoE '^func (Test[A-Za-z0-9_]+)' $GOFILES | awk '{print $2}' | sort -u | paste -sd'|')
echo "go_functions=$(echo "$P" | tr '|' '\n' | grep -c .)" >> "$OUT/versions.txt"
set +e
( cd "$WT" && timeout 900 go test ./internal/workbench/ -run "^($P)\$" -count=1 -v ) > "$OUT/go-test.log" 2>&1
echo "go_rc=$?" >> "$OUT/versions.txt"
PY=0
if [ -f account_confine_test.py ]; then timeout 600 python3 account_confine_test.py -v > "$OUT/py-test.log" 2>&1; PY=$?; else echo "missing" > "$OUT/py-test.log"; PY=99; fi
echo "py_rc=$PY" >> "$OUT/versions.txt"
set -e
echo "finished=$(date -u +%FT%TZ)" >> "$OUT/versions.txt"
sed -i "s#$WT#<worktree>#g" "$OUT/go-test.log" "$OUT/py-test.log"
{
  echo "go_run=$(grep -c '^=== RUN' "$OUT/go-test.log")"
  for k in PASS FAIL SKIP; do echo "go_$k=$(grep -cE "^ *--- $k" "$OUT/go-test.log")"; done
  echo "py_ran=$(grep -oE '^Ran [0-9]+' "$OUT/py-test.log" | awk '{print $2}')"
  echo "py_ok=$(grep -cE ' \.\.\. ok$' "$OUT/py-test.log")"
  echo "py_fail=$(grep -cE ' \.\.\. (FAIL|ERROR)$' "$OUT/py-test.log")"
  echo "py_skip=$(grep -cE ' \.\.\. skipped' "$OUT/py-test.log")"
} > "$OUT/counts.txt"
cat "$OUT/versions.txt" "$OUT/counts.txt"
