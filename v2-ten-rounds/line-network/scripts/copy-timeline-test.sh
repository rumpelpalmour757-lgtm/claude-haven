#!/usr/bin/env bash
set -eu
SRC=<home>/v2-ten-rounds/line-network/cases/protocol_core_timeline_test.go
for v in "$@"; do
  cp "$SRC" "<home>/r3/v2-net-$v/internal/managedproxy/protocol_core_timeline_test.go"
  echo "copied $v $(sha256sum "$SRC" | cut -d' ' -f1)"
done
