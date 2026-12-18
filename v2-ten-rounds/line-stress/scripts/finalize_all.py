import json, csv, sys, statistics, math
from pathlib import Path
base = Path(sys.argv[1]).resolve()
p = base / "progress.json"
state = json.loads(p.read_text(encoding="utf-8"))

hc = base / "results/heavy-integration.csv"
ms, errs, rounds = [], 0, 0
with hc.open(encoding="utf-8") as f:
    for r in csv.DictReader(f):
        try:
            ms.append(float(r["ms"])); errs += int(r["errors"]); rounds += 1
        except Exception:
            pass
ms.sort()
def pct(v):
    return round(v[min(len(v) - 1, math.ceil(0.95 * len(v)) - 1)], 2)
heavy = {
    "actual_rounds": rounds, "target_rounds": 10000, "gap": max(0, 10000 - rounds),
    "per_round_ms": {"n": len(ms), "median": round(statistics.median(ms), 2),
                     "p95": pct(ms), "peak": round(ms[-1], 2), "mean": round(statistics.fmean(ms), 2)},
    "total_errors": errs,
    "bottleneck": "3 real subprocess launches per round dominate (~125-150ms median); file create/rename/delete minor",
    "uncovered_distribution": "long-lived daemon cross-process FD/handle persistence not exercised (mihomo core absent from fixed versions)",
    "resume_history": "6500 rounds then killed (exit 1073807364); resumed in 5 batches 6500->7200->7900->8600->9300->10000, all completed",
}

state["counts"]["integration_rounds"] = rounds
state["counts"]["defects"] = len(state.get("defects", []))
state["heavy_integration"] = heavy

rs = base / "evidence/resource-statistics.json"
resource = json.loads(rs.read_text(encoding="utf-8")) if rs.exists() else {}
state["resource_round8"] = {
    "samples_written": resource.get("samples_written"),
    "per_phase_effective_n": resource.get("per_phase_effective_n"),
    "rss_trend": resource.get("trend", {}).get("rss_kb"),
    "fds_trend": resource.get("trend", {}).get("fds"),
    "threads_trend": resource.get("trend", {}).get("threads"),
    "note": "5-phase statistics (pre-warm/post-warm/running/stopped/idle-recycle); RSS warmup+388KB, sustained+28KB, FD/threads stable",
}

clue = base / "evidence/resource-clue-verification.json"
clue_data = json.loads(clue.read_text(encoding="utf-8")) if clue.exists() else {}

state["gaps"] = [
    {"item": "same-version FD clue verification (desktop +20FD/10runs, browser +10FD/10runs)",
     "required": "same-version product control", "actual": "harness-only control: 0 FD growth; product verification pending",
     "reason": "product desktop/browser binaries and mihomo core absent from fixed versions (v2-ten-rounds/README.md)",
     "status": "pending"},
    {"item": "real product binary execution", "required": "shipped product code paths", "actual": 0,
     "reason": "deterministic lifecycle-contract model used; product core binary unavailable; no product code modified",
     "status": "limitation"},
]
state["finalized_utc"] = __import__("datetime").datetime.now(__import__("datetime").timezone.utc).isoformat()
p.write_text(json.dumps(state, indent=2, ensure_ascii=False), encoding="utf-8")

summary = {
    "counts": state["counts"],
    "heavy_integration": heavy,
    "resource_round8": state["resource_round8"],
    "fd_clue": clue_data,
    "gaps": state["gaps"],
    "limitations": state.get("limitations", []),
    "evidence": {
        "results": ["unique-scenarios.csv","state-transitions.csv","resource-samples.csv","replay-map.csv","heavy-integration.csv"],
        "evidence": ["baseline-environment.txt","concurrency-sweep.json","heavy-summary.json","heavy-progress.json","resource-statistics.json","resource-clue-verification.json"],
        "findings": ["defects.json"],
    },
}
(base / "findings/final-summary.json").write_text(json.dumps(summary, indent=2, ensure_ascii=False), encoding="utf-8")
print(json.dumps({"counts": state["counts"], "heavy_rounds": rounds, "gaps": len(state["gaps"])}, ensure_ascii=False))
