//go:build windows

package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

const adminLockName = ".HavenLocalGuard-7B73A675.lock"

func adminOperationLock(enroll bool) (func(), error) {
	release, existing, err := acquireLock(func() (func(), bool, error) { return systemLockAttempt(enroll) })
	if existing && err == nil {
		fmt.Println("已独占打开原有空锁文件，不会删除或覆盖。0.3.0 遇到原文件仍可能停止，请用本版查询或撤回。")
	}
	return release, err
}

func systemLockAttempt(enroll bool) (func(), bool, error) {
	base, e := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if e != nil || !filepath.IsAbs(base) || len(filepath.VolumeName(base)) != 2 || filepath.Clean(base) != base {
		return nil, false, lockProblem(errLockUnsafe, "", "本机程序目录未确认。")
	}
	path := filepath.Join(base, adminLockName)
	drive := filepath.VolumeName(base) + "\\"
	root, e := windows.UTF16PtrFromString(drive)
	if e != nil || windows.GetDriveType(root) != windows.DRIVE_FIXED {
		return nil, false, lockProblem(errLockUnsafe, path, "程序目录不在已确认的本地固定磁盘。")
	}
	if !safeLockRoot(base, drive) {
		return nil, false, lockProblem(errLockUnsafe, path, "无法逐层核实程序目录，请检查重定向、重解析点和访问权限。")
	}
	return openLock(path, enroll)
}

// Check from the drive root down. A relocated Program Files directory must
// not cause us to open files through junctions or other reparse points.
func safeLockRoot(base, drive string) bool {
	rel, ok := strings.CutPrefix(base, drive)
	if !ok || !filepath.IsLocal(rel) || filepath.Clean(base) != base {
		return false
	}
	current := drive
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		if valid, err := guardDir(current); err != nil || !valid {
			return false
		}
	}
	return current == base
}

// Use the same path and sharing mode as 0.3.0 across architectures/sessions.
// A newly created file has delete-on-close like 0.3.0. A pre-existing file is
// NEVER deleted, truncated or renamed. Only the exclusive open handle grants
// the lock, so an empty file surviving a crash no longer blocks recovery.
// A 0.3.0 binary will still decline that pre-existing file; use this version.
func openLock(name string, enroll bool) (release func(), existing bool, err error) {
	path, e := windows.UTF16PtrFromString(name)
	if e != nil {
		return nil, false, lockProblem(errLockUnsafe, name, "锁文件名无效。")
	}
	h, e := windows.CreateFile(path, windows.DELETE|windows.GENERIC_WRITE, 0, nil, windows.CREATE_NEW,
		windows.FILE_ATTRIBUTE_TEMPORARY|windows.FILE_FLAG_DELETE_ON_CLOSE|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e == windows.ERROR_FILE_EXISTS || e == windows.ERROR_ALREADY_EXISTS {
		existing = true
		h, e = windows.CreateFile(path, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING,
			windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	}
	if e != nil {
		return nil, false, classifyOpenFailure(name, existing, e)
	}
	closeLock := func() { _ = windows.CloseHandle(h) }
	if existing {
		if err := checkEmptyLock(h, name, enroll); err != nil {
			closeLock()
			return nil, false, err
		}
	}
	return closeLock, existing, nil
}

func classifyOpenFailure(name string, reopening bool, e error) error {
	if reopening && e == windows.ERROR_FILE_NOT_FOUND {
		return lockProblem(errLockGone, name, "")
	}
	kind, detail := errLockUnsafe, "无法独占打开锁文件。"
	switch e {
	case windows.ERROR_SHARING_VIOLATION, windows.ERROR_LOCK_VIOLATION, windows.ERROR_DELETE_PENDING:
		kind, detail = errLockBusy, "请确认其他管理窗口的操作已结束。"
	case windows.ERROR_ACCESS_DENIED:
		detail = "系统拒绝访问。请核实提权身份、同名目录、文件权限及是否正在关闭，不能据此认定是空锁。"
	case windows.ERROR_PATH_NOT_FOUND, windows.ERROR_FILE_NOT_FOUND:
		detail = "未找到管理锁路径，请检查系统程序目录。"
	}
	return lockProblem(kind, name, fmt.Sprintf("%s（Windows %d）", detail, e))
}

// Examine metadata on the same handle that excludes other writers. An
// existing file is opened only for reading, never granted deletion access.
func checkEmptyLock(h windows.Handle, name string, enroll bool) error {
	bad := func(reason string) error { return lockProblem(errLockUnsafe, name, reason) }
	var info windows.ByHandleFileInformation
	if kind, e := windows.GetFileType(h); e != nil || kind != windows.FILE_TYPE_DISK || windows.GetFileInformationByHandle(h, &info) != nil {
		return bad("文件类型或属性无法核实。")
	}
	switch {
	case info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0:
		return bad("锁路径为重解析点。")
	case info.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_DEVICE|windows.FILE_ATTRIBUTE_OFFLINE) != 0:
		return bad("同名对象并非常规本机文件。")
	case info.NumberOfLinks != 1:
		return bad("链接数不是 1，不能确认独立的锁文件。")
	case info.FileSizeHigh != 0 || info.FileSizeLow != 0:
		return bad("同名文件非空，请保留原始内容。")
	}
	sd, e := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if e != nil || sd == nil || !sd.IsValid() {
		return bad("无法读取文件所有者。")
	}
	owner, _, e := sd.Owner()
	if e != nil || owner == nil || !owner.IsValid() {
		return bad("无法确认文件所有者。")
	}
	if owner.IsWellKnown(windows.WinLocalSystemSid) || owner.IsWellKnown(windows.WinBuiltinAdministratorsSid) {
		return nil
	}
	user, e := windows.GetCurrentProcessToken().GetTokenUser()
	if e != nil || user == nil || user.User.Sid == nil || !user.User.Sid.IsValid() {
		return bad("当前操作员身份无法确认。")
	}
	if owner.Equals(user.User.Sid) {
		return nil
	}
	// An old lock can have the SID of a previous individual administrator.
	// Keep 0.3/0.4 recovery compatible without using this as authorization:
	// no enrollment, never change the lock, require exact WFP ownership.
	if enroll || owner.SubAuthorityCount() != 5 || !strings.HasPrefix(owner.String(), "S-1-5-21-") {
		return bad("原文件不属于当前管理员、管理员组或系统。请核对旧版管理账户及原文件。")
	}
	fmt.Println("旧空锁登记在另一用户编号下，不能证明创建人。只复用独占只读句柄供核对或撤回，不新增限制，不更改锁文件。")
	return nil
}
