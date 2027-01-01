"""Virtual-clock regressions at the boundaries between network observations."""

import unittest

import network_monitor as monitor
from test_network_monitor import record, row
from test_sampling_properties import simulated_link


class MonitorBoundaries(unittest.TestCase):
    def test_slow_local_reads_never_bunch_dns_requests(self):
        for source in ("wifi", "tunnel"):
            for delay in (0.5, 3, 4):
                with self.subTest(source=source, delay=delay), simulated_link() as link:
                    starts = []
                    reader = getattr(link, source)

                    def slow_first_read():
                        if reader.call_count == 1:
                            link.advance(delay)
                        return reader.return_value

                    def resolve():
                        starts.append(link.now)
                        return link.resolve.return_value

                    reader.side_effect = slow_first_read
                    link.resolve.side_effect = resolve
                    raw = monitor.collect(16)
                    self.assertGreaterEqual(len(starts), 3)
                    self.assertTrue(all(b - a >= monitor.INTERVAL for a, b in zip(starts, starts[1:])), starts)
                    self.assertEqual(monitor.reason(raw), "stable")

    def test_deadline_during_callback_cannot_hide_a_skipped_final_round(self):
        # At 0, 3 and 6 seconds all probes succeed. A callback can hide the
        # scheduled 9-second round even when it returns less than 3 seconds late.
        for delay, expected in ((3, "complete"), (4, "incomplete"), (5, "incomplete")):
            with self.subTest(delay=delay), simulated_link() as link:
                def progress(count):
                    if count == 3:
                        link.advance(delay)

                raw = monitor.collect(10, on_sample=progress)
                self.assertEqual(raw["end"], expected)
                self.assertEqual(link.resolve.call_count, 4 if expected == "complete" else 3)
                self.assertEqual(monitor.reason(raw), "stable" if expected == "complete" else "insufficient")

    def test_no_dial_after_an_interrupted_adapter_check(self):
        # The reader itself may take the last available time, or observe a
        # cancellation. Preserve only measurements made before that boundary.
        for completed in (0, 1):
            for event in ("changed", "deadline", "suspend", "cancel"):
                with self.subTest(completed=completed, event=event), simulated_link() as link:
                    stopped = False

                    def check(_):
                        nonlocal stopped
                        if link.connect.call_count != completed:
                            return True
                        if event == "deadline":
                            link.advance(10)
                        elif event == "suspend":
                            link.wall += 30
                        elif event == "cancel":
                            stopped = True
                        return event != "changed"

                    link.interim.side_effect = check
                    raw = monitor.collect(10, cancelled=lambda: stopped, on_sample=self.fail, on_ready=self.fail)
                    expected = record(end="cancelled" if event == "cancel" else "incomplete")
                    if completed:
                        expected["partial"] = {"ipv4": "tls"}
                    self.assertEqual(raw, expected)
                    self.assertEqual(link.resolve.call_count, 1)
                    self.assertEqual(link.connect.call_count, completed)

    def test_final_adapter_read_and_following_callback_are_distinct(self):
        for when, outcome in (("during", "incomplete"), ("after", "complete"), ("cancel", "cancelled")):
            with self.subTest(when=when), simulated_link() as link:
                counts = []
                stopped = False

                def adapter():
                    nonlocal stopped
                    if link.connect.call_count == 8:
                        if when == "during":
                            link.wall += 30
                        stopped = when == "cancel"
                    return b"unchanged"

                def progress(count):
                    counts.append(count)
                    if count == 4 and when == "after":
                        link.wall += 30

                link.tunnel.side_effect = adapter
                raw = monitor.collect(10, on_sample=progress, cancelled=lambda: stopped)
                self.assertEqual(raw, record(*[row()] * 4, end=outcome))
                self.assertEqual(counts, [1, 2, 3, 4])

    def test_no_switch_prompt_after_a_missed_round(self):
        with simulated_link() as link:
            def delayed(count):
                if count == 1:
                    link.advance(7)

            raw = monitor.collect(20, on_sample=delayed, on_ready=self.fail)
            self.assertGreater(len(raw["samples"]), 1)
            self.assertEqual(raw["end"], "incomplete")

    def test_interrupted_summary_keeps_all_observed_failure_counts(self):
        raw = record(row(), row("no_address"), row("unverified"), row("unavailable"),
                     row("unverified"), row(), end="incomplete")
        status, detail = monitor.evaluate(raw)
        self.assertEqual(status, "unknown")
        for phrase in ("无可测地址 1 轮", "证书未验证 2 轮", "连接未完成 1 轮", "末轮恢复", "采样未完整"):
            self.assertIn(phrase, detail)


if __name__ == "__main__":
    unittest.main()
