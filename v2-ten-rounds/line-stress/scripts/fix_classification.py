import sys, json
from pathlib import Path
base = Path(sys.argv[1])
p = base / "evidence/resource-statistics.json"
d = json.loads(p.read_text(encoding="utf-8"))
for m, t in d["trend"].items():
    warmup = t["warmup_delta"]
    sustained = t["sustained_delta"]
    t["classification"] = ("cache-warmup" if warmup > 3 * max(abs(sustained), 1)
                           else ("sustained-growth" if sustained > max(3, warmup * 0.5) else "stable"))
p.write_text(json.dumps(d, indent=2, ensure_ascii=False), encoding="utf-8")
print(json.dumps({m: t["classification"] for m, t in d["trend"].items()}, ensure_ascii=False))
