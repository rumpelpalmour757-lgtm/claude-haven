#!/bin/bash
set -eu
command -v go || true
ls -l /usr/local/go/bin/go /usr/lib/go*/bin/go /opt/go/bin/go 2>/dev/null || true
printf 'PATH=%s\n' "$PATH"
ls -la ~/go/bin 2>/dev/null || true
find /usr/local /opt -maxdepth 4 -type f -name go -perm -111 2>/dev/null | sed -n '1,40p'
