"""R3 historical checks (hist-b): guest clipboard extraction modes (L-06) and
desktop-files request expiry (L-08). Each test asserts the correct behaviour;
a failure reproduces the historical claim. Only fictitious data and temporary
directories are used. The scripts under test are loaded by path, unchanged.
"""
import importlib.util
import io
import os
from pathlib import Path
import stat
import tarfile
import tempfile
import time
import unittest
from unittest.mock import patch

REPO = Path(__file__).resolve().parents[2]


def load(name, relative):
    spec = importlib.util.spec_from_file_location(name, REPO / relative)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


clipboard = load('r3_shared_clipboard', 'internal/cage/shared-clipboard.py')
files = load('r3_desktop_files', 'internal/cage/desktop-files.py')


def fictitious_archive():
    """Host-to-VM clipboard archive whose members are themselves private."""
    output = io.BytesIO()
    with tarfile.open(fileobj=output, mode='w') as archive:
        def add_dir(name):
            info = tarfile.TarInfo(name)
            info.type = tarfile.DIRTYPE
            info.mode = 0o700
            archive.addfile(info)

        def add_file(name, data):
            info = tarfile.TarInfo(name)
            info.mode = 0o600
            info.size = len(data)
            archive.addfile(info, io.BytesIO(data))

        add_dir('folder')
        add_dir('folder/nested')
        add_file('folder/nested/note.txt', b'fictitious note\n')
        # No directory entry for "implicit": its parent is created on demand.
        add_file('implicit/inner/data.txt', b'fictitious data\n')
        add_file('top.txt', b'fictitious top-level file\n')
    return output.getvalue()


class R3HistL06ExtractModes(unittest.TestCase):
    def test_r3_hist_L06_extracted_tree_is_private_under_umask_022(self):
        previous = os.umask(0o022)
        self.addCleanup(os.umask, previous)
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp) / 'clipboard-r3'
            root.mkdir(mode=0o700)
            paths = clipboard.extract_files(io.BytesIO(fictitious_archive()), root)
            self.assertEqual(sorted(Path(p).name for p in paths), ['folder', 'implicit', 'top.txt'])
            modes = {'<root>': stat.S_IMODE(root.stat().st_mode)}
            for path in sorted(root.rglob('*')):
                modes[str(path.relative_to(root))] = stat.S_IMODE(path.lstat().st_mode)
            for name, mode in modes.items():
                print('L-06 mode', name, oct(mode))
            readable_by_others = {name: oct(mode) for name, mode in modes.items() if mode & 0o077}
            self.assertEqual(readable_by_others, {},
                             'extracted clipboard entries keep group/other permission bits '
                             '(expected directories 0o700 and files 0o600)')


class R3HistL08DesktopFilesExpiry(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.delivered = []
        self.broker = files.Broker(self.temp.name, lambda request, paths: self.delivered.append((request['id'], paths)))

    def later(self, seconds):
        return patch.object(files.time, 'monotonic', return_value=time.monotonic() + seconds)

    def test_r3_hist_L08_control_open_request_expires_after_60_seconds(self):
        key = self.broker.start('open', False, path='/fictitious/a.txt', action='open')['id']
        with self.later(61):
            snapshot = self.broker.snapshot()
        self.assertNotIn(key, self.broker.requests)
        self.assertEqual(snapshot['opens'], [])

    def test_r3_hist_L08_stale_chooser_request_expires(self):
        key = self.broker.start('chooser', multiple=True)['id']
        with self.later(24 * 3600):
            snapshot = self.broker.snapshot()
        pending = [upload['id'] for upload in snapshot['uploads']]
        print('L-08 chooser after 24h: still pending =', key in pending,
              'still in broker =', key in self.broker.requests, 'deliveries =', len(self.delivered))
        self.assertNotIn(key, pending, 'a chooser request is still offered to the host after 24 hours')
        self.assertNotIn(key, self.broker.requests, 'a chooser request never expires in the broker')
        self.assertIn((key, None), self.delivered, 'the waiting application never receives a cancellation')

    def test_r3_hist_L08_stale_paste_requests_do_not_block_new_requests(self):
        for _ in range(32):
            self.broker.start('paste')
        with self.later(24 * 3600):
            self.broker.snapshot()
            try:
                self.broker.start('paste')
            except ValueError as error:
                print('L-08 new paste after 24h of 32 stale requests refused:', error)
                self.fail('32 stale paste requests (24 hours old) still block new file requests')


if __name__ == '__main__':
    unittest.main()
