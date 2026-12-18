#!/bin/bash
# Deploy Q1 minimal tests into a worktree and run them. Usage: wsl-q1.sh <worktree> <which>
# which: common | net | all
export PATH=/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
set -o pipefail
WT="$1"
WHICH="$2"
WT_ROOT="${3:-${WT_ROOT:-$HOME/r3}}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SCRIPTS="${4:-${SCRIPTS_DIR:-$SCRIPT_DIR}}"
cd "$WT_ROOT/$WT" || { echo "MISSING_WORKTREE=$WT_ROOT/$WT"; exit 3; }
mkdir -p internal/workbench/web
[ -e internal/workbench/web/index.html ] || printf '<!doctype html><title>test stub</title>\n' > internal/workbench/web/index.html
cp "$SCRIPTS/r3_q1_delete_consistency_test.go" internal/workbench/
if [ "$WHICH" = "net" ] || [ "$WHICH" = "all" ]; then
  cp "$SCRIPTS/r3_q1_drop_reject_test.go" internal/workbench/
else
  rm -f internal/workbench/r3_q1_drop_reject_test.go
fi
echo "=== [$WT] run Q1 tests ==="
go test ./internal/workbench/ -count=1 -v -timeout 10m -run 'TestR3Q1' 2>&1
echo "Q1_EXIT[$WT]=$?"
