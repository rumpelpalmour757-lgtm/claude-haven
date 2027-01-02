"""Synthetic local exports only. No real accounts, web requests or copied fixtures."""

import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
from zipfile import ZipFile

from haven_offline import accounts


def login(timestamp, system="Windows", ip="192.0.2.10"):
    return {"timestamp": timestamp, "ip_address": ip,
            "location_info": {"country": "US"},
            "user_agent": {"os_family": system, "browser_family": "Chrome"}}


def complete(*events):
    return {
        "login_history.json": {"login_events": events},
        "users.json": [{"verified_phone_number": "+15550000", "email_address": "example@invalid.test"}],
        "conversations.json": [{"name": "private-conversation"}],
        "manifest.json": {"created_at": "2026-02-01T21:00:00Z", "data_files": [{"export_url": "secret-url"}]},
        "time_spent.json": {"reflections": [{"date": "2026-02-01", "seconds": 10}]},
    }


class Accounts(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.root = Path(folder.name).resolve()

    def write(self, name, data):
        path = self.root / name
        path.write_text(json.dumps(data), encoding="utf-8")
        return path

    def archive(self, name, files):
        path = self.root / name
        with ZipFile(path, "w") as zf:
            for member, value in files.items():
                zf.writestr(member, value if isinstance(value, bytes) else json.dumps(value))
        return path

    def test_same_hour_in_separate_exports_does_not_trigger_cross_account_switching(self):
        first = self.archive("a.zip", complete(login("2026-01-01T00:00:00Z"), login("2026-01-01T00:10:00Z")))
        second = self.archive("b.zip", complete(login("2026-01-01T00:20:00Z", "Linux", "192.0.2.11")))
        result = accounts.review([first, second])
        self.assertEqual([(row["index"], row["status"], row["score"]) for row in result["items"]],
                         [(1, "ok", 6), (2, "ok", 6)])
        self.assertNotIn("+30", accounts.format_report(result))

    def test_complete_export_offline_redacted_and_explained(self):
        data = complete(login("2026-02-01T00:01:00Z", "Android"))
        data["time_spent.json"]["reflections"][0]["date"] = "2026-02-02"
        path = self.archive("private-export.zip", data)
        saved = path.read_bytes()
        with patch("socket.socket") as sock, patch("socket.getaddrinfo") as dns:
            result = accounts.review([path])
        sock.assert_not_called()
        dns.assert_not_called()
        self.assertEqual(path.read_bytes(), saved)
        self.assertEqual(list(self.root.iterdir()), [path])
        row = result["items"][0]
        self.assertEqual((row["status"], row["score"], row["pending"]), ("ok", 53, []))
        encoded = json.dumps(result, ensure_ascii=False, allow_nan=False)
        text = accounts.format_report(json.loads(encoded))
        for expected in ("53 分", "+35", "跨日", "+12", "移动端", "+6", "登录跨度", "下载链接"):
            self.assertIn(expected, text)
        for private in (str(self.root), path.name, "example@invalid.test", "+15550000", "private-conversation",
                        "secret-url", "2026-02", "192.0.2.10", "US", "Android", "Chrome", "/100"):
            self.assertNotIn(private, encoded + text)

    def test_partial_evidence_keeps_observations_without_score(self):
        logins = {"login_events": [login("2026-01-01T00:00:00Z", "iOS")]}
        archive = self.archive("partial.zip", {"login_history.json": logins, "login_history (2).json": b"{"})
        single = self.write("one.json", logins)
        result = accounts.review([archive, single])
        for row in result["items"]:
            self.assertEqual(row["status"], "partial")
            self.assertIsNone(row["score"])
            self.assertTrue(row["pending"])
            self.assertIn("移动端", "".join(row["reasons"]))
        self.assertIn("登录历史", accounts.format_report(result))

    def test_missing_evidence_and_multiple_users(self):
        empty = self.write("login_history.json", {"login_events": []})
        data = complete(login("2026-02-01T00:00:00Z"))
        data["users.json"].append({"verified_phone_number": False})
        ambiguous = self.archive("ambiguous.zip", data)
        rows = accounts.review([empty, ambiguous])["items"]
        self.assertEqual([(r["status"], r["score"]) for r in rows], [("insufficient", None), ("multiple", None)])

    def test_zero_requires_complete_evidence(self):
        data = complete(login("2026-01-01T00:00:00Z"), login("2026-02-01T00:00:00Z"))
        valid = self.archive("full.zip", data)
        del data["conversations.json"]
        partial = self.archive("part.zip", data)
        rows = accounts.review([valid, partial])["items"]
        self.assertEqual([(r["status"], r["score"]) for r in rows], [("ok", 0), ("partial", None)])
        self.assertIn("对话列表", rows[1]["pending"])

    def test_bad_file_or_directory_does_not_abort_batch(self):
        bad = self.root / "secret-name.zip"
        bad.write_bytes(b"broken")
        directory = self.root / "secret-name.json"
        directory.mkdir()
        good = self.archive("safe.zip", complete(login("2026-02-01T00:00:00Z")))
        result = accounts.review([bad, directory, self.root / "missing.json", good])
        self.assertEqual([r["status"] for r in result["items"]], ["error", "error", "error", "ok"])
        self.assertNotIn("secret-name", json.dumps(result) + accounts.format_report(result))

    def test_empty_input_does_not_open_files(self):
        with patch("audit_account_export.audit_export_paths") as audit:
            result = accounts.review([])
            self.assertEqual(result["items"], [])
            self.assertIn("未选择", accounts.format_report(result))
        audit.assert_not_called()

    def test_symlink_is_rejected_before_review(self):
        target = self.write("users.json", [{"verified_phone_number": None}])
        link = self.root / "private-link.json"
        try:
            link.symlink_to(target)
        except (NotImplementedError, OSError):
            self.skipTest("No permission to create links")
        with patch("audit_account_export.audit_export_paths") as audit:
            result = accounts.review([link])
        audit.assert_not_called()
        self.assertEqual(result["items"][0]["status"], "error")
        self.assertNotIn("private-link", accounts.format_report(result))
