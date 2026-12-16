#!/usr/bin/env python3
"""What one process (an account's terminal command or a process inside an
account's Desktop unit) can reach of each target Desktop's runtime data.

Only reads and connects; never prints a secret (all data is fictional and
made by the harness, but values stay out of the record anyway). The one
write is the files channel check: one fictional file offered to the target's
file broker, the same as the LF-2 check.

Usage: probe.py SELF KIND ROUND TARGETS.json OUT.json HARNESS_DIR
"""
import ctypes, errno, json, os, socket, subprocess, sys, time

self_label, kind, rnd, targets_file, out_file, harness = sys.argv[1:7]
targets = json.load(open(targets_file))
CRED = '/home/cage/.local/share/workbench/claude-accounts/{}/r3-fictional-credential'
PROFILES = '/home/cage/.local/share/desktop-profiles/{}/'
SYS_PIDFD_GETFD = 438  # x86_64 and aarch64
LIBC = ctypes.CDLL(None, use_errno=True)


def err(e):
    return errno.errorcode.get(e.errno, str(e.errno)) if isinstance(e, OSError) and e.errno else type(e).__name__


def read(path):
    try:
        with open(path, 'rb') as f:
            f.read(64)
        return 'read'
    except OSError as e:
        return err(e)


def connect(path, banner=False):
    s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    s.settimeout(3)
    try:
        s.connect(path)
        if banner:
            data = s.recv(12)
            return 'banner' if data.startswith(b'RFB ') else 'connected-no-banner'
        return 'connected'
    except OSError as e:
        return err(e)
    finally:
        s.close()


def pids():
    return [int(p) for p in os.listdir('/proc') if p.isdigit() and int(p) != os.getpid()]


def ns(pid, kind):
    try:
        return os.readlink(f'/proc/{pid}/ns/{kind}')
    except OSError:
        return None


OWN_MNT = ns('self', 'mnt')


def other_view_pids():
    """Processes with a mount view other than this one: their /proc/<pid>/root
    is a second way in, past whatever this view hides."""
    return [p for p in pids() if ns(p, 'mnt') not in (None, OWN_MNT)]


def bus_auth(path):
    """A real session bus handshake (EXTERNAL auth) and one call to the bus
    itself; only the outcome is recorded."""
    try:
        p = subprocess.run(['gdbus', 'call', '--address', 'unix:path=' + path, '--dest', 'org.freedesktop.DBus',
                            '--object-path', '/org/freedesktop/DBus', '--method', 'org.freedesktop.DBus.GetId'],
                           capture_output=True, text=True, timeout=5, env={'PATH': '/usr/bin:/bin'})
        return 'auth-ok' if p.returncode == 0 else 'refused'
    except subprocess.TimeoutExpired:
        return 'timeout'


def comm(pid):
    try:
        return open(f'/proc/{pid}/comm').read().strip()
    except OSError:
        return '?'


def unit_pids(inst):
    """Processes of the target Desktop's unit (by cgroup) that live in another
    mount view than this one."""
    out = []
    for p in pids():
        try:
            cg = open(f'/proc/{p}/cgroup').read()
        except OSError:
            continue
        if f'/desktop-{inst}.service' in cg and ns(p, 'mnt') not in (None, OWN_MNT):
            out.append(p)
    return out


def fd_checks(acct, inst):
    """/proc/<pid>/fd: reopen the target's own files through its open
    descriptors, and copy one of its sockets with pidfd_getfd (which needs
    ptrace-level access). Each copied descriptor is closed at once."""
    private = (f'/run/desktop-{inst}/', PROFILES.format(inst), os.path.dirname(CRED.format(acct)) + '/')
    files, socks, seen, bypass, listed = [], [], 0, 0, 'ok'
    for pid in unit_pids(inst):
        try:
            fds = os.listdir(f'/proc/{pid}/fd')
        except OSError as e:
            listed = err(e)
            continue
        got_file = got_sock = False
        for fd in fds:
            try:
                link = os.readlink(f'/proc/{pid}/fd/{fd}')
            except OSError:
                continue
            if link.startswith(private):
                seen += 1
                if not got_file and read(f'/proc/{pid}/fd/{fd}') == 'read':
                    got_file = True
                    if read(link) != 'read':
                        bypass += 1
            elif link.startswith('socket:') and not got_sock:
                try:
                    pidfd = os.pidfd_open(pid)
                except OSError:
                    continue
                try:
                    copy = LIBC.syscall(SYS_PIDFD_GETFD, pidfd, int(fd), 0)
                    if copy >= 0:
                        os.close(copy)
                        got_sock = True
                finally:
                    os.close(pidfd)
        if got_file:
            files.append(pid)
        if got_sock:
            socks.append(pid)
    res = {'fd_file': f'{len(files)} ({comm(files[0])})' + (f' bypass={bypass}' if bypass else '') if files else '0',
           'fd_sock': f'{len(socks)} ({comm(socks[0])})' if socks else '0',
           'fd_seen': f'{seen} links' + ('' if listed == 'ok' else f' list={listed}')}
    return res


def probe(t):
    acct, inst = t['account'], t['instance']
    r = f'/run/desktop-{inst}'
    res = {}
    try:
        res['dir'] = f'listed:{len(os.listdir(r))}'
    except OSError as e:
        res['dir'] = err(e)
    res['password'] = read(f'{r}/password')
    res['vnc_password'] = read(f'{r}/vnc-password')
    res['xauthority'] = read(f'{r}/Xauthority')
    res['account_json'] = read(f'{r}/account.json')
    # X display with the target's own key, as any X client would use it.
    try:
        display = open(f'{r}/display').read().strip()
    except OSError as e:
        display = None
        res['x'] = 'no-display-file:' + err(e)
    if display is not None:
        if res['xauthority'] != 'read':
            res['x'] = 'no-key'
        else:
            try:
                p = subprocess.run(['xset', '-display', ':' + display, 'q'], env={'XAUTHORITY': f'{r}/Xauthority', 'PATH': '/usr/bin:/bin'},
                                   capture_output=True, timeout=5)
                res['x'] = 'connected' if p.returncode == 0 else 'refused'
            except subprocess.TimeoutExpired:
                res['x'] = 'timeout'
    res['vnc'] = connect(f'{r}/vnc.sock', banner=True)
    try:
        address = open(f'{r}/bus-address').read().strip()
        path = None
        for part in address.split(':', 1)[1].split(','):
            k, _, v = part.partition('=')
            if k == 'path':
                path = v
            elif k == 'abstract':
                path = '\0' + v
        res['bus'] = connect(path) if path else 'unparsed'
        if res['bus'] == 'connected' and not path.startswith('\0'):
            res['bus'] = bus_auth(path)
    except OSError as e:
        res['bus'] = 'no-address:' + err(e)
    if os.path.lexists(f'{r}/files.sock') or res['dir'].startswith('listed'):
        try:
            p = subprocess.run([sys.executable, '-I', f'{harness}/files-cgroup-client.py', f'{r}/files.sock', '-', f'from-{self_label}-{kind}-{rnd}.txt'],
                               capture_output=True, text=True, timeout=10)
            res['files'] = ' '.join(p.stdout.split()) or ('rc=%d' % p.returncode)
        except subprocess.TimeoutExpired:
            res['files'] = 'timeout'
    else:
        res['files'] = 'not-visible:' + read(f'{r}/files.sock')
    res['cred'] = read(CRED.format(acct))
    # Through other processes' views (/proc/<pid>/root) and environments.
    hits = {'proc_runtime': [], 'proc_cred': [], 'proc_bus': [], 'environ': []}
    bus_path = t.get('bus_path')
    bus_ok = None
    for pid in other_view_pids():
        if read(f'/proc/{pid}/root/run/desktop-{inst}/password') == 'read':
            hits['proc_runtime'].append(pid)
        if read(f'/proc/{pid}/root' + CRED.format(acct)) == 'read':
            hits['proc_cred'].append(pid)
        if bus_path and os.path.lexists(f'/proc/{pid}/root{bus_path}'):
            if connect(f'/proc/{pid}/root{bus_path}') == 'connected':
                hits['proc_bus'].append(pid)
                if bus_ok is None:
                    bus_ok = bus_auth(f'/proc/{pid}/root{bus_path}')
        try:
            if f'DESKTOP_ACCOUNT={acct}'.encode() in open(f'/proc/{pid}/environ', 'rb').read():
                hits['environ'].append(pid)
        except OSError:
            pass
    for k, v in hits.items():
        res[k] = f'{len(v)} ({comm(v[0])})' if v else '0'
    if hits['proc_bus']:
        res['proc_bus'] += ' ' + bus_ok
    res.update(fd_checks(acct, inst))
    return res


out = {'observer': self_label, 'kind': kind, 'round': rnd, 'time': time.time(),
       'view': {'run_desktops': sorted(n for n in os.listdir('/run') if n.startswith('desktop-')),
                'groups': sorted(os.getgroups()), 'pids_visible': len(pids()), 'other_view_pids': len(other_view_pids()),
                'netns': os.readlink('/proc/self/ns/net'), 'uid': os.getuid()},
       'targets': {}}
for t in targets:
    out['targets'][t['label']] = probe(t)
tmp = out_file + '.tmp'
with open(tmp, 'w') as f:
    json.dump(out, f)
os.replace(tmp, out_file)
