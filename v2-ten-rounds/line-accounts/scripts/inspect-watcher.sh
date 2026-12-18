#!/bin/bash
set -eu
COMMIT="${1:-23631e914e1b8c18c055a21445c258bd917c7e64}"
ROOT="$HOME/r3/v2-acct-probe"
if [ ! -f "$ROOT/.git" ]; then
  git -C ~/r3/base worktree add --detach "$ROOT" "$COMMIT" >/dev/null
fi
cd "$ROOT"
printf 'COMMIT=%s\n' "$(git rev-parse HEAD)"
echo '--- watcher symbols ---'
grep -R -n -E '423|unlocked|accountEpoch|account epoch|refresh|Lock|locked|unlock' internal/workbench/*.go ui/src/*.mjs 2>/dev/null | sed -n '1,320p'
