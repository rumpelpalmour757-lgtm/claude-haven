"""Guard ownership and rollback with local fixtures. No Windows API or network use."""
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import workbench_guard as guard


class ListenerShutdown(unittest.TestCase):
    def test_timeout_then_refusal_confirms_shutdown(self):
        with patch.object(guard.socket, 'create_connection', side_effect=[TimeoutError(), ConnectionRefusedError()]) as connect, \
                patch.object(guard.time, 'sleep'):
            guard._offline()
        self.assertEqual(connect.call_count, 2)
        self.assertEqual(connect.call_args_list[0].kwargs['timeout'], 5)

    def test_silence_never_confirms_shutdown_and_last_wait_is_bounded(self):
        with patch.object(guard.socket, 'create_connection', side_effect=TimeoutError) as connect, \
                patch.object(guard.time, 'sleep'), \
                patch.object(guard.time, 'monotonic', side_effect=[0, 0, 5, 24, 25, 25]), \
                self.assertRaises(TimeoutError):
            guard._offline()
        self.assertEqual([c.kwargs['timeout'] for c in connect.call_args_list], [5, 1])


class WorkbenchGuard(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        root = Path(folder.name).resolve()
        self.python = root / 'pythonw.exe'
        self.home = root / 'guard'
        self.receipt = b'owned'
        (root / 'sample.py').write_bytes(b'example')
        self.replace(guard.service, 'SOURCE', root)
        self.replace(guard.service, '_names', return_value=('sample.py',))
        self.replace(guard.service, 'home', return_value=self.home)
        self.replace(guard.deploy, '_folder')
        self.replace(guard.deploy, '_protected')
        self.replace(guard, '_identity', return_value=(self.python, self.receipt))
        self.confirm = self.replace(guard, '_dialog', return_value=True)
        self.task = self.replace(guard.service, '_task')
        self.absent = self.replace(guard, '_absent_task')
        self.offline = self.replace(guard, '_offline')
        self.replace(guard.rules, 'verify', return_value=True)
        self.remove_rules = self.replace(guard.machine_setup, '_rules')
        self.wizard = self.replace(guard.machine_setup, '_wizard', side_effect=self.stage)

    def replace(self, obj, name, *args, **kwargs):
        replacement = patch.object(obj, name, *args, **kwargs)
        self.addCleanup(replacement.stop)
        return replacement.start()

    def stage(self, python):
        self.assertEqual(python, self.python)
        self.home.mkdir()
        (self.home / 'sample.py').write_bytes(b'example')
        (self.home / 'launch.key').write_bytes(bytes(32))
        (self.home / 'broker.json').write_bytes(b'[]')
        return 0

    def test_declined_operations_do_not_run_a_wizard_or_change_anything(self):
        self.confirm.return_value = False
        with patch.object(guard.sys, 'platform', 'win32'):
            for command in (guard.INSTALL, guard.REMOVE):
                self.assertEqual(guard.main(command), 2)
            self.assertEqual(guard.main('--guard-start'), 1)
        self.wizard.assert_not_called()
        self.task.assert_not_called()
        self.remove_rules.assert_not_called()

    def test_prior_install_and_wrong_owner_do_not_get_adopted(self):
        self.stage(self.python)
        with self.assertRaises(FileExistsError):
            guard._install(self.python, self.receipt)
        with self.assertRaises(PermissionError):
            guard._remove(self.python, self.receipt)
        marker = self.home / guard.RECEIPT
        marker.write_bytes(b'another deployment')
        with self.assertRaises(PermissionError):
            guard._remove(self.python, self.receipt)
        marker.write_bytes(self.receipt)
        (self.home / 'sample.py').write_bytes(b'changed')
        with self.assertRaises(PermissionError):
            guard._remove(self.python, self.receipt)
        self.wizard.assert_not_called()
        self.task.assert_not_called()
        self.remove_rules.assert_not_called()

    def test_failed_receipt_rolls_back_only_the_verified_new_deployment(self):
        with patch.object(guard.os, 'fsync', side_effect=OSError), self.assertRaises(OSError):
            guard._install(self.python, self.receipt)
        self.task.assert_called_once_with(self.python, self.home, False)
        self.offline.assert_called_once_with()
        self.remove_rules.assert_called_once_with(False)
        self.assertFalse(self.home.exists())

    def test_success_dialog_follows_durable_receipt_and_readback(self):
        notices = []

        def dialog(kind, text):
            if kind == 'info':
                notices.append((self.home / guard.RECEIPT).read_bytes())
            return True

        self.confirm.side_effect = dialog
        with patch.object(guard.sys, 'platform', 'win32'), \
                patch.object(guard.machine_setup, 'fixed_taipei', return_value=True):
            self.assertEqual(guard.main(guard.INSTALL), 0)
        self.assertEqual(notices, [self.receipt])

    def test_failed_receipt_readback_never_reports_success(self):
        read = guard.deploy._read

        def unreadable(path, *args):
            if path.name == guard.RECEIPT:
                raise OSError
            return read(path, *args)

        with patch.object(guard.sys, 'platform', 'win32'), patch.object(guard.deploy, '_read', side_effect=unreadable):
            self.assertEqual(guard.main(guard.INSTALL), 1)
        self.assertEqual([c.args[0] for c in self.confirm.call_args_list], ['confirm', 'error'])
        self.assertFalse(self.home.exists())
        self.remove_rules.assert_called_once_with(False)

    def test_still_listening_blocks_rule_removal_and_next_attempt_can_finish(self):
        self.assertEqual(guard._install(self.python, self.receipt), 0)
        self.offline.side_effect = [TimeoutError(), None]
        with self.assertRaises(TimeoutError):
            guard._remove(self.python, self.receipt)
        self.assertEqual((self.home / guard.STOPPED).read_bytes(), self.receipt)
        self.remove_rules.assert_not_called()
        guard._remove(self.python, self.receipt)
        self.task.assert_called_once_with(self.python, self.home, False)
        self.remove_rules.assert_called_once_with(False)
        self.assertFalse(self.home.exists())

    def test_task_mismatch_keeps_the_guard_and_filters(self):
        self.assertEqual(guard._install(self.python, self.receipt), 0)
        self.task.side_effect = PermissionError
        with self.assertRaises(PermissionError):
            guard._remove(self.python, self.receipt)
        self.assertTrue((self.home / guard.RECEIPT).exists())
        self.remove_rules.assert_not_called()
