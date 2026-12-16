#!/usr/bin/env python3
"""Stand-in for systemd in the test container (PID 1 here is not systemd).

linux-account-desktop.sh starts each account Desktop with
`sudo systemd-run --unit=desktop-<id> --property=... /usr/bin/dbus-run-session
-- /bin/bash <session program> ...`. This program takes exactly those
arguments and builds the unit's sandbox with the real kernel, the way systemd
does it:

  RuntimeDirectory=      made in the host /run, owned by User=, mode
                         RuntimeDirectoryMode=, removed on stop
  NetworkNamespacePath=  setns into it
  PrivateTmp=yes         a private /tmp and /var/tmp (parent 0700 root, as
                         systemd's /tmp/systemd-private-*)
  InaccessiblePaths=     an inaccessible node (mode 0) mounted over each
                         existing path ("-" ignores missing ones)
  TemporaryFileSystem=   an empty tmpfs (":ro" read only at the end)
  BindPaths= / BindReadOnlyPaths=
                         sources resolved in the unchanged view, as systemd
                         does through its staging root
  User=, SupplementaryGroups=, NoNewPrivileges=, CapabilityBoundingSet=,
  Environment=, KillMode=control-group (stop kills the unit's cgroup)

Mounts are applied sorted by path, parents first, as systemd sorts them.
Any other property that could change what the unit sees or who it runs as
stops the start with "unsupported property": an unknown property never
passes silently. The session program itself is replaced by the harness's
stand-in (session-standin.sh), which makes the same runtime files with the
same commands; the product's program text is saved for the record.

Commands (as root):
  run [systemd-run arguments]        start, return once the session is ready
  stop UNIT                          stop (kill the cgroup, remove RuntimeDirectory)
  state UNIT                         print active / inactive / failed
  exec UNIT -- COMMAND...            run COMMAND inside the unit: its mount and
                                     network namespaces, cgroup and credentials
"""
import ctypes, grp, json, os, pwd, signal, stat, subprocess, sys, time
from pathlib import Path

HOME = Path('/opt/r3lf9')
STATE = Path('/var/lib/r3lf9/units')
CG = [Path('/sys/fs/cgroup/unified'), Path('/sys/fs/cgroup/systemd')]
INACCESSIBLE = Path('/run/r3lf9-inaccessible')

libc = ctypes.CDLL(None, use_errno=True)
MS_RDONLY, MS_NOSUID, MS_NODEV, MS_REMOUNT, MS_BIND, MS_REC, MS_SLAVE = 1, 2, 4, 32, 4096, 16384, 1 << 19
PR_SET_NO_NEW_PRIVS, PR_CAPBSET_DROP = 38, 24

IGNORED = {  # no effect on what the unit sees or who it runs as
    'EnvironmentFile', 'RestrictSUIDSGID', 'AmbientCapabilities', 'LockPersonality', 'NotifyAccess',
    'TimeoutStartSec', 'TimeoutStopSec', 'ExecStop', 'KillMode', 'Type',
}
HANDLED = {'User', 'RuntimeDirectory', 'RuntimeDirectoryMode', 'PrivateTmp', 'InaccessiblePaths',
           'TemporaryFileSystem', 'BindPaths', 'BindReadOnlyPaths', 'NetworkNamespacePath',
           'SupplementaryGroups', 'NoNewPrivileges', 'CapabilityBoundingSet', 'Environment'}


def mount(src, dst, fstype, flags, data=None):
    enc = lambda s: s.encode() if isinstance(s, str) else s
    if libc.mount(enc(src), enc(dst), enc(fstype), ctypes.c_ulong(flags), enc(data)) != 0:
        e = ctypes.get_errno()
        raise OSError(e, f'mount {src} {dst}: {os.strerror(e)}')


def parse(args):
    unit, props, i = None, [], 0
    while i < len(args):
        a = args[i]
        if a.startswith('--unit='):
            unit = a[7:]
        elif a.startswith('--property='):
            k, _, v = a[11:].partition('=')
            props.append((k, v))
        elif a.startswith('--service-type='):
            props.append(('Type', a[15:]))
        elif a in ('--quiet', '--collect'):
            pass
        elif a.startswith('-'):
            raise SystemExit(f'unsupported systemd-run option {a}')
        else:
            break
        i += 1
    return unit, props, args[i:]


def cgroup_dirs(unit):
    return [base / 'system.slice' / f'{unit}.service' for base in CG]


def inaccessible_node(path):
    st = os.lstat(path)
    if stat.S_ISDIR(st.st_mode):
        return str(INACCESSIBLE / 'dir')
    if stat.S_ISSOCK(st.st_mode):
        return str(INACCESSIBLE / 'sock')
    if stat.S_ISFIFO(st.st_mode):
        return str(INACCESSIBLE / 'fifo')
    return str(INACCESSIBLE / 'reg')


def ensure_inaccessible():
    import socket
    INACCESSIBLE.mkdir(mode=0o755, exist_ok=True)
    d = INACCESSIBLE / 'dir'
    d.mkdir(exist_ok=True); os.chmod(d, 0)
    r = INACCESSIBLE / 'reg'
    r.touch(); os.chmod(r, 0)
    f = INACCESSIBLE / 'fifo'
    if not f.exists():
        os.mkfifo(f)
    os.chmod(f, 0)
    s = INACCESSIBLE / 'sock'
    if not s.exists():
        sk = socket.socket(socket.AF_UNIX); sk.bind(str(s)); sk.close()
    os.chmod(s, 0)


def plan_mounts(props, unit):
    """Mount entries (path, kind, source, readonly), sorted as systemd sorts them."""
    entries = []
    for k, v in props:
        if k == 'InaccessiblePaths':
            for p in v.split():
                optional = p.startswith('-')
                p = p.lstrip('-+')
                entries.append((p, 'inaccessible', None, False, optional))
        elif k == 'TemporaryFileSystem':
            for p in v.split():
                path, _, opts = p.partition(':')
                entries.append((path, 'tmpfs', None, 'ro' in opts.split(','), False))
        elif k in ('BindPaths', 'BindReadOnlyPaths'):
            for p in v.split():
                optional = p.startswith('-')
                p = p.lstrip('-')
                src, _, rest = p.partition(':')
                dst = rest.split(':')[0] if rest else src
                entries.append((dst, 'bind', src, k == 'BindReadOnlyPaths', optional))
    for k, v in props:
        if k == 'PrivateTmp' and v in ('yes', 'true', '1'):
            entries.append(('/tmp', 'private-tmp', None, False, False))
            entries.append(('/var/tmp', 'private-tmp', None, False, False))
    seen, out = set(), []
    for e in entries:
        key = (e[0], e[1], e[2])
        if key not in seen:
            seen.add(key); out.append(e)
    order = {'private-tmp': 0, 'tmpfs': 1, 'bind': 2, 'inaccessible': 3}
    out.sort(key=lambda e: (e[0].rstrip('/').count('/'), e[0], order[e[1]]))
    # Like systemd's drop_inaccessible: nothing is mounted below an inaccessible path.
    final = []
    for e in out:
        if any(x[1] == 'inaccessible' and e[0] != x[0] and e[0].startswith(x[0].rstrip('/') + '/') for x in final):
            continue
        final.append(e)
    return final


def apply_mounts(entries, unit, private):
    # Sources of binds are opened before anything is covered (systemd binds
    # from its unchanged view of the file system).
    sources = {}
    for path, kind, src, ro, optional in entries:
        if kind == 'bind':
            try:
                sources[(path, src)] = os.open(src, os.O_PATH | os.O_CLOEXEC)
            except FileNotFoundError:
                if not optional:
                    raise
    readonly = []
    for path, kind, src, ro, optional in entries:
        if kind == 'private-tmp':
            mount(private[path], path, None, MS_BIND)
        elif kind == 'tmpfs':
            if not os.path.isdir(path):
                os.makedirs(path, exist_ok=True)
            mount('tmpfs', path, 'tmpfs', MS_NOSUID | MS_NODEV, 'mode=0755')
            if ro:
                readonly.append(path)
        elif kind == 'bind':
            fd = sources.get((path, src))
            if fd is None:
                continue
            if not os.path.lexists(path):
                if stat.S_ISDIR(os.fstat(fd).st_mode):
                    os.makedirs(path, exist_ok=True)
                else:
                    os.makedirs(os.path.dirname(path), exist_ok=True); Path(path).touch()
            mount(f'/proc/self/fd/{fd}', path, None, MS_BIND | MS_REC)
            if ro:
                mount(None, path, None, MS_REMOUNT | MS_BIND | MS_RDONLY)
        elif kind == 'inaccessible':
            if not os.path.lexists(path):
                if optional:
                    continue
                raise FileNotFoundError(path)
            mount(inaccessible_node(path), path, None, MS_BIND)
            mount(None, path, None, MS_REMOUNT | MS_BIND | MS_RDONLY | MS_NOSUID | MS_NODEV)
    for path in readonly:
        mount(None, path, None, MS_REMOUNT | MS_RDONLY | MS_NOSUID | MS_NODEV)
    for fd in sources.values():
        os.close(fd)


def drop_privileges(user, groups, bounding_empty, nnp):
    pw = pwd.getpwnam(user)
    gids = set(os.getgrouplist(user, pw.pw_gid))
    for g in groups:
        gids.add(grp.getgrnam(g).gr_gid)
    if bounding_empty:
        for cap in range(64):
            libc.prctl(PR_CAPBSET_DROP, cap, 0, 0, 0)
    os.setgroups(sorted(gids))
    os.setresgid(pw.pw_gid, pw.pw_gid, pw.pw_gid)
    os.setresuid(pw.pw_uid, pw.pw_uid, pw.pw_uid)
    if nnp and libc.prctl(PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0) != 0:
        raise OSError('no_new_privs')
    return pw


def write_state(unit, **kw):
    d = STATE / unit
    data = json.loads((d / 'state.json').read_text()) if (d / 'state.json').exists() else {}
    data.update(kw)
    tmp = d / 'state.tmp'
    tmp.write_text(json.dumps(data)); os.chmod(tmp, 0o644); os.replace(tmp, d / 'state.json')


def read_state(unit):
    try:
        return json.loads((STATE / unit / 'state.json').read_text())
    except FileNotFoundError:
        return {}


def run(args):
    unit, props, command = parse(args)
    if not unit or not command:
        raise SystemExit('no unit or command')
    unsupported = [k for k, _ in props if k not in IGNORED | HANDLED]
    d = STATE / unit
    d.mkdir(parents=True, exist_ok=True); os.chmod(d, 0o755)
    (d / 'args.json').write_text(json.dumps({'unit': unit, 'properties': props, 'command': command}, indent=1))
    if unsupported:
        write_state(unit, state='failed', reason='unsupported property: ' + ' '.join(sorted(set(unsupported))))
        print('r3lf9 unit emulator: unsupported property ' + ' '.join(sorted(set(unsupported))), file=sys.stderr)
        return 3
    p = dict()
    for k, v in props:
        p.setdefault(k, []).append(v)
    if read_state(unit).get('state') == 'active':
        print(f'Unit {unit}.service was already loaded or has a fragment file.', file=sys.stderr)
        return 1
    # The product's session program: kept for the record, replaced by the stand-in.
    if len(command) >= 4 and command[:3] == ['/usr/bin/dbus-run-session', '--', '/bin/bash']:
        program = command[3]
        try:
            text = Path(program).read_bytes()
            (d / 'session-program.txt').write_bytes(text)
        except OSError as e:
            (d / 'session-program.txt').write_text(f'unreadable: {e}\n')
        command = command[:3] + [str(HOME / 'session-standin.sh')] + command[4:]
    else:
        write_state(unit, state='failed', reason='unexpected command ' + ' '.join(command[:3]))
        return 3
    user = p.get('User', ['root'])[-1]
    pw = pwd.getpwnam(user)
    runtime = None
    if 'RuntimeDirectory' in p:
        runtime = Path('/run') / p['RuntimeDirectory'][-1]
        mode = int(p.get('RuntimeDirectoryMode', ['0755'])[-1], 8)
        if runtime.exists():
            subprocess.run(['rm', '-rf', '--', str(runtime)], check=True)
        runtime.mkdir(mode=mode)
        os.chown(runtime, pw.pw_uid, pw.pw_gid); os.chmod(runtime, mode)
    session = d / 'session'
    if session.exists():
        subprocess.run(['rm', '-rf', '--', str(session)], check=True)
    session.mkdir(mode=0o755); os.chown(session, pw.pw_uid, pw.pw_gid)
    (session / 'files').mkdir(mode=0o700); os.chown(session / 'files', pw.pw_uid, pw.pw_gid)
    (d / 'session.log').unlink(missing_ok=True)
    private = {}
    if p.get('PrivateTmp', ['no'])[-1] in ('yes', 'true', '1'):
        for t in ('/tmp', '/var/tmp'):
            parent = Path(t) / f'r3lf9-private-{unit}.service-{os.urandom(4).hex()}'
            parent.mkdir(mode=0o700)
            (parent / 'tmp').mkdir(mode=0o1777); os.chmod(parent / 'tmp', 0o1777)
            private[t] = str(parent / 'tmp')
    ensure_inaccessible()
    entries = plan_mounts(props, unit)
    (d / 'mounts.json').write_text(json.dumps(entries, indent=1))
    for c in cgroup_dirs(unit):
        c.mkdir(parents=True, exist_ok=True)
    env = {'PATH': '/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin', 'HOME': pw.pw_dir,
           'USER': pw.pw_name, 'LOGNAME': pw.pw_name, 'SHELL': pw.pw_shell or '/bin/sh',
           'LANG': 'C.UTF-8', 'INVOCATION_ID': os.urandom(16).hex()}
    if runtime:
        env['RUNTIME_DIRECTORY'] = str(runtime)
    for v in p.get('Environment', []):
        for item in v.split():
            k, _, val = item.partition('=')
            env[k] = val
    env['R3LF9_STATE'] = str(session)
    env['R3LF9_FILES'] = str(HOME / 'version' / 'desktop-files.py')
    env['R3LF9_HARNESS'] = str(HOME)
    groups = [g for v in p.get('SupplementaryGroups', []) for g in v.split()]
    bounding_empty = any(v == '' for v in p.get('CapabilityBoundingSet', []))
    nnp = p.get('NoNewPrivileges', ['no'])[-1] in ('yes', 'true', '1')
    netns = p.get('NetworkNamespacePath', [None])[-1]
    log = open(d / 'session.log', 'wb')
    os.chmod(d / 'session.log', 0o644)
    stdin_r, stdin_w = os.pipe()
    pid = os.fork()
    if pid == 0:
        try:
            os.setsid()
            for c in cgroup_dirs(unit):
                (c / 'cgroup.procs').write_text(str(os.getpid()))
            if netns:
                fd = os.open(netns, os.O_RDONLY | os.O_CLOEXEC)
                os.setns(fd, os.CLONE_NEWNET); os.close(fd)
            os.unshare(os.CLONE_NEWNS)
            mount(None, '/', None, MS_REC | MS_SLAVE)
            apply_mounts(entries, unit, private)
            drop_privileges(user, groups, bounding_empty, nnp)
            os.chdir('/')
            os.dup2(stdin_r, 0); os.close(stdin_r); os.close(stdin_w)
            os.dup2(log.fileno(), 1); os.dup2(log.fileno(), 2)
            os.execve(command[0], command, env)
        except BaseException as e:
            try:
                log.write(f'r3lf9 unit emulator: setup failed: {e!r}\n'.encode()); log.flush()
            finally:
                os._exit(127)
    os.close(stdin_r); os.close(stdin_w)
    write_state(unit, state='activating', pid=pid, runtime=str(runtime) if runtime else None,
                private=private, user=user, groups=groups, netns=netns, started=time.time())
    deadline = time.time() + float(p.get('TimeoutStartSec', ['45'])[-1])
    while time.time() < deadline:
        if (session / 'ready').exists():
            write_state(unit, state='active')
            return 0
        done, status = os.waitpid(pid, os.WNOHANG)
        if done:
            write_state(unit, state='failed', reason=f'session ended before ready ({status})')
            stop_unit(unit, keep_state=True)
            return 1
        time.sleep(0.05)
    write_state(unit, state='failed', reason='start timed out')
    stop_unit(unit, keep_state=True)
    return 1


def cgroup_pids(unit):
    pids = set()
    for c in cgroup_dirs(unit):
        try:
            pids |= {int(x) for x in (c / 'cgroup.procs').read_text().split()}
        except FileNotFoundError:
            pass
    return pids


def stop_unit(unit, keep_state=False):
    st = read_state(unit)
    for sig in (signal.SIGTERM, signal.SIGKILL):
        pids = cgroup_pids(unit)
        for pid in pids:
            try:
                os.kill(pid, sig)
            except ProcessLookupError:
                pass
        for _ in range(40):
            if not cgroup_pids(unit):
                break
            time.sleep(0.05)
    for c in cgroup_dirs(unit):
        try:
            c.rmdir()
        except OSError:
            pass
    if st.get('runtime'):
        subprocess.run(['rm', '-rf', '--', st['runtime']])
    for t, path in (st.get('private') or {}).items():
        subprocess.run(['rm', '-rf', '--', str(Path(path).parent)])
    if not keep_state:
        write_state(unit, state='inactive', stopped=time.time())
    return 0


def exec_in(unit, command):
    """COMMAND inside the running unit: as one of the unit's own processes would be."""
    st = read_state(unit)
    if st.get('state') != 'active':
        print(f'{unit} not active', file=sys.stderr)
        return 3
    pid = st['pid']
    for c in cgroup_dirs(unit):
        (c / 'cgroup.procs').write_text(str(os.getpid()))
    for kind, flag in (('net', os.CLONE_NEWNET), ('mnt', os.CLONE_NEWNS)):
        fd = os.open(f'/proc/{pid}/ns/{kind}', os.O_RDONLY | os.O_CLOEXEC)
        os.setns(fd, flag); os.close(fd)
    os.chdir('/')
    props = json.loads((STATE / unit / 'args.json').read_text())['properties']
    p = {}
    for k, v in props:
        p.setdefault(k, []).append(v)
    drop_privileges(st['user'], st.get('groups') or [], any(v == '' for v in p.get('CapabilityBoundingSet', [])),
                    p.get('NoNewPrivileges', ['no'])[-1] in ('yes', 'true', '1'))
    env = {'PATH': '/usr/local/bin:/usr/bin:/bin', 'HOME': '/home/cage', 'USER': st['user'], 'LANG': 'C.UTF-8'}
    for v in p.get('Environment', []):
        for item in v.split():
            k, _, val = item.partition('=')
            env[k] = val
    os.execve(command[0], command, env)


def main():
    if len(sys.argv) < 2:
        raise SystemExit(__doc__)
    cmd, rest = sys.argv[1], sys.argv[2:]
    if cmd == 'run':
        return run(rest)
    if cmd == 'stop':
        unit = rest[0].removesuffix('.service')
        return stop_unit(unit)
    if cmd == 'state':
        unit = rest[0].removesuffix('.service')
        print(read_state(unit).get('state', 'inactive'))
        return 0
    if cmd == 'exec':
        unit = rest[0].removesuffix('.service')
        assert rest[1] == '--'
        return exec_in(unit, rest[2:])
    raise SystemExit(f'unknown command {cmd}')


if __name__ == '__main__':
    sys.exit(main())
