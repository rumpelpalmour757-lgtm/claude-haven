"""Deterministic publication races and snapshot schema checks in temporary trees."""
from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
from threading import current_thread
import unittest
from unittest.mock import patch

import config_snapshot as snapshots
import desktop_check as desktop
import environment_report as reports
from test_storage_properties import local_fixture


class PublicationTests(unittest.TestCase):
    def test_last_moment_claim_preserves_the_first_complete_page(self):
        # Start the other writer *after* validation and staging. Both writers
        # use the actual platform publication primitive, including the loser.
        public = reports.render_share_html({})
        pages = {'desktop': public, 'cli-share': public + '\n<!-- CLI -->', 'private': '自用内容'}
        publish = reports._publish_new
        initiator = current_thread()
        for delayed, winner in (('private', 'desktop'), ('desktop', 'private'),
                                ('cli-share', 'desktop'), ('desktop', 'cli-share')):
            with self.subTest(delayed=delayed, winner=winner), local_fixture() as root, \
                    ThreadPoolExecutor(max_workers=1) as pool:
                target = root / '同名报告.html'

                def save(writer):
                    if writer == 'desktop':
                        desktop.save_share(target, desktop.Results((), '', pages[writer]))
                    else:
                        reports._write_text_safely(target, pages[writer], private=writer == 'private')

                def finish(staged, destination):
                    if current_thread() is initiator:
                        self.assertFalse(target.exists())
                        self.assertEqual(Path(staged).read_bytes(), pages[delayed].encode())
                        pool.submit(save, winner).result(timeout=10)
                        self.assertEqual(target.read_bytes(), pages[winner].encode())
                    return publish(staged, destination)

                with patch.object(reports, '_publish_new', new=finish), self.assertRaises(FileExistsError):
                    save(delayed)
                self.assertEqual(target.read_bytes(), pages[winner].encode())
                self.assertEqual(list(root.iterdir()), [target])

    def test_existing_report_refresh_serializes_private_and_public_writers(self):
        public = reports.render_share_html({})
        replace = os.replace
        for private in (False, True):
            with self.subTest(private=private), local_fixture() as root, ThreadPoolExecutor(max_workers=1) as pool:
                target = root / 'report.html'
                target.write_bytes(b'previous')
                first, second = ('private', public) if private else (public, 'private')
                attempts = []

                def refresh(staged, destination):
                    if Path(destination) == target:
                        self.assertEqual(target.read_bytes(), b'previous')
                        other = pool.submit(reports._write_text_safely, target, second, private=not private)
                        with self.assertRaises(FileExistsError):
                            other.result(timeout=10)
                        attempts.append(target.read_bytes())
                    return replace(staged, destination)

                with patch.object(reports.os, 'replace', new=refresh):
                    reports._write_text_safely(target, first, private=private)
                self.assertEqual(attempts, [b'previous'])
                self.assertEqual(target.read_bytes(), first.encode())
                self.assertEqual(list(root.iterdir()), [target])

    def test_refresh_rejects_a_different_file_even_with_the_same_size(self):
        check = reports._check_output_target
        with local_fixture() as root:
            target = root / 'report.html'
            target.write_bytes(b'original')
            replacement = root / 'other.html'
            replacement.write_bytes(b'new file')
            checks = []

            def recheck(path, **kwargs):
                checks.append(path)
                if len(checks) == 2:
                    os.replace(replacement, target)
                return check(path, **kwargs)

            with patch.object(reports, '_check_output_target', new=recheck), self.assertRaises(ValueError):
                reports._write_text_safely(target, 'private', private=True)
            self.assertEqual(target.read_bytes(), b'new file')
            self.assertEqual(list(root.iterdir()), [target])


class SnapshotNumberTests(unittest.TestCase):
    def test_payload_and_launcher_sizes_require_exact_integers(self):
        with local_fixture() as root:
            source = root / 'config'
            source.mkdir()
            (source / snapshots.CONFIG_NAME).write_bytes(b'{}')
            (source / 'zero').write_bytes(b'')
            (source / 'one').write_bytes(b'x')
            expected = snapshots.inventory(source)
            backup = snapshots.create_snapshot(source, root / 'backups')
            manifest = backup / snapshots.MANIFEST_NAME
            data = json.loads(manifest.read_bytes())
            for records in (data['inventory']['files'], data['launcher']):
                for name, record in records.items():
                    size = record['size']
                    # In Python 0 == False, 1 == True, and each of these file
                    # sizes compares equal to its float. JSON types still differ.
                    invalid = [float(size), str(size), -1, None]
                    if size in (0, 1):
                        invalid.append(bool(size))
                    for value in invalid:
                        with self.subTest(name=name, size=value):
                            record['size'] = value
                            manifest.write_text(json.dumps(data), encoding='utf-8')
                            with self.assertRaises(snapshots.SnapshotError):
                                snapshots.verify_snapshot(backup)
                    record['size'] = size
            manifest.write_text(json.dumps(data), encoding='utf-8')
            self.assertEqual(snapshots.verify_snapshot(backup), (source, expected))


if __name__ == '__main__':
    unittest.main()
