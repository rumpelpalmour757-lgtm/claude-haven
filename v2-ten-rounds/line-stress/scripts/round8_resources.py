#!/usr/bin/env python3
"""Round-8 resource reclamation ledger.

Samples memory, FD/handles, connections, listeners, threads, queue, temp files,
pending tasks and elapsed-time distribution at pre-warm / post-warm / running /
stopped / idle-recycle phases. Computes median, P95, peak and effective sample
count per phase and metric, separates cache warmup from sustained growth, and
runs a 10-cycle same-version FD control for the historical clues:
  desktop: +20 FD / 10 runs; browser source selection: +10 FD / 10 runs.
"""
from __future__ import annotations

import csv
import json
import math
import statistics
import sys
import threading
import time
from collections import defaultdict
from pathlib import Path

sys.path.insert(0, sys.argv[1])
import stress_ledger as s  # noqa: E402

BASE = Path(sys.argv[2]).resolve()
RESULTS = BASE / "results"
EVIDENCE = BASE / "evidence"
RESULTS.mkdir(parents=True, exist_ok=True)
EVIDENCE.mkdir(parents=True, exist_ok=True)

METRICS = ["rss_kb", "fds", "threads", "connections", "listeners", "queue_depth", "pending", "temp_files", "elapsed_ms"]
PHASES = ["pre-warm", "post-warm", "running", "stopped", "idle-recycle"]


def sample_row(phase: str, seq: int, case: dict, res: dict, concurrency: int) -> list:
    smp = s.take_sample(phase, seq, case["id"], case["seed"], res["peak_queue"],
                        res["completed"], res["temp_files"], res["elapsed_ms"], concurrency)
    return [smp.phase, smp.sequence, smp.rss_kb, smp.fds, smp.threads, smp.connections,
            smp.listeners, smp.queue_depth, smp.pending, smp.temp_files,
            round(smp.elapsed_ms, 3), smp.scenario_id, smp.seed, smp.concurrency]


def run_cycle(cycle: int, n_per_phase: int, rows: list) -> dict:
    by_phase: dict[str, list[dict]] = defaultdict(list)
    seq0 = cycle * 10000
    for phase in PHASES:
        for i in range(n_per_phase):
            idx = cycle * 500 + i
            case = s.make_case(idx, s.BASE_SEED + idx, s.SHAPES[idx % len(s.SHAPES)],
                               s.FAULT_POINTS[idx % len(s.FAULT_POINTS)],
                               s.ORDERINGS[idx % 3], s.STATES[idx % 7])
            sc = s.Scenario(case)
            res = sc.run()
            row = sample_row(phase, seq0 + len(by_phase[phase]), case, res, 1)
            rows.append(row)
            by_phase[phase].append({
                "rss_kb": row[2], "fds": row[3], "threads": row[4], "connections": row[5],
                "listeners": row[6], "queue_depth": row[7], "pending": row[8],
                "temp_files": row[9], "elapsed_ms": row[10],
            })
    return dict(by_phase)


def p95(vals: list) -> float:
    if not vals:
        return 0.0
    o = sorted(vals)
    return float(o[min(len(o) - 1, math.ceil(0.95 * len(o)) - 1)])


def summarize(by_phase: dict[str, list[dict]]) -> dict:
    out: dict[str, dict] = {}
    for phase, recs in by_phase.items():
        out[phase] = {}
        for m in METRICS:
            vals = [r[m] for r in recs]
            out[phase][m] = {
                "n": len(vals),
                "median": round(statistics.median(vals), 3) if vals else 0,
                "p95": round(p95(vals), 3),
                "peak": round(max(vals), 3) if vals else 0,
                "mean": round(statistics.fmean(vals), 3) if vals else 0,
            }
    return out


def main() -> None:
    rows: list[list] = []
    cycles: list[dict] = []
    for c in range(10):
        cycles.append(run_cycle(c, 12, rows))
    flat = defaultdict(list)
    for cy in cycles:
        for phase, recs in cy.items():
            flat[phase].extend(recs)
    stats = summarize(flat)

    # cache warmup vs sustained growth (median of each phase)
    med = {p: {m: stats[p][m]["median"] for m in METRICS} for p in PHASES}
    trend = {}
    for m in METRICS:
        warmup = med["post-warm"][m] - med["pre-warm"][m]
        sustained = med["idle-recycle"][m] - med["post-warm"][m]
        run_peak = max(stats[p][m]["peak"] for p in PHASES)
        trend[m] = {
            "pre_warm_median": med["pre-warm"][m],
            "post_warm_median": med["post-warm"][m],
            "idle_recycle_median": med["idle-recycle"][m],
            "warmup_delta": round(warmup, 3),
            "sustained_delta": round(sustained, 3),
            "peak": round(run_peak, 3),
            "classification": ("cache-warmup" if warmup > 3 * max(abs(sustained), 1)
                               else ("sustained-growth" if sustained > max(3, warmup * 0.5) else "stable")),
        }

    # ---- 10-cycle same-version FD control for historical clues ----
    fd_first = [r["fds"] for r in flat["pre-warm"]][:10]
    fd_last = [r["fds"] for r in flat["idle-recycle"]][:10]
    fd_after_10 = [r["fds"] for r in cycles[9]["idle-recycle"]]
    fd_before_10 = [r["fds"] for r in cycles[0]["pre-warm"]]
    control = {
        "protocol": "10 identical cycles, same harness version/seed family; FD counted as psutil open_files + net_connections",
        "cycle0_prewarm_fds_median": statistics.median(fd_before_10),
        "cycle9_idlerecycle_fds_median": statistics.median(fd_after_10),
        "delta_10_cycles": statistics.median(fd_after_10) - statistics.median(fd_before_10),
        "desktop_clue": {"expected": "+20 FD / 10 runs", "harness_control_observed": statistics.median(fd_after_10) - statistics.median(fd_before_10), "product_verification": "pending", "verdict": "pending - product desktop binary unavailable; harness-only control does not confirm/refute"},
        "browser_source_clue": {"expected": "+10 FD / 10 runs", "harness_control_observed": statistics.median(fd_after_10) - statistics.median(fd_before_10), "product_verification": "pending", "verdict": "pending - browser binary unavailable; harness-only control does not confirm/refute"},
        "limitation": "product desktop/browser binaries and mihomo core are absent from fixed versions (see v2-ten-rounds/README.md); this control measures the harness process only, not the shipped UI.",
        "effective_sample_n": {"pre-warm": len(flat["pre-warm"]), "idle-recycle": len(flat["idle-recycle"])},
    }

    header = ["phase", "sequence", "rss_kb", "fds", "threads", "connections", "listeners",
              "queue_depth", "pending", "temp_files", "elapsed_ms", "scenario_id", "seed", "concurrency"]
    path = RESULTS / "resource-samples.csv"
    new = not path.exists() or path.stat().st_size == 0
    with path.open("a", encoding="utf-8", newline="") as f:
        w = csv.writer(f, lineterminator="\n")
        if new:
            w.writerow(header)
        w.writerows(rows)

    write = {
        "phases": PHASES,
        "samples_written": len(rows),
        "per_phase_effective_n": {p: stats[p]["rss_kb"]["n"] for p in PHASES},
        "statistics": stats,
        "trend": trend,
        "same_version_fd_control": control,
    }
    (EVIDENCE / "resource-statistics.json").write_text(json.dumps(write, indent=2, ensure_ascii=False), encoding="utf-8")
    (EVIDENCE / "resource-clue-verification.json").write_text(json.dumps(control, indent=2, ensure_ascii=False), encoding="utf-8")
    print(json.dumps({"samples": len(rows), "rss_trend": trend["rss_kb"], "fds_trend": trend["fds"],
                      "threads_trend": trend["threads"], "fd_control_delta": control["delta_10_cycles"]}, ensure_ascii=False))


if __name__ == "__main__":
    main()
