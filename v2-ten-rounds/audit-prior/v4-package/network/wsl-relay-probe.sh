#!/bin/bash
export PATH=/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
EV="${EV_DIR:-$SCRIPT_DIR/logs}"
SRC="${RELAY_PROBE_SRC:-$SCRIPT_DIR/r3_relay_args_probe_test.go}"
WT_ROOT="${WT_ROOT:-$HOME/r3}"
mkdir -p "$EV"
for wt in resume nr; do
  if [ ! -d "$WT_ROOT/$wt" ]; then
    echo "MISSING_WORKTREE=$WT_ROOT/$wt (set WT_ROOT to a checkout containing resume and nr)"
    exit 3
  fi
  cd "$WT_ROOT/$wt" || exit 3
  cp "$SRC" internal/workbench/
  go test ./internal/workbench/ -count=1 -v -run '^TestR3RelayArgsProbe$' > "$EV/relay-args-probe-$wt.log" 2>&1
  rc=$?
  echo "[$wt] exit=$rc"; grep -E 'R3ARGS|FAIL|ok ' "$EV/relay-args-probe-$wt.log" | head -4
  [ "$rc" -eq 0 ] || exit "$rc"
done
echo PROBE_DONE
