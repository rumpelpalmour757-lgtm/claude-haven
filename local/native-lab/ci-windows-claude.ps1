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

function Send($k) { try { [Windows.Forms.SendKeys]::SendWait($k) } catch { Case 'keys-refused' '' }; Start-Sleep 1 }
function NewBrowsers($had) { (@(Mine msedge.exe; Mine chrome.exe; Mine firefox.exe) | Where-Object Id -notin $had | Group-Object Who | ForEach-Object { "$($_.Name)=$($_.Count)" }) -join ' ' }

# Start as B, let B record its own processes, then look from A.
function RunCase($n, $start, $more, $typed = 'unknown') {
  (New-Object -ComObject Shell.Application).MinimizeAll(); Start-Sleep 1; Base; $t = Get-Date; $r = & $start; Start-Sleep 8; Attest
  if ($more -contains '-exe') { $more = $more + '-trusted' + $(if (Trusted $more[$more.IndexOf('-exe') + 1]) { 'yes' } else { 'no' }) }
  Case "$n-start" "$r"; Look $n ($more + '-page', 'welcome') $typed
  Case "$n-seconds" ([int]((Get-Date) - $t).TotalSeconds)
}

$setup = Get-ChildItem "$root\dl" -Filter Claude.exe | Where-Object { Trusted $_.FullName } | Select-Object -First 1
if ($setup) {
  Case 'classic-install-B' (AsB "`"$($setup.FullName)`" --silent" 240000); Start-Sleep 15; Shot 'classic-install'
  StopClaude all
  $home_ = "C:\Users\$user\AppData\Local\AnthropicClaude"
  $exe = Get-ChildItem $home_ -Recurse -Filter claude.exe -ErrorAction Ignore | Where-Object { $_.DirectoryName -match 'app-' } | Select-Object -Last 1
  Case 'classic-files' "found=$([bool]$exe) trusted=$(if ($exe) { Trusted $exe.FullName }) version=$($exe.VersionInfo.ProductVersion)"
  if ($exe -and (Trusted $exe.FullName)) {
    $m = @('-exe', $exe.FullName); $go = { AsB "`"$($exe.FullName)`"" 0 }
    foreach ($i in 1..3) { StopClaude all; RunCase "classic-T01-$i" $go $m }
    # Welcome page only: press its button, send nothing, see whose browser opens.
    $had = @(Mine msedge.exe; Mine chrome.exe; Mine firefox.exe).Id
    Case 'classic-click-start' (& $lab click -y 0.88); Start-Sleep 12; Shot 'classic-after-click'
    Case 'classic-new-browser-owner' (NewBrowsers $had)
    # Typing: select all and copy back what arrived, through the shared clipboard.
    $c = & $lab click -y 0.475; Set-Clipboard 'empty'
    if (($c | ConvertFrom-Json).target_in_front) { [Windows.Forms.SendKeys]::SendWait('虚构测试 lab42'); Start-Sleep 1; Send '^{a}'; Send '^{c}' }
    Case 'classic-typing' "front=$(($c | ConvertFrom-Json).target_in_front) copied-back=$((Get-Clipboard -Raw) -like '*虚构测试 lab42*')"; Shot 'classic-typed'
    Send '{DEL}'
    # An ordinary outside link, not a sign-in button: whose browser opens it?
    $had = @(Mine msedge.exe; Mine chrome.exe; Mine firefox.exe).Id
    NoWsl; Case 'classic-link-click' (& $lab click -x 0.647 -y 0.632); Start-Sleep 25; Shot 'classic-link'
    Case 'classic-link-browser-owner' (NewBrowsers $had); Case 'classic-link-front' (& $lab front-kind)
    Mine msedge.exe | Where-Object Id -notin $had | ForEach-Object { Stop-Process -Id $_.Id -Force -ErrorAction Ignore }
    RunCase 'classic-T04-again' $go $m
    Base; $null = & $go; Case 'classic-T04-double-start' (& $go); Start-Sleep 8; Attest; Look 'classic-T04-double' ($m + '-page', 'welcome', '-trusted', 'yes')
    Case 'classic-data' "B-folder=$(Test-Path "C:\Users\$user\AppData\Roaming\Claude") A-folder=$(Test-Path "$env:APPDATA\Claude")"
    # The same look from a token without administrator rights, as A has daily.
    $o = "$root\limited.txt"; Attest
    Set-Content "$root\limited.cmd" "@`"$lab`" whoami > `"$o`" 2>&1`r`n@`"$lab`" observe -b $sid -requested -accepted yes -page welcome -trusted yes -baseline `"$root\base.json`" -attest `"$drop\attest.json`" -switched no -exe `"$($exe.FullName)`" -wait 10s >> `"$o`" 2>&1"
    runas.exe /trustlevel:0x20000 "$root\limited.cmd" | Out-Null; Start-Sleep 14; Case 'classic-A-without-admin' (Get-Content $o -ErrorAction Ignore)
    # The kit for a real computer, through the real runas prompt and its own
    # folder rights. Only the "not as administrator" check is off here.
    StopClaude all; $kit = 'C:\HavenLab'; $here = "$PSScriptRoot\real-windows"; $out = "$here\结果.txt"
    $cpu = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'x64' }; Copy-Item $lab "$here\nwlab-$cpu.exe"
    Add-Type -TypeDefinition @'
using System; using System.Runtime.InteropServices;
public static class Con {
  [DllImport("user32", CharSet=CharSet.Unicode)] static extern IntPtr FindWindowW(string c, string t);
  [DllImport("user32")] static extern bool SetForegroundWindow(IntPtr h);
  [DllImport("user32")] static extern IntPtr GetForegroundWindow();
  [DllImport("user32")] static extern void keybd_event(byte k, byte s, uint f, UIntPtr e);
  public static bool Front(string title) {
    foreach (var t in new[]{ title, "Administrator: " + title, title + " - runas" }) {
      var h = FindWindowW("ConsoleWindowClass", t); if (h == IntPtr.Zero) continue;
      keybd_event(0x12, 0, 0, UIntPtr.Zero); SetForegroundWindow(h); keybd_event(0x12, 0, 2, UIntPtr.Zero);
      System.Threading.Thread.Sleep(500); return GetForegroundWindow() == h;
    }
    return false;
  }
}
'@
    function Kit($n, $more, $secret) {
      Remove-Item $out -ErrorAction Ignore; $old = Get-Content "$kit\drop\go.txt" -ErrorAction Ignore
      Start-Process conhost.exe "powershell.exe -NoProfile -ExecutionPolicy Bypass -File `"$here\a-side.ps1`" -B $user -Seconds 15 -Rehearsal $more"
      if ($secret) { Start-Sleep 12; NoWsl; Case "$n-prompt" ([Con]::Front('Haven lab A')); Start-Sleep 1; Shot "$n-prompt"; Send "$secret{ENTER}" }
      foreach ($i in 1..90) { Start-Sleep 1; if (Test-Path $out) { break }; $g = Get-Content "$kit\drop\go.txt" -ErrorAction Ignore; if ($g -and "$g" -ne "$old") { break } }
      if (!(Test-Path $out)) {
        Start-Sleep 10; NoWsl; Case "$n-click" (& $lab click -x 0.5 -y 0.3); Start-Sleep 24; Shot $n
        NoWsl; Case "$n-ask" ([Con]::Front('Haven lab A')); Shot "$n-ask"; Start-Sleep 1; foreach ($i in 1..3) { Send 'n{ENTER}' }; Start-Sleep 6
      }
      Case $n (Get-Content $out -Encoding UTF8 -ErrorAction Ignore); if (!(Test-Path $out)) { Shot "$n-stuck"; Case "$n-b" (Get-Content "$kit\drop\b.json" -ErrorAction Ignore) }
      Case "$n-left" "private=$(Test-Path "$env:LOCALAPPDATA\haven-lab-private.txt") owners=$(Owners claude.exe)"
      Get-CimInstance Win32_Process -Filter "Name='powershell.exe'" | Where-Object CommandLine -like '*a-side.ps1*' | ForEach-Object { taskkill.exe /f /t /pid $_.ProcessId | Out-Null }
    }
    Kit 'kit-T01' '-Case T01' $pw
    Kit 'kit-T04-twice' '-Case T04 -Twice' $null
    Set-Content "$kit\drop\stop.txt" 1; StopClaude all; Start-Sleep 12
    Kit 'kit-T05' '-Case T05' 'wrong'
    Remove-Item $kit -Recurse -Force -ErrorAction Ignore; Case 'kit-folder-left' (Test-Path $kit)
    # T05: refused sign-in must start nothing.
    StopClaude all
    Case 'classic-T05-wrong-password' ([AsUser]::Run($user, 'wrong', "`"$($exe.FullName)`"", $drop, 0))
    Disable-LocalUser -SID $sid; Case 'classic-T05-disabled' (& $go); Enable-LocalUser -SID $sid
    Start-Sleep 5; Case 'classic-T05-after' (Owners claude.exe)
    $i = Start-Process $setup.FullName '--silent' -PassThru; $null = $i.WaitForExit(120000); Start-Sleep 15; StopClaude all
    $mine = Get-ChildItem "$env:LOCALAPPDATA\AnthropicClaude" -Recurse -Filter claude.exe -ErrorAction Ignore | Where-Object { $_.DirectoryName -match 'app-' } | Select-Object -Last 1
    if ($mine) {
      Start-Process $mine.FullName; Start-Sleep 12; Shot 'classic-A-open'; RunCase 'classic-T02-A-open' $go $m; Case 'classic-T02-owners' (Owners claude.exe)
      StopClaude B; Get-Process claude -ErrorAction Ignore | Where-Object { $_.MainWindowHandle -ne [IntPtr]::Zero } | ForEach-Object { $null = $_.CloseMainWindow() }; Start-Sleep 4
      $left = @(Mine claude.exe | Where-Object Who -eq A).Count; $shown = @(Get-Process claude -ErrorAction Ignore | Where-Object { $_.MainWindowHandle -ne [IntPtr]::Zero }).Count
      if ($left -and !$shown) { RunCase 'classic-T03-A-tray' $go $m } else { Case 'classic-T03-A-tray' "condition not reproduced: A processes=$left windows=$shown" }
      StopClaude B; Case 'classic-T10-after-B-stopped' (Owners claude.exe)
    }
    StopClaude all
  }
}

$msix = Get-ChildItem "$root\dl" -Filter *.msix | Select-Object -First 1
if ($msix) {
  Case 'msix-file' "$([int]($msix.Length/1MB))MB trusted=$(Trusted $msix.FullName)"
  try { $null = Add-AppxProvisionedPackage -Online -PackagePath $msix.FullName -SkipLicense; Case 'msix-provision' 'ok' } catch { Case 'msix-provision' $_.Exception.Message }
  $mx = @('-trusted', $(if (Trusted $msix.FullName) { 'yes' } else { 'no' }))
  $q = '$p=@(Get-AppxPackage -Name Claude); "count=$($p.Count) status=$($p.Status) kind=$($p.SignatureKind) version=$($p.Version)"'
  Case 'msix-registered-B-before' (PsB $q)
  Case 'msix-register-B' (PsB "try { Add-AppxPackage -Path '$($msix.FullName)' -ErrorAction Stop; 'ok' } catch { `$_.Exception.Message }")
  Case 'msix-registered-B-after' (PsB $q)
  StopClaude all
  RunCase 'msix-T01-shell' { OutB "$lab shell" } $mx
  StopClaude all
  RunCase 'msix-T01-activate' { OutB "$lab activate" } $mx
  StopClaude all
  try { Add-AppxPackage -Path $msix.FullName -ErrorAction Stop; Case 'msix-register-A' 'ok' } catch { Case 'msix-register-A' $_.Exception.Message }
  & $lab shell | Out-Null; Start-Sleep 20; Shot 'msix-A-open'
  RunCase 'msix-T02-shell' { OutB "$lab shell" } $mx
  StopClaude B
  RunCase 'msix-T02-activate' { OutB "$lab activate" } $mx
}
