"""Exercise setup and startup without changing the machine's firewall or accounts."""
from __future__ import annotations

import plistlib
import random
import socket
import unittest
from unittest.mock import patch

import macos_haven as mac

STOCK = b'''# Apple's defaults
scrub-anchor "com.apple/*"
nat-anchor "com.apple/*"
rdr-anchor "com.apple/*"
dummynet-anchor "com.apple/*"
anchor "com.apple/*"
load anchor "com.apple" from "/etc/pf.anchors/com.apple"
'''


class FilterTests(unittest.TestCase):
    def test_only_dedicated_uid_tcp_to_guard_is_permitted(self):
        rng = random.Random(1403)
        for _ in range(100):
            uid = rng.randint(501, 59999)
            lines = mac._rules(uid).decode().splitlines()
            self.assertEqual(len(lines), 3)
            self.assertEqual(lines[0], f'pass out quick on lo0 inet proto tcp from any to 127.0.0.1 port = 17991 user = {uid}')
            for i, proto in enumerate(('tcp', 'udp'), 1):
                self.assertEqual(lines[i], f'block drop out quick proto {proto} all user = {uid}')
        for invalid in (True, None, "501", 0, 500, 65534, 1000000):
            with self.assertRaises(ValueError):
                mac._rules(invalid)

    def test_config_roundtrip_keeps_all_original_bytes(self):
        for source in (STOCK, STOCK.replace(b' "', b'\t"'), STOCK.rstrip()):
            added = mac._edit(source, 502, True)
            self.assertLess(added.index(b'pass out quick'), added.index(b'\nanchor' + source.split(b'\nanchor')[1].splitlines()[0]))
            self.assertEqual(mac._edit(added, 502, False), source)
            with self.assertRaises(ValueError):
                mac._edit(added, 502, True)
            for bad in (added.replace(b'502', b'504'), added.replace(b'17991', b'17992')):
                with self.assertRaises(ValueError):
                    mac._edit(bad, 502, False)

    def test_unknown_filter_set_is_not_edited(self):
        for extra in (b'set skip on lo0', b'pass quick all', b'anchor "someone-else"', b'include "/tmp/extra"'):
            with self.assertRaises(ValueError):
                mac._edit(extra + b'\n' + STOCK, 502, True)

    def test_bound_loopback_control_is_reachable_without_rules(self):
        for family in (socket.AF_INET, socket.AF_INET6):
            if family == socket.AF_INET6 and not socket.has_ipv6:
                continue
            for proto in (socket.SOCK_STREAM, socket.SOCK_DGRAM):
                self.assertFalse(mac._blocked(family, proto))

    def test_client_requires_both_families_and_protocols(self):
        for position in range(5):
            results = [i != position for i in range(4)]
            with patch.object(mac, '_client_identity', return_value=503), \
                    patch.object(mac, '_installed', return_value=True), \
                    patch.object(mac, '_blocked', side_effect=results):
                self.assertEqual(mac.check(), position == 4)

    def test_read_failure_cannot_turn_green(self):
        with patch.object(mac, '_client_identity', side_effect=OSError), patch.object(mac, '_blocked') as probe:
            self.assertFalse(mac.check())
            probe.assert_not_called()
        with patch.object(mac, '_client_identity', return_value=503), \
                patch.object(mac, '_installed', return_value=True), patch.object(mac, '_blocked', side_effect=OSError):
            self.assertFalse(mac.check())

    def test_no_root_action_on_unsupported_platform(self):
        with patch.object(mac.sys, 'platform', 'linux'), patch.object(mac, '_run') as run:
            self.assertFalse(mac.verify())
            self.assertFalse(mac.check())
            with self.assertRaises(PermissionError):
                mac._stage(True)
            run.assert_not_called()

    def test_job_only_requests_pf_reference(self):
        job = plistlib.loads(mac.JOB_BYTES)
        self.assertEqual(job['ProgramArguments'], ['/sbin/pfctl', '-E'])
        self.assertTrue(job['RunAtLoad'])
        self.assertEqual(job.keys(), {'ProgramArguments', 'Label', 'RunAtLoad'})

    def test_damaged_or_inactive_readback_fails(self):
        rules = mac._rules(503)
        first = b'anchor "haven_protected" all\nanchor "com.apple/*" all\n'
        for enabled, order, loaded, expected in (
                (b'Status: Enabled for 1 day', first, rules, True),
                (b'Status: Disabled', first, rules, False),
                (b'Status: Enabled', b'pass quick all\n'+first, rules, False),
                (b'Status: Enabled', first, rules.replace(b'503', b'504'), False),
                (b'Status: Enabled', first, rules.replace(b'17991', b'17993'), False),
                (b'Status: Enabled', first, rules + b'pass all\n', False),
                (b'Status: Enabled', first, rules.split(b'\n', 1)[0], False)):
            with self.subTest(expected=expected):
                self.assertEqual(mac._matches(enabled, order, loaded, rules), expected)


if __name__ == '__main__':
    unittest.main()
