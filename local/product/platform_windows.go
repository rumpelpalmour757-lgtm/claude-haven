//go:build windows

package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	errWinIdentity = errors.New("无法确认当前 Windows 账户，请使用个人账户正常登录，勿以管理员身份运行。")
	errWinDir      = errors.New("无法确认目录属于当前账户且仅本人和系统可用，已停止。")
	errWinLink     = errors.New("路径含链接或重解析点，已停止。")
)

func platformInit() {
	// A redirected stream may not have a console.
	_ = windows.SetConsoleCP(65001)
	_ = windows.SetConsoleOutputCP(65001)
}

func platformAccount() (home string, id string, standard bool, err error) {
	tok, e := windows.OpenCurrentProcessToken()
	if e != nil {
		return "", "", false, errWinIdentity
	}
	defer tok.Close()
	user, e := tok.GetTokenUser()
	if e != nil || user.User.Sid == nil || !user.User.Sid.IsValid() {
		return "", "", false, errWinIdentity
	}
	sid := user.User.Sid
	id = sid.String()
	// Local/domain user or Entra user. Reject service SIDs and built-in accounts.
	if strings.HasPrefix(id, "S-1-5-21-") {
		if sid.SubAuthorityCount() != 5 || sid.SubAuthority(4) < 1000 {
			return "", "", false, errWinIdentity
		}
	} else if !strings.HasPrefix(id, "S-1-12-1-") || sid.SubAuthorityCount() != 5 {
		return "", "", false, errWinIdentity
	}
	var elevated, n uint32
	if windows.GetTokenInformation(tok, windows.TokenElevation, (*byte)(unsafe.Pointer(&elevated)), 4, &n) != nil || n != 4 || elevated != 0 {
		return "", "", false, errWinIdentity
	}
	groups, e := tok.GetTokenGroups()
	if e != nil || groups == nil {
		return "", "", false, errWinIdentity
	}
	standard = true
	interactive := false
	for _, group := range groups.AllGroups() {
		if group.Sid == nil || !group.Sid.IsValid() {
			return "", "", false, errWinIdentity
		}
		// IsMember alone misses the deny-only Administrators entry in a UAC filtered token.
		if group.Sid.IsWellKnown(windows.WinBuiltinAdministratorsSid) || group.Sid.IsWellKnown(windows.WinLocalAccountAndAdministratorSid) {
			standard = false
		}
		if group.Sid.IsWellKnown(windows.WinInteractiveSid) && group.Attributes&windows.SE_GROUP_ENABLED != 0 {
			interactive = true
		}
	}
	home, e = tok.GetUserProfileDirectory()
	if e != nil || !interactive || !filepath.IsAbs(home) || len(filepath.VolumeName(home)) != 2 || platformPlain(home) != nil {
		return "", "", false, errWinIdentity
	}
	return filepath.Clean(home), id, standard, nil
}

func platformPlain(path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return errWinLink
	}
	a, err := windows.GetFileAttributes(p)
	if err != nil {
		if err == windows.ERROR_FILE_NOT_FOUND || err == windows.ERROR_PATH_NOT_FOUND {
			return fs.ErrNotExist
		}
		return err
	}
	if a&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return errWinLink
	}
	return nil
}

// Hold the same non-reparse directory handle through ownership, DACL write
// and final verification. Never recurse into existing data to repair an ACL.
func winWorkspaceACL(path string, initialize bool) error {
	_, id, _, err := platformAccount()
	if err != nil {
		return err
	}
	return winWorkspaceACLWithID(path, id, initialize)
}

func winWorkspaceACLWithID(path, id string, initialize bool) error {
	if err := platformPlain(path); err != nil {
		return err
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return errWinDir
	}
	access := uint32(windows.READ_CONTROL | windows.FILE_READ_ATTRIBUTES)
	if initialize {
		access |= windows.WRITE_DAC
	}
	h, err := windows.CreateFile(p, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return errWinDir
	}
	defer windows.CloseHandle(h)
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &info) != nil || info.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) != windows.FILE_ATTRIBUTE_DIRECTORY {
		return errWinDir
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return errWinDir
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || owner.String() != id {
		return errWinDir
	}
	if initialize {
		items, err := os.ReadDir(path)
		if err != nil || len(items) != 0 {
			return errWinDir
		}
		private, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;" + id + ")")
		if err != nil {
			return errWinDir
		}
		acl, _, err := private.DACL()
		if err != nil || acl == nil {
			return errWinDir
		}
		if windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil) != nil {
			return errWinDir
		}
		sd, err = windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			return errWinDir
		}
	}
	control, _, err := sd.Control()
	if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		return errWinDir
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil || dacl.AceCount != 2 {
		return errWinDir
	}
	want := map[string]bool{id: true, "S-1-5-18": true}
	for i := uint32(0); i < 2; i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if windows.GetAce(dacl, i, &ace) != nil || ace == nil || ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE ||
			ace.Header.AceFlags != windows.OBJECT_INHERIT_ACE|windows.CONTAINER_INHERIT_ACE || ace.Mask != 0x1f01ff || ace.Header.AceSize < 16 {
			return errWinDir
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if !sid.IsValid() || sid.Len()+8 != int(ace.Header.AceSize) {
			return errWinDir
		}
		key := sid.String()
		if !want[key] {
			return errWinDir
		}
		delete(want, key)
	}
	return nil
}

func platformSecureDir(path string) error { return winWorkspaceACL(path, true) }
func platformCheckDir(path string) error  { return winWorkspaceACL(path, false) }

// platformBatchDirChecker resolves the current user's SID once before checking
// many cache batch directories, preserving full per-directory NTFS owner and
// protected-DACL verification while avoiding O(N) redundant token lookups.
func platformBatchDirChecker(_ int) (func(string) error, error) {
	_, id, _, err := platformAccount()
	if err != nil {
		return nil, err
	}
	return func(d string) error {
		if plainDir(d) != nil {
			return errCacheUnsafe
		}
		return winWorkspaceACLWithID(d, id, false)
	}, nil
}

var shellExecuteW = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteW")

func winOpenLocal(target string) error {
	p, e := windows.UTF16PtrFromString(target)
	if e != nil {
		return errors.New("无法打开系统界面，请手动打开。")
	}
	r, _, _ := shellExecuteW.Call(0, 0, uintptr(unsafe.Pointer(p)), 0, 0, uintptr(windows.SW_SHOWNORMAL))
	if !shellExecuteSucceeded(r) {
		return errors.New("无法打开系统界面，请手动打开。")
	}
	return nil
}

func platformOpenUsers() error { return winOpenLocal("ms-settings:otherusers") }
func platformOpenFolder(path string) error {
	if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 || platformPlain(path) != nil {
		return errWinDir
	}
	fi, err := os.Lstat(path)
	if err != nil || !fi.IsDir() {
		return errWinDir
	}
	return winOpenLocal(path)
}

func uiPlatformDesktop() uiLaunchOutcome {
	const hint = "未能唯一核实当前账户的官方 Claude 安装包，未自动打开。请核实安装来源后，从开始菜单打开官方应用。"
	_, id, standard, err := platformAccount()
	if err != nil || !standard {
		return uiLaunchOutcome{State: uiLaunchDenied, Err: errWinIdentity}
	}
	packageRoot, ok := winPackageDetails()
	if !ok {
		return uiClassifyDesktopErr(errors.New(hint))
	}
	before, started, session, err := desktopLaunchProbe()
	if err != nil {
		return uiClassifyDesktopErr(err)
	}
	if err := winOpenLocal(`shell:AppsFolder\Claude_pzs8sxrjxfjjc!Claude`); err != nil {
		return uiClassifyDesktopErr(err)
	}
	return verifyDesktopLaunchAfterRequest(before, id, session, packageRoot, started)
}

func platformCodePath(home string) (string, error) {
	profile, _, standard, err := platformAccount()
	if err != nil || !standard || !strings.EqualFold(profile, home) {
		return "", errWinIdentity
	}
	const hint = "未找到可确认的本地 Claude Code 入口。请在工作账户安装官方独立版。"
	path := home
	for _, part := range []string{".local", "bin", "claude.exe"} {
		path = filepath.Join(path, part)
		if platformPlain(path) != nil {
			return "", errors.New(hint)
		}
	}
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return "", errors.New(hint)
	}
	if !verifyWinFile(path, anthropicPublisher) {
		return "", errors.New("无法核实 Claude Code 的 Anthropic 数字签名，未启动。")
	}
	current, err := os.Lstat(path)
	if err != nil || !sameLaunchFile(fi, current) || platformPlain(path) != nil {
		return "", errors.New(hint)
	}
	return path, nil
}
