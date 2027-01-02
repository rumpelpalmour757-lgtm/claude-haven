from datetime import datetime, timezone
from unittest import TestCase
from unittest.mock import patch
import json
import subprocess

from haven_offline import regions as r


class Regions(TestCase):
    def test_single_country_or_city_without_defaulting_to_first_city(self):
        self.assertEqual(len(r.catalog()), 11)
        self.assertEqual(r.select("sg"), r.select(city="新加坡"))
        self.assertEqual(r.select("us", "洛杉矶"), r.select(city="Los Angeles"))
        self.assertEqual(r.select(city="America/New_York").city, "纽约")
        self.assertEqual(len({r.select(rule.country, rule.city) for rule in r.REGIONS}), 11)
        for country, city in [("US", ""), ("", ""), ("MO", "台北"), ("TW", "invalid"), ("ZZ", "")]:
            with self.subTest(country=country, city=city), self.assertRaises(ValueError):
                r.select(country, city)

    @patch("haven_offline.regions.platform.system", return_value="Windows")
    @patch("haven_offline.regions._language", return_value="pt")
    @patch("haven_offline.regions._read_zone")
    def test_windows_shared_zone_and_manual_changes_are_separate(self, zone, *_):
        zone.return_value = ("China Standard Time", 480, True, False)
        mo = r.review("MO")
        self.assertEqual((mo["zone_status"], mo["auto"], mo["language_status"]), ("match", "on", "match"))
        self.assertIn("无法据此确认城市", r.format_report(mo))
        self.assertEqual(r.review("TW")["zone_status"], "different")
        self.assertEqual(r.review("HK")["language_status"], "different")
        zone.return_value = ("Taipei Standard Time", 540, False, False)
        self.assertEqual(r.review("TW")["zone_status"], "different")

    @patch("haven_offline.regions.platform.system", return_value="Darwin")
    @patch("haven_offline.regions._language", return_value="zh")
    @patch("haven_offline.regions._read_zone")
    def test_seasonal_offsets_are_not_interchangeable(self, zone, *_):
        try:
            r.ZoneInfo("America/New_York")
        except KeyError:
            self.skipTest("No IANA data")
        for month, offset in [(1, -300), (7, -240)]:
            now = datetime(2027, month, 1, tzinfo=timezone.utc)
            for minutes in [-300, -240]:
                zone.return_value = ("America/New_York", minutes, False, False)
                result = r.review(city="纽约", now=now)
                self.assertEqual(result["zone_status"], "match" if minutes == offset else "different")
                self.assertEqual(result["language_status"], "different")

    @patch("haven_offline.regions.platform.system", return_value="Windows")
    @patch("haven_offline.regions._language", return_value="en")
    @patch("haven_offline.regions._read_zone", return_value=("GMT Standard Time", 0, None, False))
    def test_missing_seasonal_data_is_not_a_match(self, zone, *_):
        with patch.object(r, "ZoneInfo", side_effect=KeyError):
            self.assertEqual(r.review("GB")["zone_status"], "unknown")
            zone.return_value = ("GMT Standard Time", 0, None, True)
            self.assertEqual(r.review("GB")["zone_status"], "different")
            zone.return_value = ("Singapore Standard Time", 480, None, False)
            self.assertEqual(r.review("SG")["zone_status"], "match")

    def test_unknown_native_state_is_private_and_does_not_contact_network(self):
        with patch("socket.socket") as sock, patch("socket.getaddrinfo") as dns, \
                patch.object(r, "_read_zone", side_effect=subprocess.TimeoutExpired("secret", 1)), \
                patch.object(r, "_language", side_effect=ValueError("secret")):
            result = r.review("TW")
        self.assertEqual(result["zone_status"], "unknown")
        self.assertEqual(result["language_status"], "unknown")
        self.assertNotIn("secret", json.dumps(result) + r.format_report(result))
        sock.assert_not_called()
        dns.assert_not_called()

    def test_no_raw_language_or_machine_setting_in_output(self):
        for value, state in [("zh_Hant_HK", "match"), ("en_US.UTF-8", "match"),
                             ("fr_CA", "different"), ("private/path", "unknown"), (None, "unknown")]:
            with patch.object(r.platform, "system", return_value="Linux"), \
                    patch.object(r, "_read_zone", return_value=("Asia/Hong_Kong", 480, None, False)), \
                    patch.object(r.locale, "getlocale", return_value=(value, None)):
                result = r.review("HK")
            self.assertEqual(result["language_status"], state)
            self.assertEqual(result["auto"], "unknown")
            self.assertNotIn("private", str(result))

    def test_posix_date_command_and_automatic_state(self):
        with patch.object(r, "_unix_zone", return_value="America/Denver"), \
                patch.object(r, "_run", side_effect=["-0700", "1", "+0999"]):
            self.assertEqual(r._read_zone("Darwin"), ("America/Denver", -420, True, False))
            with self.assertRaises(OSError):
                r._read_zone("Linux")

    def test_native_windows_observation_with_read_only_stub(self):
        import ctypes
        from unittest.mock import MagicMock
        registry = MagicMock()
        registry.QueryValueEx.return_value = (4, registry.REG_DWORD)
        def win_read(info):
            info._obj.key = "Pacific Standard Time"
            info._obj.bias = 480
            info._obj.daylight_bias = -60
            return 2
        with patch.dict("sys.modules", {"winreg": registry}), \
                patch.object(ctypes, "WinDLL", create=True) as dll:
            dll.return_value.GetDynamicTimeZoneInformation.side_effect = win_read
            self.assertEqual(r._windows(), ("Pacific Standard Time", -420, False, False))
            registry.SetValueEx.assert_not_called()
