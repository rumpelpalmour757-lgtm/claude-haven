"""Replay ambiguous report inputs without starting a collector."""
import json
import os
import random
import subprocess
import unittest
from unittest.mock import patch

import environment_report as report


SEED = int(os.environ.get("HAVEN_TEST_SEED", "1729"), 0)


class EvidenceCounterexamples(unittest.TestCase):
    def test_reversing_conflicting_rows_must_not_change_the_verdict(self):
        def verdict(rows):
            evidence = {"Firewall": {"ActiveStore": "observed", "Profiles": rows}}
            return report._evaluate_firewall_check("Windows", evidence)["status"]

        rng = random.Random(SEED)
        pairs = [("Private", False, True)] + [
            (rng.choice(["Private", "Public", "Domain"]), rng.choice([False, "False"]),
             rng.choice([True, "True"])) for _ in range(32)]
        conflicts = []
        for name, a, b in pairs:
            rows = [dict(Profile=name, Enabled=e, DefaultOutboundAction="Block") for e in (a, b)]
            left, right = verdict(rows), verdict(rows[::-1])
            if left != right:
                conflicts.append((rows, left, right))
        self.assertEqual(len(conflicts), 0, f"seed={SEED}, first={conflicts[:1]}")

    def test_live_and_saved_json_cannot_disagree_on_duplicate_fields(self):
        rng = random.Random(SEED)
        samples = [b'{"a":0,"a":1}']
        for i in range(32):
            key = rng.choice(["Dns", "Routing", "Profiles", "count"])
            samples.append(('{"data":{"%s":null,"%s":%d}}' % (key, key, i)).encode())
        accepted = []
        for raw in samples:
            with self.assertRaises(ValueError):
                json.loads(raw, object_pairs_hook=report._unique_fields)
            result = subprocess.CompletedProcess([], 0, stdout=raw)
            with patch.object(report.subprocess, "run", return_value=result):
                if report.capture_json(["fixture"])["status"] != "unavailable":
                    accepted.append(raw)
        self.assertEqual(len(accepted), 0, f"seed={SEED}, first={accepted[:1]}")


if __name__ == "__main__":
    unittest.main()
