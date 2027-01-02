"""Offline check of the three bundled Claude-only mobile files, independent of full tunnel rules."""

import hashlib
import ipaddress
import json
from pathlib import Path
import sys

HERE = Path(__file__).resolve().parent
if __name__ == "__main__":
    sys.path.insert(0, str(HERE.parent))
from config_snapshot import SnapshotError, read_named_file


ANDROID = "android-v2rayng-claude-only.json"
QR = "android-v2rayng-claude-only-qr.png"
IOS = "shadowrocket-claude-only.conf"

# Keep the dedicated names from claude-doh-domains.txt. Shared services stay out.
DOMAINS = (
    "claude.ai", "claude.com", "clau.de", "anthropic.com", "claudeusercontent.com",
    "claudemcpcontent.com", "claude.site", "claude.fedstart.com",
)
# https://platform.claude.com/docs/en/api/ip-addresses (inbound, not webhooks)
INBOUND = ("160.79.104.0/23", "153.61.224.0/22", "2607:6bc0::/48")
_NETWORKS = tuple(ipaddress.ip_network(item) for item in INBOUND)


def matches_target(host):
    name = host.lower().rstrip(".")
    try:
        address = ipaddress.ip_address(name)
    except ValueError:
        return any(name == suffix or name.endswith("." + suffix) for suffix in DOMAINS)
    return any(address in network for network in _NETWORKS)

# Pin the two together. Regenerate as byte-mode QR (EC M, 8 px, border 4),
# decode independently and compare byte-for-byte with ANDROID before repinning.
PAIR_SHA256 = "210aa361db96572f22f00cda67bc4c390a2debc3ff446e20549737028659c70f"


def android_rules():
    rules = [
        {"remarks": "Claude domains", "domain": ["domain:" + host for host in DOMAINS],
         "outboundTag": "proxy", "enabled": True},
        {"remarks": "Claude inbound", "ip": list(INBOUND), "outboundTag": "proxy", "enabled": True},
        {"remarks": "Other traffic", "port": "0-65535", "outboundTag": "direct", "enabled": True},
    ]
    return json.dumps(rules, separators=(",", ":")).encode("ascii")


def ios_profile():
    lines = [
        "# Select one fixed proxy in Shadowrocket. Other destinations go direct.",
        "[General]", "ipv6 = true", "udp-policy-not-supported-behaviour = REJECT", "",
        "[Rule]",
        *(f"DOMAIN-SUFFIX,{host},PROXY" for host in DOMAINS),
        *(f"IP-CIDR{'6' if ':' in network else ''},{network},PROXY,no-resolve" for network in INBOUND),
        "FINAL,DIRECT", "",
    ]
    return "\n".join(lines).encode("ascii")


def verified_qr(directory=HERE):
    """Require canonical files. Never print contents or paths on failure."""
    def read(name):
        try:
            return read_named_file(directory / name, 1024 * 1024, "invalid rule file")
        except (OSError, RuntimeError, ValueError, SnapshotError):
            raise ValueError(f"Cannot read the bundled {name}.") from None

    rules = read(ANDROID)
    if rules != android_rules():
        raise ValueError("Unexpected v2rayNG Claude-only rules.")
    if read(IOS).replace(b"\r\n", b"\n") != ios_profile():
        raise ValueError("Unexpected Shadowrocket Claude-only rules.")
    image = read(QR)
    if hashlib.sha256(rules + b"\x00" + image).hexdigest() != PAIR_SHA256:
        raise ValueError("Unexpected Claude-only QR and rule pair.")
    return image


def validate_bundle(directory=HERE):
    verified_qr(directory)


if __name__ == "__main__":
    try:
        validate_bundle()
    except ValueError as exc:
        sys.exit(f"FAIL: {exc}")
    print("PASS: Claude-only Android rules, QR pair and iOS template. Other destinations go direct.")
