"""Offline replays for slow Windows reads, queue stalls and recorded evidence."""
from contextlib import redirect_stdout
from io import StringIO
import random
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import v2rayn_recovery as recovery
from test_recovery_properties import PID, SEED, snapshot, supervise_replay
from test_sampling_properties import timed_log
from test_v2rayn_watch import SAMPLE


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

    def test_explicit_loss_still_recovers_with_unrelated_unknown_adapters(self):
        for state in ('Disabled', 'Disconnected', 'Not Present', 'Down', 'LowerLayerDown', None):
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


class RecorderTimingTests(unittest.TestCase):
    def test_changes_in_ownership_are_correlated_without_raw_process_ids(self):
        apps = SAMPLE['apps'] + [dict(name='sing-box', id=991172)]
        ids = [apps[0]['id'], apps[2]['id']]
        changes = ([ids[0]], [ids[1]], None, [], [ids[0]])
        events = [(i, ('fast', dict(SAMPLE, apps=apps, sessionCores=ids, ownedCores=owners)))
                  for i, owners in enumerate(changes)]
        log = timed_log(events, 5)
        self.assertEqual(log.count('端口有监听'), 5)
        self.assertIn('所属内核 #1', log)
        self.assertIn('所属内核 #3', log)
        for app in apps:
            self.assertNotIn(str(app['id']), log)

    def test_unknown_fields_and_ambiguous_target_cannot_end_the_recording(self):
        hidden = 'private-fixture'
        bad = dict(SAMPLE, apps=[{'name': [hidden]}], ownedCores=[[hidden]],
                   cards=[{'kind': {}, 'state': [hidden]}], routes=[{'route': []}], proxy={})
        unknown = dict(SAMPLE, cards=[dict(SAMPLE['cards'][0], target=None), SAMPLE['cards'][1]])
        events = [(i, ('fast', row)) for i, row in enumerate((SAMPLE, unknown, bad, SAMPLE))]
        log = timed_log(events, 4)
        self.assertEqual(log.count('端口有监听'), 3)
        self.assertIn('目标未读到', log)
        self.assertNotIn(hidden, log)

    def test_exact_gap_limit_and_last_timeout(self):
        for stream, seconds, title in (('fast', 6, '网卡与进程'), ('slow', 28, '规则与事件')):
            item = (stream, SAMPLE if stream == 'fast' else {'dns': 1})
            message = title + '采样间隔过长'
            self.assertNotIn(message, timed_log([(0, item), (seconds, item)], seconds + .1))
            self.assertEqual(timed_log([(0, item)], seconds + .001).count(message), 1)
        self.assertNotIn('端口有监听', timed_log([(1, ('fast', SAMPLE))], 1))


if __name__ == '__main__':
    unittest.main()
