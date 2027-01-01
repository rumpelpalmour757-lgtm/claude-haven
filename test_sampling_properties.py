"""Seeded sampling properties with virtual time only.

Run with python -B -m unittest test_sampling_properties. Set HAVEN_TEST_SEED
to a decimal or hexadecimal integer to replay a batch. The offline fixtures
intercept the resolver, sockets, TLS, adapter observations and clock.
"""
from contextlib import contextmanager, redirect_stdout
import io
import os
import queue
import random
import threading
import unittest
from unittest.mock import patch

import network_monitor as monitor
import live_network as live
import test_live_network as live_fixtures
import test_network_monitor as fixtures
from test_v2rayn_watch import SAMPLE
import v2rayn_watch as watch


SEED = int(os.environ.get("HAVEN_TEST_SEED", "1729"), 0)


@contextmanager
def simulated_link():
    """Reuse the repository's offline clock, socket guard and link fixtures."""
    case = fixtures.MonitorTests()
    try:
        case.setUp()
        yield case
    finally:
        case.doCleanups()


def timed_log(events, duration):
    """Deliver each synthetic reading only if the real capture loop waits for it."""
    now = 0.0
    pending = list(events)
    out = io.StringIO()
    inbox = queue.Queue()

    def receive(timeout):
        nonlocal now
        if pending and pending[0][0] <= now + timeout:
            now, item = pending.pop(0)
            return item
        now += timeout
        raise queue.Empty

    with patch.object(watch.time, "monotonic", new=lambda: now), \
            patch.object(inbox, "get", new=receive), redirect_stdout(io.StringIO()):
        watch.capture(out, inbox, threading.Event(), threading.Event(), duration=duration)
    return out.getvalue()


TRIALS = 48


class SamplingProperties(unittest.TestCase):
    def setUp(self):
        # Independent streams let one method reproduce a failing suite case.
        self.rng = random.Random(SEED)

    def test_slow_probes_never_start_after_cutoff_or_catch_up_in_bursts(self):
        # 4390d96, 59419e0: bound starts, preserve a partial final round.
        for trial in range(TRIALS):
            seconds = self.rng.randint(10, 45)
            dns_delay, tls_delay = (self.rng.randint(0, 16) / 4 for _ in range(2))
            with self.subTest(seed=SEED, trial=trial, seconds=seconds, dns=dns_delay, tls=tls_delay), \
                    simulated_link() as link:
                starts, connections = [], []

                def resolve():
                    starts.append(link.now)
                    link.advance(dns_delay)
                    return fixtures.row("v4", "v6")

                def connect(addr):
                    connections.append((link.now, addr))
                    link.advance(tls_delay)
                    return "tls"

                link.resolve.side_effect = resolve
                link.connect.side_effect = connect
                raw = monitor.collect(seconds)
                self.assertTrue(starts)
                self.assertTrue(all(t < seconds for t in starts))
                self.assertTrue(all(t < seconds for t, _ in connections))
                self.assertTrue(all(b - a >= 3 for a, b in zip(starts, starts[1:])))
                self.assertEqual(len(raw["samples"]), len(connections) // 2)
                self.assertEqual("partial" in raw, len(connections) % 2 == 1)
                if "partial" in raw:
                    self.assertEqual(raw["partial"], {"ipv4": "tls"})
                    self.assertEqual(monitor.evaluate(raw)[0], "unknown")

    def test_cancellation_stops_the_next_probe_in_either_family(self):
        # 59419e0: a completed IPv4 result must not invent a second probe.
        for trial in range(TRIALS):
            stop_after = self.rng.randint(0, 19)
            with self.subTest(seed=SEED, trial=trial, stop_after=stop_after), simulated_link() as link:
                raw = monitor.collect(30, cancelled=lambda: link.connect.call_count >= stop_after)
                self.assertEqual(link.connect.call_count, stop_after)
                self.assertEqual(link.resolve.call_count, (stop_after + 1) // 2)
                self.assertEqual(monitor.reason(raw), "cancelled")
                self.assertEqual(len(raw["samples"]), stop_after // 2)
                self.assertEqual("partial" in raw, bool(stop_after % 2))

    def test_clock_jump_in_resolver_invalidates_continuity(self):
        # 7220e23: a suspended clock cannot extend a run or allow more requests.
        for trial in range(TRIALS):
            at = self.rng.randint(1, 10)
            jump = self.rng.randint(3, 600)
            with self.subTest(seed=SEED, trial=trial, at=at, jump=jump), simulated_link() as link:
                def resolve():
                    if link.resolve.call_count == at:
                        link.wall += jump
                    return fixtures.row("v4", "v6")

                link.resolve.side_effect = resolve
                raw = monitor.collect(30)
                self.assertEqual(raw["end"], "incomplete")
                self.assertEqual(link.resolve.call_count, at)
                self.assertEqual(link.connect.call_count, 2 * (at - 1))
                self.assertEqual(monitor.evaluate(raw)[0], "unknown")

    def test_unreadable_wifi_samples_do_not_create_handoffs(self):
        # 7220e23: compare only genuinely observed associations.
        for trial in range(TRIALS):
            names = self.rng.choices([None, "fixture-one", "fixture-two"], k=10)
            visible = [n for n in names if n is not None]
            with self.subTest(seed=SEED, trial=trial, names=names), simulated_link() as link:
                link.wifi.side_effect = names
                raw = monitor.collect(30)
                self.assertEqual(raw["wifiSeen"], len(visible))
                self.assertEqual(raw["wifiChanges"], sum(a != b for a, b in zip(visible, visible[1:])))
                self.assertNotIn("fixture-", repr((raw, monitor.evaluate(raw))))

    def test_changed_adapter_blocks_new_dns_and_stable_verdict(self):
        # 01ab44c: a changed set, a missing adapter and an unreadable set
        # must all interrupt a run even after multiple successful samples.
        for trial in range(TRIALS):
            good = self.rng.randint(1, 9)
            changed = self.rng.choice((None, b"", b"another-tunnel"))
            with self.subTest(seed=SEED, trial=trial, rounds=good, changed=changed), simulated_link() as link:
                link.tunnel.side_effect = [b"initial"] * (good * 2) + [changed]
                raw = monitor.collect(30)
                self.assertEqual(link.resolve.call_count, good)
                self.assertEqual(len(raw["samples"]), good)
                self.assertEqual(monitor.evaluate(raw)[0], "unknown")

    def test_invalid_sample_cannot_support_measurement_or_pass(self):
        # 4806981, 59419e0: both address families share one DNS result.
        for trial in range(TRIALS):
            key = self.rng.choice(("ipv4", "ipv6"))
            bad = self.rng.choice((True, 1, None, [], {}, "fixture-unknown", "dns_timeout"))
            row = dict(fixtures.row(), **{key: bad})
            with self.subTest(seed=SEED, trial=trial, family=key, value=bad):
                raw = {"schema": 1, "baseline": row}
                self.assertFalse(live.measured(raw, "live_dns"))
                self.assertFalse(live.measured(raw, "live_ipv6"))
                self.assertEqual(live.evaluate(raw)["live_dns"][0], "unknown")
                trace = fixtures.record(fixtures.row(), row, fixtures.row())
                self.assertFalse(monitor.measured(trace))
                self.assertEqual(monitor.evaluate(trace)[0], "unknown")
                self.assertNotIn("fixture-unknown", monitor.evaluate(trace)[1])

    def test_no_unconfirmed_lookups_or_connections_in_wifi_drill(self):
        # 59419e0: each accepted phase may perform only its own lookup.
        for trial in range(TRIALS):
            accepted = self.rng.randint(0, 2)
            second = self.rng.choice((None, "old", "new"))
            replies = iter([True] * accepted + [False])
            case = live_fixtures.LiveNetworkTests()
            with self.subTest(seed=SEED, trial=trial, accepted=accepted, second=second):
                try:
                    case.setUp()
                    case.wifi.side_effect = ["old", "old", second, second]
                    raw = live.collect("wifi", ask=lambda _: next(replies))
                    count = int(accepted >= 1) + int(accepted == 2 and second == "new")
                    self.assertEqual(case.run.call_count, count)
                    self.assertEqual(case.sock.connect.call_count, count * 2)
                    self.assertEqual(live.evaluate(raw)["live_wifi"][0], "pass" if count == 2 else "unknown")
                finally:
                    case.doCleanups()

    def test_continuity_needs_every_sample_and_both_families(self):
        # 4390d96: one intermediate outage cannot disappear on recovery.
        for trial in range(TRIALS):
            size = self.rng.randint(3, 100)
            at = self.rng.randint(1, size - 2)
            family = self.rng.choice(("ipv4", "ipv6"))
            failure = self.rng.choice(("timeout", "denied", "unavailable", "unverified", "no_address"))
            with self.subTest(seed=SEED, trial=trial, size=size, at=at, family=family, failure=failure):
                trace = fixtures.record(*(fixtures.row() for _ in range(size)))
                self.assertEqual(monitor.evaluate(trace)[0], "pass")
                trace["samples"][at][family] = failure
                self.assertEqual(monitor.evaluate(trace)[0], "gap" if failure == "denied" else "unknown")
                self.assertIn("末轮恢复", monitor.evaluate(trace)[1])

    def test_unreadable_routes_and_empty_routes_stay_distinct(self):
        # f3c8721: filtering unchanged lines must preserve failure and recovery.
        for trial in range(TRIALS):
            states = self.rng.choices((None, [], SAMPLE["routes"]), k=12)
            events = [(i, ("fast", dict(SAMPLE, routes=routes))) for i, routes in enumerate(states)]
            changes = [r for i, r in enumerate(states) if i == 0 or r != states[i - 1]]
            with self.subTest(seed=SEED, trial=trial):
                out = timed_log(events, 12)
                self.assertEqual(out.count("端口有监听"), len(changes))
                self.assertEqual(out.count("路由 未读到"), changes.count(None))
                self.assertEqual(out.count("路由 未见"), changes.count([]))

    def test_restarted_stream_does_not_suppress_first_recovered_reading(self):
        # 56578e8: one fresh status per uninterrupted sequence, without raw IDs.
        for trial in range(TRIALS):
            periods = self.rng.randint(2, 5)
            pid = self.rng.randint(1000000, 2000000)
            sample = dict(SAMPLE, apps=[{"id": pid, "name": "sing-box"}], sessionCores=[pid])
            readings = []
            for i in range(periods):
                if i:
                    readings.append({"samplingGap": True})
                readings.extend([sample] * self.rng.randint(1, 3))
            with self.subTest(seed=SEED, trial=trial, periods=periods):
                out = timed_log([(i, ("fast", s)) for i, s in enumerate(readings)], len(readings))
                self.assertEqual(out.count("采样中断"), periods - 1)
                self.assertEqual(out.count("端口有监听"), periods)
                self.assertNotIn(str(pid), out)


if __name__ == "__main__":
    unittest.main()
