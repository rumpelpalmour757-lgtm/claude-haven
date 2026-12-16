#!/bin/sh
# Renders the account lock screen for each captured fixture (jsdom simulation).
# usage: run-render.sh <ui dir> <fixtures dir> <out dir>
set -eu
ui=$1; fixtures=$2; out=$3
here=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$out"
for f in lock-save-failure lock-success logout-save-failure logout-success; do
  node "$here/render-lock-screen.mjs" "$ui" "$fixtures/$f.json" "$out/$f.json"
done
