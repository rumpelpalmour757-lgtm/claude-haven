package main

import (
	"context"
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func localVerifierPath(p string) bool {
	return filepath.IsAbs(p) && len(filepath.VolumeName(p)) == 2 && filepath.Clean(p) == p && !strings.ContainsAny(p, ";\r\n\x00") && !strings.Contains(p[2:], ":")
}

func verificationProcess(target string) (string, string, []string) {
	sys, e := windows.GetSystemDirectory()
	if e != nil || !localVerifierPath(sys) {
		return "", "", nil
	}
	root, e := windows.GetWindowsDirectory()
	if e != nil || !localVerifierPath(root) || !strings.EqualFold(sys, filepath.Join(root, "System32")) {
		return "", "", nil
	}
	psdir := filepath.Join(sys, "WindowsPowerShell", "v1.0")
	ps := filepath.Join(psdir, "powershell.exe")
	if !kitPlainParents(ps) {
		return "", "", nil
	}
	fi, e := os.Lstat(ps)
	if e != nil || !fi.Mode().IsRegular() || (target != "" && !localVerifierPath(target)) {
		return "", "", nil
	}
	paths := []string{}
	for _, id := range []*windows.KNOWNFOLDERID{windows.FOLDERID_Profile, windows.FOLDERID_LocalAppData, windows.FOLDERID_RoamingAppData, windows.FOLDERID_ProgramFiles, windows.FOLDERID_ProgramData} {
		v, err := windows.KnownFolderPath(id, windows.KF_FLAG_DONT_VERIFY)
		if err != nil || !localVerifierPath(v) {
			return "", "", nil
		}
		paths = append(paths, v)
	}
	return ps, sys, verifierEnv(root, sys, psdir, paths[0], paths[1], paths[2], paths[3], paths[4], target)
}

const signatureVerifier = `
$ErrorActionPreference = 'Stop'
$WarningPreference = 'SilentlyContinue'
$ProgressPreference = 'SilentlyContinue'
$env:PSModulePath = "$PSHOME\Modules"
function Read-VerifiedLeaf([string]$file) {
    $s = Microsoft.PowerShell.Security\Get-AuthenticodeSignature -LiteralPath $file
    if ($s.Status -ne 'Valid' -or $null -eq $s.SignerCertificate -or $s.SignatureType -ne 'Authenticode') { throw 'signature' }
    $leaf = $s.SignerCertificate
    $machine = [System.Security.Cryptography.X509Certificates.X509Chain]::new($true)
    try {
        # Authenticode handles timestamp and its own revocation policy. This
        # second check adds a machine-context chain, not a second online CRL check.
        $machine.ChainPolicy.RevocationMode = 'NoCheck'
        if ($null -ne $s.TimeStamperCertificate) { $machine.ChainPolicy.VerificationFlags = 'IgnoreNotTimeValid' }
        $null = $machine.ChainPolicy.ApplicationPolicy.Add([System.Security.Cryptography.Oid]::new('1.3.6.1.5.5.7.3.3'))
        if (-not $machine.Build($leaf) -or $machine.ChainElements.Count -lt 2) { throw 'machine trust' }
        [Convert]::ToBase64String($leaf.RawData)
    } finally { $machine.Dispose() }
}
`

func winVerify(script, target string) (string, bool) {
	ps, sys, env := verificationProcess(target)
	if len(env) == 0 {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	return healthRun(ctx, ps, sys, env, "-NoProfile", "-NonInteractive", "-NoLogo", "-Command", signatureVerifier+script)
}

func verifyWinFile(path, publisher string) bool {
	const check = `
$leaf=Read-VerifiedLeaf $env:HAVEN_CHECK_PATH
'VERIFIED:'+$leaf
`
	out, ok := winVerify(check, path)
	const prefix = "VERIFIED:"
	return ok && strings.HasPrefix(out, prefix) && verifiedCertificate(strings.TrimPrefix(out, prefix), publisher)
}

const packageCheck = `
$pkg=@(Appx\Get-AppxPackage -Name Claude)
if ($pkg.Count -ne 1) { exit 1 }
$p=$pkg[0]
if ($p.Name -cne 'Claude' -or $p.PackageFamilyName -cne 'Claude_pzs8sxrjxfjjc' -or $p.Status -ne 'Ok' -or $p.IsDevelopmentMode -or $p.SignatureKind -notin @('Developer','Store')) { exit 1 }
if ($p.Publisher -notmatch '^CN="Anthropic, PBC"(,|$)' -or $p.PackageFullName -cnotmatch '^Claude_[0-9.]+_[a-zA-Z0-9]+__pzs8sxrjxfjjc$') { exit 1 }
$m=Appx\Get-AppxPackageManifest -Package $p.PackageFullName
$apps=@($m.Package.Applications.Application | Where-Object { $_.Id -ceq 'Claude' -and $_.Executable -ieq 'app\Claude.exe' })
if ($apps.Count -ne 1 -or $m.Package.Identity.Publisher -cne $p.Publisher -or $m.Package.Identity.Name -cne $p.Name) { exit 1 }
$base=[IO.Path]::Combine($env:ProgramFiles,'WindowsApps',$p.PackageFullName)
if ($p.InstallLocation -ine $base) { exit 1 }
$dir=[IO.Path]::Combine($base,'app')
$exe=[IO.Path]::Combine($dir,'Claude.exe')
foreach ($path in @([IO.Path]::GetDirectoryName($base),$base,$dir,$exe)) {
    if (([IO.File]::GetAttributes($path) -band [IO.FileAttributes]::ReparsePoint) -ne 0) { exit 1 }
}
if (-not [IO.File]::Exists($exe)) { exit 1 }
$proof='Store'
if ($p.SignatureKind -eq 'Developer') { $proof=Read-VerifiedLeaf $exe }
$now=@(Appx\Get-AppxPackage -Name Claude)
if ($now.Count -ne 1 -or $now[0].PackageFullName -cne $p.PackageFullName -or $now[0].InstallLocation -ine $base -or $now[0].Status -ne 'Ok' -or $now[0].SignatureKind -ne $p.SignatureKind -or $now[0].IsDevelopmentMode) { exit 1 }
'VERIFIED:'+$proof
'INSTALL:'+$base
`

func winPackageVerified() bool {
	_, ok := winPackageDetails()
	return ok
}

// winPackageDetails returns the verified package root only after the same
// package identity and signature checks as winPackageVerified.
func winPackageDetails() (string, bool) {
	out, ok := winVerify(packageCheck, "")
	if !ok {
		return "", false
	}
	proof, base, ok := packageVerification(out)
	if !ok || !localVerifierPath(base) {
		return "", false
	}
	if proof != "Store" && !verifiedCertificate(proof, anthropicPublisher) {
		return "", false
	}
	return base, true
}

// Hold the directories against renaming and the file against writes and
// deletion from the last signature verification until CreateProcess returns.
func holdWinPath(home, path string) (func(), error) {
	var hs []windows.Handle
	release := func() {
		for i := len(hs) - 1; i >= 0; i-- {
			windows.CloseHandle(hs[i])
		}
	}
	failed := func() (func(), error) { release(); return nil, errLaunchChanged }
	if !localVerifierPath(path) || !localVerifierPath(home) || path != filepath.Join(home, ".local", "bin", "claude.exe") {
		return failed()
	}
	for _, s := range []string{home, filepath.Dir(filepath.Dir(path)), filepath.Dir(path), path} {
		p, err := windows.UTF16PtrFromString(s)
		if err != nil {
			return failed()
		}
		share := uint32(windows.FILE_SHARE_READ)
		access := uint32(windows.GENERIC_READ)
		flags := uint32(windows.FILE_FLAG_OPEN_REPARSE_POINT)
		if s != path {
			share |= windows.FILE_SHARE_WRITE
			flags |= windows.FILE_FLAG_BACKUP_SEMANTICS
			access = windows.FILE_READ_ATTRIBUTES
		}
		h, err := windows.CreateFile(p, access, share, nil, windows.OPEN_EXISTING, flags, 0)
		if err != nil {
			return failed()
		}
		hs = append(hs, h)
		var info windows.ByHandleFileInformation
		if windows.GetFileInformationByHandle(h, &info) != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || (info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != (s != path) {
			return failed()
		}
	}
	return release, nil
}

func startCheckedCLI(home, path string, c *exec.Cmd) error {
	release, e := holdWinPath(home, path)
	if e != nil {
		return errLaunchChanged
	}
	e = func() error {
		defer release()
		if !verifyWinFile(path, anthropicPublisher) {
			return errLaunchChanged
		}
		return c.Start()
	}()
	if e != nil {
		return e
	}
	return c.Wait()
}
