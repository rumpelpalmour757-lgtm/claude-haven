#!/usr/bin/env python3
"""Offline static check for the bundled Android v2rayNG Claude routing rule set."""

import argparse
import json
from pathlib import Path
import sys

sys.path.insert(0, str(Path(__file__).resolve().parent.parent))
from build_routing import (
    ANTHROPIC_IPV4_CIDRS,
    ANTHROPIC_IPV6_BLOCK,
    CLAUDE_ECOSYSTEM_DOMAINS,
    unique_json_object,
)
from config_snapshot import SnapshotError, read_named_file
from routing_validation import bypass_message, claude_bypass, validate_ecosystem_priority


FORBIDDEN_TYPO_DOMAINS = frozenset({"domain:claudemcpclient.com", "claudemcpclient.com"})
REQUIRED_LAN_IPS = frozenset({"geoip:private", "100.64.0.0/10"})


def validate_v2rayng_rules(rules):
    if not isinstance(rules, list) or len(rules) < 8:
        raise ValueError("Expected a JSON array of at least 8 Android v2rayNG routing rules.")

    found = {}  # what a rule provides -> position of the last such rule; for "cn" the first
    index = 0
    try:
        for index, rule in enumerate(rules):
            if not isinstance(rule, dict):
                raise ValueError(f"Rule {index + 1} must be a JSON object.")
            if rule.get("enabled") is not True:
                raise ValueError(f"Rule {index + 1} must be enabled.")
            outbound = rule.get("outboundTag")
            if not isinstance(outbound, str) or outbound not in {"proxy", "direct", "block"}:
                raise ValueError(f"Rule {index + 1} has invalid outboundTag.")

            domains = rule.get("domain") or []
            ips = rule.get("ip") or []
            for dom in domains:
                if dom in FORBIDDEN_TYPO_DOMAINS:
                    raise ValueError(f"Rule {index + 1} contains known typo domain: {dom}")

            if outbound == "direct":
                if not domains and not ips:
                    raise ValueError(f"Rule {index + 1} is an unfiltered direct catch-all.")
                if "0.0.0.0/0" in ips or "::/0" in ips or str(rule.get("port", "")) == "0-65535":
                    raise ValueError(f"Rule {index + 1} contains an unsafe direct catch-all.")

            if outbound == "block" and rule.get("network") == "udp" and str(rule.get("port", "")) == "443":
                found["quic"] = index
            if outbound == "block" and set(ANTHROPIC_IPV6_BLOCK).issubset(set(ips)):
                found["ipv6"] = index
            if outbound == "proxy" and set(CLAUDE_ECOSYSTEM_DOMAINS).issubset(set(domains)):
                found["domains"] = index
            if outbound == "proxy" and set(ANTHROPIC_IPV4_CIDRS).issubset(set(ips)):
                found["ipv4"] = index
            if outbound == "direct" and REQUIRED_LAN_IPS.issubset(set(ips)):
                found["lan"] = index
            if outbound == "direct" and ("geosite:cn" in domains or "geoip:cn" in ips):
                found.setdefault("cn", index)
    except TypeError:
        # Only input that used to stop with a traceback ends up here: what passed before still passes.
        raise ValueError(f"Rule {index + 1} has a field of the wrong type, such as a number "
                         "where a list of strings belongs.") from None

    for role, message in (
        ("quic", "Missing UDP/443 QUIC block rule."),
        ("ipv6", "Missing Anthropic IPv6 502 guard block rule."),
        ("domains", f"Missing complete {len(CLAUDE_ECOSYSTEM_DOMAINS)}-item Claude ecosystem proxy rule."),
        ("ipv4", "Missing Anthropic IPv4 CIDR (160.79.104.0/21) proxy rule."),
        ("lan", "Missing local LAN + 100.64.0.0/10 direct IP rule."),
    ):
        if role not in found:
            raise ValueError(message)
    if max(found["ipv6"], found["domains"], found["ipv4"]) >= found.get("cn", len(rules)):
        raise ValueError("Claude ecosystem, IPv4 CIDR, and IPv6 guard rules must precede domestic direct rules.")

    bypass = claude_bypass(rules)
    if bypass:
        raise ValueError(bypass_message(bypass))

    last = rules[-1]
    if str(last.get("port", "")) == "0-65535" and last.get("outboundTag") != "proxy":
        raise ValueError("Final catch-all rule must route port 0-65535 to proxy.")
    validate_ecosystem_priority(rules)
    return len(rules)


def read_safe_json(path: Path):
    data = read_named_file(path, 1024 * 1024, "Rule file must be a regular local file under 1 MiB.")
    return json.loads(data.decode("utf-8-sig"), object_pairs_hook=unique_json_object)


def main(argv=None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("rule_file", type=Path)
    args = parser.parse_args(argv)
    try:
        count = validate_v2rayng_rules(read_safe_json(args.rule_file))
    except RecursionError:
        parser.exit(1, "FAIL: Rule file is nested too deeply.\n")
    except (OSError, SnapshotError, TypeError, UnicodeError, ValueError) as exc:
        parser.exit(1, f"FAIL: {exc}\n")
    print(
        f"PASS: {count} rules; found UDP/443 block, Anthropic IPv6 guard, "
        f"{len(CLAUDE_ECOSYSTEM_DOMAINS)}-item Claude proxy rule, IPv4 CIDR proxy rule and LAN direct rule. "
        "Structural check only: rules are not compared one by one with the bundled file, "
        "and no explicit fallback rule is required."
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
