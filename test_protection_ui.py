"""Offline desktop workflows with fake settings, fake proxy results and local fixtures."""
from pathlib import Path
from queue import SimpleQueue
import tempfile
from threading import Event
from time import monotonic, sleep
import unittest
from unittest.mock import MagicMock, patch

import guard_window as screen
import review_window as review


class ProtectionReview(unittest.TestCase):
    def test_account_region_comparison_never_changes_taipei(self):
        observed = {"clientBoundary": {"data": {"hostEnvironment": {"utcOffsetHours": 8}}}}
        with patch.object(review.risk_model.environment_report, "build_report", return_value=observed), \
                patch.object(screen.taipei_time, "check", return_value={"matched": True, "message": "ok"}), \
                patch.object(screen.taipei_time, "apply") as applied, \
                patch.object(screen.haven_guard, "probe_exit") as probed:
            for code, text in (("TW", "在该地区"), ("US", "超出该地区"), (None, "证据不足")):
                result = review._assessment([], code, "", [])
                self.assertIn(text, result)
                self.assertIn("Asia/Taipei", result)
                self.assertIn("待核实", result)
                self.assertIn("实际出站记录", result)
            applied.assert_not_called()
            probed.assert_not_called()

    def test_offline_route_review_reports_direct_and_unknown_tags_without_raw_log(self):
        with tempfile.TemporaryDirectory() as folder:
            path = Path(folder).resolve() / "private-path.txt"
            path.write_text("".join("private-value accepted tcp:claude.ai:443 [tun -> " + tag + "]\n"
                                    for tag in ("proxy", "direct", "not-proxy", "out", "block")), encoding="utf8")
            rules = Path(__file__).resolve().parent / "routing-claude-global.json"
            text = review._routing_text(rules, [path])
            self.assertIn("代理 1，直连 1，阻断 1，其他 2", text)
            self.assertIn("发现直连", text)
            self.assertNotIn("private", text)
            self.assertIn("待核实", review._routing_text(rules, []))
            out = SimpleQueue()
            review._run(out, review._routing_text, path, [])
            self.assertNotIn("private", out.get())

    def test_window_never_applies_or_connects_until_confirmation(self):
        window = MagicMock()
        window.port.get.return_value = "10809"
        window.address.get.return_value = "8.8.8.8"
        msg = MagicMock()
        with patch.dict("sys.modules", {"tkinter": MagicMock(messagebox=msg)}):
            for consent in (False, True):
                window.start.reset_mock()
                msg.askyesno.return_value = consent
                screen.GuardWindow.apply(window)
                screen.GuardWindow.network(window, "probe")
                screen.GuardWindow.network(window, "serve")
                actions = [c.args[0] for c in window.start.call_args_list]
                self.assertEqual(actions, ["apply", "probe", "serve"] if consent else [])
            window.address.get.return_value = "invalid"
            window.start.reset_mock()
            screen.GuardWindow.network(window, "serve")
            window.start.assert_not_called()

    def test_single_check_never_binds_or_saves_the_address(self):
        guard = screen.haven_guard.Guard(proxy_port=10809, expected_ip="8.8.8.8")
        out = SimpleQueue()
        with patch.object(screen.taipei_time, "check", return_value={"matched": True}), \
                patch.object(screen.haven_guard, "probe_exit", return_value="8.8.8.8"), \
                patch.object(screen.asyncio, "start_server") as server:
            screen._worker(out, "probe", guard, Event())
            text = out.get_nowait()
            self.assertIn("符合预期", text)
            self.assertNotIn(guard.expected_ip, text)
            self.assertIsNone(out.get_nowait())
            server.assert_not_called()

    def test_dialog_if_tk_available(self):
        try:
            import tkinter as tk
        except ImportError:
            self.skipTest("Tk unavailable")
        try:
            parent = tk.Tk()
        except tk.TclError:
            self.skipTest("No graphical display")
        self.addCleanup(parent.destroy)
        errors = []
        parent.report_callback_exception = lambda *args: errors.append(args[0])
        with patch.object(screen.taipei_time, "check", return_value={"matched": True, "message": "fixture"}), \
                patch.object(screen.taipei_time, "apply") as apply, \
                patch.object(screen.haven_guard, "probe_exit") as probe:
            win = review.ReviewWindow(parent)
            parent.update()
            captured = []
            create = screen.GuardWindow
            with patch.object(screen, "GuardWindow", side_effect=lambda w: captured.append(create(w))):
                win.actions[-1].invoke()
            parent.update()
            dialog = captured[0]
            self.assertIs(parent.grab_current(), dialog.window)
            self.assertIn("台北", dialog.window.title())
            deadline = monotonic() + 4
            while dialog.action is not None and monotonic() < deadline:
                parent.update()
                sleep(.01)
            self.assertEqual(dialog.status.get(), "fixture")
            self.assertIsNone(dialog.action)
            dialog.close()
            parent.update()
            self.assertIs(parent.grab_current(), win.window)
            apply.assert_not_called()
            probe.assert_not_called()
            self.assertFalse(errors)
            win.close()
