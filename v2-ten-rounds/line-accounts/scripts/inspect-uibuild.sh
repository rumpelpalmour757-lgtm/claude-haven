#!/bin/bash
set -eu
cd ~/r3/v2-acct-pr19
sed -n '1,180p' scripts/build-client.sh
echo '--- root package ---'
cat package.json
echo '--- ui package files ---'
find ui www -maxdepth 3 -name package.json -o -name vite.config.* -o -name '*.mjs' | sed -n '1,120p'
