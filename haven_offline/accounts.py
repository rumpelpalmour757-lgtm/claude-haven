"""Offline, independent export summaries for the CLI and other local callers."""

from pathlib import Path
import stat

import audit_account_export as audit
import config_snapshot as storage
import risk_model


_SCOPE = ("每个 ZIP 或 JSON 单独检查，不合并分卷。只核对导出记录，未检查本机环境和网络。"
          "规则分越高，命中的本地规则权重越大。分数不能预测平台决定，零分也不代表账号安全。")
_STATUS = {"ok": "已核对", "partial": "资料不全", "insufficient": "证据不足",
           "multiple": "多条用户记录", "error": "无法读取"}
_CHECKS = {
    "timezone_date_split": "跨日对照",
    "rapid_multi_client_switch": "多端切换",
    "mobile_native_exposure": "移动端登录",
    "account_baseline_profile": "账号基础字段",
}
_REASONS = {
    "export_timezone_date_split": "使用记录与登录地区存在跨日冲突，请核实文件是否来自同一次导出",
    "export_timezone_ahead_of_utc": "本地日期已跨日，可能只是正常时差",
    "export_burst_multi_client_switch": "短时间内出现多次登录，且客户端或网络地址有变化",
    "export_multi_os_short_span": "短期内用过多种操作系统登录",
    "export_mobile_native_exposure": "出现移动端登录，可能来自手机浏览器",
    "compound_multi_high_convergence": "多项高权重规则同时命中",
}


def _reason(signal):
    # Return only fixed labels. Even the main auditor's redacted details can
    # contain dates, regions, counts or ratios unsuitable for this summary.
    if signal["id"] == "export_fragile_baseline":
        parts = [label for fragment, label in (
            ("未绑定已验证手机号", "手机验证字段为空"),
            ("登录跨度", "登录跨度较短"),
            ("对话记录为空", "对话列表为空"),
            ("后台未聚焦占比", "后台时长占比较高"),
        ) if fragment in signal["detail"]]
        return "、".join(parts) or "账号基础字段命中规则"
    return _REASONS.get(signal["id"], "其他本地规则命中")


def _review_file(index, path):
    # The upstream auditor also accepts directories and merges their contents.
    # A selection in this workflow must always be one local regular file.
    path = storage.local_path(path)
    storage.check_ancestors(path.parent)
    if path.suffix.lower() not in (".json", ".zip") or not stat.S_ISREG(storage.checked_stat(path).st_mode):
        raise audit.ExportAuditError("Expected one export file")
    report = audit.audit_export_paths([path])
    item = dict(index=index, status="insufficient", score=None, reasons=[], pending=[], warnings=[])
    if report["manifestNotice"]["containsDownloadLinks"]:
        item["warnings"].append("导出清单含私人下载链接，请勿转发原件。")
    if report["accountBaseline"]["userRecords"] > 1:
        item["status"] = "multiple"
        item["pending"].append("请确认文件只包含同一账号的资料")
        return item

    checks = {row["id"]: row["status"] for row in report["checks"]
              if row["evidenceTier"] == "observed_export"}
    model = risk_model.evaluate_risk(export_report=report)
    features = model["featureRow"]
    pending = item["pending"]
    pending.extend(label for key, label in _CHECKS.items() if checks.get(key, "unknown") == "unknown")
    pending.extend(label for field, label in (
        ("exportPhoneVerified", "手机验证字段"),
        ("exportSpanDays", "登录跨度"),
        ("exportConversationsCount", "对话列表"),
        ("exportUnfocusedRatio", "后台时长占比"),
        ("exportTimezoneConflict", "登录地区与日期"),
    ) if features.get(field) is None)
    if report["notChecked"]:
        affected = {label for entry in report["notChecked"] for label in entry["affects"]}
        labels = [label for label in audit.KIND_LABELS.values() if label in affected]
        pending.append("部分内容未核实" + ("（" + "、".join(labels) + "）" if labels else ""))

    if not pending:
        item["status"] = "ok"
        assessment = model["observableAssessment"]
        item["score"] = assessment["score"]
        if assessment["rawScore"] > assessment["score"]:
            item["warnings"].append("各项相加已超过 100 分，总分按原模型封顶。")
    elif any(checks.get(key) in ("no_signal", "signal") for key in _CHECKS):
        item["status"] = "partial"

    for signal in model["signals"]:
        prefix = f"+{signal['points']}  " if item["score"] is not None else ""
        item["reasons"].append(prefix + _reason(signal))
    if item["score"] == 0:
        item["reasons"].append("已读记录未触发加分规则。")
    return item


def review(paths: list[Path]) -> dict:
    """Return JSON-safe results in input order. Only complete evidence gets a score."""
    items = []
    for index, path in enumerate(paths, 1):
        try:
            items.append(_review_file(index, path))
        except (storage.SnapshotError, OSError, ValueError, RuntimeError, OverflowError, TypeError):
            # Native errors can include paths or parts of an input document.
            items.append(dict(index=index, status="error", score=None, reasons=[], warnings=[],
                              pending=["请选择可读的本机导出 ZIP 或 JSON，避开目录、链接和损坏文件"]))
    return {"items": items, "scope": _SCOPE, "model": risk_model.MODEL_VERSION}


def format_report(result: dict) -> str:
    """Render a result returned by review(), including after a JSON round trip."""
    items = result["items"]
    if not items:
        return "未选择导出文件。"
    lines = [f"账号导出审计 · 共 {len(items)} 个文件", _SCOPE]
    for item in items:
        score = item["score"]
        label = "暂不评分" if score is None else f"规则分 {score} 分"
        lines.extend(("", f"文件 {item['index']} · {_STATUS[item['status']]} · {label}"))
        lines.extend("  " + reason for reason in item["reasons"])
        if item["pending"]:
            lines.append("待核实 · " + "、".join(item["pending"]))
        lines.extend(item["warnings"])
    return "\n".join(lines)
