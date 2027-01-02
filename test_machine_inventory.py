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
