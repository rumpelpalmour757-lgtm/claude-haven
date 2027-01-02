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


def get(url, name):
    code, out = sh('curl', '-fsSL', '--retry', '2', '-o', str(tmp / name), '-w', '%{url_effective} %{size_download}', url, t=1200)
    print('download', code, out[-200:])
    return tmp / name if code == 0 else None


if WIN:
    local, roam = Path(os.environ['LOCALAPPDATA']), Path(os.environ['APPDATA'])
    file = get('https://claude.ai/claude-code/desktop-download?platform=win', 'dl.bin')
    if not file or file.stat().st_size < 1 << 20:
        file = get('https://claude.ai/api/desktop/win32/x64/offline/latest/redirect', 'dl.bin')
    head = file.read_bytes()[:2]
    print('kind', head)
    target = file.with_suffix('.exe' if head == b'MZ' else '.msix'); file.rename(target)

    def install():
        if target.suffix == '.exe':
            p = subprocess.Popen([str(target)])
            for _ in range(60):
                if ps("(Get-AppxPackage -Name '*Claude*').Name")[1] or (local / 'AnthropicClaude').exists(): break
                time.sleep(5)
        else:
            print('add', ps(f"Add-AppxPackage -Path '{target}'"))
    install()
    print(ps("Get-AppxPackage -Name '*Claude*' | Format-List Name,PackageFullName,PackageFamilyName,Publisher,InstallLocation,SignatureKind"))
    pfn = ps("(Get-AppxPackage -Name '*Claude*' | Select-Object -First 1).PackageFamilyName")[1]
    app = ps("(Get-AppxPackage -Name '*Claude*' | Select-Object -First 1 | Get-AppxPackageManifest).Package.Applications.Application.Id")[1].split()
    print('family', pfn, app)
    print(ps("(Get-AppxPackage -Name '*Claude*' | Select-Object -First 1 | Get-AppxPackageManifest).Package.Properties.OuterXml")[1][:1500])
    private = local / 'Packages' / pfn / 'LocalCache/Roaming/Claude'

    def launch():
        ps(f"Start-Process 'shell:AppsFolder\\{pfn}!{app[0]}'"); time.sleep(45)
        print(ps("Get-Process | Where-Object { $_.Path -like '*Claude*' -or $_.Name -like '*claude*' -or $_.Name -like '*cowork*' } | Select-Object Name,Path | Format-Table -AutoSize -Wrap")[1][:1800])

    def places():
        for p in (roam / 'Claude', private, local / 'Claude', local / 'Claude-Data', local / 'Claude-3p', local / 'AnthropicClaude', local / 'Packages' / pfn): show(p)
        found = [q for base in (roam, local) for q in base.glob('**/ant-did')]
        print('ant-did at', [str(q).replace(str(home), '~') for q in found], [hashlib.sha256(q.read_bytes()).hexdigest()[:12] for q in found])
        return found

    def stop():
        ps("Get-Process | Where-Object { $_.Path -like '*WindowsApps*Claude*' } | Stop-Process -Force"); time.sleep(4)
    print('=== after start'); launch(); found = places(); stop()
    kept = {q: q.read_bytes() for q in found}
    reg = {q: q.read_bytes() for base in (roam, local) for q in base.glob('**/ant-device-registry.json')}
    print('registry', len(reg))
    print('=== remove', ps("Get-AppxPackage -Name '*Claude*' | Remove-AppxPackage"))
    print('left', ps("Get-AppxPackage -Name '*Claude*'")); places()
    if kept:
        (roam / 'Claude').mkdir(parents=True, exist_ok=True)
        for q, data in [*list(kept.items())[:1], *list(reg.items())[:1]]: (roam / 'Claude' / q.name).write_bytes(data)
        print('=== again, with the kept identifier in the real folder', mark(roam / 'Claude'))
        install(); launch(); places()
elif MAC:
    file = get('https://claude.ai/claude-code/desktop-download?platform=mac', 'dl.dmg') or get('https://claude.ai/api/desktop/darwin/arm64/offline/latest/redirect', 'dl.dmg')
    code, out = sh('hdiutil', 'attach', '-nobrowse', '-mountpoint', str(tmp / 'mnt'), str(file), input=b'y\n'); print(code, out[-200:])
    print(sh('ditto', str(tmp / 'mnt/Claude.app'), '/Applications/Claude.app'))
    print({k: plistlib.loads(Path('/Applications/Claude.app/Contents/Info.plist').read_bytes()).get(k) for k in ('CFBundleIdentifier', 'CFBundleShortVersionString', 'CFBundleExecutable')})
    print(sh('codesign', '-dv', '/Applications/Claude.app')[1][:600])
    print(sh('open', '-a', '/Applications/Claude.app')); time.sleep(45)
    print(sh('/bin/sh', '-c', 'ps -axo comm= | grep -i claude | sort | uniq -c')[1])
    for p in ('Application Support/Claude', 'Logs/Claude', 'Application Support/Claude-3p'): show(home / 'Library' / p)
    print(sh('/bin/sh', '-c', 'ls -d ~/Library/*/*nthropic* ~/Library/*/*laude* 2>/dev/null')[1].replace(str(home), '~'))
    sh('pkill', '-x', 'Claude'); time.sleep(5)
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
    print(p.stdout.read(1500))
    print(sh('sudo', 'apt-get', 'remove', '-y', 'claude-desktop')[1][-400:])
    print(sh('dpkg-query', '-W', '-f=${Package} ${db:Status-Status}\n', 'claude-desktop')); show(home / '.config/Claude', 1)
