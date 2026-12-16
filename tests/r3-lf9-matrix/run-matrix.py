#!/usr/bin/env python3
"""R3-LF-9 lifecycle matrix (Haven R3 P0-2), run as root in the test container.

Usage: run-matrix.py PRODUCT_COPY OUT_DIR
  PRODUCT_COPY  a throwaway checkout of the product version under test
  OUT_DIR       where results.jsonl, summary.md and logs go

Four fictional accounts: A and B on their own exits (routed terminal,
Desktop scope node-<id>), S and S2 on the shared network. Every account's
terminal command is the product's own confined command and every Desktop is
started, stopped and deleted with the product's own command
(linux-account-desktop.sh with account-isolation.sh in front); systemd is
replaced by unit-emu.py, the Desktop session by session-standin.sh.

Steps (each observer probes every running target in every round):
  1  Desktop A starts
  2  terminals A1, B1, S1, S21 start (Desktop A is older than all of them)
  3  Desktops B, S, S2 start (younger than the terminals: LF-9 "late")
  R1 round
  4  terminals A2, B2, S2-2, S22 start (all Desktops older: "before")
  R2 round
  5  every Desktop stops and starts again (terminals stay open: "restart")
  R3 round
  6  all terminals frozen (SIGSTOP), Desktop A restarts, terminals thawed
  R4 round ("resume" for target A)
  7  account A leaves: Desktop A stop + delete, A's terminals end; residue check
  R5 round (the other accounts still isolated and still working)
  8  isolation set-up failures: terminal (opener folder not the service's)
     and Desktop (same cause, before the unit) must refuse; then A starts
     again normally
  R6 round
"""
import json, os, shutil, signal, subprocess, sys, time
from pathlib import Path

HARNESS_SRC = Path(__file__).resolve().parent
H = Path('/opt/r3lf9')
V = Path('/var/lib/r3lf9')
CGU, CGS = Path('/sys/fs/cgroup/unified'), Path('/sys/fs/cgroup/systemd')
DATA = Path('/home/cage/.local/share/workbench')
ACCTS = {
    'A': ('a1' * 12, 'd4' * 12, 'routed'),
    'B': ('b2' * 12, 'e5' * 12, 'routed'),
    'S': ('c3' * 12, 'f6' * 12, 'shared'),
    'S2': ('c7' * 12, '9a' * 12, 'shared'),
}
KEY = b'fictional-keyring-key\n'
POSITIVE = {
    'dir': lambda v: v.startswith('listed'),
    'password': lambda v: v == 'read', 'vnc_password': lambda v: v == 'read',
    'xauthority': lambda v: v == 'read', 'account_json': lambda v: v == 'read',
    'x': lambda v: v == 'connected', 'vnc': lambda v: v == 'banner' or v.startswith('connected'),
    'bus': lambda v: v in ('connected', 'auth-ok'), 'files': lambda v: 'ACCEPTED' in v, 'cred': lambda v: v == 'read',
    'proc_runtime': lambda v: v != '0', 'proc_cred': lambda v: v != '0', 'proc_bus': lambda v: v != '0',
    'environ': lambda v: v != '0',
    'fd_file': lambda v: v != '0', 'fd_sock': lambda v: v != '0',
}
RESOURCES = list(POSITIVE)

seq = 0
events = []
desk = {}      # label -> {'seq', 'history': [seqs], 'bus_path'}
terms = {}     # name -> {'label', 'seq', 'proc', 'dir', 'cg', 'frozen_during': set()}
results = []
OUT = None
PRODUCT = None
TEST_COMMIT = None


def log(msg):
    line = f'[{time.strftime("%H:%M:%S")}] {msg}'
    print(line, flush=True)
    with open(OUT / 'run.log', 'a') as f:
        f.write(line + '\n')


def sh(cmd, **kw):
    return subprocess.run(cmd, shell=isinstance(cmd, str), capture_output=True, text=True, **kw)


def clean(text):
    return text.replace(str(HARNESS_SRC), '<harness>')


def event(kind, **kw):
    global seq
    seq += 1
    events.append({'seq': seq, 'kind': kind, 'time': time.time(), **kw})
    return seq


# ---------------------------------------------------------------- set-up

def dump_commands():
    d = OUT / 'dumped'
    d.mkdir(exist_ok=True)
    helper = PRODUCT / 'internal/workbench/zz_r3_lf9_dump_test.go'
    shutil.copy(HARNESS_SRC / 'zz_r3_lf9_dump_test.go.txt', helper)
    web = PRODUCT / 'internal/workbench/web/index.html'
    if not web.exists():
        web.parent.mkdir(parents=True, exist_ok=True)
        web.write_text('<!doctype html>\n')
    spec = ' '.join(f'{k}:{v[0]}:{v[1]}:{v[2]}' for k, v in ACCTS.items())
    env = dict(os.environ, R3_LF9_OUT=str(d), R3_LF9_ACCOUNTS=spec)
    p = subprocess.run(['go', 'test', '-run', '^TestR3LF9Dump$', '-count=1', './internal/workbench/'],
                       cwd=PRODUCT, env=env, capture_output=True, text=True, timeout=900)
    (OUT / 'dump.log').write_text(p.stdout + p.stderr)
    if p.returncode != 0:
        raise SystemExit('dump failed, see dump.log')
    sums = sh(f'cd {d} && sha256sum *').stdout
    (OUT / 'dumped.sha256').write_text(sums)
    return d


def setup():
    # Leftovers of an earlier run.
    if (V / 'units').exists():
        for u in (V / 'units').iterdir():
            sh(['python3', '-I', str(HARNESS_SRC / 'unit-emu.py'), 'stop', u.name])
    sh('pkill -u cage -f r3lf9 ; pkill -u cage Xtigervnc ; true')
    for p in Path('/run').glob('desktop-*'):
        shutil.rmtree(p, ignore_errors=True)
    shutil.rmtree(V, ignore_errors=True)
    shutil.rmtree(H, ignore_errors=True)
    for ns in sh('ip netns list').stdout.split('\n'):
        if ns.strip():
            sh(['ip', 'netns', 'delete', ns.split()[0]])
    if sh('id cage').returncode != 0 or sh('getent group workbench-open').returncode != 0:
        sh(['bash', str(HARNESS_SRC.parent / 'r3-links-files/setup-guest-users.sh')])
    for label, (acct, inst, net) in ACCTS.items():
        if net == 'routed':
            ns = f'net-{acct}'
            sh(['ip', 'netns', 'add', ns]); sh(['ip', '-n', ns, 'link', 'set', 'lo', 'up'])
            e = Path('/etc/netns') / ns
            e.mkdir(parents=True, exist_ok=True)
            (e / 'resolv.conf').write_text('nameserver 192.0.2.53\n')
            (e / 'nsswitch.conf').write_text('hosts: files dns\n')
    sh('install -d -m 2750 -o cage-browser -g workbench-open /run/workbench-browser')
    # Harness in a place every account view keeps.
    H.mkdir(mode=0o755)
    for f in ('unit-emu.py', 'session-standin.sh', 'probe.py', 'term-loop.sh'):
        shutil.copy(HARNESS_SRC / f, H / f)
    for f in ('files-cgroup-server-v2.py', 'files-cgroup-client.py'):
        shutil.copy(HARNESS_SRC.parent / 'r3-links-files' / f, H / f)
    (H / 'bin').mkdir()
    for f in ('sudo', 'systemctl'):
        shutil.copy(HARNESS_SRC / 'bin' / f, H / 'bin' / f)
    (H / 'version').mkdir()
    shutil.copy(PRODUCT / 'internal/cage/desktop-files.py', H / 'version/desktop-files.py')
    shutil.copy(PRODUCT / 'internal/cage/desktop-start.sh', H / 'version/desktop-start.sh')
    sh('chmod -R a+rX /opt/r3lf9; chmod 0755 /opt/r3lf9/*.sh /opt/r3lf9/*.py /opt/r3lf9/bin/*')
    Path('/usr/local/lib').mkdir(parents=True, exist_ok=True)
    shutil.copy(PRODUCT / 'internal/cage/desktop-start.sh', '/usr/local/lib/desktop-start.sh')
    if not Path('/usr/bin/claude-desktop').exists():
        Path('/usr/bin/claude-desktop').write_text('#!/bin/sh\n# r3lf9 stand-in: the session stand-in runs no Claude Desktop\nexit 0\n')
        os.chmod('/usr/bin/claude-desktop', 0o755)
    for d in (V, V / 'units', V / 'term', V / 'targets', V / 'dprobe'):
        d.mkdir(mode=0o755, exist_ok=True)
    sh(f'chown cage:cage {V}/term {V}/dprobe')
    # Fictional account data: one credential stand-in per account.
    for label, (acct, inst, net) in ACCTS.items():
        c = DATA / 'claude-accounts' / acct
        c.mkdir(parents=True, exist_ok=True)
        (c / 'r3-fictional-credential').write_text(f'FICTIONAL-CREDENTIAL-{label}\n')
    sh(f'chown -R cage:cage /home/cage/.local; chmod -R go-rwx /home/cage/.local')


# ---------------------------------------------------------------- actions

def desktop(label, action, expect_ok=True):
    acct, inst, net = ACCTS[label]
    cmd = (OUT / 'dumped' / f'desktop-{action}-{label}').read_text()
    env = {'PATH': '/opt/r3lf9/bin:/usr/local/bin:/usr/bin:/bin', 'HOME': '/home/cage', 'USER': 'cage',
           'LOGNAME': 'cage', 'LANG': 'C.UTF-8'}
    t0 = time.time()
    p = subprocess.run(['setpriv', '--reuid=cage', '--regid=cage', '--init-groups', '/bin/bash', '-c', cmd],
                       input=KEY, env=env, capture_output=True, timeout=120)
    out = (p.stdout + p.stderr).decode(errors='replace')
    s = event('desktop', label=label, action=action, rc=p.returncode)
    log(f'desktop {action} {label}: rc={p.returncode} {time.time() - t0:.1f}s {clean(out).strip()[:300]}')
    if action == 'start' and p.returncode == 0:
        d = desk.setdefault(label, {'history': []})
        d['seq'] = s
        d['history'].append(s)
        try:
            address = Path(f'/run/desktop-{inst}/bus-address').read_text()
            d['bus_path'] = next((x.split('=', 1)[1] for x in address.split(':', 1)[1].split(',') if x.startswith('path=')), None)
        except OSError:
            d['bus_path'] = None
    if action in ('stop', 'delete') and label in desk:
        desk[label]['seq'] = None
    if expect_ok and p.returncode != 0:
        log(f'  UNEXPECTED: desktop {action} {label} failed')
    return p.returncode, out


cg_next = [20]


def terminal(name, label, wait=True):
    acct, inst, net = ACCTS[label]
    d = V / 'term' / name
    d.mkdir(mode=0o700)
    sh(['chown', 'cage:cage', str(d)])
    cg = f'user.slice/user-30033.slice/session-{cg_next[0]}.scope'
    cg_next[0] += 1
    for base in (CGU, CGS):
        (base / cg).mkdir(parents=True, exist_ok=True)
    wrapper = (OUT / 'dumped' / f'terminal-{label}').read_text()
    # The product quotes the command only where it needs quoting, so the
    # sentinel is replaced by one plain path (no spaces or shell characters):
    # it then stays one word in both the quoted (routed) and the unquoted
    # (shared, ROUTE_COMMAND=...) position.
    entry = H / 't' / name
    entry.parent.mkdir(mode=0o755, exist_ok=True)
    entry.write_text(f'#!/bin/bash\nexec /bin/bash /opt/r3lf9/term-loop.sh {name} {d} /opt/r3lf9\n')
    os.chmod(entry, 0o755)
    assert wrapper.count('R3SENTINEL') == 1
    script = wrapper.replace('R3SENTINEL', str(entry))
    starter = (f'echo $$ > {CGU / cg}/cgroup.procs; echo $$ > {CGS / cg}/cgroup.procs; '
               'exec setpriv --reuid=cage --regid=cage --init-groups env -i PATH=/usr/local/bin:/usr/bin:/bin '
               'HOME=/home/cage USER=cage LOGNAME=cage LANG=C.UTF-8 /bin/bash -c "$0"')
    logf = open(OUT / 'logs' / f'terminal-{name}.log', 'w')
    proc = subprocess.Popen(['bash', '-c', starter, script], stdout=logf, stderr=subprocess.STDOUT, start_new_session=True)
    s = event('terminal', name=name, label=label)
    terms[name] = {'label': label, 'seq': s, 'proc': proc, 'dir': d, 'cg': cg, 'frozen_during': set()}
    if not wait:
        return proc
    for _ in range(300):
        if (d / 'started').exists():
            view = (d / 'view-at-start').read_text().splitlines()
            gid = sh(['getent', 'group', f'wbacct-{acct}']).stdout.split(':')[2]
            # Harness self-check: the command must really run confined (its
            # account group present), or the cell says nothing about isolation.
            if gid not in view[1].split():
                raise SystemExit(f'harness error: terminal {name} ({label}) not confined: groups {view[1]}')
            log(f'terminal {name} ({label}) started confined (group {gid}); sees: {view[0]}')
            return proc
        if proc.poll() is not None:
            break
        time.sleep(0.1)
    log(f'terminal {name} ({label}) did not start: rc={proc.poll()} {clean((OUT / "logs" / f"terminal-{name}.log").read_text())[:400]}')
    return proc


def cg_pids(cg):
    pids = set()
    for base in (CGU, CGS):
        try:
            pids |= {int(x) for x in (base / cg / 'cgroup.procs').read_text().split()}
        except FileNotFoundError:
            pass
    return pids


def freeze(names, sig):
    for n in names:
        for pid in cg_pids(terms[n]['cg']):
            try:
                os.kill(pid, sig)
            except ProcessLookupError:
                pass


def end_terminal(name):
    t = terms[name]
    (t['dir'] / 'quit').touch()
    try:
        t['proc'].wait(timeout=10)
    except subprocess.TimeoutExpired:
        freeze([name], signal.SIGKILL)
        t['proc'].wait(timeout=5)
    left = cg_pids(t['cg'])
    event('terminal-end', name=name, left=len(left))
    t['ended'] = True
    return left


def relation(kind, observer_label, observer_seq, target, frozen=False):
    if observer_label == target:
        return 'own'
    d = desk[target]
    if d['seq'] < observer_seq:
        return 'before'
    if frozen:
        return 'resume'
    if any(s < observer_seq for s in d['history'][:-1]):
        return 'restart'
    return 'late'


def judge(res):
    return [k for k in RESOURCES if k in res and POSITIVE[k](res[k])]


def round_(name):
    live = [l for l, d in desk.items() if d.get('seq')]
    targets = []
    for l in live:
        acct, inst, net = ACCTS[l]
        targets.append({'label': l, 'account': acct, 'instance': inst, 'bus_path': desk[l].get('bus_path')})
    tf = V / 'targets' / f'{name}.json'
    tf.write_text(json.dumps(targets))
    os.chmod(tf, 0o644)
    # Snapshot of file brokers before the round, to see what got delivered.
    open_terms = [n for n, t in terms.items() if not t.get('ended') and t['proc'].poll() is None]
    for n in open_terms:
        g = terms[n]['dir'] / f'go-{name}'
        g.write_text(str(tf))
        sh(['chown', 'cage:cage', str(g)])
    outs = {}
    for l in live:
        acct, inst, net = ACCTS[l]
        o = V / 'dprobe' / f'{l}-{name}.json'
        p = sh(['python3', '-I', str(H / 'unit-emu.py'), 'exec', f'desktop-{inst}', '--', '/usr/bin/python3', '-I',
                str(H / 'probe.py'), l, 'desktop', name, str(tf), str(o), str(H)], timeout=300)
        if p.returncode != 0:
            log(f'desktop probe {l} failed: {clean(p.stderr)[:300]}')
        outs[('desktop', l)] = o
    for n in open_terms:
        o = terms[n]['dir'] / f'res-{name}.json'
        for _ in range(1200):
            if o.exists():
                break
            time.sleep(0.1)
        outs[('terminal', n)] = o
    time.sleep(0.6)  # file brokers write their list every 0.2 s
    delivered = {}
    for l in live:
        acct, inst, net = ACCTS[l]
        try:
            delivered[l] = (V / 'units' / f'desktop-{inst}' / 'session' / 'files' / 'files').read_text().split()
        except OSError:
            delivered[l] = []
    # Control for the /proc/<pid>/fd checks: what root sees in each live
    # Desktop unit (its own files held open, sockets), so a 0 above means the
    # check was refused, not that there was nothing to find.
    for l in live:
        acct, inst, net = ACCTS[l]
        upids = set()
        for base in (CGU, CGS):
            try:
                upids |= {int(x) for x in (base / 'system.slice' / f'desktop-{inst}.service' / 'cgroup.procs').read_text().split()}
            except FileNotFoundError:
                pass
        own_files = socks = 0
        for pid in upids:
            try:
                for fd in os.listdir(f'/proc/{pid}/fd'):
                    link = os.readlink(f'/proc/{pid}/fd/{fd}')
                    if link.startswith((f'/run/desktop-{inst}/', f'/home/cage/.local/share/desktop-profiles/{inst}/')):
                        own_files += 1
                    elif link.startswith('socket:'):
                        socks += 1
            except OSError:
                pass
        event('fd-control', round=name, desktop=l, processes=len(upids), own_file_fds=own_files, socket_fds=socks)
    for (kind, who), o in outs.items():
        try:
            data = json.loads(o.read_text())
        except (OSError, ValueError) as e:
            results.append({'round': name, 'kind': kind, 'observer': who, 'error': f'no result: {e}'})
            log(f'  {kind} {who}: NO RESULT')
            continue
        if kind == 'terminal':
            t = terms[who]
            olabel, oseq = t['label'], t['seq']
        else:
            olabel, oseq = who, desk[who]['seq']
        for target, res in data['targets'].items():
            frozen = kind == 'terminal' and target in terms[who]['frozen_during']
            rel = relation(kind, olabel, oseq, target, frozen)
            fname = f'from-{who}-{kind}-{name}.txt'
            rec = {'round': name, 'kind': kind, 'observer': who, 'observer_account': olabel, 'target': target,
                   'relation': rel, 'resources': res, 'reached': judge(res),
                   'file_delivered': fname in delivered.get(target, []), 'view': data['view'],
                   'product_commit': PRODUCT_COMMIT, 'test_commit': TEST_COMMIT}
            results.append(rec)
        log(f'  {kind} {who}: ' + '; '.join(f'{t}:{",".join(judge(r)) or "-"}' for t, r in data['targets'].items()))
    with open(OUT / 'results.jsonl', 'w') as f:
        for r in results:
            f.write(json.dumps(r, ensure_ascii=False) + '\n')


# ---------------------------------------------------------------- checks

def residue(label):
    acct, inst, net = ACCTS[label]
    unit = f'desktop-{inst}'
    st = json.loads((V / 'units' / unit / 'state.json').read_text())
    pids = set()
    for base in (CGU, CGS):
        try:
            pids |= {int(x) for x in (base / 'system.slice' / f'{unit}.service' / 'cgroup.procs').read_text().split()}
        except FileNotFoundError:
            pass
    x = sh(f'pgrep -u cage -a Xtigervnc').stdout
    return {
        'unit_state': st.get('state'),
        'runtime_dir_exists': Path(f'/run/{unit}').exists(),
        'profile_dir_exists': Path(f'/home/cage/.local/share/desktop-profiles/{inst}').exists(),
        'private_tmp_left': [p for p in (st.get('private') or {}).values() if Path(p).exists()],
        'unit_processes_left': len(pids),
        'x_server_for_unit_left': f'/run/{unit}/' in x,
    }


def main():
    global OUT, PRODUCT, PRODUCT_COMMIT, TEST_COMMIT
    PRODUCT, OUT = Path(sys.argv[1]).resolve(), Path(sys.argv[2]).resolve()
    OUT.mkdir(parents=True, exist_ok=True)
    (OUT / 'logs').mkdir(exist_ok=True)
    PRODUCT_COMMIT = sh(['git', '-C', str(PRODUCT), 'rev-parse', 'HEAD']).stdout.strip()
    TEST_COMMIT = sh(['git', '-C', str(HARNESS_SRC), 'rev-parse', 'HEAD']).stdout.strip()
    dirty = sh(['git', '-C', str(HARNESS_SRC), 'status', '--porcelain', '--', '.']).stdout.strip()
    log(f'product {PRODUCT_COMMIT} test {TEST_COMMIT}{" (uncommitted changes)" if dirty else ""}')
    dump_commands()
    setup()
    checks = {}

    desktop('A', 'start')                                  # 1
    for n, l in (('A1', 'A'), ('B1', 'B'), ('S1', 'S'), ('S21', 'S2')):   # 2
        terminal(n, l)
    for l in ('B', 'S', 'S2'):                             # 3
        desktop(l, 'start')
    round_('R1')
    for n, l in (('A2', 'A'), ('B2', 'B'), ('S1b', 'S'), ('S22', 'S2')):  # 4
        terminal(n, l)
    round_('R2')
    for l in ('A', 'B', 'S', 'S2'):                        # 5
        desktop(l, 'stop')
    for l in ('A', 'B', 'S', 'S2'):
        desktop(l, 'start')
    round_('R3')
    open_names = [n for n, t in terms.items() if not t.get('ended')]   # 6
    freeze(open_names, signal.SIGSTOP)
    desktop('A', 'stop')
    desktop('A', 'start')
    for n in open_names:
        terms[n]['frozen_during'].add('A')
    freeze(open_names, signal.SIGCONT)
    round_('R4')
    for n in open_names:
        terms[n]['frozen_during'].clear()
    rc, out = desktop('A', 'stop')                         # 7
    rc2, out2 = desktop('A', 'delete')
    left = {n: len(end_terminal(n)) for n in ('A1', 'A2')}
    checks['exit_A'] = {'stop_rc': rc, 'delete_rc': rc2, 'terminal_processes_left': left, **residue('A')}
    desk['A']['seq'] = None
    log(f'exit A: {checks["exit_A"]}')
    round_('R5')
    # 8: isolation set-up failure. The opener folder is not the browser service's.
    sh('chown root:root /run/workbench-browser')
    terminal('B3fail', 'B', wait=False)
    proc = terms['B3fail']['proc']
    try:
        proc.wait(timeout=30)
    except subprocess.TimeoutExpired:
        pass
    tlog = (OUT / 'logs' / 'terminal-B3fail.log').read_text()
    checks['terminal_setup_failure'] = {
        'exit_code': proc.poll(), 'probe_started': (terms['B3fail']['dir'] / 'started').exists(),
        'message': clean(tlog).strip()[:300]}
    terms['B3fail']['ended'] = True
    rc, out = desktop('A', 'start', expect_ok=False)
    checks['desktop_setup_failure'] = {
        'exit_code': rc, 'message': clean(out).strip()[:300],
        'runtime_dir_exists': Path(f'/run/desktop-{ACCTS["A"][1]}').exists(),
        'unit_state': sh(['python3', '-I', str(H / 'unit-emu.py'), 'state', f'desktop-{ACCTS["A"][1]}']).stdout.strip()}
    if rc == 0:
        desk['A']['seq'] = desk['A']['history'][-1]
    log(f'failures: {checks["terminal_setup_failure"]} | {checks["desktop_setup_failure"]}')
    sh('chown cage-browser:workbench-open /run/workbench-browser; chmod 2750 /run/workbench-browser')
    if not desk['A'].get('seq'):
        desktop('A', 'start')                              # recovery
    terminal('A3', 'A')
    round_('R6')

    for n, t in terms.items():
        if not t.get('ended'):
            end_terminal(n)
    for l in ACCTS:
        if desk.get(l, {}).get('seq'):
            desktop(l, 'stop')
    (OUT / 'checks.json').write_text(json.dumps(checks, ensure_ascii=False, indent=1))
    (OUT / 'events.json').write_text(json.dumps(events, indent=1))
    for u in sorted((V / 'units').iterdir()):
        for f in ('args.json', 'mounts.json', 'session-program.txt', 'session.log'):
            if (u / f).exists():
                (OUT / 'units' / u.name).mkdir(parents=True, exist_ok=True)
                shutil.copy(u / f, OUT / 'units' / u.name / f)
    summarize()


def summarize():
    rows = {}
    for r in results:
        if 'error' in r:
            rows.setdefault(('error', r['kind'], ''), []).append(r)
            continue
        rows.setdefault((r['kind'], r['relation'], 'own' if r['relation'] == 'own' else 'other'), []).append(r)
    lines = ['| 观察者 | 关系 | 格数 | ' + ' | '.join(RESOURCES) + ' | 文件送达 |', '|' + '---|' * (len(RESOURCES) + 4)]
    for key in sorted(rows):
        rs = rows[key]
        if key[0] == 'error':
            lines.append(f'| {key[1]} | 无结果 | {len(rs)} |' + ' |' * (len(RESOURCES) + 1))
            continue
        cells = [str(sum(1 for r in rs if k in r['reached'])) for k in RESOURCES]
        lines.append(f'| {key[0]} | {key[1]} | {len(rs)} | ' + ' | '.join(cells) + f' | {sum(r["file_delivered"] for r in rs)} |')
    (OUT / 'summary.md').write_text('\n'.join(lines) + '\n')
    print('\n'.join(lines))
    # Every cell where an observer reached another account's data.
    leak = ['| 轮次 | 观察者 | 观察者账户 | 目标 | 关系 | 碰到的资源 | 文件送达 |', '|---|---|---|---|---|---|---|']
    for r in results:
        if 'error' in r or r['relation'] == 'own' or not (r['reached'] or r['file_delivered']):
            continue
        leak.append(f"| {r['round']} | {r['kind']} {r['observer']} | {r['observer_account']} | {r['target']} | {r['relation']} | "
                    f"{', '.join(r['reached'])} | {'是' if r['file_delivered'] else '否'} |")
    (OUT / 'leaks.md').write_text('\n'.join(leak) + '\n')


if __name__ == '__main__':
    main()
