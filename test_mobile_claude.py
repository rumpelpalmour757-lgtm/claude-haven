"""The narrow mobile presets intentionally differ from the full-tunnel presets."""

import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

from mobile import validate_claude_only as mobile


class MobileClaudeTests(unittest.TestCase):
    def test_defaults_pass_offline_in_both_entry_points(self):
        mobile.validate_bundle()
        result = subprocess.run([sys.executable, "-B", mobile.__file__], timeout=10,
                                capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("PASS", result.stdout)

    def test_only_first_party_and_inbound_addresses_then_direct(self):
        rules = json.loads((mobile.HERE / mobile.ANDROID).read_bytes())
        self.assertEqual(len(rules), 3)
        domains, addresses, fallback = rules
        self.assertTrue(all(r["enabled"] is True for r in rules))
        self.assertEqual([r["outboundTag"] for r in rules], ["proxy", "proxy", "direct"])
        self.assertEqual(fallback["port"], "0-65535")
        self.assertEqual(set(domains["domain"]), {
            "domain:claude.ai", "domain:claude.com", "domain:clau.de", "domain:anthropic.com",
            "domain:claudeusercontent.com", "domain:claudemcpcontent.com",
            "domain:claude.site", "domain:claude.fedstart.com",
        })
        self.assertEqual(set(addresses["ip"]), {
            "160.79.104.0/23", "153.61.224.0/22", "2607:6bc0::/48",
        })
        for rule in rules:
            self.assertNotIn("network", rule)
        profile = (mobile.HERE / mobile.IOS).read_text("ascii")
        self.assertIn("udp-policy-not-supported-behaviour = REJECT", profile)
        self.assertEqual(profile.split("[Rule]\n")[1].splitlines(), [
            *("DOMAIN-SUFFIX," + d.removeprefix("domain:") + ",PROXY" for d in domains["domain"]),
            *(("IP-CIDR6" if ":" in ip else "IP-CIDR") + "," + ip + ",PROXY,no-resolve"
              for ip in addresses["ip"]),
            "FINAL,DIRECT",
        ])

    def test_wrong_order_shared_domains_or_mismatched_qr_are_rejected(self):
        with tempfile.TemporaryDirectory() as folder:
            directory = Path(folder)
            for name in (mobile.ANDROID, mobile.IOS, mobile.QR):
                (directory / name).write_bytes((mobile.HERE / name).read_bytes())
            mobile.validate_bundle(directory)
            rules = json.loads((directory / mobile.ANDROID).read_bytes())
            for name, data in (
                (mobile.ANDROID, json.dumps(rules[::-1], separators=(",", ":")).encode()),
                (mobile.ANDROID, (directory / mobile.ANDROID).read_bytes().replace(b"claude.ai", b"google.com")),
                (mobile.IOS, (directory / mobile.IOS).read_bytes().replace(b",PROXY", b",DIRECT", 1)),
                (mobile.QR, (mobile.HERE / "android-v2rayng-claude-routing-qr.png").read_bytes()),
            ):
                with self.subTest(name=name):
                    (directory / name).write_bytes(data)
                    with self.assertRaises(ValueError):
                        mobile.validate_bundle(directory)
                    (directory / name).write_bytes((mobile.HERE / name).read_bytes())


if __name__ == "__main__":
    unittest.main()
