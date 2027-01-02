$ErrorActionPreference='Stop'; $ProgressPreference='SilentlyContinue'
$h=@{Authorization="Bearer $env:GH_TOKEN"}
$rel=Invoke-RestMethod https://api.github.com/repos/2dust/v2rayN/releases/latest -Headers $h
$rel.tag_name; $rel.assets | % { "$($_.name) $($_.size) $($_.digest)" }
$a=$rel.assets | ? name -eq 'v2rayN-windows-64.zip' | select -First 1
if(!$a){ $a=$rel.assets | ? name -match '^v2rayN-windows-64.*zip$' | select -First 1 }
$dir="$env:RUNNER_TEMP\v2"; mkdir $dir | Out-Null
curl.exe -sSL -o "$env:RUNNER_TEMP\v.zip" $a.browser_download_url
Expand-Archive "$env:RUNNER_TEMP\v.zip" $dir
Get-ChildItem $dir -Recurse -File | select -First 400 | % { $_.FullName.Substring($dir.Length)+' '+$_.Length }
$exe=(Get-ChildItem $dir -Recurse -Filter v2rayN.exe | select -First 1).FullName
"EXE $exe"
dotnet --list-runtimes
"SESSION $((Get-Process -Id $PID).SessionId) user $env:USERNAME"
$p=Start-Process $exe -PassThru; Start-Sleep 20
Get-Process v2rayN -ErrorAction SilentlyContinue | % { "PROC $($_.Id) hwnd $($_.MainWindowHandle) title $($_.MainWindowTitle)" }
foreach($s in @($exe,$exe.ToLower())){ foreach($e in 'UTF8','Unicode'){ $b=[Security.Cryptography.MD5]::Create().ComputeHash([Text.Encoding]::$e.GetBytes($s)); $x=-join($b|%{$_.ToString('x2')})
 foreach($n in $x,$x.ToUpper()){ try { $ev=[Threading.EventWaitHandle]::OpenExisting($n); "EVENT ok $e $($s -ceq $exe) $n" } catch { "EVENT no $n $($_.Exception.InnerException.GetType().Name)" } } } }
$root=Split-Path $exe
Get-ChildItem $root\guiConfigs,$root\guiLogs,$root\binConfigs -Recurse -ErrorAction SilentlyContinue | % { "$($_.FullName.Substring($root.Length)) $($_.Length)" }
Get-Content $root\guiConfigs\guiNConfig.json -ErrorAction SilentlyContinue
python -c "import sqlite3,sys;c=sqlite3.connect(r'$root\guiConfigs\guiNDB.db');[print(r) for r in c.execute('select name,sql from sqlite_master')]; [print(t,c.execute('select * from '+t).fetchall()[:3]) for (t,) in c.execute('select name from sqlite_master where type=\'table\'').fetchall()]"
Add-Type -AssemblyName UIAutomationClient; Add-Type -AssemblyName UIAutomationTypes
$app=Get-Process v2rayN | select -First 1
if($app.MainWindowHandle -ne 0){ $w=[Windows.Automation.AutomationElement]::FromHandle($app.MainWindowHandle)
 $w.FindAll([Windows.Automation.TreeScope]::Descendants,[Windows.Automation.Condition]::TrueCondition) | % { "UIA $($_.Current.ControlType.ProgrammaticName) id=$($_.Current.AutomationId) name=$($_.Current.Name) en=$($_.Current.IsEnabled)" } | select -First 120
 $pat=$w.GetCurrentPattern([Windows.Automation.WindowPattern]::Pattern); $pat.Close(); Start-Sleep 3
 $app=Get-Process v2rayN -ErrorAction SilentlyContinue; "AFTER CLOSE procs $(@($app).Count) hwnd $($app.MainWindowHandle)"
 $q=Start-Process $exe -PassThru; Start-Sleep 4; $app=Get-Process v2rayN; "AFTER SECOND START procs $(@($app).Count) hwnd $($app.MainWindowHandle)" }
Get-ChildItem $root\guiLogs -ErrorAction SilentlyContinue | % { Get-Content $_.FullName -Tail 20 }
