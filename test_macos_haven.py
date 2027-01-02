"""Exercise setup and startup without changing the machine's firewall or accounts."""
from __future__ import annotations

from pathlib import Path
import plistlib
from types import SimpleNamespace
import tempfile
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


class UplinkTests(unittest.TestCase):
    V4 = b'Internet:\nDestination Gateway Flags Netif Expire\ndefault 192.0.2.1 UGScg en0\n'
    V6 = b'Internet6:\nDestination Gateway Flags Netif Expire\ndefault fe80::1%en0 UGcIg en0\n'
    CARD = (b'en0: flags=8863<UP,BROADCAST,RUNNING,MULTICAST> mtu 1500\n'
            b'\tinet 192.0.2.7 netmask 0xffffff00\n\tinet6 2001:db8::2 prefixlen 64 secured\n'
            b'\tstatus: active\n')

    def token(self, routes, links):
        # Numeric local inventory only. No SSID read, DNS resolution or live connectivity test.
        data = {('/sbin/ifconfig', '-a'): links, ('/usr/sbin/netstat', '-rn'): routes}
        with patch.object(mac.sys, 'platform', 'darwin'), patch.object(
                mac, '_run', side_effect=lambda *args: data[args]) as run:
            result = mac.network_token()
            self.assertEqual({call.args for call in run.call_args_list}, set(data))
            return result

    def test_ethernet_wifi_usb_and_cellular_both_ip_families(self):
        for name in (b'en0', b'en12', b'pdp_ip0', b'wwan1'):
            for routes in (self.V4, self.V6, self.V4 + self.V6):
                token = self.token(routes.replace(b'en0', name), self.CARD.replace(b'en0', name))
                self.assertIsInstance(token, bytes)
                self.assertEqual(len(token), 16)
                self.assertNotIn(b'192.0.2.', token)
        mobile = b'pdp_ip0: flags=8051<UP,POINTOPOINT,RUNNING,MULTICAST> mtu 1500\n\tinet6 2001:db8::1 prefixlen 64\n'
        self.assertTrue(self.token(self.V6.replace(b'fe80::1%en0 UGcIg en0', b'link#3 UcIg pdp_ip0'), mobile))

    def test_unusable_addresses_down_links_and_virtual_only_are_offline(self):
        for name in (b'lo0', b'utun8', b'tun0', b'awdl0', b'bridge100', b'vmenet1', b'p2p0'):
            self.assertIsNone(self.token(self.V4.replace(b'en0', name), self.CARD.replace(b'en0', name)))
        for value in (b'0.0.0.0', b'127.0.0.1', b'169.254.1.1', b'224.0.0.1', b'garbage'):
            self.assertIsNone(self.token(self.V4, self.CARD.replace(b'192.0.2.7', value)))
        for value in (b'::', b'::1', b'fe80::1%en0', b'ff02::1', b'::ffff:127.0.0.1', b'not-v6'):
            self.assertIsNone(self.token(self.V6, self.CARD.replace(b'2001:db8::2', value)))
        for a, b in ((b'RUNNING', b''), (b'UP', b''), (b'active', b'inactive'), (b'secured', b'tentative')):
            self.assertIsNone(self.token(self.V6, self.CARD.replace(a, b)))

    def test_contradictory_inventory_and_on_link_non_cellular_gateway_are_inconclusive(self):
        self.assertIsNone(self.token(self.V4, self.CARD + self.CARD.replace(b'active', b'inactive')))
        self.assertIsNone(self.token(self.V4.replace(b'192.0.2.1', b'link#7'), self.CARD))
        self.assertIsNone(self.token(self.V4.replace(b'192.0.2.1', b'link#7').replace(b'en0', b'wwan1'),
                                     self.CARD.replace(b'en0', b'wwan1')))

    def test_link_must_have_a_matching_live_default_route(self):
        for routes in (b'', self.V4.replace(b'en0', b'en1'), self.V4.replace(b'default', b'0/1'),
                       self.V6.replace(b'%en0', b'%en7'), self.V4.replace(b'192.0.2.1', b'::1'),
                       self.V4.replace(b'192.0.2.1', b'0.0.0.0'), self.V4.replace(b'Netif', b'x'),
                       self.V4.replace(b'UGScg', b'UGR'), self.V6.replace(b'UGcIg', b'UGB'),
                       self.V4.replace(b'UGScg', b'Gc')):
            self.assertIsNone(self.token(routes, self.CARD))

    def test_reordering_counters_tunnel_and_ipv6_temporary_churn_do_not_restart_checks(self):
        both = self.V4 + self.V6
        key = self.token(both, self.CARD)
        self.assertTrue(key)
        legacy = self.V4.replace(b'Netif', b'Refs Use Netif').replace(b'UGScg', b'UGScg 8 349')
        self.assertEqual(key, self.token(self.V6 + legacy, self.CARD))
        for i in range(8):
            noisy = self.CARD + f'\tinet6 2001:db8::{i+4} prefixlen 64 temporary\n'.encode()
            noisy += self.CARD.replace(b'en0', f'utun{i}'.encode())
            self.assertEqual(key, self.token(both, noisy))
        # IPv6 withdrawn or with another router: the same network while IPv4 stays.
        self.assertEqual(key, self.token(self.V4, self.CARD))
        self.assertEqual(key, self.token(both.replace(b'fe80::1%', b'fe80::2%'), self.CARD))
        self.assertNotIn(self.token(self.V6, self.CARD), (None, key))
        self.assertNotEqual(key, self.token(both.replace(b'192.0.2.1', b'192.0.2.2'), self.CARD))
        self.assertNotEqual(key, self.token(both, self.CARD.replace(b'192.0.2.7', b'192.0.2.8')))
        self.assertNotEqual(key, self.token(both.replace(b'en0', b'en1'), self.CARD.replace(b'en0', b'en1')))

    def test_no_cached_network_after_read_failure_or_platform_change(self):
        with patch.object(mac.sys, 'platform', 'darwin'), patch.object(mac, '_run', side_effect=OSError()):
            self.assertIsNone(mac.network_token())
        with patch.object(mac.sys, 'platform', 'linux'), patch.object(mac, '_run') as run:
            self.assertIsNone(mac.network_token())
            run.assert_not_called()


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

    def test_only_a_designated_nonadmin_local_account_is_eligible(self):
        for name, description, groups, accounts, expected in (
            (mac.USER, mac.DESCRIPTION, b'20 12', b'havenprotected 502', True),
            ('ordinary', mac.DESCRIPTION, b'20', b'havenprotected 502', False),
            (mac.USER, 'ordinary', b'20', b'havenprotected 502', False),
            (mac.USER, mac.DESCRIPTION, b'20 80', b'havenprotected 502', False),
            (mac.USER, mac.DESCRIPTION, b'20', b'other 502\nhavenprotected 502', False),
            (mac.USER, mac.DESCRIPTION, b'20', b'', False),
        ):
            row = SimpleNamespace(pw_uid=502, pw_name=name, pw_gid=20, pw_gecos=description)
            directory = SimpleNamespace(getpwnam=lambda _: row, getpwuid=lambda _: row)
            with patch.dict(mac.sys.modules, {'pwd': directory}), patch.object(mac, '_run', side_effect=[accounts, groups]):
                if expected:
                    self.assertEqual(mac._uid(), 502)
                else:
                    with self.assertRaises(PermissionError):
                        mac._uid()

    def test_staging_never_reloads_pf_and_cleans_up_an_interrupted_install(self):
        lock = SimpleNamespace(flock=lambda *_: None, LOCK_EX=1, LOCK_NB=2)
        with tempfile.TemporaryDirectory() as folder:
            config, job = Path(folder)/'fixture.conf', Path(folder)/'setup.plist'
            config.write_bytes(STOCK)
            with patch.object(mac, 'CONF', config), patch.object(mac, 'JOB', job), \
                    patch.object(mac.sys, 'platform', 'darwin'), patch.dict(mac.sys.modules, {'fcntl': lock}), \
                    patch.object(mac, '_uid', return_value=502), patch.object(mac, '_trusted'), \
                    patch.object(mac, 'os') as os_mock, patch.object(mac, '_run') as run:
                os_mock.geteuid.return_value = 0
                os_mock.stat.return_value.st_uid = 501

                def persist(path, data, previous=None):
                    if path == config:
                        raise OSError
                    path.write_bytes(data)

                with patch.object(mac, '_write', side_effect=persist), self.assertRaises(OSError):
                    mac._stage(True)
                self.assertEqual(config.read_bytes(), STOCK)
                self.assertFalse(job.exists())
                run.assert_called_once_with(mac.PF, '-nf', '-', data=mac._edit(STOCK, 502, True))
                with patch.object(mac, '_write') as write, self.assertRaises(ValueError):
                    mac._stage(False)
                write.assert_not_called()

    def test_job_only_requests_pf_reference(self):
        job = plistlib.loads(mac.JOB_BYTES)
        self.assertEqual(job['ProgramArguments'], ['/sbin/pfctl', '-E'])
        self.assertTrue(job['RunAtLoad'])
        self.assertEqual(job.keys(), {'ProgramArguments', 'Label', 'RunAtLoad'})

    def test_damaged_or_inactive_readback_fails(self):
        rules = mac._rules(503)
        first = b'anchor "haven_protected" all\nanchor "com.apple/*" all\n'
        scrub = b'scrub-anchor "com.apple/*" all fragment reassemble\n'
        for enabled, order, loaded, expected in (
                (b'Status: Enabled', scrub + first, rules, True),
                (b'Status: Enabled', scrub + b'pass quick all\n' + first, rules, False),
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
