//go:build darwin

package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func platformInit() {}

// Only OS utilities at fixed paths. Never forward their output or paths to reports.
func macRun(exe string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, exe, args...)
	c.Env = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "LC_ALL=C", "LANG=C"}
	c.Dir = "/"
	b, err := c.Output()
	if err != nil {
		return "", errors.New("系统工具执行失败，无法完成核验。")
	}
	return strings.TrimSpace(string(b)), nil
}

func platformAccount() (home string, id string, standard bool, err error) {
	bad := errors.New("无法确认本地账户、主目录或管理员身份。请直接登录本地账户后重试。")
	uid := os.Getuid()
	if uid < 501 || uid != os.Geteuid() || os.Getgid() != os.Getegid() {
		return "", "", false, bad
	}
	id = strconv.Itoa(uid)
	name, e := macRun("/usr/bin/id", "-un")
	if e != nil || name == "" || strings.ContainsAny(name, "/\r\n:") || name == "." || name == ".." {
		return "", "", false, bad
	}
	// Query the local directory node rather than trusting environment variables.
	record, e := macRun("/usr/bin/dscl", ".", "-read", "/Users/"+name, "UniqueID", "NFSHomeDirectory")
	if e != nil {
		return "", "", false, bad
	}
	var recordID string
	for _, line := range strings.Split(record, "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok || val == "" {
			return "", "", false, bad
		}
		switch key {
		case "UniqueID":
			recordID = strings.TrimSpace(val)
		case "NFSHomeDirectory":
			home = strings.TrimSpace(val)
		default:
			return "", "", false, bad
		}
	}
	if recordID != id || filepath.Dir(home) != "/Users" || filepath.Clean(home) != home || home == "/Users/Shared" || os.Getenv("HOME") != home || !macOwnedDir(home) {
		return "", "", false, bad
	}
	// Check both the session's effective groups and Directory Services' nested membership.
	groups, e := os.Getgroups()
	if e != nil {
		return "", "", false, bad
	}
	isAdmin := os.Getgid() == 80
	for _, g := range groups {
		if g == 80 {
			isAdmin = true
		}
	}
	result, e := macRun("/usr/bin/dsmemberutil", "checkmembership", "-u", id, "-G", "admin")
	if e != nil {
		return "", "", false, bad
	}
	switch strings.TrimSuffix(strings.ToLower(result), ".") {
	case "user is a member of the group":
		isAdmin = true
	case "user is not a member of the group":
	default:
		return "", "", false, bad
	}
	return home, id, !isAdmin, nil
}

func platformPlain(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fs.ErrNotExist
		}
		if errors.Is(err, fs.ErrPermission) {
			return fs.ErrPermission
		}
		return errors.New("无法检查文件类型。")
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return errors.New("不接受符号链接。")
	}
	return nil
}

func macOwnedDir(path string) bool {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsAny(path, "\n\r") {
		return false
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != path {
		return false
	}
	f, e := os.Lstat(path)
	if e != nil || !f.IsDir() {
		return false
	}
	st, ok := f.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Getuid())
}

func platformSecureDir(path string) error {
	bad := errors.New("未能保护新工作目录，已停止。")
	if !macOwnedDir(path) {
		return bad
	}
	items, e := os.ReadDir(path)
	if e != nil || len(items) != 0 {
		return bad
	}
	before, e := os.Lstat(path)
	if e != nil {
		return bad
	}
	// Only the just-created empty folder, no recursion. -h never follows a leaf link.
	if _, e = macRun("/bin/chmod", "-h", "-N", path); e != nil {
		return bad
	}
	fd, e := syscall.Open(path, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if e != nil {
		return bad
	}
	f := os.NewFile(uintptr(fd), "workspace")
	defer f.Close()
	after, e := f.Stat()
	if e != nil || !os.SameFile(before, after) || f.Chmod(0700) != nil {
		return bad
	}
	return platformCheckDir(path)
}

func platformCheckDir(path string) error {
	bad := errors.New("目录所有者、访问权限或附加授权异常，已停止。")
	if !macOwnedDir(path) {
		return bad
	}
	f, e := os.Lstat(path)
	if e != nil || f.Mode().Perm() != 0700 || f.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return bad
	}
	// BSD ls -e emits a separate line for each ACL entry, even with extended attributes.
	out, e := macRun("/bin/ls", "-ldne", path)
	if e != nil || !strings.HasPrefix(out, "drwx------") || strings.ContainsAny(out, "\n\r") || strings.HasPrefix(out, "drwx------+") {
		return bad
	}
	return nil
}

// platformBatchDirChecker validates each batch directory's ownership, mode,
// and non-symlink status without spawning /bin/ls once per historical batch
// during large menu scans; the selected batch is still fully re-validated via
// cacheReadBatch -> platformCheckDir before any restore moves files.
func platformBatchDirChecker(count int) (func(string) error, error) {
	if count <= 16 {
		return func(d string) error { return privateDir(d, false) }, nil
	}
	return func(d string) error {
		if plainDir(d) != nil || !macOwnedDir(d) {
			return errCacheUnsafe
		}
		f, e := os.Lstat(d)
		if e != nil || f.Mode().Perm() != 0700 || f.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
			return errCacheUnsafe
		}
		return nil
	}, nil
}

func platformOpenUsers() error {
	_, err := macRun("/usr/bin/open", "x-apple.systempreferences:com.apple.Users-Groups-Settings.extension")
	if err != nil {
		return errors.New("请打开系统设置里的“用户与群组”。")
	}
	return nil
}

func platformOpenFolder(path string) error {
	if !macOwnedDir(path) {
		return errors.New("无法确认该工作目录。")
	}
	_, err := macRun("/usr/bin/open", path)
	return err
}

func platformDesktop() error {
	home, _, standard, e := platformAccount()
	if e != nil || !standard {
		return errors.New("请先登录独立的标准账户。")
	}
	for _, dir := range []string{"/Applications/Claude.app", filepath.Join(home, "Applications", "Claude.app")} {
		if !macBundleVerified(dir, "Claude", "com.anthropic.claudefordesktop", macPublisher, true) {
			continue
		}
		_, err := macRun("/usr/bin/open", dir)
		return err
	}
	return errors.New("未确认官方 Claude.app 的位置与签名。请在标准账户里核对官方安装来源，确认后手动打开。")
}

func platformCodePath(home string) (string, error) {
	bad := errors.New("未确认 Claude Code 原生版路径与签名。请在标准账户中核对官方安装来源。")
	current, _, standard, err := platformAccount()
	if err != nil || !standard || current != home {
		return "", bad
	}
	entry := filepath.Join(home, ".local", "bin", "claude")
	target, err := filepath.EvalSymlinks(entry)
	if err != nil || (target != entry && filepath.Dir(target) != filepath.Join(home, ".local", "share", "claude", "versions")) {
		return "", bad
	}
	for dir := filepath.Dir(target); dir != home; dir = filepath.Dir(dir) {
		if dir == filepath.Dir(dir) {
			return "", bad
		}
		if _, ok := macInstallPath(dir, true, true); !ok {
			return "", bad
		}
	}
	f, ok := macInstallPath(target, false, true)
	if !ok || f.Mode().Perm()&0100 == 0 {
		return "", bad
	}
	st, ok := f.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uint32(os.Getuid()) || !macSigned(target, macRequirement("com.anthropic.claude-code", macPublisher), false) {
		return "", bad
	}
	again, err := filepath.EvalSymlinks(entry)
	after, e := os.Lstat(target)
	if err != nil || again != target || e != nil || !sameLaunchFile(f, after) {
		return "", bad
	}
	return target, nil
}
