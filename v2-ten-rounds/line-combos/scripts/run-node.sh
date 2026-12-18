#!/bin/sh
set -u
# usage: run-node.sh <linux-path-to-script> [args...]
SCRIPT="$1"; shift
WIN=$(wslpath -w "$SCRIPT")
NODE='/mnt/c/Program Files/nodejs/node.exe'
"$NODE" "$WIN" "$@"
