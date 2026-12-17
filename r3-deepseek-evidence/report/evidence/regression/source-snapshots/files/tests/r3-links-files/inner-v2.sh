#!/bin/bash
# v2 of inner.sh: the same modes plus "probe" (probe-opener.py with ARGS) and
# "view" (what this process sees of the opener folder and its groups).
set -u
. "$1"
H=$(cd "$(dirname "$0")" && pwd)
for kv in "${ENVS[@]}"; do [ -n "$kv" ] && export "$kv"; done
case "$MODE" in
  browser)   printf '%s' "$INPUT" | "$BROWSER" "${ARGS[@]}" ;;
  xdg)       printf '%s' "$INPUT" | xdg-open "${ARGS[@]}" ;;
  abs-clean) printf '%s' "$INPUT" | env -i "${ENVS[@]}" /usr/local/bin/xdg-open "${ARGS[@]}" ;;
  probe)     python3 -I "$H/probe-opener.py" "$INPUT" "${ARGS[@]}" ;;
  view)      id -G; ls -A /run/workbench-browser 2>&1 | tr '\n' ' '; echo; cat /run/account-confine/account 2>&1; ls -A /run | grep '^desktop-' | tr '\n' ' '; echo ;;
esac
echo "R3EXIT=$?" >&2
