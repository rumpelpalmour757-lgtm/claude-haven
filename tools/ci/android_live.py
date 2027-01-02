"""Run the phone setup against a disposable Android emulator on a GitHub runner."""
import base64
import os
from pathlib import Path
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


def main():
    assert '可以安装' in setup()
    assert b'package:' not in subprocess.run([ADB, 'shell', 'pm', 'path', 'com.v2ray.ang'], capture_output=True).stdout
    assert '已装好' in setup('--install')
    assert '没有改动' in setup('--install')
    print('PASS checked download, install and no change on the second run', flush=True)
    time.sleep(8)
    image = adb('exec-out', 'screencap', '-p')
    print('::group::screenshot installed\n' + base64.encodebytes(image).decode() + '::endgroup::', flush=True)


if __name__ == '__main__':
    if os.getenv('GITHUB_ACTIONS') != 'true' or os.getenv('RUNNER_ENVIRONMENT') != 'github-hosted':
        raise SystemExit('Disposable hosted runner required')
    main()
