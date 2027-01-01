"""Opt-in, bounded sampling of example.com reachability across network changes.

The only persistent observations are fixed IPv4/IPv6 outcome codes in order
and Wi-Fi comparison counts. In particular, neither the link comparison token
nor endpoint addresses, input duration or timestamps leave the collector.
"""

from collections import Counter
from time import monotonic, sleep, time as wall_now

import live_network as live
from wifi_observation import observe_tunnel_token, observe_wifi, windows_tunnel_unchanged


MIN_SECONDS = 10
MAX_SECONDS = 300
INTERVAL = 3
MAX_SAMPLES = MAX_SECONDS // INTERVAL
_FIELDS = {"schema", "end", "samples", "wifiSeen", "wifiChanges"}
_PARTIAL_FIELDS = _FIELDS | {"partial"}


def _read_tunnel(poll):
    """Check the deadline on both sides of each potentially slow adapter read."""
    if poll() is None:
        return None, None
    token = observe_tunnel_token()
    return token, poll()


def _probe_round(row, tunnel, poll):
    """Fill in order so cancellation during IPv6 preserves the IPv4 result."""
    addresses = live._resolve()
    if addresses.get("dns_timeout") is True:
        # A completed resolution timeout counts even if it used the remaining time.
        row.update(dict.fromkeys(live.FAMILIES, "dns_timeout"))
        return
    for family in live.FAMILIES:
        if poll() is None:
            return
        if family not in addresses:
            row[family] = "no_address"
            continue
        # DNS or the previous TLS connection may have spanned a link change.
        unchanged = windows_tunnel_unchanged(tunnel)
        if poll() is None or not unchanged:
            return
        row[family] = live._connect(addresses[family])


def collect(seconds, *, on_sample=None, cancelled=None, on_ready=None):
    """Sample explicitly. Caller discloses the network request before opting in.

    Notify on_sample(count) with a number only. Call on_ready() once after
    a verified TLS connection on an unchanged link, if another round is scheduled.
    Poll cancelled() between bounded I/O calls and while waiting. Never catch up with a burst of probes.
    An operation already in progress may finish after the sampling deadline.
    """
    if (type(seconds) is not int or not MIN_SECONDS <= seconds <= MAX_SECONDS
            or any(fn is not None and not callable(fn) for fn in (on_sample, on_ready, cancelled))):
        raise ValueError("Invalid network monitoring duration or callback")
    raw = {"schema": 1, "end": "complete", "samples": [], "wifiSeen": 0, "wifiChanges": 0}
    previous = None
    initial_tunnel = None
    row = {}
    start_mono, start_wall = monotonic(), wall_now()
    lowest_drift = 0.0
    next_start = next_dns = finished_at = start_mono
    deadline = next_start + seconds
    next_link_check = next_start + 0.4
    missed = False

    def poll(*, between_rounds=False):
        """Return the current time while sampling can continue."""
        nonlocal missed, lowest_drift
        if cancelled is not None and cancelled():
            raw["end"] = "cancelled"
            return None
        now = monotonic()
        # A suspend can pause the interval clock. A forward clock adjustment
        # is indistinguishable, so stop conservatively, never claim a cause.
        # Wall time cannot extend the deadline and never enters the report.
        # A backward correction must not mask the next suspend.
        drift = (wall_now() - start_wall) - (now - start_mono)
        lowest_drift = min(lowest_drift, drift)
        if drift - lowest_drift >= INTERVAL:
            if not between_rounds or next_start < deadline:
                raw["end"] = "incomplete"
            return None
        # Include callback time and waits, even if they crossed the deadline.
        # Do not charge active probe time or expect a round after the cutoff.
        if (between_rounds and next_start < deadline
                and (now >= deadline or now - max(next_start, finished_at) >= INTERVAL)):
            missed = True
        return now if now < deadline else None

    def wait_until(due, *, between_rounds=False):
        nonlocal next_link_check
        while (now := poll(between_rounds=between_rounds)) is not None:
            if now >= due:
                return now
            if now >= next_link_check:
                if not windows_tunnel_unchanged(initial_tunnel):
                    raw["end"] = "incomplete"
                    break
                next_link_check = monotonic() + 0.4
            else:
                sleep(min(0.2, due - now, deadline - now))
        return None

    try:
        while (now := wait_until(next_start, between_rounds=True)) is not None:
            next_start = now + INTERVAL
            # Incomplete rounds must not turn earlier successful samples green.
            raw["end"] = "incomplete"
            wifi = observe_wifi()
            # A slow local read can bunch consecutive DNS probes together.
            # Wait out the previous probe interval before the fresh adapter check.
            if next_dns > now and wait_until(next_dns) is None:
                break
            # Compare the whole set, not just "any tunnel up". A second VPN
            # can otherwise hide a disappearing adapter. Never persist tokens.
            before, observed_at = _read_tunnel(poll)
            if observed_at is None:
                break
            if not raw["samples"]:
                initial_tunnel = before
            elif before != initial_tunnel:
                # Do not start another DNS request on a changed path.
                break
            next_dns = observed_at + INTERVAL
            if next_dns >= deadline:
                next_start = deadline
            row = {}
            _probe_round(row, initial_tunnel, poll)
            if len(row) < len(live.FAMILIES):
                break
            raw["samples"].append(row)
            if wifi is not None:
                raw["wifiSeen"] += 1
                if previous is not None and previous != wifi:
                    raw["wifiChanges"] += 1
                previous = wifi
            # Keep the completed observations even if the link vanished during
            # TLS. A consistently observed non-tunnel link (b"") is also valid.
            after, finished_at = _read_tunnel(poll)
            same_reading = finished_at is not None and after == initial_tunnel
            if same_reading and initial_tunnel is not None:
                raw["end"] = "complete"
            if on_sample is not None:
                on_sample(len(raw["samples"]))
            if not same_reading:
                break
            if (on_ready is not None and raw["end"] == "complete"
                    and next_start < deadline and "tls" in row.values()):
                if poll(between_rounds=True) is None:
                    break
                if not missed:
                    on_ready()
                    on_ready = None
    except KeyboardInterrupt:
        raw["end"] = "cancelled"
    if missed and raw["end"] == "complete":
        raw["end"] = "incomplete"
    # Keep the finished IPv4 outcome even if the cutoff occurs before IPv6
    # or the user cancels during IPv6. Do not count a partial round as complete.
    if len(row) == 1:
        raw["partial"] = row
    return raw


def _valid(raw):
    if not isinstance(raw, dict) or raw.keys() not in (_FIELDS, _PARTIAL_FIELDS):
        return False
    rows, seen, changes = raw["samples"], raw["wifiSeen"], raw["wifiChanges"]
    if (type(raw["schema"]) is not int or raw["schema"] != 1
            or raw["end"] not in ("complete", "cancelled", "incomplete")
            or not isinstance(rows, list) or len(rows) > MAX_SAMPLES
            or type(seen) is not int or not 0 <= seen <= len(rows)
            or type(changes) is not int or not 0 <= changes <= max(0, seen - 1)):
        return False
    if "partial" in raw:
        part = raw["partial"]
        if (raw["end"] == "complete" or len(rows) >= MAX_SAMPLES
                or not isinstance(part, dict) or part.keys() != {"ipv4"}
                or part["ipv4"] not in live.RESULTS or part["ipv4"] == "dns_timeout"):
            return False
    return all(isinstance(row, dict) and len(row) == 2 and live._valid(row) for row in rows)


def measured(raw):
    return _valid(raw) and bool(raw["samples"] or raw.get("partial"))


def samples(raw):
    """Bounded, ordered, private status strips with no clocks or identifiers."""
    if not _valid(raw):
        return []
    result = [dict(row) for row in raw["samples"]]
    if "partial" in raw:
        result.append(dict(raw["partial"], ipv6="not_measured"))
    return result


def baseline(raw):
    """Reuse the first observation for the ordinary DNS/IPv6 checks."""
    return dict(raw["samples"][0]) if _valid(raw) and raw["samples"] else None


def live_observations(report):
    """Restore a missing first-sample copy, without overriding contradictory evidence."""
    if "liveNetwork" in report:
        return report["liveNetwork"]
    first = baseline(report.get("networkMonitor"))
    return {"schema": 1, "baseline": first} if first else None


def conflicts(report):
    """The monitor and baseline in a saved session must describe the same first sample."""
    if "networkMonitor" not in report or "liveNetwork" not in report:
        return False
    first = baseline(report["networkMonitor"])
    raw = report["liveNetwork"]
    return (first is None or not isinstance(raw, dict) or type(raw.get("schema")) is not int
            or raw["schema"] != 1 or raw.get("baseline") != first
            or "wifi" in raw or "disconnect" in raw)


def _assess(raw):
    """Validate once and keep the actual ordered outcomes behind the verdict."""
    if raw is None:
        return "not_measured", None
    if not _valid(raw):
        return "insufficient", None
    outcomes = {family: [row[family] for row in raw["samples"]] for family in live.FAMILIES}
    if "partial" in raw:
        outcomes["ipv4"].append(raw["partial"]["ipv4"])
    if raw["end"] == "cancelled":
        return "cancelled", outcomes
    states = set()
    for values in outcomes.values():
        seen = set()
        for value in values:
            if value == "denied" and "tls" in seen:
                return "denied", outcomes
            seen.add(value)
        states.update(seen)
    for code in ("timeout", "dns_timeout"):
        if code in states:
            return code, outcomes
    if states - {"tls"}:
        return "unavailable", outcomes
    if len(raw["samples"]) < 3 or raw["end"] != "complete":
        return "insufficient", outcomes
    return "stable", outcomes


def reason(raw):
    """Fixed codes for the separate share sheet. Saved verdicts are never inputs."""
    return _assess(raw)[0]


def _family_summary(values):
    if not values:
        return "未实测"
    counts = Counter(values)
    successes = counts["tls"]
    if counts["no_address"] == len(values):
        return "无可测地址"
    result = f"{successes}/{len(values)} 轮连接成功"
    for code, label in (("timeout", "超时"), ("denied", "本机拒绝"), ("dns_timeout", "解析超时"),
                        ("no_address", "无可测地址"), ("unavailable", "连接未完成"), ("unverified", "证书未验证")):
        if counts[code]:
            result += f"，{label} {counts[code]} 轮"
    if values[0] == values[-1] == "tls" and successes < len(values):
        result += "，中途异常，末轮恢复"
    return result


def evaluate(raw):
    """Recompute one continuity verdict offline, never a leak or routing verdict."""
    code, outcomes = _assess(raw)
    if code == "not_measured":
        return "unknown", "未启用持续网络体检。"
    if outcomes is None:
        return "unknown", "持续体检记录不完整或相互矛盾。"
    status, explanation = {
        "cancelled": ("unknown", "已取消持续体检。"),
        "insufficient": ("unknown", "采样不足三轮、探测未完成或中途停顿，或隧道状态有变化或无法确认。"),
        "timeout": ("unknown", "采样出现超时，无法确认原因。"),
        "dns_timeout": ("unknown", "域名解析超时，该轮没有发起连接。"),
        "unavailable": ("unknown", "未能在每轮确认 IPv4 和 IPv6 均可用。"),
        "denied": ("gap", "此前可用的连接在后续采样中被本机明确拒绝。"),
        "stable": ("pass", "各轮 IPv4 和 IPv6 均完成了加密连接。"),
    }[code]
    if not outcomes["ipv4"]:
        return status, explanation
    if "partial" in raw:
        explanation += "末轮未完成，IPv6 未实测。"
    elif raw["end"] == "incomplete" and code != "insufficient":
        explanation += "本次采样未完整结束，无法确认全程状态。"
    counts = "。".join(
        f"{label} {_family_summary(outcomes[family])}" for label, family in zip(("IPv4", "IPv6"), live.FAMILIES)
    )
    if raw["wifiSeen"] < 2:
        wifi = "无法比较 Wi-Fi。"
    else:
        wifi = f"可比较的 Wi-Fi 记录中观察到 {raw['wifiChanges']} 次变化。"
    blind = len(raw["samples"]) - raw["wifiSeen"]
    if raw["wifiSeen"] and blind:
        wifi += f"另有 {blind} 轮未读到 Wi-Fi，无法判断是否变化。"
    return status, f"{explanation}{counts}。{wifi}轮次之间可能漏测，无法证明流量路径或断线保护。"
