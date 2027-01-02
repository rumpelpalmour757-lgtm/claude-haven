import ipaddress
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

from mobile.validate_shadowrocket import REQUIRED_DIRECT_RULES, REQUIRED_GENERAL_SETTINGS, validate


MOBILE = Path(__file__).resolve().parent / "mobile"
TEMPLATE = MOBILE / "shadowrocket-local-proxy.conf"


class ShadowrocketTests(unittest.TestCase):
    def setUp(self):
        self.profile = TEMPLATE.read_text(encoding="utf-8-sig")

    def test_bundled_profile_captures_ipv6_and_has_eleven_local_exceptions(self):
        self.assertEqual(validate(self.profile), 11)

    def test_allows_verified_ipv6_proxy_catchall_alternative(self):
        proxied_v6 = self.profile.replace(
            "IP-CIDR6,::/0,REJECT,no-resolve",
            "IP-CIDR6,::/0,PROXY,no-resolve",
        )
        self.assertEqual(validate(proxied_v6), 11)

    def test_each_required_direct_rule_is_checked(self):
        lines = self.profile.splitlines()
        for index, line in enumerate(lines):
            if ",DIRECT" in line:
                with self.subTest(rule=line):
                    with self.assertRaisesRegex(ValueError, "missing required local direct"):
                        validate("\n".join(lines[:index] + lines[index + 1:]))

    def test_extra_general_setting_failure_says_what_is_checked(self):
        with_dns = self.profile.replace(
            "hijack-dns = *:53\n", "hijack-dns = *:53\ndns-server = https://dns.example.com/dns-query\n",
        )
        self.assertNotEqual(with_dns, self.profile)
        with self.assertRaisesRegex(ValueError, "only accepts the bundled template's ipv6 = true and hijack-dns"):
            validate(with_dns)

    def test_cli_rejects_unsafe_ipv6_false_and_incomplete_profiles(self):
        with tempfile.TemporaryDirectory() as temporary:
            profile = Path(temporary) / "incomplete.conf"
            profile.write_text("[General]\nipv6 = false\n[Rule]\nFINAL,PROXY\n", encoding="utf-8")
            result = subprocess.run(
                [sys.executable, "-B", str(MOBILE / "validate_shadowrocket.py"), str(profile)],
                capture_output=True, text=True, timeout=10,
            )
        self.assertEqual(result.returncode, 1)
        self.assertIn("ipv6 = false is unsafe", result.stderr)
        self.assertNotIn("PASS", result.stdout)

    def test_changed_rules_missing_dns_hijack_and_bad_order_are_rejected(self):
        edits = (
            ("10.0.0.0/8", "10.0.0.0/9"),
            ("10.0.0.0/8", "0.0.0.0/0"),
            (",no-resolve", ""),
            ("ipv6 = true", "ipv6 = false"),
            ("hijack-dns = *:53\n", ""),
            ("IP-CIDR6,::/0,REJECT,no-resolve\n", ""),
            ("IP-CIDR6,::/0,REJECT,no-resolve", "IP-CIDR6,::/0,DIRECT,no-resolve"),
            ("FINAL,PROXY", "FINAL,DIRECT"),
            ("FINAL,PROXY", "FINAL,PROXY\nDOMAIN,localhost,DIRECT"),
            ("DOMAIN,localhost,DIRECT", "DOMAIN,localhost,DIRECT\nDOMAIN,localhost,DIRECT"),
        )
        for old, new in edits:
            with self.subTest(replacement=new), self.assertRaises(ValueError):
                validate(self.profile.replace(old, new))


class ChinaDirectTests(unittest.TestCase):
    """The general iPhone profile: LAN and China direct, everything else through the proxy."""

    def setUp(self):
        text = (MOBILE / "shadowrocket-china-direct.conf").read_text(encoding="utf-8")
        general, rules = text.split("[Rule]")
        self.general = general
        self.rules = [line.split(",") for line in rules.splitlines() if line and not line.startswith("#")]

    def route(self, host=None, address=None, country=None):
        """First match wins. An address is looked up only when a rule without no-resolve needs it."""
        for kind, *rest in self.rules:
            if kind == "FINAL":
                return rest[0]
            value, policy = rest[:2]
            if kind == "DOMAIN" and host == value or kind == "DOMAIN-SUFFIX" and host and (
                    host == value or host.endswith("." + value)):
                return policy
            if kind.startswith("IP-CIDR") and host is None and address:
                network = ipaddress.ip_network(value)
                if ipaddress.ip_address(address) in network:
                    return policy
            if kind == "GEOIP" and country == value:
                return policy
        raise AssertionError("no final rule")

    def test_local_and_china_go_direct_and_the_rest_uses_the_proxy(self):
        for host in ("www.qq.com", "qq.com", "www.gov.cn", "item.taobao.com", "localhost", "printer.local"):
            self.assertEqual(self.route(host), "DIRECT", host)
        self.assertEqual(self.route("unlisted.example", country="CN"), "DIRECT")
        for host in ("www.google.com", "github.com", "notqq.com", "example.org"):
            self.assertEqual(self.route(host, country="US"), "PROXY", host)
        for address in ("192.168.1.1", "10.1.2.3", "fe80::1"):
            self.assertEqual(self.route(address=address), "DIRECT", address)
        self.assertEqual(self.route(address="8.8.8.8", country="US"), "PROXY")
        self.assertEqual(self.route(address="223.5.5.5", country="CN"), "DIRECT")
        self.assertEqual(self.route(address="2001:db8::1"), "REJECT")

    def test_tunnel_settings_and_final_rule_match_the_reviewed_template(self):
        for key, value in REQUIRED_GENERAL_SETTINGS:
            self.assertIn(f"{key} = {value}\n", self.general)
        rules = [tuple(rule) for rule in self.rules]
        self.assertEqual(set(rules[:len(REQUIRED_DIRECT_RULES)]), REQUIRED_DIRECT_RULES)
        self.assertEqual(rules[-3:], [("IP-CIDR6", "::/0", "REJECT", "no-resolve"), ("GEOIP", "CN", "DIRECT"),
                                      ("FINAL", "PROXY")])
        self.assertEqual(len(rules), len(set(rules)))

    def test_profile_is_general_and_carries_no_line_or_account(self):
        text = self.general + str(self.rules)
        for word in ("claude", "anthropic", "[Proxy]", "password", "ss://", "vmess://"):
            self.assertNotIn(word, text.lower())


if __name__ == "__main__":
    unittest.main()
