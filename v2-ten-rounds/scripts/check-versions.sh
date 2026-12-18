#!/bin/bash
cd ~/r3/base
git fetch origin --prune 2>&1 | tail -5
for s in aaa96e84c8b3322805498896b4d6cc0f2ab1bcd9 f5f7815b502ffd070f0ffeebbf00d87f56f1d441 d2ed0397c0188b0ab472b9334acc5ecad5c06a97 f046efd0ee89f22b76f596d6136d5fbe76cb044c 4a97141a3abaf4bc02fc527aca965766313ee589 ba24d15f17d77fcd9d37ad05a3c1b3786666753d b516291f98568bb664dceef5e000d6a6deaa6501 8c552b1a10fd3d20bd894a5322255b8cd3133def; do
  if git cat-file -e "$s^{commit}" 2>/dev/null; then echo "$s OK"; else echo "$s MISSING"; fi
done
git ls-remote origin refs/heads/fix/browser-profiles-audit refs/heads/gemini/haven-0.2.6-optimizations refs/heads/main
echo VERSIONS_DONE
