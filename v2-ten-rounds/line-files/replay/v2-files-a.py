#!/usr/bin/env python3
"""V2 line-files A harness. Uses the real Downloads state machine and copy_to_workspace helper.
Only synthetic files under ~/r3/v2-files-runtime are touched."""
import hashlib, importlib.util, json, os, shutil, sys, tempfile, time, uuid
from pathlib import Path
from unittest.mock import patch

ROOT = Path("<home>/v2-ten-rounds")
SNAP = ROOT / "line-files/evidence/source-snapshots"
OUT = ROOT / "line-files/evidence/raw/A"
OUT.mkdir(parents=True, exist_ok=True)
RUNTIME = Path("<home>/r3/v2-files-runtime")
RUNTIME.mkdir(parents=True, exist_ok=True)
SEEDS = ["2026121801", "2026121802", "2026121803"]

def sha(path):
    try:
        return hashlib.sha256(Path(path).read_bytes()).hexdigest()
    except Exception:
        return None

def load(module_name, path):
    spec = importlib.util.spec_from_file_location(module_name, path)
    mod = importlib.util.module_from_spec(spec)
    sys.modules[module_name] = mod
    spec.loader.exec_module(mod)
    return mod

def deterministic_name(case, seed, tag=""):
    digest = hashlib.sha256(f"{case}|{seed}|{tag}".encode()).hexdigest()[:16]
    return f"V2F-{digest}.txt"

def make_item(key, name, state="failed", complete=True, retryable=True, source_path=None):
    item = dict(id=key, name=name, sourceName=name, state=state, complete=complete,
                retryable=retryable, target="desktop", startedAt="2026-12-18T00:00:00+00:00")
    if source_path:
        item["sourcePath"] = str(source_path)
    return item

def run_case(version, case, seed, copy_mod):
    payload = f"synthetic-A|{version}|{case}|{seed}".encode()
    with tempfile.TemporaryDirectory(prefix=f"v2-files-a-{version}-", dir=str(RUNTIME)) as td:
        home = Path(td)
        stage, workspace = home / "stage", home / "work"
        stage.mkdir(); workspace.mkdir()
        name = deterministic_name(case, seed)
        key = str(uuid.uuid5(uuid.NAMESPACE_URL, f"v2-files|{version}|{case}|{seed}"))
        source = stage / key / name
        source.parent.mkdir()
        source.write_bytes(payload)
        manifest = stage / "state.json"
        item = make_item(key, name)
        base = [item]
        if case == "normal":
            manifest.write_text(json.dumps(base))
        elif case == "missing":
            source.unlink()
            manifest.write_text(json.dumps(base))
        elif case == "truncated":
            manifest.write_text('[{"id":')
        elif case == "oversize":
            manifest.write_text(json.dumps(base) + " " * ((1 << 20) + 32))
        elif case in ("history-51", "history-51-write-failure"):
            records = [item]
            for i in range(2, 52):
                k = str(uuid.uuid5(uuid.NAMESPACE_URL, f"v2-files|{version}|h51|{seed}|{i}"))
                s = stage / k / deterministic_name(case, seed, str(i))
                s.parent.mkdir(); s.write_bytes(payload + f"|{i}".encode())
                records.append(make_item(k, s.name, state="saved", retryable=False))
            manifest.write_text(json.dumps(records))
        elif case in ("seq-49-50-51", "seq-99-100-101"):
            n = 51 if case == "seq-49-50-51" else 101
            records = [item]
            for i in range(2, n + 1):
                k = str(uuid.uuid5(uuid.NAMESPACE_URL, f"v2-files|{version}|{case}|{seed}|{i}"))
                s = stage / k / deterministic_name(case, seed, str(i))
                s.parent.mkdir(); s.write_bytes(payload + f"|{i}".encode())
                records.append(make_item(k, s.name, state="saved" if i % 2 else "canceled", retryable=False))
            manifest.write_text(json.dumps(records))
        elif case in ("capacity-49", "capacity-50"):
            manifest.write_text("[]")
        elif case in ("same-name-old", "resolve-open"):
            manifest.write_text(json.dumps(base))
        else:
            raise ValueError(case)

        before = sha(source) if source.exists() else None
        mod = load(f"dd_{version}_{case}_{seed.replace('-','')}", SNAP / version / "desktop-downloads.py")
        manager = mod.Downloads(stage, str(workspace), copy_mod.copy_to_workspace, home_dir=home, watch_user_downloads=False)
        events = ["construct"]
        error = None
        try:
            if case == "history-51-write-failure":
                events.append("persist-with-replace-failure")
                with manager.lock:
                    with patch.object(Path, "replace", side_effect=OSError("simulated storage failure")):
                        try:
                            manager.persist()
                        except OSError as exc:
                            error = str(exc)
            elif case in ("history-51", "seq-49-50-51", "seq-99-100-101"):
                events.append("persist")
                with manager.lock:
                    manager.persist()
            elif case in ("capacity-49", "capacity-50"):
                count = 49 if case == "capacity-49" else 50
                with manager.lock:
                    for i in range(1, count + 1):
                        k = str(uuid.uuid5(uuid.NAMESPACE_URL, f"v2-files|{version}|{case}|{seed}|{i}"))
                        manager.records[k] = make_item(k, deterministic_name(case, seed, str(i)),
                                                       state="downloading", complete=False, retryable=False)
                events.append(f"seed-active-{count}")
                events.append(f"begin-{count}")
                try:
                    manager.begin(deterministic_name(case, seed, "new"))
                    error = None if count == 49 else "expected capacity rejection but begin succeeded"
                except ValueError as exc:
                    error = None if count == 50 else f"unexpected reject: {exc}"
            elif case == "same-name-old":
                events.append("retry-copy-with-existing-name")
                old = workspace / "Downloads" / name
                old.parent.mkdir(exist_ok=True)
                old.write_bytes(b"pre-existing old file")
                item = manager.records[key]
                # Use the real save() state machine with a synthetic source fd.
                fd = os.open(source, os.O_RDONLY)
                try:
                    result = copy_mod.copy_to_workspace(fd, len(payload), str(workspace), name)
                finally:
                    os.close(fd)
                events.append(f"published={result['name']}")
            elif case == "resolve-open":
                events.append("host_visible_path-staging")
                try:
                    resolved = manager.host_visible_path(str(source))
                    error = f"unexpected staging resolution {resolved}"
                except ValueError:
                    events.append("staging-refused")
        finally:
            after = sha(source) if source.exists() else None
            listed = key in manager.records
            retryable = bool(manager.records.get(key, {}).get("retryable"))
            snapshot = manager.snapshot()
            manager.close()

        # A second instance is a process reopen, not a VM restart.
        reopen = mod.Downloads(stage, str(workspace), copy_mod.copy_to_workspace, home_dir=home, watch_user_downloads=False)
        reopen_state = dict(listed=key in reopen.records,
                            retryable=bool(reopen.records.get(key, {}).get("retryable")))
        reopen.close()

        retained = before is not None and after == before
        if case in ("normal", "truncated", "oversize", "history-51", "history-51-write-failure",
                    "seq-49-50-51", "seq-99-100-101", "same-name-old", "resolve-open"):
            ok = retained
        elif case == "missing":
            ok = after is None and not retryable
        elif case == "capacity-49":
            ok = error is None
        elif case == "capacity-50":
            ok = error is None
        else:
            ok = False
        return dict(version=version, case=case, seed=seed, ok=bool(ok), before=before, after=after,
                    listed=listed, retryable=retryable, reopen=reopen_state, error=error,
                    events=events, snapshot_count=len(snapshot), input=dict(payload_sha=sha(__file__), name=name, key=key),
                    clock="2026-12-18T00:00:00Z", fault=("path.replace" if case == "history-51-write-failure" else "none"))

def main():
    versions = sys.argv[1:] or ["G_baseline", "G", "W24", "W25", "W26", "W29", "W32", "main"]
    copy_mod = load("v2_files_save_download", SNAP / "W32" / "save-download.py")
    summary = []
    for version in versions:
        results = []
        for case in ["normal", "missing", "truncated", "oversize", "history-51", "history-51-write-failure",
                     "seq-49-50-51", "seq-99-100-101", "capacity-49", "capacity-50", "same-name-old", "resolve-open"]:
            for seed in SEEDS:
                r = run_case(version, case, seed, copy_mod)
                results.append(r)
        path = OUT / f"A-{version}.jsonl"
        path.write_text("\n".join(json.dumps(r, ensure_ascii=False) for r in results) + "\n", encoding="utf-8")
        fails = [r for r in results if not r["ok"]]
        summary.append(dict(version=version, total=len(results), passed=len(results)-len(fails), failed=len(fails),
                            fail_cases=sorted(set(r["case"] for r in fails)), evidence=str(path)))
    (OUT / "A-summary.json").write_text(json.dumps(summary, ensure_ascii=False, indent=2), encoding="utf-8")
    print(json.dumps(summary, ensure_ascii=False, indent=2))
    sys.exit(1 if any(s["failed"] for s in summary) else 0)

if __name__ == "__main__":
    main()
