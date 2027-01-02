import subprocess
import unittest
from unittest.mock import MagicMock, patch

import environment_report
import machine_inventory
import machine_network as ui
import machine_runtime as runtime
import machine_tunnel as tunnel


class MachineNetworkTests(unittest.TestCase):
    def test_no_duplicate_or_ambiguous_tunnel(self):
        profile = dict(port=3128, core=r'C:\app\xray.exe', parent=None)
        row = dict(known=True, conflict=False, tun_count=0, port=3128,
                   core_path=profile['core'], parent_path=None)
        self.assertTrue(runtime.eligible(row, profile))
        for diff in [dict(known=False), dict(conflict=True), dict(tun_count=1),
                     dict(core_path=None), dict(port=3129), dict(parent_path='other')]:
            self.assertFalse(runtime.eligible(dict(row, **diff), profile))

    def test_clean_mode_requires_no_existing_clients(self):
        row = dict(known=True, conflict=False, tun_count=0, core=False, clients=0, proxy=False)
        self.assertTrue(runtime.eligible(row, dict(port=None)))
        for key in ['core', 'clients', 'proxy']:
            self.assertFalse(runtime.eligible(dict(row, **{key: True}), dict(port=None)))

    def test_dns_dual_stack_and_no_direct_fallback(self):
        proxy = tunnel.upstream('127.0.0.1', 8080)
        cfg = tunnel.configuration(proxy, r'C:\test\xray.exe')
        tun = cfg['inbounds'][0]
        self.assertTrue(tun['auto_route'] and tun['strict_route'])
        self.assertEqual(tun['dns_mode'], 'hijack')
        self.assertEqual(len(tun['address']), 2)
        self.assertEqual(cfg['route']['final'], 'proxy')
        self.assertEqual(cfg['dns']['servers'][0]['detour'], 'proxy')
        self.assertEqual(cfg['route']['rules'][0]['action'], 'hijack-dns')
        self.assertEqual(cfg['route']['rules'][1]['process_path'], [r'C:\test\xray.exe'])
        for rule in cfg['route']['rule_set']:
            self.assertEqual(rule['type'], 'local')
            self.assertIn(rule['path'], tunnel.FILES)
        self.assertTrue(cfg['log']['disabled'])

    def test_external_proxy_requires_valid_tls(self):
        for value in ['127.0.0.1', '10.0.0.1', 'example.org', '']:
            with self.assertRaises(ValueError):
                tunnel.upstream(value, 443, 'proxy.example')
        for name in ['', 'a@b', 'https://proxy.example', 'a\nb.example']:
            with self.assertRaises(ValueError):
                tunnel.upstream('1.1.1.1', 443, name)
        server = tunnel.upstream('1.1.1.1', 443, 'proxy.example')
        self.assertTrue(server['tls']['enabled'])
        self.assertNotIn('insecure', server['tls'])

    def test_unknown_inventory_does_not_display_private_data(self):
        data = dict(machine_inventory._EMPTY, core_path='private path', port=39817)
        for known in [False, True]:
            text = ui.describe(dict(data, known=known))
            self.assertNotIn('private path', text)
            self.assertNotIn('39817', text)
        self.assertFalse(ui.launch('--network-start'))

    def test_desktop_cancel_closes_its_child(self):
        child = MagicMock()
        child.poll.return_value = None
        child.communicate.side_effect = subprocess.TimeoutExpired('x', 1)
        stop = iter([False, False, True])
        with patch('subprocess.Popen') as start:
            start.return_value.__enter__.return_value = child
            self.assertIsNone(environment_report._run_cancellable(['test'], lambda: next(stop), timeout=20))
        child.kill.assert_called_once()
        child.wait.assert_called_once()
