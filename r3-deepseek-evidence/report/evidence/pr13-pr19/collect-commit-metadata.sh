#!/usr/bin/env bash
set -uo pipefail
REPO=<wsl-home>/r3/base
OUT=<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence/pr13-pr19
BASE=8c552b1a10fd3d20bd894a5322255b8cd3133def
P13=7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f
P19=0a9f2a3d609cd27f724a75d500eb4ce5c84e4707
{
  echo "base_sha=$BASE"
  echo "base_parent=$(git -C "$REPO" rev-parse "$BASE^")"
  echo "base_subject=$(git -C "$REPO" log -1 --format=%s "$BASE")"
  echo "pr13_sha=$P13"
  echo "pr13_parent=$(git -C "$REPO" rev-parse "$P13^")"
  echo "pr13_subject=$(git -C "$REPO" log -1 --format=%s "$P13")"
  echo "pr19_sha=$P19"
  echo "pr19_parent=$(git -C "$REPO" rev-parse "$P19^")"
  echo "pr19_subject=$(git -C "$REPO" log -1 --format=%s "$P19")"
  echo "stack_parent_match=$(test "$(git -C "$REPO" rev-parse "$P19^")" = "$P13" && echo true || echo false)"
  echo "merge_base_base_pr13=$(git -C "$REPO" merge-base "$BASE" "$P13")"
  echo "merge_base_base_pr19=$(git -C "$REPO" merge-base "$BASE" "$P19")"
} > "$OUT/commit-metadata.txt"
cat "$OUT/commit-metadata.txt"
