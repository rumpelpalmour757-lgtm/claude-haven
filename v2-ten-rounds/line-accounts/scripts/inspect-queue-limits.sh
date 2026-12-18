#!/bin/bash
set -eu
cd ~/r3/v2-acct-pr19
grep -R -n -E 'max.*(queue|pending)|queue.*max|limit|Max' internal/workbench/agent_native.go internal/workbench/agent_native*.go | sed -n '1,160p'
