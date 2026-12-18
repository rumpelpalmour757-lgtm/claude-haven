#!/usr/bin/env python3
"""Independent read-only evidence verifier for Haven VM V2 10-round audit.

Strict rules:
- NEVER invokes product code, network, or commands stored in logs/manifests.
- Recomputes all counts, deduplication, hashes, and thresholds strictly from
  raw plan.jsonl, runs.jsonl (and sharded runs/*.jsonl if indexed), batch
  evidence files, and SHA256SUMS/checksums.
- Separates `material_complete` (evidence integrity & threshold satisfaction)
  from `product_passed` (whether real product defects remain open). Real
  product failures are preserved truthfully and never silently hidden.
- Exits non-zero on ANY missing evidence, tampered hash, duplicate run_id,
  dropped plan item, status mismatch vs batch log, or unmet stage threshold.
"""
import argparse
import collections
import hashlib
import json
import os
import shutil
import sys
import tempfile
from pathlib import Path

REQUIRED_RUN_FIELDS = (
    "run_id",
    "case_id",
    "round",
    "domain",
    "commit",
    "patch_hash",
    "seed",
    "input_hash",
    "event_order",
    "entrypoint",
    "assertion_id",
    "expected",
    "observed",
    "status",
    "duration_ms",
    "batch_id",
    "evidence_ref",
)
VALID_STATUSES = {"pass", "fail", "error", "skip", "blocked", "not_run"}
FIVE_DOMAINS = (
    "401_renew",
    "423_event_source",
    "session_switch_forms",
    "profile_notices_errors",
    "upload_window_receipts",
)
REAL_PRODUCT_LAYERS = {
    "real_controller",
    "real_controller_and_events",
    "real_component",
    "real_browser_cdp",
    "real_profile_module",
    "real_upload_window_cdp",
    "real_unit_test",
}


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda: f.read(65536), b""):
            h.update(chunk)
    return h.hexdigest()


def load_jsonl(path: Path, errors: list[str]) -> list[dict]:
    rows = []
    if not path.exists():
        errors.append(f"Missing required JSONL file: {path}")
        return rows
    with path.open("r", encoding="utf-8") as f:
        for lineno, line in enumerate(f, 1):
            line = line.strip()
            if not line:
                continue
            try:
                obj = json.loads(line)
            except json.JSONDecodeError as exc:
                errors.append(f"{path}:{lineno}: invalid JSON ({exc})")
                continue
            if not isinstance(obj, dict):
                errors.append(f"{path}:{lineno}: row is not a JSON object")
                continue
            rows.append(obj)
    return rows


def collect_run_files(root: Path, errors: list[str]) -> list[Path]:
    main_runs = root / "runs.jsonl"
    index_path = root / "runs.index.json"
    files: list[Path] = []
    if main_runs.exists():
        files.append(main_runs)
    if index_path.exists():
        try:
            idx = json.loads(index_path.read_text(encoding="utf-8"))
        except Exception as exc:
            errors.append(f"Invalid runs.index.json: {exc}")
            return files
        for entry in idx.get("shards", []):
            rel = entry.get("path") if isinstance(entry, dict) else entry
            p = (root / rel).resolve()
            if not p.exists():
                errors.append(f"Missing runs shard declared in runs.index.json: {rel}")
                continue
            if isinstance(entry, dict) and entry.get("sha256"):
                actual = sha256_file(p)
                if actual != entry["sha256"]:
                    errors.append(
                        f"Shard hash mismatch for {rel}: expected {entry['sha256']}, got {actual}"
                    )
            if p not in files:
                files.append(p)
    if not files:
        errors.append("No runs.jsonl or runs.index.json found")
    return files


def verify_root(
    root: Path,
    up_to_round: int = 10,
    check_thresholds: bool = True,
) -> tuple[dict, list[str], list[str]]:
    errors: list[str] = []
    warnings: list[str] = []

    plan_path = root / "plan.jsonl"
    plan_sha_path = root / "plan.sha256"
    if plan_sha_path.exists() and plan_path.exists():
        expected_plan_sha = plan_sha_path.read_text(encoding="utf-8").strip().split()[0]
        actual_plan_sha = sha256_file(plan_path)
        if expected_plan_sha != actual_plan_sha:
            errors.append(
                f"Frozen plan.jsonl hash mismatch: plan.sha256={expected_plan_sha}, actual={actual_plan_sha}"
            )
    elif check_thresholds:
        errors.append("Missing frozen plan.sha256")

    plan_rows = load_jsonl(plan_path, errors)
    plan_by_id: dict[str, dict] = {}
    for row in plan_rows:
        cid = row.get("case_id")
        if not cid:
            errors.append("plan.jsonl row missing case_id")
            continue
        if cid in plan_by_id:
            if row.get("record_type") == "amendment":
                plan_by_id[cid] = {**plan_by_id[cid], **row}
                continue
            errors.append(f"Duplicate plan case_id without amendment marker: {cid}")
            continue
        plan_by_id[cid] = row

    run_files = collect_run_files(root, errors)
    seen_run_ids: set[str] = set()
    runs_by_case: dict[str, list[dict]] = collections.defaultdict(list)
    batch_stats_from_runs: dict[str, collections.Counter] = collections.defaultdict(collections.Counter)
    batch_evidence_refs: dict[str, set[str]] = collections.defaultdict(set)

    # Deduplication keyed by semantic business path:
    # (domain, case_id_or_family, input_hash, event_order, fault_point, variant_phase)
    # Note: first-round acceptance counts exclude reruns (`is_rerun: true`) and cross-version replays (`phase: "before"` / `"neg_control"`).
    first_round_dedup_keys: set[tuple] = set()
    domain_dedup: dict[str, set[tuple]] = collections.defaultdict(set)
    real_controller_or_component_dedup: set[tuple] = set()
    state_switch_rounds: set[str] = set()
    browser_engine_rounds: set[str] = set()
    numbered_60_seen: set[str] = set()
    neg_controls_seen: dict[str, set[str]] = collections.defaultdict(set)
    stability_samples: list[dict] = []

    status_counts = collections.Counter()
    round_counts: dict[int, collections.Counter] = collections.defaultdict(collections.Counter)
    total_rows = 0
    evidence_checked: dict[str, bool] = {}
    evidence_sha_cache: dict[str, str] = {}

    for rf in run_files:
        for row in load_jsonl(rf, errors):
            total_rows += 1
            missing = [k for k in REQUIRED_RUN_FIELDS if k not in row]
            if missing:
                errors.append(f"{rf.name}: run row {row.get('run_id', '?')} missing fields {missing}")
                continue
            rid = str(row["run_id"])
            if rid in seen_run_ids:
                errors.append(f"Duplicate run_id detected: {rid}")
                continue
            seen_run_ids.add(rid)

            status = row["status"]
            if status not in VALID_STATUSES:
                errors.append(f"Invalid status '{status}' on run_id={rid}")
                continue

            if not row.get("assertion_id"):
                errors.append(f"Missing assertion_id on run_id={rid}")
            if row.get("is_stub_only") is True:
                errors.append(f"Stub-only record not eligible for real acceptance: run_id={rid}")

            ev_ref = str(row["evidence_ref"])
            if ev_ref not in evidence_checked:
                ev_path = root / ev_ref
                evidence_checked[ev_ref] = ev_path.exists()
                if not ev_path.exists():
                    errors.append(f"Missing evidence_ref file '{ev_ref}' referenced by run_id={rid}")

            rnd = int(row["round"])
            status_counts[status] += 1
            round_counts[rnd][status] += 1
            runs_by_case[str(row["case_id"])].append(row)

            bid = str(row["batch_id"])
            batch_stats_from_runs[bid][status] += 1
            batch_evidence_refs[bid].add(ev_ref)

            # Verify optional per-row evidence hash if declared
            if row.get("evidence_sha256") and evidence_checked.get(ev_ref):
                actual_ev_sha = evidence_sha_cache.get(ev_ref)
                if actual_ev_sha is None:
                    actual_ev_sha = sha256_file(root / ev_ref)
                    evidence_sha_cache[ev_ref] = actual_ev_sha
                if actual_ev_sha != row["evidence_sha256"]:
                    errors.append(
                        f"Evidence hash mismatch on run_id={rid} ({ev_ref}): "
                        f"expected {row['evidence_sha256']}, got {actual_ev_sha}"
                    )

            # First-acceptance deduplication (excludes reruns, negative controls, and baseline-before comparisons)
            is_rerun = bool(row.get("is_rerun", False))
            phase = str(row.get("phase", "candidate"))
            domain = str(row["domain"])
            layer = str(row.get("execution_layer", "real_unit_test"))

            if phase == "neg_control" and row.get("neg_control_id"):
                neg_controls_seen[str(row["neg_control_id"])].add(status)

            if status in {"pass", "fail"} and not is_rerun and phase in {"candidate", "baseline_a3"}:
                sem_key = (
                    domain,
                    str(row.get("semantic_key") or row["input_hash"]),
                    str(row["event_order"]),
                    str(row.get("fault_point", "")),
                    str(row.get("start_state", "")),
                )
                first_round_dedup_keys.add(sem_key)
                if domain in FIVE_DOMAINS:
                    domain_dedup[domain].add(sem_key)
                if layer in {
                    "real_controller",
                    "real_controller_and_events",
                    "real_component",
                    "real_browser_cdp",
                    "real_upload_window_cdp",
                }:
                    real_controller_or_component_dedup.add(sem_key)

                if row.get("stress_round_id"):
                    state_switch_rounds.add(str(row["stress_round_id"]))
                if row.get("browser_round_id") and layer in {"real_browser_cdp", "real_upload_window_cdp"}:
                    browser_engine_rounds.add(str(row["browser_round_id"]))
                if row.get("matrix_60_id") and layer == "real_browser_cdp":
                    numbered_60_seen.add(str(row["matrix_60_id"]))

            if domain == "stability_60m" and status == "pass":
                stability_samples.append(row)

    # Cross-check batch manifest files (`evidence/batch-*.meta.json`) against runs.jsonl!
    # This catches flipping a fail/skip row to pass or deleting a row from runs.jsonl.
    meta_files = sorted((root / "evidence").glob("*.meta.json")) if (root / "evidence").exists() else []
    for mf in meta_files:
        try:
            meta = json.loads(mf.read_text(encoding="utf-8"))
        except Exception as exc:
            errors.append(f"Corrupt batch metadata {mf.relative_to(root)}: {exc}")
            continue
        bid = str(meta.get("batch_id", ""))
        if not bid:
            continue
        if meta.get("log_path") and meta.get("log_sha256"):
            lp = root / meta["log_path"]
            if not lp.exists():
                errors.append(f"Batch {bid} missing raw log: {meta['log_path']}")
            else:
                actual = sha256_file(lp)
                if actual != meta["log_sha256"]:
                    errors.append(
                        f"Batch {bid} raw log hash mismatch ({meta['log_path']}): "
                        f"expected {meta['log_sha256']}, got {actual}"
                    )
        expected_counts = meta.get("counts")
        if isinstance(expected_counts, dict):
            obs = batch_stats_from_runs.get(bid, collections.Counter())
            for st in ("pass", "fail", "error", "skip", "blocked", "not_run"):
                exp_v = int(expected_counts.get(st, 0))
                obs_v = int(obs.get(st, 0))
                if exp_v != obs_v:
                    errors.append(
                        f"Tamper/mismatch in batch '{bid}' status '{st}': "
                        f"batch meta recorded {exp_v}, runs.jsonl has {obs_v}"
                    )

    # Verify plan coverage up to `up_to_round`
    missing_plan_cases = []
    under_covered_plan_cases = []
    for cid, prow in plan_by_id.items():
        prnd = int(prow.get("round", 1))
        if prnd > up_to_round:
            continue
        executed = runs_by_case.get(cid, [])
        if not executed:
            missing_plan_cases.append(cid)
            continue
        min_samples = int(prow.get("min_samples", 1))
        allowed_statuses = {"pass", "fail", "blocked"}
        if prow.get("allow_skip"):
            allowed_statuses.add("skip")
        valid_exec = [r for r in executed if r["status"] in allowed_statuses]
        if len(valid_exec) < min_samples:
            under_covered_plan_cases.append((cid, len(valid_exec), min_samples))

    if missing_plan_cases:
        errors.append(
            f"Missing {len(missing_plan_cases)} required plan cases for rounds <= {up_to_round}: "
            f"{missing_plan_cases[:15]}"
        )
    if under_covered_plan_cases:
        errors.append(
            f"{len(under_covered_plan_cases)} plan cases below min_samples: "
            f"{under_covered_plan_cases[:10]}"
        )

    # Verify SHA256SUMS if present
    sums_path = root / "SHA256SUMS"
    if sums_path.exists():
        for lineno, line in enumerate(sums_path.read_text(encoding="utf-8").splitlines(), 1):
            line = line.strip()
            if not line:
                continue
            parts = line.split(None, 1)
            if len(parts) != 2:
                errors.append(f"SHA256SUMS:{lineno}: malformed line")
                continue
            exp_hash, rel = parts
            target = root / rel.strip()
            if not target.exists():
                errors.append(f"SHA256SUMS:{lineno}: missing file {rel}")
            else:
                act_hash = sha256_file(target)
                if act_hash != exp_hash.lower():
                    errors.append(
                        f"SHA256SUMS:{lineno}: hash mismatch for {rel}: expected {exp_hash}, got {act_hash}"
                    )

    # Hard threshold checks (applied at full / relevant rounds)
    threshold_gaps = []
    if check_thresholds and up_to_round >= 8:
        if len(first_round_dedup_keys) < 100000:
            threshold_gaps.append(
                f"Total deduplicated scenarios {len(first_round_dedup_keys)} < 100000"
            )
        for d in FIVE_DOMAINS:
            cnt = len(domain_dedup[d])
            if cnt < 10000:
                threshold_gaps.append(f"Domain '{d}' deduplicated scenarios {cnt} < 10000")
        if len(real_controller_or_component_dedup) < 10000:
            threshold_gaps.append(
                f"Real controller/component deduplicated scenarios "
                f"{len(real_controller_or_component_dedup)} < 10000"
            )
        if len(state_switch_rounds) < 5000:
            threshold_gaps.append(f"State-switch rounds {len(state_switch_rounds)} < 5000")
        if len(browser_engine_rounds) < 1000:
            threshold_gaps.append(f"Real browser engine rounds {len(browser_engine_rounds)} < 1000")
        if len(numbered_60_seen) < 60:
            threshold_gaps.append(f"Numbered 60-case window matrix {len(numbered_60_seen)} < 60")
        # 60 min @ 30s intervals = >= 120 samples
        if len(stability_samples) < 120:
            threshold_gaps.append(
                f"60-min continuous browser stability samples {len(stability_samples)} < 120 (30s interval)"
            )
    if check_thresholds and up_to_round >= 9:
        for idx in range(1, 8):
            nc_id = f"NEG-{idx}"
            if "fail" not in neg_controls_seen.get(nc_id, set()):
                threshold_gaps.append(
                    f"Negative control {nc_id} has no recorded expected-RED ('fail') proof"
                )

    if threshold_gaps:
        errors.extend([f"THRESHOLD_UNMET: {g}" for g in threshold_gaps])

    # Material integrity vs Product outcome separation
    material_complete = len(errors) == 0
    candidate_failures = [
        cid
        for cid, rows in runs_by_case.items()
        if any(r["status"] == "fail" and r.get("phase", "candidate") == "candidate" for r in rows)
    ]
    report = {
        "root": str(root),
        "up_to_round": up_to_round,
        "material_complete": material_complete,
        "verdict": "COMPLETE" if material_complete else "PARTIAL_OR_INVALID",
        "product_has_recorded_candidate_failures": len(candidate_failures) > 0,
        "candidate_failure_cases": sorted(candidate_failures)[:50],
        "plan_case_count": len(plan_by_id),
        "total_run_rows": total_rows,
        "unique_run_ids": len(seen_run_ids),
        "status_counts": dict(status_counts),
        "round_counts": {str(k): dict(v) for k, v in sorted(round_counts.items())},
        "dedup_metrics": {
            "total_first_acceptance_dedup": len(first_round_dedup_keys),
            "by_domain": {d: len(domain_dedup[d]) for d in FIVE_DOMAINS},
            "real_controller_or_component": len(real_controller_or_component_dedup),
            "state_switch_rounds": len(state_switch_rounds),
            "real_browser_engine_rounds": len(browser_engine_rounds),
            "numbered_60_matrix": len(numbered_60_seen),
            "stability_30s_samples": len(stability_samples),
            "neg_controls_proved_red": sorted(
                k for k, v in neg_controls_seen.items() if "fail" in v
            ),
        },
        "errors": errors,
        "warnings": warnings,
        "limitations": [
            "Verifier checks ledger structural integrity, hash chains, batch-log parity, and plan/threshold completeness; it does not independently execute product code or guarantee hardware/OS behavior outside recorded logs.",
            "Semantic deduplication relies on runner-emitted semantic_key/input_hash/event_order/fault_point/start_state fields audited by code review and replay_case.py.",
        ],
    }
    return report, errors, warnings


def run_self_test() -> int:
    """Isolated tamper-detection self-test (never touches formal audit root)."""
    tmp = Path(tempfile.mkdtemp(prefix="haven-verify-selftest-"))
    try:
        base = tmp / "clean"
        (base / "evidence").mkdir(parents=True)
        log_file = base / "evidence" / "batch-self.log"
        log_file.write_text("self-test raw batch log\n", encoding="utf-8")
        log_sha = sha256_file(log_file)

        plan = [
            {"case_id": "SELF-1", "round": 1, "domain": "401_renew", "assertion_id": "A-1", "min_samples": 1},
            {"case_id": "SELF-2", "round": 1, "domain": "423_event_source", "assertion_id": "A-2", "min_samples": 1},
            {"case_id": "SELF-3", "round": 1, "domain": "session_switch_forms", "assertion_id": "A-3", "min_samples": 1, "allow_skip": True},
        ]
        (base / "plan.jsonl").write_text(
            "\n".join(json.dumps(r) for r in plan) + "\n", encoding="utf-8"
        )
        (base / "plan.sha256").write_text(
            f"{sha256_file(base / 'plan.jsonl')}  plan.jsonl\n", encoding="utf-8"
        )

        def mk_row(rid, cid, dom, status):
            return {
                "run_id": rid,
                "case_id": cid,
                "round": 1,
                "domain": dom,
                "commit": "0" * 40,
                "patch_hash": "none",
                "seed": 2026121801,
                "input_hash": f"in-{rid}",
                "event_order": "T0->T1->T2",
                "entrypoint": "self-test",
                "assertion_id": f"A-{cid}",
                "expected": "ok",
                "observed": status,
                "status": status,
                "duration_ms": 1.2,
                "batch_id": "batch-self",
                "evidence_ref": "evidence/batch-self.log",
                "evidence_sha256": log_sha,
            }

        runs = [
            mk_row("R-1", "SELF-1", "401_renew", "pass"),
            mk_row("R-2", "SELF-2", "423_event_source", "fail"),
            mk_row("R-3", "SELF-3", "session_switch_forms", "skip"),
        ]
        (base / "runs.jsonl").write_text(
            "\n".join(json.dumps(r) for r in runs) + "\n", encoding="utf-8"
        )
        (base / "evidence" / "batch-self.meta.json").write_text(
            json.dumps(
                {
                    "batch_id": "batch-self",
                    "log_path": "evidence/batch-self.log",
                    "log_sha256": log_sha,
                    "counts": {"pass": 1, "fail": 1, "error": 0, "skip": 1, "blocked": 0, "not_run": 0},
                }
            ),
            encoding="utf-8",
        )

        # 0. Clean baseline MUST pass material integrity (even with 1 real fail & 1 skip!).
        rep0, err0, _ = verify_root(base, up_to_round=1, check_thresholds=False)
        assert rep0["material_complete"] is True and not err0, f"Clean self-test failed: {err0}"
        assert rep0["product_has_recorded_candidate_failures"] is True

        # 1. Delete 1 record -> MUST fail
        c1 = tmp / "tamper-delete"
        shutil.copytree(base, c1)
        (c1 / "runs.jsonl").write_text(
            "\n".join(json.dumps(r) for r in runs[:-1]) + "\n", encoding="utf-8"
        )
        _, e1, _ = verify_root(c1, up_to_round=1, check_thresholds=False)
        assert e1, "Tamper #1 (delete record) was NOT rejected!"

        # 2. Duplicate 1 record -> MUST fail
        c2 = tmp / "tamper-dup"
        shutil.copytree(base, c2)
        (c2 / "runs.jsonl").write_text(
            "\n".join(json.dumps(r) for r in (runs + [runs[0]])) + "\n", encoding="utf-8"
        )
        _, e2, _ = verify_root(c2, up_to_round=1, check_thresholds=False)
        assert e2, "Tamper #2 (duplicate record) was NOT rejected!"

        # 3. Corrupt 1 hash -> MUST fail
        c3 = tmp / "tamper-hash"
        shutil.copytree(base, c3)
        (c3 / "evidence" / "batch-self.log").write_text("tampered content\n", encoding="utf-8")
        _, e3, _ = verify_root(c3, up_to_round=1, check_thresholds=False)
        assert e3, "Tamper #3 (corrupt hash) was NOT rejected!"

        # 4. Flip fail -> pass -> MUST fail
        c4 = tmp / "tamper-fail-to-pass"
        shutil.copytree(base, c4)
        mut4 = [dict(r) for r in runs]
        mut4[1]["status"] = "pass"
        (c4 / "runs.jsonl").write_text(
            "\n".join(json.dumps(r) for r in mut4) + "\n", encoding="utf-8"
        )
        _, e4, _ = verify_root(c4, up_to_round=1, check_thresholds=False)
        assert e4, "Tamper #4 (flip fail->pass) was NOT rejected!"

        # 5. Flip skip -> pass -> MUST fail
        c5 = tmp / "tamper-skip-to-pass"
        shutil.copytree(base, c5)
        mut5 = [dict(r) for r in runs]
        mut5[2]["status"] = "pass"
        (c5 / "runs.jsonl").write_text(
            "\n".join(json.dumps(r) for r in mut5) + "\n", encoding="utf-8"
        )
        _, e5, _ = verify_root(c5, up_to_round=1, check_thresholds=False)
        assert e5, "Tamper #5 (flip skip->pass) was NOT rejected!"

        print(
            json.dumps(
                {
                    "self_test": "PASS",
                    "clean_baseline_material_complete": True,
                    "clean_baseline_preserves_product_failure": True,
                    "tampers_rejected": {
                        "delete_record": e1[0],
                        "duplicate_record": e2[0],
                        "corrupt_hash": e3[0],
                        "flip_fail_to_pass": e4[0],
                        "flip_skip_to_pass": e5[0],
                    },
                },
                indent=2,
                ensure_ascii=False,
            )
        )
        return 0
    finally:
        shutil.rmtree(tmp, ignore_errors=True)


def main() -> int:
    parser = argparse.ArgumentParser(description="Verify Haven VM V2 evidence ledger.")
    parser.add_argument("--root", default=".", help="Audit root directory")
    parser.add_argument("--up-to-round", type=int, default=10, help="Stage check round ceiling")
    parser.add_argument("--stage", action="store_true", help="Skip final Round 8/9 hard thresholds if up_to_round < 8")
    parser.add_argument("--self-test", action="store_true", help="Run isolated tamper-rejection self-test")
    parser.add_argument("--out", help="Optional JSON report path")
    args = parser.parse_args()

    if args.self_test:
        return run_self_test()

    root = Path(args.root).resolve()
    report, errors, _ = verify_root(
        root,
        up_to_round=args.up_to_round,
        check_thresholds=(not args.stage or args.up_to_round >= 8),
    )
    rendered = json.dumps(report, indent=2, ensure_ascii=False)
    if args.out:
        out_path = Path(args.out)
        out_path.parent.mkdir(parents=True, exist_ok=True)
        out_path.write_text(rendered + "\n", encoding="utf-8")
    print(rendered)
    return 0 if not errors else 1


if __name__ == "__main__":
    sys.exit(main())
