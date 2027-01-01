"""Exercise the installed listener on disposable runners with an offline upstream."""
import os
from pathlib import Path
import socket
import subprocess
import sys
from unittest.mock import patch


def exercise():
    import haven_service as service
    import machine_setup as setup

    mac = sys.platform == 'darwin'
    exe = (Path('/Applications/Claude Haven.app/Contents/MacOS/Claude Haven') if mac else
           service._known(0x26) / 'Claude Haven' / 'Claude Haven.exe')
    policy = setup.platform_filter()
    folder = service.home()
    assert exe.is_file() and not os.path.lexists(folder)
    if mac:
        previous = policy._read(policy.CONF)
        assert not os.path.lexists(service.PLIST) and not os.path.lexists(policy.JOB)
    else:
        assert not policy.verify()
    # The checkout supplies only the deployment driver. The system starts
    # the installed binary, as it would at boot, with no live account data.
    with socket.socket() as offline, patch.object(sys, 'frozen', True, create=True):
        offline.bind(('127.0.0.1', 0))
        setup.provision(exe, offline.getsockname()[1], '8.8.8.8')
        try:
            assert (folder / 'desktop.install').read_bytes() == service.MARKER
            assert policy._installed(policy._uid()) if mac else policy.verify()
            service._wait_listener(folder)
            print('PASS Installed service returned a signed refusal with no upstream.', flush=True)
        finally:
            subprocess.run([exe, '--guard-remove'], stdin=subprocess.DEVNULL, timeout=90, check=True)
    assert not os.path.lexists(folder)
    if mac:
        assert not os.path.lexists(service.PLIST) and not os.path.lexists(policy.JOB)
        assert policy._read(policy.CONF) == previous
    else:
        assert not policy.verify()
    print('PASS Removed the packaged guard and its dedicated rules.', flush=True)


def mac_account():
    import pwd
    import haven_macos_live as live
    mac = live.mac
    assert os.geteuid() == 0 and int(os.environ['SUDO_UID']) > 0
    assert not any(p.pw_name == mac.USER or p.pw_uid == live.UID for p in pwd.getpwall())
    assert mac.USER.encode() not in mac._run(live.DSCL, '.', '-list', '/Users').splitlines()
    mac._run(live.DSCL, '.', '-create', live.RECORD)
    try:
        for key, value in [('UniqueID', str(live.UID)), ('PrimaryGroupID', '20'),
                           ('RealName', mac.DESCRIPTION), ('NFSHomeDirectory', '/var/empty'),
                           ('UserShell', live.SHELL)]:
            mac._run(live.DSCL, '.', '-create', live.RECORD, key, value)
        assert mac._uid() == live.UID
        exercise()
    finally:
        mac._run(live.DSCL, '.', '-delete', live.RECORD)


if __name__ == '__main__':
    if (sys.platform not in ('darwin', 'win32') or not sys.flags.isolated or not __debug__
            or os.getenv('GITHUB_ACTIONS') != 'true' or os.getenv('RUNNER_ENVIRONMENT') != 'github-hosted'):
        raise SystemExit('Disposable hosted Windows or macOS runner required')
    here = Path(__file__).resolve().parent
    sys.path[:0] = [str(here.parents[1]), str(here)]
    if sys.platform == 'darwin':
        mac_account()
    else:
        exercise()
