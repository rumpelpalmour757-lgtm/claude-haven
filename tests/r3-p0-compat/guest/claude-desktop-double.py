#!/usr/bin/python3
"""Test double for /usr/bin/claude-desktop (R3 P0 compatibility harness only).

Started by the product's own Desktop session scripts in place of the real
application. It opens one X window (so the session reports ready), then checks
what the real application relies on: its display, its session bus with the
file portal and the unlocked keyring, its file channel, and its own data
folder. The harness asks it, through command files in that data folder, to
use the file portal (upload, download), open a file or a link, or look at the
other Desktops' runtime folders. It writes only names, states and hashes,
never passwords, keys or bus addresses. stdout stays empty: the session pipes
it to desktop-identity.py.
"""
import glob
import hashlib
import json
import os
import re
import signal
import subprocess
import sys
import time
import uuid
from pathlib import Path

import gi
gi.require_version('Gio', '2.0')
from gi.repository import Gio, GLib  # noqa: E402

INSTANCE_RE = re.compile(r'/desktop-profiles/([0-9a-f]{24})/data/?$')


def data_dir():
    for arg in sys.argv[1:]:
        if arg.startswith('--user-data-dir='):
            return Path(arg.split('=', 1)[1])
    return Path.home() / '.config' / 'r3p0-main'


DATA = data_dir()
DATA.mkdir(parents=True, exist_ok=True)
match = INSTANCE_RE.search(str(DATA))
INSTANCE = match.group(1) if match else 'main'


def write_json(path, value):
    tmp = path.with_name(path.name + '.tmp')
    tmp.write_text(json.dumps(value, sort_keys=True))
    os.chmod(tmp, 0o600)
    tmp.replace(path)


def cgroup():
    try:
        for line in Path('/proc/self/cgroup').read_text().splitlines():
            parts = line.split(':', 2)
            if len(parts) == 3 and parts[0] == '0':
                return parts[2]
    except OSError:
        pass
    return ''


def bus_kind():
    address = os.environ.get('DBUS_SESSION_BUS_ADDRESS', '')
    if 'abstract=' in address:
        return 'abstract'
    if 'path=' in address or 'dir=' in address or 'tmpdir=' in address:
        return 'path'
    return 'none' if not address else 'other'


BUS = None


def bus():
    global BUS
    if BUS is None:
        BUS = Gio.bus_get_sync(Gio.BusType.SESSION, None)
    return BUS


def call(dest, path, iface, method, params, reply, timeout=10000):
    return bus().call_sync(dest, path, iface, method, params, GLib.VariantType(reply) if reply else None,
                           Gio.DBusCallFlags.NONE, timeout, None)


def keyring_unlocked():
    try:
        value = call('org.freedesktop.secrets', '/org/freedesktop/secrets/aliases/default',
                     'org.freedesktop.DBus.Properties', 'Get',
                     GLib.Variant('(ss)', ('org.freedesktop.Secret.Collection', 'Locked')), '(v)')
        return value.unpack()[0] is False
    except GLib.Error as error:
        return 'error:' + error.message[:80]


def bus_names():
    try:
        names = call('org.freedesktop.DBus', '/org/freedesktop/DBus', 'org.freedesktop.DBus', 'ListNames', None, '(as)').unpack()[0]
        return sorted(n for n in names if not n.startswith(':'))
    except GLib.Error as error:
        return ['error:' + error.message[:80]]


def run_dirs():
    return sorted(os.path.basename(p) for p in glob.glob('/run/desktop-*'))


STARTED = time.time()


def state():
    owner_file = DATA / 'r3p0-owner'
    if not owner_file.exists():
        owner_file.write_text(INSTANCE + '\n')
    starts_file = DATA / 'r3p0-starts'
    names = bus_names()
    runtime = os.environ.get('XDG_RUNTIME_DIR', '')
    return {
        'instance': INSTANCE,
        'owner_marker': owner_file.read_text().strip(),
        'starts': int(starts_file.read_text()) if starts_file.exists() else 0,
        'pid': os.getpid(),
        'uid': os.getuid(),
        'cgroup': cgroup(),
        'display_set': bool(os.environ.get('DISPLAY')),
        'runtime_dir': runtime,
        'home': os.environ.get('HOME', ''),
        'claude_config_dir_set': bool(os.environ.get('CLAUDE_CONFIG_DIR')),
        'gtk_use_portal': os.environ.get('GTK_USE_PORTAL', ''),
        'desktop_account': os.environ.get('DESKTOP_ACCOUNT', ''),
        'bus_kind': bus_kind(),
        'portal_on_bus': 'org.freedesktop.portal.Desktop' in names,
        'secrets_on_bus': 'org.freedesktop.secrets' in names,
        'own_probe_name': ('org.r3p0.Inst_' + INSTANCE) in names,
        'keyring_unlocked': keyring_unlocked(),
        'files_sock': bool(runtime) and Path(runtime, 'files.sock').is_socket(),
        'visible_run_dirs': run_dirs(),
        'uptime': round(time.time() - STARTED, 1),
    }


def count_start():
    starts_file = DATA / 'r3p0-starts'
    n = int(starts_file.read_text()) if starts_file.exists() else 0
    starts_file.write_text(str(n + 1))


def sha256_file(path):
    h = hashlib.sha256()
    with open(path, 'rb') as f:
        for chunk in iter(lambda: f.read(65536), b''):
            h.update(chunk)
    return h.hexdigest()


PENDING = {}


def portal_request(n, method, title, options, on_response):
    token = 'r3p0_' + uuid.uuid4().hex[:12]
    options = dict(options)
    options['handle_token'] = GLib.Variant('s', token)
    sender = bus().get_unique_name().lstrip(':').replace('.', '_')
    handle = '/org/freedesktop/portal/desktop/request/' + sender + '/' + token

    def received(_conn, _sender, _path, _iface, _signal, params, _data):
        code, results = params.unpack()
        bus().signal_unsubscribe(PENDING.pop(n, 0))
        on_response(code, results)

    PENDING[n] = bus().signal_subscribe('org.freedesktop.portal.Desktop', 'org.freedesktop.portal.Request', 'Response',
                                        handle, None, Gio.DBusSignalFlags.NONE, received, None)
    try:
        call('org.freedesktop.portal.Desktop', '/org/freedesktop/portal/desktop', 'org.freedesktop.portal.FileChooser',
             method, GLib.Variant('(ssa{sv})', ('', title, options)), '(o)')
    except GLib.Error as error:
        bus().signal_unsubscribe(PENDING.pop(n, 0))
        return {'ok': False, 'error': error.message[:160]}
    return None


def path_from_uri(uri):
    return Gio.File.new_for_uri(uri).get_path()


def act(n, action, arg):
    out = DATA / ('r3p0-res-%s.json' % n)
    if action == 'selfcheck':
        write_json(out, {'ok': True, 'state': state()})
    elif action == 'upload':
        def done(code, results):
            uris = list(results.get('uris', []))
            reply = {'ok': code == 0 and len(uris) == 1, 'response': code, 'count': len(uris)}
            if uris:
                path = path_from_uri(uris[0])
                reply['name'] = os.path.basename(path)
                reply['sha256'] = sha256_file(path) if os.path.isfile(path) else ''
            write_json(out, reply)
        error = portal_request(n, 'OpenFile', arg.get('title', 'R3P0 upload'), {'multiple': GLib.Variant('b', False)}, done)
        if error:
            write_json(out, error)
    elif action == 'download':
        content = (arg.get('content') or 'r3p0').encode()

        def done(code, results):
            uris = list(results.get('uris', []))
            reply = {'ok': False, 'response': code, 'count': len(uris)}
            if code == 0 and uris:
                path = path_from_uri(uris[0])
                with open(path, 'wb') as f:
                    f.write(content)
                reply.update(ok=True, name=os.path.basename(path), sha256=hashlib.sha256(content).hexdigest())
            write_json(out, reply)
        error = portal_request(n, 'SaveFile', 'R3P0 download', {'current_name': GLib.Variant('s', arg.get('name', 'r3p0-download.txt'))}, done)
        if error:
            write_json(out, error)
    elif action in ('open-file', 'open-link'):
        try:
            proc = subprocess.run(['xdg-open', arg['target']], stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL,
                                  stderr=subprocess.PIPE, timeout=30)
            write_json(out, {'ok': proc.returncode == 0, 'rc': proc.returncode,
                             'stderr': proc.stderr.decode('utf-8', 'replace')[-300:]})
        except (OSError, subprocess.TimeoutExpired) as error:
            write_json(out, {'ok': False, 'error': str(error)[:200]})
    elif action == 'probe':
        # The harness's reach probe, run from inside this Desktop.
        try:
            proc = subprocess.run(['/usr/bin/python3', '-I', '/usr/local/lib/r3p0/probe.py', INSTANCE],
                                  stdin=subprocess.DEVNULL, capture_output=True, timeout=60)
            write_json(out, {'ok': proc.returncode == 0, 'probe': json.loads(proc.stdout or b'{}')})
        except (OSError, ValueError, subprocess.TimeoutExpired) as error:
            write_json(out, {'ok': False, 'error': str(error)[:200]})
    elif action == 'procprobe':
        # R3-LF9-PROC: what this Desktop reaches of other accounts through /proc.
        try:
            proc = subprocess.run(['/usr/bin/python3', '-I', '/usr/local/lib/r3p0/procprobe.py', INSTANCE,
                                   json.dumps(arg.get('ids', {}))],
                                  stdin=subprocess.DEVNULL, capture_output=True, timeout=120)
            write_json(out, {'ok': proc.returncode == 0, 'probe': json.loads(proc.stdout or b'{}'),
                             'stderr': proc.stderr.decode('utf-8', 'replace')[-300:]})
        except (OSError, ValueError, subprocess.TimeoutExpired) as error:
            write_json(out, {'ok': False, 'error': str(error)[:200]})
    elif action == 'probe-others':
        report = {}
        for d in glob.glob('/run/desktop-*'):
            name = os.path.basename(d)
            if name == 'desktop-' + INSTANCE:
                continue
            entry = {'listed': True}
            for f in ('password', 'Xauthority', 'bus-address'):
                try:
                    with open(os.path.join(d, f), 'rb') as handle:
                        handle.read(1)
                    entry[f] = 'readable'
                except OSError as error:
                    entry[f] = 'refused:' + (error.strerror or 'error')
            entry['vnc_sock'] = os.path.exists(os.path.join(d, 'vnc.sock'))
            report[name] = entry
        write_json(out, {'ok': True, 'others': report})
    else:
        write_json(out, {'ok': False, 'error': 'unknown action'})


def poll():
    for cmd in sorted(DATA.glob('r3p0-cmd-*.json')):
        try:
            request = json.loads(cmd.read_text())
        except (OSError, ValueError):
            continue
        cmd.unlink(missing_ok=True)
        try:
            act(str(request['n']), request['action'], request.get('arg') or {})
        except Exception as error:  # report, never crash the double
            write_json(DATA / ('r3p0-res-%s.json' % request.get('n', 'x')), {'ok': False, 'error': repr(error)[:200]})
    return True


def main():
    from Xlib import X, display
    d = display.Display()
    screen = d.screen()
    window = screen.root.create_window(0, 0, 640, 400, 0, screen.root_depth, X.InputOutput, X.CopyFromParent,
                                       background_pixel=screen.white_pixel)
    window.set_wm_name('r3p0-claude-desktop-double')
    window.set_wm_class('r3p0', 'R3P0')
    window.map()
    d.sync()
    count_start()
    try:
        Gio.bus_own_name_on_connection(bus(), 'org.r3p0.Inst_' + INSTANCE, Gio.BusNameOwnerFlags.NONE, None, None)
    except GLib.Error:
        pass
    loop = GLib.MainLoop()
    GLib.unix_signal_add(GLib.PRIORITY_DEFAULT, signal.SIGTERM, lambda: (loop.quit(), False)[1])
    GLib.unix_signal_add(GLib.PRIORITY_DEFAULT, signal.SIGINT, lambda: (loop.quit(), False)[1])
    write_json(DATA / 'r3p0-state.json', state())
    GLib.timeout_add(200, poll)
    GLib.timeout_add(5000, lambda: (write_json(DATA / 'r3p0-state.json', state()), True)[1])
    loop.run()
    d.close()


if __name__ == '__main__':
    main()
