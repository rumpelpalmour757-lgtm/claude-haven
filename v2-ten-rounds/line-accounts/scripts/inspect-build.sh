#!/bin/bash
set -eu
cd ~/r3/v2-acct-pr19
echo '--- Makefile web ---'
grep -n -i 'web' Makefile | sed -n '1,160p'
echo '--- web refs in scripts ---'
grep -R -n -i -E 'internal/workbench/web|web/index|dist.*web' scripts cmd tools tests 2>/dev/null | sed -n '1,200p'
echo '--- web dirs ---'
find . -maxdepth 4 -type d \( -name web -o -name dist \) | sed -n '1,80p'
