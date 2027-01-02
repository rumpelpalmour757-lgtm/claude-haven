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
import mobile_window
import review_window
import risk_model
import workbench_deploy


class ReviewIntegration(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.folder = Path(temp.name).resolve()

    def test_mobile_selection_limits_audit_to_dedicated_targets(self):
        mobile = mobile_window.presets
        log = self.folder / "private.log"
        names = ("hcaptcha.com", "api.claude.ai", "claude.ai.example.org", "153.61.224.15", "[2607:6bc0::1]")
        log.write_bytes("".join(f"test accepted tcp:{host}:443 [tun -> direct]\n" for host in names).encode())
        path = mobile.HERE / mobile.ANDROID
        text = review_window._routing_text(path, [log])
        self.assertIn("手机专用", text)
        self.assertIn("直连 3", text)
        self.assertNotIn("存在缺口", text)
        self.assertNotIn("private", text)
        with patch.object(risk_model.environment_report, "build_report", return_value={}), \
                patch.object(exit_policy, "check_zone", return_value={"message": "fixture"}):
            profile = exit_policy.select("SG")
            result = review_window._assessment([], "SG", path, [log], profile)
        self.assertIn(profile.zone, result)
        self.assertIn("不参与全局路由评分", result)
        self.assertIn("vaccess_claude_direct_leak", result)
        self.assertNotIn("routing_validation_failed", result)
        self.assertNotIn("routing_missing_proxy_fallback", result)

    def test_modified_rules_never_inherit_narrow_preset_exemption(self):
        canonical = mobile_window.presets.android_rules()
        for data in (canonical.replace(b"true", b"1"), canonical.replace(b"proxy", b"direct"),
                     canonical.replace(b"claude.ai", b"example.com")):
            path = self.folder / "changed.json"
            path.write_bytes(data)
            summary = risk_model.inspect_routing_file(path)
            self.assertNotIn("profile", summary)
            self.assertFalse(summary["valid"])
            report = risk_model.evaluate_risk(routing_summary=summary)
            self.assertIn("routing_validation_failed", report["featureRow"]["triggeredRuleIds"])

    def test_workbench_payload_imports_without_repository_or_site_packages(self):
        root = Path(__file__).resolve().parent
        for rel in workbench_deploy.FILES:
            dst = self.folder / rel
            dst.parent.mkdir(exist_ok=True, parents=True)
            dst.write_bytes((root / rel).read_bytes())
        script = """import sys, pathlib
sys.path.insert(0, str(pathlib.Path.cwd()))
import review_window, guard_window, account_batch, exit_policy, mobile_window
mobile_window.presets.validate_bundle()
assert pathlib.Path("docs/browser_privacy.html").is_file()
"""
        result = subprocess.run([sys.executable, "-I", "-B", "-S", "-c", script], cwd=self.folder,
                                capture_output=True, timeout=15)
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_mobile_export_matches_verified_files_and_refuses_overwrite(self):
        try:
            from tkinter import filedialog, messagebox
        except ImportError:
            self.skipTest("Tk unavailable")
        presets = mobile_window.presets
        for name, android in ((presets.ANDROID, True), (presets.IOS, False)):
            dst = self.folder / name
            with patch.object(filedialog, "asksaveasfilename", return_value=str(dst)), \
                    patch.object(messagebox, "showinfo") as ok, patch.object(messagebox, "showerror") as error:
                mobile_window.save(None, android=android)
                self.assertEqual(dst.read_bytes(), (presets.HERE / name).read_bytes().replace(b"\r\n", b"\n"))
                dst.write_bytes(b"existing")
                mobile_window.save(None, android=android)
                self.assertEqual(dst.read_bytes(), b"existing")
                ok.assert_called_once()
                error.assert_called_once()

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
            actions["手机分流…"].invoke()
            settle()
            child = root.grab_current()
            self.assertIn("手机分流", child.title())
            child.tk.call(child.protocol("WM_DELETE_WINDOW"))
            self.assertIs(root.grab_current(), dialog.window)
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
