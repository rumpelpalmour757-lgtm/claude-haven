#!/usr/bin/env bash
set -euo pipefail
REPO=<workspace>/r3/v2-files-repo
OUT="<workspace>/OneDrive/<docs>/deepseek-harness/default-workspace/v2-ten-rounds/line-files/evidence/raw/v4/profile-interleavings"
mkdir -p "$OUT"
git -C "$REPO" fetch origin --prune >"$OUT/fetch.stdout.txt" 2>"$OUT/fetch.stderr.txt"
{
  date -u +%Y-%m-%dT%H:%M:%SZ
  git -C "$REPO" ls-remote origin 'refs/heads/fix/browser-profiles-audit' 'refs/pull/18/head' 'refs/pull/18/merge'
} > "$OUT/remote-head.txt"

add_worktree() {
  local commit="$1" target="$2"
  if [ ! -d "$target/.git" ]; then
    git -C "$REPO" worktree add --detach "$target" "$commit" >/dev/null
  fi
  git -C "$target" rev-parse HEAD
}
{
  printf 'task_snapshot\t%s\t%s\n' 3c1f2e077fbc0bb57109cbe509eb5dcfef376bf0 "$(add_worktree 3c1f2e077fbc0bb57109cbe509eb5dcfef376bf0 <workspace>/r3/v2-files-V4-snapshot)"
  printf 'pr18_start_actual\t%s\t%s\n' d5fb764cb3ebf640e4a1b4f827124de9fc36c0a4 "$(add_worktree d5fb764cb3ebf640e4a1b4f827124de9fc36c0a4 <workspace>/r3/v2-files-V4-pr18-start)"
  head=$(git -C "$REPO" rev-parse FETCH_HEAD)
  printf 'fetched_head\t%s\t%s\n' "$head" "$(add_worktree "$head" <workspace>/r3/v2-files-V4-pr18-latest)"
  merge=$(git -C "$REPO" rev-parse origin/refs/pull/18/merge 2>/dev/null || true)
  if [ -z "$merge" ]; then
    merge=$(git -C "$REPO" ls-remote origin 'refs/pull/18/merge' | cut -f1)
    git -C "$REPO" fetch origin "refs/pull/18/merge:refs/v2/pull/18/merge" >/dev/null 2>&1
    merge=$(git -C "$REPO" rev-parse refs/v2/pull/18/merge)
  fi
  printf 'pr18_temp_merge\t%s\t%s\n' "$merge" "$(add_worktree "$merge" <workspace>/r3/v2-files-V4-pr18-merge)"
} > "$OUT/versions.tsv"
{
  for d in <workspace>/r3/v2-files-V4-snapshot <workspace>/r3/v2-files-V4-pr18-start <workspace>/r3/v2-files-V4-pr18-latest <workspace>/r3/v2-files-V4-pr18-merge; do
    echo "## $d"
    git -C "$d" show -s --format='%H%n%P%n%an%n%ae%n%aI%n%s' HEAD
    sha256sum "$d/internal/cage/browser-profiles.mjs" "$d/internal/cage/browser-profiles.test.mjs" "$d/internal/cage/browser-uploads.mjs" "$d/internal/cage/browser-downloads.mjs"
  done
} > "$OUT/source-hashes.txt"
