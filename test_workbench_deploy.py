"""Source and ownership contracts. Installation belongs on the disposable Windows runner."""
import hashlib
from pathlib import Path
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

    def test_active_profile_prevents_removal_even_without_a_task(self):
        for profile in ('Claude Haven Network', 'ClaudeHavenAccountGuard'):
            with self.subTest(profile=profile), patch('os.path.lexists', side_effect=lambda p: p.name == profile), \
                    patch.object(setup, '_powershell', side_effect=AssertionError):
                with self.assertRaises(setup.Refused):
                    setup._require_unused(Path(setup.APP))
