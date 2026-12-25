# Dot-sourced by ci-windows.ps1. Uses the publisher's own installers, found
# through the public winget manifest, and stops at the welcome page.
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'x64' }
$info = winget show --id Anthropic.Claude --exact --source winget --accept-source-agreements --disable-interactivity 2>&1 | Out-String
Case 'winget' (($info -split '\r?\n' | Where-Object { $_ -match 'Version|Installer (Type|Url)' }) -join ' | ')
$null = mkdir "$root\dl" -Force
winget download --id Anthropic.Claude --exact --source winget --architecture $arch --accept-source-agreements --accept-package-agreements --disable-interactivity -d "$root\dl" 2>&1 | Out-String | Write-Host
foreach ($f in Get-ChildItem "$root\dl" -File | Where-Object Extension -in '.exe', '.msix') {
  $s = Get-AuthenticodeSignature $f.FullName
  Case 'download' "$($f.Extension) $([int]($f.Length/1MB))MB signature=$($s.Status) publisher=$($s.SignerCertificate.Subject -match 'O="?Anthropic, PBC')"
}
function Trusted($f) { $s = Get-AuthenticodeSignature $f; $s.Status -eq 'Valid' -and $s.SignerCertificate.Subject -match 'O="?Anthropic, PBC' }

# Start as B, let B record its own processes, then look from A.
function RunCase($n, $start, $more, $typed = 'unknown') {
  Base; $t = Get-Date; $r = & $start; Start-Sleep 15; Attest
  Case "$n-start" "$r"; $null = Look $n $more $typed; Attest
  Case "$n-seconds" ([int]((Get-Date) - $t).TotalSeconds)
}

$setup = Get-ChildItem "$root\dl" -Filter *.exe | Where-Object { Trusted $_.FullName } | Select-Object -First 1
if ($setup) {
  Case 'classic-install-B' (AsB "`"$($setup.FullName)`" --silent" 240000); Start-Sleep 15; Shot 'classic-install'
  StopClaude all
  $home_ = "C:\Users\$user\AppData\Local\AnthropicClaude"
  $exe = Get-ChildItem $home_ -Recurse -Filter claude.exe -ErrorAction Ignore | Where-Object { $_.DirectoryName -match 'app-' } | Select-Object -Last 1
  Case 'classic-files' "found=$([bool]$exe) trusted=$(if ($exe) { Trusted $exe.FullName }) version=$($exe.VersionInfo.ProductVersion)"
  if ($exe) {
    $m = @('-exe', $exe.FullName); $go = { AsB "`"$($exe.FullName)`"" 0 }
    foreach ($i in 1..3) { StopClaude all; RunCase "classic-T01-$i" $go $m }
    RunCase 'classic-T04-again' $go $m
    StopClaude all
    Start-Process $setup.FullName '--silent' -Wait; Start-Sleep 15; StopClaude all
    $mine = Get-ChildItem "$env:LOCALAPPDATA\AnthropicClaude" -Recurse -Filter claude.exe -ErrorAction Ignore | Where-Object { $_.DirectoryName -match 'app-' } | Select-Object -Last 1
    if ($mine) { Start-Process $mine.FullName; Start-Sleep 20; Shot 'classic-A-open'; RunCase 'classic-T02-A-open' $go $m }
    StopClaude all
  }
}

$msix = Get-ChildItem "$root\dl" -Filter *.msix | Select-Object -First 1
if (!$msix) {
  $url = "https://claude.ai/api/desktop/win32/$arch/msix/latest/redirect"
  try { Invoke-WebRequest $url -OutFile "$root\dl\Claude.msix"; $msix = Get-Item "$root\dl\Claude.msix" } catch { Case 'msix-download' $_.Exception.Message }
}
if ($msix) {
  Case 'msix-file' "$([int]($msix.Length/1MB))MB trusted=$(Trusted $msix.FullName)"
  try { $null = Add-AppxProvisionedPackage -Online -PackagePath $msix.FullName -SkipLicense; Case 'msix-provision' 'ok' } catch { Case 'msix-provision' $_.Exception.Message }
  $q = '$p=@(Get-AppxPackage -Name Claude); "count=$($p.Count) status=$($p.Status) kind=$($p.SignatureKind) version=$($p.Version)"'
  Case 'msix-registered-B-before' (PsB $q)
  Case 'msix-register-B' (PsB "try { Add-AppxPackage -Path '$($msix.FullName)' -ErrorAction Stop; 'ok' } catch { `$_.Exception.Message }")
  Case 'msix-registered-B-after' (PsB $q)
  StopClaude all
  RunCase 'msix-T01-shell' { OutB "$lab shell" } @()
  StopClaude all
  RunCase 'msix-T01-activate' { OutB "$lab activate" } @()
  StopClaude all
  try { Add-AppxPackage -Path $msix.FullName -ErrorAction Stop; Case 'msix-register-A' 'ok' } catch { Case 'msix-register-A' $_.Exception.Message }
  & $lab shell | Out-Null; Start-Sleep 20; Shot 'msix-A-open'
  RunCase 'msix-T02-shell' { OutB "$lab shell" } @()
  RunCase 'msix-T02-activate' { OutB "$lab activate" } @()
}
