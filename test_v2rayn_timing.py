"""Offline replays for slow Windows reads and queue stalls in automatic recovery."""
from contextlib import redirect_stdout
from io import StringIO
import random
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import v2rayn_recovery as recovery
from test_invariants_recovery import Clock, Timeline
from test_recovery_properties import PID, SEED, snapshot, supervise_replay


class RecoveryTimingTests(unittest.TestCase):
    def setUp(self):
        self.ok = snapshot()
        self.lost = snapshot(routes=())
        self.start = [(t, [self.ok if t < 12 else self.lost]) for t in range(0, 33, 4)]

    def test_continued_faults_during_slow_recheck_still_allow_one_request(self):
        rng = random.Random(SEED)
        for delay in (5, 9, 13, 15, 15.001, 16, 19):
            with self.subTest(delay=delay):
                backlog = [rng.choice((self.lost, snapshot(cores=()))) for t in (4, 8, 12) if t < delay]
                expected = [(32 + delay, PID, True)] if delay <= 15 else []
                self.assertEqual(supervise_replay(self.start, delay, self.lost, backlog), expected)
                self.assertEqual(supervise_replay(self.start, delay, self.ok, backlog), [])

    def test_interruption_between_two_new_faults_cancels_the_request(self):
        for item in (self.ok, dict(self.ok, routes=None), dict(self.ok, ownedCores=None),
                     {'samplingGap': True}, dict(self.ok, sessionApps=[PID+1]), None):
            with self.subTest(item=item):
                backlog = [self.lost, item, self.lost]
                self.assertEqual(supervise_replay(self.start, 13, self.lost, backlog), [])

    def test_old_confirmation_cannot_start_the_next_outage_timer(self):
        # The secondary read overlaps recovery at 36. The new loss starts at
        # 44, so rechecking at 60 would be four seconds too early.
        for end in (60, 64):
            batches = self.start + [(t, [self.lost]) for t in range(44, end+1, 4)]
            updates = iter([self.ok])
            expected = [] if end == 60 else [(72, PID, True)]
            self.assertEqual(supervise_replay(batches, 8, self.lost, updates), expected)

    def test_old_confirmation_cannot_complete_a_new_baseline(self):
        ambiguous = snapshot()
        ambiguous['cards'].append(dict(ambiguous['cards'][1]))
        pending = [(36, ambiguous), (40, self.ok), (44, self.ok)]
        for end, fresh, action, good in (
            (45, self.ok, 'wait', 2), (48, self.ok, 'wait', 0),
            (45, {}, 'stop', 2), (45, dict(self.ok, sessionApps=[PID+1]), 'stop', 2),
        ):
            with self.subTest(end=end, action=action):
                policy = recovery.RecoveryPolicy(PID)
                for when, (sample,) in self.start:
                    policy.observe(when, sample)
                with patch.object(recovery, 'time', SimpleNamespace(monotonic=lambda: end)):
                    self.assertEqual(policy.recheck(fresh, pending, 7200)[0], action)
                self.assertEqual((policy.armed, policy.good), (False, good))
                if action == 'wait':
                    policy.observe(end+4, self.ok)
                    self.assertEqual(policy.armed, good == 2)

    def replay_reload(self, healthy, terminal=None):
        # The independent check completes at 33, delivery at 47, postcheck at 64.
        # Meanwhile the live sampler keeps producing timestamped readings.
        clock, sent = Clock(), []
        events = {t: self.ok if t <= 8 or t in healthy else self.lost for t in range(0, 401, 4)}
        if terminal is not None:
            events[40] = terminal
        events[404] = None
        queue = Timeline(clock, events.items(), lambda event: ('fast', event[1], event[0]))

        def check():
            clock.sleep(2 if sent else 1)
            return self.lost

        def request(pid, automatic):
            if not sent:
                clock.sleep(14)
            sent.append(clock.now)
            return 'requested'

        with patch.object(recovery, 'Queue', return_value=queue), patch.object(recovery, 'Thread'), \
                patch.object(recovery, 'time', clock), patch.object(recovery, 'read_fast', check), \
                patch.object(recovery, 'request_reload', request), redirect_stdout(StringIO()):
            recovery.supervise(PID)
        return sent

    def test_reload_backlog_cannot_rearm_or_hide_client_exit(self):
        for healthy in ((36, 40, 44), (52, 56, 60), (64, 68, 72)):
            with self.subTest(healthy=healthy):
                self.assertEqual(self.replay_reload(healthy), [47])
        for end in ({}, dict(self.ok, sessionApps=[]), dict(self.ok, sessionApps=[PID+1])):
            with self.subTest(end=end):
                self.assertEqual(self.replay_reload((68, 72, 76), end), [47])

    def test_slow_delivery_does_not_shorten_the_cooldown(self):
        # A second genuine fault still qualifies after the full five minutes.
        self.assertEqual(self.replay_reload((68, 72, 76)), [47, 366])

    def test_disarming_keeps_the_established_route_and_core_profile(self):
        both = snapshot(cores=('xray', 'xray'), routes=('v4', 'v6'))
        ambiguous = snapshot()
        ambiguous['cards'].append(dict(ambiguous['cards'][1]))
        for reset in ('request', 'ambiguous'):
            for routes, cores, expected in (
                (('v4',), ('xray', 'xray'), 'partial'),
                (('v6',), ('xray', 'xray'), 'partial'),
                (('v4', 'v6'), ('xray',), 'corePartial'),
            ):
                with self.subTest(reset=reset, routes=routes, cores=cores):
                    policy = recovery.RecoveryPolicy(PID)
                    for t in (0, 4, 8):
                        policy.observe(t, both)
                    if reset == 'request':
                        for t in range(12, 32, 4):
                            policy.observe(t, self.lost)
                        self.assertEqual(policy.observe(32, self.lost, confirmed=True), 'request')
                    else:
                        policy.observe(12, ambiguous)
                    partial = snapshot(routes=routes, cores=cores, nic=9)
                    for t in (50, 54, 58):
                        self.assertEqual(policy.observe(t, partial), 'wait')
                        self.assertEqual(policy.state(partial), expected)
                        self.assertFalse(policy.armed)
                    for t in (62, 66, 70):
                        policy.observe(t, both)
                        self.assertEqual(policy.armed, t == 70)

    def test_inconsistent_or_unreadable_inventory_never_counts_as_loss(self):
        missing = snapshot(cores=())
        for data in (dict(missing, ownedCores=None), dict(missing, ownedCores=[False]),
                     dict(missing, apps=self.ok['apps']), dict(self.lost, apps=missing['apps']),
                     dict(self.lost, ownedCores=[[]]), dict(self.lost, sessionCores=[{}]),
                     dict(self.lost, apps=[{}]), dict(self.lost, cards=[None]),
                     dict(self.lost, routes=[{'id': 7, 'route': []}])):
            with self.subTest(data=data):
                self.assertIn(recovery.classify(data), ('ownerUnknown', 'unknown'))
        self.assertEqual(recovery.classify(missing), 'core')

    def test_uncertain_target_status_cannot_trigger_or_confirm_a_restart(self):
        # The process, interface index and both route halves are still present.
        # Only the adapter's operational state could not be confirmed.
        for state in ('Unknown', '', 'Testing', 'Dormant'):
            with self.subTest(state=state):
                uncertain = snapshot()
                uncertain['cards'][1]['state'] = state
                readings = [(t, [self.ok if t < 12 else uncertain]) for t in range(0, 33, 4)]
                self.assertEqual(supervise_replay(readings, 1, uncertain), [])
                self.assertEqual(supervise_replay(self.start, 1, uncertain), [])
                self.assertEqual(recovery.classify(uncertain, last_tun_id=7), 'unknown')

    def test_uncertain_target_resets_the_timer_without_losing_the_baseline(self):
        uncertain = snapshot()
        uncertain['cards'][1]['state'] = 'Unknown'
        events = self.start[:-1] + [(32, [uncertain])]
        events += [(t, [self.lost]) for t in range(36, 57, 4)]
        self.assertEqual(supervise_replay(events, 1, self.lost), [(57, PID, True)])

    def test_positive_conflict_during_an_inventory_gap_revokes_the_baseline(self):
        # Independent Windows queries can fail on the same tick that a second
        # tunnel or client appears. The next loss must not use the old baseline.
        cards = self.ok['cards'] + [dict(id=9, kind='tun', state='Up', target=False)]
        apps = self.ok['apps'] + [dict(name='tailscaled', id=92)]
        moved = self.ok['cards'] + [dict(id=9, kind='other', state='Up')]
        stale = self.ok['routes'] + [dict(id=n, route='lo4') for n in (9, 10)]
        conflicts = [
            dict(self.ok, cards=cards, routes=[]),
            dict(self.ok, cards=cards, routes=None),
            dict(self.ok, cards=cards, sessionApps=None, apps=None, sessionCores=None),
            dict(self.ok, apps=apps, routes=None),
            dict(self.ok, apps=apps, sessionCores=None),
            dict(self.ok, apps=apps, sessionApps=None),
            dict(self.ok, ownedCores=[], routes=None),
            dict(self.ok, cards=moved, routes=stale),
        ]
        for i, reading in enumerate(conflicts):
            for good in range(4):
                with self.subTest(conflict=i, good=good):
                    events = self.start[:3] + [(12, [reading])]
                    events += [(16 + t*4, [self.ok]) for t in range(good)]
                    first = 16 + good*4
                    events += [(t, [self.lost]) for t in range(first, first + 21, 4)]
                    expected = [(first + 21, PID, True)] if good == 3 else []
                    self.assertEqual(supervise_replay(events, 1, self.lost), expected)

    def test_partial_core_loss_cannot_restart_the_remaining_core(self):
        # With two owned processes, the tunnel can disappear when one exits.
        # Treat that as a partial loss even if the route also vanishes.
        for cores in (('sing-box', 'xray'), ('sing-box', 'sing-box')):
            both = snapshot(cores=cores)
            complete_loss = snapshot(cores=(), routes=())
            for partial in (self.lost, dict(self.lost, cards=self.ok['cards'][:1])):
                with self.subTest(cores=cores, cards=len(partial['cards'])):
                    base = [(t, [both]) for t in (0, 4, 8)]
                    outage = [(t, [partial]) for t in range(12, 33, 4)]
                    self.assertEqual(supervise_replay(base + outage, 1, partial), [])
                    outage = [(t, [complete_loss]) for t in range(12, 33, 4)]
                    self.assertEqual(supervise_replay(base + outage, 1, partial), [])
                    self.assertEqual(supervise_replay(base + outage, 1, complete_loss), [(33, PID, True)])

    def test_explicit_loss_still_recovers_with_unrelated_unknown_adapters(self):
        for state in ('Disabled', 'Disconnected', 'Not Present', 'Down', 'LowerLayerDown', 'Lower Layer Down', None):
            with self.subTest(state=state):
                lost = snapshot()
                if state is None:
                    lost['cards'].pop()
                else:
                    lost['cards'][1]['state'] = state
                lost['cards'].extend([
                    dict(id=8, kind='physical', state='Unknown'),
                    dict(id=9, kind='tun', state='Unknown', target=False),
                ])
                readings = [(t, [self.ok if t < 12 else lost]) for t in range(0, 33, 4)]
                self.assertEqual(supervise_replay(readings, 1, lost), [(33, PID, True)])

    def replay_stalled_consumer(self, events, resume):
        # Use the production outbox and real Queue. Simulate only the producer,
        # clock, independent read and request. No Windows worker is launched.
        clock = SimpleNamespace(now=0)
        clock.monotonic = lambda: clock.now
        attempts = []

        def producer(*, target, args):
            _, name, outbox, *_ = args
            def publish():
                for when, data in events:
                    clock.now = when
                    outbox.put((name, data))
                clock.now = resume
            return SimpleNamespace(start=publish, join=lambda timeout: None)

        def check():
            clock.now += 1
            return self.lost

        def request(pid, automatic):
            attempts.append((clock.now, pid, automatic))
            return False

        def receive(block=True, timeout=None):
            if block and queue.empty():
                clock.now = 7200
                return ('fast', None)
            return get(block=False)

        queue = recovery.Queue()
        get = queue.get
        with patch.object(queue, 'get', side_effect=receive), patch.object(recovery, 'Queue', return_value=queue), \
                patch.object(recovery, 'Thread', side_effect=producer), patch.object(recovery, 'time', clock), \
                patch.object(recovery, 'read_fast', side_effect=check) as recheck, \
                patch.object(recovery, 'verify_request', side_effect=request), \
                patch.object(recovery, 'request_reload', side_effect=AssertionError), redirect_stdout(StringIO()):
            recovery.supervise(PID)
        return attempts, recheck.call_count

    def test_continuous_data_backlog_uses_latest_time_and_honors_every_interruption(self):
        events = [(t, self.ok if t < 12 else self.lost) for t in range(0, 57, 4)]
        self.assertEqual(self.replay_stalled_consumer(events, 56), ([(57, PID, True)], 1))
        for latest in (self.ok, {'samplingGap': True}, None, dict(self.ok, sessionApps=[])):
            with self.subTest(latest=latest):
                self.assertEqual(self.replay_stalled_consumer(events + [(60, latest)], 60), ([], 0))
        # A stale last reading and a genuine gap at the producer both block a restart.
        self.assertEqual(self.replay_stalled_consumer(events, 72), ([], 0))
        self.assertEqual(self.replay_stalled_consumer(events[:7] + events[11:], 56), ([], 0))


if __name__ == '__main__':
    unittest.main()
