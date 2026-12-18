#!/usr/bin/env bash
set -euo pipefail
REPO=<workspace>/r3/v2-files-repo
OUT="<workspace>/OneDrive/<docs>/deepseek-harness/default-workspace/v2-ten-rounds/line-files/evidence/raw/v4/profile-interleavings"
mkdir -p "$OUT"
if ! git -C "$REPO" remote get-url github >/dev/null 2>&1; then
  git -C "$REPO" remote add github https://github.com/rumpelpalmour757-lgtm/claude-haven.git
fi
git -C "$REPO" fetch github --prune >"$OUT/github-fetch.stdout.txt" 2>"$OUT/github-fetch.stderr.txt"
git -C "$REPO" fetch github 'refs/pull/18/head:refs/v2/pull/18/head' 'refs/pull/18/merge:refs/v2/pull/18/merge' >"$OUT/github-pr18-fetch.stdout.txt" 2>"$OUT/github-pr18-fetch.stderr.txt"
{
  date -u +%Y-%m-%dT%H:%M:%SZ
  echo '# github branches matching profile/browser'
  git -C "$REPO" ls-remote --heads github | grep -E 'profile|browser|r3' || true
  echo '# pr18 head/merge'
  git -C "$REPO" ls-remote github 'refs/pull/18/head' 'refs/pull/18/merge'
} > "$OUT/remote-head.txt"
{
  echo '# refs'
  git -C "$REPO" show-ref | grep -E 'refs/(heads|remotes/github|v2/pull)' | head -100
} > "$OUT/local-refs.txt"
