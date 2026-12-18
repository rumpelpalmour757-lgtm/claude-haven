import json
import sys
from collections import Counter

base = sys.argv[1]
with open(base + "/findings/defects.json", encoding="utf-8") as f:
    d = json.load(f)
print("defects", len(d))
for x in d:
    print(x["defect_id"], x["code"], "orders", x["precondition_orders"], "seeds", len(x["seeds"]),
          "cases", len(x["cases"]), "valid", x.get("valid"))

# distinct scenario ids across all scenarios
with open(base + "/results/unique-scenarios.csv", encoding="utf-8") as f:
    import csv
    rows = list(csv.DictReader(f))
ids = [r["scenario_id"] for r in rows]
hashes = [r["dedup_hash"] for r in rows]
print("unique-scenarios rows", len(rows), "distinct ids", len(set(ids)), "distinct hashes", len(set(hashes)))
print("shapes", dict(Counter(r["shape"] for r in rows)))
print("orders", dict(Counter(r["event_order"] for r in rows)))
print("faults", dict(Counter(r["fault_point"] for r in rows)))
print("initial states", dict(Counter(r["initial_state"] for r in rows)))
print("seed min/max", min(int(r["seed"]) for r in rows), max(int(r["seed"]) for r in rows))

with open(base + "/results/state-transitions.csv", encoding="utf-8") as f:
    tr = list(csv.DictReader(f))
print("state-transition rows", len(tr), "distinct scenarios", len(set(r["scenario_id"] for r in tr)))

with open(base + "/results/replay-map.csv", encoding="utf-8") as f:
    rp = list(csv.DictReader(f))
print("replay-map rows", len(rp))
