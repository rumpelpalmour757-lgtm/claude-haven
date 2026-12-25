# 由 a-side.ps1 以 B 的身份打开，不需要手动运行。只在 B 自己的目录里安装和启动官方 Claude。
param([Parameter(Mandatory)][string]$Dir)
$ErrorActionPreference = 'Stop'
$drop = Join-Path $Dir 'drop'; $lab = Join-Path $Dir 'nwlab.exe'
function Tell($v) { $v | ConvertTo-Json -Compress | Set-Content "$drop\b.tmp" -Encoding UTF8; Move-Item "$drop\b.tmp" "$drop\b.json" -Force }
function Trusted($f) { $s = Get-AuthenticodeSignature $f; ($s.Status -eq 'Valid') -and ($s.SignerCertificate.Subject -match 'O="?Anthropic, PBC') }
function Find-Claude { Get-ChildItem "$env:LOCALAPPDATA\AnthropicClaude" -Recurse -Filter claude.exe -ErrorAction SilentlyContinue | Where-Object { $_.DirectoryName -match '\\app-' } | Sort-Object LastWriteTime | Select-Object -Last 1 }
try {
  Write-Host '这是 B 的测试窗口。测试期间请保持打开。' -ForegroundColor Cyan
  if ((& $lab whoami | ConvertFrom-Json).admin_group -ne $false) { # also sees an administrator whose rights are switched off
    throw '这个账户是管理员。B 必须是标准用户。' }
  if (Get-AppxPackage -Name Claude) { throw 'B 已经装有新版打包的 Claude，两种安装会共用资料。为避免影响已有数据，测试停止。请换一个全新的测试用户。' }
  $exe = Find-Claude
  if (!$exe) {
    Write-Host 'B 还没有官方旧版 .exe 安装，将从 downloads.claude.ai 下载并核对签名（约 270 MB）。'
    $arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'x64' }
    $url = & curl.exe -s -o NUL -m 30 -w '%{redirect_url}' "https://claude.ai/api/desktop/win32/$arch/msix/latest/redirect"
    if ($url -notlike 'https://downloads.claude.ai/releases/win32/*.msix') { throw '没有取得官方下载地址' }
    $setup = Join-Path $env:TEMP 'Claude-lab-setup.exe'
    & curl.exe -Sf -m 900 -o $setup ($url -replace 'msix$', 'exe'); if ($LASTEXITCODE) { throw '下载失败' }
    if (!(Trusted $setup)) { throw '安装包签名不符，已停止' }
    $p = Start-Process $setup '--silent' -PassThru; $null = $p.WaitForExit(240000); Start-Sleep 10; $exe = Find-Claude
    Remove-Item $setup -ErrorAction SilentlyContinue
    Get-Process claude -ErrorAction SilentlyContinue | Where-Object { $_.Path -like "$env:LOCALAPPDATA\AnthropicClaude\*" } | Stop-Process -Force
  }
  if (!$exe) { throw '没有找到安装好的 Claude' }
  if (!(Trusted $exe.FullName)) { throw '已安装的 claude.exe 签名不符，已停止' }
  Tell @{ state = 'ready'; exe = $exe.FullName; version = $exe.VersionInfo.ProductVersion; trusted = 'yes' }
  Write-Host "就绪，版本 $($exe.VersionInfo.ProductVersion)。" -ForegroundColor Green
  $last = ''
  while (!(Test-Path "$drop\stop.txt")) {
    $go = "$(Get-Content "$drop\go.txt" -ErrorAction SilentlyContinue | Select-Object -First 1)" # plain text: 5.1 would write the file's details into the JSON
    if ($go -and $go -ne $last) {
      $last = $go; $exe = Find-Claude; $ok = Trusted $exe.FullName
      if ($ok) { Start-Process $exe.FullName; if ($go -like '*-twice') { Start-Process $exe.FullName } }
      Tell @{ state = 'started'; ticket = $go; exe = $exe.FullName; version = $exe.VersionInfo.ProductVersion; trusted = $(if ($ok) { 'yes' } else { 'no' }) }
    }
    & $lab attest -out "$drop\attest.tmp"; try { Move-Item "$drop\attest.tmp" "$drop\attest.json" -Force } catch { } # A may be reading it
    $w = Get-Content "$drop\work.txt" -ErrorAction SilentlyContinue
    $a = Get-Content "$drop\private-path.txt" -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($a) {
      $r = try { $null = [IO.File]::ReadAllText($a); 'yes' } catch [UnauthorizedAccessException] { 'no' } catch { 'unknown' }
      @{ work = $(if ($w) { 'yes' } else { 'no' }); private = $r } | ConvertTo-Json -Compress | Set-Content "$drop\files.json" -Encoding UTF8
    }
    Start-Sleep 1
  }
} catch { Tell @{ state = 'failed'; why = $_.Exception.Message }; Write-Host $_.Exception.Message -ForegroundColor Red; Start-Sleep 20 }
