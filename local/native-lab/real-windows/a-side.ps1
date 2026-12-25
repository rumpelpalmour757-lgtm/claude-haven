# 真机测试，由 A 在自己的桌面用普通 PowerShell 运行（不要“以管理员身份运行”）：
#   powershell -ExecutionPolicy Bypass -File .\a-side.ps1 -B 测试用户名 -Case T01
# B 的密码只输入给 Windows 自带的 runas，本脚本不接收、不保存。
param([Parameter(Mandatory)][string]$B, [string]$Case = 'T01', [int]$Seconds = 25, [switch]$Twice, [switch]$Rehearsal)
$ErrorActionPreference = 'Stop'; $Host.UI.RawUI.WindowTitle = 'Haven lab A'
$here = Split-Path -Parent $MyInvocation.MyCommand.Path
$dir = Join-Path $env:SystemDrive 'HavenLab'; $drop = Join-Path $dir 'drop'; $out = Join-Path $here '结果.txt'
$sid = (New-Object Security.Principal.NTAccount($env:COMPUTERNAME, $B)).Translate([Security.Principal.SecurityIdentifier]).Value
$me = [Security.Principal.WindowsIdentity]::GetCurrent()
if ($me.User.Value -eq $sid) { throw '请由 A 运行，并把 -B 写成另一个用户' }
$admin = ([Security.Principal.WindowsPrincipal]$me).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
if ($admin -and !$Rehearsal) { throw '请用普通 PowerShell，不要以管理员身份运行' }
function ReadB($f) { try { [IO.File]::ReadAllText("$drop\$f") | ConvertFrom-Json } catch { $null } }
function WaitB($test, $sec) { for ($i = 0; $i -lt $sec; $i++) { $v = ReadB 'b.json'; if ($v) { if ($v.state -eq 'failed') { throw "B 侧停止：$($v.why)" }; if (& $test $v) { return $v } }; Start-Sleep 1 }; throw 'B 侧没有回应' }

$lab = Join-Path $dir 'nwlab.exe'; $env:HAVEN_LAB_B = $sid; $mark = Join-Path $dir 'haven-lab.txt'
$alive = $false; if (Test-Path "$drop\attest.json") { $alive = ((Get-Date) - (Get-Item "$drop\attest.json").LastWriteTime).TotalSeconds -lt 8 }
if ($alive -and $Case -eq 'T05') { throw 'B 的测试窗口还开着。请先关掉它，等 10 秒再运行 T05' }
if (!$alive) {
  if ((Test-Path $dir) -and !(Test-Path $mark)) { throw "$dir 已经存在，而且不是本工具建的。没有改动它，请先改名" }
  if (!(Test-Path $dir)) { $null = New-Item -ItemType Directory $dir, $drop; Set-Content $mark 'Haven lab' }
  # B 只能读取程序，只能写 drop。A 之外的普通用户没有权限。
  $null = icacls $dir /inheritance:r /grant "*$($me.User.Value):(OI)(CI)F" "*${sid}:(OI)(CI)RX" '*S-1-5-18:(OI)(CI)F' '*S-1-5-32-544:(OI)(CI)F'; if ($LASTEXITCODE) { throw '测试目录的权限没有设好，已停止' }
  $null = icacls $drop /grant "*${sid}:(OI)(CI)M"; if ($LASTEXITCODE) { throw '测试目录的权限没有设好，已停止' }
  $cpu = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'x64' }
  Copy-Item (Join-Path $here "nwlab-$cpu.exe") $lab -Force; Copy-Item (Join-Path $here 'b-side.ps1') $dir -Force
  Remove-Item "$drop\*" -Force -ErrorAction SilentlyContinue
  Write-Host '下面由 Windows 询问 B 的密码（输入时不显示）：' -ForegroundColor Cyan
  & runas.exe /profile /user:"$env:COMPUTERNAME\$B" "powershell.exe -NoProfile -ExecutionPolicy Bypass -File $dir\b-side.ps1 -Dir $dir"
  if ($LASTEXITCODE) { "$Case 启动被拒绝或取消：没有启动任何程序，不计为通过" | Tee-Object -Append $out; exit 1 }
}
$b_ = WaitB { param($v) $v.state -in 'ready', 'started' } 1200

$private = Join-Path $env:LOCALAPPDATA 'haven-lab-private.txt'
try {
'虚构的私人样本' | Set-Content $private -Encoding UTF8; '虚构的工作样本' | Set-Content "$drop\work.txt" -Encoding UTF8
$private | Set-Content "$drop\private-path.txt" -Encoding UTF8
Remove-Item "$drop\files.json" -Force -ErrorAction SilentlyContinue
& $lab baseline -out "$dir\base.json"
$ticket = [guid]::NewGuid().ToString('N') + $(if ($Twice) { '-twice' }); Set-Content "$drop\go.txt" $ticket
$b_ = WaitB { param($v) $v.ticket -eq $ticket } 30
Write-Host "已请求以 B 启动。窗口出现后点一下它；若弹出的是 A 自己的 Claude，不要输入。" -ForegroundColor Yellow
$r = & $lab front -baseline "$dir\base.json" -attest "$drop\attest.json" -exe $b_.exe -trusted $b_.trusted -requested -accepted yes -switched ask -wait "${Seconds}s"
$f = ReadB 'files.json'
} finally { Remove-Item $private, "$drop\private-path.txt" -Force -ErrorAction SilentlyContinue }
$os = Get-CimInstance Win32_OperatingSystem
$line = "$Case | $($os.Caption) $($os.Version) $env:PROCESSOR_ARCHITECTURE | Claude $($b_.version) 旧版exe | 工作样本可读=$($f.work) 私人样本可读=$($f.private) | $r"
$line | Tee-Object -Append $out
$j = $r | ConvertFrom-Json
Write-Host "窗口结论：$($j.result.window)　启动：$($j.result.launch)　$($j.result.why -join '；')" -ForegroundColor Green
Write-Host "已追加到 结果.txt。全部测完后运行：Set-Content $drop\stop.txt 1"
