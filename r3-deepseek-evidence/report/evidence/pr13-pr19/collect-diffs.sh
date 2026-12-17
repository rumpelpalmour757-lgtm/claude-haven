#!/usr/bin/env bash
set -uo pipefail
REPO=<wsl-home>/r3/base
OUT=<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence/pr13-pr19
BASE=8c552b1a10fd3d20bd894a5322255b8cd3133def
P13=7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f
P19=0a9f2a3d609cd27f724a75d500eb4ce5c84e4707
mkdir -p "$OUT"

{
  echo "repo=$REPO"
  echo "base=$BASE"
  echo "pr13=$P13"
  echo "pr19=$P19"
  echo "generated=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
} > "$OUT/versions.txt"

for pair in base-to-pr13 pr13-to-pr19 base-to-pr19; do
  case "$pair" in
    base-to-pr13) A="$BASE"; B="$P13" ;;
    pr13-to-pr19) A="$P13"; B="$P19" ;;
    base-to-pr19) A="$BASE"; B="$P19" ;;
  esac
  git -C "$REPO" diff --stat "$A" "$B" > "$OUT/$pair.stat.txt" 2>&1
  git -C "$REPO" diff --name-status "$A" "$B" > "$OUT/$pair.name-status.txt" 2>&1
  git -C "$REPO" diff --find-renames --find-copies --unified=80 "$A" "$B" > "$OUT/$pair.diff.txt" 2>&1
done

git -C "$REPO" show --stat --oneline "$P13" > "$OUT/pr13.show-stat.txt" 2>&1
git -C "$REPO" show --stat --oneline "$P19" > "$OUT/pr19.show-stat.txt" 2>&1

echo "collected diffs"
wc -l "$OUT"/*.stat.txt "$OUT"/*.name-status.txt "$OUT"/*.diff.txt "$OUT"/*.show-stat.txt
