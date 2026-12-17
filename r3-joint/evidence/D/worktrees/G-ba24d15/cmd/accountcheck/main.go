// Command accountcheck tests an unpacked NativeCage build against temporary
// local accounts. It never borrows a user's home, controller, guest or login.
// Build with go build -o <app-dir>/accountcheck.exe ./cmd/accountcheck
// on Windows, or use --batch to exit without waiting for the Enter key.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type control struct {
	PID, Port int
	Token     string
}

type profile struct {
	home, dir, name, password string
	cmd                       *exec.Cmd
	client                    *http.Client
	origin                    string
	cookie                    http.Cookie
}

func random(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("random source unavailable")
	}
	return hex.EncodeToString(b)
}

func newProfile(home, name string) (*profile, error) {
	id := random(6)
	dir := filepath.Join(home, ".nativecage", "a", id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	manifest, err := json.Marshal(map[string]any{"id": id, "name": name, "version": 1})
	if err != nil {
		return nil, err
	}
	if err = os.WriteFile(filepath.Join(dir, "account-environment.json"), manifest, 0600); err != nil {
		return nil, err
	}
	return &profile{home: home, dir: dir, name: name, password: random(20)}, nil
}

func (p *profile) command(ctx context.Context, exe, action string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, exe, action)
	cmd.Dir = p.home
	// Preserve OS startup essentials but never inherit an alternate VM root.
	for _, entry := range os.Environ() {
		k, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(k) {
		case "SYSTEMROOT", "WINDIR", "SYSTEMDRIVE", "PROGRAMFILES", "PROGRAMFILES(X86)", "PROGRAMDATA", "COMSPEC", "PATH", "PATHEXT", "TEMP", "TMP", "TMPDIR", "LANG", "LANGUAGE", "USER", "USERNAME":
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "HOME="+p.home, "USERPROFILE="+p.home, "LOCALAPPDATA="+p.home, "APPDATA="+p.home, "NATIVECAGE_CONFIG="+filepath.Join(p.dir, "config.json"))
	return cmd
}

func (p *profile) close() {
	if p.client != nil {
		p.client.CloseIdleConnections()
	}
	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill() // Only this check's own foreground serve child.
		_ = p.cmd.Wait()
		p.cmd = nil
	}
}

var mismatch = errors.New("check failed")

func (p *profile) call(ctx context.Context, path string, body map[string]string, expected int, out any) error {
	var reader io.Reader
	method := "GET"
	if body != nil {
		content, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(content)
		method = "POST"
	}
	req, err := http.NewRequestWithContext(ctx, method, p.origin+"/api"+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Origin", p.origin)
	req.Header.Set("Content-Type", "application/json")
	if p.cookie.Name != "" {
		req.AddCookie(&p.cookie)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != expected {
		return mismatch
	}
	if path == "/session" {
		cookies := resp.Cookies()
		if len(cookies) != 1 || cookies[0].Value == "" {
			return mismatch
		}
		p.cookie = *cookies[0]
	}
	if out != nil {
		return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
	}
	return nil
}

func (p *profile) start(ctx context.Context, exe string) error {
	p.cookie = http.Cookie{}
	p.cmd = p.command(ctx, exe, "serve")
	if err := p.cmd.Start(); err != nil {
		return err
	}
	var ctl control
	deadline := time.Now().Add(40 * time.Second)
	for {
		var next control
		data, err := os.ReadFile(filepath.Join(p.dir, "control.json"))
		if err == nil && json.Unmarshal(data, &next) == nil && next.PID == p.cmd.Process.Pid && next.Token != "" && next.Port > 0 && next.Port <= 65535 {
			ctl = next
			break
		}
		if time.Now().After(deadline) {
			return mismatch
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(70 * time.Millisecond):
		}
	}
	port := strconv.Itoa(ctl.Port)
	p.origin = "http://127.0.0.1:" + port
	p.client = &http.Client{
		Timeout:       12 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp4", "127.0.0.1:"+port)
		}},
	}
	var launch struct{ URL string }
	if err := p.call(ctx, "/launch", map[string]string{"token": ctl.Token}, 200, &launch); err != nil {
		return err
	}
	u, err := url.Parse(launch.URL)
	if err != nil || u.Fragment == "" || u.Scheme+"://"+u.Host != p.origin {
		return mismatch
	}
	return p.call(ctx, "/session", map[string]string{"token": u.Fragment}, 200, nil)
}

func (p *profile) create(ctx context.Context, exe string) error {
	if err := p.start(ctx, exe); err != nil {
		return err
	}
	body := map[string]string{"username": p.name, "password": p.password, "confirm_password": p.password}
	return p.call(ctx, "/account/create", body, 200, nil)
}

func (p *profile) own(ctx context.Context) bool {
	var account struct{ Username string }
	var panel struct {
		Isolated bool
		Accounts []json.RawMessage
	}
	return p.call(ctx, "/account", nil, 200, &account) == nil && account.Username == p.name &&
		p.call(ctx, "/<wsl-user>-accounts", nil, 200, &panel) == nil && panel.Isolated && panel.Accounts != nil && len(panel.Accounts) == 0
}

// Use the destination cookie name, so a different port alone cannot pass.
func (p *profile) refuses(ctx context.Context, foreign string) bool {
	prev := p.cookie.Value
	defer func() { p.cookie.Value = prev }()
	p.cookie.Value = foreign
	return p.call(ctx, "/account", nil, 401, nil) == nil
}

func missingComponent(app string) string {
	for _, rel := range []string{
		"NativeCage.exe", "resources/ncage.exe", "resources/mihomo.exe",
		"resources/runtime/qemu/qemu-system-x86_64.exe", "resources/runtime/qemu/qemu-img.exe",
		"resources/runtime/qemu/share/efi-virtio.rom", "resources/runtime/qemu/share/kvmvapic.bin",
		"resources/runtime/openssh/ssh.exe",
	} {
		info, err := os.Lstat(filepath.Join(app, filepath.FromSlash(rel)))
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return rel
		}
	}
	return ""
}

func run(ctx context.Context, exe string) (failure string) {
	if runtime.GOOS == "windows" {
		if missing := missingComponent(filepath.Dir(filepath.Dir(exe))); missing != "" {
			return "请完整解压，未找到有效的 " + missing
		}
	}
	home, err := os.MkdirTemp("", "nc-check-")
	if err != nil {
		return "无法创建临时目录"
	}
	defer func() {
		if os.RemoveAll(home) != nil && failure == "" {
			failure = "临时测试目录未能清理"
		}
	}()
	a, err := newProfile(home, "Test-A")
	if err != nil {
		return "创建 A 失败"
	}
	b, err := newProfile(home, "Test-B")
	if err != nil || a.dir == b.dir {
		return "创建 B 失败"
	}
	defer a.close()
	defer b.close()
	fmt.Println("1/4  检查界面和虚拟机组件")
	for _, action := range []string{"verify-web-assets", "verify-vm-assets"} {
		if err := a.command(ctx, exe, action).Run(); err != nil {
			return "程序文件检查失败，请确认已经完整解压"
		}
	}
	fmt.Println("2/4  同时启动两个临时环境")
	if a.create(ctx, exe) != nil || !a.own(ctx) {
		return "A 未能启动或无法读回测试账号"
	}
	if b.create(ctx, exe) != nil || !b.own(ctx) || a.origin == b.origin {
		return "B 未能独立启动或无法读回测试账号"
	}
	fmt.Println("3/4  交叉验证登录凭据、剪贴板和账号设置")
	if !a.refuses(ctx, b.cookie.Value) || !b.refuses(ctx, a.cookie.Value) {
		return "无法确认两个环境相互拒绝登录凭据"
	}
	for _, p := range []*profile{a, b} {
		if p.call(ctx, "/clipboard", nil, 403, nil) != nil || p.call(ctx, "/browser-profiles", nil, 403, nil) != nil || !p.own(ctx) {
			return "独立环境限制或账号回读未通过"
		}
	}
	fmt.Println("4/4  锁定、关闭并重启 A，检查 B 是否受影响")
	old := a.cookie.Value
	if a.call(ctx, "/account/lock", map[string]string{}, 200, nil) != nil || a.call(ctx, "/<wsl-user>-accounts", nil, 423, nil) != nil || !b.own(ctx) {
		return "锁定 A 时检查未通过"
	}
	a.close()
	if !b.own(ctx) {
		return "关闭 A 后 B 未能正常响应"
	}
	if a.start(ctx, exe) != nil || !a.refuses(ctx, old) {
		return "无法确认 A 的旧登录已失效"
	}
	if a.call(ctx, "/account/unlock", map[string]string{"password": a.password}, 200, nil) != nil || !a.own(ctx) || !b.own(ctx) {
		return "重启后账号资料回读失败"
	}
	return ""
}

func main() {
	fmt.Println("Claude Haven  ·  账号隔离自检")
	fmt.Println("只使用临时本地账号。无需输入密码，不会打开现有虚拟机。")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	self, err := os.Executable()
	result := "无法确定程序位置"
	if err == nil {
		exe := "ncage"
		if runtime.GOOS == "windows" {
			exe += ".exe"
		}
		result = run(ctx, filepath.Join(filepath.Dir(self), "resources", exe))
	}
	code := 0
	if result != "" {
		fmt.Println("\n检查未通过。" + result + "。")
		code = 1
	} else {
		fmt.Println("\n通过。两个本地后台各自保存账号，交叉登录已被拒绝。")
		fmt.Println("本次未登录真实 Claude 账号，也没有启动虚拟机。")
	}
	if runtime.GOOS == "windows" && len(os.Args) == 1 {
		fmt.Print("\n按回车键关闭。")
		_, _ = fmt.Scanln()
	}
	os.Exit(code)
}
