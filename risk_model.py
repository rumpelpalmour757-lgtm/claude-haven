#!/usr/bin/env python3
"""Offline v1 rule-based heuristic risk model across three local evidence layers.

Combines up to three read-only local sources without making network requests or
emitting personal identifiers (emails, names, UUIDs, raw IP addresses, paths,
or tokens):
  1. Local host environment report (--env-json or --run-env-audit)
  2. Routing rules and/or Xray Vaccess logs (--routing-file, --vaccess-log)
  3. Claude account export archives (--export)

Outputs a dual-axis assessment:
  - Axis 1: Observable exposure tier (low / elevated / high) with transparent
    rule-by-rule scores and compound amplifiers.
  - Axis 2: Fixed unobservable external blind spots.

This is a heuristic v1 rule engine, NOT a calibrated ban-probability model.
"""

import argparse
from datetime import datetime, timezone
import ipaddress
import json
import os
from pathlib import Path
import platform
import re
import stat
import sys

import audit_account_export as export_audit
from build_routing import (
    ANTHROPIC_IPV4_CIDRS,
    ANTHROPIC_IPV6_BLOCK,
    CLAUDE_DOMAIN_NAMES,
    CLAUDE_KEYWORDS,
    unique_json_object,
)
from config_snapshot import (
    SnapshotError,
    check_ancestors,
    checked_stat,
    local_path,
    read_checked_file,
    restrict_private_permissions,
    tolerate_unencodable_output,
)
import environment_report
from routing_validation import has_explicit_proxy_fallback, validate_audit_rules


MODEL_VERSION = "heuristic-v1"
SCHEMA_VERSION = 1
FEATURE_ROW_SCHEMA = "risk-feature-row-v1"
MAX_JSON_BYTES = 16 * 1024 * 1024
MAX_LOG_BYTES = 64 * 1024 * 1024
CASE_TAG_RE = re.compile(r"^[A-Za-z0-9._-]{1,40}$")
VACCESS_LINE_RE = re.compile(
    r"\baccepted\s+(?:(?:tcp|udp):|//)(?P<target>[^\s/?#@]+)\s+\[(?P<route>[^\]]+)\]",
    re.IGNORECASE,
)

COUNTRY_OFFSET_BOUNDS = export_audit.COUNTRY_OFFSET_BOUNDS
ENGLISH_TARGET_COUNTRIES = frozenset({"US", "GB", "CA", "AU", "NZ", "IE"})
CJK_LOCALE_MARKERS = ("chinese", "china", "zh_", "zh-", "taiwan", "hong kong")

BILLING_WINDOWS = ("unknown", "none", "first_payment_24h", "renewal_24h")
PAYMENT_CHANNELS = ("unknown", "apple_iap", "google_play", "web_card", "free")
OUTCOMES = ("unknown", "active", "hold", "banned")
APPEAL_RESULTS = ("unknown", "not_applicable", "pending", "restored", "upheld")

FIXED_BLIND_SPOTS = [
    {
        "id": "exit_ip_reputation",
        "title": "出口 IP 历史信誉与代理池复用记录",
        "detail": "本机离线模型不查询商业 IP 信誉库（如 Spur / IPQS / MaxMind），无法获知住宅或商宽出口的历史污染情况。",
    },
    {
        "id": "payment_and_store_region",
        "title": "付款渠道、发卡行/商店地区与账单风控",
        "detail": "离线脚本无法读取银行卡 BIN、账单地址、Apple/Google 商店归属或支付网关风控评分。",
    },
    {
        "id": "content_and_safety_classifiers",
        "title": "未导出或已删除会话的内容安全分类",
        "detail": "不会分析对话正文，也无法观测服务端内容审核、自动分类或历史上下文标记。",
    },
    {
        "id": "platform_terms_and_supported_regions",
        "title": "平台使用条款与支持地区政策边界",
        "detail": "任何技术层低风险评分都不代表满足服务商的支持地区政策，也无法预测或保证账号处置结果。",
    },
]

_ANTHROPIC_NETS = tuple(
    ipaddress.ip_network(cidr) for cidr in (*ANTHROPIC_IPV4_CIDRS, *ANTHROPIC_IPV6_BLOCK)
)


class RiskModelError(ValueError):
    """Raised when inputs or outputs fail validation or safety checks."""


def _read_safe_bytes(path: Path, max_bytes: int) -> bytes:
    try:
        checked = local_path(path)
        check_ancestors(checked.parent)
        info = checked_stat(checked)
        if not stat.S_ISREG(info.st_mode) or info.st_size <= 0 or info.st_size > max_bytes:
            raise RiskModelError("Input file must be a non-empty regular local file within size limits.")
        data = read_checked_file(checked, info, max_bytes)
        if data is None:
            raise RiskModelError("Input file changed or is not a regular local file.")
    except RiskModelError:
        raise
    except (OSError, RuntimeError, SnapshotError, ValueError):
        raise RiskModelError("Could not safely open a local input file (links and network paths are refused).") from None

    if len(data) > max_bytes:
        raise RiskModelError("Input file exceeds the offline size limit.")
    return data


def _read_safe_json(path: Path, max_bytes: int = MAX_JSON_BYTES):
    raw = _read_safe_bytes(path, max_bytes)
    try:
        return json.loads(raw.decode("utf-8-sig"), object_pairs_hook=unique_json_object)
    except (RecursionError, UnicodeError, ValueError):
        raise RiskModelError("Input JSON is invalid, malformed, or nested too deeply.") from None


def _extract_host(target: str) -> str:
    text = target.strip()
    if text.startswith("["):
        end = text.find("]")
        return text[1:end] if end > 1 else text
    if text.count(":") == 1:
        return text.rsplit(":", 1)[0]
    if text.count(":") > 1:
        # IPv6 with port (e.g. 2607:6bc0::1:443) or bare IPv6
        head, tail = text.rsplit(":", 1)
        try:
            ipaddress.ip_address(head)
            return head
        except ValueError:
            return text
    return text


def _is_claude_target(host: str) -> bool:
    low = host.strip().lower().rstrip(".")
    if not low:
        return False
    try:
        addr = ipaddress.ip_address(low)
    except ValueError:
        pass
    else:
        return any(addr in net for net in _ANTHROPIC_NETS if net.version == addr.version)
    if any(low == dom or low.endswith("." + dom) for dom in CLAUDE_DOMAIN_NAMES):
        return True
    return any(key in low for key in CLAUDE_KEYWORDS)


def inspect_vaccess_logs(paths, *, claude_only=False) -> dict:
    """Scan local Xray Vaccess logs offline for Claude ecosystem outbound tags only."""
    paths = list(paths)
    lines_scanned = 0
    hits = {"proxyHits": 0, "directHits": 0, "blockHits": 0, "otherHits": 0}
    matches = _is_claude_target
    if claude_only:
        from mobile.validate_claude_only import matches_target
        matches = matches_target

    for raw_path in paths:
        data = _read_safe_bytes(Path(raw_path), MAX_LOG_BYTES)
        for line in data.decode("utf-8", errors="replace").splitlines():
            lines_scanned += 1
            match = VACCESS_LINE_RE.search(line)
            if not match:
                continue
            host = _extract_host(match.group("target"))
            if not matches(host):
                continue
            route = match.group("route")
            out_tag = route.split("->")[-1].split(">>")[-1].strip().lower()
            if out_tag == "direct":
                hits["directHits"] += 1
            elif out_tag == "block":
                hits["blockHits"] += 1
            elif out_tag == "proxy":
                hits["proxyHits"] += 1
            else:
                hits["otherHits"] += 1

    return {
        "filesRead": len(paths),
        "linesScanned": lines_scanned,
        "claudeMatchedConnections": sum(hits.values()),
        **hits,
    }


def inspect_routing_file(path: Path) -> dict:
    """Validate a local v2rayN/v2rayNG routing rule JSON array offline."""
    rules = _read_safe_json(path)
    if not isinstance(rules, list) or not rules:
        return {"valid": False, "ruleCount": 0, "hasExplicitProxyFallback": False, "error": "Not a non-empty rule array."}

    if len(rules) == 3:
        from mobile.validate_claude_only import android_rules
        # Only the exact destination-only preset is outside the general test.
        # Python's equality otherwise accepts 1 in place of JSON true.
        if rules == json.loads(android_rules()) and all(r["enabled"] is True for r in rules):
            return {"profile": "claude-only", "valid": False, "ruleCount": 3,
                    "hasExplicitProxyFallback": False, "error": "Not a full-coverage profile."}

    try:
        validate_audit_rules(rules)
    except ValueError as exc:
        error = str(exc)
    else:
        error = None
    return {
        "valid": error is None,
        "ruleCount": len(rules),
        "hasExplicitProxyFallback": has_explicit_proxy_fallback(rules),
        "error": error,
    }


def inspect_routes(path, logs):
    summary = inspect_routing_file(Path(path)) if path else None
    narrow = (summary or {}).get("profile") == "claude-only"
    return summary, inspect_vaccess_logs(logs, claude_only=narrow) if logs else None


def _add_signal(signals, rule_id, layer, severity, points, title, detail):
    signals.append({
        "id": rule_id,
        "layer": layer,
        "severity": severity,
        "points": points,
        "title": title,
        "detail": detail,
    })


def _mapping(value):
    return value if isinstance(value, dict) else {}


def _collected(report, name):
    section = _mapping(report.get(name))
    # Older offline reports supplied data without an explicit collection status.
    if section.get("status", "collected") != "collected":
        return {}
    return _mapping(section.get("data"))


def _count(value):
    return value if type(value) is int and 0 <= value <= sys.maxsize else None


def _number(value, lower, upper):
    # Range checks reject infinities and NaN without coercing bool or overflowing on huge integers.
    return value if type(value) in (int, float) and lower <= value <= upper else None


def _incomplete_sources(report):
    """Keep missing evidence local to the affected sources, including v1 export reports."""
    skipped = report.get("notChecked", [])
    affected = set()
    if not isinstance(skipped, list):
        return set(export_audit.ALL_KINDS)
    for item in skipped:
        labels = _mapping(item).get("affects")
        if not isinstance(labels, list):
            return set(export_audit.ALL_KINDS)
        affected.update(kind for kind, label in export_audit.KIND_LABELS.items() if label in labels)
    return affected


def _export_verdict(report, check):
    # Older standalone summaries may not include checks. An explicit unknown or
    # contradictory result, however, cannot be promoted by a partial raw count.
    if "checks" not in report:
        return None
    checks = report["checks"]
    if not isinstance(checks, list):
        return "unknown"
    states = [row.get("status") for row in checks if isinstance(row, dict) and row.get("id") == check]
    return states[0] if len(states) == 1 and states[0] in ("signal", "no_signal") else "unknown"


def evaluate_risk(
    *,
    env_report=None,
    vaccess_summary=None,
    routing_summary=None,
    export_report=None,
    expected_country=None,
    billing_window="unknown",
    payment_channel="unknown",
    outcome="unknown",
    appeal_result="unknown",
    case_tag=None,
) -> dict:
    """Compute the transparent v1 heuristic risk assessment and redacted feature row."""
    for name, value, allowed in (
        ("billing_window", billing_window, BILLING_WINDOWS),
        ("payment_channel", payment_channel, PAYMENT_CHANNELS),
        ("outcome", outcome, OUTCOMES),
        ("appeal_result", appeal_result, APPEAL_RESULTS),
    ):
        if value not in allowed:
            raise RiskModelError(f"Unsupported {name}: {value}")
    if case_tag is not None and (not isinstance(case_tag, str) or not CASE_TAG_RE.fullmatch(case_tag)):
        raise RiskModelError("case_tag must be 1-40 ASCII characters from [A-Za-z0-9._-].")

    if any(value is not None and not isinstance(value, dict)
           for value in (env_report, vaccess_summary, routing_summary, export_report)):
        raise RiskModelError("Each supplied evidence layer must be a JSON object.")
    layers_observed = []
    if env_report is not None:
        layers_observed.append("environment")
    if vaccess_summary is not None or routing_summary is not None:
        layers_observed.append("routing_log")
    if export_report is not None:
        layers_observed.append("account_export")
    if not layers_observed:
        raise RiskModelError("Provide at least one local layer (--env-json, --run-env-audit, --routing-file, --vaccess-log, or --export).")

    all_layers = ("environment", "routing_log", "account_export")
    missing_layers = [layer for layer in all_layers if layer not in layers_observed]

    # Country comparisons describe the supplied evidence only. An offset does
    # not identify an IANA time zone and never changes the host configuration.
    login = _mapping((export_report or {}).get("loginSummary"))
    incomplete = _incomplete_sources(export_report or {})
    raw_countries = login.get("countries")
    countries = ([export_audit.country_code(c) for c in raw_countries]
                 if isinstance(raw_countries, list) else [])
    target_country = export_audit.country_code(expected_country)
    if expected_country is not None and target_country is None:
        raise RiskModelError("Expected a two-letter ASCII country code.")
    if target_country is None and "login_history" not in incomplete and len(countries) == 1:
        target_country = countries[0]

    signals = []
    features = {
        "schema": FEATURE_ROW_SCHEMA,
        "modelVersion": MODEL_VERSION,
        "recordedDateUtc": datetime.now(timezone.utc).strftime("%Y-%m-%d"),
        "caseTag": case_tag,
        "layersObserved": layers_observed,
        "targetCountry": target_country,
        # Layer 1 features
        "hostUtcOffsetHours": None,
        "hostTimezoneMismatch": None,
        "hostLocaleMismatch": None,
        "hostNativeFootprintGap": None,
        "localMcpBridgeCount": None,
        "telemetryFileCount": None,
        "failClosedVerified": None,
        # Layer 2 features
        "vaccessClaudeConnections": None,
        "vaccessDirectHits": None,
        "routingValid": None,
        "routingExplicitProxyFallback": None,
        # Layer 3 features
        "exportTimezoneConflict": None,
        "exportAheadOfUtc": None,
        "exportLoginCount": None,
        "exportSpanDays": None,
        "exportPeakBurstEvents": None,
        "exportPeakBurstClients": None,
        "exportPeakBurstIps": None,
        "exportPeakBurstSubnets": None,
        "exportLifetimeOsCount": None,
        "exportMobileNativeCount": None,
        "exportPhoneVerified": None,
        "exportConversationsCount": None,
        "exportUnfocusedRatio": None,
        # Operator context & calibration labels (strictly non-PII enums)
        "billingWindow": billing_window,
        "paymentChannel": payment_channel,
        "outcome": outcome,
        "appealResult": appeal_result,
    }

    # --- Layer 1: Local Host Environment ---
    if isinstance(env_report, dict):
        cb = _collected(env_report, "clientBoundary")
        host_env = _mapping(cb.get("hostEnvironment"))
        utc_offset = _number(host_env.get("utcOffsetHours"),
                             export_audit.MIN_UTC_OFFSET_HOURS, export_audit.MAX_UTC_OFFSET_HOURS)
        locale_str = host_env.get("detectedLocale")
        if utc_offset is not None:
            features["hostUtcOffsetHours"] = float(utc_offset)
            if target_country in COUNTRY_OFFSET_BOUNDS:
                lo, hi = COUNTRY_OFFSET_BOUNDS[target_country]
                tz_mismatch = not (lo <= float(utc_offset) <= hi)
                features["hostTimezoneMismatch"] = tz_mismatch
                if tz_mismatch:
                    _add_signal(
                        signals,
                        "env_host_timezone_mismatch",
                        "environment",
                        "high",
                        18,
                        "本机时差超出参考地区的常见范围",
                        f"本机偏移 UTC{utc_offset:+g}，参考地区 {target_country} 通常为 UTC{lo:+g} 到 UTC{hi:+g}。"
                        "该对照不影响固定的台北时区。",
                    )
        if isinstance(locale_str, str) and locale_str.strip() and target_country in ENGLISH_TARGET_COUNTRIES:
            loc_mismatch = any(marker in locale_str.lower() for marker in CJK_LOCALE_MARKERS)
            features["hostLocaleMismatch"] = loc_mismatch
            if loc_mismatch:
                _add_signal(
                    signals,
                    "env_host_locale_mismatch",
                    "environment",
                    "medium",
                    8,
                    "本机语言和参考地区的常用语言有差异",
                    "语言偏好不能确定用户所在地或账号状态。",
                )

        # Reuse the same three-state observation as the live and saved reports.
        # A cached summary can contain stale labels, including a previous gap.
        footprint_gap = environment_report._footprint_state(
            _mapping(cb.get("localClientFootprints")),
            environment_report.CLI_FOOTPRINTS + environment_report.DESKTOP_FOOTPRINTS,
        )
        features["hostNativeFootprintGap"] = footprint_gap
        if footprint_gap:
            _add_signal(
                signals,
                "env_host_native_footprint",
                "environment",
                "medium",
                10,
                "宿主机存在原生 Claude 客户端痕迹",
                "本机检测到原生 CLI 或 Desktop 痕迹，需避免将其与隔离浏览器会话混用。",
            )

        mcp = _mapping(cb.get("localMcpBridges"))
        counts = [_count(mcp.get(key)) for key in ("claudeCliMcpServerCount", "claudeDesktopMcpServerCount")]
        mcp_count = sum(n for n in counts if n is not None)
        if None not in counts:
            features["localMcpBridgeCount"] = mcp_count
        if mcp_count > 0:
            _add_signal(
                signals,
                "env_local_mcp_bridges",
                "environment",
                "low",
                6,
                "本机配置了全局/本地 MCP 桥接",
                f"至少检测到 {mcp_count} 个本地 MCP 服务配置，调用时可能把宿主机路径或时钟元数据带入会话。",
            )

        net_data = _collected(env_report, "network")
        fail_closed = net_data.get("FailClosedVerified")
        if isinstance(fail_closed, bool):
            features["failClosedVerified"] = fail_closed
            if not fail_closed:
                _add_signal(
                    signals,
                    "env_unverified_fail_closed",
                    "environment",
                    "low",
                    6,
                    "尚未完成本机断网防漏演练",
                    "FailClosedVerified 为 false，无法确认隧道断开瞬间是否完全阻断直连回落。",
                )

        telem = _mapping(_collected(env_report, "claudeLocalData").get("telemetryDirectory"))
        telem_files = _count(telem.get("files"))
        if telem_files is not None:
            features["telemetryFileCount"] = telem_files
            if telem_files > 0:
                _add_signal(
                    signals,
                    "env_telemetry_files_present",
                    "environment",
                    "low",
                    4,
                    "本地遥测目录存在历史文件",
                    f"~/.claude/telemetry 下观测到 {telem_files} 个文件（文件存在不代表已上传，建议核查历史客户端启动环境）。",
                )

    # --- Layer 2: Routing & Xray Vaccess Log ---
    if isinstance(vaccess_summary, dict):
        matches = _count(vaccess_summary.get("claudeMatchedConnections"))
        direct = _count(vaccess_summary.get("directHits"))
        if matches is None or direct is None or direct > matches:
            raise RiskModelError("Inconsistent connection counts in routing log summary.")
        features["vaccessClaudeConnections"] = matches
        features["vaccessDirectHits"] = direct
        if direct > 0:
            _add_signal(
                signals,
                "vaccess_claude_direct_leak",
                "routing_log",
                "high",
                35,
                "代理日志中发现 Claude 生态流量命中 direct 直连",
                f"日志中有 {direct} 次 Claude/Anthropic 生态连接命中了 direct 出站。",
            )

    if isinstance(routing_summary, dict):
        if not all(type(routing_summary.get(key)) is bool for key in ("valid", "hasExplicitProxyFallback")):
            raise RiskModelError("Invalid routing validation summary.")
        features["routingExplicitProxyFallback"] = routing_summary["hasExplicitProxyFallback"]
        narrow = routing_summary.get("profile") == "claude-only"
        if not narrow:
            features["routingValid"] = routing_summary["valid"]
        if not narrow and not routing_summary["valid"]:
            _add_signal(
                signals,
                "routing_validation_failed",
                "routing_log",
                "medium",
                15,
                "路由规则文件未通过安全结构校验",
                "所检路由规则缺少关键生态置顶、IPv6/QUIC 防护或存在不安全直连兜底。",
            )
        elif not narrow and not routing_summary["hasExplicitProxyFallback"]:
            _add_signal(
                signals,
                "routing_missing_proxy_fallback",
                "routing_log",
                "low",
                8,
                "路由规则缺少显式 0-65535 代理兜底",
                "末条未显式声明全端口代理兜底，未命中规则的流量去向依赖客户端默认行为。",
            )

    # --- Layer 3: Account Export Audit ---
    fragility_count = 0
    if isinstance(export_report, dict):
        ts_sum = _mapping(export_report.get("timeSpentSummary"))
        base = _mapping(export_report.get("accountBaseline"))
        tz_status = _export_verdict(export_report, "timezone_date_split")
        tz_conflict = ahead_utc = None
        if (tz_status != "unknown" and not incomplete.intersection({"time_spent", "manifest", "login_history"})
                and ts_sum.get("referenceStatus", "usable") == "usable"):
            ahead = ts_sum.get("aheadOfUtcDetected")
            conflict = ts_sum.get("conflictsWithLoginCountries")
            if type(ahead) is bool and (tz_status is None or ahead == (tz_status == "signal")):
                ahead_utc = ahead
                if type(conflict) is bool and countries and all(countries) and (not conflict or ahead):
                    tz_conflict = conflict
        features["exportTimezoneConflict"] = tz_conflict
        features["exportAheadOfUtc"] = ahead_utc
        if tz_conflict:
            _add_signal(
                signals,
                "export_timezone_date_split",
                "account_export",
                "high",
                35,
                "导出包本地日期与已记录的登录地区存在跨日冲突",
                f"使用记录的本地日期超出已记录登录地区（{', '.join(countries)}）的时差范围。请核对导出清单与记录是否来自同一次导出。",
            )
        elif ahead_utc:
            _add_signal(
                signals,
                "export_timezone_ahead_of_utc",
                "account_export",
                "medium",
                15,
                "导出包本地日期超前于参考 UTC",
                "time_spent.json 中的本地日期早于 UTC 进入下一天。这也可能是正常时差。",
            )

        burst = _mapping(login.get("peakBurst"))
        span_days = _number(login.get("spanDays"), 0, 36600) if "login_history" not in incomplete else None
        os_count = _count(login.get("distinctOsCount"))
        if "distinctOsCount" not in login and isinstance(login.get("osFamilies"), list):
            os_count = len({name for name in login["osFamilies"] if isinstance(name, str)
                            and name.lower() not in export_audit.PLACEHOLDER_VALUES})
        burst_events = _count(burst.get("eventCount"))
        burst_clients = _count(burst.get("distinctClientCount"))
        burst_ips = _count(burst.get("distinctIpCount"))
        features["exportLoginCount"] = _count(login.get("eventCount"))
        features["exportSpanDays"] = span_days
        features["exportPeakBurstEvents"] = burst_events
        features["exportPeakBurstClients"] = burst_clients
        features["exportPeakBurstIps"] = burst_ips
        features["exportPeakBurstSubnets"] = _count(burst.get("distinctSubnetCount"))
        features["exportLifetimeOsCount"] = os_count

        switch_known = _export_verdict(export_report, "rapid_multi_client_switch") in (None, "signal")
        burst_high = switch_known and export_audit._is_switching(
            burst_events or 0, burst_clients or 0, burst_ips or 0)
        lifetime_os_high = switch_known and (os_count or 0) >= 3 and span_days is not None and span_days <= 14.0
        if burst_high:
            _add_signal(
                signals,
                "export_burst_multi_client_switch",
                "account_export",
                "high",
                30,
                "短时窗口内高频多端 / 多网段切换登录",
                f"同一时间窗口内有 {burst_events} 次登录，出现多个客户端或 IP 地址。",
            )
        elif lifetime_os_high:
            _add_signal(
                signals,
                "export_multi_os_short_span",
                "account_export",
                "high",
                22,
                "短期内跨越多类操作系统登录",
                f"在 {span_days} 天内跨越了 {os_count} 类操作系统。",
            )

        mob_count = _count(login.get("mobileNativeEventCount"))
        if _export_verdict(export_report, "mobile_native_exposure") == "unknown":
            mob_count = None
        features["exportMobileNativeCount"] = mob_count
        if mob_count and _export_verdict(export_report, "mobile_native_exposure") in (None, "signal"):
            pts = 18 if mob_count >= 3 else 12
            _add_signal(
                signals,
                "export_mobile_native_exposure",
                "account_export",
                "medium",
                pts,
                "出现移动端登录记录",
                f"共观测到 {mob_count} 次移动端登录。导出数据不能可靠区分原生应用与手机浏览器。",
            )

        # Partial sources cannot establish absence, short spans or whole-period ratios.
        # An observed burst or mobile login remains evidence even if another file was unreadable.
        phone_verified = base.get("phoneVerified")
        if type(phone_verified) is not bool or ("users" in incomplete and not phone_verified):
            phone_verified = None
        conv_count = _count(base.get("conversationsCount")) if "conversations" not in incomplete else None
        unfocused_ratio = _number(ts_sum.get("unfocusedRatio"), 0, 1) if "time_spent" not in incomplete else None
        features["exportPhoneVerified"] = phone_verified
        features["exportConversationsCount"] = conv_count
        features["exportUnfocusedRatio"] = unfocused_ratio

        frag_pts = 0
        frag_notes = []
        if phone_verified is False:
            frag_pts += 8
            fragility_count += 1
            frag_notes.append("未绑定已验证手机号")
        if span_days is not None and span_days <= 14.0:
            frag_pts += 6
            fragility_count += 1
            frag_notes.append(f"可观测登录跨度仅 {span_days} 天")
        if conv_count == 0:
            frag_pts += 4
            fragility_count += 1
            frag_notes.append("对话记录为空（0 条）")
        if unfocused_ratio is not None and unfocused_ratio >= 0.4:
            frag_pts += 4
            fragility_count += 1
            frag_notes.append(f"后台未聚焦占比 {unfocused_ratio:.1%}")
        if _export_verdict(export_report, "account_baseline_profile") not in (None, "signal"):
            frag_pts = fragility_count = 0
        if frag_pts > 0:
            _add_signal(
                signals,
                "export_fragile_baseline",
                "account_export",
                "medium" if fragility_count >= 2 else "low",
                min(frag_pts, 20),
                "账号基础信任基线偏薄",
                "；".join(frag_notes) + "。",
            )

    # --- Compound Amplifiers ---
    high_signals = [s for s in signals if s["severity"] == "high"]
    if len(high_signals) >= 2:
        _add_signal(
            signals,
            "compound_multi_high_convergence",
            "compound",
            "high",
            15,
            "多项高危信号同时叠加",
            f"本次同时观察到 {len(high_signals)} 项高分信号。加分来自本地规则，无法推断平台如何处理。",
        )
    if billing_window == "first_payment_24h" and (high_signals or fragility_count >= 2):
        _add_signal(
            signals,
            "compound_first_payment_window",
            "compound",
            "high",
            20,
            "首笔订阅付款窗口叠加风险放大",
            "用户标注了首次付款窗口，且记录中存在其他信号。无法确认平台是否复核或付款是否与信号有关。",
        )
    elif billing_window == "renewal_24h" and high_signals:
        _add_signal(
            signals,
            "compound_renewal_window",
            "compound",
            "medium",
            10,
            "续费窗口叠加高危信号",
            "续费时间与其他信号重叠。请对照原始账单时间核实，不能据此确定因果关系。",
        )

    raw_score = sum(s["points"] for s in signals)
    score = min(raw_score, 100)
    if score >= 50:
        tier = "high"
        tier_label = "高危叠加预警"
    elif score >= 20:
        tier = "elevated"
        tier_label = "中度预警"
    else:
        tier = "low"
        tier_label = "低可观测摩擦"

    features["observableScore"] = score
    features["observableRawScore"] = raw_score
    features["observableTier"] = tier
    features["triggeredRuleIds"] = [s["id"] for s in signals]

    return {
        "schemaVersion": SCHEMA_VERSION,
        "modelVersion": MODEL_VERSION,
        "calibratedProbability": False,
        "networkCallsMade": 0,
        "scope": (
            "Heuristic v1 offline risk assessment across local environment, routing/logs, "
            "and redacted account export signals. Outputs an explainable friction tier, "
            "NOT a calibrated ban probability."
        ),
        "layersObserved": layers_observed,
        "missingLayers": missing_layers,
        "targetCountry": target_country,
        "observableAssessment": {
            "tier": tier,
            "tierLabel": tier_label,
            "score": score,
            "rawScore": raw_score,
            "maxScore": 100,
            "signalCount": len(signals),
            "highSignalCount": len(high_signals),
        },
        "signals": signals,
        "blindSpots": list(FIXED_BLIND_SPOTS),
        "featureRow": features,
        "layerSummaries": {
            "vaccess": vaccess_summary,
            "routing": routing_summary,
        },
        "disclaimer": (
            "初级规则模型（heuristic-v1）只对本地可观测到的异常摩擦做分级预警，不是经过大样本校准的封号概率模型；"
            "「低可观测摩擦」不代表账号安全，也不覆盖商业 IP 信誉库、支付渠道审核或平台支持地区政策。"
        ),
    }


def append_feature_row_jsonl(target: Path, feature_row: dict) -> Path:
    """Append one redacted feature row to a private local JSONL file (refuses links & cloud sync)."""
    try:
        checked = local_path(target)
        check_ancestors(checked.parent)
        if not checked.parent.is_dir():
            raise RiskModelError("Parent directory for --append-jsonl must already exist.")
        existed = os.path.lexists(checked)
        if existed:
            info = checked_stat(checked)
            if not stat.S_ISREG(info.st_mode):
                raise RiskModelError("JSONL target must be a regular local file.")
        line = (json.dumps(feature_row, ensure_ascii=False, allow_nan=False, separators=(",", ":")) + "\n").encode("utf-8")
        flags = os.O_RDWR | os.O_CREAT | os.O_APPEND | getattr(os, "O_BINARY", 0) | getattr(os, "O_NOFOLLOW", 0)
        fd = os.open(checked, flags, 0o600)
        try:
            opened = os.fstat(fd)
            if not stat.S_ISREG(opened.st_mode):
                raise RiskModelError("JSONL target is not a regular file.")
            if opened.st_size:
                os.lseek(fd, -1, os.SEEK_END)
                if os.read(fd, 1) != b"\n":
                    line = b"\n" + line
            if os.write(fd, line) != len(line):
                raise RiskModelError("Incomplete write of redacted feature row.")
        finally:
            os.close(fd)
        if not existed:
            restrict_private_permissions(checked, is_dir=False)
        return checked
    except RiskModelError:
        raise
    except (OSError, RuntimeError, SnapshotError, ValueError):
        raise RiskModelError("Could not safely append redacted feature row (links and cloud-synced folders are refused).") from None


def format_text_report(report: dict) -> str:
    assess = report["observableAssessment"]
    sev_labels = {"high": "高危", "medium": "中危", "low": "提醒"}
    lines = [
        f"跨层初级风险评估模型（{report['modelVersion']} · 纯本地离线 · 非概率预测）",
        f"已采集证据层：{', '.join(report['layersObserved'])}（未提供：{', '.join(report['missingLayers']) or '无'}）",
        f"轴 1 · 可观测摩擦等级：{assess['tierLabel']}（{assess['tier']}，规则分 {assess['score']}/100，原始分 {assess['rawScore']}，触发 {assess['signalCount']} 条）",
        f"轴 2 · 固定外部盲区：{len(report['blindSpots'])} 项未观测（不计入低风险）",
        "",
    ]
    features = report["featureRow"]
    if (report["layerSummaries"]["routing"] or {}).get("profile") == "claude-only":
        lines.append("识别到 Claude 手机专用规则。清单外直连，不参与全局路由评分。日志只核对清单内目标。")
    pending = [label for field, label in (
        ("hostTimezoneMismatch", "时差与地区"), ("failClosedVerified", "断线保护"),
        ("routingValid", "路由结构"), ("exportTimezoneConflict", "导出日期与地区"),
    ) if features[field] is None]
    if not features["vaccessClaudeConnections"]:
        pending.append("实际出站记录")
    if pending:
        lines.append("待核实（缺少有效证据）  ·  " + "、".join(pending))
    if report["signals"]:
        lines.append("触发规则明细：")
        for idx, sig in enumerate(report["signals"], 1):
            lines.append(f"  {idx}. [{sev_labels[sig['severity']]} +{sig['points']}] {sig['title']}（{sig['layer']} / {sig['id']}）")
            lines.append(f"     {sig['detail']}")
    else:
        lines.append("触发规则明细：已提供证据层中未触发可观测异常规则。")

    lines.append("")
    lines.append("外部盲区（本地离线无法观测，务必单独核对）：")
    for spot in report["blindSpots"]:
        lines.append(f"  - {spot['title']}：{spot['detail']}")
    lines.append("")
    lines.append(f"边界声明：{report['disclaimer']}")
    return "\n".join(lines)


def main(argv=None) -> int:
    tolerate_unencodable_output()
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--env-json", type=Path, help="Existing environment_report.py JSON file.")
    parser.add_argument("--run-env-audit", action="store_true", help="Run offline environment_report.py collection directly.")
    parser.add_argument("--routing-file", type=Path, help="Local v2rayN/v2rayNG routing rule JSON file to inspect.")
    parser.add_argument("--vaccess-log", nargs="+", type=Path, help="One or more local Xray Vaccess*.txt logs to audit.")
    parser.add_argument("--export", nargs="+", type=Path, help="Claude account export .zip/.json files or directory.")
    parser.add_argument("--expected-country", help="Expected 2-letter exit country code (e.g. US) for host timezone checks.")
    parser.add_argument("--billing-window", choices=BILLING_WINDOWS, default="unknown")
    parser.add_argument("--payment-channel", choices=PAYMENT_CHANNELS, default="unknown")
    parser.add_argument("--outcome", choices=OUTCOMES, default="unknown")
    parser.add_argument("--appeal-result", choices=APPEAL_RESULTS, default="unknown")
    parser.add_argument("--case-tag", help="Optional sanitized case tag ([A-Za-z0-9._-], 1-40 chars) for JSONL export.")
    parser.add_argument("--append-jsonl", type=Path, help="Append redacted feature row to a private local JSONL dataset.")
    parser.add_argument("--json", action="store_true", dest="as_json", help="Print the full redacted report as JSON.")
    args = parser.parse_args(argv)

    if args.env_json and args.run_env_audit:
        parser.exit(2, "Error: use either --env-json or --run-env-audit, not both.\n")

    try:
        env_report = None
        if args.env_json:
            env_report = _read_safe_json(args.env_json)
            if not isinstance(env_report, dict):
                raise RiskModelError("Environment report JSON must be an object.")
        elif args.run_env_audit:
            env_report = environment_report.build_report(platform.system())

        routing_summary, vaccess_summary = inspect_routes(args.routing_file, args.vaccess_log)
        export_report = export_audit.audit_export_paths(args.export) if args.export else None

        report = evaluate_risk(
            env_report=env_report,
            vaccess_summary=vaccess_summary,
            routing_summary=routing_summary,
            export_report=export_report,
            expected_country=args.expected_country,
            billing_window=args.billing_window,
            payment_channel=args.payment_channel,
            outcome=args.outcome,
            appeal_result=args.appeal_result,
            case_tag=args.case_tag,
        )
        if args.append_jsonl:
            append_feature_row_jsonl(args.append_jsonl, report["featureRow"])
    except (RiskModelError, export_audit.ExportAuditError) as exc:
        parser.exit(1, f"Error: {exc}\n")

    if args.as_json:
        print(json.dumps(report, ensure_ascii=False, allow_nan=False, indent=2))
    else:
        print(format_text_report(report))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
