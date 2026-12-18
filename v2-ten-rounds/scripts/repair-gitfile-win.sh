#!/bin/bash
set -e
root='<home>'
win='<home>'
python3 - "$root" "$win" <<'PY'
import sys
root, win = sys.argv[1], sys.argv[2]
for name in ('sanitize-evidence','sanitize-joint'):
    with open(f"{root}/{name}/.git","wb") as f:
        f.write(f"gitdir: {win}/claude-haven/.git/worktrees/{name}\n".encode('utf-8'))
        f.flush()
PY
echo REPAIRED_WINDOWS_GITFILE
