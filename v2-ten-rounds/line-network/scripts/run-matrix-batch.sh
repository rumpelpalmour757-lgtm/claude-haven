#!/usr/bin/env bash
set -u
export PATH=<home>/node-v22.19.0-linux-x64/bin:/usr/local/go/bin:/usr/bin:/bin
export RUN_ID=${1:-batch1}
export ORDER=${2:-"w24 w26 w32"}
ROOT=<home>/v2-ten-rounds/line-network
bash "$ROOT/scripts/run-core-matrix.sh"
