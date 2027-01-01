"""Storage invariants: snapshots, restore, checked reads, exports, source sync and packaging.

Seeded random search, stdlib only. Set HAVEN_TEST_SEED to replay another search and
HAVEN_TEST_SCALE to multiply the number of trials. Failures print the seed and a
greedily shrunk input. Minimal counterexamples are retained as regression tests.
Everything runs in temporary folders and does not use the network.
"""
import ast
import contextlib
import glob
import io
import itertools
import json
import ntpath
import os
from pathlib import Path, PurePosixPath, PureWindowsPath
import random
import shutil
import struct
import subprocess
import sys
import tempfile
from threading import Barrier, Thread
from types import SimpleNamespace
import unittest
from unittest.mock import patch
import zipfile

import build_routing
import config_snapshot as snap
import desktop_check
import environment_report as er
from mobile.validate_android_v2rayng import read_safe_json
from mobile.validate_shadowrocket import read_safe_profile
import refresh_allowlists
import risk_model
import test_auto_update as kit

SEED = int(os.environ.get("HAVEN_TEST_SEED", "1729"), 0)
SCALE = int(os.environ.get("HAVEN_TEST_SCALE", "1"))
LINK = ":" + "//"  # assembled, so the privacy gate finds no address in this file
WORDS = ("节点", "profiles", "a b", "[x]", "q'uo", "data", "manifest.json", "{n}", "é", "-v")


def tree(root):
    """Every entry below root with its bytes, read without the code under test."""
    root, found = Path(root), {}
    for folder, dirs, files in os.walk(root):
        for name in dirs + files:
            path = Path(folder, name)
            value = ("link", os.readlink(path)) if path.is_symlink() else \
                "dir" if path.is_dir() else path.read_bytes()
            found[path.relative_to(root).as_posix()] = value
        dirs[:] = [d for d in dirs if d not in (".git", "__pycache__")]
    return {k: v for k, v in found.items() if k.split("/")[0] != ".git" and "__pycache__" not in k}


def build(root, entries):
    """Write (path, bytes or None for a folder) entries below root."""
    root.mkdir(parents=True)
    for name, data in entries:
        path = root / name
        (path if data is None else path.parent).mkdir(parents=True, exist_ok=True)
        if data is not None:
            path.write_bytes(data)
    return tree(root)


def random_entries(rng):
    """A small tree. Generated names never collide as file and folder, or by letter case."""
    entries = [(snap.CONFIG_NAME, rng.randbytes(rng.randint(0, 40)))]
    for i in range(rng.randint(0, 7)):
        parts = [f"d{rng.randint(0, 2)}{rng.choice(WORDS)}" for _ in range(rng.randint(0, 3))]
        folder = not rng.randrange(4)
        leaf = f"{'e' if folder else 'f'}{i}{rng.choice(WORDS)}"
        size = rng.choice((0, 1, 9, 300))
        entries.append(("/".join(parts + [leaf]), None if folder else rng.randbytes(size)))
    return entries


class Faults:
    """Wrap functions; the n-th call, counted over all of them, fails before or after its effect."""

    def __init__(self, targets, faults):
        self.targets, self.faults, self.calls = targets, {n: (when, kind) for n, when, kind in faults}, 0

    def wrap(self, real):
        def call(*args, **kwargs):
            self.calls += 1
            when, kind = self.faults.get(self.calls, (None, None))
            if when == "before":
                raise kind("injected")
            result = real(*args, **kwargs)
            if when == "after":
                raise kind("injected")
            return result
        return call

    def __enter__(self):
        with contextlib.ExitStack() as stack:
            for owner, name in self.targets:
                stack.enter_context(patch.object(owner, name, self.wrap(getattr(owner, name))))
            self.stack = stack.pop_all()
        return self

    def __exit__(self, *exc):
        return self.stack.__exit__(*exc)


def windows_parts(text):
    """Folded components of a drive path, resolving "." and ".." without ntpath."""
    out = []
    for part in text[2:].replace("/", "\\").split("\\"):
        if part == "..":
            out = out[:-1]
        elif part not in ("", "."):
            out.append(part.casefold())
    return [text[0].casefold()] + out


class Case(unittest.TestCase):
    def setUp(self):
        self.rng = random.Random(f"{SEED}/{self.id().split('.')[-1]}")
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.base = Path(temp.name).resolve()
        self.count = 0

    def start(self, patcher):
        patcher.start()
        self.addCleanup(patcher.stop)

    def room(self):
        self.count += 1
        room = self.base / str(self.count)
        room.mkdir()
        return room

    def search(self, trials, make, check):
        """check(list) asserts. On failure drop items while it still fails, then report."""
        def error(case):
            try:
                check(case)
            except (Exception, KeyboardInterrupt) as exc:  # one that escapes is a counterexample too
                return f"{type(exc).__name__}: {exc}"

        for trial in range(trials * SCALE):
            case = make(self.rng)
            message = error(case)
            if message is None:
                continue
            index = 0
            while index < len(case):
                smaller = case[:index] + case[index + 1:]
                shorter = error(smaller)
                if shorter is None:
                    index += 1
                else:
                    case, message = smaller, shorter
            self.fail(f"seed={SEED} trial={trial} minimal={case!r}\n{message}")

    def symlink(self, link, target):
        """False where the account may not create links (ordinary Windows accounts)."""
        try:
            link.symlink_to(target, target_is_directory=target.is_dir())
        except (OSError, NotImplementedError):
            return False
        return True


class SnapshotProperties(Case):
    def snapshot(self, room, entries, name="guiConfigs"):
        source = room / name
        truth = build(source, entries)
        return source, truth, snap.create_snapshot(source, room / "backups")

    def test_backup_and_recovery_return_every_byte_and_the_exact_original_path(self):
        def check(entries):
            room = self.room()
            # The path is pasted into the generated restore.py: quotes and braces must survive.
            letters = "ab'{}% 节" + ('"\\\n' if os.name == "posix" else "")
            name = "".join(self.rng.choices(letters, k=6)).strip() + "x"
            source, truth, made = self.snapshot(room, entries, name)
            self.assertEqual(tree(made / "data"), truth)
            original, listed = snap.verify_snapshot(made)
            self.assertEqual((str(original), set(listed["files"]) | set(listed["directories"])),
                             (str(source), set(truth)))
            constants = {node.value for node in ast.walk(ast.parse((made / "restore.py").read_text("utf-8")))
                         if isinstance(node, ast.Constant)}
            self.assertIn(str(source), constants)
            copies = [snap.recover_snapshot(made, room) for _ in range(2)]
            self.assertNotEqual(*copies)
            for copy in (*copies, source):
                self.assertEqual(tree(copy), truth)
            if os.name == "posix":  # plain-text passwords: no other account may enter
                self.assertEqual([p.stat().st_mode & 0o77 for p in (made, *(c.parent for c in copies))], [0] * 3)

        self.search(10, random_entries, lambda case: check(
            case if case and case[0][0] == snap.CONFIG_NAME else [(snap.CONFIG_NAME, b"")] + case))

    def test_any_difference_from_the_manifest_is_refused_and_nothing_is_extracted(self):
        entries = [(snap.CONFIG_NAME, b"{}"), ("p/one", b"11"), ("p/two", b"22"), ("empty", None)]

        def check(edits):
            room = self.room()
            _, _, made = self.snapshot(room, entries)
            before = tree(made)
            for action, victim, seed in edits:
                path, rng = made / victim, random.Random(seed)
                if not os.path.lexists(path):
                    continue
                data = path.read_bytes() if path.is_file() else None
                if action == "add":
                    (path if data is None else path.parent).joinpath("extra").write_bytes(b"")
                elif action == "folder":
                    (path if data is None else path.parent).joinpath("extra dir").mkdir(exist_ok=True)
                elif action == "delete":
                    shutil.rmtree(path) if data is None else path.unlink()
                elif action == "rename":
                    path.rename(path.with_name(path.name + "2"))
                elif action == "swap" and data is not None:  # same size, different hash
                    path.write_bytes(data[::-1] if data != data[::-1] else bytes(b ^ 1 for b in data))
                elif action == "cut" and data:
                    path.write_bytes(data[:rng.randrange(len(data))])
                elif action == "hardlink" and data is not None:
                    path.unlink()
                    (room / "outside").write_bytes(data)
                    os.link(room / "outside", path)
                    before = dict(before, hardlinked=1)
                elif action == "symlink":
                    path.rename(room / "moved")
                    if not self.symlink(path, room / "moved"):
                        (room / "moved").rename(path)
            if tree(made) == before:
                snap.verify_snapshot(made)
                return
            for call in (snap.verify_snapshot, lambda p: snap.recover_snapshot(p, room)):
                with self.assertRaises((snap.SnapshotError, FileNotFoundError)):
                    call(made)
            self.assertFalse(list(room.glob("v2rayn-recovery-*")))

        actions = ("add", "folder", "delete", "rename", "swap", "cut", "hardlink", "symlink")
        victims = ("data", "data/p", "data/p/one", "data/p/two", "data/empty", "data/" + snap.CONFIG_NAME,
                   "restore.py", "config_snapshot.py", snap.FIRST_AID_NAME, "manifest.json")
        # manifest.json: only edits that cannot leave it equivalent (not a cut final newline).
        every = [pair for pair in itertools.product(actions, victims) if pair != ("cut", "manifest.json")]
        pairs = itertools.cycle(every)
        self.search(len(every), lambda rng: [(*next(pairs), rng.random())], check)

    def test_damaged_manifests_give_a_clear_refusal_never_another_exception(self):
        source, _, made = self.snapshot(self.room(), [(snap.CONFIG_NAME, b"{    }"), ("p/one", b"1")])
        path = made / "manifest.json"
        original = path.read_text("utf-8")
        # None of these equals a value of the intact manifest.
        junk = (None, [], {}, "", "x", -1, 2, 1e400, "../x", "C:x", "\0", [[1]], {"files": []}, "\ud800")

        def damage(rng):
            kind = rng.choice(("value", "value", "delete", "bytes", "whole", "extra"))
            return [(kind, rng.random(), rng.choice(junk))]

        def check(edits):
            data, same = json.loads(original), True
            raw = None
            for kind, seed, value in edits:
                rng, node = random.Random(seed), data
                while True:
                    key = rng.choice(sorted(node))
                    if not isinstance(node[key], dict) or not node[key] or rng.random() < .4:
                        break
                    node = node[key]
                if kind == "extra":  # unknown top-level keys belong to later versions
                    data["future"] = value
                elif kind == "value":
                    same, node[key] = False, value
                elif kind == "delete":
                    same = False
                    del node[key]
                elif kind == "whole":
                    same, raw = False, rng.choice((json.dumps(value).encode(), b"[" * 100000, b"9" * 5000))
                else:
                    same, text = False, original.encode()
                    raw = text[:rng.randrange(len(text) - 2)] + rng.choice((b"\xff", b"\0", b"", b"{"))
            path.write_bytes(raw if raw is not None else json.dumps(data).encode())
            if same:
                self.assertEqual(snap.verify_snapshot(made)[0], source)
            else:
                with self.assertRaises(snap.SnapshotError):
                    snap.verify_snapshot(made)

        self.search(150, damage, check)

    def test_a_failed_backup_or_recovery_never_publishes_a_partial_copy(self):
        entries = [(snap.CONFIG_NAME, b"{}"), ("p/one", b"1"), ("p/two", b"2"), ("empty", None)]
        targets = [(Path, n) for n in ("rename", "mkdir", "write_text")] + [(shutil, "copy2")] + [
            (snap, n) for n in ("inventory", "restrict_private_permissions", "copy_tree", "verify_snapshot")]
        source, truth, made = self.snapshot(self.room(), entries)
        kept = tree(made)

        def check(faults):
            room = self.room()
            with Faults(targets, faults) as run, contextlib.suppress(OSError, KeyboardInterrupt):
                snap.create_snapshot(source, room / "backups")
            self.assertTrue(0 < run.calls <= last, f"{run.calls} calls: raise the bound so every one can fail")
            visible = list((room / "backups").iterdir()) if (room / "backups").exists() else []
            if all(n > run.calls for n, *_ in faults):  # the fault was never due
                self.assertEqual(len(visible), 1)
            self.assertFalse([p.name for p in visible if p.name.startswith(".")])
            for path in visible:
                self.assertEqual(snap.verify_snapshot(path)[0], source)
                self.assertEqual(tree(path / "data"), truth)
            with Faults(targets, faults), contextlib.suppress(OSError, KeyboardInterrupt):
                snap.recover_snapshot(made, room)
            for folder in room.glob("v2rayn-recovery-*"):  # finished before the fault was due
                self.assertEqual(tree(folder / "guiConfigs"), truth)
            self.assertEqual((tree(source), tree(made)), (truth, kept))

        last = 26
        every = list(itertools.product(range(1, last + 1), ("before", "after"), (OSError, KeyboardInterrupt)))
        points = itertools.cycle(every)
        self.search(len(every), lambda rng: [next(points)], check)

    def test_a_copy_that_goes_wrong_without_an_error_is_never_published(self):
        """A disk or sync tool can damage a copy, or change the original, while every call reports success."""
        entries = [(snap.CONFIG_NAME, b"{}"), ("p/one", b"11"), ("p/two", b"22")]
        older = [(snap.CONFIG_NAME, b"old")]
        kinds = ("cut", "other bytes", "missing", "original changed")

        def check(case):
            for action, kind, victim in case:
                room, copied, real = self.room(), [], shutil.copy2
                source, truth, made = self.snapshot(room, entries)
                if action == "restore":
                    shutil.rmtree(source)
                    truth = build(source, older)

                def copy(origin, target, **options):
                    real(origin, target, **options)
                    copied.append(target)
                    if len(copied) == victim:
                        path = Path(origin if kind == "original changed" else target)
                        data = path.read_bytes()
                        if kind == "missing":
                            path.unlink()
                        else:
                            path.write_bytes(data[:-1] if kind == "cut" else bytes(b ^ 1 for b in data))

                before = set(room.rglob("*"))
                with patch.object(snap.shutil, "copy2", copy), patch.object(snap, "ensure_v2rayn_stopped"), \
                        self.assertRaises(snap.SnapshotError):
                    if action == "backup":
                        snap.create_snapshot(source, room / "backups")
                    elif action == "recover":
                        snap.recover_snapshot(made, room)
                    else:
                        snap.restore_snapshot(made, source, apply=True, client_stopped=True)
                self.assertGreaterEqual(len(copied), victim)
                # A damaged restore copy may stay in its marked folder; nothing else may appear.
                extra = {p for p in set(room.rglob("*")) - before if ".v2rayn-restore-" not in str(p)}
                self.assertFalse(extra)
                if (action, kind) != ("backup", "original changed"):
                    self.assertEqual(tree(source), truth)

        every = itertools.cycle(itertools.product(("backup", "recover", "restore"), kinds, (1, 2, 3)))
        self.search(36, lambda rng: [next(every)], check)

    def test_restore_interrupted_anywhere_keeps_the_old_configuration_and_says_where(self):
        """Up to three faults: promotion, rollback and cleanup. Messages must stay true."""
        new, old = [(snap.CONFIG_NAME, b"new"), ("p/n", b"1")], [(snap.CONFIG_NAME, b"old"), ("p/o", b"22")]
        targets = [(Path, "rename"), (snap, "_directory_id"), (snap, "inventory"), (snap, "copy_tree")]

        room = self.room()
        target, wanted, made = self.snapshot(room, new)

        def check(case):
            faults = [item for item in case if item != "absent"]
            for path in (target, *room.glob(".v2rayn-restore-*")):
                shutil.rmtree(path, ignore_errors=True)
            prior = None if "absent" in case else build(target, old)
            message, error = "", None
            with Faults(targets, faults), patch.object(snap, "ensure_v2rayn_stopped"):
                try:
                    previous = snap.restore_snapshot(made, target, apply=True, client_stopped=True)
                except (snap.SnapshotError, OSError, KeyboardInterrupt) as exc:
                    message = str(exc)
                    error = exc
                    while exc := exc.__context__:  # an uncaught Ctrl+C prints these as well
                        if str(exc).startswith("Automatic recovery failed"):
                            message = str(exc)
            now = tree(target) if target.exists() else None
            moved = [tree(p) for p in room.glob(".v2rayn-restore-*/previous")]
            self.assertTrue(prior is None or prior == now or prior in moved, "the old configuration is gone")
            if error is None:
                self.assertEqual((now, previous and tree(previous)), (wanted, prior))
            elif message.startswith("Automatic recovery failed"):
                self.assertGreater(len(faults), 1, "a single fault must be undone completely")
                if prior not in (None, now):  # the folder the message names is then the only way back
                    self.assertTrue(any(p.name in message for p in room.glob(".v2rayn-restore-*")), message)
                self.assertIn(now, (prior, wanted, None))
            elif isinstance(error, KeyboardInterrupt):  # no warning on screen, so never half done
                self.assertIn(now, (prior, wanted))
            else:  # every other message means: nothing was replaced
                self.assertEqual(now, prior, message)
            self.assertEqual(snap.verify_snapshot(made)[0], target)

        def make(rng):
            at, faults = 0, []
            for reach in (34, 12, 12)[:rng.randint(1, 3)]:  # later faults soon after: inside the rollback
                at += rng.randint(1, reach)
                faults.append((at, rng.choice(("before", "after")), rng.choice((OSError, KeyboardInterrupt))))
            return faults + ["absent"] * (rng.random() < .25)

        self.search(300, make, check)

    def test_backups_and_recoveries_at_the_same_moment_do_not_mix(self):
        for _ in range(2 * SCALE):
            room = self.room()
            source, truth, made = self.snapshot(room, random_entries(self.rng))
            jobs, results = 6, []
            gate = Barrier(jobs)

            def work(number):
                gate.wait()
                results.append(snap.create_snapshot(source, room / "backups") / "data" if number % 2
                               else snap.recover_snapshot(made, room))

            threads = [Thread(target=work, args=(n,)) for n in range(jobs)]
            for thread in threads:
                thread.start()
            for thread in threads:
                thread.join(30)
            self.assertEqual(len(set(results)), jobs, f"seed={SEED}")
            for path in results:
                self.assertEqual(tree(path), truth, f"seed={SEED}")
            self.assertFalse(list((room / "backups").glob(".*")))

    def test_overlapping_locations_are_refused_however_the_path_is_spelled(self):
        root = self.room()

        def spell(parts, detours):
            text = []
            for i, part in enumerate(parts):
                text += {1: ["."], 2: ["zz", ".."]}.get(detours[i % len(detours)], []) + [part]
            return str(root) + os.sep + os.sep.join(text)

        def check(case):
            if len(case) < 2:
                return
            (one, d1), (two, d2) = case[:2]
            short, long = sorted((one, two), key=len)
            left, right = (snap.local_path(spell(*pair)) for pair in case[:2])
            if long[:len(short)] == short:
                with self.assertRaises(snap.SnapshotError):
                    snap.ensure_distinct(left, right)
            else:
                snap.ensure_distinct(left, right)

        # "a" and "ab" share text but not a folder.
        self.search(200, lambda rng: [(rng.choices(("a", "ab", "b"), k=rng.randint(1, 3)),
                                       rng.choices((0, 1, 2), k=3)) for _ in range(2)], check)


class PathProperties(Case):
    def test_snapshots_from_another_system_open_but_never_replace_anything(self):
        """1b0dd08: absolute paths of the other system were reported as a broken snapshot."""
        room = self.room()
        source = room / "guiConfigs"
        truth = build(source, [(snap.CONFIG_NAME, b"{}")])
        made = snap.create_snapshot(source, room / "backups")
        path = made / "manifest.json"
        manifest = json.loads(path.read_text("utf-8"))
        windows = sys.platform == "win32"

        def make(rng):
            tail = rng.choices(("节点", "a b", "v2rayN", "..", "x.y"), k=rng.randint(0, 4))
            sep = rng.choice("\\/")
            good = ["/" + "/".join(tail)] if windows else [f"{d}:{sep}{sep.join(tail)}" for d in "cDz"]
            bad = ["", sep.join(tail) or ".", "~" + sep + "x", "C:" + "".join(tail), "1:\\x", "ｃ:\\x",
                   "\\\\srv\\share\\x", "\\\\?\\C:\\x", "\\\\.\\C:\\x"] + ([] if windows else ["\\" + sep.join(tail)])
            valid = rng.random() < .5
            return [(rng.choice(good if valid else bad), valid)]

        def check(case):
            for value, valid in case:
                path.write_text(json.dumps(dict(manifest, source=value)), encoding="utf-8")
                if not valid:
                    with self.assertRaises(snap.SnapshotError):
                        snap.verify_snapshot(made)
                    continue
                kind = PurePosixPath if windows else PureWindowsPath
                self.assertEqual(snap.verify_snapshot(made)[0], kind(value))
                copy = snap.recover_snapshot(made, room)
                self.assertEqual(tree(copy), truth)
                shutil.rmtree(copy.parent)
                with patch.object(snap, "ensure_v2rayn_stopped"), self.assertRaises(snap.SnapshotError):
                    snap.restore_snapshot(made, source, apply=True, client_stopped=True)
                self.assertEqual(tree(source), truth)

        self.search(70, make, check)

    def test_windows_sync_folders_are_found_in_any_spelling(self):
        """b4cf951: OneDrive folders were accepted for plain-text backups."""
        names = ("Users", "李", "OneDrive", "OneDrive - Work", "OneDrive2", "x")

        def spell(rng, folders):
            text = [rng.choice("cCdD") + ":"]
            for name in folders:
                text += rng.choice(([], [], ["."], ["tmp", ".."], [""])) + [rng.choice((name, name.swapcase()))]
            return rng.choice("\\/").join(text) + rng.choice(("", "\\")) + ("\\" if len(text) == 1 else "")

        def make(rng):
            cloud = rng.choices(names, k=rng.randint(0, 3))
            inside = cloud + rng.choices(names, k=rng.randint(0, 2))
            other = rng.choices(names, k=rng.randint(1, 4))
            junk = rng.choice(("", "  ", "OneDrive", "\\\\srv\\OneDrive", "C:OneDrive"))
            return [(rng.choice(snap.WINDOWS_SYNC_ENV_VARS), rng.choice((spell(rng, cloud), junk)),
                     spell(rng, rng.choice((inside, other))))]

        def check(case):
            for name, value, chosen in case:
                clouds = [windows_parts(value)] if value[1:3] in (":\\", ":/") else []
                # A whole drive is no folder.
                hit = any(len(c) > 1 and windows_parts(chosen)[:len(c)] == c for c in clouds)
                env = dict(dict.fromkeys(snap.WINDOWS_SYNC_ENV_VARS, ""), **{name: value})
                with patch.object(snap.sys, "platform", "win32"), patch.dict(os.environ, env), \
                        patch.object(snap, "_windows_drive_type", return_value=3):
                    if hit:
                        with self.assertRaisesRegex(snap.SnapshotError, "cloud-synced"):
                            snap.local_path(chosen)
                    else:
                        self.assertEqual(windows_parts(str(snap.local_path(chosen))), windows_parts(chosen))

        self.search(400, make, check)

    def test_windows_paths_end_on_a_drive_letter_or_are_refused(self):
        pieces = ("\\", "/", "..", ".", "a", "C:", "d:", "?", "节", " ", "\\\\", "UNC", "Device", "??", ":", "~")

        def check(case):
            value = "".join(case)
            with patch.object(snap.sys, "platform", "win32"):
                try:
                    path = str(snap.recorded_path(value))
                except (snap.SnapshotError, RuntimeError):
                    self.assertNotRegex(value, r"\A[A-Za-z]:[\\/]", "an ordinary drive path was refused")
                    return
                self.assertRegex(path, r"\A[A-Za-z]:\\")
                self.assertNotIn("..", path.split("\\"))
                if value[:1].isascii() and value[:1].isalpha() and value[1:3] in (":\\", ":/"):  # "/:\\" has no drive letter
                    self.assertEqual(windows_parts(path), windows_parts(value))
                self.assertNotRegex(value.replace("/", "\\").casefold(), r"\A(\\\\|\\\?\?\\|\\device\\)")
                self.assertEqual(str(snap.recorded_path(path)), path)  # stable when a manifest is read again

        # Random pieces alone form a usable path in only a few per cent of the cases.
        self.search(1500, lambda rng: rng.choice(([], ["C:", "\\"], ["d:", "/"])) +
                    rng.choices(pieces, k=rng.randint(1, 7)), check)

    def test_linux_network_mounts_are_found_through_nesting_escapes_and_overmounts(self):
        local, remote = ("ext4", "btrfs", "tmpfs"), ("nfs4", "CIFS", "fuse.sshfs", "9p")

        def escape(text):
            return "".join(f"\\{ord(c):03o}" if c in " \t\n\\#" else c for c in text)

        def check(case):
            mounts = [((), "ext4")] + [item for item in case if len(item) == 2]
            lines = [f"dev {escape('/' + '/'.join(point))} {kind} rw 0 0" for point, kind in mounts]
            for *_, target in [item for item in case if len(item) == 3]:
                # Deepest mount point wins, then the one mounted last.
                held = max((len(p), i, k) for i, (p, k) in enumerate(mounts) if target[:len(p)] == p)
                with patch.object(snap.sys, "platform", "linux"), \
                        patch.object(snap, "_read_proc_mounts", return_value="\n".join(lines) + "\nbroken\n"):
                    problem = snap._unix_storage_problem(PurePosixPath("/" + "/".join(target)))
                self.assertEqual(problem is not None, held[2] in remote, (lines, target))

        def make(rng):
            def place(low):
                return tuple(rng.choices(("mnt", "mnt2", "a b", "盘", "t\tb", "b\\040", "n#\n", "共享\u3000盘", "a\u2028b", "a\x85b"), k=rng.randint(low, 3)))
            return [(place(0), rng.choice(local + remote)) for _ in range(rng.randint(0, 5))] + [
                (0, 0, place(1)) for _ in range(6)]

        self.search(250, make, check)


class Refused(Exception):
    """The validate command ended with exit code 1."""


def validate_rule_file(path):
    errors = io.StringIO()
    try:
        with contextlib.redirect_stderr(errors), contextlib.redirect_stdout(io.StringIO()):
            return build_routing.main(["validate", str(path)])
    except SystemExit as stop:
        if stop.code != 1:
            raise
        raise Refused(errors.getvalue()) from None


class CheckedReaders(Case):
    """Files a person names on the command line: a link, a special file or a swapped file is refused.

    Each row: read(path), size limit, good content, value read, exception type and the texts for a wrong
    kind of file, a file over the limit, a link and a hard link. Then: which linked parent folders are accepted.
    """
    LINKED = "The path contains a symbolic link or reparse point."
    HARD = "The path contains a hard-linked file."
    LIST = ("Use a regular local UTF-8 domain list up to 1 MiB without links.",) * 4
    RISK = ("Input file must be a non-empty regular local file within size limits.",) * 2 + (
        "Could not safely open a local input file (links and network paths are refused).",) * 2
    READERS = {
        "domain list": (build_routing._read_domain_entries, 1 << 20, b"domain:a", ["domain:a"],
                        (ValueError,) * 4, LIST, ()),
        "validate": (validate_rule_file, 1 << 24, Path(build_routing.__file__).with_name(
            "routing-template.json").read_bytes(), 0, (Refused,) * 4,
            tuple(f"Error: {text}\n" for text in ("Input must be a regular local file.",) * 2 + (LINKED, HARD)),
            ("parent", "above")),
        "risk model": (lambda path: risk_model._read_safe_bytes(path, 5000), 5000, b"a\r\n\x1ab", b"a\r\n\x1ab",
                       (risk_model.RiskModelError,) * 4, RISK, ()),
        "allow lists": (lambda path: refresh_allowlists.read_payload(path.name, path.parent), 1 << 23,
                        b"a\r\n\x1ab", b"a\r\n\x1ab", (ValueError,) * 2 + (snap.SnapshotError,) * 2,
                        ("f: source must be a regular local file", f"f: list exceeds {1 << 23} bytes", LINKED, HARD),
                        ("above",)),
        "Android": (read_safe_json, 1 << 20, b'{"a": 1}', {"a": 1}, (ValueError,) * 2 + (snap.SnapshotError,) * 2,
                    ("Rule file must be a regular local file under 1 MiB.",) * 2 + (LINKED, HARD),
                    ("parent", "above")),
        "Shadowrocket": (read_safe_profile, 1 << 20, b"a = 1", "a = 1",
                         (ValueError,) * 2 + (snap.SnapshotError,) * 2,
                         ("profile must be a regular local file under 1 MiB",) * 2 + (LINKED, HARD),
                         ("parent", "above")),
    }
    # Any of these ends the command with a short message.
    HANDLED = (OSError, ValueError, snap.SnapshotError, Refused)
    SILENT = ("domain list", "risk model")  # these never show a path

    def each(self, check, names=tuple(READERS)):
        """Call check(name, path, *row) for each reader with a fresh good file."""
        for name in names:
            path = self.room() / "f"
            path.write_bytes(self.READERS[name][2])
            with self.subTest(reader=name):
                check(name, path, *self.READERS[name])

    @contextlib.contextmanager
    def never_opened(self, path):
        def guard(real):
            def call(target, *args, **kwargs):
                if target == path or target == str(path):
                    raise AssertionError("the refused file was opened")
                return real(target, *args, **kwargs)
            return call

        with patch.object(os, "open", guard(os.open)), patch.object(io, "open", guard(io.open)):
            yield

    def test_only_a_plain_file_within_the_limit_is_read(self):
        def folder(path):
            path.unlink()
            path.mkdir()

        def fifo(path):
            path.unlink()
            os.mkfifo(path)

        def check(name, path, read, limit, good, value, kinds, texts, _):
            self.assertEqual(read(path), value)
            path.write_bytes(good.ljust(limit))
            read(path)  # exactly the limit is still fine
            cases = [(0, folder), (1, lambda path: os.truncate(path, limit + 1)),
                     (2, lambda path: self.to_link(path)), (3, lambda path: os.link(path, path.with_name("other")))]
            if hasattr(os, "mkfifo"):
                cases.append((0, fifo))
            for number, (row, change) in enumerate(cases):
                target = path.with_name(str(number)) / "f"
                target.parent.mkdir()
                target.write_bytes(good)
                if change(target) is False:
                    continue  # links are not available
                # Refused before it is opened. Only the allow list reader looks at the size afterwards.
                never = contextlib.nullcontext() if (name, row) == ("allow lists", 1) else self.never_opened(target)
                with self.subTest(case=number):
                    with never, self.assertRaises(kinds[row]) as caught:
                        read(target)
                    self.assertEqual((type(caught.exception), str(caught.exception)), (kinds[row], texts[row]))
            path.unlink()
            with self.assertRaises((FileNotFoundError, kinds[2])) as caught:
                read(path)
            if name in self.SILENT:
                self.assertEqual(str(caught.exception), texts[2])
            elif name == "validate":
                self.assertRegex(str(caught.exception), r"^Error: \[(Errno|WinError) 2\]")
            else:
                self.assertIs(type(caught.exception), FileNotFoundError)

        self.each(check)

    def test_each_reader_keeps_its_own_rule_for_linked_folders(self):
        def check(name, path, read, limit, good, value, kinds, texts, accepted):
            room = path.parent
            (room / "real/sub").mkdir(parents=True)
            (room / "real/sub/f").write_bytes(good)
            if not (self.symlink(room / "parent", room / "real/sub") and self.symlink(room / "above", room / "real")):
                self.skipTest("links are not available")
            for place, target in (("parent", "parent/f"), ("above", "above/sub/f")):
                with self.subTest(place=place):
                    if place in accepted:
                        self.assertEqual(read(room / target), value)
                        continue
                    with self.assertRaises(kinds[2]) as caught:
                        read(room / target)
                    self.assertEqual(str(caught.exception), texts[2])

        self.each(check)

    def test_the_file_is_checked_again_after_its_folder_is_resolved(self):
        def check(name, path, read, limit, good, value, kinds, texts, _):
            real = Path.resolve

            def resolve(folder, strict=False):
                if not path.with_name("other").exists():
                    os.link(path, path.with_name("other"))
                return real(folder, strict=strict)

            with patch.object(Path, "resolve", resolve), self.assertRaises(kinds[3]) as caught:
                read(path)
            self.assertEqual(str(caught.exception), texts[3])

        self.each(check, ("validate", "allow lists", "Android", "Shadowrocket"))

    # Changes to the named file. The old file stays under another name: its number could be used again at once.
    def to_link(self, path):
        path.rename(path.with_name("old"))
        return self.symlink(path, path.with_name("old"))

    def to_other_link(self, path):
        path.with_name("other").write_bytes(path.read_bytes())
        path.rename(path.with_name("old"))
        self.assertTrue(self.symlink(path, path.with_name("other")))

    def to_same_size(self, path):
        path.rename(path.with_name("old"))
        path.write_bytes(path.with_name("old").read_bytes())

    def to_folder(self, path):
        path.rename(path.with_name("old"))
        path.mkdir()

    def to_pipe(self, path):
        path.rename(path.with_name("old"))
        os.mkfifo(path)
        # Hold the other end, so an open that waits for it cannot stop the test run.
        return os.open(path, os.O_RDWR | os.O_NONBLOCK)

    def race(self, name, path, change):
        """Run change(path) after the check and just before the open. Return the error, or None."""
        opened, flags, taken, real_open, real_fdopen = [], [], [], os.open, os.fdopen

        def open_late(target, mode, *args, **kwargs):
            if os.fspath(target) != str(path) or opened:
                return real_open(target, mode, *args, **kwargs)
            flags.append(mode)
            opened.append(None)
            holder = change(path)
            try:
                opened[0] = real_open(target, mode, *args, **kwargs)
            finally:
                if type(holder) is int:
                    os.close(holder)
            return opened[0]

        def count_bytes(fd, *args, **kwargs):
            stream = real_fdopen(fd, *args, **kwargs)
            real_read = stream.read

            def read(*size):
                data = real_read(*size)
                taken.append(len(data))
                return data
            stream.read = read
            return stream

        error = None
        with patch.object(os, "open", open_late), patch.object(os, "fdopen", count_bytes):
            try:
                self.READERS[name][0](path)
            except self.HANDLED as exc:
                error = exc
        self.assertEqual(len(flags), 1, "the file was not opened through os.open")
        for flag in ("O_NOFOLLOW", "O_NONBLOCK", "O_BINARY", "O_CLOEXEC"):  # without O_NONBLOCK a pipe waits for ever
            wanted = getattr(os, flag, 0)
            self.assertEqual(flags[0] & wanted, wanted, flag)
        self.assertLessEqual(sum(taken), self.READERS[name][1] + 1)
        if opened[0] is not None:
            with self.assertRaises(OSError, msg="the descriptor was left open"):
                os.fstat(opened[0])
        if error is not None and name in self.SILENT:
            self.assertIs(type(error), self.READERS[name][4][2])
            self.assertNotIn(str(path), str(error))
        return error

    def refused(self, change):
        def check(name, path, *_):
            self.assertIsNotNone(self.race(name, path, change))

        self.each(check)

    def refused_by_the_check_after_the_open(self, change):
        """Each reader gives its own text. The system opened the file, so it has no error to report."""
        def check(name, path, read, limit, good, value, kinds, texts, _):
            error = self.race(name, path, change)
            text = "Input file changed or is not a regular local file." if name == "risk model" else texts[0]
            self.assertEqual((type(error), str(error)), (kinds[0], text))

        self.each(check)

    def test_a_file_swapped_for_another_of_the_same_size_is_refused(self):
        self.refused_by_the_check_after_the_open(self.to_same_size)
        if self.symlink(self.base / "probe", self.base):
            self.refused(self.to_other_link)
            with patch.object(os, "O_NOFOLLOW", 0, create=True):  # as on Windows, where the link is followed
                self.refused_by_the_check_after_the_open(self.to_other_link)

    @unittest.skipUnless(getattr(os, "O_NOFOLLOW", 0), "the system cannot open without following links")
    def test_a_file_swapped_for_a_link_is_refused(self):
        self.refused(self.to_link)  # still the same file, so only the open can notice

    def test_a_file_swapped_for_a_folder_or_removed_is_refused(self):
        if os.name == "posix":
            self.refused_by_the_check_after_the_open(self.to_folder)
        self.refused(self.to_folder)  # Windows does not open a folder
        self.refused(lambda path: path.unlink())

    @unittest.skipUnless(hasattr(os, "mkfifo"), "named pipes need POSIX")
    def test_a_file_swapped_for_a_named_pipe_is_refused(self):
        self.refused_by_the_check_after_the_open(self.to_pipe)
        # A new pipe can get the number of a file that was just deleted, so the number alone is not enough.
        with patch.object(os.path, "samestat", lambda *_: True):
            self.refused_by_the_check_after_the_open(self.to_pipe)

    def test_a_file_that_grows_after_the_check_is_refused_and_not_read_whole(self):
        def check(name, path, read, limit, good, value, kinds, texts, _):
            def grow(path):
                with path.open("ab") as stream:
                    stream.write(b" " * (limit + 5000))

            error = self.race(name, path, grow)  # also checks how much was read
            text = "Input file exceeds the offline size limit." if name == "risk model" else texts[1]
            self.assertEqual((type(error), str(error)), (kinds[1], text))

        self.each(check)

    def test_validate_counts_windows_line_ends_as_one_character(self):
        path = self.room() / "f"
        for raw, text in ((b"[\r\n}", "Expecting value: line 2 column 1 (char 2)"),
                          (b"\xef\xbb\xbf[\r\n}", "Expecting value: line 2 column 1 (char 2)"),
                          (b"[\r}", "Expecting value: line 2 column 1 (char 2)"),
                          (b"[\r\n\xff", "'utf-8' codec can't decode byte 0xff in position 3: invalid start byte")):
            path.write_bytes(raw)
            with self.subTest(raw=raw), self.assertRaises(Refused) as caught:
                validate_rule_file(path)
            self.assertEqual(str(caught.exception), f"Error: {text}\n")
        path.write_bytes(b"[\r\n}")
        with self.assertRaisesRegex(ValueError, r"line 2 column 1 \(char 3\)"):  # this one reads bytes
            read_safe_json(path)

    def test_mobile_readers_accept_a_folder_whose_final_name_windows_cannot_tell(self):
        # Path.resolve() allows for that on some RAM disks and virtual drives, resolve(strict=True) does not.
        real = Path.resolve

        def resolve(path, strict=False):
            if strict:
                raise OSError(1, "Incorrect function")
            return real(path)

        def check(name, path, read, limit, good, value, *_):
            with patch.object(Path, "resolve", resolve):
                self.assertEqual(read(path), value)

        self.each(check, ("Android", "Shadowrocket"))

        def strict(name, path, *_):  # this command has always asked for the final name
            with patch.object(Path, "resolve", resolve), self.assertRaisesRegex(Refused, "Incorrect function"):
                self.READERS[name][0](path)

        self.each(strict, ("validate",))

    def test_network_and_synced_folders_are_refused_even_behind_a_link(self):
        def check(name, path, read, limit, good, value, kinds, texts, _):
            net = path.parent / "net/sub"
            net.mkdir(parents=True)
            (net / "f").write_bytes(good)
            linked = self.symlink(path.parent / "short", net.parent)
            real = snap.storage_problem

            def problem(place):
                return "not local" if net.parent in (place, *Path(place).parents) else real(place)

            real_lstat = Path.lstat

            def lstat(place):  # Windows may send the login to a server as soon as a path on it is looked at
                if net.parent in (place, *place.parents):
                    raise AssertionError("the network path was touched")
                return real_lstat(place)

            for target in (net / "f", *([path.parent / "short/sub/f"] if linked else ())):
                with self.subTest(target=target.parent.parent.name), self.never_opened(net / "f"), \
                        patch.object(Path, "lstat", lstat), \
                        patch.object(snap, "storage_problem", problem), self.assertRaises(kinds[2]) as caught:
                    read(target)
                self.assertEqual(str(caught.exception), texts[2] if name in self.SILENT else
                                 "Error: not local\n" if name == "validate" else "not local")
            self.assertEqual(read(path), value)

        self.each(check)

    def test_the_risk_model_refuses_an_empty_file(self):
        path = self.room() / "f"
        path.touch()
        with self.never_opened(path), self.assertRaises(risk_model.RiskModelError) as caught:
            risk_model._read_safe_bytes(path, 5000)
        self.assertEqual(str(caught.exception), self.RISK[0])

    @unittest.skipUnless(sys.platform == "win32" and os.environ.get("GITHUB_ACTIONS") == "true",
                         "a disposable disk image on Windows CI only")
    def test_files_on_usb_stick_formats_are_read(self):
        # exFAT and FAT32 have no lasting file numbers. The number seen before and after the open must still agree.
        for kind in ("exfat", "fat32"):
            image, script = self.room() / "disk.vhd", self.room() / "steps.txt"
            letter = next(c for c in "TUVWXYZ" if not os.path.exists(f"{c}:\\"))

            def diskpart(*steps):
                script.write_text("\n".join((f'select vdisk file="{image}"', *steps)) + "\n")
                result = subprocess.run(["diskpart", "/s", str(script)], capture_output=True, text=True,
                                        errors="replace", timeout=120)
                self.assertEqual(result.returncode, 0, result.stdout)

            script.write_text(f'create vdisk file="{image}" maximum=64 type=fixed\n')
            subprocess.run(["diskpart", "/s", str(script)], check=True, capture_output=True, timeout=120)
            diskpart("attach vdisk", "create partition primary", f"format fs={kind} quick", f"assign letter={letter}")
            try:
                folder = Path(f"{letter}:\\rules")
                folder.mkdir()
                for name, (read, limit, good, value, *_) in self.READERS.items():
                    with self.subTest(format=kind, reader=name):
                        (folder / "f").write_bytes(good)
                        self.assertEqual(read(folder / "f"), value)
            finally:
                diskpart("detach vdisk")

    def test_mobile_scripts_start_from_any_folder_with_a_relative_name(self):
        mobile = Path(build_routing.__file__).resolve().parent / "mobile"
        for script, source in (("validate_android_v2rayng.py", "android-v2rayng-claude-routing.json"),
                               ("validate_shadowrocket.py", "shadowrocket-local-proxy.conf")):
            room = self.room()
            shutil.copyfile(mobile / source, room / "f")
            result = subprocess.run([sys.executable, "-B", str(mobile / script), "f"], cwd=room,
                                    capture_output=True, text=True, timeout=30)
            self.assertEqual((result.returncode, result.stderr), (0, ""))


class ExportProperties(Case):
    SAVERS = ((".html", lambda p, text: desktop_check.save_share(p, SimpleNamespace(share_html=text))),
              (".json", lambda p, text: desktop_check.save_exported_routing(p, text, ".json")),
              (".yaml", lambda p, text: desktop_check.save_exported_routing(p, text, ".yaml")))

    def test_exports_create_one_new_file_or_change_nothing(self):
        def check(case):
            for index, name, state, text, fault in case:
                suffix, save = self.SAVERS[index]
                room = self.room()
                (room / "sub").mkdir()
                # Joined as text: Path(room) / "a:b.yaml" would drop the room and mean drive A on Windows.
                target = Path(f"{room}{os.sep}{name}")
                outside = room / "outside"
                outside.write_bytes(b"mine")
                plain = state == "free"
                if state == "file":
                    target.write_bytes(b"mine")
                elif state == "folder":
                    if os.name != "nt" or ":" not in name:  # a hidden stream cannot be a folder
                        target.mkdir()
                elif state == "link":  # also a dangling one: writing would go through it
                    plain = not self.symlink(target, room / "nowhere")
                elif state == "linked parent":
                    linked = self.symlink(room / "short", room / "sub")
                    target, plain = Path(f"{room / ('short' if linked else 'sub')}{os.sep}{name}"), not linked
                elif state == "dots":
                    target = Path(f"{room / 'sub' / '..'}{os.sep}{name}")
                elif state == "missing parent":
                    target = Path(f"{room / 'none'}{os.sep}{name}")
                before = tree(room)
                fine = plain and not fault and Path(name).suffix.casefold() == suffix and ":" not in name

                def failing(fd, mode):
                    handle = open(fd, mode)
                    real = handle.write
                    proxy = contextlib.closing(SimpleNamespace(close=handle.close))
                    proxy.thing.write = lambda data: (real(data[:len(data) // 2]), handle.flush(),
                                                      (_ for _ in ()).throw(OSError(28, "disk full")))
                    return proxy

                guard = patch.object(desktop_check.os, "fdopen", failing) if fault else contextlib.nullcontext()
                with guard:
                    if fine:
                        save(target, text)
                    else:
                        with self.assertRaises((OSError, ValueError, snap.SnapshotError)):
                            save(target, text)
                after = tree(room)
                if fine:
                    self.assertEqual(after.pop(target.relative_to(room).as_posix()), text.encode("utf-8"))
                    if os.name == "posix":
                        self.assertEqual(target.stat().st_mode & 0o77, 0)
                self.assertEqual(after, before)

        def make(rng):
            index = rng.randrange(3)
            suffix = rng.choice((self.SAVERS[index][0],) * 4 + (".HTML", ".json", ".txt", "", ".html.exe"))
            # A colon selects a hidden stream on Windows, so it is refused everywhere.
            stem = rng.choice(("分享 结论", "a.b", "x", "x", "a:b"))
            states = ("free",) * 4 + ("file", "folder", "link", "linked parent", "dots", "missing parent")
            text = "".join(rng.choices("ab\n\r\0节😀<", k=rng.randint(0, 30)))
            return [(index, stem + suffix, rng.choice(states), text, rng.random() < .2)]

        previous = os.umask(0)  # owner-only must not depend on the caller's umask
        try:
            self.search(150, make, check)
        finally:
            os.umask(previous)

    def test_simultaneous_exports_to_one_name_have_one_winner_with_whole_content(self):
        for trial in range(12 * SCALE):
            suffix, save = self.SAVERS[trial % 3]
            target, gate, won = self.room() / ("out" + suffix), Barrier(5), []
            texts = [str(n) * self.rng.randint(1, 200000) for n in range(5)]

            def work(text):
                gate.wait()
                with contextlib.suppress(FileExistsError):
                    save(target, text)
                    won.append(text)

            threads = [Thread(target=work, args=(text,)) for text in texts]
            for thread in threads:
                thread.start()
            for thread in threads:
                thread.join(30)
            self.assertEqual(len(won), 1, f"seed={SEED} trial={trial}")
            self.assertEqual(target.read_text("utf-8"), won[0])

    def test_private_reports_never_replace_a_share_page_under_any_name(self):
        """59419e0: a private report written later could overwrite the file people share."""
        share = er.render_share_html({key: {"status": "collected", "data": {}}
                                      for key in ("network", "clientBoundary", "claudeLocalData")})

        def check(case):
            for name, holds_share in case:
                target = self.room() / name
                if holds_share:
                    target.write_bytes(share.encode("utf-8"))
                before = tree(target.parent)
                with self.assertRaises(ValueError):
                    er._write_text_safely(target, "private", private=True)
                self.assertEqual(tree(target.parent), before)
                if holds_share:  # the page is what protects the name, not the name itself
                    target.write_bytes(b"an older private report")
                    er._write_text_safely(target, "private", private=True)
                    self.assertEqual(tree(target.parent), {name: b"private"})

        def make(rng):
            if rng.random() < .5:
                name = "".join(rng.choice((c, c.upper())) for c in "privacy-summary.html")
                return [(name + "".join(rng.choices(" .", k=rng.randint(0, 3))), False)]
            return [(f"{rng.choice(WORDS[:5])}{rng.choice(('.html', '.txt', '', '.json'))}", True)]

        self.search(60, make, check)


@unittest.skipIf(kit.skip_reason(), "tools/ is not in release archives, or git is not installed")
class AutoUpdateProperties(Case):
    """Real git in a throwaway repository; only the kit's own unit test run is replaced."""

    def sandbox(self):
        box = kit.Sandbox(self.room())
        self.start(patch.dict(os.environ, box.env, clear=True))
        box.mod = kit.load_script(box.repo / "tools" / "auto_update.py", f"auto_update_{self.count}")
        return box

    def run_main(self, box, *args, tests=lambda: None, patches=()):
        log = io.StringIO()
        with contextlib.ExitStack() as stack:
            stack.enter_context(patch.object(box.mod, "unit_tests", tests))
            for item in patches:
                stack.enter_context(item)
            stack.enter_context(contextlib.redirect_stdout(log))
            stack.enter_context(contextlib.redirect_stderr(io.StringIO()))
            code = box.mod.main(["--source", str(box.source), "--outputs", str(box.outputs), *args])
        return code, log.getvalue()

    def test_sync_lands_completely_or_leaves_no_trace(self):
        """The generator knows the outcome of each file; faults hit any write, Ctrl+C included."""
        kinds = ("same", "crlf", "replace", "remove", "new", "log", "output", "local")
        hands = ("hand", "hand gone")  # edited by hand in the repository, changed or missing in the source
        endings = itertools.cycle(("none", "fault", "hand", "tests", "fault", "hand gone", "ctrl-c"))
        stems = ("笔记", "[x]", "x", "a b", "-v", "it's", "!y")

        def make(rng):
            ending = next(endings)
            pool = kinds if ending in hands else kinds + hands
            files = [(rng.choice(pool), f"{rng.choice(('', 'sub/', 'sub/deep/', '新/'))}{i}{rng.choice(stems)}.md")
                     for i in range(rng.randint(2, 7))]
            # New nested folders to take back, and a name that as a pattern would also match gx.md.
            files += [("new", "新建/里层/z.md"), ("new", "g[x].md")]
            rng.shuffle(files)
            if ending in hands:
                return files + [(ending, "mine.md")]
            return files + [("stop", ending, rng.randint(1, 4), rng.choice((OSError, KeyboardInterrupt))), ("wins",)]

        def check(case):
            box, files = self.sandbox(), [item for item in case if len(item) == 2]
            stop = next((item for item in case if item[0] == "stop"), ("stop", "none", 1, OSError))
            wins = ("wins",) in case
            for kind, name in files:
                if kind in ("same", "crlf", "replace", "remove", *hands):
                    kit.write(box.repo / name, "old\n")
            box.git("add", "-A")
            box.git("commit", "-q", "--allow-empty", "-m", kit.AUTO_SUBJECT)
            for kind, name in files:
                if kind in hands:
                    box.commit_by_hand(name, "by hand\n")
                elif kind == "local":
                    kit.write(box.repo / (name + ".log"), "untracked\n")
            before, head, writes, named = tree(box.repo), box.head(), 0, []
            expected = dict(before)
            for kind, name in files:
                if kind in ("same", "crlf", "replace", "hand", "new"):
                    text = {"same": "old\n", "crlf": "old\r\n"}.get(kind, "source\n")
                    kit.write(box.source / name, text)
                if kind in ("log", "output"):
                    kit.write(box.source / (name + ".log" if kind == "log" else "evidence/" + name), "never\n")
                if kind in ("replace", "new", "remove", *hands):
                    writes += 1
                    expected[name] = b"source\n"
                if kind == "new":
                    named += ["--allow-new", name]
                if kind in ("remove", "hand gone"):
                    del expected[name]
            held = {n for n in expected if expected[n] != "dir"}
            parents = {str(p) for n in held for p in PurePosixPath(n).parents} - {"."}
            expected = {n: v for n, v in expected.items() if v != "dir"} | dict.fromkeys(parents, "dir")

            ops = [0]

            def broken(real, partial):
                def call(*args, **kwargs):
                    ops[0] += 1
                    if stop[1] == "fault" and ops[0] == stop[2]:
                        if partial:
                            Path(args[1]).write_bytes(b"ha")
                        raise stop[3]("injected")
                    return real(*args, **kwargs)
                return call

            def tests():
                kit.write(box.repo / "gx.md", "someone else\n")
                if stop[1] in ("tests", "ctrl-c"):
                    raise RuntimeError("red") if stop[1] == "tests" else KeyboardInterrupt

            code, log = self.run_main(box, *named, *(["--source-wins"] if wins else []), tests=tests, patches=[
                patch.object(box.mod.shutil, "copy", broken(shutil.copy, True)),
                patch.object(Path, "unlink", broken(Path.unlink, False))])
            refused = not wins and any(kind in hands for kind, _ in files)
            late = {"gx.md": b"someone else\n"}
            if refused:
                want = (2, before, head)
            elif stop[1] in ("tests", "ctrl-c"):
                want = (1 if stop[1] == "tests" else 130, before | late, head)
            elif stop[1] == "fault" and stop[2] <= writes:
                want = (130 if stop[3] is KeyboardInterrupt else 1, before, head)
            else:
                want = (0, expected | late, head if not writes else box.head())
            self.assertEqual((code, tree(box.repo), box.head()), want, log)
            self.assertEqual(box.status().replace("?? gx.md", ""), "", log)
            if code == 0:
                committed = set(box.git("ls-tree", "-r", "-z", "--name-only", "HEAD").split("\0"))
                self.assertFalse(committed & {"gx.md", *(n + ".log" for _, n in files)})
                self.assertTrue({n for k, n in files if k in ("new", "replace", "same")} <= committed)
                self.assertEqual(box.git("rev-list", "--count", f"{head}..HEAD"), str(int(writes > 0)))
                self.assertEqual(len(list(box.outputs.glob("*.zip"))), int(writes > 0))
            self.assertEqual(box.origin_main(), box.git("rev-list", "--max-parents=0", "HEAD"))  # never pushed

        self.search(7, make, check)

    def test_packaging_keeps_the_previous_archive_unless_the_new_one_is_whole(self):
        box = self.sandbox()
        files = {f"{i}{stem}.md": f"text {self.rng.random()}\n".encode() for i, stem in enumerate(WORDS[:6])}
        for name, data in files.items():
            kit.write(box.repo / "d" / name, data)
        box.git("add", "-A")
        box.git("commit", "-q", "-m", "files")
        kit.write(box.repo / "d" / "uncommitted.md", "no\n")
        kit.write(box.repo / "d" / next(iter(files)), "edited after the commit\n")
        with contextlib.redirect_stdout(io.StringIO()):
            box.mod.build_zip(box.outputs)
        package, = box.outputs.iterdir()
        with zipfile.ZipFile(package) as archive:
            names = [n for n in archive.namelist() if not n.endswith("/")]
            top = {n.split("/")[0] for n in names}
            self.assertEqual((len(top), len(set(names))), (1, len(names)))
            packed = {n.split("/", 1)[1]: archive.read(n) for n in names}
            # A local header is 30 bytes plus its name and extra field, then the file data begins.
            whole = package.read_bytes()
            starts = [i.header_offset + 30 + sum(struct.unpack_from("<HH", whole, i.header_offset + 26))
                      for i in archive.infolist() if i.compress_size]
            end = whole.rindex(b"PK\5\6")  # only the archive comment may lose bytes unnoticed
        self.assertEqual({n[2:]: d for n, d in packed.items() if n.startswith("d/")}, files)
        self.assertFalse([n for n in packed if n.startswith(("tools/", ".git/", ".github/"))])

        def check(case):
            for kind, where in case:
                def damaged(*args, **kwargs):
                    self.assertEqual(args[0], "archive")
                    data = whole[:int(where * end)] if kind in ("cut", "git", "ctrl-c") else whole
                    if kind == "flip":  # one wrong byte inside a file, sizes and directory intact
                        at = self.rng.choice(starts)
                        data = data[:at] + bytes([data[at] ^ 255]) + data[at + 1:]
                    Path(args[args.index("-o") + 1]).write_bytes(b"" if kind == "empty" else data)
                    if kind in ("git", "ctrl-c"):
                        raise RuntimeError("archive failed") if kind == "git" else KeyboardInterrupt

                guards = [patch.object(box.mod, "git", damaged)]
                if kind == "replace":
                    guards.append(patch.object(box.mod.os, "replace", side_effect=PermissionError))
                with contextlib.redirect_stdout(io.StringIO()), contextlib.ExitStack() as stack:
                    for guard in guards:
                        stack.enter_context(guard)
                    with self.assertRaises((Exception, KeyboardInterrupt)) as caught:
                        box.mod.build_zip(box.outputs)
                    self.assertNotIsInstance(caught.exception, AssertionError)
                self.assertEqual({p.name: p.read_bytes() for p in box.outputs.iterdir()}, {package.name: whole})

        self.search(25, lambda rng: [(rng.choice(("cut", "flip", "flip", "empty", "git", "ctrl-c", "replace")),
                                      rng.random())], check)

    def test_a_rejected_push_stops_the_run_and_keeps_the_commit(self):
        """84bef62: after an existing remote rejected the push the upload script went on."""
        box = self.sandbox()
        real = box.mod.run
        for trial in range(3 * SCALE):
            status, pushes = self.rng.choice((1, 2, 128, 255, -9, self.rng.randint(3, 250))), []

            def run(cmd, *args, **kwargs):
                if "push" not in cmd:
                    return real(cmd, *args, **kwargs)
                pushes.append(cmd)
                if kwargs.get("check", True):
                    raise RuntimeError("rejected")
                return SimpleNamespace(returncode=status, stdout="", stderr="rejected")

            kit.write(box.source / "README.md", "# Kit\n")
            kit.write(box.source / "kit.py", f"VALUE = {trial + 100}\n")
            head = box.head()
            code, log = self.run_main(box, "--push", patches=[patch.object(box.mod, "run", run)])
            self.assertEqual((code, len(pushes)), (3, 1), f"seed={SEED} trial={trial} status={status}\n{log}")
            self.assertNotEqual(box.head(), head)
            self.assertEqual(box.status(), "")
            self.assertNotRegex(log, r"(?m)git: pushed|\] done$")

    def test_a_change_with_the_same_size_and_time_is_committed(self):
        """git takes a file with an unchanged size and time for unchanged, so a copy must get a new time."""
        box = self.sandbox()
        box.git("config", "core.trustctime", "false")  # as on Windows, where ctime is the creation time
        for value in (100, 101, 102):
            kit.write(box.source / "kit.py", f"VALUE = {value}\n")
            os.utime(box.source / "kit.py", (1_700_000_000, 1_700_000_000))
            code, log = self.run_main(box)
            self.assertEqual((code, box.git("show", "HEAD:kit.py")), (0, f"VALUE = {value}"), log)

    def test_files_with_names_that_are_not_utf8_are_scanned_and_synced(self):
        """GBK names come out of ZIPs made on Chinese Windows; the gate must not skip them in silence."""
        raw, link = "节点.md".encode("gbk"), "vless" + LINK + "abcdefgh12345678\n"

        def write(root, text):
            try:
                with open(os.path.join(os.fsencode(root), raw), "w", encoding="utf-8") as handle:
                    handle.write(text)
            except (OSError, UnicodeError):
                self.skipTest("this system only has Unicode file names")

        for text, want in ((link, 1), ("clean\n", 0)):
            box = self.sandbox()
            write(box.repo, text)
            box.git("add", "-A")
            box.git("commit", "-q", "-m", kit.AUTO_SUBJECT)
            code, log = self.run_main(box, "--no-sync")
            self.assertEqual((code, "\\udcbd\u06b5\\udce3.md:1: proxy share link" in log), (want, want == 1), log)
            log.encode("utf-8")  # the name can be written to the log
        for text, allowed, want in (("clean\n", False, 2), ("clean\n", True, 0), (link, True, 1)):
            box = self.sandbox()
            write(box.source, text)
            before = tree(box.repo)
            code, log = self.run_main(box, *(["--allow-new", os.fsdecode(raw)] if allowed else []))
            self.assertEqual(code, want, log)
            if want:
                self.assertEqual(tree(box.repo), before, log)
            else:
                self.assertEqual((box.repo / os.fsdecode(raw)).read_text("utf-8"), text)

    def test_a_source_that_cannot_be_read_is_not_taken_for_deleted(self):
        """A folder that cannot be listed, one whose files cannot be looked at, and a locked file."""
        real_scandir, real_stat, real_open = os.scandir, os.stat, open

        def locked(path, *args, **kwargs):
            if not isinstance(path, int) and Path(os.fspath(path)).parts[-3:-1] == ("source", "private"):
                raise PermissionError(13, "Access is denied", str(path))
            return real_open(path, *args, **kwargs)

        def scandir(path="."):
            if Path(os.fspath(path)).parts[-2:] == ("source", "private"):
                raise PermissionError(13, "Access is denied", str(path))
            return real_scandir(path)

        def status(path, *args, **kwargs):
            if not isinstance(path, int) and Path(os.fspath(path)).parts[-3:-1] == ("source", "private"):
                raise PermissionError(13, "Access is denied", str(path))
            return real_stat(path, *args, **kwargs)

        owners = [os, getattr(glob, "_StringGlobber", None),  # Python 3.13 keeps its own reference
                  getattr(sys.modules["pathlib"], "_NormalAccessor", None)]  # and so does 3.10
        unlisted = [patch.object(owner, "scandir", scandir if owner is os else staticmethod(scandir))
                    for owner in owners if hasattr(owner, "scandir")]
        for patches, want in ((unlisted, 2), ([patch.object(os, "stat", status)], 2),
                              ([patch("builtins.open", locked)], 2), ([], 0)):
            box = self.sandbox()
            for root in (box.repo, box.source):
                kit.write(root / "private" / "rules.md", "keep\n")
            box.git("add", "-A")
            box.git("commit", "-q", "-m", kit.AUTO_SUBJECT)
            before = tree(box.repo)
            code, log = self.run_main(box, patches=patches)
            self.assertEqual((code, tree(box.repo)), (want, before), log)
            self.assertEqual("REFUSED: cannot read " in log, want == 2, log)

    def test_folders_and_dead_links_do_not_hide_or_stop_anything(self):
        """A folder may be named like local output; a dead link is no file, and no reason to stop."""
        box = self.sandbox()
        names = ("samples.jsonl", "cap.wfw", "env-health-1.json", ".cppek-review-1.json")
        for name in names:
            for root in (box.repo, box.source):
                kit.write(root / name / "notes.md", "keep\n")
        box.git("add", "-f", *names)  # .gitignore has some of these names
        box.git("commit", "-q", "-m", kit.AUTO_SUBJECT)
        for link, target in (("loop", "loop"), ("gone", "nowhere"), ("through", "README.md/x")):
            self.symlink(box.source / link, Path(target))
        before = tree(box.repo)
        code, log = self.run_main(box)
        self.assertEqual((code, tree(box.repo)), (0, before), log)

    def test_gate_reports_private_text_with_its_line_and_passes_placeholders(self):
        mod = kit.load_script(kit.SCRIPT, "auto_update_gate")
        home = self.room() / kit.FAKE_USER
        home.mkdir()
        self.start(patch.dict(os.environ, kit.isolated_env(home), clear=True))
        schemes = "vless vmess trojan hysteria hysteria2 hy2 tuic ss ssr".split()
        before = ("", " ", "：", "，", "(", '"', "=", "`", "\t", "节点: ")
        glued = ("节点", "一", "が", "é", "1", "_", "\\n", "\\t", "\\uff1a", "%0A")  # \b sees no boundary here; "\\n" as in a JSON file
        encodings = ("utf-8", "utf-8", "utf-8-sig", "utf-16", "utf-32")

        def token(rng, kind):
            user = rng.choice(("zhangsan", "李雷", "k.wu", "o'neil"[:1] + "x"))
            secret = "".join(rng.choices("abcXYZ0189", k=12))
            host = rng.choice(("10.9.8.7:443", "h-1.cn:8443", "[2001:db8::1]:1"))
            case = rng.choice((str.lower, str.upper, str.title))
            return {
                "proxy share link": case(rng.choice(schemes)) + LINK + secret + rng.choice(("", "@" + host, "%3D#备注")),
                "URL with embedded credentials": case(rng.choice(("socks5", "socks5h", "http", "https"))) + LINK
                                                 + f"{user}:{secret}@{host}",
                "user home path": rng.choice(("C:\\Users\\{}\\x", "C:\\\\Users\\\\{}", "/home/{}/.ssh",
                                              "/Users/{}", "/mnt/c/Users/{}/x")).format(user),
                "e-mail address": "zhang.san+x" + "@" + rng.choice(("mail-host.cn", "a.b.com")),
                None: rng.choice(("http" + LINK + "user:password@proxy:1", "/home/user/x", "C:\\Users\\<USER>\\x",
                                  "git@" + "github.com", "a@" + "example.com", "see ss" + LINK + "...", "logo@2x.png",
                                  "wss" + LINK + "echo.example.com/abcdefgh", "\\nwss" + LINK + "echo.example.com/a", "class" + LINK + "abcdefgh12345678")),
            }[kind]

        def make(rng):
            labels = ("proxy share link", "URL with embedded credentials", "user home path", "e-mail address", None)
            links = ("proxy share link", "URL with embedded credentials")
            return [(kind, rng.choice(before + glued if kind in links else before) + token(rng, kind),
                     rng.randint(0, 5), rng.choice(encodings))
                    for kind in rng.choices(labels, k=12)]

        def check(case):
            root = self.room()
            for i, (_, text, line, encoding) in enumerate(case):
                (root / f"{i}.txt").write_bytes(("干净的一行\n" * line + text + "\n尾\n").encode(encoding))
            report = ""
            with patch.object(mod, "REPO", root), contextlib.redirect_stdout(io.StringIO()):
                try:
                    mod.privacy_gate()
                except RuntimeError as error:
                    report = str(error)
            for i, (label, text, line, encoding) in enumerate(case):
                if label:
                    self.assertIn(f"\n  {i}.txt:{line + 1}: {label}", report, (text, encoding))
                else:
                    self.assertNotIn(f"\n  {i}.txt:", report, (text, encoding))
                # The refusal goes to a log: it names the place, never the private text.
                self.assertFalse(label and text.strip() in report)

        self.search(30, make, check)

    def test_named_new_files_cannot_point_outside_the_repository(self):
        mod = kit.load_script(kit.SCRIPT, "auto_update_names")
        pieces = ("..", ".", "/", "\\", "a", "节", "C:", "./", " ", "x.md", "...")

        def check(case):
            value = "".join(case)
            try:
                name, = mod.allow_new_names([value])
            except mod.Refused:
                self.assertTrue(set(case) & {"..", "C:", ".", "/", "\\", "./"} or not value.strip(), value)
                return
            for flavour in (ntpath, os.path):
                self.assertFalse(flavour.isabs(name) or flavour.splitdrive(name)[0], name)
                self.assertNotEqual(flavour.normpath(name).replace("\\", "/").split("/")[0], "..")

        self.search(1500, lambda rng: rng.choices(pieces, k=rng.randint(1, 6)), check)


class KnownDefects(Case):
    """Minimal counterexamples retained with their matching control cases."""

    def mount_problem(self, device, point):
        # The kernel escapes only space, tab, newline, backslash and '#'.
        with patch.object(snap.sys, "platform", "linux"), patch.object(
                snap, "_read_proc_mounts", return_value=f"/dev/sda1 / ext4 rw 0 0\n{device} {point} nfs4 rw 0 0\n"):
            return snap._unix_storage_problem(PurePosixPath(point) / "backup")

    def test_the_same_fixtures_without_the_trigger_behave(self):
        """Each test fixture also runs without the condition that triggered its original failure."""
        self.assertIsNotNone(self.mount_problem("nas:/共享盘", "/mnt/共享盘"))
        mod = self.gate()
        for text, label in (("节点 vless" + LINK + "abcdefgh12345678", "proxy share link"),
                            ("代理 socks5" + LINK + "kim:hunter2@10.0.0.1:1080", "URL with embedded credentials")):
            self.assertEqual(mod.scan_text(text, [("proxy share link", mod.PROXY_LINK)]), [(1, label, 1)])
        code, log = self.tracked_link("节点.md".encode("utf-8"))
        self.assertEqual((code, "节点.md:1: proxy share link" in log), (1, True), log)
        box, before, code, log = self.planned("--allow-new", "..")
        self.assertEqual((code, tree(box.repo)), (2, before), log)
        box, _, code, log = self.planned(prepare=self.private_folder)
        self.assertEqual((code, (box.repo / "private" / "rules.md").is_file()), (0, True), log)
        box, _, code, log = self.planned("--allow-new", "rules/first.md", prepare=lambda box: kit.write(
            box.source / "rules" / "first.md", "a new folder\n"))
        self.assertEqual((code, (box.repo / "rules" / "first.md").is_file()), (0, True), log)

    # str.split() also splits at a full-width space, so the type column is read from the wrong
    # place and plain-text passwords are written to the network share without a warning.
    def test_network_mount_with_a_full_width_space_in_its_folder_name(self):
        self.assertIsNotNone(self.mount_problem("nas:/x", "/mnt/共享\u3000盘"))

    # Same cause, in the device column: the mount point itself is ordinary.
    def test_network_mount_with_a_full_width_space_in_its_share_name(self):
        self.assertIsNotNone(self.mount_problem("nas:/共享\u3000盘", "/mnt/nas"))

    def gate(self):
        if kit.skip_reason():
            self.skipTest(kit.skip_reason())
        return kit.load_script(kit.SCRIPT, "auto_update_defects")

    # \b sees no boundary between a Chinese character and a letter: both are word characters.
    def test_share_link_right_after_a_chinese_character(self):
        mod = self.gate()
        text = "节点vless" + LINK + "abcdefgh12345678"
        self.assertTrue(mod.scan_text(text, [("proxy share link", mod.PROXY_LINK)]))

    def test_proxy_password_right_after_a_chinese_character(self):
        self.assertTrue(self.gate().scan_text("代理socks5" + LINK + "kim:hunter2@10.0.0.1:1080", []))

    def tracked_link(self, raw_name):
        """Exit code and log when a tracked file of that name (bytes) holds a share link."""
        def prepare(box):
            try:
                with open(os.path.join(os.fsencode(box.repo), raw_name), "w", encoding="utf-8") as handle:
                    handle.write("vless" + LINK + "abcdefgh12345678\n")
            except (OSError, UnicodeError):
                self.skipTest("this system only has Unicode file names")
            box.git("add", "-A")
            box.git("commit", "-q", "-m", kit.AUTO_SUBJECT)

        return self.planned("--no-sync", prepare=prepare)[2:]

    # git's output is decoded with errors="replace", so the gate looks for a name that does not
    # exist and drops the file without a word. GBK names come out of ZIPs made on Chinese Windows.
    def test_file_with_a_gbk_name_is_scanned_too(self):
        code, log = self.tracked_link("节点.md".encode("gbk"))
        self.assertEqual(code, 1, log)
        self.assertIn("proxy share link", log)

    def planned(self, *args, prepare=lambda box: None, patches=()):
        self.gate()
        helper = AutoUpdateProperties("test_sync_lands_completely_or_leaves_no_trace")
        helper.setUp()
        self.addCleanup(helper.doCleanups)
        box = helper.sandbox()
        prepare(box)
        before = tree(box.repo)
        code, log = helper.run_main(box, *args, patches=patches)
        return box, before, code, log

    @staticmethod
    def private_folder(box):
        for root in (box.repo, box.source):
            kit.write(root / "private" / "rules.md", "keep\n")
        box.git("add", "-A")
        box.git("commit", "-q", "-m", kit.AUTO_SUBJECT)

    # Path(".").parts is empty, so the check crashes with IndexError and exit code 1.
    def test_allow_new_with_the_current_folder_is_a_refusal(self):
        box, before, code, log = self.planned("--allow-new", ".")
        self.assertEqual((code, tree(box.repo)), (2, before), log)

    # rglob() skips a folder it cannot list, and its tracked files then count as deleted.
    def test_unreadable_source_folder_does_not_delete_tracked_files(self):
        real = os.scandir

        def scandir(path="."):
            if Path(os.fspath(path)).parts[-2:] == ("source", "private"):
                raise PermissionError(13, "Access is denied")
            return real(path)

        owners = [os, getattr(glob, "_StringGlobber", None),  # Python 3.13 keeps its own reference
                  getattr(sys.modules["pathlib"], "_NormalAccessor", None)]  # and so does 3.10
        box, before, code, log = self.planned(prepare=self.private_folder, patches=[
            patch.object(owner, "scandir", scandir if owner is os else staticmethod(scandir))
            for owner in owners if hasattr(owner, "scandir")])
        self.assertTrue((box.repo / "private" / "rules.md").is_file(), log)
        self.assertEqual((code, tree(box.repo)), (2, before), log)

    # Windows follows a dangling link when it creates a new file, in spite of O_EXCL, so the export
    # lands at the place the link names. Linux refuses; so would a look at the target itself.
    def test_export_to_a_dangling_link_writes_nothing(self):
        room = self.room()
        if not self.symlink(room / "new.json", room / "nowhere"):
            self.skipTest("this account may not create links")
        with self.assertRaises((OSError, ValueError)):
            desktop_check.save_exported_routing(room / "new.json", "[]", ".json")
        self.assertFalse((room / "nowhere").exists())
        self.assertTrue((room / "new.json").is_symlink())

    def test_route_file_is_never_opened_at_the_destination(self):
        room = self.room()
        target = room / "new.json"
        original = os.open
        def forbid_direct_open(path, flags, *args, **kwargs):
            self.assertNotEqual(Path(path), target)
            return original(path, flags, *args, **kwargs)
        with patch.object(os, "open", forbid_direct_open):
            desktop_check.save_exported_routing(target, "[]", ".json")
        self.assertEqual(tree(room), {"new.json": b"[]"})

    # The plan does not see that a tracked file is in the way of a new folder: it starts
    # writing, stops with FileExistsError and rolls back. Every later run does the same.
    def test_a_tracked_file_that_became_a_folder_is_settled_before_writing(self):
        def prepare(box):
            kit.write(box.repo / "rules", "one file\n")
            box.git("add", "-A")
            box.git("commit", "-q", "-m", kit.AUTO_SUBJECT)
            kit.write(box.source / "rules" / "first.md", "now a folder\n")

        box, before, code, log = self.planned("--allow-new", "rules/first.md", prepare=prepare)
        self.assertEqual((code, tree(box.repo)), (2, before), log)
        self.assertNotIn("rollback:", log)


if __name__ == "__main__":
    unittest.main()
