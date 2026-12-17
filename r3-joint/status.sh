#!/bin/bash
ps -eo pid,etime,cmd | grep -E 'go test|workbench.test|joint|wsl-' | grep -v grep | head -20
echo ---
ls -lt <home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-joint/evidence/C 2>/dev/null | head -15
