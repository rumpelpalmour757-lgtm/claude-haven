#!/usr/bin/env bash
set -uo pipefail
REPO=<wsl-home>/r3/base
BASE=8c552b1a10fd3d20bd894a5322255b8cd3133def
P19=0a9f2a3d609cd27f724a75d500eb4ce5c84e4707
echo "base_tree=$(git -C "$REPO" rev-parse "$BASE^{tree}")"
echo "pr19_tree=$(git -C "$REPO" rev-parse "$P19^{tree}")"
echo "merge_tree=$(git -C "$REPO" merge-tree --write-tree "$BASE" "$P19")"
