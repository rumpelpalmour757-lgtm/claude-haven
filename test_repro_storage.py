"""Synthetic counterexamples on 7f8b69e. Run python -B test_repro_storage.py."""
import json
import os
import random
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import config_snapshot as snapshots
import desktop_check
import environment_report as reports
import v2rayn_watch
from test_storage_properties import SEED, local_fixture, process_check


class StorageCounterexamples(unittest.TestCase):
    def test_concurrent_public_writer_keeps_its_successfully_saved_page(self):
        # 59419e0. Interleave two legitimate writers to the same *new* name.
        # The desktop saves first, after the CLI's last pre-publication check.
        rng = random.Random(SEED)
        conflicts = []
        page = desktop_check.Results((), "", reports.render_share_html({}))
        replace = os.replace
        with local_fixture() as root:
            for i in range(9):
                path = root / ("report.html" if i == 0 else f"report-{i}-{rng.randrange(10000)}.html")
                published = []

                def interleave(src, dst):
                    desktop_check.save_share(path, page)
                    published.append(path.read_bytes())
                    return replace(src, dst)

                with patch.object(reports.os, "replace", side_effect=interleave):
                    try:
                        reports._write_text_safely(path, "private fixture", private=True)
                    except (ValueError, FileExistsError):
                        pass  # Refusing the second writer is a safe outcome.
                self.assertEqual(published, [page.share_html.encode()])
                if path.read_bytes() != published[0]:
                    conflicts.append(i)
            self.assertEqual(conflicts, [], f"seed={SEED}: a completed desktop export was replaced")

    def test_snapshot_requires_unambiguous_integer_version(self):
        # The schema uses integer 1. JSON true and 1.0 compare equal to 1 in Python.
        rng = random.Random(SEED)
        accepted = []
        with local_fixture() as root:
            target = root / "config"
            target.mkdir()
            (target / snapshots.CONFIG_NAME).write_bytes(b"{}")
            path = snapshots.create_snapshot(target, root / "backups")
            manifest = path / snapshots.MANIFEST_NAME
            data = json.loads(manifest.read_bytes())
            for version in ["true", "1.0", '2,"version":1'] + [
                    f'{rng.randint(3, 1000)},"version":1' for _ in range(6)]:
                manifest.write_text('{"version":' + version + ',' +
                                    json.dumps({k: v for k, v in data.items() if k != "version"})[1:],
                                    encoding="utf-8")
                try:
                    snapshots.verify_snapshot(path)
                except snapshots.SnapshotError:
                    continue
                accepted.append(version)
        self.assertEqual(accepted, [], f"seed={SEED}: invalid or duplicate versions accepted")

    def test_restore_recognizes_each_monitored_sing_box_process(self):
        # 334f955. Only inspect the query sent to an in-memory process stub.
        # This test does not run PowerShell or enumerate real processes.
        aliases = ["sing-box", "sing_box", "singbox"]
        random.Random(SEED).shuffle(aliases)
        self.assertTrue(set(aliases) <= v2rayn_watch.APPS)
        missing = []
        with local_fixture() as root:
            for name in aliases:
                def running(command, **kwargs):
                    included = f"'{name}'" in command[-1].casefold()
                    return SimpleNamespace(stdout=b"1" if included else b"0")

                try:
                    process_check(root, running)
                except snapshots.SnapshotError:
                    continue
                missing.append(name)
        self.assertEqual(missing, [], f"seed={SEED}: live aliases passed the simulated stop check")


if __name__ == "__main__":
    unittest.main()
