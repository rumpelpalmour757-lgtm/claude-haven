#!/bin/bash
export PATH=/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
set -e
cd ~/r3/base
# Attempt the net+#18 combination in a throwaway detached worktree; capture conflict, then abort.
if [ ! -d ~/r3/combo18 ]; then
  git worktree add --detach ~/r3/combo18 81f053b >/dev/null 2>&1
fi
cd ~/r3/combo18
git merge --no-commit --no-ff 7bbe10b > /tmp/combo18-merge.log 2>&1 && echo COMBO18_MERGE_CLEAN || echo COMBO18_MERGE_CONFLICT
cat /tmp/combo18-merge.log
echo '--- conflicted files ---'
git diff --name-only --diff-filter=U
echo '--- conflict markers regions (browser_profiles_http.go) ---'
grep -n '<<<<<<<\|=======\|>>>>>>>' internal/workbench/browser_profiles_http.go || true
echo '--- conflict hunks ---'
git diff internal/workbench/browser_profiles_http.go | head -150
# keep the conflicted tree for inspection; do not commit
echo COMBO18_STATE_KEPT
