"""Disposable GitHub-hosted macOS runner only. No external probes or real client data."""
import os
from pathlib import Path
import pwd
import re
import socket
import subprocess
import sys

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


def child(uid, code):
    # Never grant access to runner home. The probe source is provided over stdin.
    account = pwd.getpwuid(uid)
    script = (ROOT / 'macos_haven.py').read_text().partition("if __name__ == '__main__':")[0]
    result = subprocess.run(['/usr/bin/python3', '-I', '-B', '-'], cwd='/', timeout=30,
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
if not check():
    raise SystemExit(1)
with socket.create_connection(('127.0.0.1', 17991), timeout=2) as client:
    client.sendall(b'ok')
"""


def exercise(owner):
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
        if not mac.verify():
            # Only the synthetic anchor and its expected numeric rules are safe for CI logs.
            for sample in (mac._run(mac.PF, '-a', mac.ANCHOR, '-s', 'rules'),
                           mac._run(mac.PF, '-nv', '-f', '-', data=mac._rules(UID))):
                print(repr(sample[:500]))
            raise RuntimeError('PF readback failed')
        require(True, 'live rules match verified account and boot configuration')
        with socket.socket() as listener:
            listener.bind(('127.0.0.1', 17991))
            listener.listen(1)
            listener.settimeout(3)
            require(child(UID, PROTECTED), 'IPv4/IPv6 TCP/UDP blocked except guard')
            with listener.accept()[0] as peer:
                peer.settimeout(2)
                require(peer.recv(2) == b'ok', 'guard reachable')
        require(child(owner, OPEN), 'ordinary runner account unaffected')
        mac._stage(False)
        installed = False
        require(mac._read(mac.CONF) == original and not mac.JOB.exists(), 'exact setup rollback')
        mac._run(mac.PF, '-f', str(mac.CONF))
        require(child(UID, OPEN) and not mac.verify(), 'uninstalled controls')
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
