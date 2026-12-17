#!/bin/bash
cd ~/r3/base || exit 1
EV='<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence/pr-filemap'
git config user.email r3-verifier@example.invalid
git config user.name "R3 Independent Verifier"
for spec in "13-10 7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f d1bb2426b4b5a49efe51dab6f68d38b7de21ffd6" "22-4 ba24d15f17d77fcd9d37ad05a3c1b3786666753d 570cb81fb78a592916637590a382af4b489fdd11" "22-5 ba24d15f17d77fcd9d37ad05a3c1b3786666753d 16597fe03a23c36cdbfa175d69306f00bf5f0b7f"; do
  set -- $spec; label=$1; head=$2; other=$3
  path=~/r3/agpair-$label
  if [ ! -d "$path" ]; then git worktree add --detach "$path" "$head" >/dev/null 2>&1 || echo "worktree-fail $label"; fi
  [ -d "$path" ] || continue
  (cd "$path" && git merge --no-commit --no-ff "$other" > "$EV/merge-$label-apply.txt" 2>&1)
  echo "=== PR$label ==="
  grep -E 'CONFLICT|Automatic merge|Already up' "$EV/merge-$label-apply.txt" | head -6
  for f in $(cd "$path" && git diff --name-only --diff-filter=U 2>/dev/null | head -3); do
    (cd "$path" && grep -n '<<<<<<<\|=======\|>>>>>>>' "$f" | head -10) > "$EV/markers-$label-$(basename $f).txt"
    cat "$EV/markers-$label-$(basename $f).txt"
  done
  (cd "$path" && git merge --abort >/dev/null 2>&1)
done
echo PAIR_MARKERS_DONE
