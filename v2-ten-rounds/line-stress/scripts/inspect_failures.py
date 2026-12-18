import csv
import json
import sys
from pathlib import Path

base = Path(sys.argv[1])
with (base / "results/unique-scenarios.csv").open(encoding="utf-8") as handle:
    rows = list(csv.DictReader(handle))
by_id = {row["scenario_id"]: row for row in rows}
ledger_path = base / "ledger.tsv"
failed = []
with ledger_path.open(encoding="utf-8") as handle:
    for line in handle:
        parts = line.rstrip("\n").split("\t")
        if len(parts) >= 7 and parts[6] == "failed":
            failed.append(parts[1])
for sid in failed[:6]:
    row = by_id[sid]
    case_path = base / "cases/r01-b001" / f"{sid}.json"
    case = json.loads(case_path.read_text(encoding="utf-8"))
    print(sid, row["shape"], row["fault_point"], row["event_order"], row["initial_state"])
