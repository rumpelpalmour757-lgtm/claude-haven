#!/bin/bash
export PATH=/usr/local/go/bin:$HOME/node-v22.19.0-linux-x64/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
set -o pipefail
EV='<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence'
SRC='<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-scripts'
cd ~/r3/base || exit 1
git fetch origin --prune >/dev/null 2>&1
echo '=== #18 old->new log ==='
git log --oneline 81f053b5b395cad28b8f83c7320b469bb040cedb..a421fcdaa614ea175b962c5482bed61ef794e7c1
echo '=== #18 old->new stat ==='
git diff --stat 81f053b a421fcd | tail -15
echo '=== merge-tree newP + N ==='
git merge-tree --write-tree --name-only a421fcd 7bbe10b > "$EV/merge-new18-n.txt" 2>&1; echo "exit=$?"
grep -E 'CONFLICT|^[0-9a-f]{40}$' "$EV/merge-new18-n.txt" | head -10
echo '=== merge-tree newP + G ==='
git merge-tree --write-tree --name-only a421fcd ba24d15 > "$EV/merge-new18-g.txt" 2>&1; echo "exit=$?"
grep -E 'CONFLICT|^[0-9a-f]{40}$' "$EV/merge-new18-g.txt" | head -10

git worktree add --detach ~/r3/pr18new a421fcd >/dev/null 2>&1
cd ~/r3/pr18new || exit 1
mkdir -p internal/workbench/web
printf '<!doctype html><title>test stub</title>\n' > internal/workbench/web/index.html
cp "$SRC/r3_q1_delete_consistency_test.go" internal/workbench/
echo '=== Q1 v2 on new P ==='
go test ./internal/workbench/ -count=1 -v -timeout 10m -run TestR3Q1 > "$EV/q1-v2-pr18new.log" 2>&1
echo "Q1_NEW_EXIT=$? pass=$(grep -c '^--- PASS' $EV/q1-v2-pr18new.log) fail=$(grep -c '^--- FAIL' $EV/q1-v2-pr18new.log)"
grep -E 'status=|^(--- FAIL|FAIL|ok )' "$EV/q1-v2-pr18new.log" | head -12
echo '=== node tests on new P (Linux) ==='
node --test internal/cage/browser-profiles.test.mjs internal/cage/browser-cookies.test.mjs > "$EV/node-pr18new-linux.log" 2>&1
echo "NODE_NEW_EXIT=$? $(grep -E '^# (tests|pass|fail)' $EV/node-pr18new-linux.log | tr '\n' ' ')"
echo '=== download acceptance on new P ==='
cp "$SRC/r3-download-acceptance.test.mjs" internal/cage/
node --test internal/cage/r3-download-acceptance.test.mjs > "$EV/download-acceptance-pr18new.log" 2>&1
echo "DL_NEW_EXIT=$? $(grep -E '^# (tests|pass|fail)' $EV/download-acceptance-pr18new.log | tr '\n' ' ')"
echo NEW18_DONE
