// Haven Local. Only new application directories receive a permissions change.
// No changes to OS identity, network settings or login state. See clean.go for reversible cache maintenance.
package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
)

const version = "0.5.0"
const reportVersion = version + "-r3"
const vault = "HavenLocal-Private"
const workspace = "HavenLocal-Work"
const sample = "Haven-Sample.txt"
const sampleText = "Haven Local v0.1 / sample only / no personal data\n"

type session struct {
	home, id string
	standard bool
}

var (
	noAccess  = errors.New("系统没有明确拒绝访问。测试结果待核实，本次不启动。")
	canRead   = errors.New("工作账户能打开主账户的测试文件。隔离未通过，本次不启动。")
	wrongUser = errors.New("请切换到另一个标准账户。主账户、管理员账户不能作为工作账户。")
	badName   = errors.New("请输入主账户准备时显示的文件夹名，不能填路径、显示名或邮箱。")
	badHome   = errors.New("未确认该用户的本地目录。请先在主账户完成准备，核对目录名。")
	badProbe  = errors.New("未找到已准备的测试文件，或路径类型异常。请先在主账户复查。")
	badRoot   = errors.New("目录不是预期的本地文件夹，已停止，不会修复或覆盖原文件。")
)

func validName(n string) bool {
	if n == "" || strings.Contains(n, "#") || len(n) > 220 || !filepath.IsLocal(n) || filepath.Base(n) != n || n == "." || n == ".." || strings.TrimSpace(n) != n || strings.HasSuffix(n, ".") || strings.ContainsAny(n, "/\\:\"*?<>|") {
		return false
	}
	for _, r := range n {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	for _, other := range []string{"Shared", "Public", "Default", "Default User", "All Users", ".localized"} {
		if strings.EqualFold(n, other) {
			return false
		}
	}
	return true
}
func plainDir(p string) error {
	if platformPlain(p) != nil {
		return badRoot
	}
	s, e := os.Lstat(p)
	if e != nil || !s.IsDir() {
		return badRoot
	}
	return nil
}
func (s session) validate() error {
	if s.id == "" || !filepath.IsAbs(s.home) || filepath.Clean(s.home) != s.home || !validName(filepath.Base(s.home)) || plainDir(filepath.Dir(s.home)) != nil || plainDir(s.home) != nil {
		return badHome
	}
	resolved, e := filepath.EvalSymlinks(s.home)
	if e != nil || !strings.EqualFold(resolved, s.home) {
		return badHome
	}
	return nil
}

// Avoid changing directory permissions if it already exists, even on retries.
func privateDir(p string, create bool) error {
	if create {
		e := os.Mkdir(p, 0700)
		if e == nil {
			if e = platformSecureDir(p); e != nil {
				return errors.New("新目录的专用权限未设置成功，尚未写入文件。")
			}
		} else if !errors.Is(e, fs.ErrExist) {
			return errors.New("无法创建本地专用目录。")
		}
	}
	if plainDir(p) != nil || platformCheckDir(p) != nil {
		return errors.New("专用目录权限异常、存在链接或尚未建立。未改动已有目录。")
	}
	return nil
}
func exclusive(path, data string) error {
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	_, e = io.WriteString(f, data)
	if ce := f.Close(); e == nil {
		e = ce
	}
	return e
}
func checkContents(path, want string) bool {
	if platformPlain(path) != nil {
		return false
	}
	i, e := os.Lstat(path)
	if e != nil || !i.Mode().IsRegular() || i.Size() != int64(len(want)) {
		return false
	}
	f, e := os.Open(path)
	if e != nil {
		return false
	}
	defer f.Close()
	ii, e := f.Stat()
	if e != nil || !os.SameFile(i, ii) {
		return false
	}
	b, e := io.ReadAll(io.LimitReader(f, int64(len(want)+1)))
	return e == nil && string(b) == want
}
func (s session) prepare() error {
	if e := s.validate(); e != nil {
		return e
	}
	if !errors.Is(platformPlain(filepath.Join(s.home, workspace)), fs.ErrNotExist) {
		return errors.New("当前账户已有工作区或无法核实，请在主账户里准备。")
	}
	p := filepath.Join(s.home, vault)
	if e := privateDir(p, true); e != nil {
		return e
	}
	name := filepath.Join(p, sample)
	if e := exclusive(name, sampleText); e != nil && !errors.Is(e, fs.ErrExist) {
		return badProbe
	}
	if !checkContents(name, sampleText) {
		return badProbe
	}
	return nil
}

type verdict struct {
	standard, separate, blocked, control bool
	upperDenied                          bool
}

// This suffix catches typing mistakes. It neither authenticates the primary user
// nor makes the code secret. Access control is always enforced by the OS.
func ownerLabel(n string) string {
	sum := sha256.Sum256([]byte("Haven Local sample / " + n))
	return n + "#" + hex.EncodeToString(sum[:3])
}
func ownerFromLabel(label string) (string, error) {
	n, _, ok := strings.Cut(label, "#")
	if !ok || !validName(n) || ownerLabel(n) != label {
		return "", errors.New("校验码或目录名不匹配，请照抄主账户步骤 1 显示的整行标记。")
	}
	return n, nil
}
func envOK(home string, get func(string) string) bool {
	for _, k := range []string{"CLAUDE_CONFIG_DIR", "XDG_CONFIG_HOME", "CLAUDE_CODE_CONFIG_DIR", "CLAUDE_USER_DATA_DIR"} {
		if get(k) != "" {
			return false
		}
	}
	for _, k := range []string{"HOME", "USERPROFILE"} {
		p := get(k)
		if p == "" {
			continue
		}
		if runtime.GOOS == "windows" {
			if !strings.EqualFold(filepath.Clean(p), home) {
				return false
			}
		} else if filepath.Clean(p) != home {
			return false
		}
	}
	for _, k := range []string{"APPDATA", "LOCALAPPDATA"} {
		if p := get(k); p != "" {
			rel, e := filepath.Rel(home, p)
			if e != nil || !filepath.IsLocal(rel) {
				return false
			}
		}
	}
	return true
}

func (r verdict) ok() bool { return r.standard && r.separate && r.blocked && r.control }

// Open for read only. Never copy, print or otherwise process another user's bytes.
// Only an OS access-denied result qualifies. File absence, locks and all other errors stop launch.
func denied(p string, open func(string) (*os.File, error)) error {
	f, e := open(p)
	if e == nil {
		if f != nil {
			f.Close()
		}
		return canRead
	}
	if errors.Is(e, fs.ErrPermission) {
		return nil
	}
	return noAccess
}
func checkTarget(p string) error {
	if e := platformPlain(p); e != nil && !errors.Is(e, fs.ErrPermission) {
		return badProbe
	}
	if i, e := os.Lstat(p); e == nil && !i.IsDir() {
		return badProbe
	}
	target := filepath.Join(p, sample)
	if e := platformPlain(target); e != nil && !errors.Is(e, fs.ErrPermission) {
		return badProbe
	}
	if i, e := os.Lstat(target); e == nil && !i.Mode().IsRegular() {
		return badProbe
	}
	return denied(target, os.Open)
}
func randomID() (string, error) {
	var b [10]byte
	if _, e := rand.Read(b[:]); e != nil {
		return "", e
	}
	return hex.EncodeToString(b[:]), nil
}
func positive(p string) error {
	t, e := randomID()
	if e != nil {
		return e
	}
	file := filepath.Join(p, ".haven-test-"+t)
	if e = exclusive(file, t); e != nil {
		return e
	}
	ok := checkContents(file, t)
	if os.Remove(file) != nil || !ok {
		return errors.New("自检异常")
	}
	return nil
}
func (s session) check(owner string) (verdict, error) { return s.checkWorkspace(owner, true) }
func (s session) checkWorkspace(owner string, create bool) (v verdict, err error) {
	if err = s.validate(); err != nil {
		return
	}
	if s.standard && !errors.Is(platformPlain(filepath.Join(s.home, vault)), fs.ErrNotExist) {
		return v, fmt.Errorf("%w 发现主账户目录或状态异常。请用 20 核对，勿删除原文件。", wrongUser)
	}
	if !s.standard {
		return v, wrongUser
	}
	v.standard = true
	if !validName(owner) {
		return v, badName
	}
	if strings.EqualFold(filepath.Base(s.home), owner) {
		return v, wrongUser
	}
	other := filepath.Join(filepath.Dir(s.home), owner)
	if plainDir(other) != nil {
		return v, badHome
	}
	a, e1 := os.Lstat(s.home)
	b, e2 := os.Lstat(other)
	if e1 != nil || e2 != nil || os.SameFile(a, b) {
		return v, badHome
	}
	v.separate = true
	p := filepath.Join(other, vault)
	v.upperDenied = errors.Is(platformPlain(p), fs.ErrPermission)
	if e := checkTarget(p); e != nil {
		return v, e
	}
	v.blocked = true
	work := filepath.Join(s.home, workspace)
	if e := privateDir(work, create); e != nil {
		return v, e
	}
	if positive(work) != nil {
		return v, errors.New("工作目录读写对照失败，未通过。")
	}
	v.control = true
	return v, nil
}
func (v verdict) summary() string {
	status := func(flag bool) string {
		if flag {
			return "已确认"
		}
		return "未通过或未检查"
	}
	suffix := ""
	if v.upperDenied {
		suffix = "另有上级目录访问限制，无法确认测试目录是否存在。只记录路径受限。\n"
	}
	return suffix + fmt.Sprintf("01  当前为标准账户       %s\n02  两个本地用户目录不同 %s\n03  测试路径拒绝读取     %s\n04  本人工作区可读写     %s\n", status(v.standard), status(v.separate), status(v.blocked), status(v.control))
}

const limits = "仅确认助手对指定路径的访问状态。文件是否仍在、Claude 实际权限均未独立验证。\n同一台设备、同一操作系统。本次检查不验证账户断网、应用出口或平台关联。"

func reportText(v verdict) string {
	return "Haven Local " + reportVersion + "  /  本机权限检查\n" + v.summary() + limits + "\n本报告仅限本次读写尝试，无账号安全评分。\n"
}

// Change only the two documented options on the child and its descendants.
// The parent and any desktop app launched separately are left alone.
func privateCLI(base []string) []string {
	out := make([]string, 0, len(base)+2)
	for _, pair := range base {
		k, _, _ := strings.Cut(pair, "=")
		if !strings.EqualFold(k, "DISABLE_TELEMETRY") && !strings.EqualFold(k, "DISABLE_ERROR_REPORTING") {
			out = append(out, pair)
		}
	}
	return append(out, "DISABLE_TELEMETRY=1", "DISABLE_ERROR_REPORTING=1")
}
