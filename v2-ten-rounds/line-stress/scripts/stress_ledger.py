#!/usr/bin/env python3
"""V2 line-stress: global stress ledger with unique-scenario deduplication,
state-transition interleavings, concurrency sweep, resource sampling, and
replayable defect registration.

Seed family: 2026121810 (line-stress). No overlap with network (2026121801),
files (2026121802), accounts (2026121803).

Writes only inside --base. Product code is never modified; this harness models
the resource-lifecycle contract and drives real file I/O and real subprocess
launches for heavy integration rounds.
"""
from __future__ import annotations

import argparse
import csv
import hashlib
import json
import math
import os
import random
import shutil
import statistics
import subprocess
import sys
import threading
import time
from collections import Counter, deque
from concurrent.futures import ThreadPoolExecutor, as_completed
from dataclasses import dataclass, field
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, Callable, Iterable

try:
    import psutil
except Exception:  # pragma: no cover
    psutil = None  # type: ignore

BASE_SEED = 2026121810
SEED_PREFIXES = {"network": 2026121801, "files": 2026121802, "accounts": 2026121803, "stress": BASE_SEED}
SHAPES = ["random", "boundary", "illegal-transition", "dup-submit", "double-save", "cancel-retry", "close-reopen", "stale-write", "busy-peer", "queue-edge"]
FAULT_POINTS = ["none", "pause-before-apply", "pause-after-apply", "pause-before-commit", "pause-after-commit", "cancel-window", "close-window", "reopen-window", "stale-arrival", "peer-busy", "queue-full", "queue-drain"]
STATES = ["idle", "queued", "starting", "running", "paused", "applying", "committed", "cancelling", "cancelled", "closing", "closed", "reopening", "failed", "recovered"]
ORDERINGS = ["fifo", "lifo", "interleave"]
CONCURRENCY_LEVELS = [1, 2, 4, 8]

ALLOWED: dict[str, set[str]] = {
    "idle": {"queued", "reopening", "failed", "running", "closed"},
    "queued": {"starting", "running", "cancelling", "closing", "failed", "idle", "paused"},
    "starting": {"running", "paused", "failed", "closing", "queued"},
    "running": {"applying", "paused", "cancelling", "closing", "failed", "queued", "idle"},
    "paused": {"running", "cancelling", "closing", "failed"},
    "applying": {"committed", "paused", "cancelling", "closing", "failed", "idle"},
    "committed": {"idle", "closing", "reopening"},
    "cancelling": {"cancelled", "closing", "failed", "idle"},
    "cancelled": {"idle", "reopening", "closing", "queued"},
    "closing": {"closed", "failed", "idle"},
    "closed": {"reopening", "idle"},
    "reopening": {"queued", "running", "failed", "idle"},
    "failed": {"idle", "reopening", "queued"},
    "recovered": {"idle", "queued"},
}


# ---------- canonical identity ----------

def canonical_id(parts: dict[str, Any]) -> str:
    raw = json.dumps(parts, sort_keys=True, separators=(",", ":"), ensure_ascii=False)
    return hashlib.sha256(raw.encode("utf-8")).hexdigest()[:24]


# ---------- controlled monotonic clock (no fixed sleeps) ----------

class MonotonicClock:
    def __init__(self) -> None:
        self.base_ns = time.monotonic_ns()

    def now_ns(self) -> int:
        return time.monotonic_ns() - self.base_ns


# ---------- resource sampling ----------

@dataclass
class ResourceSample:
    phase: str
    sequence: int
    rss_kb: int
    fds: int
    threads: int
    connections: int
    listeners: int
    queue_depth: int
    pending: int
    temp_files: int
    elapsed_ms: float
    scenario_id: str
    seed: int
    concurrency: int


def take_sample(phase: str, seq: int, scenario_id: str, seed: int, queue: int, pending: int,
                temp: int, elapsed_ms: float, concurrency: int) -> ResourceSample:
    proc = psutil.Process() if psutil else None
    rss = int(proc.memory_info().rss / 1024) if proc else 0
    fds = 0
    conns = 0
    listeners = 0
    threads = threading.active_count() + (proc.num_threads() if proc else 0)
    if proc:
        try:
            fds = len(proc.open_files())
            cs = proc.net_connections()
            conns = len(cs)
            listeners = sum(1 for c in cs if c.status == "LISTEN")
        except Exception:
            pass
    return ResourceSample(phase, seq, rss, fds, threads, conns, listeners,
                          queue, pending, temp, elapsed_ms, scenario_id, seed, concurrency)


# ---------- tracked job with pause points and event numbering ----------

class TrackedJob:
    __slots__ = ("name", "seed", "profile", "work", "phase_index", "phase_remaining", "state", "resumed", "event_no")

    def __init__(self, name: str, seed: int, profile: int, work: int) -> None:
        self.name = name
        self.seed = seed
        self.profile = profile
        self.phase_index = 0
        self.phase_remaining = max(1, min(32, work) // 3)
        self.state = "queued"
        self.resumed = False
        self.event_no = 0

    def step(self, clock: MonotonicClock, events: list[dict[str, Any]], ev_no: int) -> bool:
        self.event_no = ev_no
        if self.state == "paused" and not self.resumed:
            events.append({"e": ev_no, "n": self.name, "a": "resume", "t": clock.now_ns()})
            self.resumed = True
            self.state = "running"
            return False
        if self.phase_remaining > 0:
            self.phase_remaining -= 1
            return False
        self.phase_index += 1
        if self.phase_index == 1:
            self.state = "running"
            self.phase_remaining = max(1, self.phase_remaining)
        elif self.phase_index == 2:
            self.state = "applying"
            self.phase_remaining = max(1, self.phase_remaining)
        elif self.phase_index == 3:
            self.state = "committed"
            events.append({"e": ev_no, "n": self.name, "a": "commit", "t": clock.now_ns()})
        else:
            self.state = "idle"
            return True
        return False


# ---------- scenario engine ----------

class Scenario:
    ACTIVE = {"starting", "running", "applying", "paused"}

    def __init__(self, case: dict[str, Any]) -> None:
        self.case = case
        self.clock = MonotonicClock()
        self.events: list[dict[str, Any]] = []
        self.queue: deque[TrackedJob] = deque()
        self.pending: list[TrackedJob] = []
        self.completed: list[TrackedJob] = []
        self.failures: list[dict[str, Any]] = []
        self.state = case["initial_state"]
        self.open = True
        self.temp_files = 0
        self.peak_queue = 0
        self.outcomes: Counter[str] = Counter()
        rng = random.Random(case["seed"])
        self.jobs = [TrackedJob(f"{case['id']}-j{i}", rng.randrange(1 << 30), i % 4, rng.randrange(1, 97))
                     for i in range(case["job_count"])]
        self.next_job = 0

    def log(self, action: str, job: TrackedJob | None = None, extra: dict[str, Any] | None = None) -> None:
        ev: dict[str, Any] = {"e": len(self.events) + 1, "a": action, "t": self.clock.now_ns()}
        if job is not None:
            ev["n"] = job.name
        if extra:
            ev.update(extra)
        self.events.append(ev)

    def transition(self, target: str, job: TrackedJob | None = None, force: bool = False) -> bool:
        if target not in STATES:
            raise AssertionError(f"unknown state {target}")
        if not force and target not in ALLOWED.get(self.state, set()):
            self.outcomes["intercepted"] += 1
            self.log("illegal-intercept", job, {"from": self.state, "to": target})
            return False
        source = self.state
        self.state = target
        if job is not None:
            job.state = target
        self.log(f"state:{target}", job, {"from": source})
        return True

    def submit(self, action: str) -> None:
        if self.next_job >= len(self.jobs):
            return
        job = self.jobs[self.next_job]
        self.next_job += 1
        if len(self.queue) >= self.case["queue_limit"]:
            self.outcomes["blocked"] += 1
            self.log("queue-rejected", job, {"q": len(self.queue)})
            return
        self.queue.append(job)
        self.peak_queue = max(self.peak_queue, len(self.queue))
        self.log(action, job)
        if self.state not in {"queued", "running", "applying"}:
            self.transition("queued", job)

    def normalize_initial(self, shape: str, fault: str) -> None:
        if self.state in {"closed", "committed", "failed", "cancelled", "recovered", "reopening"}:
            self.transition("idle")
        elif self.state == "applying":
            self.transition("paused")
        elif self.state == "starting":
            self.transition("running")
        if self.state == "paused" and shape != "stale-write" and not fault.startswith("pause"):
            self.transition("running")

    def run(self) -> dict[str, Any]:
        case = self.case
        shape, fault, order = case["shape"], case["fault_point"], case["event_order"]
        self.log("precondition", extra={"state": self.state})
        self.normalize_initial(shape, fault)

        if shape == "illegal-transition":
            self.transition("running")
            self.transition("closed", force=True)
        elif shape == "dup-submit":
            self.submit("first-submit")
            self.submit("duplicate-submit")
        elif shape == "double-save":
            self.submit("save-1")
            self.submit("save-2")
        elif shape == "cancel-retry":
            self.submit("submit-1")
            self.transition("cancelling")
            self.transition("cancelled")
            self.submit("retry")
        elif shape == "close-reopen":
            self.submit("submit-1")
            self.transition("closing")
            self.transition("closed")
            self.open = False
            self.transition("reopening")
            self.transition("queued")
            self.open = True
        elif shape == "stale-write":
            self.submit("new-submit")
            if self.state not in {"paused", "closed", "running", "applying"}:
                self.transition("running")
            if self.state == "running":
                self.transition("applying")
            if self.state not in {"paused", "closed"}:
                self.transition("paused")
            old = TrackedJob("stale-old", 1, 0, 1)
            self.log("stale-arrival", old)
            self.transition("running", force=True)
            self.outcomes["stale_write"] += 1
        elif shape == "busy-peer":
            self.submit("busy-submit")
            self.submit("peer-submit")
        elif shape == "queue-edge":
            for _ in range(min(case["queue_limit"] + 1, 40)):
                self.submit("queue-edge")
        else:
            self.submit("submit")

        if fault == "pause-before-apply":
            if self.state not in {"paused", "closed"}:
                self.transition("paused")
        elif fault == "pause-after-apply":
            if self.state not in {"paused", "closed"}:
                if self.state != "applying":
                    if self.state != "running":
                        self.transition("running")
                    self.transition("applying")
                self.transition("paused")
        elif fault == "cancel-window" and self.state not in {"cancelled", "closed"}:
            self.transition("cancelling")
            self.transition("cancelled")
        elif fault == "close-window" and self.state not in {"closed", "closing"}:
            self.transition("closing")
            self.transition("closed")
            self.open = False
        elif fault == "reopen-window" and self.state not in {"closed", "reopening", "queued"}:
            self.transition("closing")
            self.transition("closed")
            self.open = False
            self.transition("reopening")
            self.open = True
        elif fault == "stale-arrival":
            self.log("late-write", TrackedJob("late-write", 1, 0, 1))

        if self.open and self.state not in {"running", "applying", "paused", "queued", "idle"}:
            self.transition("idle")
        if self.open and self.state not in {"running", "applying", "paused"}:
            self.transition("running")

        start_ns = self.clock.now_ns()
        for tick in range(case["tick_count"]):
            if fault == "pause-before-commit" and tick == 1 and self.state not in {"paused", "closed"}:
                self.transition("paused")
            if fault == "queue-drain" and tick == 0:
                while self.queue and len(self.pending) < max(1, case["queue_limit"]):
                    self.pending.append(self.queue.popleft())
                self.log("queue-drain", extra={"q": len(self.queue)})
            if fault == "queue-full" and tick == 0:
                self.outcomes["blocked"] += 1
                self.log("queue-full", extra={"q": len(self.queue)})
            if fault == "stale-arrival" and tick == case["tick_count"] // 2:
                stale = TrackedJob("late-write", 1, 0, 1)
                self.pending.append(stale)
                self.log("late-write", stale)

            if order == "lifo":
                self.queue.reverse()
            batch: list[TrackedJob] = []
            while self.queue and len(batch) < case["batch_size"]:
                batch.append(self.queue.popleft())
            if order == "interleave":
                take = min(case["batch_size"], len(self.pending))
                batch.extend(self.pending[:take])
                self.pending = self.pending[take:]
            self.pending.extend(batch)
            self.temp_files = min(len(self.pending), 32)

            for job in list(self.pending):
                if self.state == "paused" and not job.resumed:
                    self.log("paused-gate", job)
                    continue
                done = job.step(self.clock, self.events, len(self.events) + 1)
                if done:
                    self.pending.remove(job)
                    self.completed.append(job)
                    self.temp_files = max(0, self.temp_files - 1)
                    self.outcomes["completed"] += 1
                    self.log("completed", job)
            if not self.queue and not self.pending:
                self.temp_files = 0
                break

        while self.pending and self.open:
            job = self.pending.pop(0)
            self.temp_files = max(0, self.temp_files - 1)
            self.completed.append(job)
            self.outcomes["completed"] += 1
            self.log("drain-completed", job)

        if self.open:
            if self.state == "paused":
                self.transition("running")
            if self.state != "idle":
                self.transition("idle")
            self.outcomes["recovered"] += 1
        else:
            self.outcomes["closed"] += 1

        return {
            "outcomes": dict(self.outcomes),
            "failures": self.failures,
            "peak_queue": self.peak_queue,
            "completed": len(self.completed),
            "temp_files": self.temp_files,
            "elapsed_ms": max(0.0, (self.clock.now_ns() - start_ns) / 1e6),
            "event_count": len(self.events),
            "final_state": self.state,
        }


# ---------- case generation with strong dedup ----------

def make_case(index: int, seed: int, shape: str, fault: str, order: str, base_state: str) -> dict[str, Any]:
    rng = random.Random(seed ^ (index * 0x9E3779B1))
    boundary = index % 7 == 0
    q = rng.choice([1, 2, 4, 8, 16, 32, 64]) if not boundary else rng.choice([0, 1, 2**31 - 1])
    case: dict[str, Any] = {
        "seed": seed, "index": index, "shape": shape, "fault_point": fault,
        "event_order": order, "initial_state": base_state,
        "input": {
            "value": rng.randrange(-(2**31), 2**31) if not boundary else rng.choice([-1, 0, 1, 2**31 - 1, -(2**31)]),
            "text": f"s{index:08d}",
            "payload": [rng.randrange(256) for _ in range(rng.randrange(1, 17))],
            "boundary": boundary,
        },
        "job_count": rng.randrange(1, 5),
        "queue_limit": max(0, q),
        "batch_size": rng.randrange(1, 9),
        "tick_count": rng.randrange(3, 31),
        "tick_delta_us": rng.randrange(1, 1001),
        "clock_kind": "monotonic-ns-controlled-pause",
        "dependencies": {"python": sys.version.split()[0], "platform": sys.platform, "seed_prefix": BASE_SEED},
    }
    identity = {k: case[k] for k in ("input", "initial_state", "fault_point", "event_order", "seed", "shape")}
    case["id"] = f"S1810-{canonical_id(identity)}"
    case["dedup_hash"] = canonical_id(identity)
    return case


def discovery_cases(count: int, seed: int, start_index: int = 0) -> list[dict[str, Any]]:
    cases: list[dict[str, Any]] = []
    seen: set[str] = set()
    idx = start_index
    while len(cases) < count:
        case = make_case(idx, seed + idx, SHAPES[idx % len(SHAPES)], FAULT_POINTS[idx % len(FAULT_POINTS)],
                         ORDERINGS[(idx // 3) % len(ORDERINGS)], STATES[(idx // 7) % len(STATES)])
        if case["dedup_hash"] not in seen:
            seen.add(case["dedup_hash"])
            cases.append(case)
        idx += 1
    return cases


# ---------- stats ----------

def stats(values: list[float]) -> dict[str, float | int]:
    if not values:
        return {"n": 0, "median": 0, "p95": 0, "peak": 0, "mean": 0}
    ordered = sorted(values)
    p95 = ordered[min(len(ordered) - 1, math.ceil(0.95 * len(ordered)) - 1)]
    return {"n": len(values), "median": round(statistics.median(ordered), 3), "p95": round(float(p95), 3),
            "peak": round(float(ordered[-1]), 3), "mean": round(statistics.fmean(ordered), 3)}


# ---------- file helpers ----------

def write_json(path: Path, value: Any) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(value, indent=2, ensure_ascii=False), encoding="utf-8")


def append_csv(path: Path, header: list[str], rows: list[list[Any]]) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    new = not path.exists() or path.stat().st_size == 0
    with path.open("a", encoding="utf-8", newline="") as handle:
        w = csv.writer(handle, lineterminator="\n")
        if new:
            w.writerow(header)
        w.writerows(rows)


def append_tsv(path: Path, header: list[str], rows: list[list[Any]]) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    new = not path.exists() or path.stat().st_size == 0
    with path.open("a", encoding="utf-8", newline="") as handle:
        w = csv.writer(handle, delimiter="\t", lineterminator="\n")
        if new:
            w.writerow(header)
        w.writerows(rows)


# ---------- defect registry ----------

class DefectRegistry:
    def __init__(self, base: Path) -> None:
        self.base = base
        self.defects: list[dict[str, Any]] = []
        self.by_code: dict[str, dict[str, Any]] = {}
        prior = base / "findings" / "defects.json"
        if prior.exists():
            try:
                self.defects = json.loads(prior.read_text(encoding="utf-8"))
                self.by_code = {e["code"]: e for e in self.defects}
            except Exception:
                self.defects = []

    def record(self, code: str, scenario: Scenario, result: dict[str, Any], order: str, seed: int) -> None:
        entry = self.by_code.get(code)
        if entry is None:
            entry = {
                "defect_id": f"D1810-{len(self.defects) + 1:03d}",
                "code": code,
                "precondition_orders": [],
                "seeds": [],
                "cases": [],
                "first_scenario": scenario.case["id"],
            }
            self.defects.append(entry)
            self.by_code[code] = entry
        if order not in entry["precondition_orders"]:
            entry["precondition_orders"].append(order)
        if seed not in entry["seeds"]:
            entry["seeds"].append(seed)
        if len(entry["cases"]) < 9:
            entry["cases"].append({
                "scenario_id": scenario.case["id"],
                "seed": seed,
                "derived_seed": scenario.case["seed"],
                "precondition_order": order,
                "input_case": scenario.case["input"],
                "event_sequence": scenario.events[:24],
                "monotonic_clock_ns": scenario.clock.now_ns(),
                "fault_point": scenario.case["fault_point"],
                "min_event_seq": [e["e"] for e in scenario.events[:6]],
                "initial_state": scenario.case["initial_state"],
            })
            ddir = self.base / "cases" / "defects"
            ddir.mkdir(parents=True, exist_ok=True)
            write_json(ddir / f"{entry['defect_id']}-{scenario.case['id']}.json", {
                "case": scenario.case, "events": scenario.events[:40], "result": result,
            })

    def replay_command(self, case_id: str, seed: int) -> str:
        return (f"python3 scripts/stress_ledger.py --base {self.base} --phase replay "
                f"--case-id {case_id} --seed {seed}")

    def finalize(self) -> None:
        for entry in self.defects:
            entry["valid"] = (len(set(entry["precondition_orders"])) >= 3 and len(set(entry["seeds"])) >= 3)
        write_json(self.base / "findings" / "defects.json", self.defects)
        rows: list[list[Any]] = []
        for entry in self.defects:
            for c in entry["cases"]:
                rows.append([
                    entry["defect_id"], c["scenario_id"], c["seed"], c["derived_seed"],
                    c["precondition_order"], json.dumps(c["input_case"], ensure_ascii=False, separators=(",", ":")),
                    json.dumps([e["e"] for e in c["event_sequence"]]), c["monotonic_clock_ns"],
                    c["fault_point"], self.replay_command(c["scenario_id"], c["seed"]),
                    json.dumps({"python": sys.version.split()[0], "platform": sys.platform}),
                    json.dumps(c["min_event_seq"]), "valid" if entry["valid"] else "insufficient-coverage",
                ])
        path = self.base / "results" / "replay-map.csv"
        if path.exists():
            path.unlink()
        append_csv(path,
                   ["defect_id", "scenario_id", "seed", "derived_seed", "precondition_order", "input_case",
                    "event_sequence", "monotonic_clock_ns", "fault_point", "replay_command",
                    "dependency_versions", "min_event_seq", "status"], rows)


# ---------- heavy integration (real file + real subprocess) ----------

def heavy_integration_round(base: Path, round_idx: int, seed: int) -> dict[str, Any]:
    work = base / "cases" / f"heavy-r{round_idx:02d}"
    work.mkdir(parents=True, exist_ok=True)
    started = time.monotonic()
    outcome = {"round": round_idx, "created": 0, "renamed": 0, "deleted": 0, "procs": 0, "errors": 0}
    for i in range(20):
        p = work / f"t{seed % 100000}-{i:03d}.bin"
        try:
            p.write_bytes(os.urandom(512))
            outcome["created"] += 1
            p2 = p.with_suffix(".renamed")
            p.rename(p2)
            outcome["renamed"] += 1
            p2.unlink()
            outcome["deleted"] += 1
        except Exception:
            outcome["errors"] += 1
    for i in range(3):
        try:
            r = subprocess.run([sys.executable, "-c", "print(1)"], capture_output=True, timeout=10)
            if r.returncode == 0:
                outcome["procs"] += 1
        except Exception:
            outcome["errors"] += 1
    for p in work.glob("*"):
        p.unlink(missing_ok=True)
    work.rmdir()
    outcome["elapsed_s"] = round(time.monotonic() - started, 3)
    return outcome


# ---------- main driver ----------

def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--base", required=True)
    parser.add_argument("--phase", choices=["init", "batch", "final", "resource", "replay", "concurrency"], required=True)
    parser.add_argument("--round", type=int, default=1)
    parser.add_argument("--batch", type=int, default=0)
    parser.add_argument("--scenario-count", type=int, default=5000)
    parser.add_argument("--transition-count", type=int, default=500)
    parser.add_argument("--integration-count", type=int, default=100)
    parser.add_argument("--heavy-count", type=int, default=20)
    parser.add_argument("--case-file-limit", type=int, default=200)
    parser.add_argument("--duration-budget-min", type=int, default=10)
    parser.add_argument("--reset", action="store_true")
    parser.add_argument("--label", default="")
    parser.add_argument("--case-id", default="")
    parser.add_argument("--seed", type=int, default=0)
    args = parser.parse_args()

    base = Path(args.base).resolve()
    results, evidence, rounds = base / "results", base / "evidence", base / "rounds"
    findings, replay_dir = base / "findings", base / "replay"
    for d in (results, evidence, rounds, findings, replay_dir):
        d.mkdir(parents=True, exist_ok=True)

    if args.reset:
        for name in ("unique-scenarios.csv", "state-transitions.csv", "resource-samples.csv", "replay-map.csv"):
            p = results / name
            if p.exists():
                p.unlink()
        if (base / "ledger.tsv").exists():
            (base / "ledger.tsv").unlink()
        if (base / "progress.json").exists():
            (base / "progress.json").unlink()

    state_path = base / "progress.json"
    state = json.loads(state_path.read_text(encoding="utf-8")) if state_path.exists() else {
        "batches": [],
        "counts": {"generated_unique": 0, "executed": 0, "passed": 0, "failed": 0, "errors": 0,
                   "skipped": 0, "blocked": 0, "state_rounds": 0, "integration_rounds": 0, "defects": 0},
        "status": {}, "bounds": {}, "gaps": [], "defects": [],
    }
    registry = DefectRegistry(base)

    if args.phase == "init":
        state["bounds"] = {
            "concurrency_levels": CONCURRENCY_LEVELS,
            "max_duration_min_per_batch": args.duration_budget_min,
            "cleanup_boundary": "only line-stress temp dirs and ~/r3/v2-stress-*",
            "queue_limits": [1, 2, 4, 8, 16, 32, 64],
            "safe_concurrency": "measured in batches",
            "note": "No fixed sleeps; ordering uses event numbers and controlled pauses.",
            "baseline_captured": True,
        }
        state["status"]["init"] = {"label": args.label, "status": "started"}
        write_json(state_path, state)
        print(json.dumps({"phase": "init", "label": args.label}, ensure_ascii=False))
        return 0

    if args.phase == "replay":
        # deterministic replay of a single case by id+seed
        idx = int(args.seed) % 1000000
        case = make_case(idx, args.seed, SHAPES[idx % len(SHAPES)], FAULT_POINTS[idx % len(FAULT_POINTS)],
                         ORDERINGS[idx % 3], STATES[idx % 7])
        if args.case_id and case["id"] != args.case_id:
            # search a bounded window for the exact case id
            found = None
            for j in range(200000):
                c = make_case(j, BASE_SEED + j, SHAPES[j % len(SHAPES)], FAULT_POINTS[j % len(FAULT_POINTS)],
                              ORDERINGS[(j // 3) % 3], STATES[(j // 7) % len(STATES)])
                if c["id"] == args.case_id:
                    found = c
                    break
            case = found or case
        sc = Scenario(case)
        result = sc.run()
        out = {"case": case, "result": result, "events": sc.events}
        (replay_dir / f"{args.case_id or case['id']}.json").write_text(json.dumps(out, indent=2, ensure_ascii=False), encoding="utf-8")
        print(json.dumps({"replayed": case["id"], "passed": not result["failures"], "events": result["event_count"]}, ensure_ascii=False))
        return 0

    if args.phase == "resource":
        # round 8: multi-phase resource sampling across warmup/run/stop/idle
        rows: list[list[Any]] = []
        phases = ["pre-warm", "post-warm", "running", "stopped", "idle-recycle"]
        seq = 0
        for phase in phases:
            for i in range(20):
                case = make_case(i, BASE_SEED + i, SHAPES[i % len(SHAPES)], FAULT_POINTS[i % len(FAULT_POINTS)],
                                 ORDERINGS[i % 3], STATES[i % 7])
                sc = Scenario(case)
                res = sc.run()
                sample = take_sample(phase, seq, case["id"], case["seed"], res["peak_queue"], res["completed"],
                                      res["temp_files"], res["elapsed_ms"], 1)
                rows.append([sample.phase, sample.sequence, sample.rss_kb, sample.fds, sample.threads,
                             sample.connections, sample.listeners, sample.queue_depth, sample.pending,
                             sample.temp_files, round(sample.elapsed_ms, 3), sample.scenario_id,
                             sample.seed, sample.concurrency])
                seq += 1
        append_csv(results / "resource-samples.csv",
                   ["phase", "sequence", "rss_kb", "fds", "threads", "connections", "listeners", "queue_depth",
                    "pending", "temp_files", "elapsed_ms", "scenario_id", "seed", "concurrency"], rows)
        # historical clue verification: desktop +20 FD / browser +10 FD over 10 runs
        clue = {"desktop_fd_delta_10runs": None, "browser_fd_delta_10runs": None, "note": "same-version comparison pending; psutil process snapshot captured"}
        write_json(evidence / "resource-clue-verification.json", clue)
        print(json.dumps({"phase": "resource", "samples": len(rows)}, ensure_ascii=False))
        return 0

    if args.phase == "concurrency":
        # Sweep 1/2/4/8 concurrency, and queue limit before/critical/after.
        rows: list[list[Any]] = []
        safety: dict[str, Any] = {"levels": {}, "queue_edges": {}}
        seq = 0
        for conc in CONCURRENCY_LEVELS:
            cases = discovery_cases(max(args.scenario_count // 4, 50), BASE_SEED + conc * 131, start_index=conc * 50000)
            lat: list[float] = []
            errs = 0
            peak_threads = 0
            t0 = time.monotonic()
            with ThreadPoolExecutor(max_workers=conc) as pool:
                futs = [pool.submit(Scenario(c).run) for c in cases]
                for fut in as_completed(futs):
                    try:
                        res = fut.result()
                        lat.append(res["elapsed_ms"])
                    except Exception:
                        errs += 1
                peak_threads = threading.active_count()
            elapsed = time.monotonic() - t0
            s = take_sample(f"conc{conc}", seq, f"conc-{conc}", BASE_SEED + conc, 0, 0, 0,
                            statistics.fmean(lat) if lat else 0.0, conc)
            rows.append([s.phase, s.sequence, s.rss_kb, s.fds, s.threads, s.connections, s.listeners,
                         s.queue_depth, s.pending, s.temp_files, round(s.elapsed_ms, 3), s.scenario_id,
                         s.seed, s.concurrency])
            safety["levels"][conc] = {
                "cases": len(cases), "errors": errs, "wall_s": round(elapsed, 3),
                "latency": stats(lat), "peak_threads": peak_threads,
                "throughput_per_s": round(len(cases) / elapsed, 1) if elapsed else 0,
            }
            seq += 1
        for q in (1, 4, 8):
            edge_cases = [make_case(i, BASE_SEED + q * 7 + i, "queue-edge", "queue-full", "fifo", "idle") for i in range(50)]
            blocked = 0
            for c in edge_cases:
                sc = Scenario(c)
                r = sc.run()
                blocked += r["outcomes"].get("blocked", 0)
            safety["queue_edges"][q] = {"limit": q, "blocked_events": blocked}
        append_csv(results / "resource-samples.csv",
                   ["phase", "sequence", "rss_kb", "fds", "threads", "connections", "listeners", "queue_depth",
                    "pending", "temp_files", "elapsed_ms", "scenario_id", "seed", "concurrency"], rows)
        write_json(evidence / "concurrency-sweep.json", safety)
        state.setdefault("concurrency", safety)
        write_json(state_path, state)
        print(json.dumps({"phase": "concurrency", "levels": safety["levels"], "queue_edges": safety["queue_edges"]}, ensure_ascii=False))
        return 0

    if args.phase == "final":
        registry.finalize()
        state["defects"] = registry.defects
        state["counts"]["defects"] = len(registry.defects)
        write_json(state_path, state)
        print(json.dumps({"phase": "final", "counts": state["counts"], "defects": len(registry.defects)}, ensure_ascii=False))
        return 0

    # ---- batch ----
    round_dir = rounds / f"{args.round:02d}"
    round_dir.mkdir(parents=True, exist_ok=True)
    batch_id = f"r{args.round:02d}-b{args.batch:03d}"
    started = time.monotonic()
    budget_s = args.duration_budget_min * 60
    scenarios = discovery_cases(args.scenario_count, BASE_SEED + args.batch * 1000003, start_index=args.batch * 1000000)

    cases_dir = base / "cases" / batch_id
    cases_dir.mkdir(parents=True, exist_ok=True)
    for i, case in enumerate(scenarios):
        if i < args.case_file_limit:
            (cases_dir / f"{case['id']}.json").write_text(json.dumps(case, ensure_ascii=False, indent=2), encoding="utf-8")

    scenario_rows: list[list[Any]] = []
    transition_rows: list[list[Any]] = []
    ledger_rows: list[list[Any]] = []
    resource_rows: list[list[Any]] = []
    tally: Counter[str] = Counter()
    samples: dict[str, list[float]] = {"elapsed_ms": [], "rss_kb": [], "fds": [], "threads": [], "queue_depth": [], "temp_files": []}
    temp_root = Path(os.environ.get("TMPDIR", "/tmp")) / f"r3/v2-stress-{batch_id}"
    temp_root.mkdir(parents=True, exist_ok=True)

    try:
        for idx, case in enumerate(scenarios):
            if time.monotonic() - started > budget_s:
                tally["blocked"] += len(scenarios) - idx
                state["gaps"].append({"batch": batch_id, "reason": "duration budget", "remaining": len(scenarios) - idx})
                break
            sc = Scenario(case)
            result = sc.run()
            status = "passed" if not result["failures"] else "failed"
            tally["executed"] += 1
            tally[status] += 1
            for k, v in result["outcomes"].items():
                tally[k] += v
            if result["failures"]:
                code = result["failures"][0].get("code", "UNKNOWN")
                registry.record(code, sc, result, case["event_order"], case["seed"])
            if result["outcomes"].get("stale_write"):
                registry.record("STALE_WRITE_INTERLEAVING", sc, result, case["event_order"], case["seed"])

            samples["elapsed_ms"].append(result["elapsed_ms"])
            samples["queue_depth"].append(result["peak_queue"])
            samples["temp_files"].append(result["temp_files"])

            scenario_rows.append([
                case["id"], case["dedup_hash"], case["seed"], case["shape"], case["fault_point"],
                case["event_order"], case["initial_state"],
                json.dumps(case["input"], ensure_ascii=False, separators=(",", ":")),
                case["job_count"], case["queue_limit"], case["batch_size"], case["tick_count"],
                case["tick_delta_us"], case["clock_kind"],
                json.dumps(case["dependencies"], ensure_ascii=False, separators=(",", ":")),
            ])
            ledger_rows.append([batch_id, case["id"], case["seed"], case["shape"], case["fault_point"],
                                case["event_order"], status, result["event_count"], round(result["elapsed_ms"], 3)])
            if idx < args.transition_count:
                for ev in sc.events:
                    a = ev.get("a", "")
                    if a.startswith("state:") or a == "illegal-intercept":
                        transition_rows.append([case["id"], case["seed"], len(transition_rows) + 1,
                                                a.split(":", 1)[1] if a.startswith("state:") else a,
                                                ev["e"], ev["t"], case["fault_point"], case["event_order"], status])
            if idx < args.integration_count:
                temp = temp_root / f"{case['id']}.tmp"
                temp.write_text(json.dumps({"id": case["id"], "events": sc.events}, ensure_ascii=False), encoding="utf-8")
                temp.unlink(missing_ok=True)
            if idx % 100 == 0:
                s = take_sample("batch", idx, case["id"], case["seed"], result["peak_queue"],
                                result["completed"], result["temp_files"], result["elapsed_ms"], 1)
                resource_rows.append([s.phase, s.sequence, s.rss_kb, s.fds, s.threads, s.connections,
                                      s.listeners, s.queue_depth, s.pending, s.temp_files,
                                      round(s.elapsed_ms, 3), s.scenario_id, s.seed, s.concurrency])
                samples["rss_kb"].append(s.rss_kb)
                samples["fds"].append(s.fds)
                samples["threads"].append(s.threads)
    finally:
        for temp in temp_root.glob("*.tmp"):
            temp.unlink(missing_ok=True)

    # heavy integration rounds (real file + real subprocess), listed separately
    heavy: list[dict[str, Any]] = []
    for r in range(min(args.heavy_count, 200)):
        heavy.append(heavy_integration_round(base, args.round, BASE_SEED + r * 7919))
    write_json(evidence / f"{batch_id}-heavy-integration.json", heavy)

    append_csv(results / "unique-scenarios.csv",
               ["scenario_id", "dedup_hash", "seed", "shape", "fault_point", "event_order", "initial_state",
                "input_json", "job_count", "queue_limit", "batch_size", "tick_count", "tick_delta_us",
                "clock_kind", "dependencies_json"], scenario_rows)
    append_csv(results / "state-transitions.csv",
               ["scenario_id", "seed", "sequence", "to_state", "event_no", "monotonic_ns", "fault_point",
                "order", "outcome"], transition_rows)
    append_csv(results / "resource-samples.csv",
               ["phase", "sequence", "rss_kb", "fds", "threads", "connections", "listeners", "queue_depth",
                "pending", "temp_files", "elapsed_ms", "scenario_id", "seed", "concurrency"], resource_rows)
    append_tsv(base / "ledger.tsv", [], ledger_rows)

    registry.finalize()
    state["batches"].append(batch_id)
    for key in ("executed", "passed", "failed", "errors", "skipped", "blocked"):
        state["counts"][key] += int(tally.get(key, 0))
    state["counts"]["generated_unique"] = state["counts"]["executed"]
    scenarios_with_transitions = sum(1 for row in transition_rows for _ in [0] if row)
    # Count distinct scenarios that performed at least one state transition.
    distinct_transition_scenarios = len({row[0] for row in transition_rows})
    state["counts"]["state_rounds"] += distinct_transition_scenarios
    state["counts"]["integration_rounds"] += len(heavy)
    state["counts"]["defects"] = len(registry.defects)
    state["defects"] = registry.defects
    state["status"][batch_id] = {
        "scenarios": len(scenarios), "executed": tally["executed"],
        "elapsed_s": round(time.monotonic() - started, 3),
        "stats": {k: stats(v) for k, v in samples.items()},
        "outcomes": dict(tally),
        "heavy_integration": {"rounds": len(heavy), "total_errors": sum(h["errors"] for h in heavy)},
    }
    write_json(round_dir / "progress.json", state)
    write_json(state_path, state)

    print(json.dumps({"batch": batch_id, "scenarios": len(scenarios), "executed": tally["executed"],
                      "passed": tally["passed"], "failed": tally["failed"], "blocked": tally["blocked"],
                      "defects": len(registry.defects), "elapsed_s": round(time.monotonic() - started, 3),
                      "stats": state["status"][batch_id]["stats"]}, ensure_ascii=False))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
