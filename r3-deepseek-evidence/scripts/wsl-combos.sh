#!/bin/bash
# Build combination worktrees and capture net+#18 conflict evidence.
export PATH=/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
cd ~/r3/base || exit 1
git config user.email "r3-verifier@example.invalid"
git config user.name "R3 Independent Verifier"

# --- combo18: account-network + #18 (capture conflict, then abort) ---
if [ ! -d ~/r3/combo18 ]; then
  git worktree add --detach ~/r3/combo18 81f053b >/dev/null 2>&1
fi
cd ~/r3/combo18 || exit 1
git merge --no-commit --no-ff 7bbe10b > /tmp/combo18-merge.log 2>&1
echo "COMBO18_MERGE_EXIT=$?"
cat /tmp/combo18-merge.log
echo '--- conflicted files ---'
git diff --name-only --diff-filter=U
mkdir -p /tmp/r3-evidence
# Save conflict-marker regions as evidence
if [ -f internal/workbench/browser_profiles_http.go ]; then
  grep -n '<<<<<<<\|=======\|>>>>>>>' internal/workbench/browser_profiles_http.go > /tmp/r3-evidence/combo18-markers.txt 2>/dev/null || true
  cp internal/workbench/browser_profiles_http.go /tmp/r3-evidence/combo18-browser_profiles_http.go.conflicted
fi
git diff > /tmp/r3-evidence/combo18-conflict.diff 2>/dev/null || true
git merge --abort >/dev/null 2>&1 || true
echo '--- markers ---'
cat /tmp/r3-evidence/combo18-markers.txt 2>/dev/null || echo none
echo '--- conflict hunks (first 120 lines) ---'
head -120 /tmp/r3-evidence/combo18-conflict.diff

# --- combo nr: account-network + resume-recovery ---
if [ ! -d ~/r3/nr ]; then
  git worktree add --detach ~/r3/nr 7bbe10b >/dev/null 2>&1
  (cd ~/r3/nr && git merge --no-ff -m 'R3 combo: net+resume' 56265a5 >/tmp/nr-merge.log 2>&1)
fi
echo "NR_MERGE:"; tail -3 /tmp/nr-merge.log 2>/dev/null
NR_SHA=$(git -C ~/r3/nr rev-parse HEAD 2>/dev/null)
echo "NR_SHA=$NR_SHA"

# --- combo nri: nr + account-isolation ---
if [ ! -d ~/r3/nri ] && [ -n "$NR_SHA" ]; then
  git worktree add --detach ~/r3/nri "$NR_SHA" >/dev/null 2>&1
  (cd ~/r3/nri && git merge --no-ff -m 'R3 combo: net+resume+iso' d3e6f7f >/tmp/nri-merge.log 2>&1)
fi
echo "NRI_MERGE:"; tail -3 /tmp/nri-merge.log 2>/dev/null
echo "NRI_SHA=$(git -C ~/r3/nri rev-parse HEAD 2>/dev/null)"
echo COMBO_SETUP_DONE
