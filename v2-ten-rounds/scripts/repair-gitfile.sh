#!/bin/bash
set -e
root='<home>'
for name in sanitize-evidence sanitize-joint; do
  printf 'gitdir: %s/claude-haven/.git/worktrees/%s\n' "$root" "$name" > "$root/$name/.git"
done
cd "$root/sanitize-evidence" && git status --porcelain | head -3
cd "$root/sanitize-joint" && git status --porcelain | head -3
echo POINTERS_REPAIRED
