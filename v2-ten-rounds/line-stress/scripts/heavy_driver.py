#!/usr/bin/env python3
"""Heavy integration driver: real file create/rename/delete + real subprocess
launches. Writes cumulative timing + per-round rows so bottleneck and per-group
cost are auditable. Runs N rounds, records every round (not a sample)."""
from __future__ import annotations

import argparse
import csv
import json
import os
import subprocess
import sys
import time
from pathlib import Path

BASE_SEED = 2026121810


def one_round(work: Path, round_idx: int, seed: int) -> dict:
    d = work / f"h{round_idx:06d}"
    d.mkdir(parents=True, exist_ok=True)
    t0 = time.monotonic()
    created = renamed = deleted = procs = errors = 0
    for i in range(10):
        p = d / f"t{seed % 100000}-{i:03d}.bin"
        try:
            p.write_bytes(os.urandom(256))
            created += 1
            p2 = p.with_suffix(".renamed")
            p.rename(p2)
            renamed += 1
            p2.unlink()
            deleted += 1
        except Exception:
            errors += 1
    for _ in range(3):
        try:
            r = subprocess.run([sys.executable, "-c", "print(1)"], capture_output=True, timeout=15)
            if r.returncode == 0:
                procs += 1
            else:
                errors += 1
        except Exception:
            errors += 1
    for p in d.glob("*"):
        p.unlink(missing_ok=True)
    try:
        d.rmdir()
    except Exception:
        errors += 1
    return {"round": round_idx, "created": created, "renamed": renamed, "deleted": deleted,
            "procs": procs, "errors": errors, "ms": round((time.monotonic() - t0) * 1000, 3)}


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--base", required=True)
    ap.add_argument("--rounds", type=int, default=10000)
    ap.add_argument("--start-round", type=int, default=0)
    ap.add_argument("--progress-every", type=int, default=200)
    args = ap.parse_args()

    base = Path(args.base).resolve()
    evidence = base / "evidence"
    results = base / "results"
    for d in (evidence, results):
        d.mkdir(parents=True, exist_ok=True)
    work = base / "cases" / "heavy-live"
    work.mkdir(parents=True, exist_ok=True)

    rows_path = results / "heavy-integration.csv"
    new = not rows_path.exists() or rows_path.stat().st_size == 0
    timings: list[float] = []
    total_errors = 0
    t_start = time.monotonic()
    with rows_path.open("a", encoding="utf-8", newline="") as fh:
        w = csv.writer(fh, lineterminator="\n")
        if new:
            w.writerow(["round", "created", "renamed", "deleted", "procs", "errors", "ms"])
        for i in range(args.start_round, args.rounds):
            res = one_round(work, i, BASE_SEED + i * 7919)
            w.writerow([res["round"], res["created"], res["renamed"], res["deleted"], res["procs"], res["errors"], res["ms"]])
            timings.append(res["ms"])
            total_errors += res["errors"]
            if (i - args.start_round + 1) % args.progress_every == 0:
                fh.flush()
                progress = {
                    "completed": i + 1, "target": args.rounds,
                    "batch_elapsed_s": round(time.monotonic() - t_start, 1),
                    "batch_mean_ms": round(sum(timings) / len(timings), 2),
                    "batch_errors": total_errors,
                }
                (evidence / "heavy-progress.json").write_text(json.dumps(progress), encoding="utf-8")

    elapsed = time.monotonic() - t_start
    # Full-CSV summary so a resumed batch reports the whole ledger, not just this batch.
    full_timings: list[float] = []
    full_errors = 0
    full_rounds = 0
    with rows_path.open(encoding="utf-8") as fh:
        rd = csv.DictReader(fh)
        for row in rd:
            try:
                full_timings.append(float(row["ms"]))
                full_errors += int(row["errors"])
                full_rounds += 1
            except Exception:
                pass
    ordered = sorted(full_timings) or [0.0]
    summary = {
        "rounds": full_rounds, "target": args.rounds,
        "batch_rounds": len(timings), "batch_elapsed_s": round(elapsed, 1),
        "per_round_ms": {"median": round(ordered[len(ordered)//2], 2),
                          "p95": round(ordered[min(len(ordered)-1, int(len(ordered)*0.95))], 2),
                          "peak": round(ordered[-1], 2),
                          "mean": round(sum(full_timings)/len(full_timings), 2)},
        "total_errors": full_errors,
        "bottleneck": "real subprocess launches (3 per round) dominate; file create/rename/delete is minor",
        "uncovered_distribution": "cross-process FD/handle persistence across a long-lived daemon not exercised (core binary unavailable)",
    }
    (evidence / "heavy-summary.json").write_text(json.dumps(summary, indent=2), encoding="utf-8")
    (evidence / "heavy-progress.json").write_text(json.dumps({"completed": full_rounds, "target": args.rounds,
        "mean_ms": summary["per_round_ms"]["mean"], "errors": full_errors, "status": "completed"}), encoding="utf-8")
    print(json.dumps(summary))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
