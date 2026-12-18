#!/bin/bash
set -eu
echo WSL_OK
uname -a
ls -ld ~/r3/base 2>/dev/null || true
git -C ~/r3/base rev-parse --is-bare-repository 2>/dev/null || true
for c in 23631e914e1b8c18c055a21445c258bd917c7e64 7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f 5ca05597f249dc524af96d3cc362ce5ece32513a d3e6f7f5f0eb4d7831a836f415ed587068993f33 7bbe10bc571fef2539b32fc22a303a8ae3adae64 56265a5eb2bb2a2a8f7a3b982418b8720a178abe 5752c1fb1e1875b1d2fe96573646f7bd1f868b2a; do
  printf '%s ' "$c"
  git -C ~/r3/base cat-file -t "$c" 2>/dev/null || echo MISSING
done
