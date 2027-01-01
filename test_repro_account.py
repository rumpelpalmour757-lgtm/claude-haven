"""Contradictory offline assessments. All inputs below are artificial."""
import json
import os
from pathlib import Path
import random
import tempfile
import unittest

import audit_account_export as audit
import risk_model as risk


SEED = int(os.environ.get("HAVEN_TEST_SEED", "1729"), 0)
ROOT = Path(__file__).resolve().parent


class AccountCounterexamples(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.folder = Path(tmp.name).resolve()
        self.rng = random.Random(SEED)

    def test_unknown_timezone_in_the_audit_must_stay_unknown_in_the_score(self):
        # The second login file is damaged. Its countries are unknowable.
        files = {"manifest.json": {"created_at": "2026-01-01T21:00:00Z"},
                 "time_spent.json": {"reflections": [{"date": "2026-01-02", "seconds": 1}]},
                 "login_history.json": {"login_events": [{"timestamp": "2026-01-01T20:00:00Z",
                                                         "location_info": {"country": "US"}}]}}
        for name, data in files.items():
            (self.folder / name).write_text(json.dumps(data), encoding="utf8")
        misclassified = []
        for number in [1] + self.rng.sample(range(2, 50), 7):
            broken = self.folder / f"login_history ({number}).json"
            broken.write_bytes(b"{")
            exported = audit.audit_export_paths([self.folder])
            statuses = {item["id"]: item["status"] for item in exported["checks"]}
            self.assertEqual(statuses["timezone_date_split"], "unknown")
            scored = risk.evaluate_risk(export_report=exported)
            if "export_timezone_date_split" in scored["featureRow"]["triggeredRuleIds"]:
                misclassified.append(number)
            broken.unlink()
        self.assertEqual(misclassified, [], "The model awards a confirmed conflict 35 points on incomplete data")

    def test_known_direct_rule_before_proxy_must_not_be_validated(self):
        # Keep every original entry. Only add a conflicting, higher priority entry.
        rules = json.loads((ROOT / "routing-claude-global.json").read_bytes())
        path = self.folder / "fixture.json"
        accepted = []
        targets = [d for d in rules[2]["domain"] if d.startswith("domain:")]
        self.rng.shuffle(targets)
        for domain in ["domain:claude.ai"] + [d for d in targets if d != "domain:claude.ai"]:
            direct = dict(remarks="fixture", domain=[domain], outboundTag="direct", enabled=True)
            path.write_text(json.dumps([direct] + rules), encoding="utf8")
            if risk.inspect_routing_file(path)["valid"]:
                accepted.append(domain)
        self.assertEqual(len(accepted), 0, f"{len(accepted)} shadowed rules accepted, first={accepted[:1]}")

    def test_country_codes_cannot_contain_arbitrary_free_text(self):
        accepted = []
        for value in ["ABC", "?", "1a"] + [f"fixture-{self.rng.randrange(9999)}" for _ in range(12)]:
            try:
                row = risk.evaluate_risk(env_report={}, expected_country=value)["featureRow"]
            except risk.RiskModelError:
                continue
            if row["targetCountry"] is not None:
                accepted.append(row["targetCountry"])
        self.assertFalse(accepted, accepted[:1])

    def test_nonfinite_offsets_must_not_enter_json_or_be_classified(self):
        invalid = []
        for offset in [float("nan"), float("inf"), -float("inf"), 15, -15]:
            data = {"hostEnvironment": {"utcOffsetHours": offset}}
            try:
                result = risk.evaluate_risk(env_report={"clientBoundary": {"status": "collected", "data": data}},
                                            expected_country="SG")
            except risk.RiskModelError:
                continue
            row = result["featureRow"]
            if row["hostTimezoneMismatch"] is not None or row["hostUtcOffsetHours"] is not None:
                invalid.append(offset)
        self.assertFalse(invalid, invalid)

    def test_changed_cached_summary_alone_cannot_change_risk_points(self):
        values = []
        for state in ("gap", "pass", "unknown"):
            report = {"evidenceOrigin": "saved_report", "summary": {"checks": [
                {"id": "host_client_boundary", "status": state}]}}
            values.append(risk.evaluate_risk(env_report=report)["observableAssessment"]["score"])
        self.assertEqual(len(set(values)), 1, values)

    def test_local_date_beyond_the_same_models_country_limit_cannot_be_consistent(self):
        from datetime import datetime, timedelta, timezone

        # Same-day geographic limits must agree between these two kit modules.
        midnight = datetime(2026, 1, 2, tzinfo=timezone.utc)
        missed = []
        for code, (_, high) in risk.COUNTRY_OFFSET_BOUNDS.items():
            utc = midnight - timedelta(hours=high, seconds=1)
            if utc.date() >= midnight.date():
                continue
            result = audit._analyze_time_spent([("2026-01-02", 1, 0)], utc, [code])
            if not result["conflictsWithLoginCountries"]:
                missed.append(code)
        self.assertEqual(missed, [])
