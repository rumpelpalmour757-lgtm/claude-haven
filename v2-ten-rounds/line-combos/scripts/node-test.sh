#!/bin/sh
# usage: node-test.sh <relative test path inside worktree> [worktree]
set -u
REL="$1"
WT="${2:-p18}"
BASE='\\wsl.localhost\Ubuntu-24.04\home\claude\r3\v2-combo-work'
NODE='/mnt/c/Program Files/nodejs/node.exe'
"$NODE" --test "$BASE\\$WT\\$REL"
exit $?
