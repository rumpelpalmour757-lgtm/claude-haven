#!/bin/bash
# Runs as the product's confined terminal command of one account (the
# harness puts it where the dumped wrapper has R3SENTINEL). Records what it
# sees when it starts, then runs probe.py once for each round the driver asks
# for (a file go-ROUND holding the round's target list), until "quit".
label=$1 dir=$2 harness=$3
{ ls -A /run | grep '^desktop-' | tr '\n' ' '; echo; id -G; } > "$dir/view-at-start" 2>&1
: > "$dir/started"
while [ ! -e "$dir/quit" ]; do
  for go in "$dir"/go-*; do
    [ -e "$go" ] || continue
    r=${go##*/go-}
    targets=$(cat "$go")
    python3 -I "$harness/probe.py" "$label" terminal "$r" "$targets" "$dir/res-$r.json" "$harness" 2>"$dir/err-$r"
    rm -f "$go"
  done
  sleep 0.1
done
