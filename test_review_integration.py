"""Exercise packaged user flows with disposable files and no network."""
import json
from pathlib import Path
import subprocess
import sys
import tempfile
from time import monotonic, sleep
import unittest
from unittest.mock import patch

import exit_policy
import haven_guard
import review_window
import workbench_deploy


class ReviewIntegration(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.folder = Path(temp.name).resolve()

    def test_workbench_payload_imports_without_repository_or_site_packages(self):
        root = Path(__file__).resolve().parent
        for rel in workbench_deploy.FILES:
            dst = self.folder / rel
            dst.parent.mkdir(exist_ok=True, parents=True)
            dst.write_bytes((root / rel).read_bytes())
        script = """import sys, pathlib
sys.path.insert(0, str(pathlib.Path.cwd()))
import review_window, guard_window, account_batch, exit_policy
assert pathlib.Path("docs/browser_privacy.html").is_file()
"""
        result = subprocess.run([sys.executable, "-I", "-B", "-S", "-c", script], cwd=self.folder,
                                capture_output=True, timeout=15)
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_buttons_on_real_tk_when_available(self):
        try:
            import tkinter as tk
            from tkinter import filedialog, messagebox
        except ImportError:
            self.skipTest("Tk unavailable")
        try:
            root = tk.Tk()
        except tk.TclError:
            self.skipTest("No display")
        self.addCleanup(root.destroy)
        errors = []
        root.report_callback_exception = lambda *args: errors.append(args[0])
        dialog = review_window.ReviewWindow(root)

        def settle():
            deadline = monotonic() + 4
            root.update()
            while dialog.pending is not None and monotonic() < deadline:
                root.update()
                sleep(.01)
            self.assertIsNone(dialog.pending)
            self.assertFalse(errors)
            return dialog.body.get("1.0", "end")

        actions = {button["text"]: button for button in dialog.actions}
        with patch.object(haven_guard, "probe_exit") as probe, \
                patch.object(exit_policy, "check_zone", return_value={"matched": True, "message": "fixture"}), \
                patch("webbrowser.open", return_value=True) as browser:
            dialog.region.current(1)
            dialog.region.event_generate("<<ComboboxSelected>>")
            self.assertIn("Asia/Singapore", settle())
            self.assertEqual(str(dialog.region["state"]), "readonly")
            actions["浏览器隐私…"].invoke()
            self.assertTrue(browser.call_args.args[0].endswith("/docs/browser_privacy.html"))
            probe.assert_not_called()
        path = self.folder / "users.json"
        path.write_text(json.dumps([{"verified_phone_number": None}]), encoding="utf-8")
        with patch.object(filedialog, "askopenfilenames", return_value=(str(path), str(path))), \
                patch.object(messagebox, "askyesno", return_value=False) as confirm:
            actions["逐包审计与评分"].invoke()
            self.assertEqual(settle().count("8/100"), 2)
            confirm.assert_not_called()
            with patch.object(review_window.audit_account_export, "audit_export_paths") as audit:
                actions["账号导出复盘"].invoke()
                self.assertIn("已取消", settle())
                confirm.assert_called_once()
                audit.assert_not_called()
        dialog.close()
