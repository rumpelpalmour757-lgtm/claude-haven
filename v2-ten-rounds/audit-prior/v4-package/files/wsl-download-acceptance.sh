#!/bin/bash
export PATH=$HOME/node-v22.19.0-linux-x64/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
EV="${EV_DIR:-$SCRIPT_DIR/logs}"
SRC="${DOWNLOAD_ACCEPTANCE_SRC:-$SCRIPT_DIR/r3-download-acceptance.test.mjs}"
WT_ROOT="${WT_ROOT:-$HOME/r3}"
mkdir -p "$EV"
for wt in pr18 g; do
  if [ ! -d "$WT_ROOT/$wt" ]; then
    echo "MISSING_WORKTREE=$WT_ROOT/$wt (set WT_ROOT to checkouts named pr18 and g)"
    exit 3
  fi
  cd "$WT_ROOT/$wt" || exit 3
  cp "$SRC" internal/cage/
  node --test internal/cage/r3-download-acceptance.test.mjs > "$EV/download-acceptance-$wt.log" 2>&1
  rc=$?
  echo "[$wt] exit=$rc $(grep -E '^# (tests|pass|fail)' $EV/download-acceptance-$wt.log | tr '\n' ' ')"
  grep -E '^(not ok|ok) [0-9]|error:|R3DOWNLOAD' "$EV/download-acceptance-$wt.log" | head -25
done
echo DOWNLOAD_ACCEPTANCE_DONE
