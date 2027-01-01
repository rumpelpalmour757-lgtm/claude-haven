"""Disposable GitHub-hosted macOS runner only. No external probes or real client data."""
import os
from pathlib import Path
import pwd
import re
import socket
import subprocess
import sys
import time

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT))
import macos_haven as mac

DSCL = '/usr/bin/dscl'
RECORD = '/Users/' + mac.USER
UID = 57941
SHELL = '/usr/bin/false'


def require(condition, stage):
    if not condition:
        raise RuntimeError('FAILED ' + stage)
    print('PASS ' + stage, flush=True)


def exercise_tunnel():
    """Keep one real, temporary utun up while PF and the service are active.

    Only a point-to-point test link. No default route, DNS or upstream. Verify
    our own outbound datagrams at the tunnel endpoint, not just an UP flag.
    """
    from wifi_observation import _mac_tunnel
    uplink = mac.network_token()
    require(isinstance(uplink, bytes) and len(uplink) == 16, 'active non-tunnel uplink')
    local, peer = '192.0.2.21', '192.0.2.22'
    protocol = socket.SYSPROTO_CONTROL
    with socket.socket(socket.PF_SYSTEM, socket.SOCK_DGRAM, protocol) as device, \
            socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sender:
        device.connect('com.apple.net.utun_control')
        name = device.getsockopt(protocol, 2, 64).split(b'\0', 1)[0].decode('ascii')  # UTUN_OPT_IFNAME
        require(re.fullmatch(r'utun[0-9]+', name), 'kernel assigned a dedicated test utun')
        mac._run('/sbin/ifconfig', name, 'inet', local, peer, 'up')
        index = socket.if_nametoindex(name)
        sender.setsockopt(socket.IPPROTO_IP, 25, index)  # Darwin IP_BOUND_IF
        sender.bind((local, 0))
        sender.settimeout(1)
        sender.connect((peer, 41213))
        marker = os.urandom(32)

        def identity():
            return _mac_tunnel(mac._run('/sbin/ifconfig', name))

        token = identity()
        require(token and sender.getsockopt(socket.IPPROTO_IP, 25) == index, 'probe bound to active test utun')
        require(mac.network_token() == uplink, 'creating the utun did not change upstream identity')
        started = time.monotonic()
        for tick in range(181):
            due = started + tick * 5
            time.sleep(max(0, due - time.monotonic()))
            if socket.if_nametoindex(name) != index or identity() != token:
                raise RuntimeError('utun changed or stopped')
            if tick % 12 == 0:
                if not mac.verify():
                    raise RuntimeError('PF changed while utun active')
                if mac.network_token() != uplink:
                    raise RuntimeError('uplink identity changed during utun soak')
            data = marker + tick.to_bytes(4, 'big')
            if sender.send(data) != len(data):
                raise RuntimeError('incomplete test datagram')
            while True:
                remaining = due + 5 - time.monotonic()
                if remaining <= 0:
                    raise RuntimeError('missed utun sample window')
                device.settimeout(remaining)
                if device.recv(65535).endswith(data):
                    break
            if time.monotonic() >= due + 5:
                raise RuntimeError('late utun delivery')
            if tick:
                print(f'PASS utun continuous {tick}/180', flush=True)


def child(uid, code):
    # Never grant access to runner home. The probe source is provided over stdin.
    account = pwd.getpwuid(uid)
    script = (ROOT / 'macos_haven.py').read_text().partition("if __name__ == '__main__':")[0]
    # Use the same installed Python as the broker. Apple's developer-tools
    # selector can wait for a GUI under a newly created account.
    script = 'import faulthandler\nfaulthandler.dump_traceback_later(25)\n' + script
    result = subprocess.run([sys.executable, '-I', '-S', '-B', '-'], cwd='/', timeout=30,
                            user=uid, group=account.pw_gid, extra_groups=[],
                            input=(script + '\n' + code).encode(), check=False,
                            env={'PATH': '/usr/bin:/bin:/usr/sbin:/sbin', 'LC_ALL': 'C'})
    return result.returncode == 0


OPEN = """
for family in (socket.AF_INET, socket.AF_INET6):
    for transport in (socket.SOCK_STREAM, socket.SOCK_DGRAM):
        if _blocked(family, transport):
            raise SystemExit(1)
"""
PROTECTED = """
ok = check()
if not ok:
    print('Fixture loaded:', _installed(_client_identity()), flush=True)
    for family in (socket.AF_INET, socket.AF_INET6):
        for proto in (socket.SOCK_STREAM, socket.SOCK_DGRAM):
            print(family.name, proto.name, 'blocked:', _blocked(family, proto), flush=True)
with socket.create_connection(('127.0.0.1', 17991), timeout=2) as client:
    client.sendall(b'ok')
if not ok:
    raise SystemExit(1)
"""


BROKER = """
import hmac
import secrets
import sys
sys.path.insert(0, '/Library/ClaudeHavenAccountGuard')
import haven_service
import haven_session

folder = haven_service.home()
key = (folder / 'launch.key').read_bytes()
if len(key) != 32 or not check():
    raise RuntimeError('dedicated key or filter unavailable')
try:
    (folder / 'broker.json').read_bytes()
except PermissionError:
    pass
else:
    raise RuntimeError('private broker settings were readable')
nonce = secrets.token_hex(32).encode('ascii')
expected = haven_session.reply(key, nonce, False)
with socket.create_connection(('127.0.0.1', 17991), timeout=3) as peer:
    peer.sendall(haven_session.request(key, nonce))
    with peer.makefile('rb') as stream:
        response = stream.read(len(expected) + 1)
if not hmac.compare_digest(response, expected):
    raise RuntimeError('missing signed closed response')
"""


def exercise_service(owner):
    import haven_service as service
    python = Path(sys.executable).resolve(strict=True)
    folder = service.home()
    nobody = pwd.getpwnam("nobody").pw_uid
    # GitHub Python can be outside the production Python.framework allowlist.
    # Exercise staging, the real supervisor and the deprivileged listener.
    with socket.socket() as offline:
        offline.bind(('127.0.0.1', 0))  # no listener and no upstream test traffic
        service._stage(offline.getsockname()[1], "8.8.8.8", python)
        try:
            require(service.PLIST.read_bytes() == service.mac_job(python, folder), 'launchd plist')
            mac._run('/bin/launchctl', 'print', 'system/' + service.LABEL)
            for _ in range(30):
                info = subprocess.run(['/usr/sbin/lsof', '-nP', '-iTCP:17991', '-sTCP:LISTEN', '-Fpu'],
                                      stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=8)
                if info.returncode == 0:
                    break
                time.sleep(1)
            uids = [int(s[1:]) & 0xffffffff for s in info.stdout.splitlines() if s.startswith(b'u')]
            require(uids == [nobody & 0xffffffff] and nobody != 0, 'broker is listening as nobody')
            require(child(UID, BROKER), 'protected account verified signed denial and ACLs')
            require(child(owner, OPEN), 'ordinary runner still reachable while broker active')
            exercise_tunnel()
            require(child(UID, BROKER) and child(owner, OPEN), 'broker and both accounts after utun soak')
        finally:
            service._run('/bin/launchctl', 'bootout', 'system/' + service.LABEL)
            service.PLIST.unlink()
            service._clean(folder)
        require(not folder.exists() and not service.PLIST.exists() and mac.verify(),
                'broker removed, account filter intact')


def exercise(owner):
    failures = []

    def observe(ok, step):
        if ok:
            require(ok, step)
        else:
            print('FAILED ' + step, flush=True)
            failures.append(step)

    original = mac._read(mac.CONF)
    installed = False
    token = None
    mac._run(DSCL, '.', '-create', RECORD)
    try:
        for key, value in (('UniqueID', str(UID)), ('PrimaryGroupID', '20'),
                           ('RealName', mac.DESCRIPTION), ('NFSHomeDirectory', '/var/empty'), ('UserShell', SHELL)):
            mac._run(DSCL, '.', '-create', RECORD, key, value)
        require(mac._uid() == UID, 'dedicated standard account')
        require(child(UID, OPEN), 'unfiltered IPv4/IPv6 TCP/UDP positive controls')
        mac._stage(True)
        installed = True
        require(mac._installed(UID), 'staged boot policy')
        # Simulate boot ONLY on an ephemeral runner. Product never reloads live main rules.
        mac._run(mac.PF, '-f', str(mac.CONF))
        enable = subprocess.run([mac.PF, '-E'], timeout=5, check=True,
                                stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
        token = re.search(rb'Token\s*:?\s*(\d+)', enable.stdout)
        require(token is not None, 'isolated PF reference')
        matches = mac.verify()
        if not matches:
            print('PF enabled:', b'Status: Enabled' in mac._run(mac.PF, '-s', 'info'))
            print('Kernel rule order:', [rule.split()[0] for rule in mac._run(mac.PF, '-s', 'rules').splitlines()
                                         if rule.strip()])
            # Only the synthetic anchor and its expected numeric rules are safe for CI logs.
            for sample in (mac._run(mac.PF, '-a', mac.ANCHOR, '-s', 'rules'),
                           mac._run(mac.PF, '-nv', '-f', '-', data=mac._rules(UID))):
                print(repr(sample[:500]))
        observe(matches, 'live rules match verified account and boot configuration')
        with socket.socket() as listener:
            listener.bind(('127.0.0.1', 17991))
            listener.listen(1)
            listener.settimeout(3)
            observe(child(UID, PROTECTED), 'IPv4/IPv6 TCP/UDP blocked except guard')
            try:
                with listener.accept()[0] as peer:
                    peer.settimeout(2)
                    observe(peer.recv(2) == b'ok', 'guard reachable')
            except OSError:
                observe(False, 'guard reachable')
        observe(child(owner, OPEN), 'ordinary runner account unaffected')
        try:
            exercise_service(owner)
        except Exception:
            import traceback
            traceback.print_exc()
            observe(False, 'broker service')
        mac._stage(False)
        installed = False
        require(mac._read(mac.CONF) == original and not mac.JOB.exists(), 'exact setup rollback')
        mac._run(mac.PF, '-f', str(mac.CONF))
        observe(child(UID, OPEN) and not mac.verify(), 'uninstalled controls')
        if failures:
            raise RuntimeError('Failed checks: ' + ', '.join(failures))
    finally:
        try:
            if installed:
                mac._stage(False)
                mac._run(mac.PF, '-f', str(mac.CONF))
        finally:
            try:
                if token:
                    mac._run(mac.PF, '-X', token.group(1).decode('ascii'))
            finally:
                if mac.USER.encode() in mac._run(DSCL, '.', '-list', '/Users').splitlines():
                    mac._run(DSCL, '.', '-delete', RECORD)


def main():
    if (sys.platform != 'darwin' or os.geteuid() != 0 or os.getenv('GITHUB_ACTIONS') != 'true'
            or os.getenv('RUNNER_ENVIRONMENT') != 'github-hosted' or not sys.flags.isolated):
        raise SystemExit('For disposable hosted macOS CI only.')
    owner = int(os.environ['SUDO_UID'])
    require(owner > 0 and owner != UID, 'separate control account')
    require(not any(p.pw_name == mac.USER or p.pw_uid == UID for p in pwd.getpwall()),
            'fixture name and UID available')
    require(mac.USER.encode() not in mac._run(DSCL, '.', '-list', '/Users').splitlines(),
            'no existing local fixture')
    exercise(owner)


if __name__ == '__main__':
    main()
