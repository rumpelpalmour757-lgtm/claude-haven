"""Offline counterexamples on 7f8b69e. Run: python -B -m unittest -v test_repro_sampling

These tests assert the intended behavior. These must fail the default test run
until the behavior is corrected.
"""
import random
import unittest

import network_monitor as monitor
import test_network_monitor as fixtures
from test_sampling_properties import SEED, simulated_link, timed_log
from test_v2rayn_watch import SAMPLE


class MonitorCounterexamples(unittest.TestCase):
    def test_suspend_during_last_adapter_read_cannot_pass(self):
        # 7220e23: the last adapter read is still part of the evidence.
        with simulated_link() as link:
            def adapter():
                if link.now >= 9 and link.connect.call_count == 8:
                    link.wall += 3
                return b"up"

            link.tunnel.side_effect = adapter
            raw = monitor.collect(10)
        self.assertEqual(len(raw["samples"]), 4)
        self.assertEqual(raw["end"], "incomplete")
        self.assertEqual(monitor.evaluate(raw)[0], "unknown")

    def test_no_switch_when_only_the_last_round_succeeds(self):
        with simulated_link() as link:
            link.connect.side_effect = lambda _: "timeout" if link.now < 9 else "tls"
            prompts = []
            raw = monitor.collect(10, on_ready=lambda: prompts.append(link.now))
        self.assertEqual(raw["samples"][-1], fixtures.row())
        self.assertEqual(prompts, [], "No follow-up round can observe the switch")

    def test_no_switch_prompt_with_unobserved_tunnel(self):
        with simulated_link() as link:
            link.tunnel.return_value = None
            prompts = []
            raw = monitor.collect(10, on_ready=lambda: prompts.append(link.now))
        self.assertEqual(raw["end"], "incomplete")
        self.assertEqual(prompts, [])

    def test_online_summary_distinguishes_interrupted_ipv4_only_run(self):
        # Four identical IPv4 samples. Only the second run loses the adapter.
        with simulated_link() as link:
            link.resolve.return_value = {"ipv4": "fixture"}
            full = monitor.collect(12)
        with simulated_link() as link:
            link.resolve.return_value = {"ipv4": "fixture"}
            link.interim.side_effect = lambda _: not 10 <= link.now < 11
            interrupted = monitor.collect(12)
        self.assertEqual((full["end"], interrupted["end"]), ("complete", "incomplete"))
        self.assertEqual(full["samples"], interrupted["samples"])
        self.assertNotEqual(monitor.evaluate(full)[1], monitor.evaluate(interrupted)[1])

    def test_interruption_between_address_families_cannot_pass(self):
        # 01ab44c: a one-second drop spans the start of the IPv6 request.
        with simulated_link() as link:
            def adapter():
                return b"" if 1 <= link.now < 2 else b"up"

            def connect(_):
                if link.connect.call_count <= 2:
                    link.advance(1.5)
                return "tls"

            link.tunnel.side_effect = adapter
            link.interim.side_effect = lambda expected: adapter() == expected
            link.connect.side_effect = connect
            raw = monitor.collect(12)
        self.assertEqual(monitor.evaluate(raw)[0], "unknown")

    def test_transient_failures_keep_their_distinct_local_evidence(self):
        details = set()
        for failure in ("no_address", "unavailable", "unverified"):
            raw = fixtures.record(fixtures.row(), fixtures.row(failure), fixtures.row())
            details.add(monitor.evaluate(raw)[1])
        self.assertEqual(len(details), 3)


class RecorderCounterexamples(unittest.TestCase):
    def test_gap_during_last_queue_wait_is_visible(self):
        # 01ab44c / 56578e8: the queue wait straddles the six-second threshold.
        item = ("fast", SAMPLE)
        out = timed_log([(0, item), (6.1, item)], 7)
        self.assertIn("网卡与进程采样间隔过长", out)
        self.assertEqual(out.count("端口有监听"), 2)

    def test_queue_must_not_log_readings_after_cutoff(self):
        out = timed_log([(1.1, ("fast", SAMPLE))], 1.05)
        self.assertNotIn("端口有监听", out)

    def test_core_ownership_loss_and_return_are_logged(self):
        # 56578e8: same processes, adapters and routes, ownership read failed.
        good = dict(SAMPLE, ownedCores=SAMPLE["sessionCores"])
        missing = dict(good, ownedCores=None)
        out = timed_log([(i, ("fast", row)) for i, row in enumerate((good, missing, good))], 3)
        self.assertEqual(out.count("端口有监听"), 3, out)

    def test_target_adapter_change_and_return_are_logged(self):
        other = dict(SAMPLE, cards=[dict(SAMPLE["cards"][0], target=False), SAMPLE["cards"][1]])
        out = timed_log([(i, ("fast", row)) for i, row in enumerate((SAMPLE, other, SAMPLE))], 3)
        self.assertEqual(out.count("端口有监听"), 3, out)

    def test_generated_gap_during_wait_for_either_stream(self):
        rng = random.Random(SEED)
        misses = []
        for stream, limit, label, data in (("fast", 6, "网卡与进程", SAMPLE),
                                           ("slow", 28, "规则与事件", {"dns": 0})):
            for case in range(32):
                delay = rng.randint(1, 249) / 1000
                item = (stream, data)
                out = timed_log([(0, item), (limit + delay, item)], limit + 1)
                if label + "采样间隔过长" not in out:
                    misses.append((stream, case, limit + delay))
        self.assertEqual(len(misses), 0, f"seed={SEED}, examples (stream, case, second)={misses[:3]}")

    def test_malformed_reading_cannot_stop_recording(self):
        bad = dict(SAMPLE, proxy=[])
        out = timed_log([(0, ("fast", bad)), (1, ("fast", SAMPLE))], 2)
        self.assertIn("未读到", out)
        self.assertIn("端口有监听", out)


if __name__ == "__main__":
    unittest.main()
