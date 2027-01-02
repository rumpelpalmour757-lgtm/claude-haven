"""Recovery decisions on a fake clock. Everything here is simulated, no Windows and no network."""
import ctypes as C
import json
from pathlib import Path
import random
import tempfile
from threading import Event
import unittest
from unittest.mock import Mock, patch

import leak_guard
import network_recovery as nr
import windows_haven as wfp
from tun_diagnostics import Reading

BOTH = frozenset({'ipv4', 'ipv6'})


class World:
    """A computer with v2rayN. Faults are switched on from outside, a reload may clear them."""

    def __init__(self, mode='recover', fixed_by=('reload',), rules=False):
        self.now = 0.0
        self.fault = None
        self.fixed_by, self.rules = fixed_by, rules
        self.sent = self.received = 0
        self.key = 1
        self.families = BOTH
        self.chatter, self.flow = 2000, 0
        self.reloads, self.flushes, self.probes = [], [], []
        self.false_cuts = 0
        self.answer = 'requested'
        self.blip = lambda: False
        self.journal = {}
        self.recovery = nr.Recovery(mode, probe=self.probe, guard=lambda: self.rules, flush=self.flush,
                                    reload=self.reload, wall=lambda: self.now,
                                    journal=lambda o: self.journal.__setitem__(o['start'], dict(o)))

    def probe(self):
        self.probes.append(self.now)
        if self.fault in ('dns', 'guard'):
            return 'dns'
        return 'connect' if self.fault in ('stuck', 'line') or self.blip() else 'ok'

    def flush(self):
        self.flushes.append(self.now)
        if 'flush' in self.fixed_by:
            self.fault = None
        return True

    def reload(self, pid, own):
        self.reloads.append(self.now)
        if self.answer == 'requested':
            self.false_cuts += self.fault is None
            if 'reload' in self.fixed_by:
                self.fault = None
                self.families = BOTH
        return self.answer

    def tick(self, seconds=10):
        self.now += seconds
        self.sent += self.chatter
        self.received += self.flow
        families = self.families
        if self.fault in ('core', 'tunnel', 'route', 'proxy', 'uplink', 'client', 'multiple', 'unknown'):
            row = Reading(self.fault)
            families = frozenset()
        else:
            row = Reading('ready', self.key, self.sent, self.received, 5 if self.fault == 'line' else 0)
        self.recovery.step(self.now, row, families, 42, False)

    def run(self, seconds, fault=...):
        if fault is not ...:
            self.fault = fault
        end = self.now + seconds
        while self.now < end:
            self.tick()
        return self

    @property
    def outages(self):
        return [self.journal[k] for k in sorted(self.journal)]


class RecoveryTests(unittest.TestCase):
    def assertOutage(self, world, **want):
        self.assertEqual(len(world.outages), 1, world.outages)
        self.assertEqual({k: world.outages[0][k] for k in want}, want)

    def test_every_lasting_local_fault_is_recovered_once(self):
        # On main none of stuck, proxy and a lost IPv4 route led to any action.
        for fault, cause in (('stuck', 'stuck'), ('dns', 'dns'), ('proxy', 'proxy'), ('core', 'core'),
                             ('tunnel', 'tunnel'), ('route', 'route')):
            with self.subTest(fault=fault):
                world = World().run(60).run(300, fault)
                self.assertEqual(len(world.reloads), 1)
                self.assertOutage(world, cause=cause, action='reload', result='recovered')
                self.assertLess(world.outages[0]['seconds'], 60)
                self.assertEqual(world.recovery.state, 'ok')

    def test_lost_ipv4_is_an_outage_but_ipv6_coming_and_going_is_not(self):
        world = World().run(60)
        world.families = frozenset({'ipv6'})
        world.run(120)
        self.assertOutage(world, cause='route', action='reload', result='recovered')
        world = World().run(60)
        for _ in range(50):
            world.families = frozenset({'ipv4'}) if world.families == BOTH else BOTH
            world.key += 1
            world.run(20)
        self.assertEqual((world.reloads, world.outages), ([], []))

    def test_one_failed_connection_test_changes_nothing(self):
        world = World().run(60)
        fails = iter([True, False] * 500)
        world.blip = lambda: next(fails)
        world.run(3000)
        self.assertEqual((world.reloads, world.outages), ([], []))

    def test_cleared_name_cache_is_enough_when_it_helps(self):
        world = World(fixed_by=('flush',)).run(60).run(200, 'dns')
        self.assertEqual(world.reloads, [])
        self.assertOutage(world, cause='dns', action='flush', result='recovered')

    def test_own_firewall_rules_are_named_and_neither_lifted_nor_answered_with_a_restart(self):
        world = World(rules=True).run(60).run(3600, 'guard')
        self.assertEqual(world.reloads, [])
        self.assertOutage(world, cause='guard', action='rules', result='ongoing')
        world.run(60, None)
        self.assertOutage(world, cause='guard', result='self')

    def test_watch_mode_only_records(self):
        world = World(mode='watch').run(60).run(600, 'stuck').run(60, None)
        self.assertEqual((world.reloads, world.flushes), ([], []))
        self.assertOutage(world, cause='stuck', action='none', result='self')

    def test_a_dead_line_gets_time_and_working_traffic_is_not_cut_early(self):
        for fault, flow in (('line', 0), ('stuck', 50_000), ('line', 50_000)):
            with self.subTest(fault=fault, flow=flow):
                world = World().run(60)
                world.flow = flow
                world.run(170, fault)
                self.assertEqual(world.reloads, [])
                world.run(60, None)
                self.assertOutage(world, cause=fault, action='none', result='self')

    def test_failing_attempts_back_off_up_to_an_hour(self):
        world = World(fixed_by=()).run(60).run(86400, 'stuck')
        gaps = [round(b - a) for a, b in zip(world.reloads, world.reloads[1:])]
        self.assertEqual(gaps[:5], [300, 600, 1200, 2400, 3600])
        self.assertLessEqual(len(world.reloads), 30)
        self.assertEqual(len(world.outages), 1)

    def test_quick_repeat_does_not_restart_again_and_calm_forgets(self):
        world = World().run(60).run(100, 'stuck').run(60, 'stuck')
        self.assertEqual(len(world.reloads), 1)
        world.run(3000, None).run(100, 'stuck')
        self.assertEqual(len(world.reloads), 2)
        self.assertEqual(world.recovery.tries, 1)

    def test_no_time_limit(self):
        # The older option ends after two hours or two attempts.
        world = World().run(60)
        for _ in range(40):
            world.run(6 * 3600, None).run(200, 'stuck')
        self.assertEqual(len(world.reloads), 40)
        self.assertTrue(all(o['result'] == 'recovered' for o in world.outages))

    def test_sleep_is_not_an_outage(self):
        world = World().run(600)
        for _ in range(20):
            world.tick(8 * 3600)
            world.run(10, 'uplink').run(600, None)
        self.assertEqual((world.reloads, world.outages), ([], []))
        # A short blip on each side of a night asleep is not one long fault.
        world.run(10, 'stuck').tick(8 * 3600)
        world.run(10).run(60, None)
        self.assertEqual((world.reloads, world.outages), ([], []))

    def test_wifi_off_is_named_and_left_alone(self):
        world = World().run(60).run(1800, 'uplink').run(60, None)
        self.assertEqual(world.reloads, [])
        self.assertOutage(world, cause='offline', result='self')

    def test_switched_off_tunnel_is_respected(self):
        world = World()
        world.answer = 'toggle'
        world.run(60).run(7200, 'tunnel')
        self.assertEqual(len(world.reloads), 1)
        self.assertOutage(world, result='user')
        world.run(3600, 'client')
        self.assertEqual(world.recovery.state, 'paused')
        world.run(120, None)
        self.assertEqual(world.recovery.state, 'ok')

    def test_hidden_window_asks_for_a_hand(self):
        world = World()
        world.answer = 'hidden'
        world.run(60).run(600, 'stuck')
        self.assertOutage(world, action='manual', result='ongoing')

    def test_unreadable_state_is_not_a_fault(self):
        world = World().run(60).run(3600, 'unknown')
        self.assertEqual((world.reloads, world.outages), ([], []))

    def test_idle_computer_is_not_probed(self):
        world = World().run(120)
        world.chatter = 0
        count = len(world.probes)
        world.run(3600)
        self.assertEqual(len(world.probes), count)
        world.chatter = 2000
        world.run(3600)
        self.assertLessEqual(len(world.probes) - count, 61)

    def test_three_days_of_mixed_trouble_without_one_false_restart(self):
        self.assertEqual(replay(3, 7)['false'], 0)


def replay(days, seed):
    """Random faults, single lost tests, network changes, sleeps and idle hours."""
    pick = random.Random(seed)
    world = World()
    world.blip = lambda: pick.random() < .02
    injected = 0
    world.run(60)
    while world.now < days * 86400:
        world.chatter = pick.choice((0, 2000, 2000))
        world.flow = pick.choice((0, 500, 400_000))
        world.run(pick.randrange(600, 10800), None)
        event = pick.randrange(6)
        if event == 0:
            world.tick(pick.randrange(600, 30000))
        elif event == 1:
            world.key += 1
        elif event == 2:
            for _ in range(8):
                world.families = frozenset({'ipv4'}) if world.families == BOTH else BOTH
                world.key += 1
                world.tick()
            world.families = BOTH
        elif event == 3:
            world.run(10, pick.choice(('stuck', 'dns', 'tunnel')))
        else:
            injected += 1
            world.chatter, world.flow = 2000, 0
            world.run(400, pick.choice(('stuck', 'dns', 'core', 'tunnel', 'route', 'proxy')))
    world.run(600, None)
    return dict(injected=injected, outages=len(world.outages), reloads=len(world.reloads), false=world.false_cuts,
                recovered=sum(o['result'] == 'recovered' for o in world.outages),
                worst=max(o['seconds'] for o in world.outages), steps=int(world.now / 10))


class FilesTests(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.files = nr.Files(Path(folder.name))

    def test_status_says_off_stopped_or_the_current_state(self):
        off = dict(mode='off', protect='off', state='off', cause=None, leak='off', checks={})
        self.assertEqual(nr.status(self.files), off)
        self.files.write('settings.json', {'mode': 'recover'})
        self.assertEqual(nr.status(self.files)['state'], 'stopped')
        with patch.object(nr.time, 'time', lambda: 1000):
            self.files.write('state.json', dict(state='down', cause='dns', time=990, checks={'ipv6': True, 'x': 1}))
            self.assertEqual(nr.status(self.files),
                             {**off, 'mode': 'recover', 'state': 'down', 'cause': 'dns', 'checks': {'ipv6': True}})
        with patch.object(nr.time, 'time', lambda: 2000):
            self.assertEqual(nr.status(self.files)['state'], 'stopped')

    def test_history_is_bounded_updates_in_place_and_holds_five_plain_fields(self):
        for i in range(250):
            row = dict(start=i, cause='dns', action='none', seconds=1, result='ongoing')
            self.files.journal(row)
            self.files.journal({**row, 'action': 'reload', 'seconds': 30, 'result': 'recovered'})
        rows = nr.history(self.files)
        self.assertEqual((len(rows), rows[0]['start'], rows[0]['result']), (200, 249, 'recovered'))
        self.assertEqual(set(rows[0]), {'start', 'cause', 'action', 'seconds', 'result'})

    def test_damaged_files_read_as_empty(self):
        for name in ('history.json', 'settings.json', 'state.json'):
            (self.files.folder / name).write_bytes(b'{[')
        self.assertEqual((nr.history(self.files), nr.status(self.files)['mode']), ([], 'off'))

    def test_loop_survives_a_failing_step_and_stops_on_request(self):
        self.files.write('settings.json', {'mode': 'watch'})
        self.files.journal(dict(start=1, cause='dns', action='none', seconds=1, result='ongoing'))
        calls = []

        def produce(inbox, stop):
            for _ in range(3):
                super(nr.Inbox, inbox).put((nr.time.monotonic(), Reading('ready'), BOTH, 1, False, (), False))
                stop.wait(.05)
            (self.files.folder / 'stop').write_bytes(b'stop')

        def step(*_):
            calls.append(1)
            raise RuntimeError
        with patch.object(nr, '_produce', produce), patch.object(nr.Recovery, 'step', step):
            self.assertEqual(nr.run(self.files, Event()), 0)
        self.assertGreaterEqual(len(calls), 1)
        self.assertEqual(json.loads((self.files.folder / 'state.json').read_bytes())['state'], 'waiting')
        self.assertEqual(nr.history(self.files)[0]['result'], 'unknown')


class FakeGuard:
    def __init__(self):
        self.log, self.now, self.answers = [], 'off', {}

    def normal(self, cores):
        self.log.append(('normal', cores))
        held = Mock()
        held.close = lambda: self.log.append('released')
        return held

    def strict(self, cores, gate):
        self.log.append(('strict', cores, gate))
        self.now = 'closed' if gate else 'strict'

    def state(self):
        return self.now

    def checks(self):
        return self.answers

    def open_gate(self):
        self.now = 'open'


class ProtectionTests(unittest.TestCase):
    def setUp(self):
        self.guard = FakeGuard()

    def level(self, name):
        return nr.Protection(name, self.guard)

    def test_normal_lives_exactly_as_long_as_the_tunnel(self):
        shield = self.level('normal')
        for reason in ('tunnel', 'ready', 'ready', 'gap', 'unknown', 'counters', 'proxy'):
            shield.step(reason, ('core',) if reason == 'ready' else (), False)
        self.assertEqual(self.guard.log, [('normal', ('core',))])
        for reason in ('client', 'core', 'tunnel', 'route', 'multiple', 'uplink'):
            with self.subTest(reason=reason):
                shield.step('ready', ('core',), False)
                shield.step(reason, (), False)
                self.assertEqual(self.guard.log[-1], 'released')

    def test_cage_is_never_cut_by_normal_protection(self):
        shield = self.level('normal')
        shield.step('ready', ('core',), False)
        shield.step('ready', ('core',), True)
        shield.step('ready', ('core',), True)
        self.assertEqual(self.guard.log, [('normal', ('core',)), 'released'])

    def test_strict_waits_for_a_working_tunnel_and_follows_a_new_core(self):
        shield = self.level('strict')
        for reason in ('client', 'core', 'tunnel'):
            shield.step(reason, (), False)
        self.assertEqual(self.guard.log, [])  # Switching it on must not cut a computer without a tunnel.
        for cores in (('a',), ('a',), ('b',)):
            shield.step('ready', cores, False)
        shield.step('tunnel', (), False)
        self.assertEqual(self.guard.log, [('strict', ('a',), False), ('strict', ('b',), False)])

    def test_gate_opens_after_all_checks_and_a_later_failed_check_does_not_close_it(self):
        shield = self.level('gate')
        self.guard.answers = {'traffic': True, 'lookups': False}
        shield.step('ready', ('a',), False)
        self.assertEqual((self.guard.now, shield.checks['lookups']), ('closed', False))
        self.guard.answers = {'traffic': True, 'lookups': True}
        shield.step('ready', ('a',), False)
        self.assertEqual(self.guard.now, 'open')
        self.guard.answers = {'traffic': False, 'lookups': False}
        for _ in range(20):
            shield.step('ready', ('a',), False)
        self.assertEqual(self.guard.now, 'open')

    def test_off_touches_nothing(self):
        self.level('off').step('ready', ('a',), False)
        self.assertEqual(self.guard.log, [])


class FilterPlanTests(unittest.TestCase):
    """Walk the real plan the way Windows does: in one layer the heaviest matching rule decides."""

    def decide(self, family, *, app=b'browser', kind=6, loopback=False, protocol=6, port=443, lan=None, plan=None):
        rows = plan or leak_guard.rules([b'core'])
        for name, _, permit, _, terms in sorted(rows, key=lambda r: -r[3]):
            if not name.startswith(family):
                continue
            fields = {}
            for term in terms:
                fields.setdefault(bytes(term.key), []).append(term.value)
            key = lambda text: bytes(wfp._Guid(text))  # noqa: E731
            hit = True
            for field, values in fields.items():
                if field == key(leak_guard.FLAGS):
                    hit &= loopback
                elif field == key(leak_guard.INTERFACE_TYPE):
                    hit &= kind in [v.payload.u32 for v in values]
                elif field == key(wfp.PROTOCOL):
                    hit &= protocol in [v.payload.u8 for v in values]
                elif field == key(wfp.REMOTE_PORT):
                    hit &= port in [v.payload.u16 for v in values]
                elif field == key(leak_guard.APP):
                    blob = values[0].payload.descriptor.contents
                    hit &= app == C.string_at(blob.data, blob.size)
                elif field == key(wfp.ADDRESS):
                    hit &= lan is not None and name.endswith(lan)
                else:
                    self.fail(name)
            if hit:
                return permit
        return True  # No filter of ours matches.

    def test_programs_cannot_use_a_physical_adapter_but_the_core_and_the_tunnel_can(self):
        for family in ('v4', 'v6'):
            for kind in (6, 71, 243, 244):
                with self.subTest(family=family, kind=kind):
                    self.assertFalse(self.decide(family, kind=kind))
                    self.assertFalse(self.decide(family, kind=kind, protocol=17, port=3478))  # STUN, so WebRTC.
                    self.assertTrue(self.decide(family, kind=kind, app=b'core'))
                    self.assertTrue(self.decide(family, kind=kind, app=b'core', protocol=17, port=53))
            self.assertTrue(self.decide(family, kind=53))
            self.assertTrue(self.decide(family, kind=53, protocol=17, port=53))
            self.assertTrue(self.decide(family, kind=24, loopback=True))

    def test_router_lookups_are_refused_while_printers_and_the_address_lease_work(self):
        self.assertFalse(self.decide('v4', protocol=17, port=53, lan='192.168.0.0'))
        self.assertFalse(self.decide('v6', protocol=17, port=53, lan='fe80::'))
        self.assertTrue(self.decide('v4', port=9100, lan='192.168.0.0'))
        self.assertTrue(self.decide('v4', protocol=17, port=67))
        self.assertTrue(self.decide('v6', protocol=17, port=547))

    def test_closed_gate_lets_only_the_core_and_our_own_check_out(self):
        plan = leak_guard.gate_rules([b'core'], b'check')
        for family in ('v4', 'v6'):
            self.assertFalse(self.decide(family, kind=53, plan=plan))
            self.assertTrue(self.decide(family, kind=53, app=b'check', plan=plan))
            self.assertTrue(self.decide(family, app=b'core', plan=plan))
            self.assertTrue(self.decide(family, kind=53, plan=plan + leak_guard._opened()))

    def test_names_are_unique_and_fixed_so_release_finds_every_filter(self):
        names = [r[0] for r in leak_guard.rules([b'x'] * 16)]
        self.assertEqual(len(names), len(set(names)))
        self.assertLessEqual({r[0] for r in leak_guard.rules([b'x'] * 3)}, set(names))

    def test_switching_cores_inside_one_client_is_allowed_for(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder) / 'bin'
            for name in ('xray/xray.exe', 'sing_box/sing-box.exe', 'mihomo/mihomo.exe', 'other/tool.exe'):
                (root / name).parent.mkdir(parents=True)
                (root / name).touch()
            found = [p.name for p in leak_guard.core_files([root / 'xray/xray.exe'])]
        self.assertEqual(sorted(found), ['mihomo.exe', 'sing-box.exe', 'xray.exe'])


class OwnTunnelTests(unittest.TestCase):
    def data(self, own=True):
        return dict(cards=[dict(id=5, kind='tun', state='Up', target=True, own=own)], ownedCores=[11],
                    sessionCores=[11, 12], apps=[dict(name='v2rayn', id=10), dict(name='xray', id=11),
                                                 dict(name='sing-box', id=12)])

    def test_workbench_core_is_set_aside_only_with_its_own_adapter(self):
        data, own = nr.own_tunnel(self.data())
        self.assertTrue(own)
        self.assertEqual((data['sessionCores'], [a['id'] for a in data['apps']]), ([11], [10, 11]))
        data, own = nr.own_tunnel(self.data(own=False))
        self.assertFalse(own)
        self.assertEqual(data['sessionCores'], [11, 12])
        self.assertEqual(nr.own_tunnel({'samplingGap': True}), ({'samplingGap': True}, False))


if __name__ == '__main__':
    import sys
    print(replay(int(sys.argv[1]), 1)) if len(sys.argv) > 1 else unittest.main()
