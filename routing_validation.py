"""Shared structural checks for local v2rayN and v2rayNG ecosystem rule arrays."""

from build_routing import ANTHROPIC_IPV4_CIDRS, ANTHROPIC_IPV6_BLOCK, CLAUDE_ECOSYSTEM_DOMAINS


_METADATA = {"remarks", "enabled", "outboundTag"}


def has_explicit_proxy_fallback(rules):
    """Only the enabled, unconditional final rule can provide the explicit fallback."""
    if not isinstance(rules, list) or not rules or not isinstance(rules[-1], dict):
        return False
    last = rules[-1]
    return (last.get("enabled") is True and last.get("outboundTag") == "proxy"
            and last.get("port") == "0-65535" and last.keys() - _METADATA == {"port"})


def validate_ecosystem_priority(rules):
    """Check the two supported ordered prefixes, allowing custom rules after them.

    A rule with additional selectors does not establish unconditional coverage.
    Missing final fallback is a separate observation for older clients.
    """
    if not isinstance(rules, list) or len(rules) < 4:
        raise ValueError("Expected a rule array with the four ecosystem rules first.")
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
