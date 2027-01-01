"""Offline regression tests for partial account records and ordered routing rules."""

from contextlib import redirect_stderr, redirect_stdout
from io import StringIO
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import audit_account_export as audit
import build_routing
import environment_report
import risk_model as risk
from routing_validation import has_explicit_proxy_fallback, validate_ecosystem_priority


class RiskEvidenceTests(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.root = Path(folder.name).resolve()

    def write(self, name, data):
        path = self.root / name
        path.write_text(json.dumps(data), encoding="utf-8")
        return path

    def test_saved_footprint_uses_only_observed_presence(self):
        absent = dict.fromkeys(environment_report.CLI_FOOTPRINTS + environment_report.DESKTOP_FOOTPRINTS, False)
        for raw, expected in ((absent, False), ({}, None), ({"claudeCliStateFilePresent": 1}, None),
                              ({"claudeDesktopMsixPresent": True}, True)):
            for cached in ("gap", "pass", "unknown"):
                report = {"evidenceOrigin": "saved_report",
                          "clientBoundary": {"status": "collected", "data": {"localClientFootprints": raw}},
                          "summary": {"checks": [{"id": "host_client_boundary", "status": cached}]}}
                result = risk.evaluate_risk(env_report=report)
                self.assertIs(result["featureRow"]["hostNativeFootprintGap"], expected)
                self.assertEqual(result["observableAssessment"]["rawScore"], 10 if expected else 0)
                report["clientBoundary"]["status"] = "unavailable"
                self.assertIsNone(risk.evaluate_risk(env_report=report)["featureRow"]["hostNativeFootprintGap"])

    def test_partial_login_history_keeps_observed_mobile_event_but_not_inferred_span(self):
        rows = [{"timestamp": f"2026-01-0{day}T00:00:00Z", "location_info": {"country": "US"},
                 "user_agent": {"os_family": os_name}} for day, os_name in
                enumerate(("Windows", "Android", "Linux"), 1)]
        self.write("login_history.json", {"login_events": rows})
        self.write("manifest.json", {"created_at": "2026-01-03T21:00:00Z"})
        self.write("time_spent.json", {"reflections": [{"date": "2026-01-04", "seconds": 1}]})

        def evaluate():
            return risk.evaluate_risk(export_report=audit.audit_export_paths([self.root]))["featureRow"]

        original = evaluate()
        self.assertEqual(original["targetCountry"], "US")
        self.assertTrue(original["exportTimezoneConflict"])
        self.assertIn("export_multi_os_short_span", original["triggeredRuleIds"])
        (self.root / "login_history (2).json").write_bytes(b"{")
        partial = evaluate()
        for key in ("targetCountry", "exportTimezoneConflict", "exportAheadOfUtc", "exportSpanDays"):
            self.assertIsNone(partial[key])
        self.assertEqual(partial["triggeredRuleIds"], ["export_mobile_native_exposure"])

    def test_unread_user_copy_cannot_add_unverified_phone_points(self):
        self.write("users.json", [{"verified_phone_number": None}])
        self.write("conversations.json", [])
        (self.root / "users (2).json").write_bytes(b"{")
        result = risk.evaluate_risk(export_report=audit.audit_export_paths([self.root]))
        self.assertIsNone(result["featureRow"]["exportPhoneVerified"])
        self.assertEqual(result["observableAssessment"]["rawScore"], 4)

    def test_invalid_country_cannot_be_inferred_or_echoed(self):
        for value in ("u\u017f", "private-value", "1a", {}, [], True):
            with self.assertRaises(risk.RiskModelError) as error:
                risk.evaluate_risk(env_report={}, expected_country=value)
            self.assertNotIn("private-value", str(error.exception))
            report = risk.evaluate_risk(export_report={"loginSummary": {"countries": [value]}})
            self.assertIsNone(report["targetCountry"])
            self.assertNotIn("private-value", json.dumps(report))

    def test_offline_cli_rechecks_offset_and_refuses_invalid_override(self):
        source = self.write("report.json", {"clientBoundary": {"data": {"hostEnvironment": {"utcOffsetHours": 8}}}})
        with patch("socket.socket", side_effect=AssertionError), patch("socket.getaddrinfo", side_effect=AssertionError):
            for country, mismatch in ((" tw ", False), ("US", True), ("ZZ", None)):
                out = StringIO()
                with redirect_stdout(out):
                    code = risk.main(["--env-json", str(source), "--expected-country", country, "--json"])
                self.assertEqual(code, 0)
                self.assertIs(json.loads(out.getvalue())["featureRow"]["hostTimezoneMismatch"], mismatch)
            err = StringIO()
            with redirect_stderr(err), self.assertRaises(SystemExit) as error:
                risk.main(["--env-json", str(source), "--expected-country", "private-value"])
            self.assertEqual(error.exception.code, 1)
            self.assertNotIn("private-value", err.getvalue())

    def test_malformed_observations_do_not_turn_into_valid_counts_or_break_json(self):
        for invalid in (float("nan"), float("inf"), 10**350, -20, True, "3", [], {}):
            data = {"hostEnvironment": {"utcOffsetHours": invalid},
                    "localMcpBridges": {"claudeCliMcpServerCount": invalid, "claudeDesktopMcpServerCount": 0}}
            result = risk.evaluate_risk(env_report={"clientBoundary": {"data": data}}, expected_country="TW",
                                        export_report={"loginSummary": {"spanDays": invalid},
                                                       "accountBaseline": {"conversationsCount": invalid}})
            json.dumps(result, allow_nan=False)
            self.assertFalse(result["signals"])
            for key in ("hostUtcOffsetHours", "hostTimezoneMismatch", "localMcpBridgeCount",
                        "exportSpanDays", "exportConversationsCount"):
                self.assertIsNone(result["featureRow"][key])

    def test_each_route_variant_preserves_priority_and_distinguishes_missing_fallback(self):
        for build in (build_routing.build_rules, build_routing.build_v2rayng_rules):
            for mode in ({}, {"global_proxy": True}, {"external_first_xray": True}):
                rules = build(claude_ecosystem=True, **mode)
                validate_ecosystem_priority(rules)
                self.assertTrue(has_explicit_proxy_fallback(rules))
                self.assertFalse(has_explicit_proxy_fallback(rules[:-1]))
                legacy = risk.inspect_routing_file(self.write("old.json", rules[:-1]))
                self.assertTrue(legacy["valid"])
                self.assertFalse(legacy["hasExplicitProxyFallback"])
                for selector in ({"domain": ["domain:claude.ai"]}, {"ip": ["160.79.104.0/21"]},
                                 {"domain": ["keyword:browser-intake"]}):
                    direct = dict(selector, enabled=True, outboundTag="direct")
                    for index in range(4):
                        with self.assertRaises(ValueError):
                            validate_ecosystem_priority(rules[:index] + [direct] + rules[index:])

    def test_ambiguous_or_malformed_selectors_never_verify_coverage(self):
        rules = build_routing.build_rules(claude_ecosystem=True)
        overlapping = dict(rules[1], ip=rules[1]["ip"] + rules[3]["ip"])
        with self.assertRaises(ValueError):
            validate_ecosystem_priority([rules[0], overlapping] + rules[2:])
        for change in ({"enabled": False}, {"network": "tcp"}, {"ip": ["127.0.0.1"]},
                       {"domain": ["domain:private.invalid"]}, {"protocol": ["http"]}):
            self.assertFalse(has_explicit_proxy_fallback(rules[:-1] + [dict(rules[-1], **change)]))
        for change in ({"ip": [["invalid"]]}, {"domain": 7}, {"outboundTag": []}, {"network": False},
                       {"port": 443}, {"domain": {"private": "value"}}):
            damaged = list(rules)
            damaged[2] = dict(rules[2], **change)
            result = risk.inspect_routing_file(self.write("rules.json", damaged))
            self.assertFalse(result["valid"])
            self.assertNotIn("private", result["error"])


if __name__ == "__main__":
    unittest.main()
