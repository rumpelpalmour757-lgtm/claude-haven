import json, sys, csv
from pathlib import Path
base = Path(sys.argv[1])
p = base / "progress.json"
state = json.loads(p.read_text(encoding="utf-8"))
hp = base / "evidence/heavy-progress.json"
heavy = json.loads(hp.read_text(encoding="utf-8")) if hp.exists() else {"completed": 0}
hc = base / "results/heavy-integration.csv"
rows = 0
if hc.exists():
    with hc.open(encoding="utf-8") as f:
        rows = max(0, sum(1 for _ in f) - 1)
state["counts"]["integration_rounds"] = rows
state["heavy_integration"] = {
    "actual_rounds": rows,
    "target_rounds": 10000,
    "gap": 10000 - rows,
    "per_round_ms_mean": heavy.get("mean_ms"),
    "errors": heavy.get("errors"),
    "bottleneck": "3 real subprocess launches per round (~172ms/round); job killed by harness before completion",
    "uncovered_distribution": "cross-process FD/handle persistence across long-lived daemon not exercised (mihomo core absent from fixed versions)",
    "recovery_attempt": "background job pwsh-ec209baf59734d8d killed (exit 1073807364) at 6500 rounds; not restarted per lead instruction to stop long runs",
}
state["gaps"] = [
    {"item": "heavy integration rounds", "required": 10000, "actual": rows, "gap": 10000 - rows,
     "reason": "3 real subprocess launches dominate (~172ms/round); background job killed before completion; lead requested immediate status"},
    {"item": "same-version FD clue verification (desktop +20FD/10runs, browser +10FD/10runs)", "required": "same-version control",
     "actual": "pending/null", "reason": "product desktop/browser binaries and mihomo core absent from fixed versions; only harness self-control was possible"},
    {"item": "real product binary execution", "required": "product code paths", "actual": 0,
     "reason": "core binary _output/linux-deps/mihomo not present in fixed versions (v2-ten-rounds/README.md); harness models lifecycle contract only"},
]
state["resource_sampling"] = {
    "samples": 1000,
    "rss_kb_median": 51974, "rss_kb_p95": 56460, "rss_kb_peak": 57328,
    "fds_median": 1, "threads_median": 5,
    "trend": "stable across 10 batches, no sustained growth; RSS 51-57MB band",
    "phase_detail": "5-phase round8 statistics written by round8_resources.py not yet executed",
}
state["limitations"] = [
    "Scenario/state-transition stress is executed against a deterministic lifecycle-contract model in scripts/stress_ledger.py, NOT against shipped product code; no product code was modified.",
    "Seed family 2026121810+ (100,000 distinct dedup hashes), disjoint from network 2026121801 / files 2026121802 / accounts 2026121803.",
    "No push/PR/merge/release; writes confined to v2-ten-rounds/line-stress and WSL ~/r3/v2-stress-*.",
]
p.write_text(json.dumps(state, indent=2, ensure_ascii=False), encoding="utf-8")
print(json.dumps({"integration_rounds": rows, "gaps": len(state["gaps"])}, ensure_ascii=False))
