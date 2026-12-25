# Dot-sourced by ci-windows.ps1. Uses the publisher's own installers from its
# download host, and stops at the welcome page.
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'x64' }
$null = mkdir "$root\dl" -Force
$latest = "https://claude.ai/api/desktop/win32/$arch/msix/latest/redirect"
$url = curl.exe -s -o NUL -m 30 -w '%{redirect_url}' $latest
if ($url -notlike 'https://downloads.claude.ai/releases/win32/*.msix') { throw 'official download address not found' }
Case 'version' ($url -split '/')[-2]
foreach ($e in 'msix', 'exe') { curl.exe -sSf -m 300 -o "$root\dl\Claude.$e" ($url -replace 'msix$', $e); if ($LASTEXITCODE) { Case "download-$e" "curl $LASTEXITCODE" } }
foreach ($f in Get-ChildItem "$root\dl" -File | Where-Object Extension -in '.exe', '.msix') {
  $s = Get-AuthenticodeSignature $f.FullName
  Case 'download' "$($f.Extension) $([int]($f.Length/1MB))MB signature=$($s.Status) publisher=$($s.SignerCertificate.Subject -match 'O="?Anthropic, PBC')"
}
function Trusted($f) { $s = Get-AuthenticodeSignature $f; $s.Status -eq 'Valid' -and $s.SignerCertificate.Subject -match 'O="?Anthropic, PBC' }

# Start as B, let B record its own processes, then look from A.
function RunCase($n, $start, $more, $typed = 'unknown') {
  (New-Object -ComObject Shell.Application).MinimizeAll(); Start-Sleep 1; Base; $t = Get-Date; $r = & $start; Start-Sleep 8; Attest
  Case "$n-start" "$r"; Look $n $more $typed; Attest
  Case "$n-seconds" ([int]((Get-Date) - $t).TotalSeconds)
}

$setup = Get-ChildItem "$root\dl" -Filter Claude.exe | Where-Object { Trusted $_.FullName } | Select-Object -First 1
if ($setup) {
  Case 'classic-install-B' (AsB "`"$($setup.FullName)`" --silent" 240000); Start-Sleep 15; Shot 'classic-install'
  StopClaude all
  $home_ = "C:\Users\$user\AppData\Local\AnthropicClaude"
  $exe = Get-ChildItem $home_ -Recurse -Filter claude.exe -ErrorAction Ignore | Where-Object { $_.DirectoryName -match 'app-' } | Select-Object -Last 1
  Case 'classic-files' "found=$([bool]$exe) trusted=$(if ($exe) { Trusted $exe.FullName }) version=$($exe.VersionInfo.ProductVersion)"
  if ($exe) {
    $m = @('-exe', $exe.FullName); $go = { AsB "`"$($exe.FullName)`"" 0 }
    foreach ($i in 1..3) { StopClaude all; RunCase "classic-T01-$i" $go $m }
    # Welcome page only: press its button and type made-up text, send nothing.
    Case 'classic-click-start' (& $lab click -y 0.88); Start-Sleep 12; Shot 'classic-after-click'
    Case 'classic-browser-owner' "$(Owners msedge.exe) $(Owners chrome.exe) $(Owners firefox.exe)"
    RunCase 'classic-T04-again' $go $m
    Base; $null = & $go; Case 'classic-T04-double-start' (& $go); Start-Sleep 8; Attest; Look 'classic-T04-double' $m
    Case 'classic-data' "B-folder=$(Test-Path "C:\Users\$user\AppData\Roaming\Claude") A-folder=$(Test-Path "$env:APPDATA\Claude")"
    # The same look from a token without administrator rights, as A has daily.
    $o = "$root\limited.txt"; Attest
    Set-Content "$root\limited.cmd" "@`"$lab`" whoami > `"$o`" 2>&1`r`n@`"$lab`" observe -b $sid -baseline `"$root\base.json`" -attest `"$drop\attest.json`" -switched no -exe `"$($exe.FullName)`" -wait 10s >> `"$o`" 2>&1"
    runas.exe /trustlevel:0x20000 "$root\limited.cmd" | Out-Null; Start-Sleep 14; Case 'classic-A-without-admin' (Get-Content $o -ErrorAction Ignore)
    # T05: refused sign-in must start nothing.
    StopClaude all
    Case 'classic-T05-wrong-password' ([AsUser]::Run($user, 'wrong', "`"$($exe.FullName)`"", $drop, 0))
    Disable-LocalUser -SID $sid; Case 'classic-T05-disabled' (& $go); Enable-LocalUser -SID $sid
    Start-Sleep 5; Case 'classic-T05-after' (Owners claude.exe)
    Start-Process $setup.FullName '--silent' -Wait; Start-Sleep 15; StopClaude all
    $mine = Get-ChildItem "$env:LOCALAPPDATA\AnthropicClaude" -Recurse -Filter claude.exe -ErrorAction Ignore | Where-Object { $_.DirectoryName -match 'app-' } | Select-Object -Last 1
    if ($mine) {
      Start-Process $mine.FullName; Start-Sleep 12; Shot 'classic-A-open'; RunCase 'classic-T02-A-open' $go $m; Case 'classic-T02-owners' (Owners claude.exe)
      StopClaude B; Get-Process claude | Where-Object MainWindowHandle | ForEach-Object { $null = $_.CloseMainWindow() }; Start-Sleep 4
      Case 'classic-T03-before' (Owners claude.exe); RunCase 'classic-T03-A-tray' $go $m
      StopClaude B; Case 'classic-T10-after-B-stopped' (Owners claude.exe)
    }
    StopClaude all
  }
}

$msix = Get-ChildItem "$root\dl" -Filter *.msix | Select-Object -First 1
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
