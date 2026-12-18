#!/bin/bash
set -eu
ROOT="$HOME/r3/v2-acct-pr19"
if [ ! -f "$ROOT/.git" ]; then
  printf 'WORKTREE_STATE\n' >&2
  ls -la "$ROOT" >&2 || true
  git -C ~/r3/base worktree list --porcelain >&2
  exit 1
fi
cd "$ROOT"
printf 'ROOT=%s\nHEAD=%s\n' "$ROOT" "$(git rev-parse HEAD)"
echo '--- status ---'
git status --porcelain=v1
echo '--- go test candidates ---'
find internal/workbench -maxdepth 1 -name '*account*test.go' -printf '%f\n' | sort
export PATH=/usr/local/go/bin:$PATH
printf 'GO=%s\n' "$(go version)"
echo '--- package tests ---'
go test ./internal/workbench -list 'Account|Lock|Epoch|Namespace|Isolation|Identity|Recovery' 2>&1 | sed -n '1,320p'
