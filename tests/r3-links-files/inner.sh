#!/bin/bash
# Runs one scenario inside whatever context launched it (namespace, NNP, user).
# $1 = scenario file defining: MODE (browser|xdg|xdg-clean|abs-clean), ARGS (array), ENVS (array), INPUT
set -u
. "$1"
for kv in "${ENVS[@]}"; do [ -n "$kv" ] && export "$kv"; done
case "$MODE" in
  browser)   printf '%s' "$INPUT" | "$BROWSER" "${ARGS[@]}" ;;
  xdg)       printf '%s' "$INPUT" | xdg-open "${ARGS[@]}" ;;
  abs-clean) printf '%s' "$INPUT" | env -i "${ENVS[@]}" /usr/local/bin/xdg-open "${ARGS[@]}" ;;
esac
echo "R3EXIT=$?" >&2
