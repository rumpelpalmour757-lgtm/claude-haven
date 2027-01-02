"""Source and ownership contracts. Installation belongs on the disposable Windows runner."""
import hashlib
import json
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import patch

import workbench_deploy as setup


class WorkbenchDeploymentTests(unittest.TestCase):
    def test_source_allowlist_is_complete_and_contains_no_local_state(self):
        root = Path(setup.__file__).parent
        self.assertEqual(len(set(setup.FILES)), len(setup.FILES))
        for name in setup.FILES:
            with self.subTest(name=name):
                path = Path(name)
                self.assertFalse(path.is_absolute() or '..' in path.parts)
                self.assertIn(path.parent.as_posix(), ('.', *setup.DIRECTORIES))
                self.assertFalse(path.name.startswith(('test_', '.')))
                self.assertNotIn(path.suffix.lower(), {'.exe', '.zip', '.log', '.jsonl', '.bin', '.pyc'})
                self.assertTrue((root / name).is_file())
        self.assertTrue({'workbench.py', 'workbench_guard.py', 'workbench_actions.py', 'workbench_events.py',
                         'workbench_deploy.py', 'machine_runtime.py', 'machine_network.py',
                         'desktop_home.py', 'docs/images/logo.png'} <= set(setup.FILES))

    def test_manifest_binds_interpreter_token_and_content(self):
        python = Path('runtime') / 'pythonw.exe'
        data = {setup.ENTRY: b'code'}
        result = setup._manifest(data, 'a' * 32, python)
        self.assertEqual(result['files'], {setup.ENTRY: hashlib.sha256(b'code').hexdigest()})
        self.assertNotEqual(result, setup._manifest(data, 'b' * 32, python))
        self.assertNotEqual(result, setup._manifest(data, 'a' * 32, Path('other')))
        self.assertNotEqual(result, setup._manifest({setup.ENTRY: b'changed'}, 'a' * 32, python))

    def test_unrecognized_arguments_do_not_touch_windows(self):
        with patch.object(setup, '_paths') as paths, patch('builtins.print'):
            for args in (['--apply', '--remove'], ['--force'], ['--apply', 'elsewhere']):
                self.assertEqual(setup.main(args), 1)
            paths.assert_not_called()

    def test_repository_is_not_an_elevation_target(self):
        root = Path('Program Files') / setup.APP
        with patch.object(setup, '_paths', return_value=(root, Path('pythonw.exe'))):
            with self.assertRaises(setup.Refused):
                setup.runtime_paths()

    def setUp(self):
        self.tmp = TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.parent = Path(self.tmp.name)
        self.root = self.parent / setup.APP
        self.link = self.parent / 'test.lnk'
        self.python = self.parent / 'pythonw.exe'
        self.token = 'a' * 32
        for name in ('_folder', '_protected', '_powershell', '_shortcut'):
            mock = patch.object(setup, name)
            setattr(self, name, mock.start())
            self.addCleanup(mock.stop)

    def _fixture(self):
        self.root.mkdir()
        for name in setup.DIRECTORIES:
            (self.root / name).mkdir()
        data = {name: b'fixture' for name in (*setup.FILES, setup.ICON)}
        for name, content in data.items():
            (self.root / name).write_bytes(content)
        (self.root / setup.MARKER).write_text(self.token)
        record = setup._manifest(data, self.token, self.python)
        (self.root / setup.MANIFEST).write_text(json.dumps(record))

    def test_active_profile_prevents_removal_even_without_a_task(self):
        network = self.parent / 'Claude Haven Network'
        network.mkdir()
        (network / 'receipt.json').write_text(json.dumps({'id': self.token}))
        with self.assertRaises(setup.Refused):
            setup._require_unused(self.root, {'id': self.token})
        self._powershell.assert_not_called()

    def test_access_error_is_not_absence(self):
        with patch.object(Path, 'lstat', side_effect=PermissionError):
            with self.assertRaises(PermissionError):
                setup._require_unused(self.root, {})
        self._powershell.assert_not_called()

    def test_desktop_network_must_match_its_registration(self):
        self._fixture()
        network = self.parent / 'Claude Haven Network'
        network.mkdir()
        old = self.parent / 'Claude Haven'
        old.mkdir()
        old_id = 'b' * 32
        record = {'schema': 1, 'id': old_id, 'tunnel': True, 'nonce': 'c' * 32}
        receipt = network / 'receipt.json'
        receipt.write_text(json.dumps(record))
        (old / 'Claude Haven.exe').write_bytes(b'old')
        (old / setup.MARKER).write_text('d' * 32)
        with self.assertRaises(setup.Refused):
            setup._remove(self.root, self.python, self.link)
        self._powershell.assert_not_called()
        (old / setup.MARKER).write_text(old_id)
        setup._remove(self.root, self.python, self.link)
        self.assertFalse(self.root.exists())
        self.assertEqual(self._powershell.call_args.kwargs['NONCE'], record['nonce'])
        self.assertEqual(json.loads(receipt.read_text()), record)

    def test_unknown_or_workbench_account_protection_blocks_removal(self):
        guard = self.parent / 'ClaudeHavenAccountGuard'
        guard.mkdir()
        for name in ('unknown', 'workbench.install', 'workbench.stopped', 'workbench.cleaning'):
            with self.subTest(name=name):
                (guard / name).write_bytes(b'owned')
                with self.assertRaises(setup.Refused):
                    setup._require_unused(self.root, {})
                self.assertEqual((guard / name).read_bytes(), b'owned')
                (guard / name).unlink()
        self._powershell.assert_not_called()

    def test_independent_guard_needs_prior_identity_and_task_verification(self):
        prior = 'script-' + '1' * 64
        with patch.object(setup, '_legacy_guard', return_value=prior):
            with self.assertRaises(setup.Refused):
                setup._require_unused(self.root, {'python': str(self.python)})
            self._powershell.assert_not_called()
            record = {'python': str(self.python), 'prior_guard': prior}
            setup._require_unused(self.root, record)
            self.assertEqual(self._powershell.call_args.kwargs['KIND'], 'script')
            self._powershell.side_effect = OSError
            with self.assertRaises(OSError):
                setup._require_unused(self.root, record)

    def test_desktop_guard_is_preserved_and_missing_shortcut_is_allowed(self):
        self._fixture()
        guard = self.parent / 'ClaudeHavenAccountGuard'
        guard.mkdir()
        old = self.parent / 'Claude Haven'
        old.mkdir()
        (old / 'Claude Haven.exe').write_bytes(b'old')
        for name in ('launch.key', 'broker.json', 'desktop.install'):
            (guard / name).write_bytes(b'desktop-v1')
        setup._remove(self.root, self.python, self.link)
        self.assertFalse(self.root.exists())
        self._shortcut.assert_not_called()
        self.assertEqual(self._powershell.call_args.kwargs['KIND'], 'desktop')
        self.assertEqual((old / 'Claude Haven.exe').read_bytes(), b'old')
        self.assertEqual(len(list(guard.iterdir())), 3)

    def test_failed_removal_resumes_after_rechecking_all_remaining_files(self):
        self._fixture()
        self.link.write_bytes(b'link')
        original = Path.unlink

        def locked(path, *args, **kwargs):
            if path == self.root / setup.ENTRY:
                raise PermissionError
            return original(path, *args, **kwargs)

        with patch.object(Path, 'unlink', locked), self.assertRaises(PermissionError):
            setup._remove(self.root, self.python, self.link)
        self.assertFalse(self.link.exists())
        self.assertTrue((self.root / setup.PENDING).is_file())
        for name in ('unrelated', setup.ENTRY):
            path = self.root / name
            path.write_bytes(b'changed')
            with self.assertRaises(setup.Refused):
                setup._remove(self.root, self.python, self.link)
            self.assertEqual(path.read_bytes(), b'changed')
            path.unlink()
        setup._remove(self.root, self.python, self.link)
        self.assertFalse(self.root.exists())
        self.assertEqual(self._powershell.call_count, 2)

    def test_replaced_shortcut_keeps_deployment_intact(self):
        self._fixture()
        self.link.write_bytes(b'foreign')
        self._shortcut.side_effect = setup.Refused
        with self.assertRaises(setup.Refused):
            setup._remove(self.root, self.python, self.link)
        self.assertEqual(self.link.read_bytes(), b'foreign')
        self.assertTrue((self.root / setup.MANIFEST).exists())
