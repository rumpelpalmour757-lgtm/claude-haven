#!/bin/bash
set -eu
for n in pr13 pr13-current identity desktop network resume p0test; do
  d="$HOME/r3/v2-acct-$n"
  if [ -f "$d/.git" ]; then
    printf '%s ' "$n"
    git -C "$d" rev-parse HEAD
  else
    printf '%s MISSING\n' "$n"
  fi
done
