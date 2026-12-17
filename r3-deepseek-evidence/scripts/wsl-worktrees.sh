#!/bin/bash
set -e
export PATH=/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
cd ~/r3/base
# Create detached worktrees for each comparison combo (no branch writes)
for wt in main pr18 net resume iso; do
  [ -d ~/r3/$wt ] && continue
done
git worktree add --detach ~/r3/main b516291 >/dev/null 2>&1 || true
git worktree add --detach ~/r3/pr18 81f053b >/dev/null 2>&1 || true
git worktree add --detach ~/r3/net 7bbe10b >/dev/null 2>&1 || true
git worktree add --detach ~/r3/resume 56265a5 >/dev/null 2>&1 || true
git worktree add --detach ~/r3/iso d3e6f7f >/dev/null 2>&1 || true
echo '--- worktrees ---'
git worktree list
echo '--- merge-tree net + pr18 (3-way, base=5e531de) ---'
if git merge-tree --write-tree --name-only origin/<wsl-user>/r3-account-network origin/fix/browser-profiles-audit > /tmp/mt-net18.txt 2>&1; then
  echo MERGE_CLEAN
  cat /tmp/mt-net18.txt
else
  echo MERGE_CONFLICT
  cat /tmp/mt-net18.txt
fi
echo '--- merge-tree net + resume ---'
git merge-tree --write-tree --name-only origin/<wsl-user>/r3-account-network origin/<wsl-user>/r3-resume-recovery >/tmp/mt-nr.txt 2>&1 && echo MERGE_CLEAN || { echo MERGE_CONFLICT; cat /tmp/mt-nr.txt; }
echo '--- merge-tree (net+resume) + iso ---'
git merge-tree --write-tree --name-only origin/<wsl-user>/r3-account-isolation origin/<wsl-user>/r3-resume-recovery >/tmp/mt-nri.txt 2>&1 && echo MERGE_CLEAN || { echo MERGE_CONFLICT; cat /tmp/mt-nri.txt; }
echo WT_DONE
