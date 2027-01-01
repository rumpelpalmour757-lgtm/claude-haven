"""Fault injection at the sampler/observer boundary. No network or child process."""

from contextlib import redirect_stdout
import io
import json
import queue
import threading
from types import SimpleNamespace
import unittest
from unittest.mock import patch

from test_recovery_properties import snapshot
from test_sampling_properties import timed_log
from test_v2rayn_watch import SAMPLE
import tun_observe as observer
import v2rayn_watch as watch


class TunnelLifecycleTests(unittest.TestCase):
    def test_inflight_reply_cannot_survive_a_deadline_or_stop(self):
        for kind in ('fast', 'slow'):
            for outcome in ('timely', 'at_deadline', 'resume', 'stop'):
                with self.subTest(kind=kind, outcome=outcome):
                    self.check_reply(kind, outcome)

    def check_reply(self, kind, outcome):
        clock, stop, inbox = SimpleNamespace(now=0), threading.Event(), queue.Queue()
        clock.monotonic = lambda: clock.now
        record = snapshot() if kind == 'fast' else {'events': 0}
        child = SimpleNamespace(stdin=io.BytesIO(), wait=lambda timeout: None,
                                stdout=io.BytesIO(json.dumps(record).encode('ascii') + b'\n'))

        class DelayedDelivery(queue.Queue):
            def get(self, timeout):
                # Use the real reader thread. Freeze the worker after dequeue,
                # just before the caller can act on the line.
                line = super().get(timeout=3)
                if line:
                    if outcome == 'stop':
                        stop.set()
                    elif outcome != 'timely':
                        clock.now = watch.SAMPLE_TIMEOUT[kind] + (600 if outcome == 'resume' else 0)
                return line

        with patch.object(watch, 'time', clock), patch.object(stop, 'wait', return_value=False), \
                patch.object(watch, 'queue', SimpleNamespace(Queue=DelayedDelivery, Empty=queue.Empty)), \
                patch.object(watch.subprocess, 'Popen', return_value=child):
            sampled = watch._sample_stream('mock', '.', 'mock', kind, inbox, stop, 1)
        self.assertTrue(child.stdin.closed and child.stdout.closed)
        self.assertEqual(list(inbox.queue), [(kind, record)] if outcome == 'timely' else [])
        self.assertEqual(sampled, outcome == 'timely')

    def test_repeated_recovery_and_final_stall_preserve_producer_evidence(self):
        clock, stop, events = SimpleNamespace(now=0), threading.Event(), observer._Events()
        clock.monotonic = lambda: clock.now
        waits = []

        def wait(delay):
            waits.append(delay)
            clock.now += delay

        # A brief outage every two minutes for two hours, then silence.
        epochs = iter(range(120, 7201, 120))
        def stream(exe, system, code, name, outbox, stopped, interval):
            at = next(epochs, None)
            if at is None:
                clock.now += watch.SAMPLE_TIMEOUT[name]
                return False
            clock.now = at
            outbox.put((name, snapshot()))
            return True

        def counters(index):
            return index, clock.now, 0

        with patch.object(watch.config_snapshot, '_trusted_windows_system_root', return_value=r'C:\Windows'), \
                patch.object(watch, 'time', clock), patch.object(observer, 'time', clock), \
                patch.object(watch, '_sample_stream', side_effect=stream) as worker, \
                patch.object(stop, 'wait', side_effect=wait), patch.object(observer, '_counters', counters):
            observer._local(events, stop)

        # Only now unfreeze the console. Counter reads and timestamps must
        # belong to the old observations, never to the later dequeue time.
        self.assertEqual(worker.call_count, 62)
        self.assertEqual(waits, [0.5] * 60 + [1.0])
        for at in range(120, 7201, 120):
            when, tag, (_, reading) = events.get_nowait()
            self.assertEqual((when, tag, reading[1]), (at, 'fast', at))
            self.assertEqual(events.get_nowait(), (at, 'fast', 'gap'))
        self.assertEqual(events.get_nowait(), (7220.5, 'fast', 'gap'))
        self.assertEqual(events.get_nowait(), (7241.5, 'fast', None))
        self.assertTrue(events.empty())

    def test_native_statistics_failure_keeps_independent_evidence(self):
        import ctypes
        with patch.object(observer.interfaces, '_entry_reader', side_effect=ctypes.ArgumentError):
            label, count = observer._sample(snapshot())
        self.assertIsNone(count)
        self.assertIn('计数未知', label)
        self.assertIn('路由 IPv4', label)
        self.assertIn('本客户端 1 个', label)

    def test_conflicting_owners_and_bad_indexes_never_confirm_healthy(self):
        import v2rayn_recovery as recovery
        data = snapshot()
        data['apps'][0]['id'] += 1
        self.assertEqual(recovery.classify(data), 'ownerUnknown')
        self.assertIn('内核 归属不明', observer._sample(data)[0])
        for index in (None, False, -2, 0, 'bad', 2**32, 1):
            with self.subTest(index=index), patch.object(observer, '_counters') as read:
                item = snapshot(nic=index)
                self.assertNotIn('目标网卡 Up', observer._sample(item)[0])
                read.assert_not_called()
                self.assertNotIn(recovery.classify(item), ('ready', 'tunnel', 'route', 'core'))

    def test_ambiguous_inventory_requires_three_new_healthy_samples(self):
        from v2rayn_recovery import RecoveryPolicy
        duplicate = snapshot()
        duplicate['cards'].append(dict(duplicate['cards'][1], target=False))
        foreign = snapshot()
        foreign['apps'].append(dict(id=122, name='tailscaled'))
        foreign['routes'].append(dict(id=1, route='unknown'))
        for bad in (duplicate, foreign, snapshot(nic=2**32)):
            for healthy in range(4):
                with self.subTest(inventory=bad, healthy=healthy):
                    policy = RecoveryPolicy(81)
                    for t in (0, 4, 8):
                        policy.observe(t, snapshot())
                    self.assertTrue(policy.armed)
                    self.assertEqual(policy.observe(12, bad), 'wait')
                    self.assertFalse(policy.armed)
                    for i in range(healthy):
                        policy.observe(16 + i*4, snapshot())
                    loss = snapshot(routes=())
                    start = 16 + healthy*4
                    for t in range(start, start + 20, 4):
                        self.assertEqual(policy.observe(t, loss), 'wait')
                    self.assertEqual(policy.observe(start + 20, loss), 'confirm' if healthy == 3 else 'wait')
                    result = policy.observe(start + 21, loss, confirmed=True)
                    self.assertEqual(result, 'request' if healthy == 3 else 'wait')
                    self.assertEqual(policy.attempts, int(healthy == 3))

    def test_no_cross_tick_cache_even_with_reused_snapshot(self):
        import v2rayn_recovery as recovery
        item = snapshot(cores=('xray', 'xray'), routes=('v4', 'v6'))
        policy = recovery.RecoveryPolicy(81)
        for t in (0, 4, 8):
            self.assertEqual(policy.observe(t, item), 'wait')
        self.assertTrue(policy.armed)
        item['routes'].pop()
        self.assertEqual(policy.state(item), 'partial')
        item.update(snapshot(cores=('xray',), routes=('v4', 'v6')))
        self.assertEqual(policy.state(item), 'corePartial')
        item.update(snapshot(cores=('xray','xray'), routes=('v4','v6')))
        self.assertEqual(policy.state(item), 'ready')


class RecorderTimingTests(unittest.TestCase):
    def test_drain_both_sources_and_marker_by_producer_time_after_a_stall(self):
        clock = SimpleNamespace(now=0)
        clock.monotonic = lambda: clock.now
        rows = [('fast', SAMPLE, 1), ('slow', {'kill': 1}, 2), ('mark', None, 3)]
        rows += [('fast', dict(SAMPLE, proxy='missing'), t) for t in range(5, 23, 4)]
        rows += [('slow', {'kill': 0}, 22), ('fast', dict(SAMPLE, proxy='off'), 23)]
        backlog = iter(rows)

        def get(timeout):
            clock.now = 90
            return next(backlog)

        out, stop = io.StringIO(), threading.Event()
        with patch.object(watch, 'time', clock), redirect_stdout(io.StringIO()):
            watch.capture(out, SimpleNamespace(get=get), threading.Event(), stop, duration=60)
        self.assertTrue(stop.is_set())
        lines = out.getvalue().splitlines()
        times = [float(line.split('秒')[0]) for line in lines]
        self.assertEqual(times, sorted(times))
        self.assertEqual(times[-1], 23)
        self.assertNotIn('采样间隔过长', out.getvalue())
        self.assertNotIn('未开手动代理', out.getvalue())
        for word, expected in [('端口有监听', 1), ('严格断网 1', 2), ('用户标记', 3),
                               ('端口未见监听', 5), ('严格断网 0', 22)]:
            self.assertEqual([t for t, line in zip(times, lines) if word in line], [expected])

    def test_recorder_does_not_refresh_old_evidence_when_the_console_unblocks(self):
        clock = SimpleNamespace(now=0)
        clock.monotonic = lambda: clock.now
        out, stop = io.StringIO(), threading.Event()
        with patch.object(watch, 'time', clock), redirect_stdout(io.StringIO()):
            inbox = watch._RecorderQueue()
            receive = inbox.get

            def get(timeout):
                if not clock.now:
                    clock.now = 1
                    inbox.put(('fast', SAMPLE))
                    clock.now = 2
                    inbox.put(('fast', dict(SAMPLE, proxy='missing')))
                    clock.now = 32
                    # Stalled just after the initial empty poll.
                    raise queue.Empty
                return receive(timeout=0)

            with patch.object(inbox, 'get', side_effect=get):
                watch.capture(out, inbox, threading.Event(), stop, duration=30)
        self.assertTrue(stop.is_set())
        self.assertRegex(out.getvalue(), r'\+00001\.0秒 .+端口有监听')
        self.assertRegex(out.getvalue(), r'\+00002\.0秒 .+端口未见监听')
        self.assertEqual(out.getvalue().count('网卡与进程采样间隔过长'), 1)
        self.assertLess(out.getvalue().index('端口未见监听'), out.getvalue().index('采样间隔过长'))
        self.assertIn('+00030.0秒  记录结束', out.getvalue())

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
