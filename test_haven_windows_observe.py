"""Synthetic observations plus one offline smoke test on disposable Windows CI hosts."""
from contextlib import redirect_stdout, redirect_stderr
import ctypes
import io
import os
from pathlib import Path
import queue
import socket
import threading
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import tun_observe as observer
from test_recovery_properties import snapshot


class ObserveTests(unittest.TestCase):
    def test_launcher_does_not_opt_into_network_or_recovery(self):
        cmd = Path(__file__).with_name("Start-TUN-Check.cmd").read_text(encoding="utf-8").lower()
        self.assertEqual(cmd.count('"%~dp0tun_observe.py"'), 2)
        self.assertLess(cmd.index("cd /d"), cmd.index("py.exe"))
        for flag in ("--allow-https", "--proxy-port", "bypass", "v2rayn_recovery.py", "%*"):
            self.assertNotIn(flag, cmd)

    @unittest.skipUnless(os.name == "nt" and os.environ.get("GITHUB_ACTIONS") == "true",
                         "Read-only adapter statistics on Windows CI only")
    def test_windows_ci_inventory_and_statistics_no_exit_probe(self):
        # No TUN is required. Do not relabel an ordinary adapter as a TUN.
        native = observer.interfaces._entry_reader()
        observed = 0
        for index, _ in socket.if_nameindex():
            row = observer.interfaces._InterfaceRow(index=index)
            if native(0, row) == 0 and row.index == index:
                self.assertGreaterEqual(row.speeds_and_counters[2], 0)
                self.assertGreaterEqual(row.speeds_and_counters[11], 0)
                observed += 1
        self.assertGreater(observed, 0)
        out = io.StringIO()
        with redirect_stdout(out), patch.object(observer.guard, "_read_exit") as probe:
            self.assertEqual(observer.run(20), 0)
        probe.assert_not_called()
        self.assertIn("目标网卡", out.getvalue())
        self.assertIn("本次未联网", out.getvalue())

    def replay(self, events, seconds, port=None, counters=None):
        clock = SimpleNamespace(now=0)
        clock.monotonic = lambda: clock.now
        pending = sorted(events, key=lambda item: item[0])
        probes = []
        wire = observer._Events()

        def get(timeout):
            if pending and pending[0][0] <= clock.now + timeout:
                clock.now, kind, value = pending.pop(0)
                wire.put((kind, value))
                return wire.get_nowait()
            clock.now += timeout
            raise queue.Empty

        def thread(*, target, args, **options):
            def start():
                if target == observer._probe:
                    probes.append(clock.now)
            return SimpleNamespace(start=start, join=lambda timeout: None)

        out = io.StringIO()
        with patch.object(observer, 'time', clock), patch.object(observer, 'Thread', side_effect=thread), \
                patch.object(observer, '_Events', return_value=SimpleNamespace(get=get)), \
                patch.object(observer, '_counters', side_effect=counters, return_value=None), \
                patch.object(observer.watch, 'start_worker', side_effect=AssertionError) as worker, \
                patch.object(observer.guard, '_read_exit', side_effect=AssertionError) as connect, redirect_stdout(out):
            result = observer.run(seconds, port)
        worker.assert_not_called()
        connect.assert_not_called()
        return result, out.getvalue(), probes

    def test_native_counters_use_the_verified_virtual_interface_only(self):
        row_type = observer.interfaces._InterfaceRow
        self.assertEqual(ctypes.sizeof(row_type), 1352)
        self.assertEqual(row_type.speeds_and_counters.offset, 1192)

        def fill(level, row):
            self.assertEqual((level, row.index), (0, 7))
            row.luid, row.guid[0], row.oper_status = 23, 42, 1
            row.alias[:8] = [ord(c) for c in 'sing-box']
            # Populate MIB_IF_ROW2.InOctets and OutOctets by ABI offsets,
            # independently of the array indices used in the observer.
            ctypes.c_uint64.from_buffer(row, 1208).value = 2**40
            ctypes.c_uint64.from_buffer(row, 1280).value = 2**42
            for attr, value in overrides.items():
                setattr(row, attr, value)
            return 0

        with patch.object(observer.interfaces, '_entry_reader', return_value=fill):
            overrides = {}
            self.assertEqual(observer._counters(7)[1:], (2**42, 2**40))
            for overrides in ({'flags': 1}, {'index': 8}, {'luid': 0}, {'oper_status': 2},
                              {'alias': row_type().alias}, {'guid': row_type().guid}):
                with self.subTest(fields=list(overrides)):
                    self.assertIsNone(observer._counters(7))
        with patch.object(observer.interfaces, '_entry_reader', side_effect=OSError('private-fixture')):
            self.assertIsNone(observer._counters(7))
        data = snapshot()
        data['cards'].append(dict(data['cards'][1], id=8))
        with patch.object(observer, '_counters') as read:
            self.assertIsNone(observer._sample(data)[1])
            read.assert_not_called()

    def test_only_repeated_sending_without_receiving_produces_a_clue(self):
        events = [(t, 'fast', snapshot()) for t in range(0, 21, 4)]
        counts = [('private-guid', t, 0) for t in range(5)] + [('private-guid', 5, 10)]
        _, log, _ = self.replay(events, 21, counters=counts)
        self.assertEqual(log.count('仅作停流线索'), 1)
        self.assertIn('连续 12.0 秒有发送未见接收', log)
        self.assertIn('单向计数观测 16.0 秒，本次有接收', log)
        self.assertNotIn('private-guid', log)
        for counts in ([('a', 0, 0)] * 6, [('a', t, t) for t in range(6)],
                       [('a', t, 0) for t in (0, 1, 2, 0, 1, 2)],
                       [('a', t, 0) if t < 3 else ('b', t, 0) for t in range(6)],
                       [('a', t, 0) if t != 3 else None for t in range(6)]):
            with self.subTest(rows=counts):
                _, log, _ = self.replay(events, 21, counters=counts)
                self.assertNotIn('仅作停流线索', log)
        gap = [(t, 'fast', snapshot()) for t in (0, 4, 8, 16, 20, 24)]
        _, log, _ = self.replay(gap, 25, counters=[('a', t, 0) for t in range(6)])
        self.assertNotIn('仅作停流线索', log)

    def test_two_hours_of_default_observations_and_open_duration(self):
        ok = snapshot()
        events = [(t, 'fast', ok) for t in range(0, 7200, 4)]
        counts = [('a', max(0, t-7176), 0) for t in range(0, 7200, 4)]
        code, log, probes = self.replay(events, 7200, counters=counts)
        self.assertEqual((code, probes), (0, []))
        self.assertIn('本机 1800 次', log)
        self.assertIn('至最近读数连续 20.0 秒', log)
        self.assertNotIn('采样缺口', log)
        self.assertLess(len(log.splitlines()), 130)

    def test_worker_reuses_only_the_existing_read_only_sampler(self):
        events, stop = observer._Events(), threading.Event()
        with patch.object(observer.watch, 'start_worker') as worker:
            observer._local(events, stop)
            worker.assert_called_once_with(observer.watch.FAST, 'fast', events, stop, 4)
        self.assertEqual(observer.TAIPEI.utcoffset(None).total_seconds(), 8 * 3600)

    def test_default_never_probes_and_reports_independent_local_changes(self):
        ok = snapshot(nic=713823, first=812345)
        ok['unused'] = 'private-fixture'
        rows = [ok, snapshot(cores=()), snapshot(routes=()), dict(ok, routes=None),
                dict(ok, cards=ok['cards'][:1]), dict(ok, ownedCores=None)]
        code, log, probes = self.replay([(4*i, 'fast', row) for i, row in enumerate(rows)], 21)
        self.assertEqual((code, probes), (0, []))
        for expected in ('台北', '网卡 Up', '内核 未见', '路由 未见', '路由 未读到',
                         '网卡 未见', '内核 归属不明', '未联网'):
            self.assertIn(expected, log)
        for secret in ('713823', '812345', 'private-fixture'):
            self.assertNotIn(secret, log)

    def test_missing_local_samples_cannot_reuse_an_old_up_state(self):
        rows = [(0, 'fast', snapshot()), (7, 'https', False), (10, 'fast', snapshot()),
                (12, 'fast', {'samplingGap': True}), (16, 'fast', snapshot())]
        _, log, _ = self.replay(rows, 17, 7890)
        failure = next(line for line in log.splitlines() if 'HTTPS 探测失败' in line)
        self.assertIn('采样缺口', failure)
        self.assertNotIn('网卡 Up', failure)
        self.assertIn('4.0 秒', log)
        self.assertIn('尚未观察到探测恢复', log)

    def test_unknown_target_is_not_absence_or_a_unique_adapter(self):
        for marker in (None, 0, 'unknown'):
            for other in (False, True):
                with self.subTest(marker=marker, other=other), patch.object(observer, '_counters') as read:
                    data = snapshot()
                    candidate = dict(data['cards'][1], id=8, target=marker)
                    if not other:
                        data['cards'].pop()
                    data['cards'].append(candidate)
                    label, counters = observer._sample(data)
                    self.assertIn('目标网卡 未读到', label)
                    self.assertIn('物理网卡 有连接', label)
                    self.assertIn('路由 无法归属', label)
                    self.assertIsNone(counters)
                    read.assert_not_called()
        data = snapshot()
        data['cards'].append(dict(data['cards'][1], id=8, target=False))
        self.assertEqual(observer._links(data['cards']), (7, 'Up', '有连接'))

    def test_unreadable_tunnel_identity_breaks_the_one_way_streak(self):
        uncertain = snapshot()
        uncertain['cards'].append({'id': 8, 'kind': 'tun', 'state': 'Up'})
        rows = [snapshot(), snapshot(), uncertain, snapshot(), snapshot()]
        events = [(4*i, 'fast', item) for i, item in enumerate(rows)]
        counts = [('a', i, 0) for i in range(len(rows))]
        _, log, _ = self.replay(events, 17, counters=counts)
        self.assertNotIn('仅作停流线索', log)
        self.assertEqual(log.count('目标网卡 Up'), 2)
        self.assertIn('目标网卡 未读到', log)

    def test_proxy_and_physical_link_changes_show_even_with_steady_tunnel(self):
        up = dict(snapshot(), proxy='listening')
        missing = dict(up, proxy='missing')
        down = dict(missing, cards=[dict(up['cards'][0], state='Disconnected'), up['cards'][1]])
        unknown = dict(down, cards=[dict(up['cards'][0], state='sensitive'), up['cards'][1]],
                       proxy=['sensitive'])
        rows = [up, missing, down, unknown, dict(up, proxy='sensitive')]
        code, log, probes = self.replay([(4*i, 'fast', row) for i, row in enumerate(rows)], 19)
        self.assertEqual((code, probes), (0, []))
        self.assertEqual(log.count('目标网卡 Up'), 5)
        for label in ('系统代理 本机端口有监听', '系统代理 本机端口未见监听', '系统代理 未读到',
                      '物理网卡 有连接', '物理网卡 未见连接', '物理网卡 未读到'):
            self.assertIn(label, log)
        self.assertNotIn('sensitive', log)
        self.assertNotIn('仅作停流线索', log)

    def test_exit_failure_times_and_recovery_are_observations_only(self):
        events = [(t, 'fast', snapshot()) for t in range(0, 65, 4)]
        events.extend([(1, 'https', False), (31, 'https', False), (63, 'https', True)])
        code, log, probes = self.replay(events, 65, 7890)
        self.assertEqual((code, probes), (0, [0, 30, 60]))
        self.assertEqual(log.count('HTTPS 探测失败'), 2)
        self.assertIn('网卡 Up', next(line for line in log.splitlines() if 'HTTPS 探测失败' in line))
        self.assertIn('62.0 秒', log)
        self.assertIn('不能证明 TUN', log)
        self.assertNotIn('7890', log)
        self.assertRegex(log, r'\d{4}-\d\d-\d\d \d\d:\d\d:\d\d')

    def test_stalled_probe_does_not_block_local_updates_or_count_a_late_success(self):
        events = [(t, 'fast', snapshot(routes=() if t == 32 else ('v4',))) for t in range(0, 45, 4)]
        events.append((42, 'https', True))
        _, log, probes = self.replay(events, 45, 7890)
        self.assertEqual(probes[0], 0)
        self.assertTrue(all(t >= 42 for t in probes[1:]))
        self.assertIn('探测超时', log)
        self.assertIn('路由 未见', log)
        self.assertNotIn('HTTPS 探测成功', log)
        self.assertIn('尚未观察到探测恢复', log)

    def test_terminal_event_and_deadline_end_without_post_cutoff_observations(self):
        self.assertEqual(self.replay([(1, 'fast', None)], 120)[0], 2)
        _, log, _ = self.replay([(0, 'fast', snapshot()), (4, 'fast', snapshot(cores=()))], 4)
        self.assertNotIn('内核 未见', log)

    def test_blocked_console_keeps_pre_cutoff_evidence_without_starting_a_late_probe(self):
        for resume, terminal in [(16, True), (600, False)]:
            clock = SimpleNamespace(now=0)
            clock.monotonic = lambda: clock.now
            out = io.StringIO()

            def worker(*, target, args, **options):
                self.assertIs(target, observer._local)
                events, _ = args

                def publish():
                    for clock.now in (1, 5, 9, 13):
                        events.put(('fast', snapshot()))
                    if terminal:
                        clock.now = 16
                        events.put(('fast', None))
                    clock.now = resume

                def start():
                    if terminal:
                        publish()
                        return
                    # The first empty poll finished, but the console stalled
                    # before the consumer could handle the timeout.
                    def stalled_poll(timeout):
                        events.get = receive
                        publish()
                        raise queue.Empty
                    receive, events.get = events.get, stalled_poll

                return SimpleNamespace(start=start, join=lambda timeout: None)

            with self.subTest(resume=resume), patch.object(observer, 'time', clock), \
                    patch.object(observer, 'Thread', side_effect=worker), redirect_stdout(out), \
                    patch.object(observer, '_counters', side_effect=lambda i: (i, clock.now, 0)):
                self.assertEqual(observer.run(16, 7890), 0)
                self.assertIn('本机 4 次', out.getvalue())
                self.assertIn('连续 12.0 秒有发送未见接收', out.getvalue())
                self.assertNotIn('本机采样已中止', out.getvalue())

    def test_suspension_during_native_counter_read_invalidates_the_entire_pair(self):
        for elapsed in (observer.GAP_SECONDS, observer.GAP_SECONDS + .001, 600):
            clock = SimpleNamespace(now=0)
            clock.monotonic = lambda: clock.now
            events = observer._Events()

            def counters(index):
                clock.now += elapsed
                return index, 1, 1

            with self.subTest(elapsed=elapsed), patch.object(observer, 'time', clock), \
                    patch.object(observer, '_counters', side_effect=counters):
                events.put(('fast', snapshot()))
                when, kind, reading = events.get_nowait()
                self.assertEqual((when, kind), (elapsed, 'fast'))
                if elapsed > observer.GAP_SECONDS:
                    self.assertEqual(reading, 'gap')
                else:
                    self.assertIn('目标网卡 Up', reading[0])
                    self.assertEqual(reading[1], (7, 1, 1))

    def test_only_an_explicit_pair_of_arguments_enables_https(self):
        with patch.object(observer, 'sys', SimpleNamespace(platform='win32')), patch.object(observer, 'run', return_value=0) as run, \
                redirect_stderr(io.StringIO()), redirect_stdout(io.StringIO()):
            for args in (['--proxy-port', '7890'], ['--allow-https'], ['--minutes', '0'], ['--minutes', '9' * 5000],
                         ['--allow-https', '--proxy-port', '65536'], ['--allow-https', '--proxy-port', '0'],
                         ['--allow-https', '--proxy-port', 'other.host:443'], ['--allow', '--proxy-port', '7890']):
                with self.subTest(args=args), self.assertRaises(SystemExit):
                    observer.main(args)
            run.assert_not_called()
            observer.main([])
            run.assert_called_once_with(7200, None)
            observer.main(['--minutes', '5', '--allow-https', '--proxy-port', '7890'])
            run.assert_called_with(300, 7890)

    def test_probe_discards_addresses_and_exception_text_and_honors_stop(self):
        events = queue.Queue()
        stop = threading.Event()
        with patch.object(observer.guard, '_read_exit', side_effect=['private-address', OSError('private-detail')]) as read:
            for expected in (True, False):
                observer._probe(events, stop, 7890, float('inf'))
                self.assertEqual(events.get_nowait(), ('https', expected))
            stop.set()
            observer._probe(events, stop, 7890, float('inf'))
            self.assertEqual(read.call_count, 2)
            read.assert_called_with(7890)
            self.assertTrue(events.empty())


if __name__ == '__main__':
    unittest.main()
