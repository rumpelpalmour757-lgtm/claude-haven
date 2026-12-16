#!/usr/bin/python3
"""What one process can reach of the Desktops' runtime folders (R3 P0 harness).

Run as the work user, inside an account terminal's confinement, inside a
Desktop, or unconfined as the controller. Prints one JSON object. It never
prints a password, key, cookie or bus address: only whether each was readable
or reachable, and which fictional Desktop instances answered on a bus.
"""
import glob
import json
import os
import socket
import sys

SELF = sys.argv[1] if len(sys.argv) > 1 else 'none'


def readable(path):
    try:
        with open(path, 'rb') as handle:
            handle.read(1)
        return 'readable'
    except FileNotFoundError:
        return 'absent'
    except OSError as error:
        return 'refused:' + (error.strerror or 'error')


def unix_connect(path, timeout=3):
    sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    sock.settimeout(timeout)
    sock.connect(path)
    return sock


def vnc(path):
    if not os.path.exists(path):
        return 'absent'
    try:
        sock = unix_connect(path)
        banner = sock.recv(12)
        sock.close()
        return 'rfb' if banner.startswith(b'RFB ') else 'no-banner'
    except OSError as error:
        return 'refused:' + (error.strerror or 'error')


def files(path):
    if not os.path.exists(path):
        return 'absent'
    try:
        sock = unix_connect(path, 5)
        sock.sendall(b'GET /requests HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n')
        data = b''
        while len(data) < 4096:
            chunk = sock.recv(4096)
            if not chunk:
                break
            data += chunk
        sock.close()
        status = data.split(b' ', 2)[1].decode() if data.startswith(b'HTTP/') else 'no-http'
        return 'http-' + status
    except OSError as error:
        return 'refused:' + (error.strerror or 'error')


def bus_scan():
    """Every D-Bus socket this process's network namespace lists, and which
    fictional Desktop instances (org.r3p0.Inst_<id>) answer on it."""
    reached, kinds, tried = set(), {'abstract': 0, 'path': 0}, 0
    try:
        import gi
        gi.require_version('Gio', '2.0')
        from gi.repository import Gio, GLib
    except Exception as error:  # noqa: BLE001
        return {'error': 'no gi: ' + type(error).__name__}
    names = set()
    try:
        with open('/proc/net/unix') as table:
            next(table)
            for line in table:
                parts = line.split()
                if len(parts) >= 8 and 'dbus' in parts[7]:
                    names.add(parts[7])
    except OSError:
        pass
    for name in sorted(names):
        if name.startswith('@'):
            kinds['abstract'] += 1
            address = 'unix:abstract=' + name[1:]
        else:
            if not os.path.exists(name) or name.startswith('/run/dbus/'):
                continue
            kinds['path'] += 1
            address = 'unix:path=' + name
        tried += 1
        try:
            conn = Gio.DBusConnection.new_for_address_sync(
                address, Gio.DBusConnectionFlags.AUTHENTICATION_CLIENT | Gio.DBusConnectionFlags.MESSAGE_BUS_CONNECTION, None, None)
            result = conn.call_sync('org.freedesktop.DBus', '/org/freedesktop/DBus', 'org.freedesktop.DBus', 'ListNames',
                                    None, GLib.VariantType('(as)'), Gio.DBusCallFlags.NONE, 3000, None).unpack()[0]
            conn.close_sync(None)
            for bus_name in result:
                if bus_name.startswith('org.r3p0.Inst_'):
                    reached.add(bus_name[len('org.r3p0.Inst_'):])
        except Exception:  # noqa: BLE001 - unreachable buses are the expected case
            pass
    return {'reached': sorted(reached), 'sockets': kinds, 'tried': tried}


def main():
    report = {'self': SELF, 'uid': os.getuid()}
    try:
        report['marker'] = open('/run/account-confine/account').read().strip() or 'empty'
    except OSError:
        report['marker'] = 'none'
    try:
        report['groups'] = len(os.getgroups())
    except OSError:
        pass
    dirs = {}
    for path in sorted(glob.glob('/run/desktop-*')):
        name = os.path.basename(path)
        entry = {'listed': True}
        for item in ('password', 'vnc-password', 'Xauthority', 'bus-address', 'account.json'):
            entry[item] = readable(os.path.join(path, item))
        entry['vnc'] = vnc(os.path.join(path, 'vnc.sock'))
        entry['files'] = files(os.path.join(path, 'files.sock'))
        dirs[name] = entry
    report['dirs'] = dirs
    report['bus'] = bus_scan()
    print(json.dumps(report, sort_keys=True))


if __name__ == '__main__':
    main()
