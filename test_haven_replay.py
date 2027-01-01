"""Exercise a week of virtual recovery decisions. The release ZIP omits the CI tool."""

import json
from pathlib import Path
import unittest
from unittest.mock import patch


ROOT = Path(__file__).resolve().parent
FULL_REPO = any((ROOT / marker).exists() for marker in ("tools", ".git", ".github", ".gitattributes"))


@unittest.skipUnless(FULL_REPO, "Release archives exclude tools/ci/haven_replay.py")
class ReplayTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        from tools.ci import haven_replay
        import v2rayn_recovery as recovery

        cls.tool = haven_replay
        with patch.object(recovery, "request_reload", side_effect=AssertionError("unexpected restart")), \
                patch.object(recovery, "Thread", side_effect=AssertionError("unexpected worker")), \
                patch("socket.socket", side_effect=AssertionError("unexpected socket")), \
                patch("subprocess.Popen", side_effect=AssertionError("unexpected process")), \
                patch("time.sleep", side_effect=AssertionError("unexpected wait")):
            cls.week = haven_replay.replay()

    def test_every_virtual_second_is_accounted_for(self):
        week = self.week
        self.assertEqual(week, json.loads(json.dumps(week)))
        self.assertEqual((week["mode"], week["seed"], week["days"]), ("virtual_policy_only", 1729, 7))
        self.assertEqual((week["sessions"], week["session_seconds"]), (84, 7200))
        self.assertEqual(week["simulated_seconds"], 604800)
        self.assertEqual(week["skipped_after_stop"], 0)
        self.assertGreater(week["sleep_seconds"], 0)
        self.assertEqual(week["observations"] + week["sleep_seconds"], 604800)
        self.assertEqual(sum(case["seconds"] for case in week["cases"].values()), 604800)

    def test_controls_do_not_restart_even_when_external_traffic_stalls(self):
        cases = self.week["cases"]
        for name in ("normal", "jitter", "intermittent_unknown", "sleep_gap",
                     "recovered_at_confirmation", "external_stall", "attempt_limit"):
            with self.subTest(case=name):
                self.assertGreater(cases[name]["segments"], 0)
                self.assertEqual(cases[name]["expected_requests"], 0)
                self.assertEqual(cases[name]["actual_requests"], 0)
        self.assertEqual(cases["jitter"]["seconds"], 84)
        self.assertEqual(cases["external_stall"]["segments"], 84)
        self.assertEqual(cases["sleep_gap"]["seconds"] - self.week["sleep_seconds"], 84 * 40)

    def test_decision_counts_order_and_cooldown(self):
        week = self.week
        self.assertTrue(week["sequence_matches"], week["first_mismatch"])
        self.assertEqual(week["expected_events"], week["actual_events"])
        self.assertEqual((week["false_restarts"], week["missed_recoveries"]), (0, 0))
        for key, count in (("requests", 84), ("confirmations", 168), ("cancellations", 84), ("stops", 28)):
            self.assertEqual(week["expected_" + key], count)
            self.assertEqual(week["actual_" + key], count)
        self.assertEqual(week["cases"]["persistent"]["actual_requests"], 56)
        self.assertEqual(week["cases"]["cooldown"]["actual_requests"], 28)
        windows = [[] for _ in range(84)]
        for event in week["actual_events"]:
            windows[event["second"] // 7200].append(event)
        for index, events in enumerate(windows):
            with self.subTest(window=index):
                eligible = index % 3
                actions = ["confirm", "cancel"] + ["confirm", "request"] * eligible
                if eligible == 2:
                    actions.append("stop")
                    self.assertEqual(events[5]["second"] - events[3]["second"], 300)
                    self.assertEqual(events[-1]["second"] % 7200, 7199)
                self.assertEqual([e["action"] for e in events], actions)

    def test_equal_totals_do_not_hide_mistimed_or_reordered_actions(self):
        first = {"second": 180, "case": "persistent", "action": "confirm"}
        request = dict(first, action="request")
        compare = self.tool._compare
        drift = compare([first, request], [first, dict(request, second=179)])
        self.assertEqual((drift["false_restarts"], drift["missed_recoveries"]), (1, 1))
        self.assertFalse(drift["sequence_matches"])
        reversed_order = compare([first, request], [request, first])
        self.assertFalse(reversed_order["sequence_matches"])
        self.assertEqual(reversed_order["first_mismatch"], {"expected": first, "actual": request})

    def test_an_early_stop_still_reports_the_missed_requests(self):
        with patch.object(self.tool, "RecoveryPolicy") as policy:
            policy.return_value.observe.return_value = "stop"
            result = self.tool.replay(days=1, seed=0)
        self.assertFalse(result["sequence_matches"])
        self.assertEqual(result["actual_stops"], 12)
        self.assertEqual(result["missed_recoveries"], 12)
        self.assertEqual(result["observations"], 12)
        self.assertGreater(result["skipped_after_stop"], 0)


if __name__ == "__main__":
    unittest.main()
