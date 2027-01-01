"""Seeded, temporary-only tests of backup, restore and report publication.

Run python -B -m unittest test_storage_properties. Run test_repro_storage separately
to see the unresolved counterexamples. No host account or network is required.
"""
from concurrent.futures import ThreadPoolExecutor
from contextlib import contextmanager
import json
import os
from pathlib import Path, PurePosixPath
import random
from tempfile import TemporaryDirectory
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import claude_local_data as local
import config_snapshot as snapshots
import desktop_check
import environment_report as reports
from test_share_overwrite import LEGACY_SHARE


SEED = int(os.environ.get("HAVEN_TEST_SEED", "1729"), 0)


@contextmanager
def local_fixture():
    """Only the temporary tree is real. Drive, ACL and process checks are stubs."""
    with TemporaryDirectory() as directory, \
            patch.object(snapshots, "storage_problem", return_value=None), \
            patch.object(snapshots, "_windows_long_path_if_exists", side_effect=lambda path: path), \
            patch.object(snapshots, "restrict_private_permissions"), \
            patch.object(snapshots.subprocess, "run", side_effect=AssertionError("unexpected process")):
        yield Path(directory).resolve()


def process_check(root, reply, *, wow64=False):
    env = {"PROCESSOR_ARCHITEW6432": "AMD64"} if wow64 else {}
    with patch.object(snapshots, "os", SimpleNamespace(name="nt", environ=env)), \
            patch.object(snapshots, "_trusted_windows_system_root", return_value=str(root)), \
            patch.object(snapshots.subprocess, "run", side_effect=reply) as run:
        snapshots.ensure_v2rayn_stopped()
        return run.call_args.args[0][0]


def configuration(root, rng):
    target = root / "配置 demo"
    target.mkdir()
    (target / snapshots.CONFIG_NAME).write_bytes(b"{}")
    (target / "empty").mkdir()
    for i in range(rng.randint(1, 4)):
        folder = target / f"profile {i}"
        folder.mkdir()
        (folder / "fixture.db").write_bytes(rng.randbytes(rng.randint(0, 256)))
    return target


class StorageProperties(unittest.TestCase):
    def setUp(self):
        self.rng = random.Random(SEED)

    def test_current_and_legacy_formats_recover_without_touching_the_source(self):
        # b015f0f. Upgrade compatibility includes both pre-guide and pre-launcher backups.
        for trial in range(9):
            with self.subTest(seed=SEED, trial=trial), local_fixture() as root:
                target = configuration(root, self.rng)
                original = snapshots.inventory(target)
                backup = snapshots.create_snapshot(target, root / "backups")
                manifest = backup / snapshots.MANIFEST_NAME
                data = json.loads(manifest.read_bytes())
                if trial % 3 == 1:
                    (backup / snapshots.FIRST_AID_NAME).unlink()
                    del data["launcher"][snapshots.FIRST_AID_NAME]
                elif trial % 3 == 2:
                    for item in data.pop("launcher"):
                        (backup / item).unlink()
                manifest.write_text(json.dumps(data), encoding="utf-8")
                (target / snapshots.CONFIG_NAME).write_bytes(b"newer")
                live = snapshots.inventory(target)
                self.assertEqual(snapshots.verify_snapshot(backup), (target, original))
                for _ in range(2):
                    recovered = snapshots.recover_snapshot(backup, root)
                    self.assertEqual(snapshots.inventory(recovered), original)
                    self.assertEqual(snapshots.inventory(target), live)

    def test_modified_payload_or_launcher_never_reaches_promotion(self):
        # 66db57b / b015f0f. Changes to any member invalidate the snapshot.
        for trial in range(8):
            with self.subTest(seed=SEED, trial=trial), local_fixture() as root:
                target = configuration(root, self.rng)
                backup = snapshots.create_snapshot(target, root / "backups")
                before = snapshots.inventory(target)
                members = [backup / item for item in snapshots.LAUNCHER_FILES]
                members += [backup / snapshots.PAYLOAD_NAME / name for name in before["files"]]
                self.rng.shuffle(members)
                for member in members:
                    old = member.read_bytes()
                    member.write_bytes(old + self.rng.randbytes(1))
                    with patch.object(snapshots, "ensure_v2rayn_stopped") as check, \
                            self.assertRaises(snapshots.SnapshotError):
                        snapshots.restore_snapshot(backup, target, apply=True, client_stopped=True)
                    check.assert_not_called()
                    self.assertEqual(snapshots.inventory(target), before)
                    member.write_bytes(old)
                self.assertEqual(snapshots.verify_snapshot(backup)[1], before)

    def test_interruption_before_or_after_each_rename_preserves_live_state(self):
        # b015f0f. The rename may already have completed when an interrupt arrives.
        for trial in range(12):
            absent = trial % 3 == 0
            boundary = "previous" if trial % 3 == 1 else "prepared"
            after = bool(trial % 2)
            error = self.rng.choice([KeyboardInterrupt, OSError])
            with self.subTest(seed=SEED, trial=trial, boundary=boundary, after=after), local_fixture() as root:
                target = configuration(root, self.rng)
                backup = snapshots.create_snapshot(target, root / "backups")
                if absent:
                    snapshots.safe_rmtree(target)
                else:
                    (target / snapshots.CONFIG_NAME).write_bytes(self.rng.randbytes(32))
                    before = snapshots.inventory(target)
                rename = Path.rename
                fired = []

                def interrupt(source, destination):
                    hit = destination.name == "previous" if boundary == "previous" else source.name == "prepared"
                    if hit:
                        fired.append(True)
                        if after:
                            rename(source, destination)
                        raise error()
                    return rename(source, destination)

                with patch.object(snapshots, "ensure_v2rayn_stopped"), patch.object(Path, "rename", interrupt), \
                        self.assertRaises(snapshots.SnapshotError):
                    snapshots.restore_snapshot(backup, target, apply=True, client_stopped=True)
                self.assertEqual(fired, [True])
                self.assertEqual(target.exists(), not absent)
                if not absent:
                    self.assertEqual(snapshots.inventory(target), before)
                if after and boundary == "prepared":
                    failed, = root.glob(".v2rayn-restore-*/failed")
                    self.assertEqual(snapshots.inventory(failed), snapshots.verify_snapshot(backup)[1])

    def test_live_edit_at_final_preflight_is_never_overwritten(self):
        for trial in range(6):
            with self.subTest(seed=SEED, trial=trial), local_fixture() as root:
                target = configuration(root, self.rng)
                backup = snapshots.create_snapshot(target, root / "backups")
                member = self.rng.choice(list(snapshots.inventory(target)["files"]))
                edit = b"concurrent" + self.rng.randbytes(8)

                def check():
                    if stopped.call_count == 2:
                        (target / member).write_bytes(edit)

                with patch.object(snapshots, "ensure_v2rayn_stopped", side_effect=check) as stopped, \
                        self.assertRaises(snapshots.SnapshotError):
                    snapshots.restore_snapshot(backup, target, apply=True, client_stopped=True)
                self.assertEqual((target / member).read_bytes(), edit)
                self.assertEqual(list(root.glob(".v2rayn-restore-*")), [])

    def test_unique_detached_directories_for_concurrent_recovery(self):
        # Independent recoveries must neither share output nor modify the source.
        with local_fixture() as root, ThreadPoolExecutor(max_workers=4) as pool:
            target = configuration(root, self.rng)
            expected = snapshots.inventory(target)
            backup = snapshots.create_snapshot(target, root / "backups")
            jobs = [pool.submit(snapshots.recover_snapshot, backup, root) for _ in range(8)]
            copies = [job.result() for job in jobs]
            self.assertEqual(len(set(copies)), len(copies))
            for copy in copies:
                self.assertEqual(snapshots.inventory(copy), expected)
            self.assertEqual(snapshots.inventory(target), expected)

    def test_concurrent_desktop_exports_have_one_complete_winner(self):
        # 59419e0. All writers target one new file. No writer may overwrite a winner.
        with local_fixture() as root, ThreadPoolExecutor(max_workers=4) as pool:
            for trial in range(8):
                target = root / f"summary-{trial}.html"
                pages = [f"<html>trial {trial} writer {i} {self.rng.randbytes(256).hex()}</html>"
                         for i in range(6)]

                def save(page):
                    try:
                        desktop_check.save_share(target, desktop_check.Results((), "", page))
                    except FileExistsError:
                        return None
                    return page

                winners = [page for page in pool.map(save, pages) if page is not None]
                self.assertEqual(winners, [target.read_text(encoding="utf-8")])

    def test_renamed_and_legacy_shares_block_private_replacement(self):
        # 59419e0. Marker and legacy title remain effective across renames.
        pages = [reports.render_share_html({}), LEGACY_SHARE.format(""),
                 LEGACY_SHARE.format("<th>old evidence</th>")]
        with local_fixture() as root:
            for trial in range(24):
                page = pages[trial % len(pages)]
                encoding = self.rng.choice(("utf-8", "utf-8-sig"))
                data = page.replace("\n", self.rng.choice(("\n", "\r\n"))).encode(encoding)
                path = root / f"renamed-{trial}.{self.rng.choice(('json', 'html', 'txt'))}"
                path.write_bytes(data)
                with self.subTest(seed=SEED, trial=trial), self.assertRaises(ValueError):
                    reports._write_text_safely(path, "private fixture", private=True)
                self.assertEqual(path.read_bytes(), data)
            self.assertFalse(list(root.glob("*.part")))

    def test_private_write_errors_preserve_existing_report_and_remove_partial(self):
        with local_fixture() as root:
            path = root / "private.json"
            for trial in range(8):
                before = self.rng.randbytes(24)
                path.write_bytes(before)
                error = self.rng.choice((KeyboardInterrupt, OSError))
                with patch.object(reports.os, "replace", side_effect=error), self.assertRaises(error):
                    reports._write_text_safely(path, "replacement", private=True)
                self.assertEqual(path.read_bytes(), before)
                self.assertEqual(list(root.iterdir()), [path])

    def test_native_process_check_rejects_all_but_explicit_zero(self):
        # 334f955. Resolve Sysnative only under WOW64 when actually present.
        with local_fixture() as root:
            relative = Path("WindowsPowerShell/v1.0/powershell.exe")
            native = root / "Sysnative" / relative
            native.parent.mkdir(parents=True)
            for trial in range(24):
                wow64, exists = bool(trial & 1), bool(trial & 2)
                if exists:
                    native.touch()
                else:
                    native.unlink(missing_ok=True)
                out = self.rng.choice([b"1", b"", b"?", b"0\n1", b"invalid"])
                with self.subTest(seed=SEED, trial=trial), self.assertRaises(snapshots.SnapshotError):
                    process_check(root, lambda *a, **kw: SimpleNamespace(stdout=out), wow64=wow64)
                actual = process_check(root, lambda *a, **kw: SimpleNamespace(stdout=b"0\r\n"), wow64=wow64)
                self.assertEqual(Path(actual), native if wow64 and exists else root / "System32" / relative)

    def test_topmost_exact_mount_controls_storage_choice(self):
        # 66db57b. Synthetic mount table, including a space in the mount name.
        with patch.object(snapshots, "sys", SimpleNamespace(platform="linux")), \
                patch.object(snapshots, "_read_proc_mounts") as mounts:
            for trial in range(48):
                network = self.rng.choice(sorted(snapshots.NETWORK_FS_TYPES))
                low, high = self.rng.sample([network, "ext4"], 2)
                mounts.return_value = (f"a / ext4\nb /my\\040folder {low}\nc /my\\040folder {high}\n"
                                       "d /my\\040folder/local ext4\n")
                for candidate, blocked in [("/my folder/data", high == network),
                                           ("/my folder/local/data", False), ("/my folder2", False)]:
                    issue = snapshots._unix_storage_problem(PurePosixPath(candidate))
                    self.assertEqual(bool(issue), blocked, (SEED, trial, candidate))

    def test_backup_header_option_equivalence_and_no_values_in_findings(self):
        # 66db57b / a70bdfe. Use synthetic literals and inert placeholder text.
        for trial in range(48):
            flag = self.rng.choice(("-H", "--header", "-Header", "-Headers"))
            key = self.rng.choice(("X-Api-Key", "Authorization", "X-Session-Secret"))
            literal = "fixture-" + self.rng.randbytes(5).hex()
            for value, expected in [(literal, True), ("${EXAMPLE_VARIABLE}", False)]:
                header = f"{key}: {value}"
                for args in ([flag, header], [f"{flag}={header}"]):
                    doc = json.loads(json.dumps({"args": args}), object_pairs_hook=local._JsonPairs)
                    findings = local._find_inline_secrets(doc)
                    self.assertEqual(bool(findings), expected, (SEED, trial, flag, key))
                    self.assertNotIn(literal, repr(findings))


if __name__ == "__main__":
    unittest.main()
