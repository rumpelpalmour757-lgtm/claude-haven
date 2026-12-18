import csv, json, statistics, math, sys
from collections import defaultdict
from pathlib import Path
base = Path(sys.argv[1])
with (base/"results/resource-samples.csv").open(encoding="utf-8") as f:
    rows = list(csv.DictReader(f))
print("resource-samples rows", len(rows))
by = defaultdict(list)
for r in rows:
    by[r["phase"]].append(r)
for p in sorted(by):
    recs = by[p]
    rss = [int(x["rss_kb"]) for x in recs]
    fds = [int(x["fds"]) for x in recs]
    thr = [int(x["threads"]) for x in recs]
    print(p, "n", len(recs), "rss_med", statistics.median(rss), "rss_p95", sorted(rss)[int(len(rss)*0.95)-1], "rss_peak", max(rss),
          "fds_med", statistics.median(fds), "thr_med", statistics.median(thr))
# clue file
clue = base/"evidence/resource-clue-verification.json"
print("clue", clue.read_text(encoding="utf-8") if clue.exists() else "missing")
# replay map
with (base/"results/replay-map.csv").open(encoding="utf-8") as f:
    rp = list(csv.DictReader(f))
print("replay rows", len(rp))
if rp:
    print("sample replay cmd", rp[0]["replay_command"])
    print("orders", sorted(set(x["precondition_order"] for x in rp)), "seeds", len(set(x["seed"] for x in rp)))
