"""Shared structural checks for local v2rayN and v2rayNG ecosystem rule arrays."""

import ipaddress

from build_routing import ANTHROPIC_IPV4_CIDRS, ANTHROPIC_IPV6_BLOCK, CLAUDE_ECOSYSTEM_DOMAINS


_METADATA = {"remarks", "enabled", "outboundTag"}


def has_explicit_proxy_fallback(rules):
    """Only the enabled, unconditional final rule can provide the explicit fallback."""
    if not isinstance(rules, list) or not rules or not isinstance(rules[-1], dict):
        return False
    last = rules[-1]
    return (last.get("enabled") is True and last.get("outboundTag") == "proxy"
            and last.get("port") == "0-65535" and last.keys() - _METADATA == {"port"})


# Fields that make a rule apply to part of the traffic only.
NARROWING_FIELDS = ("protocol", "source", "sourceIP", "sourcePort", "localIP", "localPort", "user", "inboundTag",
                    "attrs", "process", "vlessRoute")
# Hosts behind "keyword:browser-intake", for conditions as short as "domain:eu".
KEYWORD_HOSTS = ("browser-intake-datadoghq.com", "browser-intake-datadoghq.eu")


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


def validate_ecosystem_priority(rules):
    """Check the two supported ordered prefixes, allowing custom rules after them.

    A rule with additional selectors does not establish unconditional coverage.
    Missing final fallback is a separate observation for older clients.
    """
    _validate_fields(rules)
    _validate_prefix(rules)


def _audit_rule(rule):
    """Normalize equivalent legacy selectors without changing the input or the fallback."""
    if not isinstance(rule, dict):
        return rule
    rule = rule.copy()
    if rule.get("outboundTag") == "direct":
        for key in ("domain", "ip"):
            if isinstance(rule.get(key), str):
                rule[key] = [part.strip() for part in rule[key].split(",")]
    elif "domain" in rule or "ip" in rule:
        if rule.get("port") in ("0-65535", "1-65535"):
            del rule["port"]
        network = rule.get("network")
        if isinstance(network, str):
            network = network.split(",")
        if (isinstance(network, list) and len(network) == 2 and all(isinstance(v, str) for v in network)
                and {v.strip().lower() for v in network} == {"tcp", "udp"}):
            del rule["network"]
    return rule


def validate_audit_rules(rules):
    """Audit custom desktop imports. Mobile packages still require a literal ordered prefix."""
    if not isinstance(rules, list):
        raise ValueError("Expected a rule array.")
    normalized = [_audit_rule(rule) for rule in rules]
    _validate_fields(normalized)
    # Check every direct rule in its actual position before comparing the
    # four mandatory rules. Only unrelated direct entries may interleave.
    bypass = claude_bypass(normalized)
    if bypass:
        raise ValueError(bypass_message(bypass))
    _validate_prefix([rule for rule in normalized if rule["outboundTag"] != "direct"])


def _validate_fields(rules):
    if not isinstance(rules, list):
        raise ValueError("Expected a rule array.")
    for i, rule in enumerate(rules, 1):
        if not isinstance(rule, dict) or rule.get("enabled") is not True:
            raise ValueError(f"Rule {i} must be an enabled object.")
        tag = rule.get("outboundTag")
        if tag not in ("proxy", "direct", "block"):
            raise ValueError(f"Rule {i} has an invalid outboundTag.")
        for key in ("ip", "domain"):
            if key in rule:
                items = rule[key]
                if (not isinstance(items, list) or not items
                        or any(not isinstance(item, str) or not item.strip() for item in items)):
                    raise ValueError(f"Rule {i} has a field of the wrong type. Expected a list of strings.")
        if "network" in rule and rule["network"] not in ("udp", "tcp", "tcp,udp", "udp,tcp"):
            raise ValueError(f"Rule {i} has an invalid network.")
        if "port" in rule and (type(rule["port"]) not in (int, str) or not str(rule["port"]).strip()):
            raise ValueError(f"Rule {i} has an invalid port.")
        if any(item in ("domain:claudemcpclient.com", "claudemcpclient.com") for item in rule.get("domain", ())):
            raise ValueError(f"Rule {i} contains a known typo domain.")
        if tag == "direct" and (
                not (rule.get("domain") or rule.get("ip")) or rule.get("port") == "0-65535"
                or any(item in ("0.0.0.0/0", "::/0") for item in rule.get("ip", ()))):
            raise ValueError(f"Rule {i} contains a direct catch-all.")
        if rule.get("port") == "0-65535" and rule.keys() - _METADATA == {"port"}:
            if i != len(rules) or tag != "proxy":
                raise ValueError("An unconditional all-port rule must be the final proxy fallback.")


def _validate_prefix(rules):
    if not isinstance(rules, list) or len(rules) < 4:
        raise ValueError("Expected a rule array with the four ecosystem rules first.")
    quic = rules[0]
    if (quic.keys() - _METADATA != {"network", "port"} or quic["outboundTag"] != "block"
            or quic["network"] != "udp" or str(quic["port"]) != "443"):
        raise ValueError("An unconditional UDP/443 block must be first.")

    # Desktop puts the IPv6 guard before the domain rule. Android puts it after
    # the domain and IPv4 rules. Never search beyond the prefix for replacements.
    if rules[1]["outboundTag"] == "block":
        ipv6, domains, ipv4 = rules[1:4]
    else:
        domains, ipv4, ipv6 = rules[1:4]
    for rule, tag, field, expected in (
        (domains, "proxy", "domain", CLAUDE_ECOSYSTEM_DOMAINS),
        (ipv4, "proxy", "ip", ANTHROPIC_IPV4_CIDRS),
        (ipv6, "block", "ip", ANTHROPIC_IPV6_BLOCK),
    ):
        if (rule["outboundTag"] != tag or rule.keys() - _METADATA != {field}
                or not set(expected).issubset(rule[field])):
            raise ValueError("Ecosystem rules must have their required selectors, actions and priority.")
        # A broader address list could intercept traffic reserved for the next rule.
        if field == "ip" and set(rule[field]) != set(expected):
            raise ValueError("Do not mix other networks into an ecosystem address rule.")
