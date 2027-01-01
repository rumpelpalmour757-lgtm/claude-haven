#!/usr/bin/env python3
"""Offline static check for the bundled Android v2rayNG Claude routing rule set."""

import argparse
import ipaddress
import json
import os
from pathlib import Path
import stat
import sys

sys.path.insert(0, str(Path(__file__).resolve().parent.parent))
from build_routing import (
    ANTHROPIC_IPV4_CIDRS,
    ANTHROPIC_IPV6_BLOCK,
    CLAUDE_ECOSYSTEM_DOMAINS,
    unique_json_object,
)
from config_snapshot import SnapshotError, checked_stat, local_path


FORBIDDEN_TYPO_DOMAINS = frozenset({"domain:claudemcpclient.com", "claudemcpclient.com"})
# Fields that make a rule apply to part of the traffic only.
NARROWING_FIELDS = ("protocol", "source", "sourceIP", "sourcePort", "localIP", "localPort", "user", "inboundTag",
                    "attrs", "process", "vlessRoute")
# Hosts behind "keyword:browser-intake", for conditions as short as "domain:eu".
KEYWORD_HOSTS = ("browser-intake-datadoghq.com", "browser-intake-datadoghq.eu")
REQUIRED_LAN_IPS = frozenset({"geoip:private", "100.64.0.0/10"})


def _conditions(value):
    """Entries of a "domain" or "ip" field. Xray also takes one string with commas in it."""
    if isinstance(value, str):
        value = value.split(",")
    elif not isinstance(value, (list, tuple, type(None))):
        value = [value]  # damaged: counts as "may be Claude" below
    return [str(entry).strip() for entry in value or ()]


def _domain_may_be_claude(entry):
    """Could a host of the Claude ecosystem match this Xray domain condition?"""
    kind, colon, value = entry.casefold().partition(":")
    if kind not in {"domain", "full"} or not colon:
        # Lists and regular expressions cannot be looked into here, and a keyword such as "api" or
        # "console" matches hosts that no list of names is complete for. Names without a dot and the
        # private list are never Claude.
        return kind != "dotless" and entry.casefold() != "geosite:private"
    names = [name.partition(":")[2] for name in CLAUDE_ECOSYSTEM_DOMAINS if name.startswith("domain:")]
    keywords = [name.partition(":")[2] for name in CLAUDE_ECOSYSTEM_DOMAINS if name.startswith("keyword:")]
    return (any(word in value for word in keywords)
            or any(value == name or value.endswith("." + name) for name in names)
            or (kind == "domain" and any(name.endswith("." + value) for name in (*names, *KEYWORD_HOSTS))))


def _ip_kind(entry):
    """"private", "claude" (an Anthropic address), "other" (some public range) or "unknown" (a list)."""
    try:
        network = ipaddress.ip_network(entry, strict=False)
    except ValueError:
        return "private" if entry.casefold() == "geoip:private" else "unknown"
    if any(network.version == own.version and network.overlaps(own)
           for own in map(ipaddress.ip_network, ANTHROPIC_IPV4_CIDRS + ANTHROPIC_IPV6_BLOCK)):
        return "claude"
    shared = network.version == 4 and network.subnet_of(ipaddress.ip_network("100.64.0.0/10"))
    return "private" if network.is_private or network.is_multicast or shared else "other"


def _covers_all_traffic(rule):
    """False when the rule has a further condition, so that some Claude traffic passes it by."""
    network = rule.get("network") or "tcp,udp"
    if isinstance(network, str):
        network = network.split(",")
    return (str(rule.get("port") or "0-65535") in ("0-65535", "1-65535")
            and isinstance(network, list) and {"tcp", "udp"} <= {str(part).strip().lower() for part in network}
            and not any(rule.get(field) for field in NARROWING_FIELDS))


def claude_bypass(rules):
    """Number (from 1) of a direct rule that can catch Claude traffic before the Claude rules, or None.

    Xray uses the first rule that matches, so the Claude rules only protect what reaches them.
    """
    domains_done, ips_done = False, set()
    for number, rule in enumerate(rules, 1):
        outbound = rule.get("outboundTag")
        domains, ips = _conditions(rule.get("domain")), _conditions(rule.get("ip"))
        if outbound == "direct":
            kinds = set(map(_ip_kind, ips))
            if domains:  # with "ip" as well, both have to match, and no Claude host has a private address
                caught = not domains_done and any(map(_domain_may_be_claude, domains)) and (not ips or kinds != {"private"})
            else:
                # A public range that is not Anthropic's may still serve Claude's partners (a CDN);
                # that cannot be seen offline and is left out on purpose.
                caught = (len(ips_done) < 2 and kinds & {"claude", "unknown"}) or (not domains_done and "unknown" in kinds)
            if caught:
                return number
        # Xray wants every condition of a rule to match, so a narrowed Claude rule protects nothing below it.
        if (domains and ips) or not _covers_all_traffic(rule):
            continue
        if outbound == "proxy" and set(CLAUDE_ECOSYSTEM_DOMAINS).issubset(domains):
            domains_done = True
        if outbound == "proxy" and set(ANTHROPIC_IPV4_CIDRS).issubset(ips):
            ips_done.add("IPv4")
        if outbound == "block" and set(ANTHROPIC_IPV6_BLOCK).issubset(ips):
            ips_done.add("IPv6")
    return None


def bypass_message(number):
    return (f"Rule {number} sends traffic direct before the Claude rules and can catch Claude "
            "(or uses a list this check cannot look into). Move it below the Claude rules; a Claude rule "
            "that has a port, network, protocol or similar condition does not count as one.")


def validate_v2rayng_rules(rules):
    if not isinstance(rules, list) or len(rules) < 8:
        raise ValueError("Expected a JSON array of at least 8 Android v2rayNG routing rules.")

    udp443_idx = None
    v6_guard_idx = None
    claude_dom_idx = None
    claude_v4_idx = None
    lan_ip_idx = None
    cn_idx = None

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
                udp443_idx = index
            if outbound == "block" and set(ANTHROPIC_IPV6_BLOCK).issubset(set(ips)):
                v6_guard_idx = index
            if outbound == "proxy" and set(CLAUDE_ECOSYSTEM_DOMAINS).issubset(set(domains)):
                claude_dom_idx = index
            if outbound == "proxy" and set(ANTHROPIC_IPV4_CIDRS).issubset(set(ips)):
                claude_v4_idx = index
            if outbound == "direct" and REQUIRED_LAN_IPS.issubset(set(ips)):
                lan_ip_idx = index
            if outbound == "direct" and ("geosite:cn" in domains or "geoip:cn" in ips):
                if cn_idx is None:
                    cn_idx = index
    except TypeError:
        # Only input that used to stop with a traceback ends up here: what passed before still passes.
        raise ValueError(f"Rule {index + 1} has a field of the wrong type, such as a number "
                         "where a list of strings belongs.") from None

    if udp443_idx is None:
        raise ValueError("Missing UDP/443 QUIC block rule.")
    if v6_guard_idx is None:
        raise ValueError("Missing Anthropic IPv6 502 guard block rule.")
    if claude_dom_idx is None:
        raise ValueError(f"Missing complete {len(CLAUDE_ECOSYSTEM_DOMAINS)}-item Claude ecosystem proxy rule.")
    if claude_v4_idx is None:
        raise ValueError("Missing Anthropic IPv4 CIDR (160.79.104.0/21) proxy rule.")
    if lan_ip_idx is None:
        raise ValueError("Missing local LAN + 100.64.0.0/10 direct IP rule.")
    if cn_idx is not None:
        if not (v6_guard_idx < cn_idx and claude_dom_idx < cn_idx and claude_v4_idx < cn_idx):
            raise ValueError("Claude ecosystem, IPv4 CIDR, and IPv6 guard rules must precede domestic direct rules.")

    bypass = claude_bypass(rules)
    if bypass:
        raise ValueError(bypass_message(bypass))

    last = rules[-1]
    if str(last.get("port", "")) == "0-65535" and last.get("outboundTag") != "proxy":
        raise ValueError("Final catch-all rule must route port 0-65535 to proxy.")
    return len(rules)


def read_safe_json(path: Path):
    raw_local = local_path(path)
    checked_stat(raw_local)
    resolved_parent = local_path(raw_local.parent.resolve())
    safe_path = resolved_parent / raw_local.name
    info = checked_stat(safe_path)
    if not stat.S_ISREG(info.st_mode) or info.st_size > 1024 * 1024:
        raise ValueError("Rule file must be a regular local file under 1 MiB.")
    flags = os.O_RDONLY | getattr(os, "O_BINARY", 0) | getattr(os, "O_NOFOLLOW", 0)
    fd = os.open(safe_path, flags)
    try:
        if not stat.S_ISREG(os.fstat(fd).st_mode):
            raise ValueError("Rule file is not a regular file.")
        with os.fdopen(fd, "rb") as stream:
            fd = -1
            text = stream.read(1024 * 1024 + 1).decode("utf-8-sig")
            return json.loads(text, object_pairs_hook=unique_json_object)
    finally:
        if fd >= 0:
            os.close(fd)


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
