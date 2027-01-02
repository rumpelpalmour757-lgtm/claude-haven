"""Throwaway: can an ordinary account read whether the leak protection is on?"""
import os, subprocess, sys, shutil, secrets
from pathlib import Path
root = Path('C:/probe'); shutil.copytree('.', root, ignore=shutil.ignore_patterns('.git'))
sys.path.insert(0, str(root))
import leak_guard
word = 'a9Z!' + secrets.token_hex(12)
subprocess.run(['net', 'user', 'plainuser', word, '/add'], check=True, stdout=subprocess.DEVNULL)
(root / 'ask.py').write_text('''import sys
sys.path.insert(0, 'C:/probe')
import ctypes, leak_guard
out = open('C:/Users/Public/answer.txt', 'w')
print('admin', ctypes.windll.shell32.IsUserAnAdmin(), file=out)
try: print('state', leak_guard.state(), file=out)
except BaseException as e: print('error', type(e).__name__, getattr(e, 'winerror', None), e.args, file=out)
try:
    import network_recovery as nr
    print('status', nr.status(), file=out)
except BaseException as e: print('error', type(e).__name__, e.args, file=out)
''')
core = root / 'sing-box.exe'; shutil.copyfile(Path(os.environ['SystemRoot']) / 'System32/where.exe', core)
def ask(label):
    answer = Path('C:/Users/Public/answer.txt'); answer.unlink(missing_ok=True)
    env = {k: v for k, v in os.environ.items() if k.upper() != 'PSMODULEPATH'} | {'W': word, 'PY': sys.executable}
    r = subprocess.run(['powershell', '-NoProfile', '-Command', "$c=[pscredential]::new('plainuser',(ConvertTo-SecureString $env:W -AsPlainText -Force)); "
                        "Start-Process $env:PY -ArgumentList '-B','C:\\probe\\ask.py' -Credential $c -WorkingDirectory C:\\ -Wait -WindowStyle Hidden"],
                       env=env, capture_output=True, timeout=90)
    print('RESULT', label, '| admin sees', leak_guard.state(), '| plain:', answer.read_text() if answer.exists() else r.stderr.decode('utf-8', 'replace')[:500], flush=True)
ask('off')
leak_guard.strict([str(core)])
try: ask('strict')
finally: leak_guard.release()
