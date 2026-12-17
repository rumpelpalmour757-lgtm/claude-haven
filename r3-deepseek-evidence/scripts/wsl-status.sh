#!/bin/bash
echo '=== processes ==='
ps -eo pid,etime,cmd | grep -E 'go test|workbench.test|bash .*/r3-scripts' | grep -v grep | head -15
echo '=== recent section5 logs ==='
ls -lt /tmp/nr-*.log /tmp/nri-*.log 2>/dev/null | head -8
for f in $(ls -t /tmp/nri-*.log 2>/dev/null | head -1) $(ls -t /tmp/nr-*.log 2>/dev/null | head -1); do
  echo "--- $f ---"; tail -6 "$f" 2>/dev/null
done
