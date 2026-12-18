#!/usr/bin/env python3
"""Round 10 Final Sanitizer, SHA256SUMS Generator, Archiver, and Fresh-Temp
Unpack + Clean-Apply + Replay Self-Verifier.
"""
import argparse
import hashlib
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import zipfile
from pathlib import Path

PRIVACY_PATTERNS = [
    re.compile(r"(?<![0-9a-f])21698(?![0-9a-f])", re.I),
    re.compile(r"gmail\.com", re.I),
    re.compile(r"DESKTOP-100F3BD", re.I),
    re.compile(r"OneDrive", re.I),
    re.compile(r"C:\\Users\\", re.I),
    re.compile(r"C:/Users/", re.I),
    re.compile(r"/mnt/c/Users/", re.I),
]

TEXT_EXTS = {
    ".md", ".json", ".jsonl", ".tsv", ".csv", ".txt", ".log",
    ".py", ".mjs", ".js", ".jsx", ".html", ".css", ".patch", ".ps1", ".sha256",
}

EXCLUDE_TOP = {"worktrees", ".git", "__pycache__"}


def sha256_file(p: Path) -> str:
    h = hashlib.sha256()
    with p.open("rb") as f:
        for chunk in iter(lambda: f.read(65536), b""):
            h.update(chunk)
    return h.hexdigest()


def iter_package_files(root: Path) -> list[Path]:
    out = []
    for p in sorted(root.rglob("*")):
        if not p.is_file():
            continue
        rel = p.relative_to(root)
        if rel.parts[0] in EXCLUDE_TOP:
            continue
        if "__pycache__" in rel.parts or p.suffix == ".pyc":
            continue
        if rel.as_posix() == "SHA256SUMS":
            continue
        out.append(p)
    return out


def scan_privacy_and_bom(root: Path, files: list[Path]) -> tuple[list[str], list[str]]:
    privacy_hits = []
    bom_hits = []
    for p in files:
        rel = p.relative_to(root).as_posix()
        raw = p.read_bytes()
        if raw.startswith(b"\xef\xbb\xbf") and p.suffix.lower() in TEXT_EXTS:
            bom_hits.append(rel)
        if p.suffix.lower() in TEXT_EXTS or p.name in {"SHA256SUMS"}:
            # Skip scanning the regex literal table inside THIS script itself
            if rel == "cases/r10_package_and_selfverify.py":
                continue
            txt = raw.decode("utf-8", errors="ignore")
            for pat in PRIVACY_PATTERNS:
                m = pat.search(txt)
                if m:
                    # Allow explicit synthetic test fixtures in test files if not real machine user
                    if pat.pattern in {r"C:\\Users\\", r"C:/Users/"} and (
                        "Test User" in txt[max(0, m.start() - 10): m.end() + 40]
                        or "Alice" in txt[max(0, m.start() - 10): m.end() + 40]
                        or "synth" in txt[max(0, m.start() - 10): m.end() + 40]
                        or "Bob" in txt[max(0, m.start() - 10): m.end() + 40]
                    ):
                        continue
                    privacy_hits.append(f"{rel}: matched {pat.pattern} -> {txt[max(0, m.start()-10):m.end()+25]!r}")
    return privacy_hits, bom_hits


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--root", required=True)
    ap.add_argument("--zip-out", action="append", required=True)
    ap.add_argument("--mirror-repo", required=True)
    args = ap.parse_args()

    root = Path(args.root).resolve()
    files = iter_package_files(root)

    # 1. Privacy & BOM scan
    privacy_hits, bom_hits = scan_privacy_and_bom(root, files)
    if privacy_hits or bom_hits:
        print(json.dumps({"ok": False, "privacy_hits": privacy_hits[:30], "bom_hits": bom_hits[:30]}, indent=2, ensure_ascii=False))
        return 2

    # 2. Generate SHA256SUMS (excluding SHA256SUMS itself)
    sums_lines = [f"{sha256_file(p)}  {p.relative_to(root).as_posix()}" for p in files]
    sums_path = root / "SHA256SUMS"
    sums_path.write_text("\n".join(sums_lines) + "\n", encoding="utf-8")

    # 3. Verify root with verify_evidence.py (including SHA256SUMS!)
    v_root = subprocess.run([sys.executable, str(root / "verify_evidence.py"), "--root", str(root)], capture_output=True, text=True, encoding="utf-8")
    if v_root.returncode != 0:
        print("ROOT VERIFY FAILED:", v_root.stdout, v_root.stderr)
        return 3

    # 4. Build ZIP archives
    all_pack = files + [sums_path]
    primary_zip = Path(args.zip_out[0]).resolve()
    primary_zip.parent.mkdir(parents=True, exist_ok=True)
    with zipfile.ZipFile(primary_zip, "w", compression=zipfile.ZIP_DEFLATED, compresslevel=6) as zf:
        for p in all_pack:
            zf.write(p, arcname=p.relative_to(root).as_posix())
    zip_sha = sha256_file(primary_zip)
    zip_bytes = primary_zip.stat().st_size
    for extra in args.zip_out[1:]:
        ep = Path(extra).resolve()
        ep.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(primary_zip, ep)

    # 5. Unpack into a brand-new temp directory & run full independent self-verification!
    tmp_unpack = Path(tempfile.mkdtemp(prefix="haven-v2-unpack-verify-"))
    nm_src = Path(args.mirror_repo) / "ui/node_modules"
    junctions = []
    try:
        with zipfile.ZipFile(primary_zip, "r") as zf:
            zf.extractall(tmp_unpack)

        # 5a. Check every single line in unpacked SHA256SUMS
        bad_sums = []
        checked_sums = 0
        for line in (tmp_unpack / "SHA256SUMS").read_text(encoding="utf-8").splitlines():
            if not line.strip():
                continue
            exp, rel = line.split(None, 1)
            target = tmp_unpack / rel.strip()
            checked_sums += 1
            if not target.exists() or sha256_file(target) != exp:
                bad_sums.append(rel.strip())

        # 5b. Run unpacked verify_evidence.py --root <tmp_unpack> & --self-test
        v_unpacked = subprocess.run([sys.executable, str(tmp_unpack / "verify_evidence.py"), "--root", str(tmp_unpack)], capture_output=True, text=True, encoding="utf-8")
        v_self = subprocess.run([sys.executable, str(tmp_unpack / "verify_evidence.py"), "--self-test"], capture_output=True, text=True, encoding="utf-8")

        # 5c. Provision clean clones in unpacked tmp_unpack/worktrees and apply unpacked A1 & A2 patches!
        wt_root = tmp_unpack / "worktrees"
        wt_root.mkdir(parents=True, exist_ok=True)

        def mk_clone(name: str, commit: str, patch: Path | None = None) -> int:
            d = wt_root / name
            r1 = subprocess.run(["git", "clone", "-q", "--no-hardlinks", "--shared", args.mirror_repo, str(d)], capture_output=True)
            if r1.returncode != 0:
                return r1.returncode
            subprocess.run(["git", "-C", str(d), "remote", "remove", "origin"], capture_output=True)
            r2 = subprocess.run(["git", "-C", str(d), "checkout", "-q", "--detach", commit], capture_output=True)
            if r2.returncode != 0:
                return r2.returncode
            j = d / "ui/node_modules"
            subprocess.run(["cmd", "/c", "mklink", "/J", str(j), str(nm_src)], capture_output=True)
            junctions.append(j)
            if patch is not None:
                rc = subprocess.run(["git", "-C", str(d), "apply", "--check", str(patch)], capture_output=True)
                if rc.returncode != 0:
                    return rc.returncode
                ra = subprocess.run(["git", "-C", str(d), "apply", str(patch)], capture_output=True)
                return ra.returncode
            return 0

        rc_pr19_orig = mk_clone("pr19-orig", "0a9f2a3d609cd27f724a75d500eb4ce5c84e4707", None)
        rc_pr19_a1 = mk_clone("pr19-a1", "0a9f2a3d609cd27f724a75d500eb4ce5c84e4707", tmp_unpack / "patches/a1-pr19-account-events.patch")
        rc_pr18_orig = mk_clone("pr18-orig", "4a97141a3abaf4bc02fc527aca965766313ee589", None)
        rc_pr18_a2 = mk_clone("pr18-a2", "4a97141a3abaf4bc02fc527aca965766313ee589", tmp_unpack / "patches/a2-pr18-profile-notices.patch")

        # 5d. Run unpacked replay_case.py on 4 canonical cases (A1 before/after, A2 before/after)
        replay_checks = {}
        for rid in ["batch-r3-before-0001", "batch-r3-after-0001", "batch-r4-after-0001", "batch-r6-after-v2-0002"]:
            rp = subprocess.run(
                [sys.executable, str(tmp_unpack / "replay_case.py"), "--root", str(tmp_unpack), "--run-id", rid, "--seed", "2026121803"],
                capture_output=True, text=True, encoding="utf-8",
            )
            info = json.loads(rp.stdout) if rp.stdout.strip().startswith("{") else {"raw": rp.stdout[:200]}
            replay_checks[rid] = {"exit_code": rp.returncode, "matched_original": info.get("matched_original"), "replayed_status": info.get("replayed_status")}

        result = {
            "ok": (
                len(bad_sums) == 0
                and v_unpacked.returncode == 0
                and v_self.returncode == 0
                and rc_pr19_orig == 0
                and rc_pr19_a1 == 0
                and rc_pr18_orig == 0
                and rc_pr18_a2 == 0
                and all(v.get("matched_original") is True for v in replay_checks.values())
            ),
            "files_archived": len(all_pack),
            "zip_bytes": zip_bytes,
            "zip_sha256": zip_sha,
            "privacy_hits": len(privacy_hits),
            "bom_hits": len(bom_hits),
            "unpacked_sha256sums_checked": checked_sums,
            "unpacked_sha256sums_bad": bad_sums,
            "unpacked_verify_evidence_exit": v_unpacked.returncode,
            "unpacked_verify_selftest_exit": v_self.returncode,
            "unpacked_apply_exit": {"pr19_orig": rc_pr19_orig, "pr19_a1": rc_pr19_a1, "pr18_orig": rc_pr18_orig, "pr18_a2": rc_pr18_a2},
            "unpacked_replays": replay_checks,
        }
        print(json.dumps(result, indent=2, ensure_ascii=False))
        return 0 if result["ok"] else 4
    finally:
        for j in junctions:
            if j.exists():
                subprocess.run(["cmd", "/c", "rmdir", str(j)], capture_output=True)
        shutil.rmtree(tmp_unpack, ignore_errors=True)


if __name__ == "__main__":
    sys.exit(main())
