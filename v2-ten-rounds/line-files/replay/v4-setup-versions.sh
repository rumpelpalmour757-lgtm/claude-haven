#!/usr/bin/env bash
set -euo pipefail
REPO=<workspace>/r3/v2-files-repo
OUT="<workspace>/OneDrive/<docs>/deepseek-harness/default-workspace/v2-ten-rounds/line-files/evidence/raw/v4/profile-interleavings"
add_worktree() {
  local commit="$1" target="$2"
  if [ ! -d "$target/.git" ]; then
    git -C "$REPO" worktree add --detach "$target" "$commit" >/dev/null
  fi
  git -C "$target" rev-parse HEAD
}
{
  printf 'task_snapshot_pr18_head\t%s\t%s\n' 3c1f2e077fbc0bb57109cbe509eb5dcfef376bf0 "$(add_worktree 3c1f2e077fbc0bb57109cbe509eb5dcfef376bf0 <workspace>/r3/v2-files-V4-snapshot)"
  printf 'lead_start_actual\t%s\t%s\n' d5fb764cb3ebf640e4a1b4f827124de9fc36c0a4 "$(add_worktree d5fb764cb3ebf640e4a1b4f827124de9fc36c0a4 <workspace>/r3/v2-files-V4-pr18-start)"
  printf 'github_temporary_merge\t%s\t%s\n' 69db29319db67038aedbfdda70b6465c1e9e3454 "$(add_worktree 69db29319db67038aedbfdda70b6465c1e9e3454 <workspace>/r3/v2-files-V4-pr18-merge)"
} > "$OUT/versions.tsv"
{
  for d in <workspace>/r3/v2-files-V4-snapshot <workspace>/r3/v2-files-V4-pr18-start <workspace>/r3/v2-files-V4-pr18-merge; do
    echo "## $d"
    git -C "$d" show -s --format='%H%n%P%n%aI%n%s' HEAD
    sha256sum "$d/internal/cage/browser-profiles.mjs" "$d/internal/cage/browser-profiles.test.mjs" "$d/internal/cage/browser-uploads.mjs" "$d/internal/cage/browser-downloads.mjs"
  done
} > "$OUT/source-hashes.txt"
