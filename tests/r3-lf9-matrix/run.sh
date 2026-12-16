#!/bin/bash
# R3-LF-9 lifecycle matrix, one product version per run, as root in a
# throwaway test container (never on a personal machine).
# Usage: run.sh COMMIT OUT_DIR [REPO]
# The product is checked out at COMMIT into a new temporary copy, which is
# removed afterwards; the test branch is never merged into it.
set -euo pipefail
commit=$1 out=$2 repo=${3:-/home/claude/claude-haven}
here=$(cd "$(dirname "$0")" && pwd)
full=$(git -C "$repo" rev-parse --verify "$commit^{commit}")
work=$(mktemp -d /home/claude/r3lf9-product.XXXXXX)
git -C "$repo" worktree add -q --detach "$work/src" "$full"
trap 'git -C "$repo" worktree remove --force "$work/src" || true; git -C "$repo" worktree prune; rmdir "$work" 2>/dev/null || true' EXIT
mkdir -p "$out"
{ echo "product=$full"; echo "test=$(git -C "$here" rev-parse HEAD)";
  echo "test_dirty=$(git -C "$here" status --porcelain -- . | wc -l)";
  echo "kernel=$(uname -r)"; echo "started=$(date -u +%FT%TZ)"; } > "$out/versions.txt"
python3 -I "$here/run-matrix.py" "$work/src" "$out" 2>&1 | tee "$out/console.log"
echo "finished=$(date -u +%FT%TZ)" >> "$out/versions.txt"
