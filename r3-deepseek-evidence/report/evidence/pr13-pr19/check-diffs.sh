#!/usr/bin/env bash
set -uo pipefail
REPO=<wsl-home>/r3/base
OUT=<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence/pr13-pr19
BASE=8c552b1a10fd3d20bd894a5322255b8cd3133def
P13=7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f
P19=0a9f2a3d609cd27f724a75d500eb4ce5c84e4707

{
  echo "command=git diff --check $P13 $P19"
  git -C "$REPO" diff --check "$P13" "$P19" 2>&1
  echo "exit=$?"
} > "$OUT/pr13-to-pr19.diff-check.txt"

{
  echo "command=git diff --check $BASE $P19"
  git -C "$REPO" diff --check "$BASE" "$P19" 2>&1
  echo "exit=$?"
} > "$OUT/base-to-pr19.diff-check.txt"

{
  echo "command=git merge-tree --write-tree $BASE $P19"
  git -C "$REPO" merge-tree --write-tree "$BASE" "$P19" 2>&1
  echo "exit=$?"
} > "$OUT/base-merge-pr19.merge-tree.txt"

for f in "$OUT/pr13-to-pr19.diff-check.txt" "$OUT/base-to-pr19.diff-check.txt" "$OUT/base-merge-pr19.merge-tree.txt"; do
  echo "=== $(basename "$f") ==="
  cat "$f"
done
