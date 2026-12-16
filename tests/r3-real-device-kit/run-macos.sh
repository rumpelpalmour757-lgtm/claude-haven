#!/bin/sh
# Haven R3 real-device verification kit (test only). See README.md.
# Run in Terminal:
#   sh run-macos.sh --package <path to Cage-...-macos-arm64-test.tar.gz or ...-amd64-test.tar.gz> [more options]
# All options are passed to kit.mjs unchanged. Exit code: 0 PASS, 1 FAIL or ERROR, 2 stopped before testing, 3 incomplete.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
if ! command -v node >/dev/null 2>&1; then
  echo 'Node.js was not found. Install Node.js 20 or newer (22 LTS recommended) from https://nodejs.org and open a new Terminal window.'
  exit 2
fi
major=$(node -p "process.versions.node.split('.')[0]")
if [ "$major" -lt 20 ]; then
  echo "Node.js $major is too old. Install Node.js 20 or newer (22 LTS recommended)."
  exit 2
fi
exec node "$here/kit.mjs" "$@"
