//go:build windows

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	errGuardAdmin  = errors.New("请从主账户的本地管理员桌面，以管理员身份运行 HavenGuard。")
	errGuardMain   = errors.New("主账户样本或用户目录无法核实。请先在主账户以普通权限运行 Haven Local 选 1。")
	errGuardLookup = errors.New("无法核实本地工作账户、用户组或目录类型，已停止。不会放宽目录权限。")
	errGuardCount  = errors.New("需要唯一的独立本地标准账户，已登录并用 Haven Local 选 3 建立工作区。发现零个或多个符合条件的账户。")
)

// Recovery deliberately does not depend on the profile or its sample still existing.
// Require an interactive, enabled Administrators SID AND an elevated primary token.
// UAC-disabled local administrators may have a default rather than a linked token.
func guardAdmin() (string, error) {
	tok, e := windows.OpenCurrentProcessToken()
	if e != nil {
		return "", errGuardAdmin
	}
	defer tok.Close()
	if !tok.IsElevated() {
		return "", errGuardAdmin
	}
	u, e := tok.GetTokenUser()
	if e != nil || u.User.Sid == nil || !u.User.Sid.IsValid() || u.User.Sid.SubAuthorityCount() != 5 || !strings.HasPrefix(u.User.Sid.String(), "S-1-5-21-") {
		return "", errGuardAdmin
	}
	g, e := tok.GetTokenGroups()
	if e != nil || g == nil {
		return "", errGuardAdmin
	}
	var interactive, admin bool
	for _, v := range g.AllGroups() {
		if v.Sid == nil || !v.Sid.IsValid() {
			return "", errGuardAdmin
		}
		if v.Attributes&windows.SE_GROUP_ENABLED == 0 || v.Attributes&windows.SE_GROUP_USE_FOR_DENY_ONLY != 0 {
			continue
		}
		interactive = interactive || v.Sid.IsWellKnown(windows.WinInteractiveSid)
		admin = admin || v.Sid.IsWellKnown(windows.WinBuiltinAdministratorsSid)
	}
	if !interactive || !admin {
		return "", errGuardAdmin
	}
	return u.User.Sid.String(), nil
}

const (
	guardUserNormal   = 0x0200     // UF_NORMAL_ACCOUNT
	guardUserDisabled = 0x0002     // UF_ACCOUNTDISABLE
	guardMaxBytes     = 0xffffffff // MAX_PREFERRED_LENGTH
)

// NetUserEnum level 20 and NetUserGetInfo level 23 have different layouts.
type guardInfo20 struct {
	name, fullName, comment *uint16
	flags, rid              uint32
}
type guardInfo23 struct {
	name, fullName, comment *uint16
	flags                   uint32
	sid                     *windows.SID
}

func guardUserSID(name *uint16, rid uint32) (string, error) {
	var buf *byte
	e := windows.NetUserGetInfo(nil, name, 23, &buf)
	if buf != nil {
		defer windows.NetApiBufferFree(buf)
	}
	if e != nil || buf == nil {
		return "", errGuardLookup
	}
	user := (*guardInfo23)(unsafe.Pointer(buf))
	if user.name == nil || windows.UTF16PtrToString(name) != windows.UTF16PtrToString(user.name) ||
		user.flags&(guardUserNormal|guardUserDisabled) != guardUserNormal ||
		user.sid == nil || !user.sid.IsValid() || user.sid.SubAuthorityCount() != 5 || user.sid.SubAuthority(4) != rid ||
		!strings.HasPrefix(user.sid.String(), "S-1-5-21-") {
		return "", errGuardLookup
	}
	return user.sid.String(), nil
}

// Query the local SAM only. Compare against localized names obtained from the
// built-in SIDs. Include indirect memberships. Incomplete lists are not usable.
func localMemberships(user *uint16) ([]string, error) {
	proc := windows.NewLazySystemDLL("netapi32.dll").NewProc("NetUserGetLocalGroups")
	if proc.Find() != nil {
		return nil, errGuardLookup
	}
	var buf *byte
	var n, total uint32
	rc, _, _ := proc.Call(0, uintptr(unsafe.Pointer(user)), 0, lgIncludeIndirect, uintptr(unsafe.Pointer(&buf)),
		guardMaxBytes, uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&total)))
	if buf != nil {
		defer windows.NetApiBufferFree(buf)
	}
	if rc != 0 || buf == nil || n == 0 || n != total || n > 65536 {
		return nil, errGuardLookup
	}
	// LOCALGROUP_USERS_INFO_0 is one wide string pointer per entry.
	groups := make([]string, 0, n)
	for _, p := range unsafe.Slice((**uint16)(unsafe.Pointer(buf)), n) {
		if p == nil {
			return nil, errGuardLookup
		}
		name := windows.UTF16PtrToString(p)
		if name == "" {
			return nil, errGuardLookup
		}
		groups = append(groups, name)
	}
	return groups, nil
}

func guardStandard(user *uint16, usersGroup string) (bool, error) {
	groups, e := localMemberships(user)
	if e != nil {
		return false, e
	}
	if len(groups) != 1 || !onlyUsers(uint32(len(groups)), groups[0], usersGroup) {
		return false, errExtraGroups
	}
	return true, nil
}

func guardAlias(kind windows.WELL_KNOWN_SID_TYPE) (string, error) {
	sid, e := windows.CreateWellKnownSid(kind)
	if e != nil {
		return "", errGuardLookup
	}
	name, _, use, e := sid.LookupAccount("")
	if e != nil || name == "" || use != windows.SidTypeAlias {
		return "", errGuardLookup
	}
	return name, nil
}

// Read only metadata returned by a literal lookup in the parent directory.
// The work folder itself is private. We never attempt to enter it or modify its ACL.
func guardDir(path string) (bool, error) {
	if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 || filepath.Clean(path) != path ||
		strings.ContainsAny(path[2:], "*?:") {
		return false, errGuardLookup
	}
	name, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return false, errGuardLookup
	}
	var d windows.Win32finddata
	h, e := windows.FindFirstFile(name, &d)
	if e == windows.ERROR_FILE_NOT_FOUND {
		return false, nil
	}
	if e != nil {
		return false, errGuardLookup
	}
	windows.FindClose(h)
	if !strings.EqualFold(windows.UTF16ToString(d.FileName[:]), filepath.Base(path)) ||
		d.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != windows.FILE_ATTRIBUTE_DIRECTORY {
		return false, errGuardLookup
	}
	return true, nil
}

func guardProfile(sid string) (string, error) {
	k, e := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList\`+sid, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if e == registry.ErrNotExist {
		return "", nil
	} // has never logged on
	if e != nil {
		return "", errGuardLookup
	}
	defer k.Close()
	path, t, e := k.GetStringValue("ProfileImagePath")
	if e != nil || (t != registry.SZ && t != registry.EXPAND_SZ) {
		return "", errGuardLookup
	}
	// No expansion from a caller-controlled environment in an elevated process.
	const env = "%SystemDrive%"
	if len(path) > len(env) && strings.EqualFold(path[:len(env)], env) {
		sys, err := windows.GetWindowsDirectory()
		if err != nil {
			return "", errGuardLookup
		}
		path = filepath.VolumeName(sys) + path[len(env):]
	}
	if len(filepath.VolumeName(path)) != 2 || !filepath.IsAbs(path) || filepath.Clean(path) != path ||
		!filepath.IsLocal(filepath.Base(path)) || strings.ContainsAny(path[2:], "%*?:") {
		return "", errGuardLookup
	}
	return path, nil
}

// Check only the well-known synthetic sample in the current administrator's
// own profile. Directory reparse points and linked files are never accepted.
func guardMainHome(sid string) (string, error) {
	tok, e := windows.OpenCurrentProcessToken()
	if e != nil {
		return "", errGuardMain
	}
	defer tok.Close()
	home, e := tok.GetUserProfileDirectory()
	listed, err := guardProfile(sid)
	if e != nil || err != nil || !strings.EqualFold(home, listed) || home == "" {
		return "", errGuardMain
	}
	root := filepath.VolumeName(home) + `\`
	rp, e := windows.UTF16PtrFromString(root)
	if e != nil || windows.GetDriveType(rp) != windows.DRIVE_FIXED {
		return "", errGuardMain
	}
	private := filepath.Join(home, "HavenLocal-Private")
	for path := private; path != root; path = filepath.Dir(path) {
		if ok, e := guardDir(path); e != nil || !ok || filepath.Dir(path) == path {
			return "", errGuardMain
		}
	}
	if ok, e := guardDir(filepath.Join(home, "HavenLocal-Work")); e != nil || ok {
		return "", errGuardMain
	}
	const expected = "Haven Local v0.1 / sample only / no personal data\n"
	p, e := windows.UTF16PtrFromString(filepath.Join(private, "Haven-Sample.txt"))
	if e != nil {
		return "", errGuardMain
	}
	h, e := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return "", errGuardMain
	}
	f := os.NewFile(uintptr(h), "Haven-Sample.txt")
	defer f.Close()
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &info) != nil || info.NumberOfLinks != 1 ||
		info.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) != 0 ||
		info.FileSizeHigh != 0 || info.FileSizeLow != uint32(len(expected)) {
		return "", errGuardMain
	}
	data, e := io.ReadAll(io.LimitReader(f, int64(len(expected)+1)))
	if e != nil || string(data) != expected {
		return "", errGuardMain
	}
	return home, nil
}

// No SID or account name from the command line is ever used for installation.
// The private marker is a pairing hint, never an identity credential. The
// administrator must still review the resolved local account before proceeding.
func workAccount() (sid, label string, err error) {
	mainSID, e := guardAdmin()
	if e != nil {
		return "", "", e
	}
	home, e := guardMainHome(mainSID)
	if e != nil {
		return "", "", e
	}
	usersName, e := guardAlias(windows.WinBuiltinUsersSid)
	if e != nil {
		return "", "", e
	}
	var buf *byte
	var n, total uint32
	e = windows.NetUserEnum(nil, 20, 2, &buf, guardMaxBytes, &n, &total, nil) // FILTER_NORMAL_ACCOUNT
	if buf != nil {
		defer windows.NetApiBufferFree(buf)
	}
	if e != nil || buf == nil || !userEnumComplete(n, total, 65536) {
		return "", "", errGuardLookup
	}
	adminsName, e := guardAlias(windows.WinBuiltinAdministratorsSid)
	if e != nil {
		return "", "", e
	}
	foundMain := false
	for _, u := range unsafe.Slice((*guardInfo20)(unsafe.Pointer(buf)), n) {
		if u.flags&(guardUserNormal|guardUserDisabled) != guardUserNormal {
			continue
		}
		if u.name == nil {
			return "", "", errGuardLookup
		}
		id, e := guardUserSID(u.name, u.rid)
		if e != nil {
			return "", "", e
		}
		if id == mainSID {
			groups, e := localMemberships(u.name)
			if e != nil || !currentlyAdmin(groups, adminsName) {
				return "", "", errGuardAdmin
			}
			foundMain = true
			continue
		}
		if u.rid < 1000 {
			continue
		}
		profile, e := guardProfile(id)
		if e != nil {
			return "", "", e
		}
		if profile == "" {
			continue
		}
		if !strings.EqualFold(filepath.Dir(profile), filepath.Dir(home)) || strings.EqualFold(profile, home) {
			return "", "", errGuardLookup
		}
		if ok, e := guardDir(profile); e != nil || !ok {
			return "", "", errGuardLookup
		}
		work, e := guardDir(filepath.Join(profile, "HavenLocal-Work"))
		if e != nil {
			return "", "", e
		}
		if !work {
			continue
		}
		if main, e := guardDir(filepath.Join(profile, "HavenLocal-Private")); e != nil || main {
			return "", "", errGuardLookup
		}
		ordinary, e := guardStandard(u.name, usersName)
		if e != nil {
			return "", "", e
		}
		if !ordinary {
			return "", "", errGuardLookup
		}
		name := windows.UTF16PtrToString(u.name)
		if name == "" || strings.TrimSpace(name) != name || strings.IndexFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
			return "", "", errGuardLookup
		}
		if sid != "" {
			return "", "", errGuardCount
		}
		sid, label = id, name
	}
	if !foundMain {
		return "", "", errGuardMain
	}
	if sid == "" || sid == mainSID {
		return "", "", errGuardCount
	}
	return sid, label, nil
}
