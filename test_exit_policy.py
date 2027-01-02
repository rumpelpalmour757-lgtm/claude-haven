"""Regional checks use synthetic OS settings and a simulated exit over loopback."""
from datetime import datetime, timezone
import subprocess
import unittest
from unittest.mock import Mock, patch

import exit_policy as policy
import haven_guard
import taipei_time


class Rules(unittest.TestCase):
    def test_cli_reports_mismatch_without_applying_anything(self):
        with patch.object(policy, "check_zone") as current, patch.object(taipei_time, "apply") as apply, \
                patch("builtins.print"):
            for match in (True, False):
                current.return_value = {"matched": match, "message": "fixture"}
                self.assertEqual(policy.main(["--country", "SG"]), 0 if match else 1)
            apply.assert_not_called()

    def test_linux_without_systemd_requires_a_verified_zoneinfo_link_and_offset(self):
        with patch.object(taipei_time, "_linked_zone", return_value="Asia/Singapore") as link, \
                patch.object(taipei_time, "_timedatectl", return_value="/usr/bin/timedatectl"), \
                patch.object(taipei_time, "_run", side_effect=[subprocess.CalledProcessError(1, []), "+0800"]):
            self.assertEqual(taipei_time.system_zone("Linux"), ("Asia/Singapore", 480, None))
            link.assert_called_once_with(("/usr/share/zoneinfo",))

    def test_disabled_windows_daylight_cannot_pass_a_seasonal_rule(self):
        import ctypes
        def disabled(info):
            info._obj.key = "Eastern Standard Time"
            info._obj.bias = 300
            info._obj.dynamic_disabled = 1
            return 1

        with patch.object(policy.platform, "system", return_value="Windows"), \
                patch.object(ctypes, "WinDLL", create=True) as dll, \
                patch.object(taipei_time, "_windows_automatic", return_value=False):
            dll.return_value.GetDynamicTimeZoneInformation.side_effect = disabled
            self.assertFalse(policy.check_zone(policy.select("US", "纽约"))["matched"])

    def test_specific_city_required_for_ambiguous_country(self):
        self.assertEqual(policy.select("sg").zone, "Asia/Singapore")
        self.assertEqual(policy.select("US", "洛杉矶").zone, "America/Los_Angeles")
        self.assertEqual(policy.select("US", "纽约").zone, "America/New_York")
        for country, city in (("US", ""), ("SG", "纽约"), ("??", "台北"), ("SG", "未知"), ("", "")):
            with self.assertRaises(ValueError):
                policy.select(country, city)

    def test_windows_same_offset_and_unknown_lock_are_not_enough(self):
        rule = policy.select("SG")
        with patch.object(policy.platform, "system", return_value="Windows"), \
                patch.object(taipei_time, "system_zone") as current, \
                patch.object(taipei_time, "apply") as apply:
            for zone, offset, auto, ok in (
                ("Singapore Standard Time", 480, False, True),
                ("Taipei Standard Time", 480, False, False),
                ("Singapore Standard Time", 540, False, False),
                ("Singapore Standard Time", 480, None, False),
                ("Singapore Standard Time", 480, True, False),
            ):
                current.return_value = (zone, offset, auto)
                self.assertIs(policy.check_zone(rule)["matched"], ok)
            apply.assert_not_called()

    def test_daylight_changes_and_unknown_local_values(self):
        rule = policy.select("US", "纽约")
        try:
            policy.ZoneInfo(rule.zone)
        except KeyError:
            self.skipTest("This runtime has no IANA database")
        with patch.object(policy.platform, "system", return_value="Linux"), \
                patch.object(taipei_time, "system_zone") as current:
            for month, offset in ((1, -300), (7, -240)):
                now = datetime(2026, month, 5, tzinfo=timezone.utc)
                for observed in (-300, -240, 480):
                    current.return_value = (rule.zone, observed, None)
                    self.assertIs(policy.check_zone(rule, now=now)["matched"], observed == offset)
            current.side_effect = OSError("private/path")
            result = policy.check_zone(rule)
            self.assertFalse(result["matched"])
            self.assertNotIn("private", result["message"])

    def test_unavailable_native_zone_and_missing_database_never_pass(self):
        rule = policy.select("SG")
        with patch.object(policy.platform, "system", return_value="Linux"), \
                patch.object(taipei_time, "system_zone") as current:
            current.side_effect = subprocess.CalledProcessError(1, ["private/path"])
            self.assertFalse(policy.check_zone(rule)["matched"])
            self.assertIn("语言", policy.review(rule))
            self.assertNotIn("private", policy.review(rule))
            current.side_effect = None
            current.return_value = rule.zone, 480, None
            with patch.object(policy, "ZoneInfo", side_effect=KeyError("missing")):
                self.assertFalse(policy.check_zone(rule)["matched"])

    def test_locale_matching_is_explicit_and_never_prints_arbitrary_environment_data(self):
        with patch.object(policy, "read_locale") as read, \
                patch.object(policy, "check_zone", return_value={"matched": True, "message": "fixture"}), \
                patch.object(haven_guard, "probe_exit") as probe:
            for locale, expected in (("en_SG.UTF-8", "语言相符"), ("zh-Hans-SG", "语言相符"),
                                     ("pt-PT", "语言不同"), ("not-a-tag/private", "语言待核实"),
                                     (None, "语言待核实")):
                read.return_value = locale
                report = policy.review(policy.select("SG"))
                self.assertIn(expected, report)
                self.assertNotIn("private", report)
                self.assertIn("Asia/Singapore", report)
            probe.assert_not_called()


class ExitPin(unittest.IsolatedAsyncioTestCase):
    async def test_region_ip_and_freshness_gate_the_same_guard(self):
        rule = policy.select("SG")
        guard = policy.RegionalGuard(rule, proxy_port=10809, expected_ip="8.8.8.8")
        with patch.object(policy, "check_zone", return_value={"matched": True}) as check, \
                patch.object(haven_guard, "probe_exit", return_value="8.8.8.8") as probe, \
                patch.object(taipei_time, "check", return_value={"matched": False}) as original:
            self.assertTrue(await guard.refresh())
            self.assertTrue(guard._allowed())
            self.assertIn("新加坡", guard.status)
            check.assert_called_once_with(rule)
            probe.assert_awaited_once_with(10809)
            active = Mock()
            guard._sessions.add(active)
            probe.return_value = "1.1.1.1"
            self.assertFalse(await guard.refresh())
            active.cancel.assert_called_once()
            self.assertFalse(guard._allowed())
            self.assertNotIn("1.1.1.1", guard.status)
            self.assertEqual(guard.expected_ip, "8.8.8.8")
            probe.return_value = guard.expected_ip
            self.assertTrue(await guard.refresh())
            check.return_value = {"matched": False}
            self.assertFalse(await guard.refresh())
            self.assertFalse(guard._allowed())
            self.assertEqual(probe.await_count, 3)
            original.assert_not_called()
            normal_guard = haven_guard.Guard(proxy_port=10809, expected_ip="8.8.8.8")
            self.assertFalse(await normal_guard.refresh())
            original.assert_called_once_with()
            self.assertEqual(probe.await_count, 3)
