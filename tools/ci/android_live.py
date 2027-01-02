"""Run the phone setup against a disposable Android emulator on a GitHub runner."""
import base64
import os
from pathlib import Path
import re
import subprocess
import sys
import time

ROOT = Path(__file__).resolve().parents[2]
SDK = Path(os.environ['ANDROID_HOME'])
ADB = SDK / 'platform-tools/adb'


def adb(*args):
    return subprocess.run([ADB, *args], check=True, timeout=90, capture_output=True).stdout


def setup(*args, expected=0):
    result = subprocess.run([sys.executable, '-B', ROOT / 'mobile/android_setup.py', '--adb', ADB, *args],
                            capture_output=True, text=True, timeout=420)
    print(result.stdout, result.stderr, flush=True)
    assert result.returncode == expected, result.returncode
    return result.stdout


def texts():
    adb('shell', 'uiautomator', 'dump', '/sdcard/window.xml')
    return re.findall(r'text="([^"]+)"', adb('exec-out', 'cat', '/sdcard/window.xml').decode())


def main():
    assert '可以安装' in setup()
    assert b'package:' not in subprocess.run([ADB, 'shell', 'pm', 'path', 'com.v2ray.ang'], capture_output=True).stdout
    assert '已装好' in setup('--install')
    assert '没有改动' in setup('--install')
    print('PASS checked download, install and no change on the second run', flush=True)
    time.sleep(8)
    # The rules screen is private to the app. Only a rooted test image can open it directly.
    adb('root')
    time.sleep(4)
    adb('wait-for-device')
    adb('shell', 'am', 'start', '-n', 'com.v2ray.ang/.ui.mobile.RoutingSettingActivity')
    seen = set()
    for _ in range(4):
        time.sleep(3)
        seen.update(texts())
        adb('shell', 'input', 'swipe', '300', '1100', '300', '300')
    print(sorted(seen), flush=True)
    image = adb('exec-out', 'screencap', '-p')
    print('::group::screenshot rules\n' + base64.encodebytes(image).decode() + '::endgroup::', flush=True)
    for rule in ('绕过局域网IP', '绕过中国IP', '绕过中国域名'):
        assert any(rule in text for text in seen), rule
    print('PASS a fresh v2rayNG already sends LAN and China traffic direct', flush=True)


if __name__ == '__main__':
    if os.getenv('GITHUB_ACTIONS') != 'true' or os.getenv('RUNNER_ENVIRONMENT') != 'github-hosted':
        raise SystemExit('Disposable hosted runner required')
    main()
