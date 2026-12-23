package main

import (
	"context"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Fixed local-only cmdlets. Do not pass user data into the script. Return
// only boolean sentinels. If the module is missing or blocked, keep unknown.
const healthWinQuery = `
$ErrorActionPreference="Stop"
$WarningPreference="SilentlyContinue"
$ProgressPreference="SilentlyContinue"
$env:PSModulePath = "$PSHOME\Modules"
try {
  $r = @(Get-NetRoute -PolicyStore ActiveStore)
  if ($r.Count -gt 0) {
    'R4=' + [int]($r.DestinationPrefix -contains '0.0.0.0/0')
    'R6=' + [int]($r.DestinationPrefix -contains '::/0')
  }
} catch {}
try {
  $dns = @(Get-DnsClientServerAddress)
  if ($dns.Count -gt 0) {
    $usable = @($dns.ServerAddresses | Where-Object { $_ -and $_ -notmatch '^(fec0:|0\.0\.0\.0$|::$)' })
    'DNS=' + [int]($usable.Count -gt 0)
  }
} catch {}
try {
  $fw = @(Get-NetFirewallProfile -PolicyStore ActiveStore)
  if ($fw.Count -eq 3) {
    $all = @($fw | Where-Object { "$($_.Enabled)" -eq 'True' })
    $off = @($fw | Where-Object { "$($_.Enabled)" -eq 'False' })
    if ($all.Count -eq 3) { 'FW=1' } elseif ($off.Count -gt 0) { 'FW=0' }
  }
} catch {}
`

func healthWinLocal(ctx context.Context) healthData {
	sys, e := windows.GetSystemDirectory()
	if e != nil || !filepath.IsAbs(sys) {
		return healthData{}
	}
	win, e := windows.GetWindowsDirectory()
	if e != nil || !filepath.IsAbs(win) {
		return healthData{}
	}
	psdir := filepath.Join(sys, "WindowsPowerShell", "v1.0")
	ps := filepath.Join(psdir, "powershell.exe")
	if platformPlain(ps) != nil {
		return healthData{}
	}
	env := []string{"SystemRoot=" + win, "windir=" + win, "Path=" + sys + ";" + psdir, "PSModulePath=" + filepath.Join(psdir, "Modules")}
	// Supply the normal profile paths needed by Windows PowerShell from
	// known folders rather than inheriting untrusted executable search paths.
	for k, id := range map[string]*windows.KNOWNFOLDERID{
		"USERPROFILE": windows.FOLDERID_Profile, "LOCALAPPDATA": windows.FOLDERID_LocalAppData,
		"APPDATA": windows.FOLDERID_RoamingAppData, "ProgramFiles": windows.FOLDERID_ProgramFiles,
		"ProgramData": windows.FOLDERID_ProgramData,
	} {
		if p, e := windows.KnownFolderPath(id, windows.KF_FLAG_DONT_VERIFY); e == nil && filepath.IsAbs(p) && len(filepath.VolumeName(p)) == 2 {
			env = append(env, k+"="+p)
			if k == "LOCALAPPDATA" {
				env = append(env, "TEMP="+filepath.Join(p, "Temp"), "TMP="+filepath.Join(p, "Temp"))
			}
		}
	}
	c, stop := context.WithTimeout(ctx, 7200*time.Millisecond)
	defer stop()
	out, ok := healthRun(c, ps, sys, env, "-NoProfile", "-NonInteractive", "-NoLogo", "-Command", healthWinQuery)
	if !ok {
		return healthData{}
	}
	return healthSystemTokens(out)
}
func healthSystem(ctx context.Context) healthData {
	h := healthWinLocal(ctx)
	if k, e := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\TimeZoneInformation`, registry.QUERY_VALUE); e == nil {
		value, _, err := k.GetStringValue("TimeZoneKeyName")
		if err == nil {
			h.zone = value
		}
		k.Close()
	}
	if k, e := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\tzautoupdate`, registry.QUERY_VALUE); e == nil {
		value, _, err := k.GetIntegerValue("Start")
		if err == nil {
			switch value {
			case 3:
				h.auto = hSeen
			case 4:
				h.auto = hAbsent
			}
		}
		k.Close()
	}
	if k, e := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE); e == nil {
		enabled, _, a := k.GetIntegerValue("ProxyEnable")
		pac, _, b := k.GetStringValue("AutoConfigURL")
		if a == nil && enabled == 1 || b == nil && pac != "" {
			h.proxy = hSeen
		} else if a == nil && enabled == 0 && (b == nil || b == registry.ErrNotExist) {
			h.proxy = hAbsent
		}
		k.Close()
	}
	return h
}
func healthTimeSettings() error { return winOpenLocal("ms-settings:dateandtime") }
