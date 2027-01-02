"""Offline batch reviews use synthetic exports and never merge selected files."""

import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
from zipfile import ZipFile

from account_batch import review_exports


def _logins(system, minutes, ip="192.0.2.10"):
    return {"login_events": [
        {"timestamp": f"2026-01-01T00:{minute:02d}:00Z", "ip_address": ip,
         "location_info": {"country": "US"}, "user_agent": {"os_family": system, "browser_family": "Chrome"}}
        for minute in minutes
    ]}


class BatchReviewTests(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.root = Path(folder.name).resolve()

    def write(self, name, data):
        path = self.root / name
        path.write_text(json.dumps(data), encoding="utf-8")
        return path

    def archive(self, files):
        path = self.root / "private-filename.zip"
        with ZipFile(path, "w") as zf:
            for name, value in files.items():
                zf.writestr(name, value if isinstance(value, bytes) else json.dumps(value))
        return path

    def test_separate_files_cannot_create_a_spurious_burst(self):
        first = self.write("A.json", _logins("Windows", [0, 10]))
        second = self.write("B.json", _logins("Linux", [20], "192.0.2.11"))
        text = review_exports([first, second])
        self.assertEqual(text.count("6/100"), 2)
        self.assertNotIn("36/100", text)
        self.assertNotIn("+30", text)
        self.assertIn("待核实", text)

    def test_zip_explains_points_without_personal_details_or_network_access(self):
        archive = self.archive({
            "users.json": [{"email_address": "example@invalid.test", "verified_phone_number": "+15550000"}],
            "conversations.json": [{"name": "private-conversation"}],
            "manifest.json": {"created_at": "2026-01-01T21:00:00Z", "data_files": [{"export_url": "secret-url"}]},
            "login_history.json": _logins("Android", [1]),
            "time_spent.json": {"reflections": [{"date": "2026-01-02", "seconds": 10}]},
        })
        saved = archive.read_bytes()
        with patch("socket.socket") as sock, patch("socket.getaddrinfo") as dns:
            text = review_exports((archive,))
        sock.assert_not_called()
        dns.assert_not_called()
        self.assertEqual(archive.read_bytes(), saved)
        self.assertEqual(list(self.root.iterdir()), [archive])
        for expected in ("53/100", "+35", "跨日", "+12", "移动端", "+6", "登录跨度", "下载链接"):
            self.assertIn(expected, text)
        for private in (str(self.root), archive.name, "example@invalid.test", "+15550000", "private-conversation",
                        "secret-url", "2026-01", "192.0.2.10", "US", "Android", "Chrome"):
            self.assertNotIn(private, text)

    def test_incomplete_archive_preserves_observations_and_reports_gaps(self):
        archive = self.archive({"login_history.json": _logins("iOS", [1]), "login_history (2).json": b"{"})
        text = review_exports([archive])
        self.assertIn("12/100", text)
        self.assertIn("登录历史", text)
        self.assertIn("待核实", text)
        self.assertNotIn("+6", text)

    def test_missing_evidence_and_multiple_user_records_do_not_get_a_score(self):
        empty = self.write("login_history.json", {"login_events": []})
        ambiguous = self.archive({"users.json": [{}, {}], "login_history.json": _logins("Android", [1])})
        text = review_exports([empty, ambiguous])
        self.assertIn("证据不足", text)
        self.assertIn("多条用户记录", text)
        self.assertNotIn("/100", text)

    def test_complete_no_signal_result_reports_what_was_checked(self):
        logins = _logins("Windows", [1, 2])
        logins["login_events"][1]["timestamp"] = "2026-02-01T01:02:00Z"
        archive = self.archive({
            "login_history.json": logins,
            "manifest.json": {"created_at": "2026-02-01T12:00:00Z"},
            "users.json": [{"verified_phone_number": True}],
            "conversations.json": [{}],
            "time_spent.json": {"reflections": [{"date": "2026-02-01", "seconds": 10}]},
        })
        text = review_exports([archive])
        self.assertIn("0/100", text)
        self.assertIn("跨日对照、多端切换、移动端登录、账号基础字段", text)
        self.assertNotIn("待核实", text)

    def test_bad_file_or_directory_does_not_hide_other_results(self):
        bad = self.root / "secret-name.zip"
        bad.write_bytes(b"broken")
        directory = self.root / "secret-name.json"
        directory.mkdir()
        good = self.write("secret-name.json/users.json", [{"verified_phone_number": None}])
        text = review_exports([bad, directory, good])
        self.assertEqual(text.count("未能读取"), 2)
        self.assertIn("文件 3", text)
        self.assertEqual(text.count("8/100"), 1)
        self.assertNotIn("secret-name", text)

    def test_empty_selection_does_not_open_files(self):
        with patch("audit_account_export.audit_export_paths") as audit:
            self.assertIn("未选择", review_exports([]))
        audit.assert_not_called()

    def test_symlink_is_rejected_before_review(self):
        target = self.write("users.json", [{"verified_phone_number": None}])
        link = self.root / "private-link.json"
        try:
            link.symlink_to(target)
        except (NotImplementedError, OSError):
            self.skipTest("No symlink permission")
        with patch("audit_account_export.audit_export_paths") as audit:
            text = review_exports([link])
        audit.assert_not_called()
        self.assertIn("未能读取", text)
        self.assertNotIn("private-link", text)


if __name__ == "__main__":
    unittest.main()
