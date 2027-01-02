#!/usr/bin/env python3
"""Optional local PF policy for the dedicated macOS account.

Only a deliberate admin setup edits the stock boot configuration. Never reload
the main ruleset or flush states on a working Mac. Both setup and removal take
effect on reboot. The root broker and unprivileged clients check independently.
Apple TN3165: PF is not a public product API. This covers UID-owned TCP/UDP
sockets, not lookups performed by the shared mDNSResponder or other helpers.
"""
import argparse
import errno
import hashlib
import ipaddress
import os
from pathlib import Path
import plistlib
import re
import socket
import stat
import subprocess
import sys
import tempfile

USER = 'havenprotected'
DESCRIPTION = 'Claude Haven dedicated account'
PF = '/sbin/pfctl'
CONF = Path('/private/etc/pf.conf')
LABEL = 'org.claudehaven.enable-pf'
JOB = Path('/Library/LaunchDaemons') / (LABEL + '.plist')
# PF references are tied to a boot. On removal the job goes away on disk.
# Never disable PF or release a reference that could belong to another app.
JOB_BYTES = plistlib.dumps({'Label': LABEL, 'ProgramArguments': [PF, '-E'], 'RunAtLoad': True})
ANCHOR = 'haven_protected'
STOCK = [x + b' "com.apple/*"' for x in
         (b'scrub-anchor', b'nat-anchor', b'rdr-anchor', b'dummynet-anchor', b'anchor')]
STOCK.append(b'load anchor "com.apple" from "/etc/pf.anchors/com.apple"')
ERRORS = (OSError, ValueError, KeyError, subprocess.SubprocessError)


def _run(*args, data=b''):
    return subprocess.run(args, input=data, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                          cwd='/', check=True, timeout=5, env={'PATH': '/usr/bin:/bin:/usr/sbin:/sbin',
                                                            'LC_ALL': 'C'}).stdout


# Deliberately scoped to one supervisor process. Never persist addresses or
# carry a cross-boot network identifier in the listener's approval stream.
_NETWORK_KEY = os.urandom(16)


def _unicast(raw, version, *, gateway=False):
    try:
        ip = ipaddress.ip_address(raw.decode('ascii'))
    except ValueError:
        return None
    if (ip.version != version or ip.is_unspecified or ip.is_loopback or ip.is_multicast
            or (ip.is_link_local and not (gateway and version == 6))
            or (version == 4 and ip.is_reserved) or (version == 6 and ip.ipv4_mapped)):
        return None
    return ip.packed


def _uplinks(cards, routes):
    # USB tethering, Wi-Fi and Ethernet use en*. Cellular data can also be
    # point-to-point. Ignore utun, loopback, peer-to-peer and virtual bridges.
    point_to_point, addresses, temporary = {}, {}, {}
    for block in re.split(rb'(?m)(?=^[^\s:]+: flags=)', cards):
        entry = re.match(rb'((?:en|pdp_ip|wwan)\d+): flags=[\da-fA-F]+<([^>\r\n]+)>', block)
        if not entry:
            continue
        name, flags = entry[1], entry[2].split(b',')
        if name in point_to_point:
            return None
        point_to_point[name] = not name.startswith(b'en') and b'POINTOPOINT' in flags
        if b'UP' not in flags or b'RUNNING' not in flags or b'LOOPBACK' in flags:
            continue
        status = re.findall(rb'(?m)^\s*status:\s*(\S+)', block)
        if status != [b'active'] and (status or not point_to_point[name]):
            continue
        for row in block.splitlines():
            fields = row.split()
            if len(fields) < 2 or fields[0] not in (b'inet', b'inet6'):
                continue
            if {b'tentative', b'duplicated', b'deprecated', b'detached'}.intersection(fields):
                continue
            version = 4 if fields[0] == b'inet' else 6
            ip = _unicast(fields[1], version)
            if ip:
                # IPv6 privacy addresses rotate independently of the uplink.
                if version == 6 and b'temporary' in fields:
                    temporary.setdefault((name, version), set()).add(ip[:8])
                else:
                    addresses.setdefault((name, version), set()).add(ip)

    paths = set()
    version = column = None
    for row in routes.splitlines():
        fields = row.split()
        if row.strip() in (b'Internet:', b'Internet6:'):
            version, column = (4 if row.strip() == b'Internet:' else 6), None
        elif fields[:3] == [b'Destination', b'Gateway', b'Flags']:
            column = fields.index(b'Netif') if b'Netif' in fields else None
        elif version and column and len(fields) > column and fields[0] in (
                b'default', b'0.0.0.0/0' if version == 4 else b'::/0'):
            name, flags = fields[column], fields[2]
            local = addresses.get((name, version)) or temporary.get((name, version))
            if not local or b'U' not in flags or b'R' in flags or b'B' in flags:
                continue
            raw, sep, scope = fields[1].partition(b'%')
            gateway = _unicast(raw, version, gateway=True)
            if sep and scope != name:
                continue
            if point_to_point[name] and re.fullmatch(rb'link#[1-9]\d*', fields[1]):
                gateway = raw
            if gateway:
                paths.add((name, version, gateway, tuple(sorted(local))))
    # Routers withdraw and announce IPv6 again all the time. With an IPv4 default that is not a handover.
    paths = {path for path in paths if path[1] == 4} or paths
    if paths:
        return hashlib.blake2s(repr(sorted(paths)).encode('ascii'), key=_NETWORK_KEY, digest_size=16).digest()
    return None


def network_token():
    """Local uplink hint only. Public egress still requires a separate check."""
    if sys.platform == 'darwin':
        try:
            return _uplinks(_run('/sbin/ifconfig', '-a'), _run('/usr/sbin/netstat', '-rn'))
        except ERRORS:
            pass
    return None


def _rules(uid):
    if type(uid) is not int or not 501 <= uid < 60000:
        raise ValueError
    # quick stops evaluation in the parent too. No pass on any external adapter.
    return (f'pass out quick on lo0 inet proto tcp from any to 127.0.0.1 port = 17991 user = {uid}\n'
            f'block drop out quick proto tcp all user = {uid}\n'
            f'block drop out quick proto udp all user = {uid}\n').encode('ascii')


def _uid():
    import pwd
    entry = pwd.getpwnam(USER)
    uid = entry.pw_uid
    _rules(uid)
    if entry.pw_name != USER or entry.pw_gecos != DESCRIPTION or pwd.getpwuid(uid).pw_name != USER:
        raise PermissionError
    # Reject a network account, duplicate UID, or membership in admin/wheel.
    users = _run('/usr/bin/dscl', '.', '-list', '/Users', 'UniqueID').splitlines()
    names = [row.split()[0] for row in users if row.split()[-1:] == [str(uid).encode()]]
    groups = {int(g) for g in _run('/usr/bin/id', '-G', USER).split()}
    if names != [USER.encode()] or entry.pw_gid not in groups or groups & {0, 80}:
        raise PermissionError
    return uid


def _client_identity():
    if sys.platform != 'darwin':
        raise PermissionError
    uid = _uid()
    if uid != os.getuid() or uid != os.geteuid() or set(os.getgroups()) & {0, 80}:
        raise PermissionError
    return uid


def _edit(content, uid, install):
    # An inline anchor keeps the update to pf.conf atomic and self-contained.
    block = b'anchor "haven_protected" {\n' + _rules(uid) + b'}\n'
    if not install:
        if content.count(block) != 1:
            raise ValueError
        original = content.replace(block, b'')
        if _edit(original, uid, True) != content:
            raise ValueError
        return original
    lines = content.splitlines(keepends=True)
    commands = [(i, b' '.join(line.split())) for i, line in enumerate(lines)
                if line.strip() and not line.lstrip().startswith(b'#')]
    # Do not guess ordering with a custom skip, NAT, include or allow rule.
    if [cmd for _, cmd in commands] != STOCK or b'\\' in content or b'\x00' in content:
        raise ValueError
    lines.insert(commands[-2][0], block)
    return b''.join(lines)


def _trusted(path, directory=False):
    info = path.lstat()
    expected = stat.S_ISDIR(info.st_mode) if directory else stat.S_ISREG(info.st_mode) and info.st_nlink == 1
    if not expected or info.st_uid != 0 or info.st_mode & 0o022:
        raise PermissionError
    return info


def _read(path):
    _trusted(path.parent, directory=True)
    _trusted(path)
    return path.read_bytes()


def _installed(uid):
    return bool(_edit(_read(CONF), uid, False)) and _read(JOB) == JOB_BYTES


def _matches(status, root, loaded, parsed):
    def lines(text):
        return [b' '.join(line.split()) for line in text.splitlines() if line.strip()]
    # Use the running OS's own pretty-printer on both expected and actual rules.
    # macOS pfctl -sr also lists the stock fragmentation hook. It has no
    # filter action. Continue to reject any earlier pass, block or filter anchor.
    filters = lines(root)
    if filters[:1] == [b'scrub-anchor "com.apple/*" all fragment reassemble']:
        filters.pop(0)
    expected = lines(parsed)
    return bool(re.search(rb'^Status:\s+Enabled\b', status, re.M)
                and filters[:1] == [b'anchor "haven_protected" all']
                and len(expected) == 3 and expected == lines(loaded))


def verify():
    """Root broker, before opening a listener and during each recheck."""
    if sys.platform != 'darwin' or os.geteuid() != 0:
        return False
    try:
        uid = _uid()
        return _installed(uid) and _matches(
            _run(PF, '-s', 'info'), _run(PF, '-s', 'rules'),
            _run(PF, '-a', ANCHOR, '-s', 'rules'), _run(PF, '-nv', '-f', '-', data=_rules(uid)))
    except ERRORS:
        return False


def _blocked(family, proto):
    # A closed destination is not evidence of filtering. Hold a real listener
    # open and send only to this machine. Never infer denial from bind failures.
    host = '127.0.0.1' if family == socket.AF_INET else '::1'
    with socket.socket(family, proto) as listener, socket.socket(family, proto) as client:
        listener.bind((host, 0))
        address = listener.getsockname()
        if address[1] == 17991:
            return False
        if proto == socket.SOCK_STREAM:
            listener.listen(1)
        client.settimeout(0.25)
        listener.settimeout(0.25)
        try:
            client.connect(address)
            if proto == socket.SOCK_STREAM:
                return False
            client.send(b'H')
            listener.recv(1)
            return False
        except (TimeoutError, socket.timeout):
            return True
        except OSError as exc:
            return exc.errno in (errno.EPERM, errno.EACCES, errno.EHOSTUNREACH)


def check():
    """Unprivileged dedicated client. Fail closed on bypass or unreadable state."""
    try:
        return _installed(_client_identity()) and all(
            _blocked(family, proto) for family in (socket.AF_INET, socket.AF_INET6)
            for proto in (socket.SOCK_STREAM, socket.SOCK_DGRAM))
    except ERRORS:
        return False


def _write(path, data, previous=None):
    _trusted(path.parent, directory=True)
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as fp:
        temporary = Path(fp.name)
        try:
            fp.write(data)
            fp.flush()
            os.fsync(fp.fileno())
            if previous is None:
                os.fchmod(fp.fileno(), 0o644)
                os.link(temporary, path)  # no clobber, including dangling symlinks
            else:
                info = _trusted(path)
                if _read(path) != previous:
                    raise ValueError
                os.fchown(fp.fileno(), 0, info.st_gid)
                os.fchmod(fp.fileno(), stat.S_IMODE(info.st_mode))
                os.replace(temporary, path)
        finally:
            temporary.unlink(missing_ok=True)


def _stage(install):
    if sys.platform != 'darwin' or os.geteuid() != 0:
        raise PermissionError
    import fcntl
    # Serialize both files. Never run a main-ruleset reload from this tool.
    _trusted(CONF.parent, directory=True)
    _trusted(CONF)
    with CONF.open('rb') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        original = _read(CONF)
        uid = _uid()
        if str(uid) == os.getenv('SUDO_UID') or os.stat('/dev/console').st_uid == uid:
            raise PermissionError
        target = _edit(original, uid, install)
        _run(PF, '-nf', '-', data=target)
        if install:
            _write(JOB, JOB_BYTES)
            try:
                _write(CONF, target, original)
            except BaseException:
                if _read(CONF) == original and _read(JOB) == JOB_BYTES:
                    JOB.unlink()
                raise
        else:
            if _read(JOB) != JOB_BYTES:
                raise ValueError
            _write(CONF, target, original)
            JOB.unlink()


def main(argv=None):
    parser = argparse.ArgumentParser(allow_abbrev=False)
    choice = parser.add_mutually_exclusive_group(required=True)
    for mode in ('install', 'remove', 'verify'):
        choice.add_argument('--' + mode, action='store_true')
    args = parser.parse_args(argv)
    if args.verify:
        if verify():
            print('Haven account socket rules are loaded.')
            return 0
    else:
        try:
            _stage(args.install)
        except ERRORS:
            pass
        else:
            print('Staged for next boot. Restart before use. Run --verify after installation.')
            return 0
    print('Haven PF check failed. Check administrator rights, dedicated account and stock PF settings.', file=sys.stderr)
    return 1


if __name__ == '__main__':
    raise SystemExit(main())
