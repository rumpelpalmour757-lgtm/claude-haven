#!/bin/bash
set -eu
cd ~/r3/v2-acct-pr19
grep -R -n '^func testServer' internal/workbench/*_test.go | sed -n '1,40p'
