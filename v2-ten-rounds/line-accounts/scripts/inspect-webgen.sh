#!/bin/bash
set -eu
cd ~/r3/v2-acct-pr19
sed -n '30,50p' internal/workbench/server.go
echo '--- generate targets ---'
grep -R -n -E 'web/\*|generate:web|embed web' Makefile scripts internal/web 2>/dev/null | sed -n '1,120p'
