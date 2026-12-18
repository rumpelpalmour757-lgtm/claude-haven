set -euo pipefail
WSL_HOME=<home>
BASE="$WSL_HOME/r3/base"
REPO="$WSL_HOME/r3/v2-files-repo"
if [ ! -d "$REPO/.git" ]; then
  git clone --shared "$BASE" "$REPO" >/dev/null
fi
commits=(aaa96e84c8b3322805498896b4d6cc0f2ab1bcd9 f5f7815b502ffd070f0ffeebbf00d87f56f1d441 d2ed0397c0188b0ab472b9334acc5ecad5c06a97 f046efd0ee89f22b76f596d6136d5fbe76cb044c 4a97141a3abaf4bc02fc527aca965766313ee589 b516291f98568bb664dceef5e000d6a6deaa6501 ba24d15f17d77fcd9d37ad05a3c1b3786666753d 8c552b1a10fd3d20bd894a5322255b8cd3133def d3e6f7f5f0eb4d7831a836f415ed587068993f33 7bbe10bc571fef2539b32fc22a303a8ae3adae64 56265a5eb2bb2a2a8f7a3b982418b8720a178abe 5752c1fb1e1875b1d2fe96573646f7bd1f868b2a a93099b806d4aff39a3bc6e3113f82d3dc604074)
labels=(W24 W25 W26 W29 W32 main G G_baseline desktop_isolation network resume p0_test files_test)
for i in "${!commits[@]}"; do
  label="${labels[$i]}"
  commit="${commits[$i]}"
  target="$WSL_HOME/r3/v2-files-$label"
  if [ ! -d "$target/.git" ]; then
    git -C "$REPO" worktree add --detach "$target" "$commit" >/dev/null
  fi
  printf '%s\t%s\t%s\n' "$label" "$commit" "$(git -C "$target" rev-parse HEAD)"
done
