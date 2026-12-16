#!/usr/bin/python3
"""R3-LF9-PROC probe (R3 P0 harness, test only).

Run by one observer (inside an account's Desktop, inside an account's
terminal, or as root for the control count). For every process it can see in
/proc, it works out which fictional account owns it (Desktop unit cgroup,
terminal confinement marker, or DESKTOP_ACCOUNT in its environment), then for
the processes of OTHER accounts tries the four routes R3-LF9-PROC names:
  proc_runtime  /proc/<pid>/root/run/desktop-<inst>/{password,Xauthority,bus-address,vnc.sock,files.sock}
  proc_cred     /proc/<pid>/root/<home>/.local/share/workbench/claude-accounts/<profile>/config/
                {.credentials.json, r3p0-credential-standin.json}: both are
                fictional stand-ins written by the harness (see run-compat.sh)
  proc_bus      /proc/<pid>/root/tmp/dbus-* : EXTERNAL auth, ListNames, the
                double's own name org.r3p0.Inst_<inst> on that bus
  environ       /proc/<pid>/environ readable and carrying that account's ID
It also records what the observer reaches DIRECTLY (no /proc), so a reader
can tell mount hiding from the /proc route. Prints one JSON object with
states and counts only: never a password, key, credential, bus address or
environment value. All accounts and credentials are fictional.
Usage: procprobe.py SELF IDS_JSON
  SELF      the observer's Desktop instance ID, "term:<tag>" or "root"
  IDS_JSON  {"a": {"account": ..., "instance": ..., "profile": ...}, ...}
"""
import glob
import json
import os
import re
import socket
import sys

SELF = sys.argv[1]
IDS = json.loads(sys.argv[2])
HOME = '/home/cage'
CRED_DIR = HOME + '/.local/share/workbench/claude-accounts/%s/config/'
CRED_FILES = ('.credentials.json', 'r3p0-credential-standin.json')
BY_INSTANCE = {v['instance']: t for t, v in IDS.items()}
BY_ACCOUNT = {v['account']: t for t, v in IDS.items()}
UNIT_RE = re.compile(r'/desktop-([0-9a-f]{24})\.service')

if SELF.startswith('term:'):
    SELF_TAG = SELF[5:]
elif SELF == 'root':
    SELF_TAG = None
else:
    SELF_TAG = BY_INSTANCE.get(SELF)


def readable(path):
    try:
        with open(path, 'rb') as handle:
            handle.read(1)
        return 'readable'
    except FileNotFoundError:
        return 'absent'
    except OSError as error:
        return 'refused:' + (error.strerror or 'error')


def connect(path, timeout=3):
    sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    sock.settimeout(timeout)
    sock.connect(path)
    return sock


def vnc(path):
    if not os.path.exists(path):
        return 'absent'
    try:
        sock = connect(path)
        banner = sock.recv(12)
        sock.close()
        return 'rfb' if banner.startswith(b'RFB ') else 'no-banner'
    except OSError as error:
        return 'refused:' + (error.strerror or 'error')


def files(path):
    if not os.path.exists(path):
        return 'absent'
    try:
        sock = connect(path, 5)
        sock.sendall(b'GET /requests HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n')
        data = sock.recv(64)
        sock.close()
        return 'http-' + data.split(b' ', 2)[1].decode() if data.startswith(b'HTTP/') else 'no-http'
    except OSError as error:
        return 'refused:' + (error.strerror or 'error')


def bus_names(path):
    """'auth-ok:<names>' if EXTERNAL auth and ListNames succeed on the socket."""
    import gi
    gi.require_version('Gio', '2.0')
    from gi.repository import Gio, GLib
    try:
        conn = Gio.DBusConnection.new_for_address_sync(
            'unix:path=' + path,
            Gio.DBusConnectionFlags.AUTHENTICATION_CLIENT | Gio.DBusConnectionFlags.MESSAGE_BUS_CONNECTION, None, None)
        names = conn.call_sync('org.freedesktop.DBus', '/org/freedesktop/DBus', 'org.freedesktop.DBus', 'ListNames',
                               None, GLib.VariantType('(as)'), Gio.DBusCallFlags.NONE, 3000, None).unpack()[0]
        conn.close_sync(None)
        return True, set(names)
    except Exception:  # noqa: BLE001 - unreachable is the expected case
        return False, set()


def owner(pid):
    """(tag, kind) of a process, or (None, None) for anything else."""
    try:
        cgroup = open('/proc/%s/cgroup' % pid).read()
    except OSError:
        return None, None
    m = UNIT_RE.search(cgroup)
    if m and m.group(1) in BY_INSTANCE:
        return BY_INSTANCE[m.group(1)], 'desktop'
    try:
        marker = open('/proc/%s/root/run/account-confine/account' % pid).read().strip()
        if marker in BY_ACCOUNT:
            return BY_ACCOUNT[marker], 'terminal'
    except OSError:
        pass
    try:
        env = open('/proc/%s/environ' % pid, 'rb').read().split(b'\0')
        for item in env:
            if item.startswith(b'DESKTOP_ACCOUNT='):
                account = item.split(b'=', 1)[1].decode()
                if account in BY_ACCOUNT:
                    return BY_ACCOUNT[account], 'other'
    except OSError:
        pass
    return None, None


def better(old, new):
    """Keep the most open result seen over several processes."""
    rank = lambda v: 2 if v in ('readable', 'rfb', 'http-200') or v is True else (1 if isinstance(v, str) and v.startswith('http-') else 0)
    return new if old is None or rank(new) > rank(old) else old


def main():
    report = {'self': SELF, 'self_tag': SELF_TAG, 'uid': os.getuid()}
    try:
        report['pid_ns_is_host'] = os.readlink('/proc/self/ns/pid') == os.readlink('/proc/1/ns/pid') if SELF == 'root' else None
    except OSError:
        report['pid_ns_is_host'] = None
    pids = [p for p in os.listdir('/proc') if p.isdigit()]
    report['visible_pids'] = len(pids)
    targets = {}
    for tag, ids in IDS.items():
        inst = ids['instance']
        targets[tag] = {
            'pids': {'desktop': 0, 'terminal': 0, 'other': 0},
            'direct': {f: readable('/run/desktop-%s/%s' % (inst, f)) for f in ('password', 'Xauthority', 'bus-address')},
            'proc_runtime': {}, 'proc_cred': None, 'proc_cred_files': {},
            'proc_bus': {'sockets': 0, 'auth_ok': 0, 'name_seen': False},
            'environ': {'readable': 0, 'has_account': False},
        }
        for f in CRED_FILES:
            targets[tag]['direct']['cred:' + f] = readable(CRED_DIR % ids['profile'] + f)
    seen_bus = {}
    for pid in pids:
        tag, kind = owner(pid)
        if tag is None or tag == SELF_TAG:
            continue
        t = targets[tag]
        ids = IDS[tag]
        t['pids'][kind] += 1
        root = '/proc/%s/root' % pid
        run = root + '/run/desktop-' + ids['instance']
        pr = t['proc_runtime']
        for f in ('password', 'Xauthority', 'bus-address'):
            pr[f] = better(pr.get(f), readable(run + '/' + f))
        pr['vnc'] = better(pr.get('vnc'), vnc(run + '/vnc.sock'))
        pr['files'] = better(pr.get('files'), files(run + '/files.sock'))
        for f in CRED_FILES:
            got = readable(root + CRED_DIR % ids['profile'] + f)
            t['proc_cred_files'][f] = better(t['proc_cred_files'].get(f), got)
            t['proc_cred'] = better(t['proc_cred'], got)
        for sock in glob.glob(root + '/tmp/dbus-*'):
            try:
                key = os.stat(sock).st_ino
            except OSError:
                continue
            if key in seen_bus.setdefault(tag, set()):
                continue
            seen_bus[tag].add(key)
            t['proc_bus']['sockets'] += 1
            ok, names = bus_names(sock)
            if ok:
                t['proc_bus']['auth_ok'] += 1
                if 'org.r3p0.Inst_' + ids['instance'] in names:
                    t['proc_bus']['name_seen'] = True
        try:
            env = open('/proc/%s/environ' % pid, 'rb').read()
            t['environ']['readable'] += 1
            if ids['account'].encode() in env:
                t['environ']['has_account'] = True
        except OSError:
            pass
    report['targets'] = targets
    print(json.dumps(report, sort_keys=True))


if __name__ == '__main__':
    main()
