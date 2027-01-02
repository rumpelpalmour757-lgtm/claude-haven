"""Review each selected export independently. Keep timelines and paths out of the UI."""

from pathlib import Path
import stat

import audit_account_export as audit
import config_snapshot as storage
import risk_model


def _review_file(path: Path) -> list[str]:
    # The general auditor also accepts directories and merges everything in
    # them. Here the unit of review is one explicitly selected regular file.
    path = storage.local_path(path)
    storage.check_ancestors(path.parent)
    if not stat.S_ISREG(storage.checked_stat(path).st_mode):
        raise audit.ExportAuditError("Expected one export file.")
    report = audit.audit_export_paths([path])
    lines = []
    if report["manifestNotice"]["containsDownloadLinks"]:
        lines.append("导出清单含私人下载链接，请勿转发原件。")
    if report["accountBaseline"]["userRecords"] > 1:
        return lines + ["发现多条用户记录，无法确认属于同一账号，暂不评分。"]

    checks = {row["id"]: row["status"] for row in report["checks"]
              if row["evidenceTier"] == "observed_export"}
    risk = risk_model.evaluate_risk(export_report=report)
    features = risk["featureRow"]
    labels = (
        ("timezone_date_split", "跨日对照"),
        ("rapid_multi_client_switch", "多端切换"),
        ("mobile_native_exposure", "移动端登录"),
        ("account_baseline_profile", "账号基础字段"),
    )
    pending = [label for key, label in labels if checks[key] == "unknown" and key != "account_baseline_profile"]
    pending.extend(label for field, label in (
        ("exportPhoneVerified", "手机验证字段"),
        ("exportSpanDays", "登录跨度"),
        ("exportConversationsCount", "对话列表"),
        ("exportUnfocusedRatio", "后台时长占比"),
        ("exportTimezoneConflict", "登录地区与日期"),
    ) if features[field] is None)

    if all(state == "unknown" for state in checks.values()):
        lines.append("证据不足，暂不评分。")
    else:
        score = risk["observableAssessment"]
        lines.append(f"已核实项的规则分 {score['score']}/{score['maxScore']}")
        for signal in risk["signals"]:
            # Baseline details contain only aggregate counts and flags. Other
            # details may include countries; use only their fixed rule titles.
            reason = signal["detail"] if signal["id"] == "export_fragile_baseline" else signal["title"]
            lines.append(f"  +{signal['points']}  {reason}")
        clear = [label for key, label in labels if checks[key] == "no_signal"]
        if clear:
            lines.append("已读记录未触发规则 · " + "、".join(clear))
    if pending:
        lines.append("待核实 · " + "、".join(pending))
    if report["notChecked"]:
        omitted = dict.fromkeys(item["category"] for item in report["notChecked"])
        lines.append("部分内容未检查 · " + "、".join(omitted))
    return lines


def review_exports(paths: list[Path] | tuple[Path, ...]) -> str:
    """Return an offline, numbered summary in the file picker's order."""
    if not paths:
        return "未选择导出文件。"
    lines = [
        f"逐包审计与评分 · {len(paths)} 个文件，各自计算",
        "每个文件只看导出记录，未检查本机环境和网络。分数只代表本地规则命中，不能预测平台决定。",
        "同一次导出的分卷请用「账号导出复盘」一起检查。移动端登录可能来自手机浏览器。",
    ]
    for index, path in enumerate(paths, 1):
        lines.extend(("", f"文件 {index}"))
        try:
            lines.extend(_review_file(path))
        except (storage.SnapshotError, OSError, ValueError, RuntimeError, OverflowError):
            # Never echo exceptions, even for a single malformed input.
            lines.append("未能读取，暂不评分。请选择本机可读的 Claude 导出 ZIP 或 JSON，避开链接和同步目录。")
    return "\n".join(lines)
