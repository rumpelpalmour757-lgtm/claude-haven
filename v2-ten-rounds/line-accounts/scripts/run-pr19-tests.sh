#!/bin/bash
set -eu
export PATH=/usr/local/go/bin:$PATH
ROOT="${1:-$HOME/r3/v2-acct-pr19}"
cd "$ROOT"
mkdir -p internal/workbench/web
if [ ! -f internal/workbench/web/index.html ]; then
  printf '%s\n' '<!doctype html><title>test asset</title>' > internal/workbench/web/index.html
fi
echo '--- go test list ---'
go test ./internal/workbench -list 'Account|Lock|Epoch|Namespace|Isolation|Identity|Recovery' 2>&1 | sed -n '1,320p'
echo '--- go test run selected ---'
go test ./internal/workbench -count=1 -run 'TestAccount(AbQa|EnvironmentIsolation|KeySafety|Lock|Namespace|Recovery)|TestInitializationAccountContention' -v 2>&1 | tee /tmp/v2-acct-selected-tests.log | tail -80
