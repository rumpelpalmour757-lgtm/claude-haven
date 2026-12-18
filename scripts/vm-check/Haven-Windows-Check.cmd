@echo off
setlocal DisableDelayedExpansion
set "HAVEN_FOLDER=%~dp0"
set "PSModulePath=%SystemRoot%\System32\WindowsPowerShell\v1.0\Modules"
set "OLDCP="
for /f "tokens=2 delims=:" %%C in ('"%SystemRoot%\System32\chcp.com"') do set "OLDCP=%%C"
"%SystemRoot%\System32\chcp.com" 65001 >nul
"%SystemRoot%\System32\WindowsPowerShell\v1.0\powershell.exe" -NoLogo -NoProfile -NonInteractive -Command ^
  "$ErrorActionPreference='Stop'; $ProgressPreference='SilentlyContinue';" ^
  "Write-Host 'Haven VM  |  Windows x64 安装前检查'; Write-Host '只读检查，不联网，不安装，不修改系统。';" ^
  "function Probe($label,[scriptblock]$read) { try { $v = & $read } catch { $v=$null }; if (!$v) { $v='待核实' }; Write-Host ($label+'  '+$v) };" ^
  "Probe '系统版本' { $os=Get-CimInstance Win32_OperatingSystem -Property ProductType,BuildNumber; $n=[int]$os.BuildNumber; if (!$n -or !$os.ProductType) { return }; if ($os.ProductType -ne 1) { return '非桌面版，需另行验证' }; if ($n -ge 22000) { 'Windows 11' } elseif ($n -ge 19045) { 'Windows 10 22H2，达到安装门槛' } else { '版本过低，至少需要 Windows 10 22H2' } };" ^
  "$cpu=$null; try { $cpu=@(Get-CimInstance Win32_Processor -Property Architecture,AddressWidth,VirtualizationFirmwareEnabled)[0] } catch {};" ^
  "Probe '处理器' { if ($null -eq $cpu.Architecture -or !$cpu.AddressWidth) { return }; if ($cpu.Architecture -eq 9 -and $cpu.AddressWidth -eq 64) { 'x64' } else { '此安装包只支持原生 Intel 或 AMD x64 系统' } };" ^
  "$hv=$null; try { $hv=(Get-CimInstance Win32_ComputerSystem -Property HypervisorPresent).HypervisorPresent } catch {};" ^
  "Probe '硬件虚拟化' { if ($cpu.VirtualizationFirmwareEnabled) { '固件已开启' } elseif ($hv) { '检测到监控程序，固件状态待核实' } elseif ($false -eq $hv -and $false -eq $cpu.VirtualizationFirmwareEnabled) { '未检测到，请检查 BIOS 虚拟化或宿主机嵌套虚拟化' } };" ^
  "Probe 'Windows 虚拟机监控程序平台' { $s=(Get-CimInstance Win32_OptionalFeature -Filter 'Name = ''HypervisorPlatform''' -Property InstallState).InstallState; if ($s -eq 1) { '已启用' } elseif ($s -in 2,3) { '未启用，请在 Windows 功能里启用后重启' } };" ^
  "Probe '监控程序' { if ($hv) { return '已检测到。虚拟机内还需验证嵌套虚拟化' }; $o=(Get-ItemProperty -LiteralPath 'HKLM:\SYSTEM\CurrentControlSet\Control' -Name SystemStartOptions).SystemStartOptions; if ($o -match '(^|\s)HYPERVISORLAUNCHTYPE=OFF(\s|$)') { '本次开机已关闭，请检查启动设置' } elseif ($false -eq $hv) { '未检测到运行中的监控程序' } };" ^
  "Probe '重启提示' { if ((Test-Path -LiteralPath 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Component Based Servicing\RebootPending') -or (Test-Path -LiteralPath 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\WindowsUpdate\Auto Update\RebootRequired')) { 'Windows 有待重启标记，保存工作后重启再测' } else { '未见常用标记。刚开启虚拟化功能仍需重启' } };" ^
  "Probe '系统盘可用空间' { $d=[IO.DriveInfo]::new($env:SystemDrive); '{0:N1} GiB。首次启动还需下载 Linux 镜像和工具' -f ($d.AvailableFreeSpace/1GB) };" ^
  "Probe '安装包校验' { $dir=$env:HAVEN_FOLDER; if ($dir -notmatch '^[A-Za-z]:\\' -or [IO.DriveInfo]::new($dir.Substring(0,3)).DriveType -ne 'Fixed') { return '待核实，请使用本地固定磁盘' };" ^
  "$root=$dir.Substring(0,3); foreach ($segment in $dir.Substring(3).Split('\')) { if (!$segment) { continue }; $root=[IO.Path]::Combine($root,$segment); if ([IO.File]::GetAttributes($root) -band [IO.FileAttributes]::ReparsePoint) { return '待核实，未读取链接目录' } };" ^
  "$name='NativeCage-0.2.6-windows-amd64-setup-unsigned.exe'; $sum=[IO.Path]::Combine($dir,'SHA256SUMS'); $exe=[IO.Path]::Combine($dir,$name);" ^
  "foreach ($p in @($sum,$exe)) { if (![IO.File]::Exists($p)) { return '未校验。请将对应的 0.2.6 安装包和 SHA256SUMS 放在本脚本旁' }; if ([IO.File]::GetAttributes($p) -band [IO.FileAttributes]::ReparsePoint) { return '待核实，未读取链接文件' } };" ^
  "if ([IO.FileInfo]::new($sum).Length -gt 65536) { return '清单异常，请勿安装' }; $rows=@([IO.File]::ReadAllLines($sum) -match ('^[a-fA-F0-9]{64}  '+[regex]::Escape($name)+'$')); if ($rows.Count -ne 1) { return '清单缺少唯一匹配项，请勿安装' };" ^
  "if ((Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash -eq $rows[0].Substring(0,64)) { '与同目录清单一致。请另行确认安装包和清单来源' } else { '哈希不符，请勿安装' } };" ^
  "Write-Host '以上未启动虚拟机，无法确认实际运行情况。'" 2>nul
set "RESULT=%ERRORLEVEL%"
if not "%RESULT%"=="0" echo PowerShell check unavailable. No installation started.
if defined OLDCP "%SystemRoot%\System32\chcp.com" %OLDCP% >nul
if /i not "%~1"=="--batch" pause
endlocal & exit /b %RESULT%
