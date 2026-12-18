#!/bin/bash
set -eu
cd ~/r3/v2-acct-pr19
cat ui/package.json | sed -n '1,120p'
echo '--- build script ---'
sed -n '1,160p' ui/scripts/build.mjs 2>/dev/null || true
echo '--- node/npm ---'
export PATH="/mnt/c/Program Files/nodejs:$PATH"
node --version
npm --version
