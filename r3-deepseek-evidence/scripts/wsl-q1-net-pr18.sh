#!/bin/bash
# Q1 tests on net and pr18 worktrees + determinism check of resume failure.
export PATH=/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
set -o pipefail
SCRIPTS='<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-scripts'

for spec in "net all" "pr18 common"; do
  set -- $spec
  WT="$1"; WHICH="$2"
  echo "########## Q1 on $WT ($WHICH) ##########"
  bash "$SCRIPTS/wsl-q1.sh" "$WT" "$WHICH"
done

echo '########## resume failing test x5 (determinism) ##########'
cd ~/r3/resume || exit 1
R3_RELAY_SEEDS=1,2,3,4 R3_RELAY_STEPS=10 go test ./internal/workbench/ -count=5 -v -timeout 40m -run '^TestR3RelayDroppedDuringRestoreComesBack$' > /tmp/resume-drop-x5.log 2>&1
echo "RESUME_DROP_X5_EXIT=$?"
grep -E '^(=== RUN|--- PASS|--- FAIL|FAIL|ok )' /tmp/resume-drop-x5.log
echo Q1_AND_REPEAT_DONE
