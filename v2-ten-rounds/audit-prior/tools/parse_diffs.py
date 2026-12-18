#!/usr/bin/env python3
"""Read every V2 round1 full diff to EOF and emit a per-file coverage ledger.

This script is audit-only. It writes exclusively under v2-ten-rounds/audit-prior/.
"""
from __future__ import annotations

import hashlib
import json
import os
import re
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
V2 = ROOT.parent
DIFFS = V2 / "evidence" / "round1" / "diffs"
OUT = ROOT / "evidence"
OUT.mkdir(parents=True, exist_ok=True)

PAIRS = [
    ("W24_W25", "W24", "aaa96e84c8b3322805498896b4d6cc0f2ab1bcd9", "W25", "f5f7815b502ffd070f0ffeebbf00d87f56f1d441"),
    ("W25_W26", "W25", "f5f7815b502ffd070f0ffeebbf00d87f56f1d441", "W26", "d2ed0397c0188b0ab472b9334acc5ecad5c06a97"),
    ("W26_W32", "W26", "d2ed0397c0188b0ab472b9334acc5ecad5c06a97", "W32", "4a97141a3abaf4bc02fc527aca965766313ee589"),
    ("W32_Platest", "W32", "4a97141a3abaf4bc02fc527aca965766313ee589", "P_latest", "4a97141a3abaf4bc02fc527aca965766313ee589"),
    ("main_P", "main", "b516291f98568bb664dceef5e000d6a6deaa6501", "P", "4a97141a3abaf4bc02fc527aca965766313ee589"),
    ("desktop_G", "G_baseline", "8c552b1a10fd3d20bd894a5322255b8cd3133def", "G", "ba24d15f17d77fcd9d37ad05a3c1b3786666753d"),
    ("PR13_PR19", "PR13", "7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f", "PR19", "0a9f2a3d609cd27f724a75d500eb4ce5c84e4707"),
    ("iso_identity", "identity_candidate", "5ca05597f249dc524af96d3cc362ce5ece32513a", "desktop_isolation", "d3e6f7f5f0eb4d7831a836f415ed587068993f33"),
    ("net_resume", "network", "7bbe10bc571fef2539b32fc22a303a8ae3adae64", "resume", "56265a5eb2bb2a2a8f7a3b982418b8720a178abe"),
]


def scope_for(path: str) -> str:
    p = path.lower()
    if p.endswith((".test.mjs", ".test.py", ".test.go", "_test.go", "_test.py", ".test.js", ".test.ts")) or "/tests/" in p or p.startswith("tests/"):
        return "测试"
    if p.startswith(".github/") or "workflow" in p or p.endswith(".yml") or p.endswith(".yaml"):
        return "CI/工作流"
    if "browser-profile" in p or "browser-download" in p or "save-download" in p or "desktop-download" in p:
        return "浏览器档案/下载"
    if "browser-" in p and p.endswith((".mjs", ".jsx", ".js")):
        return "Cage浏览器功能"
    if "account_network" in p or "relay" in p or "terminal-stream" in p:
        return "账户网络/恢复"
    if "account" in p or "confine" in p or "isolation" in p or "identity" in p or "login" in p:
        return "账户身份/隔离"
    if p.startswith("desktop/") or "installer" in p or "update" in p or "windows" in p:
        return "桌面端/安装器"
    if p.startswith("ui/"):
        return "界面"
    if p.startswith("docs/") or p in {"readme.md", "security.md"} or p.endswith(".md"):
        return "文档"
    if "managedproxy" in p or "proxy" in p:
        return "网络代理"
    if p.endswith((".sum", ".mod", "package-lock.json", "manifest.json")):
        return "依赖/清单"
    return "产品代码/其他"


def owner_for(path: str) -> str:
    p = path.lower()
    if "browser-profile" in p or "browser-download" in p or "save-download" in p:
        return "Muse/Gemini"
    if "desktop-download" in p:
        return "Gemini"
    if "account_network" in p or "relay" in p:
        return "Claude"
    if "confine" in p or "isolation" in p or "scope" in p:
        return "Antigravity/Claude"
    if "account-lock" in p or "account.jsx" in p or "login" in p:
        return "#13/#19 owner/Claude"
    if "installer" in p or p.startswith("desktop/windows/"):
        return "Gemini/Windows owner"
    if p.startswith(".github/"):
        return "CI owner"
    if p.startswith("docs/") or p.endswith(".md"):
        return "lead/文档 owner"
    if p.startswith("ui/"):
        return "UI owner"
    return "未从差异确定"


PAIR_COVERAGE = {
    "W24_W25": ("旧报告只覆盖 #18 新头的 node/Q1/下载，版本非 W25/W25 固定组合", "W25 cookie 可选字段白名单与坏值拒绝未在 V2 固定版复验"),
    "W25_W26": ("旧报告未把 W26 外来页 fail-closed 单独列为验收项", "W26 关闭/轮换前检查与既有夹具修正未在 V2 复验"),
    "W26_W32": ("旧 #18 a421fcd/dcb6133 的 node21/Q1/下载覆盖部分同名文件，但非 W32 固定版", "W32 的 lane 上限/取消、locale 清理、cookie 白名单等 13 文件未全量复验"),
    "W32_Platest": ("空差异，无新增行为", "确认 P/W32 是否同一对象；本轮不把空差异当测试通过"),
    "main_P": ("旧 Q1/node/下载覆盖 browser-profiles 与部分 HTTP 行为，P 版本为 a421fcd/dcb6133/81f053b", "54 文件的完整行为矩阵、真实 VM/下载与并发场景均未在 V2 P 固定版复验"),
    "desktop_G": ("A 组 90 例仅覆盖 desktop-downloads.py 单文件；旧 D 组覆盖少量浏览器下载文件", "其余桌面端/CI/账户/安装器文件及 G 全量行为未复验"),
    "PR13_PR19": ("旧报告 base→#13→#19 targeted 47/49/1 与静态叠加通过", "V2 PR19 固定号与旧 #19 不同；63 文件及 GUI/E2E 未复验"),
    "iso_identity": ("旧 I14/14、五类回归的部分 Go/Node 覆盖若干同名文件", "115 文件、组合树与 root namespace/桌面真机未全量复验"),
    "net_resume": ("旧 N 故障/属性、R 放弃与 Q2 覆盖部分路径", "组合提交与候选修复非 V2 固定版；100/1000 seed、真实网络/VM 未复验"),
}


def parse_name_status(path: Path) -> list[tuple[str, str]]:
    rows = []
    for raw in path.read_text(encoding="utf-8", errors="replace").splitlines():
        if not raw or raw.startswith("diff_exit="):
            continue
        parts = raw.split("\t")
        if len(parts) < 2:
            continue
        status = parts[0]
        if status.startswith(("R", "C")) and len(parts) >= 3:
            rows.append((status, parts[-1]))
        else:
            rows.append((status, parts[-1]))
    return rows


def sanitize(s: str) -> str:
    return re.sub(r"[^A-Za-z0-9._-]+", "__", s).strip("_")


def main() -> None:
    coverage = []
    index = {"generated_utc": "2026-12-18", "pairs": {}}
    section_dir = OUT / "diff-sections"
    section_dir.mkdir(parents=True, exist_ok=True)

    for label, from_label, from_sha, to_label, to_sha in PAIRS:
        full = DIFFS / f"{label}.full.diff"
        text = full.read_text(encoding="utf-8", errors="replace")
        digest = hashlib.sha256(text.encode("utf-8")).hexdigest()
        # Split to EOF; every section is materialized for per-file reading.
        chunks = re.split(r"(?m)^(?=diff --git )", text)
        sections = [c for c in chunks if c.startswith("diff --git ")]
        name_rows = parse_name_status(DIFFS / f"{label}.name-status.txt")
        stat_text = (DIFFS / f"{label}.stat.txt").read_text(encoding="utf-8", errors="replace")
        index["pairs"][label] = {
            "from": {"label": from_label, "sha": from_sha},
            "to": {"label": to_label, "sha": to_sha},
            "full_diff_sha256_of_text": digest,
            "bytes": len(text.encode("utf-8")),
            "lines": text.count("\n") + (0 if text.endswith("\n") else 1),
            "sections": len(sections),
            "name_status_files": len(name_rows),
            "stat_tail": stat_text.strip().splitlines()[-1] if stat_text.strip() else "",
        }
        by_path: dict[str, list[str]] = {}
        for section in sections:
            m = re.search(r"(?m)^\+\+\+ b/(.+)$", section)
            if not m:
                m = re.search(r"(?m)^diff --git a/.+ b/(.+)$", section)
            path = m.group(1).strip() if m else "<unknown>"
            by_path.setdefault(path, []).append(section)

        status_map = {path: status for status, path in name_rows}
        all_paths = sorted(set(by_path) | set(status_map))
        for path in all_paths:
            secs = by_path.get(path, [])
            section = "\n".join(secs)
            # Section headers `+++ b/...` / `--- a/...` are not changed lines.
            added = max(0, len(re.findall(r"(?m)^\+", section)) - len(secs))
            deleted = max(0, len(re.findall(r"(?m)^-", section)) - len(secs))
            hunks = re.findall(r"(?m)^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@", section)
            hunk_ranges = ";".join(f"-{a}{',' + b if b else ''}+{c}{',' + d if d else ''}" for a, b, c, d in hunks[:30])
            if len(hunks) > 30:
                hunk_ranges += f";...+{len(hunks) - 30} more"
            status = status_map.get(path, "M" if secs else "?")
            scope = scope_for(path)
            owner = owner_for(path)
            sec_rel = f"evidence/diff-sections/{label}__{sanitize(path)}.diff"
            (ROOT / sec_rel).write_text(section, encoding="utf-8")
            if not secs:
                read_status = "已读（name-status/stats；无diff正文）"
                note = "仅清单出现，full.diff 无正文；按实际范围登记"
            elif "GIT binary patch" in section or "Binary files" in section:
                read_status = "已读（二进制段，仅元信息）"
                note = "二进制差异，无法逐行读取内容；仅登记路径与哈希"
            else:
                read_status = "已读（逐文件分段至EOF）"
                note = ""
            existing, gap_extra = PAIR_COVERAGE.get(label, ("旧报告有同名行为线索但版本/环境未全同；V2仅审计，未复验产品", "需在V2固定版本上按四要素复验"))
            coverage.append({
                "pair": label,
                "from_label": from_label,
                "from_sha": from_sha,
                "to_label": to_label,
                "to_sha": to_sha,
                "file": path,
                "status": status,
                "scope": scope,
                "diff_lines": section.count("\n"),
                "added": added,
                "deleted": deleted,
                "hunks": len(hunks),
                "hunk_ranges": hunk_ranges,
                "owner_hint": owner,
                "read_status": read_status,
                "existing_coverage": existing,
                "gap": note or gap_extra,
                "evidence": sec_rel,
            })

    (OUT / "diff-file-index.json").write_text(json.dumps(index, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    tsv_path = ROOT / "full-diff-coverage.tsv"
    cols = ["pair", "from_label", "from_sha", "to_label", "to_sha", "file", "status", "scope", "diff_lines", "added", "deleted", "hunks", "hunk_ranges", "owner_hint", "read_status", "existing_coverage", "gap", "evidence"]
    with tsv_path.open("w", encoding="utf-8", newline="") as fh:
        fh.write("\t".join(cols) + "\n")
        for row in coverage:
            fh.write("\t".join(str(row[c]).replace("\t", " ").replace("\n", " ") for c in cols) + "\n")

    summary = {
        "pairs": len(PAIRS),
        "file_rows": len(coverage),
        "unique_files": len({r["file"] for r in coverage}),
        "added_lines": sum(r["added"] for r in coverage),
        "deleted_lines": sum(r["deleted"] for r in coverage),
        "by_pair": {},
        "unread": [r["file"] for r in coverage if not r["read_status"].startswith("已读")],
        "binary_or_manifest": [r["file"] for r in coverage if "二进制" in r["read_status"] or "清单" in r["gap"]],
    }
    for label, *_ in PAIRS:
        rows = [r for r in coverage if r["pair"] == label]
        summary["by_pair"][label] = {
            "file_rows": len(rows),
            "added": sum(r["added"] for r in rows),
            "deleted": sum(r["deleted"] for r in rows),
            "read": sum(1 for r in rows if r["read_status"].startswith("已读")),
        }
    (OUT / "diff-coverage-summary.json").write_text(json.dumps(summary, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    print(json.dumps(summary, ensure_ascii=False, indent=2))


if __name__ == "__main__":
    main()
