"""Offline, deliberately synthetic. Never inspect the test machine."""
from contextlib import redirect_stdout, redirect_stderr
import io
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from test_recovery_properties import snapshot
import tun_diagnostics as diag


def point(n, rx=0, pending=3, key='private-network'):
    return diag.Reading('ready', key, n, rx, pending)


class DiagnosisTests(unittest.TestCase):
    def replay(self, rows):
        report = diag.History(0)
        for n, row in enumerate(rows):
            report.add(n * 4, row)
        return report

    def test_only_overlapping_repeated_evidence_counts(self):
        report = self.replay([point(n) for n in range(9)])
        self.assertEqual(report.episodes['stall'], 1)
        self.assertEqual(report.comparable, 32)
        self.assertIn('疑似假在线', report.render(32))
        self.assertNotIn('private-network', report.render(32))
        self.assertEqual(self.replay([point(n, n) for n in range(6)]).state, 'partial')
        self.assertEqual(self.replay([point(0) for _ in range(6)]).state, 'pending')
        self.assertEqual(self.replay([point(0, pending=0)] * 6).state, 'quiet')
        for pending in (None, 0, 2):
            report = self.replay([point(n, pending=pending) for n in range(5)])
            self.assertEqual(report.state, 'oneway')
            self.assertEqual(report.episodes['stall'], 0)
        once = self.replay([point(n, pending=3 if n == 3 else 0) for n in range(4)])
        self.assertEqual(once.state, 'oneway')

    def test_gaps_resets_and_unknowns_interrupt_all_streaks(self):
        for change in (diag.Reading('gap'), diag.Reading('multiple'), diag.Reading('unknown'),
                       point(3, key='another'), point(0)):
            history = self.replay([point(0), point(1), point(2), change, point(4), point(5)])
            self.assertEqual(history.episodes['stall'], 0)
        history = self.replay([point(n) for n in range(3)])
        history.add(320, point(3))
        self.assertEqual(history.comparable, 8)
        self.assertEqual(history.episodes['gap'], 1)
        self.assertEqual(history.episodes['stall'], 0)
        history.add(324, point(4))
        self.assertEqual(history.comparable, 12)
        self.assertIn('312.0', history.render(324))

    def test_short_lived_pending_and_receive_bursts_are_not_partial(self):
        report = self.replay([point(0), point(1), point(2), point(3, 1)])
        self.assertEqual(report.episodes['stall'], 0)
        self.assertEqual(report.episodes['partial'], 0)
        report = self.replay([point(n, n, 3 if n != 2 else None) for n in range(5)])
        self.assertEqual(report.episodes['partial'], 0)

    def test_full_three_day_replay_is_bounded_and_redacted(self):
        history = diag.History(0)
        for n in range(64800):
            history.add(4*n, point(n, pending=0) if n % 12 else diag.Reading('core'))
        self.assertEqual(history.episodes['core'], 5400)
        self.assertLessEqual(len(history.timeline), 120)
        text = history.render(72*3600)
        self.assertNotIn('private-network', text)
        self.assertIn('64800', text)
        self.assertIn('5400', text)

    def test_ambiguous_or_missing_evidence_never_reads_owned_tcp(self):
        data = snapshot()
        other = dict(data, cards=data['cards'] + [dict(id=15, kind='tun', target=False, state='Up')])
        rows = [(other, 'multiple'), (dict(data, ownedCores=None), 'ownerUnknown'),
                (dict(data, sessionApps=[2, 3]), 'client'), (snapshot(cores=()), 'core'),
                (snapshot(routes=()), 'route'), (dict(data, routes=None), 'unknown'),
                (dict(data, proxy='missing'), 'proxy'), (dict(data, cards=[]), 'uplink'),
                (dict(data, samplingGap=True), 'gap'), (dict(data, ownedCores=[82, 82]), 'ownerUnknown')]
        del data['ownedCores']
        rows.append((data, 'ownerUnknown'))
        with patch.object(diag, 'pending_connections') as read:
            for row, state in rows:
                self.assertEqual(diag.capture(row).reason, state)
            read.assert_not_called()

    def test_other_process_is_excluded_and_path_or_owner_change_breaks_continuity(self):
        base = snapshot()
        base['apps'].append(dict(id=8901234, name='mihomo'))
        base['sessionCores'].append(8901234)
        with patch.object(diag, '_uplinks', return_value=('private-link',)) as link, \
                patch.object(diag.obs, '_counters', return_value=('private-nic', 0, 0)), \
                patch.object(diag, 'pending_connections', return_value=4) as read:
            first = diag.capture(base)
            read.assert_called_once_with((82,))
            self.assertEqual(first.reason, 'ready')
            changed = [diag.capture(snapshot(first=93)), diag.capture(snapshot(routes=('v4',)))]
            link.return_value = ('changed',)
            changed.append(diag.capture(base))
            for row in changed:
                self.assertNotEqual(first.key, row.key)
            link.side_effect = OSError('private-device')
            self.assertEqual(diag.capture(base).reason, 'unknown')

    def test_summary_is_local_exclusive_and_safe_to_share_after_review(self):
        report = self.replay([point(0), point(1)])
        with tempfile.TemporaryDirectory() as tmp:
            where = Path(tmp)
            text = report.render(8)
            self.assertTrue(diag.save_report(where, report.wall, text))
            self.assertFalse(diag.save_report(where, report.wall, 'replacement'))
            output, = where.iterdir()
            self.assertTrue(output.match('TUN-report-*.txt'))
            self.assertEqual(output.read_text(encoding='utf-8-sig'), text)

    def test_explicit_long_launcher_keeps_controls_separate(self):
        launch = Path(__file__).with_name('Start-TUN-72h.cmd').read_text(encoding='utf-8').lower()
        self.assertEqual(launch.count('"%~dp0tun_diagnostics.py" --minutes 4320 --save-report'), 2)
        for marker in ('--allow-https', 'recovery', '%*', 'bypass'):
            self.assertNotIn(marker, launch)
        with redirect_stderr(io.StringIO()), patch.object(diag, 'run') as run:
            for args in (['--minutes', '0'], ['--minutes', '4321'], ['--allow-https'], ['--save']):
                with self.assertRaises(SystemExit):
                    diag.main(args)
            run.assert_not_called()

    def test_slow_read_and_full_queue_break_the_streak(self):
        inbox = diag.Inbox()
        with patch.object(diag, 'capture', return_value=point(1)), \
                patch.object(diag.time, 'monotonic', side_effect=[0, 20]):
            inbox.put(('fast', snapshot()))
        self.assertEqual(inbox.get_nowait()[1].reason, 'gap')
        with patch.object(diag, 'capture', return_value=point(1)):
            for _ in range(inbox.maxsize + 1):
                inbox.put(('fast', snapshot()))
            inbox.put(('fast', None))
            self.assertIsNotNone(inbox.stopped_at)
            while not inbox.empty():
                inbox.get_nowait()
            inbox.put(('fast', snapshot()))
            self.assertEqual(inbox.get_nowait()[1].reason, 'gap')

    def test_short_or_unreadable_coverage_is_explicit(self):
        history = self.replay([point(1), point(2)])
        self.assertTrue(history.insufficient(72*3600))
        history = self.replay([point(i, pending=None) for i in range(6)])
        self.assertTrue(history.insufficient(20))
        history = self.replay([point(i, pending=0) for i in range(6)])
        self.assertFalse(history.insufficient(20))

    def test_active_physical_network_changes_are_opaque(self):
        data = snapshot()
        row = diag.obs.interfaces._InterfaceRow(index=1, luid=1, oper_status=1)
        row.guid[0] = 1
        with patch.object(diag.obs.interfaces, '_entry_reader'), \
                patch.object(diag.obs.interfaces, 'interface_row', return_value=row), \
                patch.object(diag.obs, '_counters', return_value=('private-nic', 123, 0)), \
                patch.object(diag, 'pending_connections', return_value=0):
            a = diag.capture(data)
            row.network_guid[0] = 15
            b = diag.capture(data)
            self.assertEqual(a.reason, 'ready')
            self.assertNotEqual(a.key, b.key)
            self.assertNotIn('private-nic', repr(a))
            row.oper_status = 2
            self.assertEqual(diag.capture(data).reason, 'unknown')

    def test_deadline_and_interrupted_worker_cannot_claim_a_full_session(self):
        for rows, status, phrase in (
                ([(1, point(0)), (5, point(1)), (9, point(2)), (13, point(3))], 2, '有效数据不足'),
                ([(1, point(0)), (5, None)], 2, '采样中止'),
                ([(1, point(0)), KeyboardInterrupt()], 130, '手动结束')):
            out = io.StringIO()
            with patch.object(diag, 'Thread') as thread, \
                    patch.object(diag, 'Inbox') as inbox, \
                    patch.object(diag, 'save_report') as save, \
                    patch.object(diag.obs.guard, '_read_exit') as probe, \
                    patch.object(diag.inventory, 'request_reload') as reload, \
                    patch.object(diag.time, 'monotonic', side_effect=[0, 0, 0, 0, 0, 13]), redirect_stdout(out):
                inbox.return_value.stopped_at = None
                inbox.return_value.get.side_effect = rows
                self.assertEqual(diag.run(13, False), status)
                self.assertIn(phrase, out.getvalue())
                self.assertIn('疑似假在线 0 段', out.getvalue())
                self.assertIs(thread.call_args.kwargs['target'], diag.obs._local)
                self.assertTrue(thread.call_args.kwargs['args'][1].is_set())
                save.assert_not_called()
                probe.assert_not_called()
                reload.assert_not_called()
