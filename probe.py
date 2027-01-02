"""Disposable runners only. Where does Claude Desktop keep its files, and what does removing it take along?"""
import hashlib, os, plistlib, subprocess, sys, time
from pathlib import Path
WIN, MAC = sys.platform == 'win32', sys.platform == 'darwin'
assert os.environ.get('GITHUB_ACTIONS') == 'true'
home, tmp = Path.home(), Path(os.environ['RUNNER_TEMP'])


def sh(*c, t=300, **o):
    r = subprocess.run(c, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=t, **o)
    return r.returncode, r.stdout.decode('utf-8', 'replace').strip()


def ps(s, t=900): return sh('powershell', '-NoProfile', '-Command', "$ProgressPreference='SilentlyContinue';" + s, t=t)


def show(root, depth=2):
    root = Path(root)
    print(f'-- {str(root).replace(str(home), "~")}', 'exists' if root.exists() else 'absent')
    if root.is_dir():
        for p in sorted(root.glob('*')):
            kind = 'link' if p.is_symlink() else 'dir' if p.is_dir() else f'{p.stat().st_size}'
            inner = sorted(q.name[:40] for q in p.glob('*'))[:8] if kind == 'dir' and depth > 1 else ''
            print('  ', p.name[:70], kind, inner)


def mark(root):
    p = Path(root) / 'ant-did'
    return hashlib.sha256(p.read_bytes()).hexdigest()[:12] if p.is_file() else None


def secrets(root):
    """Names only, and short checksums, so that two runs can be compared."""
    import json, shutil, sqlite3
    root = Path(root)
    short = lambda v: hashlib.sha256(v if isinstance(v, bytes) else str(v).encode()).hexdigest()[:8]
    for n in ('config.json', 'claude_desktop_config.json', 'Local State', 'Preferences'):
        try: print('  ', n, {k: short(json.dumps(v)) for k, v in json.loads((root / n).read_text('utf-8')).items()})
        except (OSError, ValueError) as e: print('  ', n, type(e).__name__)
    for n in ('ant-did', 'Crashpad/client_id', 'Crashpad/settings.dat'):
        p = root / n; print('  ', n, short(p.read_bytes()) if p.is_file() else None)
    for c in (root / 'Cookies', root / 'Network/Cookies'):
        if c.is_file():
            shutil.copy(c, tmp / 'c.db')
            try: print('   cookies', [(h, n, short(e or v)) for h, n, v, e in sqlite3.connect(tmp / 'c.db').execute('select host_key,name,value,encrypted_value from cookies')])
            except sqlite3.Error as e: print('   cookies', e)
    import re
    for n in ('Local Storage/leveldb', 'IndexedDB/https_claude.ai_0.indexeddb.leveldb', 'Session Storage'):
        words = {}
        for f in sorted((root / n).glob('*')) if (root / n).is_dir() else ():
            if f.suffix in ('.log', '.ldb'):
                raw = f.read_bytes(); text = raw.replace(b'\0', b'').decode('latin-1')
                for m in re.finditer(r'[A-Za-z0-9_.:-]*(?:device|stable|anonymous|visitor|fingerprint|installation)[A-Za-z0-9_.:-]*', text, re.I): words[m[0][:60]] = short(text[m.end():m.end() + 44])
        print('  ', n, words)


def get(url, name):
    code, out = sh('curl', '-fsSL', '--retry', '2', '-o', str(tmp / name), '-w', '%{url_effective} %{size_download}', url, t=1200)
    print('download', code, out[-200:])
    return tmp / name if code == 0 else None


if WIN:
    local, roam = Path(os.environ['LOCALAPPDATA']), Path(os.environ['APPDATA'])
    def install():
        print('winget', sh('winget', 'install', '--id', 'Anthropic.Claude', '-e', '--source', 'winget', '--accept-source-agreements', '--accept-package-agreements', '--disable-interactivity', t=900)[1][-500:])
        time.sleep(10)
    install()
    print(ps("Get-AppxPackage | Where-Object { $_.Publisher -match 'Anthropic' -or $_.Name -match 'Claude' } | Format-List Name,PackageFullName,PackageFamilyName,Publisher,InstallLocation,SignatureKind"))
    pfn = ps("(Get-AppxPackage | Where-Object { $_.Publisher -match 'Anthropic' -or $_.Name -match 'Claude' } | Select-Object -First 1).PackageFamilyName")[1]
    app = ps("(Get-AppxPackage | Where-Object { $_.Publisher -match 'Anthropic' -or $_.Name -match 'Claude' } | Select-Object -First 1 | Get-AppxPackageManifest).Package.Applications.Application.Id")[1].split()
    print('family', pfn, app)
    print(ps("Get-ItemProperty HKCU:\\Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\*,HKLM:\\Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\* -ErrorAction SilentlyContinue | Where-Object { $_.DisplayName -match 'Claude' } | Format-List DisplayName,DisplayVersion,InstallLocation,UninstallString,QuietUninstallString")[1])
    print(sh('winget', 'list', '--id', 'Anthropic.Claude')[1][-400:])
    for base in (local, roam, Path(os.environ['ProgramFiles']), local / 'Programs', local / 'Packages'): print(base.name, [q.name for q in base.glob('*') if 'laude' in q.name or 'nthropic' in q.name])
    print(sh('tasklist')[1].lower().count('claude'))
    print(ps("(Get-AppxPackage | Where-Object { $_.Publisher -match 'Anthropic' -or $_.Name -match 'Claude' } | Select-Object -First 1 | Get-AppxPackageManifest).Package.Properties.OuterXml")[1][:1500])
    private = local / 'Packages' / pfn / 'LocalCache/Roaming/Claude'

    def launch():
        if not app: return
        ps(f"Start-Process 'shell:AppsFolder\\{pfn}!{app[0]}'"); time.sleep(45)
        print(ps("Get-Process | Where-Object { $_.Path -like '*Claude*' -or $_.Name -like '*claude*' -or $_.Name -like '*cowork*' } | Select-Object Name,Path | Format-Table -AutoSize -Wrap")[1][:1800])

    def places():
        for p in (roam / 'Claude', private, local / 'Claude', local / 'Claude-Data', local / 'Claude-3p', local / 'AnthropicClaude', local / 'Packages' / pfn): show(p)
        found = [q for base in (roam, local) for q in base.glob('**/ant-did')]
        print('ant-did at', [str(q).replace(str(home), '~') for q in found], [hashlib.sha256(q.read_bytes()).hexdigest()[:12] for q in found])
        return found

    def stop():
        ps("Get-Process | Where-Object { $_.Path -like '*WindowsApps*Claude*' } | Stop-Process -Force"); time.sleep(4)
    print('=== after start'); launch(); found = places(); stop(); [secrets(q.parent) for q in found[:1]]
    kept = {q: q.read_bytes() for q in found}
    reg = {q: q.read_bytes() for base in (roam, local) for q in base.glob('**/ant-device-registry.json')}
    print('registry', len(reg))
    print('=== remove', ps("Get-AppxPackage | Where-Object { $_.Publisher -match 'Anthropic' -or $_.Name -match 'Claude' } | Remove-AppxPackage"))
    print('left', ps("Get-AppxPackage | Where-Object { $_.Publisher -match 'Anthropic' -or $_.Name -match 'Claude' }")); places()
    if kept:
        (roam / 'Claude').mkdir(parents=True, exist_ok=True)
        for q, data in [*list(kept.items())[:1], *list(reg.items())[:1]]: (roam / 'Claude' / q.name).write_bytes(data)
        print('=== again, with the kept identifier in the real folder', mark(roam / 'Claude'))
        install(); launch(); [secrets(q.parent) for q in places()[:1]]
elif MAC:
    print(sh('brew', 'install', '--cask', 'claude', t=900)[1][-400:])
    print({k: plistlib.loads(Path('/Applications/Claude.app/Contents/Info.plist').read_bytes()).get(k) for k in ('CFBundleIdentifier', 'CFBundleShortVersionString', 'CFBundleExecutable')})
    print(sh('codesign', '-dv', '/Applications/Claude.app')[1][:600])
    print(sh('xattr', '-dr', 'com.apple.quarantine', '/Applications/Claude.app'))
    log = open(tmp / 'app.log', 'wb'); p = subprocess.Popen(['/Applications/Claude.app/Contents/MacOS/Claude'], stdout=log, stderr=log); time.sleep(60)
    print('alive', p.poll(), (tmp / 'app.log').read_text('utf-8', 'replace')[-800:])
    print(sh('/bin/sh', '-c', 'ps -axo comm= | grep -i claude | sort | uniq -c')[1])
    for p in ('Application Support/Claude', 'Logs/Claude', 'Application Support/Claude-3p'): show(home / 'Library' / p)
    print(sh('/bin/sh', '-c', 'ls -d ~/Library/*/*nthropic* ~/Library/*/*laude* 2>/dev/null')[1].replace(str(home), '~'))
    sh('pkill', '-x', 'Claude'); time.sleep(5); secrets(home / 'Library/Application Support/Claude')
    (home / 'aside').mkdir()
    try:
        os.rename('/Applications/Claude.app', home / 'aside/Claude.app'); print('moved by rename'); os.rename(home / 'aside/Claude.app', '/Applications/Claude.app'); print('moved back')
        print(sh('codesign', '--verify', '--deep', '/Applications/Claude.app'))
    except OSError as e: print('rename', e)
else:
    sh('sudo', 'curl', '-fsSLo', '/usr/share/keyrings/claude-desktop-archive-keyring.asc', 'https://downloads.claude.ai/claude-desktop/key.asc')
    sh('sudo', 'sh', '-c', 'echo "deb [arch=amd64,arm64 signed-by=/usr/share/keyrings/claude-desktop-archive-keyring.asc] https://downloads.claude.ai/claude-desktop/apt/stable stable main" > /etc/apt/sources.list.d/claude-desktop.list')
    print(sh('sudo', 'apt-get', 'update', '-q')[1][-300:])
    print(sh('sudo', 'apt-get', 'install', '-qy', '--no-install-recommends', 'claude-desktop', 'xvfb', 'xauth', t=600)[1][-300:])
    print(sh('dpkg-query', '-W', '-f=${Package} ${Version} ${db:Status-Status}\n', 'claude-desktop'))
    print(sh('/bin/sh', '-c', 'dpkg -L claude-desktop | head -30; cat /usr/share/applications/*laude*.desktop')[1][:2500])
    p = subprocess.Popen(['dbus-run-session', 'xvfb-run', '-a', 'claude-desktop', '--no-sandbox'], stdout=subprocess.PIPE, stderr=subprocess.STDOUT); time.sleep(45)
    print(sh('/bin/sh', '-c', 'ps -axo comm= | grep -i claude | sort | uniq -c')[1])
    show(home / '.config/Claude'); show(home / '.config/Claude-3p'); show(home / '.cache/Claude')
    p.terminate(); sh('pkill', '-f', '/usr/lib/claude-desktop'); time.sleep(4)
    secrets(home / '.config/Claude')
    import shutil
    for q in (home / '.config/Claude').iterdir():
        if q.name not in ('ant-did', 'ant-device-registry.json', 'claude_desktop_config.json', 'Cookies', 'Cookies-journal', 'Network', 'Local State', 'Crashpad'): shutil.rmtree(q) if q.is_dir() and not q.is_symlink() else q.unlink()
    print('=== cleared except the kept names, started again')
    p = subprocess.Popen(['dbus-run-session', 'xvfb-run', '-a', 'claude-desktop', '--no-sandbox'], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL); time.sleep(40)
    p.terminate(); sh('pkill', '-f', '/usr/lib/claude-desktop'); time.sleep(4); secrets(home / '.config/Claude')
    print(sh('sudo', 'apt-get', 'remove', '-y', 'claude-desktop')[1][-400:])
    print(sh('dpkg-query', '-W', '-f=${Package} ${db:Status-Status}\n', 'claude-desktop')); show(home / '.config/Claude', 1)
