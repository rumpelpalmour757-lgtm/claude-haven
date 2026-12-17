#!/bin/bash
cd ~/r3/base || exit 1
EV='<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence/pr-filemap'
sha_of() {
  case "$1" in
    2) echo b18b6a49b568d045296c21628c3cb2626f1484b5;;
    4) echo 570cb81fb78a592916637590a382af4b489fdd11;;
    5) echo 16597fe03a23c36cdbfa175d69306f00bf5f0b7f;;
    6) echo 4fc81bdcf3e21d3e0da97eea158a14e9df4a165e;;
    9) echo d792c16927e652369d02fb6b70e8032d2746a61f;;
    10) echo d1bb2426b4b5a49efe51dab6f68d38b7de21ffd6;;
    11) echo 8f409362d667d81756d7e8c34440e681ff675e9a;;
    13) echo 7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f;;
    19) echo 0a9f2a3d609cd27f724a75d500eb4ce5c84e4707;;
    22) echo ba24d15f17d77fcd9d37ad05a3c1b3786666753d;;
  esac
}
for pair in "10 13" "4 5" "4 22" "5 22" "9 22" "6 11" "6 22" "13 19" "2 6"; do
  set -- $pair; a=$1; b=$2
  ha=$(sha_of $a); hb=$(sha_of $b)
  git merge-tree --write-tree --name-only "$ha" "$hb" > "$EV/merge-$a-$b.txt" 2>&1
  echo "PR$a-PR$b conflicts=$(grep -c CONFLICT $EV/merge-$a-$b.txt)"
  grep 'CONFLICT' "$EV/merge-$a-$b.txt" | head -5
done
echo PAIRWISE_DONE
