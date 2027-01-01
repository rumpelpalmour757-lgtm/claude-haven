"""Synthetic account exports, diagnostic scoring and route log accounting."""
from collections import Counter
from datetime import datetime, timedelta, timezone
from io import BytesIO
from itertools import combinations
import json
import os
from pathlib import Path
import random
import unittest
from unittest.mock import patch

import audit_account_export as audit
import risk_model as risk


SEED = int(os.environ.get("HAVEN_TEST_SEED", "1729"), 0)
UTC = timezone.utc
START = datetime(2026, 1, 1, tzinfo=UTC)


class AccountProperties(unittest.TestCase):
    def setUp(self):
        self.rng = random.Random(SEED)

    def test_three_login_witness_matches_rolling_windows_across_timezones(self):
        # Independent small oracle: a qualifying window must contain a qualifying triple.
        for trial in range(96):
            rows = []
            points = []
            for _ in range(self.rng.randint(1, 12)):
                second = self.rng.choice([0, 1, 3599, 3600, 3601, 7200, self.rng.randrange(18000)])
                instant = START + timedelta(seconds=second)
                zone = timezone(timedelta(minutes=15*self.rng.randint(-48, 56)))
                ip = self.rng.choice([None, "198.51.100.1", "198.51.100.2"])
                browser = self.rng.choice(["Chrome", "Firefox", None])
                points.append((second, ip, browser))
                rows.append((instant.astimezone(zone).isoformat(), ip, None, "Windows", browser, None))
            def switches(triple):
                times, ips, browsers = zip(*triple)
                return (max(times) - min(times) <= 3600
                        and (len(set(ips) - {None}) >= 2 or len(set(browsers) - {None}) >= 2))

            witness = any(switches(triple) for triple in combinations(points, 3))
            self.rng.shuffle(rows)
            actual = audit._analyze_login_events(rows)
            peak = actual["peakBurst"]
            detected = peak["eventCount"] >= 3 and max(peak["distinctClientCount"], peak["distinctIpCount"]) >= 2
            self.assertEqual(detected, witness, (SEED, trial, points))
            self.assertEqual(actual["eventCount"], len(points))
            self.assertNotIn("198.51.100.", json.dumps(actual))

    def test_manifest_offset_and_midnight_are_checked_before_rounding(self):
        for _ in range(64):
            base = START + timedelta(days=self.rng.randrange(370))
            delta = self.rng.choice([1, 28800, 28801, 50399, 50400, 50401, 86400])
            ref = base - timedelta(seconds=delta)
            zone = timezone(timedelta(minutes=self.rng.randint(-48, 56)*15))
            self.assertEqual(audit._parse_iso_utc(ref.astimezone(zone).isoformat(), True), ref)
            self.assertIsNone(audit._parse_iso_utc(ref.replace(tzinfo=None).isoformat(), True))
            row = [(base.date().isoformat(), 1, None)]
            result = audit._analyze_time_spent(row, ref, ["SG"])
            self.assertEqual(result["referenceStatus"], "usable" if delta <= 50400 else "invalid")
            self.assertEqual(result["conflictsWithLoginCountries"], 28800 < delta <= 50400)
            self.assertEqual(audit._analyze_time_spent(row, None, ["SG"])["referenceStatus"], "missing")

    def test_strict_seconds_bounds_and_desktop_priority(self):
        for _ in range(48):
            valid = self.rng.choice([0, 1_000_000, self.rng.randrange(1_000_000)])
            bad = self.rng.choice([-1, 1_000_001, "0", True, False, float("nan"), float("inf")])
            day = "2026-01-01"
            stats = audit._analyze_time_spent([(day, valid, 0), (day, bad, 1), (day, 1, bad)], START, [])
            self.assertEqual((stats["daysRecorded"], stats["totalSeconds"]), (1, valid))
            system = self.rng.choice(["Windows 11", "Windows", "macOS", "Linux"])
            summary = audit._analyze_login_events([(START.isoformat(), None, None, system, "Claude", None)])
            self.assertEqual(summary["mobileNativeEventCount"], 0)

    def test_numbered_copies_preserve_in_file_multiplicity_not_sum(self):
        for _ in range(48):
            bundle = audit._Bundle()
            expected = Counter()
            for i in range(self.rng.randint(2, 6)):
                rows = [self.rng.randint(1, 4) for _ in range(self.rng.randint(1, 10))]
                expected |= Counter(rows)
                raw = json.dumps({"reflections": [{"seconds": n} for n in rows]}).encode()
                suffix = self.rng.choice([f" ({i})", f"-副本-{i}", f"_copy.{i}"])
                name = "nested/time_spent" + suffix + ".json"
                self.assertEqual(audit._kind_from_name(name), "time_spent")
                bundle.read_json(name, len(raw), lambda _: raw)
            self.assertEqual(Counter(r[1] for r in bundle.time_spent), expected)
            self.assertFalse(bundle.incomplete("time_spent"))

    def test_partial_reads_respect_total_budget_and_keep_unrelated_documents(self):
        for _ in range(24):
            size = self.rng.randint(3, 300)
            data = self.rng.randbytes(size)
            with patch.object(audit, "READ_CHUNK_BYTES", self.rng.randint(1, size-1)):
                self.assertEqual(audit._read_bounded(BytesIO(data), size), data)
                with self.assertRaises(audit._Skipped):
                    audit._read_bounded(BytesIO(data), size-1)

            class Interrupted(BytesIO):
                def read(self, n):
                    if self.tell():
                        raise OSError("simulated short read")
                    return super().read(n)

            def open_file(path, limit):
                return Interrupted(data) if path.name.startswith("login") else BytesIO(b"[]")

            paths = [Path("login_history.json"), Path("users.json")]
            self.rng.shuffle(paths)
            with patch.object(audit, "_expand_inputs", return_value=paths), \
                    patch.object(audit, "_open_regular", side_effect=open_file), \
                    patch.object(audit, "READ_CHUNK_BYTES", self.rng.randrange(1, size)):
                bundle = audit._load_export_bundle(paths)
            self.assertEqual(bundle.sources_loaded, ["users"])
            self.assertEqual(bundle.not_checked.kinds, {"login_history"})
            self.assertEqual(bundle.not_checked.report()[0]["reason"], audit.UNREADABLE)

    def test_complete_input_and_score_are_internally_consistent_and_offline(self):
        totals = []
        for trial in range(66):
            direct = self.rng.randrange(5)
            env = {"network": {"data": {"FailClosedVerified": self.rng.choice([False, True])}}}
            login = {"mobileNativeEventCount": self.rng.randrange(5), "spanDays": self.rng.choice([1, 14, 15])}
            layers = dict(env_report=env, vaccess_summary=dict(claudeMatchedConnections=5, directHits=direct, filesRead=1),
                          export_report=dict(loginSummary=login, accountBaseline={"phoneVerified": False}),
                          routing_summary=dict(valid=False, hasExplicitProxyFallback=False))
            if trial == 64:
                env["network"]["data"]["FailClosedVerified"] = True
                layers["vaccess_summary"]["directHits"] = direct = 0
                layers["export_report"] = dict(loginSummary={}, accountBaseline={"phoneVerified": True})
                layers["routing_summary"] = dict(valid=True, hasExplicitProxyFallback=True)
            elif trial == 65:
                env["network"]["data"]["FailClosedVerified"] = False
                layers["vaccess_summary"]["directHits"] = direct = 4
                login.update(mobileNativeEventCount=4, spanDays=1, eventCount=4,
                             peakBurst={"eventCount": 3, "distinctIpCount": 2})
            with patch("socket.socket", side_effect=AssertionError), patch("socket.getaddrinfo", side_effect=AssertionError):
                result = risk.evaluate_risk(**layers)
                changed = risk.evaluate_risk(**layers, outcome="hold", appeal_result="pending")
            assessment = result["observableAssessment"]
            self.assertEqual(assessment, changed["observableAssessment"])
            self.assertFalse(result["calibratedProbability"])
            self.assertFalse(result["missingLayers"])
            self.assertEqual(result["networkCallsMade"], 0)
            total = sum(s["points"] for s in result["signals"])
            totals.append(total)
            self.assertEqual(assessment["rawScore"], total)
            self.assertEqual(assessment["score"], min(100, total))
            self.assertEqual(assessment["tier"], "high" if total >= 50 else "elevated" if total >= 20 else "low")
            self.assertEqual("vaccess_claude_direct_leak" in result["featureRow"]["triggeredRuleIds"], direct > 0)

        self.assertEqual(totals[-2], 0)
        self.assertGreater(totals[-1], 100)

    def test_expected_country_override_and_ambiguous_region(self):
        # These are the kit's rules, not a location or eligibility check.
        for _ in range(72):
            code, low, high = self.rng.choice([("TW", 8, 8), ("SG", 8, 8), ("CA", -8, -2.5), ("GB", 0, 1)])
            offset = self.rng.choice([low, high, high+0.25, low-0.25, None, True])
            env = {"clientBoundary": {"data": {"hostEnvironment": {"utcOffsetHours": offset}}}}
            exported = {"loginSummary": {"countries": ["GB", "TW"]}}
            raw = risk.evaluate_risk(env_report=env, export_report=exported)
            self.assertIsNone(raw["targetCountry"])
            self.assertIsNone(raw["featureRow"]["hostTimezoneMismatch"])
            result = risk.evaluate_risk(env_report=env, export_report=exported, expected_country=f" {code.lower()} ")
            self.assertEqual(result["targetCountry"], code)
            expected = None if offset is None or offset is True else not low <= offset <= high
            self.assertIs(result["featureRow"]["hostTimezoneMismatch"], expected)

    def test_log_accounting_separates_outbound_tags_and_ignores_lookalikes(self):
        for _ in range(48):
            tags = self.rng.choices(["proxy", "direct", "block", "unrecognized"], k=self.rng.randint(1, 30))
            lines = ["accepted tcp:claude.ai.example.test:443 [tun -> direct]"]
            for tag in tags:
                host = self.rng.choice(["claude.ai", "API.ANTHROPIC.COM.", "cdn.claude.ai"])
                sep = self.rng.choice([">>", "->"])
                lines.append(f"accepted tcp:{host}:443 [tun {sep} {tag}]")
            self.rng.shuffle(lines)
            with patch.object(risk, "_read_safe_bytes", return_value="\n".join(lines).encode()):
                result = risk.inspect_vaccess_logs(["fixture"])
            self.assertEqual(result["claudeMatchedConnections"], len(tags))
            for field, tag in zip(["proxyHits", "directHits", "blockHits", "otherHits"],
                                  ["proxy", "direct", "block", "unrecognized"]):
                self.assertEqual(result[field], tags.count(tag))

    def test_unknown_os_must_not_count_as_a_third_platform(self):
        signals = []
        for missing in (None, "", "unknown", "N/A", "redacted"):
            events = [(f"2026-01-0{day}T01:00:00Z", None, None, system, None, None)
                      for day, system in enumerate(["Windows", "macOS", missing], 1)]
            self.rng.shuffle(events)
            summary = audit._analyze_login_events(events)
            self.assertEqual(summary["distinctOsCount"], 2)
            scored = risk.evaluate_risk(export_report={"loginSummary": summary})
            if "export_multi_os_short_span" in scored["featureRow"]["triggeredRuleIds"]:
                signals.append((missing, summary["osFamilies"]))
        self.assertFalse(signals, signals[:1])

    def test_shipped_ecosystem_files_have_one_first_action_for_known_domains(self):
        import build_routing

        root = Path(__file__).resolve().parent
        for name in ("routing-claude-global.json", "routing-claude-ecosystem.json",
                     "mobile/android-v2rayng-claude-routing.json"):
            rules = json.loads((root / name).read_bytes())
            targets = list(build_routing.CLAUDE_ECOSYSTEM_DOMAINS)
            self.rng.shuffle(targets)
            for target in targets:
                actions = [r["outboundTag"] for r in rules if r.get("enabled") is True
                           and (target in r.get("domain", []) or
                                (r.get("port") == "0-65535" and not r.get("ip") and not r.get("domain")))]
                self.assertTrue(actions, (name, target))
                self.assertEqual(actions[0], "proxy", (name, target))
                self.assertTrue(any(target in r.get("domain", []) and r["outboundTag"] == "proxy"
                                    and r.get("enabled") is True for r in rules), (name, target))
            last = rules[-1]
            self.assertIs(last.get("enabled"), True, name)
            self.assertEqual((last["outboundTag"], last["port"]), ("proxy", "0-65535"))
            for selector in ("ip", "domain", "network"):
                self.assertFalse(last.get(selector), (name, selector))
