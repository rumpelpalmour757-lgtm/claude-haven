package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"
)

// This is an offline inventory. Never run a hook, open chat history, resolve
// instruction includes, read the global account file, or print file text.
const (
	ctxMaxInput   = 2 << 20
	ctxMaxTotal   = 16 << 20
	ctxMaxEntries = 512
)

type ctxAudit struct {
	root                                                        *os.Root
	remaining, uncertain, inspected                             int
	hookGroups, mcp, plugins                                    int
	skills, descriptions, descriptionBytes, duplicates, longest int
	seen                                                        map[[32]byte]bool
}

func (a *ctxAudit) checkPath(name string, dir bool) (fs.FileInfo, error) {
	if !filepath.IsLocal(name) {
		return nil, fs.ErrInvalid
	}
	parts := strings.Split(name, string(filepath.Separator))
	rel := ""
	var stat fs.FileInfo
	for i, part := range parts {
		if part == "" || part == "." || part == ".." {
			return nil, fs.ErrInvalid
		}
		rel = filepath.Join(rel, part)
		if e := platformPlain(filepath.Join(a.root.Name(), rel)); e != nil {
			return nil, e
		}
		info, e := a.root.Lstat(rel)
		if e != nil {
			return nil, e
		}
		if info.Mode()&os.ModeSymlink != 0 || ((i+1 < len(parts) || dir) && !info.IsDir()) || (i+1 == len(parts) && !dir && !info.Mode().IsRegular()) {
			return nil, fs.ErrInvalid
		}
		stat = info
	}
	return stat, nil
}

// Reject links in every component, non-regular files, hard links, and changes
// between the path check and opening the file. os.Root confines relative paths.
func (a *ctxAudit) open(name string, dir bool) (*os.File, fs.FileInfo) {
	before, e := a.checkPath(name, dir)
	if errors.Is(e, fs.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		a.uncertain++
		return nil, nil
	}
	f, e := a.root.OpenFile(name, ctxOpenFlags, 0)
	if e != nil {
		a.uncertain++
		return nil, nil
	}
	opened, e := f.Stat()
	after, err := a.checkPath(name, dir)
	if e != nil || err != nil || !os.SameFile(before, opened) || !os.SameFile(after, opened) || (!dir && !ctxSingleFile(f, opened)) {
		f.Close()
		a.uncertain++
		return nil, nil
	}
	return f, opened
}

func (a *ctxAudit) read(name string) ([]byte, bool) {
	f, info := a.open(name, false)
	if f == nil {
		return nil, false
	}
	defer f.Close()
	if info.Size() < 0 || info.Size() > ctxMaxInput || info.Size() > int64(a.remaining) {
		a.uncertain++
		return nil, false
	}
	a.remaining -= int(info.Size())
	b, e := io.ReadAll(io.LimitReader(f, info.Size()+1))
	now, statErr := f.Stat()
	if e != nil || statErr != nil || int64(len(b)) != info.Size() || info.Size() != now.Size() ||
		!info.ModTime().Equal(now.ModTime()) || !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		a.uncertain++
		return nil, false
	}
	a.inspected++
	return bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), true
}

// Count only declarations. User and project scopes can overlap or be
// overridden. Do not inspect command values, environment variables, or URLs.
func (a *ctxAudit) settings(name string) {
	b, ok := a.read(name)
	if !ok {
		return
	}
	var cfg struct {
		Hooks          map[string]json.RawMessage
		MCPServers     map[string]json.RawMessage
		EnabledPlugins map[string]json.RawMessage
	}
	if !bytes.HasPrefix(bytes.TrimSpace(b), []byte("{")) || json.Unmarshal(b, &cfg) != nil {
		a.uncertain++
		return
	}
	a.hookGroups += len(cfg.Hooks)
	a.mcp += len(cfg.MCPServers)
	for _, v := range cfg.EnabledPlugins {
		switch string(v) {
		case "true":
			a.plugins++
		case "false":
		default:
			a.uncertain++
		}
	}
}

// Read simple single-line front matter only. Do not treat skill body text,
// multiline YAML, or missing descriptions as an estimate of startup tokens.
func ctxDescription(b []byte) string {
	b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
	if !bytes.HasPrefix(b, []byte("---\n")) {
		return ""
	}
	s := string(b[4:])
	desc := ""
	for len(s) > 0 {
		var line string
		line, s, _ = strings.Cut(s, "\n")
		if strings.TrimSpace(line) == "---" {
			return desc
		}
		if v, ok := strings.CutPrefix(line, "description:"); ok {
			v = strings.TrimSpace(v)
			if v == "" || strings.ContainsAny(v[:1], ">|&*!#[{") || desc != "" {
				return ""
			}
			desc = strings.TrimSpace(strings.Trim(v, "\"'"))
		}
	}
	return ""
}

func (a *ctxAudit) inspectSkills(base string) {
	d, _ := a.open(base, true)
	if d == nil {
		return
	}
	defer d.Close()
	names, e := d.Readdirnames(ctxMaxEntries + 1)
	if e != nil && e != io.EOF {
		a.uncertain++
		return
	}
	if len(names) > ctxMaxEntries {
		names = names[:ctxMaxEntries]
		a.uncertain++
	}
	for _, name := range names {
		if !validName(name) {
			a.uncertain++
			continue
		}
		folder := filepath.Join(base, name)
		fi, err := a.root.Lstat(folder)
		if err != nil || platformPlain(filepath.Join(a.root.Name(), folder)) != nil {
			a.uncertain++
			continue
		}
		if !fi.IsDir() {
			continue
		}
		data, ok := a.read(filepath.Join(folder, "SKILL.md"))
		if !ok {
			continue
		}
		a.skills++
		d := ctxDescription(data)
		if d == "" {
			continue
		}
		a.descriptions++
		a.descriptionBytes += len(d)
		a.longest = max(a.longest, len(d))
		h := sha256.Sum256([]byte(d))
		if a.seen[h] {
			a.duplicates++
		}
		a.seen[h] = true
	}
}

func contextInspect(home string) (string, error) {
	errHome := errors.New("无法核实账户目录，已跳过上下文检查。")
	if !filepath.IsAbs(home) || filepath.Clean(home) != home || plainDir(home) != nil {
		return "", errHome
	}
	resolved, e := filepath.EvalSymlinks(home)
	if e != nil || (resolved != home && (runtime.GOOS != "windows" || !strings.EqualFold(resolved, home))) {
		return "", errHome
	}
	r, e := os.OpenRoot(home)
	if e != nil {
		return "", errHome
	}
	defer r.Close()
	a := ctxAudit{root: r, remaining: ctxMaxTotal, seen: make(map[[32]byte]bool)}
	var out strings.Builder
	out.WriteString("开局上下文  ·  离线检查\n")
	seen := make(map[[32]byte]bool)
	length, duplicate := 0, 0
	for _, src := range []struct{ label, name string }{
		{"个人说明", ".claude/CLAUDE.md"},
		{"工作区说明", workspace + "/CLAUDE.md"},
		{"工作区隐藏目录说明", workspace + "/.claude/CLAUDE.md"},
		{"工作区本地说明", workspace + "/CLAUDE.local.md"},
	} {
		b, ok := a.read(filepath.FromSlash(src.name))
		if !ok {
			continue
		}
		length += len(b)
		fmt.Fprintf(&out, "  %s  %d 字节\n", src.label, len(b))
		text := bytes.TrimSpace(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")))
		if len(text) > 0 {
			h := sha256.Sum256(text)
			if seen[h] {
				duplicate++
			}
			seen[h] = true
		}
	}
	for _, dir := range []string{".claude", filepath.Join(workspace, ".claude")} {
		for _, file := range []string{"settings.json", "settings.local.json", ".mcp.json"} {
			a.settings(filepath.Join(dir, file))
		}
		a.inspectSkills(filepath.Join(dir, "skills"))
	}
	a.settings(filepath.Join(workspace, ".mcp.json"))
	if a.inspected == 0 {
		out.WriteString("没有可分析的默认配置文件，无法判断开局占用。\n")
	} else {
		fmt.Fprintf(&out, "  Skills  %d  ·  识别单行简介 %d 条，共 %d 字节，最长 %d 字节\n", a.skills, a.descriptions, a.descriptionBytes, a.longest)
		fmt.Fprintf(&out, "  Hook 事件组 %d  ·  MCP 配置项 %d  ·  标为启用的插件 %d\n", a.hookGroups, a.mcp, a.plugins)
		if duplicate > 0 {
			fmt.Fprintf(&out, "  有 %d 份说明内容重复，建议核对个人和工作区的共同指令。\n", duplicate)
		}
		if a.duplicates > 0 {
			fmt.Fprintf(&out, "  有 %d 条简介重复，建议检查是否重复安装或职责重叠。\n", a.duplicates)
		}
		if a.skills > a.descriptions {
			out.WriteString("  部分简介缺失或格式复杂，未计入简介长度。\n")
		}
		if length > 16<<10 {
			out.WriteString("  说明合计超过 16 KiB，可将不常用的示例改为按需查阅。\n")
		}
		if a.longest > 1024 {
			out.WriteString("  有简介超过 1 KiB，建议把操作步骤移到正文。\n")
		}
	}
	if a.uncertain > 0 {
		out.WriteString("  待核实 · 有超限、链接、不可读或格式异常的项目，统计可能不完整。\n")
	}
	out.WriteString("仅统计个人和工作区文件，分层配置可能重复。未读登录文件或聊天记录，未启动插件。\n")
	out.WriteString("MCP 只统计所查配置中的声明，不含账户、组织或远端下发的工具。\n")
	out.WriteString("字节数不代表实际消耗。可在 Claude Code 新会话中用 /context all 查看。")
	return out.String(), nil
}
