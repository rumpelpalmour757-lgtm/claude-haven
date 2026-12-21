# Run only after verify05.sh. Requires normal Python assertions.
if not __debug__: raise SystemExit("Assertions required")
import hashlib, os, struct, zipfile, stat, re
from pathlib import Path
from html.parser import HTMLParser
os.chdir(Path(__file__).resolve().parent)
out=Path('../output')
out.mkdir(exist_ok=True)
Path('release').mkdir(exist_ok=True)
stage={'Windows':'Windows 已编译，尚未签名或真机验收。','macOS':'此包尚不能断网。Mac 系统扩展只有源码。'}
guard={'Windows':"""<div class="row"><b><kbd>18</kbd> 对照账户</b><p>工作账户选 3 记下核对码。只支持本地专用标准用户。18 查登记和可读取的规则。直接登录主账户管理员，不要借用另一人的凭据。单独以管理员身份打开 <strong>HavenGuard.exe</strong>，ARM64 使用 <strong>HavenGuard-ARM64.exe</strong>。普通版请保持普通权限。</p></div>
<div class="row"><b>启用与恢复</b><p>管理端选 1，核查目标名称和 SID，记下原 SID。仅在唯一目标正确时按提示输入 LOCK 和核对码。选 2 读取实际规则。<strong>撤回请选 3、核对 SID 后输入 RESTORE。</strong> 丢失登记时用 4 只读核对线索，独立核实原 SID 后再应急撤回。请先阅读 CONTROL.md。</p></div>""",
'macOS':"""<div class="row"><b><kbd>18</kbd> 检查组件</b><p><strong>这个包没有已签名的 HavenFilter.app。</strong> 需由有苹果开发者授权的团队在 Mac 上按 mac-filter/README.md 构建、签名、公证和部署。缺少组件时不会启用系统过滤。</p></div>
<div class="row"><b>安装后启用与恢复</b><p>两边选 18 时分别输入部署者提供的 Team ID 和完整应用标识。工作账户填写主账户短用户名，生成核对码。主账户管理员输入工作短用户名#核对码，核实双方后申请限制。<strong>管理员撤回时选“撤回并移除”</strong>，再核实系统状态。</p></div>"""}
plat={
 'Windows':("Intel / AMD 64 位请运行 <strong>HavenLocal.exe</strong>。ARM64 请运行 <strong>HavenLocal-ARM64.exe</strong>。","请将新用户类型设为“标准用户”。","Windows 版仅自动打开与核对规则匹配的原版 MSIX 安装和官方独立 CLI。"),
 'macOS':("在访达中打开 <strong>HavenLocal</strong>。这个通用程序支持 Apple 芯片和 Intel，会打开终端。","请将新用户类型设为“普通”。","Mac 版会在标准应用目录查找 Claude.app，并检查原版命令行的路径和签名。")
}
class Verify(HTMLParser):
 def handle_starttag(self,tag,attrs):
  assert tag not in ['script','object','iframe','img']
  for k,v in attrs:
   if k in ['src','href']: assert v.startswith('#')
   assert not k.startswith('on')
def guide(osname):
 entry,account,sign=plat[osname]
 s=Path('start.tmpl').read_text().replace('@entry@',entry).replace('@account@',account).replace('@sign@',sign).replace('@platform@',osname).replace('@guard@',guard[osname]).replace('@stage@',stage[osname])
 assert not re.search(r'@\w+@',s)
 assert all(('#'+a[1:]) in s and 'id="'+a[1:]+'"' in s for a in re.findall('href="(#[^"]+)"',s))
 assert all(word in s for word in ['ACCEPTANCE.html','0.7.0','PRIMARY','ONLINE','19 → 6','19 → 3','<kbd>18</kbd>', 'CONTROL.md','0.5.0',stage[osname]])
 a=Verify()
 a.feed(s)
 a.close()
 (Path('release')/(osname+'.html')).write_text(s)
 return s.encode()
def sha(data):
 return hashlib.sha256(data).hexdigest()
def verifyBin(osname):
 if osname=='Windows':
  result={}
  for arch,title in [('amd64','HavenLocal.exe'),('arm64','HavenLocal-ARM64.exe')]:
   b=Path('obj/Haven-windows-'+arch).read_bytes()
   pe=struct.unpack_from('<I',b,60)[0]
   assert b[pe:pe+4]==b'PE\0\0' and struct.unpack_from('<H',b,pe+4)[0]==(0xaa64 if arch=='arm64' else 0x8664)
   assert struct.unpack_from('<H',b,pe+24+68)[0]==3
   result[title]=b
   b=Path("obj/Guard-"+arch+".exe").read_bytes()
   pe=struct.unpack_from('<I',b,60)[0]
   assert b[pe:pe+4]==bytes([80,69,0,0]) and struct.unpack_from('<H',b,pe+4)[0]==(0xaa64 if arch=='arm64' else 0x8664)
   assert struct.unpack_from('<H',b,pe+24+68)[0]==3
   assert '修订 3'.encode() in b and b'0.5.0' in b and b'LsaEnumerateAccountRights' in b and b'FwpmFilterEnum0' in b and b'WTSQuerySessionInformationW' in b
   assert all(x in b for x in [b'FwpmFilterAdd0',b'FwpmFilterDeleteByKey0',b'FwpmTransactionAbort0',b'WorkUserV1',b'RESTORE'])
   result[title.replace('HavenLocal','HavenGuard')]=b
  return result
 b=Path('obj/HavenLocal').read_bytes()
 assert struct.unpack_from('>II',b)==(0xcafebabe,2)
 for i,a in enumerate(['amd64','arm64']):
  cpu,sub,off,n,alignment=struct.unpack_from('>IIIII',b,8+20*i)
  assert cpu==[0x1000007,0x100000c][i] and off%(2**alignment)==0
  assert b[off:off+n]==Path('obj/Haven-darwin-'+a).read_bytes()
 return {'HavenLocal':b}
assert len(re.findall('^--- PASS:',Path('tests.txt').read_text(),re.M))>=181
for item in ['PASS: 216 console cases + 32 registration cases','30 synthetic signing checks','32 个拒绝样例']:
 assert item in Path('release-build.log').read_text()
for item in ['TestUISanitizeWindowsHomeVariants','TestUILineByteBoundary','TestUILineRejectsPaddedConfirmation','TestCacheRestoreScale','TestCacheIncompleteListCancelsSelection','TestUIReportKeepsOnlyCurrentAccountSample','TestEnrollmentStopsBeforeFirstRuleAfterRoleDrift','TestLabLoopbackSockets','TestProbeUsesBothAccountTypeAndPreparedRole','TestPreCommitIdentityCheckProtectsChangedReceipt']:
 assert '--- PASS: '+item+' (' in Path('tests.txt').read_text()
assert 'PASS  Menu' in Path('release-build.log').read_text()
assert not any(s in Path('tests.txt').read_text() for s in ['--- SKIP:', '--- FAIL:'])
assert Path('race.log').read_text().count('ok  ')>=4 and 'FAIL' not in Path('race.log').read_text()
assert 'PASS: 256' in Path('release-build.log').read_text() and 'PASS: host' in Path('release-build.log').read_text()
assert 'PASS verification suite (Linux, no native execution)' in Path("release-build.log").read_text()
assert 'KIT_VERSION = "0.7.0"' in Path('product/kitref/environment_report.py').read_text()
assert len(re.findall(r"^[|] [HML]-[0-9]+",Path("REVIEW.md").read_text(),re.M))==20
assert 'PASS: offline checklist' in Path('release-build.log').read_text() and 'PASS lab' in Path('release-build.log').read_text()
for osname in ['windows','darwin']:
 for arch in ['amd64','arm64']:
  contents=Path('obj/Haven-'+osname+'-'+arch).read_bytes()
  assert '修订 3'.encode() in contents
  assert b'KIT_VERSION = "0.7.0"' in contents and b'KIT_VERSION = "0.6.1"' not in contents and b'0.5.0' in contents
for platform in ['Windows','macOS','Source']:
 payload={f'LICENSES/{f.name}':f.read_bytes() for f in Path('LICENSES').iterdir()}
 payload.update({'README.md':Path('README.md').read_bytes(),'TESTS.md':Path('TESTS.md').read_bytes(),'NOTICES.txt':Path('NOTICES.txt').read_bytes()})
 for file in ("CONTROL.md","REVIEW.md","ACCEPTANCE.html","LAB.md","lab_echo.py","native-check/evidence.py"):
  payload[file]=Path(file).read_bytes()
 if platform=='Windows':
  payload['HavenGuard.md']=Path('product/cmd/HavenGuard/README.md').read_bytes()
  payload['Windows-WFP.md']=Path('product/internal/userblock/README.md').read_bytes()
 if platform in ('macOS','Source'):
  for name in ['Audit.h','Decision.h','Host.swift','Identity.c','Identity.h','Policy.swift','Provider.swift','README.md','build.sh','test-bundle.py','test-policy.c']:
   q=Path('mac-filter')/name
   assert not q.is_symlink()
   payload[q.as_posix()]=q.read_bytes()
 if platform=='Source':
  for name in ['check_acceptance.py','check_acceptance_browser.mjs','test_evidence.py','BUILD.md','universal.py','console_smoke.py','start.tmpl','rebuild.sh','tests.txt','race.log','release-build.log','pack05.py','verify05.sh']:
   payload[name]=Path(name).read_bytes()
  d=Path('product')
  for p in sorted(d.rglob('*')):
   assert not p.is_symlink()
   if p.is_file():
    assert p.suffix not in ['.haven','.exe','.pyc','.logins','.jsonl']
    payload[p.as_posix()]=p.read_bytes()
  for name in plat: payload['guides/'+name+'.html']=guide(name)
 else:
  payload['START.html']=guide(platform)
  payload.update(verifyBin(platform))
 assert not any(k.lower().endswith(('.zip','.logins','.jsonl','.key','.pfx','.p12','.pem','.mobileprovision','.provisionprofile')) for k in payload)
 assert all('0.5.0 修订 3' in payload[k].decode() for k in ('ACCEPTANCE.html','README.md'))
 if platform != 'Source':
  assert '0.5.0 修订 3' in payload['START.html'].decode()
 else:
  for name in plat:
   assert payload['guides/'+name+'.html'] == Path('guides',name+'.html').read_bytes()
 for name,data in payload.items():
  for needle in [b'/work'+b'space/scratch/',b'/home/'+b'agent/',b'libfile'+b'_fde',b'libdir'+b'_fde']:
   assert needle not in data,(name,needle)
 payload['SHA256SUMS.txt']=''.join(sha(v)+'  '+k+'\n' for k,v in sorted(payload.items())).encode()
 folder='Haven-Local-0.5.0-r3-'+platform+'/'
 dest=out/(folder.rstrip('/')+'.zip')
 with zipfile.ZipFile(dest,'w') as z:
  for name,data in sorted(payload.items()):
   e=zipfile.ZipInfo(folder+name,(2026,12,16,12,35,0))
   e.create_system=3
   e.external_attr=(stat.S_IFREG|(0o755 if name in ('HavenLocal','rebuild.sh','verify05.sh','mac-filter/build.sh') or name.endswith('.exe') else 0o644))<<16
   z.writestr(e,data,compress_type=zipfile.ZIP_DEFLATED,compresslevel=8)
 with zipfile.ZipFile(dest) as z:
  assert z.testzip() is None
  assert len(z.namelist())==len(payload)
  assert all(z.read(folder+n)==b for n,b in payload.items())
  if platform=='macOS':assert (z.getinfo(folder+'HavenLocal').external_attr>>16)&0o111
 print(dest.name,len(payload),'files',dest.stat().st_size,'bytes',sha(dest.read_bytes()))
