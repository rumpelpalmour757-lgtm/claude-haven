#!/bin/bash
set -eu
git -C ~/r3/base status --porcelain=v1 | sed -n '1,80p'
echo '--- worktrees ---'
git -C ~/r3/base worktree list --porcelain
echo '--- top-level at PR19 ---'
git -C ~/r3/base ls-tree --name-only 23631e914e1b8c18c055a21445c258bd917c7e64
echo '--- account-related paths ---'
git -C ~/r3/base ls-tree -r --name-only 23631e914e1b8c18c055a21445c258bd917c7e64 | grep -Ei 'account|identity|session|desktop|profile|auth|download|file' | sed -n '1,240p'
