import json
import pathlib
import struct
import subprocess
import sys
import tempfile
import unittest
import zipfile

SCRIPT = pathlib.Path(__file__).with_name('browser-extension-archive.py')


def run_archive(archive_path, destination_path):
    return subprocess.run(
        [sys.executable, str(SCRIPT), str(archive_path), str(destination_path)],
        capture_output=True,
        text=True,
    )


class BrowserExtensionArchiveTests(unittest.TestCase):
    def test_root_dot_dir_entry_succeeds(self):
        with tempfile.TemporaryDirectory() as tmp:
            archive = pathlib.Path(tmp) / 'ext.zip'
            dest = pathlib.Path(tmp) / 'out'
            dest.mkdir()
            with zipfile.ZipFile(archive, 'w') as zf:
                zf.writestr('./', '')
                zf.writestr(
                    'manifest.json',
                    json.dumps({'manifest_version': 3, 'name': 'DotTest', 'version': '1.0'}),
                )
            proc = run_archive(archive, dest)
            self.assertEqual(proc.returncode, 0, proc.stderr)
            result = json.loads(proc.stdout)
            self.assertEqual(result['name'], 'DotTest')

    def test_malformed_manifest_fields_return_value_error(self):
        for manifest in (
            {'manifest_version': 3, 'name': 'Bad1', 'version': '1.0', 'content_scripts': None},
            {'manifest_version': 3, 'name': 'Bad2', 'version': '1.0', 'content_scripts': [{'matches': 'not-a-list'}]},
            {'manifest_version': 3, 'name': 'Bad3', 'version': '1.0', 'host_permissions': 'not-a-list'},
            {'manifest_version': 3, 'name': 'Bad4', 'version': '1.0', 'permissions': None},
        ):
            with tempfile.TemporaryDirectory() as tmp:
                archive = pathlib.Path(tmp) / 'ext.zip'
                dest = pathlib.Path(tmp) / 'out'
                dest.mkdir()
                with zipfile.ZipFile(archive, 'w') as zf:
                    zf.writestr('manifest.json', json.dumps(manifest))
                proc = run_archive(archive, dest)
                self.assertNotEqual(proc.returncode, 0)
                self.assertIn('ValueError', proc.stderr)
                self.assertNotIn('TypeError', proc.stderr)

    def test_forged_zip_header_size_cannot_bypass_32mb_limit(self):
        with tempfile.TemporaryDirectory() as tmp:
            archive = pathlib.Path(tmp) / 'bomb.zip'
            dest = pathlib.Path(tmp) / 'out'
            dest.mkdir()
            # 33 MiB of zeros compresses to ~33 KiB with ZIP_DEFLATED.
            payload = b'\x00' * (33 * 1024 * 1024)
            with zipfile.ZipFile(archive, 'w', compression=zipfile.ZIP_DEFLATED) as zf:
                zf.writestr('manifest.json', json.dumps({'manifest_version': 3, 'name': 'Bomb', 'version': '1.0'}))
                zf.writestr('big.bin', payload)
            # Forge ONLY the central directory's uncompressed size down to 1 byte.
            raw = bytearray(archive.read_bytes())
            cd_pos = raw.rfind(b'PK\x01\x02')
            self.assertGreater(cd_pos, 0)
            size_offset = cd_pos + 24
            self.assertEqual(struct.unpack_from('<I', raw, size_offset)[0], len(payload))
            struct.pack_into('<I', raw, size_offset, 1)
            archive.write_bytes(raw)
            proc = run_archive(archive, dest)
            self.assertNotEqual(proc.returncode, 0)
            out_file = dest / 'big.bin'
            if out_file.exists():
                self.assertLessEqual(out_file.stat().st_size, 32 * 1024 * 1024)


if __name__ == '__main__':
    unittest.main()
