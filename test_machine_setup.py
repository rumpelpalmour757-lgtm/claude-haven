"""Offline deployment tests. No network, administrator rights or real settings."""
from pathlib import Path
import plistlib
import sys
import tempfile
import unittest
from unittest.mock import patch
import machine_setup as setup
import haven_service as service


class Setup(unittest.TestCase):
    def test_select_only_local_unambiguous_proxy_endpoints(self):
        for item in ('127.0.0.1:10809', 'http=127.0.0.1:10809;https=127.0.0.1:10809',
                     'https=localhost:10809', 'http://localhost:10809'):
            self.assertEqual(setup.windows_port(item), 10809)
        for bad in ('https=host.invalid:123', '127.0.0.1:17991', '127.0.0.1:0', '127.0.0.1:65536',
                    'http=localhost:6;https=localhost:7','socks=localhost:6','http://x@localhost:6',
                    'https=localhost:6;https=other:6','localhost:6/path','http=localhost:1;bad'):
            self.assertIsNone(setup.windows_port(bad))
        good = 'HTTPEnable : 1\nHTTPPort : 8080\nHTTPProxy : 127.0.0.1'
        self.assertEqual(setup.mac_port(good), 8080)
        for change in (good.replace(' : 1\n',' : 0\n'), good.replace('127.0.0.1','any'),
                       good + '\nHTTPPort : 1', good + '\nHTTPSEnable : 1'):
            self.assertIsNone(setup.mac_port(change))

    def test_frozen_service_commands_contain_no_configuration(self):
        binary = Path('/Applications/Claude Haven.app/Contents/MacOS/Claude Haven')
        with patch.object(sys, 'frozen', True, create=True):
            job = plistlib.loads(service.mac_job(binary, Path('/folder')))
            self.assertEqual(job['ProgramArguments'], [str(binary), '--guard-supervise'])
            self.assertEqual(service._task_action(binary, Path('/folder'))['Arguments'], '--guard-listen')
            self.assertEqual(service._names(), ('desktop.install',))

    def test_abort_before_any_changes_for_invalid_port_or_exit(self):
        for port, expected in ((17991, '8.8.8.8'), (3000, 'private'), (True, '8.8.8.8')):
            with patch.object(setup, '_rules') as rules, patch.object(service, '_stage') as stage:
                with self.assertRaises(ValueError):
                    setup.provision(Path('app'), port, expected)
                rules.assert_not_called()
                stage.assert_not_called()

    def test_rollback_only_if_this_install_created_the_filter(self):
        with tempfile.TemporaryDirectory() as folder, \
                patch.object(service, 'home', return_value=Path(folder) / 'missing'), \
                patch.object(setup, '_rules') as rules, \
                patch.object(service, '_stage', side_effect=OSError()) as stage:
            with self.assertRaises(OSError):
                setup.provision(Path('app'), 8080, '8.8.8.8')
            self.assertEqual([c.args for c in rules.call_args_list], [(True,), (False,)])
            rules.reset_mock()
            rules.side_effect = FileExistsError()
            with self.assertRaises(FileExistsError):
                setup.provision(Path('app'), 8080, '8.8.8.8')
            rules.assert_called_once_with(True)
            stage.assert_called_once()

    def test_existing_directory_stays_intact(self):
        with tempfile.TemporaryDirectory() as folder, patch.object(service, 'home', return_value=Path(folder)), \
                patch.object(setup, '_rules') as rules:
            with self.assertRaises(FileExistsError):
                setup.provision(Path('app'), 8080, '8.8.8.8')
            rules.assert_not_called()

    def test_unpacked_sources_cannot_run_admin_modes(self):
        with patch.object(sys, 'frozen', False, create=True), patch.object(setup, '_rules') as rules, \
                patch.object(service, '_listen') as listener:
            for command in ('--guard-listen','--guard-supervise','--guard-install','--guard-remove','other'):
                self.assertNotEqual(setup.main(command), 0)
            rules.assert_not_called()
            listener.assert_not_called()
