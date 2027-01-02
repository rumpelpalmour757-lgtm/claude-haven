"""Optional background recovery for the whole computer. Off until the user turns it on.

One loop watches the tunnel, asks "can an ordinary program get out?" when something
looks wrong, and only then takes the smallest step that can help. It never opens a
direct way out, never touches firewall rules and never changes lines or routing.
See docs/NETWORK-RECOVERY.md for the states, the history and the commands.
"""
import json
import os
from pathlib import Path
import queue
import sys
import tempfile
from threading import Event, Thread
import time

import net_probe
import tun_diagnostics as diag
import v2rayn_recovery as v2rayn

CAUSES = {
    'offline': '电脑没连上 Wi-Fi 或网线',
    'core': '代理内核停了',
    'tunnel': '虚拟网卡掉了',
    'route': '流量没有走虚拟网卡',
    'proxy': '系统代理指向的本机端口没有在工作',
    'guard': '环境包的断网规则把代理自己也拦住了',
    'dns': '域名解析不出来',
    'line': '线路或节点没有回应',
    'stuck': '虚拟网卡显示在线，但没有数据回来',
}
ACTIONS = {
    'none': '只记录，没有操作',
    'flush': '清除了域名缓存',
    'reload': '请 v2rayN 重启了一次服务',
    'manual': '没能操作 v2rayN，需要你点一次「重启服务」',
    'rules': '没有操作，规则要由你来改',
}
RESULTS = {
    'ongoing': '还没恢复',
    'recovered': '操作后恢复',
    'self': '自己恢复',
    'user': '虚拟网卡被关掉，或 v2rayN 退出了',
    'unknown': '中途睡眠或中断，没看到结果',
}
STATES = {
    'off': '没有开启', 'stopped': '已开启，但没有在运行', 'waiting': '等待第一次正常',
    'ok': '正常', 'checking': '发现异常，正在确认', 'down': '已断流', 'paused': '暂停判断',
}
MODES = ('watch', 'recover')  # Record only, or also act.

SAMPLE = 10          # Seconds between local readings.
GAP = 60             # A longer silence means sleep or a stalled computer.
CONFIRM = 20         # A fault must last this long, over at least three readings.
FLOWING = 20_000     # Bytes in one interval. Something works, so there is no hurry to act.
PROBE_EVERY = 60     # At most one connection test a minute while nothing looks wrong.
COOLDOWN = 300       # After one attempt. Doubles up to an hour while attempts keep failing.
CALM = 1800          # Healthy for this long forgets earlier failed attempts.


class Recovery:
    """Decide from readings. Every effect is passed in, so a test can replay a month."""

    def __init__(self, mode, *, probe, guard, flush, reload, journal, wall=time.time):
        self.mode, self.probe, self.guard, self.flush = mode, probe, guard, flush
        self.reload, self.journal, self.wall = reload, journal, wall
        self.state, self.cause = 'waiting', None
        self.last = self.previous = self.bad_since = self.healthy_since = self.outage = None
        self.armed = self.flowing = False
        self.families = frozenset()
        self.bad = self.tries = self.seen = 0
        self.next_probe = self.next_try = 0

    def step(self, now, row, families=frozenset(), pid=None, own=False):
        if self.last is not None and not 0 <= now - self.last <= GAP:
            # Readings from before a sleep prove nothing, and Wi-Fi needs a moment after waking.
            self._close(now, 'unknown')
            self.previous = self.bad_since = self.healthy_since = None
            self.bad, self.next_probe = 0, now + 15
        self.last = now
        verdict = self._judge(now, row, families)
        if verdict == 'ok':
            self._healthy(now, families)
        elif verdict:
            self._fault(now, verdict, row, pid, own)

    def _judge(self, now, row, families):
        """'ok', a cause, or None when this reading proves nothing either way."""
        if row.reason in ('client', 'multiple'):
            # The user closed v2rayN or runs another tunnel. Not ours to judge.
            self._close(now, 'user' if row.reason == 'client' else 'unknown')
            self.state, self.cause, self.armed = 'paused', None, False
            self.bad, self.bad_since, self.seen = 0, None, 0
            return None
        if row.reason == 'uplink':
            return 'offline'
        if row.reason in ('core', 'tunnel', 'route', 'proxy'):
            return row.reason
        if row.reason != 'ready':
            return None
        old, self.previous = self.previous, row
        if 'ipv4' in self.families and 'ipv4' not in families:
            return 'route'  # IPv6 alone is not enough. Losing only IPv6 is not an outage.
        same = old is not None and old.key == row.key and row.sent >= old.sent and row.received >= old.received
        self.flowing = same and row.received - old.received >= FLOWING
        self.seen += 1
        self.armed = self.armed or self.seen >= 3  # The tunnel is up, so the user wants it to work.
        if not (self.bad or self.outage):
            if now < self.next_probe:
                return 'ok' if self.flowing else None
            # Ask only when somebody is sending, or right after the network changed.
            if same and row.sent == old.sent:
                return None
        result = self.probe()
        self.next_probe = now + PROBE_EVERY
        if result == 'ok':
            return 'ok'
        if (row.pending or 0) >= diag.PENDING_MIN:
            return 'line'
        return 'dns' if result == 'dns' else 'stuck'

    def _healthy(self, now, families):
        if self.outage:
            self._close(now, 'recovered' if self.outage['action'] in ('flush', 'reload') else 'self')
        self.bad, self.bad_since = 0, None
        self.armed, self.state, self.cause = True, 'ok', None
        self.families = families or self.families
        if self.healthy_since is None:
            self.healthy_since = now
        elif now - self.healthy_since >= CALM:
            self.tries = self.next_try = 0

    def _fault(self, now, cause, row, pid, own):
        if not self.armed:
            self.state, self.cause = 'waiting', cause
            return
        self.healthy_since = None
        self.bad += 1
        if self.bad_since is None:
            self.bad_since = now
        lasted = now - self.bad_since
        if not self.outage and (self.bad < 3 or lasted < CONFIRM):
            self.state, self.cause = 'checking', cause
            return
        if not self.outage:
            self.outage = dict(start=int(self.wall() - lasted), cause=cause, action='none', seconds=0, result='ongoing')
        elif self.outage['cause'] == 'offline' or self.outage['action'] == 'none':
            self.outage['cause'] = cause
        self.state, self.cause = 'down', self.outage['cause']
        self.outage['seconds'] = int(lasted)
        self.journal(self.outage)
        # A dead line is rarely fixed by a restart, and a restart would cut what still flows.
        patience = 180 if cause == 'line' or self.flowing else CONFIRM
        if self.mode == 'recover' and cause != 'offline' and lasted >= patience and now >= self.next_try:
            self._act(now, cause, row, pid, own)
            self.cause = self.outage['cause'] if self.outage else None
            if self.outage:
                self.journal(self.outage)

    def _act(self, now, cause, row, pid, own):
        if cause in ('dns', 'stuck', 'line') and not row.pending and self.guard():
            # The core does not even try to connect, and our own old rules are on. A restart
            # would only lose the cached node address. Say what to change instead.
            self.outage.update(cause='guard', action='rules')
            self.next_try = now + COOLDOWN
            return
        if cause == 'dns' and self.flush() and self.probe() == 'ok':
            self.outage['action'] = 'flush'
            return  # The next reading confirms it.
        sent = self.reload(pid, own)
        if sent == 'toggle':
            self._close(now, 'user')
            self.armed, self.state, self.cause = False, 'paused', None
            self.bad, self.bad_since, self.seen = 0, None, 0
        elif sent in ('requested', 'hidden', 'owner', 'unsupported', 'unavailable'):
            self.outage['action'] = 'reload' if sent == 'requested' else 'manual'
            self.next_try = now + min(3600, COOLDOWN * 2 ** min(self.tries, 4))
            self.tries += 1

    def _close(self, now, result):
        if self.outage:
            if result != 'unknown' and self.bad_since is not None:
                self.outage['seconds'] = int(now - self.bad_since)
            self.outage['result'] = result
            self.journal(self.outage)
            self.outage = None


class Inbox(queue.Queue):
    """Read the counters on the producer, next to the inventory they belong to."""

    def put(self, item):
        _, data = item
        if data is None:
            return super().put(None)
        data, own = own_tunnel(data)
        row = diag.capture(data)
        super().put((time.monotonic(), row, frozenset(v2rayn.routed_families(data)),
                     v2rayn.single_client(data), own))


def own_tunnel(data):
    """With the workbench tunnel up, its core runs beside v2rayN's. It is known, not a rival."""
    own = any(c.get('own') is True and c.get('state') == 'Up' for c in data.get('cards') or ())
    owned, cores, apps = (data.get(k) for k in ('ownedCores', 'sessionCores', 'apps'))
    if own and all(isinstance(x, list) for x in (owned, cores, apps)):
        other = {a.get('id') for a in apps if a.get('name') == 'sing-box'} & set(cores) - set(owned)
        if len(other) == 1:
            data = {**data, 'sessionCores': [i for i in cores if i not in other],
                    'apps': [a for a in apps if a.get('id') not in other]}
    return data, own


def _produce(inbox, stop):
    """The reader gives up after a few failures in a row. This service does not."""
    pause = 5
    while not stop.is_set():
        begin = time.monotonic()
        try:
            v2rayn.watch.start_worker(v2rayn.watch.FAST, 'fast', inbox, stop, SAMPLE)
        except Exception:
            pass
        pause = 5 if time.monotonic() - begin > 600 else min(300, pause * 2)
        stop.wait(pause)


def _rules_on():
    answer = v2rayn._powershell(v2rayn._GUARD).split()
    return answer[:1] == ['guard'] and answer[1:] != ['0', '0']


def _reload(pid, own):
    # The older two-hour window holds the same lock. Never press the button twice for one fault.
    with v2rayn.recovery_lock(pid) as free:
        return v2rayn.request_reload(pid, not own) if free else 'busy'


def home():
    import haven_service
    return haven_service._known(0x26) / 'Claude Haven Recovery'


class Files:
    """Settings, current state and history. Administrators write, everybody may read."""

    def __init__(self, folder):
        self.folder = folder

    def read(self, name, default):
        try:
            data = json.loads((self.folder / name).read_bytes()[:262144])
            return data if type(data) is type(default) else default
        except (OSError, ValueError):
            return default

    def write(self, name, data):
        temporary = None
        try:
            with tempfile.NamedTemporaryFile(dir=self.folder, prefix='.', delete=False) as output:
                temporary = output.name
                output.write(json.dumps(data).encode('ascii'))
            os.replace(temporary, self.folder / name)
            return True
        except OSError:  # A reader can hold the old file for a moment, or the disk is full.
            if temporary:
                Path(temporary).unlink(missing_ok=True)
            return False

    def journal(self, outage):
        rows = self.read('history.json', [])
        if rows and rows[-1]['start'] == outage['start']:
            rows.pop()
        self.write('history.json', (rows + [dict(outage)])[-200:])


def run(files, stop):
    mode = files.read('settings.json', {}).get('mode')
    if mode not in MODES:
        return 1
    for row in files.read('history.json', [])[-1:]:
        if row['result'] == 'ongoing':  # Interrupted by a restart.
            files.journal({**row, 'result': 'unknown'})
    recovery = Recovery(mode, probe=net_probe.probe, guard=_rules_on, journal=files.journal,
                        flush=lambda: v2rayn._powershell(v2rayn._FLUSH) == 'cleared',
                        reload=_reload)
    inbox = Inbox()
    Thread(target=_produce, args=(inbox, stop), daemon=True).start()
    done, written, shown = 0, 0, None
    while not stop.is_set():
        try:
            item = inbox.get(timeout=5)
        except queue.Empty:
            item = None
        # Readings taken while a step was still working describe the time before it.
        if item and item[0] > done:
            try:
                recovery.step(*item)
            except Exception:
                pass  # One failed step must not end the watch. The next reading starts over.
            recovery.last = done = time.monotonic()
        now = time.monotonic()
        current = recovery.state, recovery.cause
        if current != shown or now - written >= 20:
            if files.write('state.json', dict(state=current[0], cause=current[1], time=int(time.time()))):
                shown, written = current, now
        if (files.folder / 'stop').exists():
            stop.set()
    return 0


def status(files=None):
    """For the window: what is switched on and what is going on. Needs no special rights."""
    files = files or Files(home())
    mode = files.read('settings.json', {}).get('mode')
    if mode not in MODES:
        return dict(mode='off', state='off', cause=None)
    now = files.read('state.json', {})
    fresh = type(now.get('time')) is int and -5 <= time.time() - now['time'] < 90
    state, cause = now.get('state'), now.get('cause')
    if not fresh or state not in STATES:
        return dict(mode=mode, state='stopped', cause=None)
    return dict(mode=mode, state=state, cause=cause if cause in CAUSES else None)


def history(files=None):
    """Newest first: start (Unix time), cause, action, seconds, result. Nothing else is stored."""
    rows = (files or Files(home())).read('history.json', [])
    return [r for r in reversed(rows) if isinstance(r, dict) and r.get('cause') in CAUSES
            and r.get('action') in ACTIONS and r.get('result') in RESULTS
            and type(r.get('start')) is int and type(r.get('seconds')) is int]


TASK = 'ClaudeHavenRecovery'
RUN = '--recovery-run'
COMMANDS = {'--recovery-on': 'recover', '--recovery-watch': 'watch', '--recovery-off': None, RUN: RUN}
_ASK = {
    'recover': '开启自动恢复？\n\n以后登录电脑就在后台看着网络。确认断流后，先清域名缓存，'
               '还不行就点 v2rayN 自己的「重启服务」，每次至少隔 5 分钟。重启会让网络断几秒。\n\n'
               '它不换节点，不改分流，不关断网保护，也不会让流量直连。'
               '有程序在联网时，最多每分钟访问一次 example.com 确认网络是通的。',
    'watch': '开启断流记录？\n\n以后登录电脑就在后台看着网络，只记下断流的时间和原因，不做任何操作。'
             '有程序在联网时，最多每分钟访问一次 example.com 确认网络是通的。',
}


def _task(exe, action):
    import machine_runtime
    record = dict(owner=machine_runtime.windows_haven.current_sid(), nonce=machine_runtime.identity(exe))
    return machine_runtime.task(exe, record, action, TASK, RUN)


def enable(exe, mode):
    """Switch on, or change the mode of, the login task. The caller has already asked the user."""
    if mode not in MODES:
        raise ValueError
    disable(exe, keep_history=True)
    _task(exe, 'absent')
    folder = home()
    folder.mkdir(exist_ok=True)
    try:
        if not Files(folder).write('settings.json', {'mode': mode}):
            raise OSError
        _task(exe, 'register')
        _task(exe, 'run')
    except BaseException:
        disable(exe, keep_history=True)
        raise


def disable(exe, keep_history=False):
    """Stop the task and remove everything it owns."""
    from config_snapshot import check_ancestors
    folder = home()
    if not os.path.lexists(folder):
        return
    check_ancestors(folder)
    (folder / 'stop').write_bytes(b'stop')
    _task(exe, 'remove')
    for name in ('settings.json', 'state.json', 'stop', *(() if keep_history else ('history.json',))):
        (folder / name).unlink(missing_ok=True)
    for left in folder.glob('.*'):
        left.unlink()
    if not any(folder.iterdir()):
        folder.rmdir()


def main(command):
    if sys.platform != 'win32' or command not in COMMANDS:
        return 1
    import machine_runtime
    import workbench_deploy
    exe = workbench_deploy.runtime_paths()[1]
    if command == RUN:
        return run(Files(home()), Event())
    mode = COMMANDS[command]
    if mode and machine_runtime._box(_ASK[mode], 0x124) != 6:  # Yes or No, No is the default.
        return 2
    try:
        enable(exe, mode) if mode else disable(exe)
    except Exception:
        machine_runtime._box('没有完成，网络设置没有变动。请重试一次。', 0x30)
        return 1
    return 0
