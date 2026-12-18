#!/bin/sh
set -u
REL="$1"
WT="${2:-p18}"
USER_NAME=$(basename "$HOME")
BASE="\\\\wsl\$\\Ubuntu-24.04\\home\\$USER_NAME\\r3\\v2-combo-work"
NODE='/mnt/c/Program Files/nodejs/node.exe'
"$NODE" --test "$BASE\\$WT\\$REL"
exit $?
