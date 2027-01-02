"""Desktop inventory decisions use only synthetic rows and a passive recorder stub."""
from threading import Event
import unittest
from unittest.mock import patch

import machine_inventory as inventory


def sample(**changes):
    data = dict.fromkeys(inventory._FLAGS, False)
    data.update(uplink=True, clients=1, tun_count=0, core=True, v2rayn=True,
                core_path=r'C:\test\xray.exe', parent_path=r'C:\test\v2rayN.exe')
    data.update(changes)
    return data


class InventoryTests(unittest.TestCase):
    def test_only_consistent_local_clients_can_be_selected(self):
        result = inventory._classify(sample(proxy=True), 3210, 3210)
        self.assertTrue(result['known'])
        self.assertEqual(result['port'], 3210)
        self.assertFalse(result['conflict'])
        self.assertEqual(result['core_path'], sample()['core_path'])
        self.assertNotIn('xray', str(result))
        self.assertNotIn('3210', repr(result))
        standalone = sample(v2rayn=False, clients=0, parent_path=None)
        self.assertEqual(inventory._classify(standalone, 3210, None)['port'], 3210)
        self.assertIsNone(inventory._classify(sample(), None, None)['port'])
        self.assertIsNone(inventory._classify(sample(proxy=True), 3210, 2222)['port'])

    def test_unknown_inconsistent_and_conflicting_states_drop_paths_and_port(self):
        for change in (dict(tun_count=2), dict(tun_count=1, routed=False), dict(clients=2),
                       dict(uplink=False), dict(ambiguous=True), dict(guard=True), dict(cage=True),
                       dict(legacy=True), dict(proxy=True), dict(clients=True), dict(core=False),
                       dict(v2rayn=False), dict(core_path=r'C:\Cage\mihomo.exe'),
                       dict(core_path=r'..\xray.exe'), dict(core_path=r'\\network\core\xray.exe'),
                       dict(core_path=r'C:\test\other.exe'), dict(parent_path=None)):
            row = inventory._classify(sample(**change), 3210, None)
            self.assertTrue(row['conflict'])
            for key in ('core_path', 'parent_path', 'port'):
                self.assertIsNone(row[key])
        for incomplete in [None, {}, sample(legacy=0), sample(tun_count=-1), sample(clients='1')]:
            self.assertFalse(inventory._classify(incomplete, None, None)['known'])

    def test_routes_are_separate_from_proof_of_internet_access(self):
        row = inventory._classify(sample(tun_count=1, routed=True, ipv6=True,
                                         pressure=True, monitor=True), 3210, None)
        self.assertTrue(row['routed'])
        self.assertFalse(row['ipv6_routed'])
        self.assertTrue(row['pressure'])
        self.assertTrue(row['monitor'])
        self.assertFalse(row['conflict'])

    def test_unreadable_or_changed_state_never_approves_setup(self):
        with patch.object(inventory.sys, 'platform', 'win32'), \
                patch.object(inventory.taipei_time, '_observe', side_effect=PermissionError), \
                patch.object(inventory.machine_setup, 'local_port', return_value=None) as port, \
                patch.object(inventory, '_collect', side_effect=PermissionError) as collect:
            for item in (False, '3210', 0, 65536, inventory.haven_guard.DEFAULT_PORT):
                self.assertFalse(inventory.inspect_machine(item)['known'])
            collect.assert_not_called()
            self.assertFalse(inventory.inspect_machine(3210)['known'])
            collect.side_effect = None
            collect.return_value = sample()
            port.side_effect = [None, 3210]
            self.assertFalse(inventory.inspect_machine(3210)['known'])

    def test_partial_access_preserves_rows_but_denies_takeover(self):
        record = sample(incomplete=True, tun_count=1, routed=True, dns_guard=None,
                        client_version='7.5.2', mtu=1400, core_name='xray',
                        total_mib=16384, free_mib=4096, guard_state='Disabled',
                        monitor_state='Running', network_state='Missing')
        with patch.object(inventory.sys, 'platform', 'win32'), \
                patch.object(inventory.machine_setup, 'local_port', return_value=None), \
                patch.object(inventory.taipei_time, '_observe',
                             return_value=inventory.taipei_time._State(True, True, False)), \
                patch.object(inventory, '_collect', return_value=record):
            result = inventory.inspect_machine(3210)
        self.assertFalse(result['known'])
        self.assertTrue(result['conflict'])
        self.assertTrue(result['zone'])
        self.assertIsNone(result['port'])
        self.assertIsNone(result['core_path'])
        sections = inventory.rows(result)
        self.assertEqual(set(sections), {'network', 'safety', 'resources'})
        text = dict(sections['network'])
        self.assertIn('7.5.2', text['v2rayN'])
        self.assertIn('Xray', text['代理内核'])
        self.assertIn('1400', text['隧道 MTU'])
        text = dict(sections['safety'])
        self.assertEqual(text['专用账户任务'], '已禁用')
        self.assertEqual(text['开机监测任务'], '运行中')
        self.assertEqual(text['旧版 DNS 阻断'], '未能读取')
        self.assertEqual(text['自动时区'], '已关闭')
        self.assertIn('4096', dict(sections['resources'])['物理内存'])

    def test_rows_never_forward_untrusted_strings_paths_or_selected_ports(self):
        row = inventory._classify(sample(), 3210, None)
        row.update(client_version='UNTRUSTED', core_version='UNTRUSTED', driver='UNTRUSTED',
                   core_name='UNTRUSTED', guard_state='UNTRUSTED', dns_rules='UNTRUSTED',
                   mtu='UNTRUSTED', client_mib='UNTRUSTED', tun_count=1, dns_guard=True)
        text = str(inventory.rows(row))
        for detail in ('3210', 'UNTRUSTED', 'xray.exe', 'v2rayN.exe'):
            self.assertNotIn(detail, text)
        self.assertIn('效果未验证', text)
        self.assertNotIn('未见运行', str(inventory.rows(inventory._EMPTY)))
        self.assertTrue(inventory._classify(sample(network_state='Running'), None, None)['conflict'])

    def test_collector_does_not_match_its_own_parallel_process(self):
        for name in ('LocalProxyNetwork', 'Watch-WindowsTunnelGuard',
                     'Manage-WindowsKillSwitch', 'Manage-WindowsLanDnsGuard'):
            self.assertNotIn(name, inventory._QUERY)
        self.assertIn('GetOwnerSid', inventory._QUERY)
        self.assertIn('TicksPerMillisecond', inventory._QUERY)
        self.assertIn('ProcessId<>$PID', inventory._QUERY)

    def test_passive_desktop_session_handles_abort_and_never_exposes_rows(self):
        updates = []
        stop = Event()

        def worker(box, _stop):
            # Inject already-captured rows, skipping any OS access.
            for i in range(4):
                row = inventory.diag.Reading('ready', ('hidden-id',), i, 0, 3)
                inventory.queue.Queue.put(box, (100 + 4*i, row))
            inventory.queue.Queue.put(box, (116, None))

        with patch.object(inventory.sys, 'platform', 'win32'), \
                patch.object(inventory.diag.obs, '_local', worker), \
                patch.object(inventory.time, 'monotonic', return_value=100), \
                patch.object(inventory.subprocess, 'Popen') as launch:
            inventory.observe(stop, updates.append)
            launch.assert_not_called()
        self.assertTrue(stop.is_set())
        self.assertIn('采样中止', updates[-1])
        self.assertIn('疑似假在线 1 段', updates[-1])
        self.assertNotIn('hidden-id', ''.join(updates))
        inventory.observe(stop, updates.append)
        self.assertIn('取消', updates[-1])
