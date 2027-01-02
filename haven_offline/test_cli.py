"""Verify the command-line interface without modifying network or host settings."""
from contextlib import redirect_stdout, redirect_stderr
from io import StringIO
from pathlib import Path
import json
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

from . import __main__ as cli
from . import test_accounts as samples
from zipfile import ZipFile


class CommandLine(unittest.TestCase):
    def call(self, argv, source=""):
        output, error = StringIO(), StringIO()
        with redirect_stdout(output), redirect_stderr(error), patch("sys.stdin", StringIO(source)):
            try:
                status = cli.main(argv)
            except SystemExit as exc:
                status = exc.code
        return status, output.getvalue() + error.getvalue()

    def test_regions_without_reading_the_system(self):
        with patch.object(cli.regions, "_read_zone") as read:
            status, text = self.call(["regions", "--json"])
            self.assertEqual(status, 0)
            self.assertEqual(len(json.loads(text)), 11)
            status, text = self.call(["region", "--country", "US", "--json"])
            self.assertEqual(status, 2)
            self.assertEqual(json.loads(text)["error"], "invalid_region")
            read.assert_not_called()

    def test_region_exit_status_uses_only_timezone(self):
        with patch.object(cli.regions.platform, "system", return_value="Linux"), \
                patch.object(cli.regions, "_read_zone", return_value=("Asia/Singapore", 480, True, False)), \
                patch.object(cli.regions, "_language", return_value="pt"):
            status, text = self.call(["region", "--city", "Singapore", "--json"])
            result = json.loads(text)
            self.assertEqual((status, result["auto"], result["language_status"]), (0, "on", "different"))
            self.assertEqual(self.call(["region", "--country", "TW"])[0], 1)

    def test_unknown_argument_is_private(self):
        status, text = self.call(["audit", "--not-a-path-PERSONAL"])
        self.assertEqual(status, 2)
        self.assertNotIn("PERSONAL", text)

    def test_redirected_paths_and_bad_file(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        good = Path(folder.name).resolve() / "隐私 示例.zip"
        with ZipFile(good, "w") as archive:
            for name, data in samples.complete(samples.login("2026-02-01T00:01:00Z")).items():
                archive.writestr(name, json.dumps(data))
        status, text = self.call(["audit", str(good)])
        self.assertEqual(status, 0)
        self.assertNotIn("隐私 示例", text)
        status, text = self.call(["audit", "--stdin", "--json"], f"{good}.missing\r\n{good}\n")
        self.assertEqual(status, 1)
        self.assertNotIn("隐私 示例", text)
        self.assertEqual([r["status"] for r in json.loads(text)["items"]], ["error", "ok"])

    def test_standalone_region_and_missing_host_message(self):
        with tempfile.TemporaryDirectory() as directory:
            copy = Path(directory) / "haven_offline"
            copy.mkdir()
            for p in ("regions.py", "__init__.py", "__main__.py"):
                shutil.copyfile(Path(__file__).with_name(p), copy / p)
            def run(*args):
                return subprocess.run([sys.executable, "-E", "-s", "-B", "-m", "haven_offline", *args],
                                      cwd=directory, capture_output=True, timeout=15)
            result = run("audit", "PRIVATE.zip", "--json")
            self.assertEqual(result.returncode, 2)
            self.assertEqual(json.loads(result.stdout)["error"], "missing_host")
            self.assertEqual(result.stderr, b"")
            self.assertEqual(run("regions", "--json").returncode, 0)
