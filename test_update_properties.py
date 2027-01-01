"""Seeded, offline checks for the maintainer's updater and first-publish launcher."""

from contextlib import redirect_stderr, redirect_stdout
import io
import os
from pathlib import Path
import random
import shutil
import subprocess
import sys
from tempfile import TemporaryDirectory
from types import SimpleNamespace
import unittest
from unittest.mock import Mock, patch

import test_auto_update as fixture


SEED = int(os.environ.get("HAVEN_TEST_SEED", "1729"), 0)


def contents(root):
    return {p.relative_to(root).as_posix(): p.read_bytes() for p in root.rglob("*") if p.is_file()}


@unittest.skipUnless(fixture.SCRIPT.is_file(), "tools excluded from release archives")
class UpdateProperties(unittest.TestCase):
    def setUp(self):
        self.rng = random.Random(SEED)
        folder = TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.root = Path(folder.name).resolve()
        script = self.root / "tools" / fixture.SCRIPT.name
        fixture.write(script, fixture.SCRIPT.read_bytes())
        with patch.dict(os.environ, fixture.isolated_env(self.root / "home"), clear=True):
            self.update = fixture.load_script(script, "sample_updater")
        self.update.run = lambda *args, **kwargs: self.fail(f"unexpected command: {args}")

    def test_mixed_sync_plan_and_rollback(self):
        # 66db57b. File roles are chosen before building either tree. Only Git is simulated.
        rng, update = self.rng, self.update
        for trial in range(12):
            with self.subTest(seed=SEED, trial=trial):
                repo = update.REPO = self.root / str(trial) / "repo"
                source = repo.parent / "source"
                fixture.write(source / "README.md", "source")
                fixture.write(repo / "README.md", "repo")
                fixture.write(repo / "docs/notes.md", "keep")
                fixture.write(source / rng.choice(["report.jsonl", "env-health.json", "evidence/log"]), "skip")
                groups = {role: [] for role in ("add", "replace", "remove", "same", "crlf", "ignored")}
                roles = list(groups) + rng.choices(list(groups), k=rng.randrange(9))
                rng.shuffle(roles)
                for index, role in enumerate(roles):
                    name = rng.choice(["", "样例/", "one/two/"]) + f"note [{index}].txt"
                    groups[role].append(name)
                    if role not in ("add", "ignored"):
                        fixture.write(repo / name, "old\n")
                    if role != "remove":
                        fixture.write(source / name, {"same": "old\n", "crlf": "old\r\n"}.get(role, "new\n"))

                before, incoming = contents(repo), contents(source)
                update.head_blobs = lambda: {name: data.hex() for name, data in before.items()}
                update.ignored_by_git = lambda names: set(groups["ignored"]).intersection(names)
                manual = rng.choice(groups["replace"] + groups["remove"])

                def git(cmd, *args, **kwargs):
                    if cmd == "hash-object":
                        return SimpleNamespace(stdout=Path(args[-1]).read_bytes().replace(b"\r\n", b"\n").hex())
                    if cmd == "log":
                        return SimpleNamespace(stdout="manual" if args[-1] == manual else fixture.AUTO_SUBJECT)
                    if cmd == "checkout":
                        for name in args[args.index("--") + 1:]:
                            fixture.write(repo / name, before[name])
                    else:
                        self.assertEqual(cmd, "reset")
                    return SimpleNamespace(returncode=0)

                update.git = git
                allowed = groups["add"].copy()
                rng.shuffle(allowed)
                with self.assertRaises(update.Refused) as blocked:
                    update.plan_sync(source, allowed[1:], source_wins=True)
                self.assertIn(allowed[0], str(blocked.exception))
                with self.assertRaises(update.Refused) as conflict:
                    update.plan_sync(source, allowed)
                self.assertIn(manual, str(conflict.exception))
                with self.assertRaises(update.Refused):
                    update.plan_sync(source, allowed + groups["ignored"], source_wins=True)

                names = update.allow_new_names([".\\" + n.replace("/", "\\") for n in allowed + allowed[:1]])
                plan = update.plan_sync(source, names, source_wins=True)
                self.assertEqual(contents(repo), before)
                self.assertEqual(plan.wanted, len(roles) - len(groups["remove"]))
                self.assertEqual(plan.same_for_git, len(groups["crlf"]))
                self.assertCountEqual(plan.ignored, groups["ignored"])
                for role in ("add", "replace", "remove"):
                    self.assertCountEqual([p.as_posix() for p in getattr(plan, role)], groups[role])

                touched = update.Touched()
                update.apply_sync(plan, source, touched)
                expected = {n: data for n, data in before.items() if n not in groups["remove"]}
                expected.update({n: incoming[n] for n in groups["add"] + groups["replace"]})
                self.assertEqual(contents(repo), expected)
                fixture.write(repo / "later.txt", b"unrelated")
                with redirect_stdout(io.StringIO()):
                    update.undo_sync(touched)
                self.assertEqual(contents(repo), {**before, "later.txt": b"unrelated"})
                self.assertEqual(contents(source), incoming)

    def test_case_only_renames_stop_even_when_explicitly_allowed(self):
        rng, update = self.rng, self.update
        for trial in range(16):
            old = f"nested/Script {trial}.ps1"
            letters = [i for i, c in enumerate(old) if c.isalpha()]
            changed = rng.sample(letters, rng.randint(1, len(letters)))
            new = "".join(c.swapcase() if i in changed else c for i, c in enumerate(old))
            with self.subTest(seed=SEED, new=new):
                source = self.root / str(trial)
                fixture.write(source / "README.md", "")
                fixture.write(source / new, "new")
                update.head_blobs = lambda: {old: "tracked"}
                update.ignored_by_git = lambda names: set()
                with self.assertRaises(update.Refused) as conflict:
                    update.plan_sync(source, [new], source_wins=True)
                self.assertIn(f"{new}  (tracked as {old})", str(conflict.exception))
                self.assertNotIn("would be deleted", str(conflict.exception))

    def test_commit_boundary_determines_exit_code_and_rollback(self):
        # 66db57b. A commit may have reached HEAD before commit() returned.
        update = self.update
        update.preflight = lambda args: []
        update.git = lambda *args, **kwargs: SimpleNamespace(stdout="initial")
        source = self.root / "source"
        fixture.write(source / "new.txt", "incoming")
        plan = update.SyncPlan()
        plan.add = [Path("new.txt")]
        plan.wanted = 1
        update.plan_sync = lambda *args: plan
        stages = ["privacy_gate", "unit_tests", "commit", "build_zip", "push"]
        for trial, failure in enumerate(stages * 2 + [None] * 3):
            error = KeyboardInterrupt if trial < len(stages) else RuntimeError
            publish = failure == "push" or self.rng.choice([True, False])
            args = ["--source", str(source)] + (["--push"] if publish else self.rng.choice([[], ["--no-push"]]))
            for moved in ([False, True] if failure == "commit" else [False]):
                with self.subTest(seed=SEED, trial=trial, failure=failure, moved=moved), \
                        redirect_stdout(io.StringIO()), redirect_stderr(io.StringIO()):
                    update.REPO = self.root / f"repo-{trial}-{moved}"
                    update.REPO.mkdir()
                    for stage in stages:
                        setattr(update, stage, Mock(return_value=True, side_effect=error if failure == stage else None))
                    update.head_moved = Mock(return_value=moved)
                    update.report_unpushed = Mock()
                    code = update.main(args)
                    rollback = failure in stages[:3] and not moved
                    if rollback:
                        self.assertEqual(code, 130 if error is KeyboardInterrupt else 1)
                        self.assertEqual(contents(update.REPO), {})
                    else:
                        self.assertEqual(code, 3 if failure else 0)
                        self.assertEqual(contents(update.REPO), {"new.txt": b"incoming"})
                    self.assertEqual(update.push.call_count, int(publish and failure in ("push", None)))

    def test_argument_errors_preserve_unicode_in_the_shared_log(self):
        # a70bdfe. Simulate redirected Windows streams without changing the test runner's codec.
        for encoding in ("cp950", "cp936", "cp1252", "ascii"):
            option = "--来源-" + "".join(self.rng.choices("檔案目录測試📦", k=10))
            output = io.BytesIO()
            with self.subTest(seed=SEED, encoding=encoding), \
                    io.TextIOWrapper(output, encoding=encoding, errors="backslashreplace") as stream, \
                    redirect_stdout(io.StringIO()), redirect_stderr(stream):
                with self.assertRaises(SystemExit) as stopped:
                    self.update.main([option])
                stream.flush()
                self.assertEqual(stopped.exception.code, 2)
                self.assertIn(option, output.getvalue().decode("utf-8"))

    @unittest.skipUnless(os.name == "nt", "requires cmd.exe")
    def test_launcher_reports_nonstandard_failure_codes(self):
        # 84bef62. As in LinkGitHubTests, the two executables are copies of Python.
        root, rng = self.root, self.rng
        launcher = fixture.SCRIPT.with_name("Link-GitHub.cmd")
        shutil.copy2(launcher, root / "tools")
        for exe in ("git.exe", "gh.exe"):
            shutil.copy2(sys._base_executable, root / exe)
        for command in ("remote", "push", "repo", "auth"):
            fixture.write(root / command, (
                "import os, sys\n"
                "with open('calls.txt', 'a', encoding='ascii') as f: print(*sys.argv, file=f)\n"
                f"sys.exit(int(os.environ['STUB_{command}']))\n"
            ))
        system32 = Path(os.environ["SystemRoot"]) / "System32"
        env = fixture.isolated_env(root / "home")
        env.update(PATH=os.pathsep.join([str(root), sys.base_prefix, str(system32)]),
                   PYTHONHOME=sys.base_prefix, PYTHONPATH="", PYTHONNOUSERSITE="1", STUB_auth="0")
        for lookup in [0, 2, 1, *rng.sample(range(3, 256), 2)]:
            for result in ([0, 2, rng.randint(3, 255)] if lookup in (0, 2) else [0]):
                with self.subTest(seed=SEED, lookup=lookup, result=result):
                    calls = root / "calls.txt"
                    fixture.write(calls, "")
                    env.update(STUB_remote=str(lookup), STUB_push=str(result), STUB_repo=str(result),
                               ERRORLEVEL=str(rng.choice([0, 2, 128])))
                    run = subprocess.run([str(system32 / "cmd.exe"), "/d", "/c", r"tools\Link-GitHub.cmd"],
                                         cwd=root, env=env, input=b"\r\n", capture_output=True, timeout=10)
                    action = {0: ["push"], 2: ["repo"]}.get(lookup, [])
                    self.assertEqual([line.split()[0] for line in calls.read_text("ascii").splitlines()],
                                     ["auth", "auth", "remote"] + action)
                    self.assertEqual(run.returncode, 0 if action and not result else 1, run.stdout)


if __name__ == "__main__":
    unittest.main()
