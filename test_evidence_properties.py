"""Seeded tests at the offline report, collector and account-review boundaries."""
from collections import Counter
import json
import os
from pathlib import Path
import random
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import account_review
import audit_client_boundary as boundary
import environment_report as report
import test_inspect_windows_firewall as inventory


SEED = int(os.environ.get("HAVEN_TEST_SEED", "1729"), 0)


class EvidenceProperties(unittest.TestCase):
    def setUp(self):
        self.rng = random.Random(SEED)

    def test_dns_only_counts_unique_complete_adapter_families_as_static(self):
        def evaluate(rows):
            data = dict(AdapterResolvers="observed", SystemRegistrations="observed", Interfaces=rows)
            result = report._make_check("system_dns_observations", *report._evaluate_dns_check({"Dns": data}))
            self.assertEqual(result["status"], "unknown")  # registrations never prove live transport
            return result["evidenceTier"]

        for _ in range(48):
            n = self.rng.randint(1, 1000)
            row = dict(InterfaceIndex=self.rng.randint(1, 100), AddressFamily="IPv4",
                       ResolverCount=n, AutoUpgradeCount=n, RegisteredDohCount=n, AutoUpgradeWithFallback=0)
            other = dict(row, AddressFamily="IPv6")
            self.assertEqual(evaluate([row, other]), "static_config")
            self.assertEqual(evaluate([row, other, row]), "observed_local")
            for key in row:
                bad = dict(other)
                if self.rng.getrandbits(1):
                    del bad[key]
                else:
                    bad[key] = self.rng.choice([None, True, False, -1, 0.0, "0", float(n), {}, []])
                self.assertEqual(evaluate([row, bad]), "observed_local", (SEED, bad))

    def test_unix_route_evidence_needs_consistent_counts_and_prefixes(self):
        for _ in range(64):
            family, prefixes = self.rng.choice([("ipv4", ["0.0.0.0/1", "128.0.0.0/1"]),
                                                ("ipv6", ["::/1", "8000::/1", "2000::/3"])])
            n = self.rng.randint(1, len(prefixes))
            active, scoped = self.rng.randint(n, 99), self.rng.randint(0, 10)
            parts = self.rng.sample(prefixes, n)
            row = dict(status="observed", forwarding_candidate_count=active,
                       candidate_interface_types={"tunnel_candidate": self.rng.randint(1, 50)},
                       split_route_count=active+scoped, interface_scoped_route_count=scoped,
                       tunnel_split_prefixes=parts)

            def check(**updates):
                return report._unix_route_interface_types(dict(row, **updates), split_family=family)

            self.assertEqual(check(), {"tunnel_candidate"})
            self.assertEqual(check(forwarding_candidate_count=0, candidate_interface_types={},
                                   tunnel_split_prefixes=[]), set())
            for changes in (dict(split_route_count=active-1), dict(interface_scoped_route_count=scoped+1),
                            dict(candidate_interface_types={"tunnel_candidate": True}),
                            dict(tunnel_split_prefixes=parts+parts), dict(tunnel_split_prefixes=["invalid"]),
                            dict(candidate_interface_types={}), dict(forwarding_candidate_count=False)):
                self.assertIsNone(check(**changes), (SEED, row, changes))

    def test_collection_cancel_stops_before_next_reader_and_children_are_isolated(self):
        for stop in [0, 1, 2, 3, 4] + [self.rng.randrange(5) for _ in range(16)]:
            completed = subprocess.CompletedProcess([], 0, stdout=b'{}')
            with patch.object(report.subprocess, "run", return_value=completed) as run, \
                    patch.object(report, "_collect_client_boundary", return_value={}) as client:
                value = report.build_report(self.rng.choice(["Darwin", "Linux"]), config_dir="fixture dir",
                                            cancelled=lambda: run.call_count + client.call_count >= stop)
            self.assertEqual((run.call_count, client.call_count), (min(2, stop), int(stop >= 3)))
            self.assertEqual(value is None, stop <= 3)
            for args, kwargs in run.call_args_list:
                self.assertEqual(args[0][1:7], ["-E", "-s", "-S", "-B", "-X", "utf8"])
                self.assertEqual(kwargs["stdin"], subprocess.DEVNULL)
                self.assertTrue(0 < kwargs["timeout"] <= 70)

    def test_collector_errors_and_nonobjects_never_become_evidence(self):
        for _ in range(64):
            bad = self.rng.choice([b"[", b"false", b"null", b"[]", b'""', b"0", b"{}{}"])
            code = self.rng.choice([0, 0, 1, 2, 127, -1])
            result = subprocess.CompletedProcess([], code, stdout=b"{}" if code else bad)
            with patch.object(report.subprocess, "run", return_value=result):
                self.assertEqual(report.capture_json([])["status"], "unavailable")
        for exc in (OSError(), subprocess.TimeoutExpired("fake", 70)):
            with patch.object(report.subprocess, "run", side_effect=exc):
                self.assertEqual(report.capture_json([])["status"], "unavailable")

    def test_saved_summary_is_recomputed_and_share_ignores_raw_values(self):
        for _ in range(48):
            marker = "private-fixture-%x" % self.rng.getrandbits(96)
            raw = dict(evidenceOrigin="saved_report", platform=self.rng.choice(["Windows", "Linux", "Darwin"]))
            sections = ["network", "clientBoundary", "claudeLocalData"]
            for part in self.rng.sample(sections, self.rng.randrange(3)):
                raw[part] = dict(status="collected", data={"unused": marker})
            html = report.render_share_html(raw)
            raw["summary"] = {"checks": [{"status": "pass", "detail": marker}], "counts": {"pass": 99}}
            summary = report.build_tri_state_summary(raw)
            rows = summary["checks"]
            self.assertEqual(summary["counts"]["pass"], 0)
            self.assertEqual(Counter(summary["counts"]), Counter(r["status"] for r in rows))
            self.assertEqual(summary["totalChecks"], len({r["id"] for r in rows}))
            self.assertEqual(summary["blindSpots"], [r["id"] for r in rows if r["status"] == "unknown"])
            self.assertEqual(report.render_share_html(raw), html)
            self.assertNotIn(marker, html)
            with self.assertRaises(ValueError):
                report.attach_monitor(raw, {})

    def test_account_review_needs_all_required_rounds_and_families(self):
        for restricted, n, expected in [(True, 2, "denied"), (False, 1, "tls")]:
            clean = [dict(ipv4=expected, ipv6=expected) for _ in range(n)]
            self.assertEqual(account_review._verdict(clean, restricted), 0)
            for _ in range(64):
                rows = [r.copy() for r in clean]
                key = self.rng.choice(["ipv4", "ipv6"])
                self.rng.choice(rows)[key] = self.rng.choice(["no_address", "dns_timeout", None, True, "timeout"])
                self.assertNotEqual(account_review._verdict(rows, restricted), 0)
                self.assertEqual(account_review._verdict(clean[:-1], restricted), 2)
                self.assertEqual(account_review._verdict(clean+clean, restricted), 2)

    def test_relocated_store_roots_report_presence_without_family_or_file_content(self):
        for _ in range(12):
            with tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp).resolve()
                local = root / "Local"
                suffix = "x%012x" % self.rng.getrandbits(48)
                family = "AnthropicPBC.Claude_" + suffix
                (local / "Packages" / family).mkdir(parents=True)
                folder = local / "Claude-Data" / family.lower()
                folder.mkdir(parents=True)
                (folder / "ant-did").write_text(suffix, encoding="ascii")
                out = boundary.collect_boundary_audit(
                    system="Windows", home=root, env={"APPDATA": str(root/"Roaming"), "LOCALAPPDATA": str(local)},
                    service_inspector=lambda _: dict(installed=False, status="not_installed", startType="not_installed"))
                self.assertTrue(out["localClientFootprints"]["claudeDesktopMsixPresent"])
                self.assertTrue(out["claudeDesktopTelemetry"]["antDidPresent"])
                self.assertNotIn(suffix, json.dumps(out))

    @unittest.skipUnless(inventory.SHELL, "PowerShell executable unavailable")
    def test_rule_counts_ignore_disabled_inbound_and_duplicate_filter_hits(self):
        # Run the existing offline PowerShell fixture with a different rule stream.
        keys = [self.rng.choice(["client", "service", "failed", "store-allcap", "lookalikes"])
                for _ in range(48)]
        lines = ["function Get-NetFirewallRule { param($PolicyStore, $Direction, $Enabled)"]
        for key in keys:
            lines.append("New-TestRule '" + key + "'")
            lines.append("New-TestRule 'client' " + self.rng.choice(["-Direction 'Inbound'", "-Enabled $false"]))
        lines += ["}", "Get-EnabledOutboundRuleSummary | ConvertTo-Json -Depth 5"]
        data = inventory.FirewallInventoryTests().run_fixture("\n".join(lines))
        self.assertEqual(data["Counts"]["Allow"], len(keys))
        self.assertEqual(data["ProgramChecks"], dict(ClaudeExe=keys.count("client"),
                         CoworkSvcExe=keys.count("service"), Unavailable=keys.count("failed")))
