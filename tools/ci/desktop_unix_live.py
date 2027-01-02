"""Install, open and remove the real macOS disk image or Debian package on a disposable runner."""
import base64
import os
from pathlib import Path
import platform
import shutil
import subprocess
import sys
import time

OUTPUT = Path(os.environ['RUNNER_TEMP']) / 'haven-desktop'
SCREENS = OUTPUT / 'screens'


def run(*command, **options):
    return subprocess.run(command, check=True, timeout=240, **options)


def screen(name, command):
    SCREENS.mkdir(exist_ok=True)
    target = SCREENS / (name + '.png')
    run(*command, target)
    small = OUTPUT / 'small.jpg'
    if sys.platform == 'darwin':
        run('/usr/bin/sips', '-Z', '1280', '-s', 'format', 'jpeg', '-s', 'formatOptions', '55', target, '--out', small,
            stdout=subprocess.DEVNULL)
    else:
        run('convert', target, '-quality', '60', small)
    print(f'::group::screenshot {name}\n' + base64.encodebytes(small.read_bytes()).decode() + '::endgroup::', flush=True)


def self_test(exe):
    reply = run(exe, '--self-test', cwd='/', capture_output=True).stdout
    assert reply.strip() == b'HAVEN_DESKTOP_OK'


def mac():
    app = Path('/Applications/Claude Haven.app')
    exe = app / 'Contents/MacOS/Claude Haven'
    image, = OUTPUT.glob('Claude-Haven-macos-*.dmg')
    volume = OUTPUT / 'volume'
    assert not app.exists()
    run('/usr/bin/hdiutil', 'attach', '-quiet', '-nobrowse', '-readonly', '-mountpoint', volume, image)
    try:
        assert sorted(p.name for p in volume.iterdir() if p.name[0] != '.') == ['Applications', 'Claude Haven.app', '先看这里.txt']
        assert os.readlink(volume / 'Applications') == '/Applications'
        # Finder's drag is a plain copy by the signed-in person, without an administrator password.
        run('/usr/bin/ditto', volume / 'Claude Haven.app', app)
    finally:
        run('/usr/bin/hdiutil', 'detach', '-quiet', volume)
    try:
        run('/usr/bin/codesign', '--verify', '--deep', '--strict', app)
        self_test(exe)
        # What a browser download adds. Gatekeeper must still refuse an unnotarized app until the person allows it.
        run('/usr/bin/xattr', '-w', 'com.apple.quarantine', '0081;00000000;Safari;', app)
        refused = subprocess.run(['/usr/sbin/spctl', '--assess', '--type', 'execute', '-v', app], capture_output=True, text=True)
        print('Gatekeeper on a browser download:', refused.returncode, refused.stderr.strip().replace(str(app), 'app'), flush=True)
        run('/usr/bin/xattr', '-d', 'com.apple.quarantine', app)
        run('/usr/bin/open', app)
        window(exe, lambda: screen('mac', ['/usr/sbin/screencapture', '-x']))
    finally:
        shutil.rmtree(app)
    assert not app.exists() and not Path('/Library/LaunchDaemons/org.claudehaven.machine-watch.plist').exists()
    print('PASS disk image: copied without a password, opened and removed', flush=True)


def window(exe, picture):
    deadline = time.monotonic() + 60
    while subprocess.run(['pgrep', '-f', str(exe)], stdout=subprocess.DEVNULL).returncode:
        assert time.monotonic() < deadline, 'The application did not start'
        time.sleep(.5)
    time.sleep(12)
    picture()
    run('pkill', '-f', str(exe))


def linux():
    package, = OUTPUT.glob('Claude-Haven-linux-*.deb')
    folder = Path('/opt/claude-haven')
    exe = folder / 'Claude Haven'
    assert not folder.exists()
    run('sudo', 'apt-get', 'install', '-qy', package, stdout=subprocess.DEVNULL)
    try:
        assert folder.stat().st_uid == 0 and not os.access(exe, os.W_OK)
        self_test(exe)
        entry = Path('/usr/share/applications/claude-haven.desktop')
        run('desktop-file-validate', entry) if shutil.which('desktop-file-validate') else None
        process = subprocess.Popen([exe], cwd='/')
        try:
            window(exe, lambda: screen('linux', ['import', '-window', 'root']))
        finally:
            process.wait(timeout=20)
    finally:
        run('sudo', 'apt-get', 'remove', '-qy', 'claude-haven', stdout=subprocess.DEVNULL)
    assert not folder.exists() and not Path('/usr/share/applications/claude-haven.desktop').exists()
    print('PASS Debian package: installed, opened and removed', flush=True)


if __name__ == '__main__':
    if (sys.platform not in ('darwin', 'linux') or not sys.flags.isolated or not __debug__ or
            os.getenv('GITHUB_ACTIONS') != 'true' or os.getenv('RUNNER_ENVIRONMENT') != 'github-hosted'):
        raise SystemExit('Disposable hosted runner required')
    print(platform.platform(), flush=True)
    mac() if sys.platform == 'darwin' else linux()
