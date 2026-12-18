#!/bin/bash
# Rewrite both public evidence branches as single orphan commits whose trees/history contain no host paths.
set -e
root='<home>'
name='DeepSeek Independent QA'
email='qa@example.invalid'
for spec in \
  "sanitize-evidence|test/r3-deepseek-evidence|test(r3): independent cross-branch verification reports and replay scripts (sanitized paths)" \
  "sanitize-joint|test/r3-joint-acceptance|test(r3-joint): independent acceptance reports, patches and evidence (sanitized paths)"; do
  IFS='|' read -r wt branch msg <<< "$spec"
  cd "$root/$wt"
  git add -A
  tree=$(git write-tree)
  sha=$(git -c user.name="$name" -c user.email="$email" commit-tree "$tree" -m "$msg")
  echo "$wt branch=$branch tree=$tree new_commit=$sha"
  echo "$sha" > "$root/v2-ten-rounds/evidence/sanitization/$wt.commit"
done
