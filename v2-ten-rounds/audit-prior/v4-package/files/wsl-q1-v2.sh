#!/bin/bash
# Q1 v2: file-level evidence runs on baseline/N/P; save logs + machine-readable summary.
export PATH=/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
set -o pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
EV="${EV_DIR:-$SCRIPT_DIR/logs}"
SCRIPTS="${SCRIPTS_DIR:-$SCRIPT_DIR}"
WT_ROOT="${WT_ROOT:-$HOME/r3}"
mkdir -p "$EV"
echo '[]' > "$EV/q1-v2-results.jsonl"

for spec in "main common" "net all" "pr18 common"; do
  set -- $spec; WT="$1"; WHICH="$2"
  if [ ! -d "$WT_ROOT/$WT" ]; then echo "MISSING_WORKTREE=$WT_ROOT/$WT"; continue; fi
  cd "$WT_ROOT/$WT" || continue
  mkdir -p internal/workbench/web
  [ -e internal/workbench/web/index.html ] || printf '<!doctype html><title>test stub</title>\n' > internal/workbench/web/index.html
  cp "$SCRIPTS/r3_q1_delete_consistency_test.go" internal/workbench/
  if [ "$WHICH" = "all" ]; then
    cp "$SCRIPTS/r3_q1_drop_reject_test.go" internal/workbench/
  else
    rm -f internal/workbench/r3_q1_drop_reject_test.go
  fi
  go test ./internal/workbench/ -count=1 -v -timeout 10m -run 'TestR3Q1' > "$EV/q1-v2-$WT.log" 2>&1
  rc=$?
  echo "{\"worktree\":\"$WT\",\"exit\":$rc,\"pass\":$(grep -c '^--- PASS' "$EV/q1-v2-$WT.log"),\"fail\":$(grep -c '^--- FAIL' "$EV/q1-v2-$WT.log"),\"skip\":$(grep -c '^--- SKIP' "$EV/q1-v2-$WT.log")}" >> "$EV/q1-v2-results.jsonl"
  echo "[$WT] exit=$rc"
  grep -E '^(=== RUN|--- PASS|--- FAIL|--- SKIP|    r3_q1.*status=)' "$EV/q1-v2-$WT.log"
done
echo Q1_V2_ALL_DONE
