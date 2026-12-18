#!/usr/bin/env python3
"""Strict allow-listed local case replayer for Haven VM V2 10-round audit.

Security & Integrity Rules:
- NEVER executes arbitrary shell text from logs or runs.jsonl.
- Loads the target run row strictly by --run-id from runs.jsonl / runs.index.json,
  dispatches ONLY to pre-registered local test drivers by domain/entrypoint,
  never modifies original runs.jsonl, and writes replay evidence under replay/.
- Supports --seed override for cross-seed verification.

Usage:
  python3 replay_case.py --root . --run-id <RUN_ID> [--seed <INT>]
"""
import argparse
import hashlib
import json
import os
import shutil
import subprocess
import sys
import time
from pathlib import Path

NODE_CANDIDATES = [
    shutil.which("node") or "",
    str(Path.home() / "AppData/Local/Programs/nodejs/node.exe"),
    r"C:\Program Files\nodejs\node.exe",
]


def find_node() -> str:
    for c in NODE_CANDIDATES:
        if c and Path(c).exists():
            return c
    raise RuntimeError("Node.js binary not found")


def collect_run_files(root: Path) -> list[Path]:
    files = []
    main = root / "runs.jsonl"
    if main.exists():
        files.append(main)
    idx = root / "runs.index.json"
    if idx.exists():
        data = json.loads(idx.read_text(encoding="utf-8"))
        for entry in data.get("shards", []):
            rel = entry.get("path") if isinstance(entry, dict) else entry
            p = (root / rel).resolve()
            if p.exists() and p not in files:
                files.append(p)
    return files


def find_run(root: Path, run_id: str) -> dict | None:
    for rf in collect_run_files(root):
        with rf.open("r", encoding="utf-8") as f:
            for line in f:
                line = line.strip()
                if not line or run_id not in line:
                    continue
                obj = json.loads(line)
                if str(obj.get("run_id")) == run_id:
                    return obj
    return None


def main() -> int:
    parser = argparse.ArgumentParser(description="Replay one recorded V2 run_id via allow-listed local driver.")
    parser.add_argument("--root", default=".", help="Audit root directory")
    parser.add_argument("--run-id", required=True, help="Exact run_id to replay")
    parser.add_argument("--seed", type=int, help="Optional override seed")
    args = parser.parse_args()

    root = Path(args.root).resolve()
    row = find_run(root, args.run_id)
    if row is None:
        print(json.dumps({"ok": False, "error": f"run_id not found: {args.run_id}"}))
        return 2

    node = find_node()
    seed = args.seed if args.seed is not None else int(row.get("seed", 2026121801))
    replay_dir = root / "replay"
    replay_dir.mkdir(parents=True, exist_ok=True)
    safe_id = "".join(ch if ch.isalnum() or ch in "-_" else "_" for ch in args.run_id)
    out_log = replay_dir / f"replay-{safe_id}-seed{seed}.log"
    out_runs = replay_dir / f"replay-{safe_id}-seed{seed}.jsonl"

    entrypoint = str(row.get("entrypoint", ""))
    case_id = str(row.get("case_id", ""))
    sub_id = str(row.get("sub_id", ""))
    phase = str(row.get("phase", "candidate"))
    only_arg = f"{case_id}:{sub_id}" if sub_id else case_id

    # Strict allow-list dispatch — NEVER eval arbitrary log text!
    cmd: list[str] | None = None
    if entrypoint == "cases/a1_controller_driver.mjs":
        wt = root / ("worktrees/pr19-orig" if phase == "before" else "worktrees/pr19-a1")
        cmd = [
            node,
            str(root / "cases/a1_controller_driver.mjs"),
            "--worktree", str(wt),
            "--phase", phase,
            "--round", str(row.get("round", 3)),
            "--batch", f"replay-{safe_id}",
            "--seed", str(seed),
            "--only", only_arg,
            "--out-log", str(out_log),
            "--out-runs", str(out_runs),
        ]
    elif entrypoint == "cases/v2_stress_100k.mjs":
        cmd = [
            node,
            str(root / "cases/v2_stress_100k.mjs"),
            "--root", str(root),
            "--replay-run-id", args.run_id,
            "--replay-domain", str(row.get("domain", "")),
            "--replay-semantic-key", str(row.get("semantic_key", "")),
            "--seed", str(seed),
            "--out-log", str(out_log),
            "--out-runs", str(out_runs),
        ]
    elif entrypoint == "cases/a2_profiles_driver.mjs":
        wt = root / ("worktrees/pr18-orig" if phase == "before" else "worktrees/pr18-a2")
        cmd = [
            node,
            str(root / "cases/a2_profiles_driver.mjs"),
            "--worktree", str(wt),
            "--phase", phase,
            "--batch", f"replay-{safe_id}",
            "--seed", str(seed),
            "--only", only_arg,
            "--out-log", str(out_log),
            "--out-runs", str(out_runs),
        ]
    elif entrypoint == "cases/v2_browser_driver.mjs":
        wt = root / ("worktrees/pr19-orig" if phase == "before" else "worktrees/pr19-a1")
        cmd = [
            node,
            str(root / "cases/v2_browser_driver.mjs"),
            "--worktree", str(wt),
            "--phase", phase,
            "--mode", "smoke",
            "--round", str(row.get("round", 5)),
            "--batch", f"replay-{safe_id}",
            "--seed", str(seed),
            "--out-log", str(out_log),
            "--out-runs", str(out_runs),
        ]
    elif entrypoint == "cases/v2_upload_a3_driver.mjs":
        cmd = [
            node,
            str(root / "cases/v2_upload_a3_driver.mjs"),
            "--worktree", str(root / "worktrees/pr18-a3"),
            "--batch", f"replay-{safe_id}",
            "--seed", str(seed),
            "--only", sub_id or case_id,
            "--out-log", str(out_log),
            "--out-runs", str(out_runs),
        ]
    elif entrypoint == "cases/v2_neg_controls.mjs":
        cmd = [
            node,
            str(root / "cases/v2_neg_controls.mjs"),
            "--root", str(root),
            "--only", only_arg,
            "--seed", str(seed),
            "--out-log", str(out_log),
            "--out-runs", str(out_runs),
        ]
    elif entrypoint == "python verify_evidence.py --self-test":
        cmd = [sys.executable, str(root / "verify_evidence.py"), "--self-test"]
    elif entrypoint == "node --test ui/src/account-lock.test.mjs":
        wt = root / ("worktrees/pr19-orig" if phase == "baseline" else "worktrees/pr19-a1")
        cmd = [node, "--test", str(wt / "ui/src/account-lock.test.mjs")]
    else:
        print(json.dumps({
            "ok": False,
            "run_id": args.run_id,
            "error": f"No allow-listed replay entrypoint registered for '{entrypoint}'",
        }, ensure_ascii=False))
        return 3

    t0 = time.monotonic()
    proc = subprocess.run(cmd, cwd=str(root), capture_output=True, text=True, encoding="utf-8", errors="replace")
    elapsed_ms = round((time.monotonic() - t0) * 1000.0, 2)

    if not out_log.exists():
        out_log.write_text((proc.stdout or "") + "\n" + (proc.stderr or ""), encoding="utf-8")

    replayed_status = "pass" if proc.returncode == 0 else "fail"
    if out_runs.exists():
        lines = [ln.strip() for ln in out_runs.read_text(encoding="utf-8").splitlines() if ln.strip()]
        if lines:
            try:
                replayed_status = json.loads(lines[-1]).get("status", replayed_status)
            except Exception:
                pass

    summary = {
        "ok": proc.returncode == 0,
        "run_id": args.run_id,
        "case_id": case_id,
        "sub_id": sub_id,
        "domain": row.get("domain"),
        "original_status": row.get("status"),
        "replayed_status": replayed_status,
        "matched_original": replayed_status == row.get("status"),
        "seed": seed,
        "exit_code": proc.returncode,
        "duration_ms": elapsed_ms,
        "replay_log": str(out_log.relative_to(root)).replace("\\", "/"),
        "replay_log_sha256": hashlib.sha256(out_log.read_bytes()).hexdigest(),
    }
    print(json.dumps(summary, indent=2, ensure_ascii=False))
    return 0 if proc.returncode == 0 else proc.returncode


if __name__ == "__main__":
    sys.exit(main())
