"""Cases in which automatic recovery used to restart a v2rayN that was working again.

The first schedule for each check is fixed. HAVEN_TEST_SEED changes the additional
search trials. Times, snapshots and requests are all simulated in memory.
"""
import random
import unittest

from test_recovery_properties import SEED, snapshot, supervise_replay


class RecoveryCounterexamples(unittest.TestCase):
    def search(self, scenarios):
        failures = []
        total = 0
        for description, batches, delay, confirmation, queued in scenarios:
            total += 1
            requests = supervise_replay(batches, delay, confirmation, queued)
            if requests:
                failures.append((description, requests))
        self.assertEqual(len(failures), 0, f"seed={SEED}, unexpected requests in {len(failures)}/{total} "
                         f"trials, first witness={failures[:1]}")

    def test_intervening_reading_breaks_the_fault_even_in_a_backlog(self):
        # Healthy again at 28. Consuming 28 and 32 together must not turn the
        # new loss at 32 into an uninterrupted fault starting at 12.
        def cases():
            ok, lost = snapshot(), snapshot(routes=())
            start = [(t, [ok]) for t in (0, 4, 8)]
            start += [(t, [lost]) for t in (12, 16, 20, 24)]
            yield "ready@28, route lost@32", start + [(32, [ok, lost])], 1, lost, []
            rng = random.Random(SEED)
            for _ in range(48):
                dt = rng.randint(3, 6)
                t = 12 + ((20 + dt - 1) // dt) * dt
                name, interruption = rng.choice([
                    ("recovered", ok), ("missing routes", dict(ok, routes=None)),
                    ("unreadable inventory", dict(ok, sessionApps=None)),
                    ("new client", dict(ok, sessionApps=[99])),
                    ("another adapter", dict(ok, cards=ok["cards"] + [
                        dict(id=9, state="Up", kind="tun", target=False)])),
                ])
                events = start[:3] + [(i, [lost]) for i in range(12, t - dt, dt)]
                events.append((t, [interruption, lost]))
                yield f"{name}@{t-dt}, lost@{t}", events, rng.randint(1, 3), lost, []

        self.search(cases())

    def test_recheck_cannot_ignore_recovery_seen_during_the_read(self):
        # An independent recheck starts at 32. The long-lived reader reports
        # recovery at 36, before the slower recheck returns its old data at 40.
        def cases():
            ok, lost = snapshot(), snapshot(routes=())
            start = [(t, [ok]) for t in (0, 4, 8)]
            start += [(t, [lost]) for t in (12, 16, 20, 24, 28, 32)]
            yield "healthy while rechecking", start, 8, lost, [ok]
            rng = random.Random(SEED)
            for _ in range(48):
                delay = rng.randint(5, 15)
                status, queued = rng.choice([
                    ("ready", ok), ("sampling gap", {"samplingGap": True}),
                    ("client gone", dict(ok, sessionApps=[])),
                    ("stopped", None),
                ])
                yield f"{status} after 4s, recheck took {delay}s", start, delay, lost, [queued]

        self.search(cases())

    def test_contradictory_process_lists_cannot_prove_core_loss(self):
        # The worker normally derives both lists from one inventory. At the
        # dictionary boundary a missing session core cannot also be an owned one.
        def cases():
            rng = random.Random(SEED)
            for count in [1] + [rng.randint(1, 6) for _ in range(48)]:
                ok = snapshot(cores=("sing-box",) * count)
                inconsistent = dict(ok, sessionCores=[])
                events = [(t, [ok]) for t in (0, 4, 8)]
                events += [(t, [inconsistent]) for t in range(12, 33, 4)]
                yield f"{count} owned, no session cores", events, 1, inconsistent, []

        self.search(cases())


if __name__ == "__main__":
    unittest.main()
