#!/bin/bash
# Encrypts one file for the recipient and prints it as numbered notices (max 10 per step).
set -euo pipefail; f=$1; tag=$2; cert="$GITHUB_WORKSPACE/result-recipient.pem"; t=$(mktemp -d)
[ -s "$f" ] || { echo "nothing to send"; exit 0; }
gzip -9c "$f" >"$t/z"; openssl smime -encrypt -binary -aes256 -outform DER -in "$t/z" -out "$t/e" "$cert"
openssl base64 -A -in "$t/e" | fold -w 3800 >"$t/b"; echo >>"$t/b"; n=$(grep -c . "$t/b"); [ "$n" -le 10 ] || { echo "::notice title=$tag-0-$n::too large"; exit 0; }
i=0; while IFS= read -r l; do [ -n "$l" ] || continue; i=$((i+1)); echo "::notice title=$tag-$i-$n::$l"; done <"$t/b"
