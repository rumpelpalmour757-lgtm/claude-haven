#!/bin/bash
# Create cont/G worktrees and re-verify the deterministic restore failure on the candidate fix.
export PATH=/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
set -o pipefail
EV='<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence'
SCRIPTS='<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-scripts'
cd ~/r3/base || exit 1
git fetch origin --prune >/dev/null 2>&1
git worktree add --detach ~/r3/cont df98a2d645c641e060a0c8bb431e02355e1de613 >/dev/null 2>&1
git worktree add --detach ~/r3/g ba24d15f17d77fcd9d37ad05a3c1b3786666753d >/dev/null 2>&1
git worktree add --detach ~/r3/gbase 8c552b1a10fd3d20bd894a5322255b8cd3133def >/dev/null 2>&1
echo '--- worktrees ---'; git worktree list | tail -5

echo '=== CONT: same command/seed as resume 6/6 failure ==='
cd ~/r3/cont || exit 1
mkdir -p internal/workbench/web
[ -e internal/workbench/web/index.html ] || printf '<!doctype html><title>test stub</title>\n' > internal/workbench/web/index.html
R3_RELAY_SEEDS=1,2,3,4 R3_RELAY_STEPS=10 go test ./internal/workbench/ -count=5 -v -timeout 40m -run '^TestR3RelayDroppedDuringRestoreComesBack$' > "$EV/cont-drop-x5.log" 2>&1
rc=$?
echo "CONT_DROP_X5_EXIT=$rc pass=$(grep -c '^--- PASS' $EV/cont-drop-x5.log) fail=$(grep -c '^--- FAIL' $EV/cont-drop-x5.log)"
grep -E '^(=== RUN|--- PASS|--- FAIL|FAIL|ok )' "$EV/cont-drop-x5.log"
echo CONT_RETEST_DONE
