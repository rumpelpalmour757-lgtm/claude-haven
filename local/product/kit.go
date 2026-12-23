package main

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

// MIT kit pinned at b015f0f035d3a64e5169c0cde93a9a7432b9f32b.
// Only the fixed report adapter is executable from this menu.
//
//go:embed kitref/*.py kitref/*.ps1 kitref/LICENSE
var kitFS embed.FS

const kitUnknownVersion = "待核实"

// Use the version shipped inside this binary, even when Python is unavailable.
// No filesystem, Python subprocess output or network data is trusted for this label.
var kitVersion = sync.OnceValue(func() string {
	src, err := kitFS.ReadFile("kitref/environment_report.py")
	if err != nil {
		return kitUnknownVersion
	}
	return embeddedKitVersion(src)
})

func embeddedKitVersion(src []byte) string {
	line := regexp.MustCompile(`(?m)^KIT_VERSION[ \t]*=[^\n]*$`)
	rows := line.FindAll(src, 2)
	if len(rows) != 1 {
		return kitUnknownVersion
	}
	version := regexp.MustCompile(`^KIT_VERSION = "([0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3})"\r?$`).FindSubmatch(rows[0])
	if len(version) != 2 {
		return kitUnknownVersion
	}
	return string(version[1])
}

var kitLabels = [...]string{
	"本机网络与系统观测采集", "默认路由与 IPv6 暴露面", "系统 DNS 加密升级配置", "防火墙默认出站与断线保护",
	"系统域名解析可用性", "IPv6 连通性", "隧道断开后出站保护", "Wi-Fi 切换后连通性", "连续网络采样",
	"宿主机原生客户端边界", "CLI 隐私和后台请求配置", "CLI 内容日志配置", "本地 MCP 与宿主机桥接工具",
	"本地 Claude 数据脱敏盘点", "出口 IP 历史信誉与代理库标记", "运行环境与平台合规边界",
}
var kitErr = errors.New("扩展体检未完成。请检查 Python 3.10 以上版本、目录权限和系统策略。没有生成通过结论。")

// Never pass subprocess text to the console or exported report.
func kitFormat(data []byte, online bool) (string, error) {
	data = bytes.TrimSuffix(data, []byte("\n"))
	data = bytes.TrimSuffix(data, []byte("\r"))
	if kitVersion() == kitUnknownVersion || len(data) != len(kitLabels) {
		return "", kitErr
	}
	var b strings.Builder
	b.WriteString("环境包 " + kitVersion() + "   ·   ")
	if online {
		b.WriteString("约 30 秒主动采样\n")
	} else {
		b.WriteString("仅本机采集\n")
	}
	for i, s := range data {
		if s < '0' || s > '2' {
			return "", kitErr
		}
		if (i >= 4 && i <= 8 && !online) || i == 6 || i == 7 || i == 14 || i == 15 {
			if s != '0' {
				return "", kitErr
			} // never accept unsupported positive or negative claims
		}
		v := [...]string{"待核实", "已通过", "有缺口"}[s-'0']
		if i == 6 || i == 7 || ((i == 4 || i == 5 || i == 8) && !online) {
			v = "未实测"
		}
		fmt.Fprintf(&b, "%02d  [%s]  %s\n", i+1, v, kitLabels[i])
	}
	b.WriteString("仅反映本次可获取的证据。未切网或断开隧道，未查询 IP 信誉或账户记录。\n")
	return b.String(), nil
}

// Fixed, recognizable installation locations. Never search the work directory or a shell PATH.
func kitPython(home string) string {
	for _, path := range kitPythonPaths(home) {
		clean, e := filepath.EvalSymlinks(path)
		if e != nil || !filepath.IsAbs(clean) || !filepath.IsLocal(filepath.Base(clean)) || strings.ContainsAny(clean, "\r\n\x1b") {
			continue
		}
		if runtime.GOOS == "windows" && (len(filepath.VolumeName(clean)) != 2 || !strings.EqualFold(clean, path) || !kitPlainParents(path)) {
			continue
		}
		i, e := os.Stat(clean)
		if e == nil && i.Mode().IsRegular() && (runtime.GOOS == "windows" || i.Mode().Perm()&0111 != 0) && kitInterpreter(clean) {
			return clean
		}
	}
	return ""
}

func kitPlainParents(path string) bool {
	for p := path; filepath.Dir(p) != p; p = filepath.Dir(p) {
		if e := platformPlain(p); e != nil && !errors.Is(e, os.ErrNotExist) {
			return false
		}
	}
	return true
}
func kitSafeConfig(home string) bool {
	for _, child := range []string{".claude", ".claude.json", workspace + "/.claude", workspace + "/.mcp.json", "Library/Application Support/Claude", "AppData/Roaming/Claude", "AppData/Local/Packages", ".config/Claude"} {
		if !kitPlainParents(filepath.Join(home, filepath.FromSlash(child))) {
			return false
		}
	}
	return true
}
func runKit(home, python string, online bool) (string, error) {
	if kitVersion() == kitUnknownVersion || python == "" || python != kitPython(home) || plainDir(home) != nil || privateDir(filepath.Join(home, workspace), false) != nil {
		return "", kitErr
	}
	if !kitSafeConfig(home) {
		return "", kitErr
	}
	// Temporary source directory is private and freshly created, never a user-selectable script directory.
	dir, e := os.MkdirTemp(home, ".Haven-Check-")
	if e != nil {
		return "", kitErr
	}
	defer os.RemoveAll(dir)
	if platformSecureDir(dir) != nil || platformCheckDir(dir) != nil {
		return "", kitErr
	}
	entries, e := kitFS.ReadDir("kitref")
	if e != nil {
		return "", kitErr
	}
	for _, it := range entries {
		raw, e := kitFS.ReadFile("kitref/" + it.Name())
		if e != nil || exclusive(filepath.Join(dir, it.Name()), string(raw)) != nil {
			return "", kitErr
		}
	}
	mode := "offline"
	if online {
		mode = "observe"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 115*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, "-I", "-S", "-B", "-X", "utf8", filepath.Join(dir, "haven.py"), mode)
	cmd.WaitDelay = time.Second
	cmd.Dir = dir
	cmd.Env = kitOSVars(home)
	if len(cmd.Env) == 0 {
		return "", kitErr
	}
	for _, key := range []string{"DISABLE_TELEMETRY", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "DISABLE_ERROR_REPORTING", "DISABLE_AUTOUPDATER", "DISABLE_GROWTHBOOK", "OTEL_LOG_SYSTEM_PROMPTS", "OTEL_LOG_USER_PROMPTS", "OTEL_LOG_ASSISTANT_RESPONSES", "OTEL_LOG_TOOL_CONTENT", "OTEL_LOG_MANAGED_SETTINGS", "OTEL_LOG_TOOL_DETAILS", "OTEL_LOG_RAW_API_BODIES", "DO_NOT_TRACK", "CLAUDE_CODE_DISABLE_FEATURE_FLAGS", "CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY", "CLAUDE_CODE_ENABLE_FEEDBACK_SURVEY_FOR_OTEL"} {
		if val, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+val)
		}
	}
	for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "ANTHROPIC_BASE_URL"} {
		if strings.TrimSpace(os.Getenv(key)) != "" || strings.TrimSpace(os.Getenv(strings.ToLower(key))) != "" {
			cmd.Env = append(cmd.Env, key+"=present") // presence only, never pass proxy credentials
		}
	}
	var buf healthBuffer
	cmd.Stdout = &buf
	if cmd.Run() != nil {
		return "", kitErr
	}
	return kitFormat([]byte(buf.String()), online)
}
