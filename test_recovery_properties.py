"""Offline recovery invariants. Set HAVEN_TEST_SEED to replay another search.

History: 01ab44c introduced opt-in recovery, 95d314e corrected cancellation
and partial routes, 56578e8 handled gaps and process ownership, 67454b1
covered route/adapter skew, f3c8721 distinguished cancelled Windows reads.
The cases that used to fail are in test_repro_recovery.py.
"""
from contextlib import nullcontext, redirect_stdout
import ctypes
from io import StringIO
import os
from queue import Queue
import random
from types import SimpleNamespace
import unittest
from unittest.mock import Mock, patch

import v2rayn_recovery as rec


SEED = int(os.environ.get("HAVEN_TEST_SEED", "1729"), 0)
PID = 81
ROUTES = (("v4",), ("lo4", "hi4"), ("v6",), ("g6",), ("lo6", "hi6"))


def snapshot(*, cores=("sing-box",), routes=("lo4", "hi4"), nic=7, first=82):
    children = [dict(name=name, id=first+i) for i, name in enumerate(cores)]
    ids = [p["id"] for p in children]
    return {
        "apps": [dict(id=PID, name="v2rayn")] + children,
        "sessionApps": [PID], "sessionCores": ids, "ownedCores": ids.copy(),
        "cards": [dict(id=1, kind="physical", state="Up"),
                  dict(id=nic, kind="tun", state="Up", target=True)],
        "routes": [dict(id=1, route="v4")] + [dict(id=nic, route=r) for r in routes],
        "proxy": "off",
    }


def supervise_replay(batches, delay, confirmation, queued=()):
    """Drive the actual queue-draining loop and supervisor with a virtual clock.

    A batch contains readings already in the inbox at its delivery time.
    'queued' models data arriving on the original stream during read_fast().
    The first proposed request ends the replay. No process or thread is started.
    """
    deliveries = iter(batches)
    clock = SimpleNamespace(now=0)
    clock.monotonic = lambda: clock.now
    requests = []

    class ReplayQueue(Queue):
        def get(self, block=True, timeout=None):
            if block and self.empty():
                clock.now, readings = next(deliveries, (7200, [None]))
                for reading in readings:
                    self.put(("fast", reading))
            return super().get(block=False)

    inbox = ReplayQueue()

    def recheck():
        end = clock.now + delay
        for reading in queued:
            clock.now += 4
            assert clock.now < end
            inbox.put(("fast", reading))
        clock.now = end
        return confirmation

    def record(pid, automatic):
        requests.append((clock.now, pid, automatic))
        return False

    with patch.object(rec, "Queue", return_value=inbox), patch.object(rec, "Thread"), \
            patch.object(rec, "time", clock), patch.object(rec, "read_fast", side_effect=recheck), \
            patch.object(rec, "verify_request", side_effect=record), \
            patch.object(rec, "request_reload", side_effect=AssertionError), redirect_stdout(StringIO()):
        rec.supervise(PID)
    return requests


class RecoveryProperties(unittest.TestCase):
    def setUp(self):
        self.rng = random.Random(SEED)

    def baseline(self, ok):
        policy = rec.RecoveryPolicy(PID)
        for now in (0, 4, 8):
            self.assertEqual(policy.observe(now, ok), "wait")
            self.assertEqual(policy.armed, now == 8)
        return policy

    def test_baseline_needs_three_consecutive_matching_observations(self):
        for trial in range(64):
            rng = self.rng
            routes = rng.choice(ROUTES)
            alt = rng.choice([r for r in ROUTES if r[0].endswith("4") != routes[0].endswith("4")])
            nic = rng.randint(2, 40)
            initial = snapshot(routes=routes, nic=nic)
            changed = rng.choice([dict(routes=alt, nic=nic), dict(routes=routes, nic=nic+1),
                                  dict(routes=routes, nic=nic, cores=("xray",))])
            with self.subTest(seed=SEED, trial=trial, changed=changed):
                policy = rec.RecoveryPolicy(PID)
                for i in range(2):
                    self.assertEqual(policy.observe(i*4, initial), "wait")
                for i in range(3):
                    # PID churn and enumeration order do not change the core profile.
                    current = snapshot(**changed, first=rng.randint(100, 10000))
                    rng.shuffle(current["routes"])
                    rng.shuffle(current["cards"])
                    self.assertEqual(policy.observe(8+i*4, current), "wait")
                    self.assertEqual(policy.armed, i == 2)

    def test_learn_only_stable_additions_never_shrink_on_partial_loss(self):
        for trial in range(64):
            rng = self.rng
            old = snapshot(routes=("v4",))
            extra = rng.choice(["partial", "corePartial"])
            bigger = (snapshot(routes=("v4",) + rng.choice(ROUTES[2:])) if extra == "partial"
                      else snapshot(routes=("v4",), cores=("sing-box", rng.choice(("sing-box", "xray")))))
            repeats = rng.randint(1, 5)
            with self.subTest(seed=SEED, trial=trial, kind=extra, repeats=repeats):
                p = self.baseline(old)
                for i in range(repeats):
                    self.assertEqual(p.observe(12+4*i, bigger), "wait")
                for i in range(repeats, repeats+10):
                    self.assertEqual(p.observe(12+4*i, old), "wait")
                    self.assertEqual(p.state(old), extra if repeats >= 3 else "ready")
                self.assertEqual(p.attempts, 0)

    def test_unrelated_cores_cannot_replace_an_owned_process(self):
        for trial in range(48):
            cores = self.rng.choices(("sing-box", "xray", "mihomo"), k=self.rng.randint(2, 8))
            ok = snapshot(cores=cores)
            owned = self.rng.sample(ok["sessionCores"], self.rng.randint(1, len(cores)-1))
            with self.subTest(seed=SEED, trial=trial, cores=cores, owned=owned):
                p = self.baseline(ok)
                for tick, (ownership, expected) in enumerate([
                    (owned, "corePartial"), (None, "ownerUnknown"),
                    ([9999], "ownerUnknown"), ([], "multiple"),
                ]):
                    current = dict(ok, ownedCores=ownership)
                    self.assertEqual(p.state(current), expected)
                    self.assertEqual(p.observe(12+4*tick, current), "wait")
                self.assertFalse(p.armed)

    def test_unknown_adapter_blocks_even_when_the_target_disappears(self):
        for trial in range(64):
            rng = self.rng
            nic = rng.randint(2, 500)
            ok = snapshot(nic=nic, routes=rng.choice(ROUTES))
            lost = dict(ok, cards=ok["cards"][:1])
            foreign = rng.choice((nic, nic+1))
            current = dict(lost, routes=[dict(id=1, route="v4"),
                                         dict(id=foreign, route=rng.choice(rng.choice(ROUTES)))])
            if foreign == nic or rng.getrandbits(1):
                current["cards"] = lost["cards"] + [dict(id=foreign, state="Disconnected", kind="other")]
            with self.subTest(seed=SEED, trial=trial, foreign=foreign):
                p = self.baseline(ok)
                self.assertEqual(p.state(lost), "tunnel")  # old index only
                self.assertEqual(p.state(current), "routeOwner")
                for now in range(12, 37, 4):
                    self.assertEqual(p.observe(now, current), "wait")
                self.assertIsNone(p.bad_since)

    def test_virtual_uplink_can_only_hold_default_routes(self):
        for trial in range(48):
            route = self.rng.choice(("lo4", "hi4", "lo6", "hi6", "g6"))
            ok = snapshot(routes=self.rng.choice(ROUTES))
            ok["cards"][0].update(kind="other", virtualUplink=True)
            ok["routes"][0]["route"] = self.rng.choice(("v4", "v6"))
            with self.subTest(seed=SEED, trial=trial, route=route):
                p = self.baseline(ok)
                moved = dict(ok, routes=[ok["routes"][0], dict(id=1, route=route)])
                self.assertEqual(p.state(moved), "multiple")
                self.assertEqual(p.observe(12, moved), "wait")
                self.assertFalse(p.armed)

    def test_unreadable_data_and_clock_jumps_restart_the_full_fault_timer(self):
        ok = snapshot()
        gaps = [dict(ok, **{k: None}) for k in ("cards", "routes", "apps", "sessionApps",
                                                "sessionCores", "ownedCores")]
        gaps += [{"samplingGap": True}, "pause", "rewind"]
        for i in range(90):
            gap = gaps[i % len(gaps)]
            p = self.baseline(ok)
            fault = self.rng.choice((snapshot(cores=()), snapshot(routes=()), dict(ok, cards=ok["cards"][:1])))
            with self.subTest(seed=SEED, trial=i, gap=gap):
                for t in range(12, 32, 4):
                    self.assertEqual(p.observe(t, fault), "wait")
                if gap == "pause":
                    restart = 28 + self.rng.randint(16, 2000)
                elif gap == "rewind":
                    restart = self.rng.randint(0, 27)
                else:
                    self.assertEqual(p.observe(32, gap), "wait")
                    restart = 32 + self.rng.randint(1, 10)
                for delta in (0, 10, 19.999):
                    self.assertEqual(p.observe(restart+delta, fault), "wait")
                self.assertEqual(p.observe(restart+20, fault), "confirm")

    def test_cancelled_confirmation_neither_spends_a_retry_nor_starts_cooldown(self):
        ok, fault = snapshot(), snapshot(routes=())
        for i in range(48):
            p = self.baseline(ok)
            cancellation = self.rng.choice([ok, dict(ok, routes=None), {"samplingGap": True},
                                            dict(ok, ownedCores=None)])
            with self.subTest(seed=SEED, trial=i, cancellation=cancellation):
                for t in range(12, 32, 4):
                    self.assertEqual(p.observe(t, fault), "wait")
                self.assertEqual(p.observe(32, fault), "confirm")
                self.assertEqual(p.observe(33, cancellation, confirmed=True), "wait")
                self.assertEqual((p.attempts, p.last_attempt, p.bad_since), (0, None, None))
                for t in range(36, 56, 4):
                    self.assertEqual(p.observe(t, fault), "wait")
                self.assertEqual(p.observe(56, fault), "confirm")
                self.assertEqual(p.observe(57, fault, confirmed=True), "request")
                self.assertEqual((p.attempts, p.last_attempt), (1, 57))

    def test_one_per_outage_five_minute_cooldown_and_two_request_cap(self):
        for i in range(32):
            ok = snapshot(routes=self.rng.choice(ROUTES))
            fault = self.rng.choice([snapshot(routes=()), snapshot(cores=())])
            p = self.baseline(ok)
            actions = []
            recoveries = [self.rng.randint(10, 23), self.rng.randint(85, 108)]
            with self.subTest(seed=SEED, trial=i, recoveries=recoveries):
                for tick in range(3, 165):
                    now = 4*tick
                    data = ok if any(start <= tick < start+3 for start in recoveries) else fault
                    action = p.observe(now, data)
                    if action == "confirm":
                        action = p.observe(now, data, confirmed=True)
                    if action != "wait":
                        actions.append((now, action))
                    if action == "stop":
                        break
                self.assertEqual(actions, [(32, "request"), (332, "request"), (632, "stop")])
                self.assertEqual(p.attempts, 2)
                # Without a healthy baseline after the first request, even an
                # outage longer than the cooldown must not produce another.
                p = self.baseline(ok)
                for t in range(12, 33, 4):
                    p.observe(t, fault)
                self.assertEqual(p.observe(33, fault, confirmed=True), "request")
                for t in range(36, 420, 4):
                    self.assertEqual(p.observe(t, fault), "wait")

    def test_recovery_in_time_breaks_continuity_but_genuine_fault_is_confirmed(self):
        # Same 20-second window and snapshots as test_repro_recovery. Only delivery differs.
        for _ in range(16):
            ok = snapshot(routes=self.rng.choice(ROUTES))
            fault = snapshot(routes=())
            start = [(t, [ok if t < 12 else fault]) for t in range(0, 28, 4)]
            self.assertEqual(supervise_replay(start + [(28, [ok]), (32, [fault])], 1, fault), [])
            self.assertEqual(supervise_replay(start + [(28, [fault]), (32, [fault])], 1, fault),
                             [(33, PID, True)])

    def test_local_presence_alone_never_triggers_a_reload(self):
        # Traffic is not part of the worker's input. This does not establish connectivity.
        for routes in ROUTES:
            data = snapshot(routes=routes)
            self.assertEqual(rec.classify(data), "ready")
            self.assertEqual(supervise_replay([(t, [data]) for t in range(0, 601, 4)], 1, data), [])

    def test_supervisor_rechecks_client_time_and_stream_gaps(self):
        ok, fault = snapshot(), snapshot(routes=())
        for trial in range(32):
            # Check the 15s recheck age separately from the two-hour cutoff.
            boundaries = [(32, 15), (32, 16), (7199, 1), (7200, 1), (7198, 1)]
            if trial < len(boundaries):
                end, delay = boundaries[trial]
            else:
                end = self.rng.choice([self.rng.randint(32, 7000), self.rng.randint(7185, 7200)])
                delay = self.rng.randint(1, 22)
            batches = [(end-32+t, [ok if t < 12 else fault]) for t in range(0, 33, 4)]
            with self.subTest(seed=SEED, trial=trial, end=end, delay=delay):
                expected = [(end+delay, PID, True)] if end+delay < 7200 and delay <= 15 else []
                self.assertEqual(supervise_replay(batches, delay, fault), expected)
                self.assertEqual(supervise_replay(batches, delay, dict(fault, sessionApps=[PID+1])), [])
                self.assertEqual(supervise_replay(batches, delay, ok), [])
                gap = batches[:-1] + [(end, [{"samplingGap": True}, fault])]
                self.assertEqual(supervise_replay(gap, delay, fault), [])

    def test_unavailable_action_or_missing_postcheck_cannot_repeat_a_restart(self):
        # A one-off request may fail or its subsequent reading may disappear.
        # Neither path authorizes another request by verify_request itself.
        statuses = ("unavailable", "owner", "hidden", "changed", "toggle", "unsupported", "requested")
        for trial in range(42):
            status = statuses[trial % len(statuses)]
            gap = self.rng.choice([{"samplingGap": True}, snapshot() | {"sessionApps": None},
                                   snapshot() | {"routes": None}])
            with self.subTest(seed=SEED, trial=trial, status=status), redirect_stdout(StringIO()), \
                    patch.object(rec, "request_reload", return_value=status) as send, \
                    patch.object(rec, "read_fast", return_value=gap) as postcheck, \
                    patch.object(rec, "time") as clock:
                self.assertEqual(rec.verify_request(PID, True), status == "requested")
                send.assert_called_once_with(PID, True)
                if status == "requested":
                    clock.sleep.assert_called_once_with(15)
                    postcheck.assert_called_once_with()
                else:
                    clock.sleep.assert_not_called()
                    postcheck.assert_not_called()

    def test_busy_window_or_declined_monitor_never_sends_a_request(self):
        for trial in range(24):
            available = bool(self.rng.getrandbits(1))
            # A busy client blocks both menu paths. A free client declines at
            # the opt-in prompt. Neither case may run the real Windows tools.
            answers = ["2", "n", "q"] if available else [self.rng.choice(("1", "2")), "q"]
            with self.subTest(seed=SEED, trial=trial), patch.object(rec, "sys", SimpleNamespace(platform="win32")), \
                    patch("builtins.input", side_effect=answers), redirect_stdout(StringIO()), \
                    patch.object(rec, "recovery_lock", return_value=nullcontext(available)) as lock, \
                    patch.object(rec, "read_fast", return_value=snapshot()), \
                    patch.object(rec, "_powershell", return_value=""), \
                    patch.object(rec, "supervise") as monitor, patch.object(rec, "verify_request") as send, \
                    patch.object(rec, "request_reload", side_effect=AssertionError):
                self.assertEqual(rec.main(), 0)
                lock.assert_called_once_with(PID)
                monitor.assert_not_called()
                send.assert_not_called()

    def test_concurrent_windows_release_exactly_their_own_handles(self):
        # Exercise the real context manager with a memory-only named-mutex API.
        kernel, live = Mock(), {}
        last_error = [0]
        handles = iter(range(1, 1000))

        def create(_attributes, _owner, name):
            last_error[0] = 183 if name in live.values() else 0
            handle = next(handles)
            live[handle] = name
            return handle

        kernel.CreateMutexW.side_effect = create
        kernel.CloseHandle.side_effect = live.pop
        with patch.object(ctypes, "WinDLL", return_value=kernel, create=True), \
                patch.object(ctypes, "set_last_error", create=True), \
                patch.object(ctypes, "get_last_error", side_effect=lambda: last_error[0], create=True):
            for trial in range(32):
                a, b = self.rng.sample(range(1, 10000), 2)
                with self.subTest(seed=SEED, trial=trial, a=a, b=b):
                    with self.assertRaises(KeyboardInterrupt), rec.recovery_lock(a) as first:
                        self.assertTrue(first)
                        with rec.recovery_lock(a) as duplicate, rec.recovery_lock(b) as other:
                            self.assertFalse(duplicate)
                            self.assertTrue(other)
                        with rec.recovery_lock(a) as still_busy:
                            self.assertFalse(still_busy)
                        raise KeyboardInterrupt
                    with rec.recovery_lock(a) as reopened:
                        self.assertTrue(reopened)
                    self.assertFalse(live)


if __name__ == "__main__":
    unittest.main()
