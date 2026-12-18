#!/usr/bin/env python3
"""Round 9 Deterministic SHA-256 Spot-Checker (V2 Section 06: Anti-Cherry-Picking).

1. Freezes runs.index.json (with exact shard SHA-256s) and script hashes into
   replay/frozen-manifest.json + replay/frozen-manifest.sha256.
2. Ranks EVERY eligible passing run per domain by ascending
   SHA256(plan_sha256 + run_id) and picks the lowest 20 per domain (100 total).
3. Also adds ALL blocked items + minimal failure root samples across A1/A2/A3.
4. Replays EVERY selected run via `python replay_case.py --root . --run-id <id> --seed <seed>`
   (strict allow-listed local replayer, never modifying original runs/logs).
5. Verifies zero unexplained contradictions (`replayed_status == original_status`)
   and writes replay/spotcheck-selection.json, replay/spotcheck-results.json,
   evidence/batch-r9-spotcheck.log, evidence/batch-r9-spotcheck.meta.json, and
   evidence/shards/runs-r9-spotcheck.jsonl.

Usage (including for Duet independent re-seeding):
  python cases/r9_spotcheck.py --root . --seed 2026121802
"""
import argparse
import collections
import hashlib
import json
import subprocess
import sys
import time
from pathlib import Path

FIVE_DOMAINS = (
    "401_renew",
    "423_event_source",
    "session_switch_forms",
    "profile_notices_errors",
    "upload_window_receipts",
)


def sha256_file(p: Path) -> str:
    h = hashlib.sha256()
    with p.open("rb") as f:
        for chunk in iter(lambda: f.read(65536), b""):
            h.update(chunk)
    return h.hexdigest()


def build_runs_index(root: Path, exclude_names: set[str] | None = None) -> dict:
    shards_dir = root / "evidence/shards"
    shards = []
    if shards_dir.exists():
        for p in sorted(shards_dir.glob("*.jsonl")):
            if exclude_names and p.name in exclude_names:
                continue
            rel = str(p.relative_to(root)).replace("\\", "/")
            shards.append({
                "path": rel,
                "bytes": p.stat().st_size,
                "sha256": sha256_file(p),
            })
    scripts = {}
    for p in sorted([root / "verify_evidence.py", root / "replay_case.py", *(root / "cases").glob("*")]):
        if p.is_file():
            scripts[str(p.relative_to(root)).replace("\\", "/")] = sha256_file(p)
    return {
        "schema": "haven-v2-runs-index-1",
        "main_runs": "runs.jsonl",
        "main_runs_sha256": sha256_file(root / "runs.jsonl"),
        "shards": shards,
        "scripts": scripts,
    }


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--root", default=".")
    ap.add_argument("--seed", type=int, default=2026121802)
    ap.add_argument("--per-domain", type=int, default=20)
    ap.add_argument("--batch", default="batch-r9-spotcheck")
    ap.add_argument("--duet-only", action="store_true", help="Do not overwrite official batch-r9-spotcheck shard; write to replay/duet-spotcheck-seed<S>.json")
    args = ap.parse_args()

    root = Path(args.root).resolve()
    plan_sha = (root / "plan.sha256").read_text(encoding="utf-8").strip().split()[0]

    # Step 1: Freeze current runs.index.json BEFORE selecting spot-check samples
    idx_obj = build_runs_index(root, exclude_names={"runs-r9-spotcheck.jsonl"})
    if not args.duet_only:
        (root / "runs.index.json").write_text(json.dumps(idx_obj, indent=2) + "\n", encoding="utf-8")

    frozen_path = root / "replay/frozen-manifest.json"
    frozen_path.parent.mkdir(parents=True, exist_ok=True)
    frozen_bytes = (json.dumps({"plan_sha256": plan_sha, **idx_obj}, indent=2) + "\n").encode("utf-8")
    frozen_path.write_bytes(frozen_bytes)
    frozen_sha = hashlib.sha256(frozen_bytes).hexdigest()
    (root / "replay/frozen-manifest.sha256").write_text(f"{frozen_sha}  replay/frozen-manifest.json\n", encoding="utf-8")

    # Step 2: Load all recorded runs and compute deterministic SHA256(plan_sha + run_id)
    run_files = [root / "runs.jsonl"] + [root / s["path"] for s in idx_obj["shards"]]
    pass_by_domain: dict[str, list[tuple[str, dict]]] = collections.defaultdict(list)
    blocked_rows: list[dict] = []
    by_id: dict[str, dict] = {}

    replayable_entrypoints = {
        "cases/a1_controller_driver.mjs",
        "cases/v2_stress_100k.mjs",
        "cases/a2_profiles_driver.mjs",
        "cases/v2_upload_a3_driver.mjs",
        "cases/v2_neg_controls.mjs",
    }

    for rf in run_files:
        with rf.open("r", encoding="utf-8") as f:
            for line in f:
                line = line.strip()
                if not line:
                    continue
                row = json.loads(line)
                rid = str(row["run_id"])
                by_id[rid] = row
                if row.get("status") == "blocked":
                    blocked_rows.append(row)
                if (
                    row.get("status") == "pass"
                    and row.get("domain") in FIVE_DOMAINS
                    and not row.get("is_rerun")
                    and row.get("phase", "candidate") in {"candidate", "baseline_a3"}
                    and row.get("entrypoint") in replayable_entrypoints
                ):
                    score = hashlib.sha256(f"{plan_sha}{rid}".encode("utf-8")).hexdigest()
                    pass_by_domain[row["domain"]].append((score, row))

    selected: list[dict] = []
    seen_sel: set[str] = set()
    domain_selection_summary = {}

    for d in FIVE_DOMAINS:
        ranked = sorted(pass_by_domain[d], key=lambda pair: pair[0])
        picked = ranked[: args.per_domain]
        domain_selection_summary[d] = {
            "eligible_passing": len(ranked),
            "selected": len(picked),
            "lowest_score": picked[0][0] if picked else None,
            "highest_selected_score": picked[-1][0] if picked else None,
        }
        for score, row in picked:
            rid = row["run_id"]
            if rid not in seen_sel:
                seen_sel.add(rid)
                selected.append({"reason": f"lowest_sha256_pass:{d}", "score": score, "row": row})

    # Add ALL blocked items
    for row in blocked_rows:
        rid = row["run_id"]
        if rid not in seen_sel:
            seen_sel.add(rid)
            score = hashlib.sha256(f"{plan_sha}{rid}".encode("utf-8")).hexdigest()
            selected.append({"reason": "all_blocked", "score": score, "row": row})

    # Add distinct failure root samples across A1 before, A2 before, A3 baseline
    failure_roots = [
        ("root_a1_401_rebound", "batch-r3-before-0001"),
        ("root_a1_423_false_lock", "batch-r4-before-0001"),
        ("root_a2_running_omitted", "batch-r6-before-0002"),
        ("root_a2_path_spaces_leak", "batch-r6-before-0025"),
        ("root_a3_upload_ok_false", "batch-r7-a3-A3-WEB-03-UPLOAD-OK-FALSE"),
        ("root_a3_native_switch_ab", "batch-r7-a3-A3-NATIVE-07-SWITCH-A-TO-B-WHILE-PICKER-OPEN"),
    ]
    for label, rid in failure_roots:
        if rid in by_id and rid not in seen_sel:
            seen_sel.add(rid)
            score = hashlib.sha256(f"{plan_sha}{rid}".encode("utf-8")).hexdigest()
            selected.append({"reason": label, "score": score, "row": by_id[rid]})

    sel_path = root / ("replay/duet-spotcheck-selection.json" if args.duet_only else "replay/spotcheck-selection.json")
    sel_path.write_text(json.dumps({
        "plan_sha256": plan_sha,
        "frozen_manifest_sha256": frozen_sha,
        "seed": args.seed,
        "domain_summary": domain_selection_summary,
        "total_selected": len(selected),
        "items": [{"run_id": x["row"]["run_id"], "domain": x["row"]["domain"], "original_status": x["row"]["status"], "reason": x["reason"], "score": x["score"]} for x in selected],
    }, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")

    # Step 3: Execute every single selected run via allow-listed replay_case.py!
    results = []
    run_rows = []
    log_lines = []
    contradictions = 0
    t_all = time.monotonic()

    for idx_i, item in enumerate(selected, 1):
        row = item["row"]
        rid = row["run_id"]
        t0 = time.monotonic()
        proc = subprocess.run(
            [sys.executable, str(root / "replay_case.py"), "--root", str(root), "--run-id", rid, "--seed", str(args.seed)],
            cwd=str(root),
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
        )
        dur_ms = round((time.monotonic() - t0) * 1000.0, 2)
        parsed = {}
        try:
            parsed = json.loads(proc.stdout)
        except Exception:
            parsed = {"ok": False, "error": proc.stdout[:200] + proc.stderr[:200]}

        matched = bool(parsed.get("matched_original"))
        if not matched:
            contradictions += 1
        rec = {
            "index": idx_i,
            "run_id": rid,
            "domain": row["domain"],
            "reason": item["reason"],
            "score": item["score"],
            "original_status": row["status"],
            "replayed_status": parsed.get("replayed_status"),
            "matched_original": matched,
            "exit_code": proc.returncode,
            "duration_ms": dur_ms,
            "replay_log": parsed.get("replay_log"),
            "replay_log_sha256": parsed.get("replay_log_sha256"),
        }
        results.append(rec)
        log_lines.append(
            f"[{'MATCH' if matched else 'CONTRADICTION'}] #{idx_i:03d} {rid} ({item['reason']}) orig={row['status']} replay={parsed.get('replayed_status')} exit={proc.returncode} {dur_ms}ms"
        )
        run_rows.append({
            "run_id": f"{args.batch}-{idx_i:03d}",
            "case_id": "R9-SPOTCHECK-20X5",
            "sub_id": f"spot:{rid}",
            "round": 9,
            "domain": "baseline",
            "commit": row["commit"],
            "patch_hash": row["patch_hash"],
            "seed": args.seed,
            "input_hash": hashlib.sha256(f"{plan_sha}:{rid}".encode("utf-8")).hexdigest()[:16],
            "semantic_key": f"r9-spot:{rid}",
            "event_order": f"spotcheck_replay:{item['reason']}",
            "entrypoint": "replay_case.py",
            "assertion_id": "A-R9-SPOT",
            "expected": f"replay_matches_original:{row['status']}",
            "observed": json.dumps({"orig": row["status"], "replay": parsed.get("replayed_status"), "matched": matched}),
            "status": "pass" if matched else "fail",
            "duration_ms": dur_ms,
            "batch_id": args.batch,
            "evidence_ref": f"evidence/{args.batch}.log",
            "phase": "candidate",
            "execution_layer": "real_unit_test",
            "is_rerun": True,
        })

    wall_s = round(time.monotonic() - t_all, 2)
    res_path = root / (f"replay/duet-spotcheck-seed{args.seed}.json" if args.duet_only else "replay/spotcheck-results.json")
    res_path.write_text(json.dumps({
        "batch_id": args.batch,
        "seed": args.seed,
        "plan_sha256": plan_sha,
        "frozen_manifest_sha256": frozen_sha,
        "total_replayed": len(results),
        "matched_count": sum(1 for r in results if r["matched_original"]),
        "contradictions": contradictions,
        "wall_sec": wall_s,
        "results": results,
    }, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")

    if not args.duet_only:
        log_path = root / f"evidence/{args.batch}.log"
        log_path.write_text("\n".join(log_lines) + "\n", encoding="utf-8")
        log_sha = sha256_file(log_path)
        for r in run_rows:
            r["evidence_sha256"] = log_sha
        shard_path = root / "evidence/shards/runs-r9-spotcheck.jsonl"
        shard_path.write_text("\n".join(json.dumps(r, ensure_ascii=False) for r in run_rows) + "\n", encoding="utf-8")
        pass_cnt = sum(1 for r in run_rows if r["status"] == "pass")
        fail_cnt = len(run_rows) - pass_cnt
        (root / f"evidence/{args.batch}.meta.json").write_text(json.dumps({
            "batch_id": args.batch,
            "round": 9,
            "phase": "candidate",
            "log_path": f"evidence/{args.batch}.log",
            "log_sha256": log_sha,
            "counts": {"pass": pass_cnt, "fail": fail_cnt, "error": 0, "skip": 0, "blocked": 0, "not_run": 0},
        }, indent=2) + "\n", encoding="utf-8")
        # Update runs.index.json to include runs-r9-spotcheck.jsonl
        idx_final = build_runs_index(root)
        (root / "runs.index.json").write_text(json.dumps(idx_final, indent=2) + "\n", encoding="utf-8")

    print(json.dumps({"batch": args.batch, "total_replayed": len(results), "contradictions": contradictions, "wall_sec": wall_s}, indent=2))
    return 0 if contradictions == 0 else 1


if __name__ == "__main__":
    sys.exit(main())
