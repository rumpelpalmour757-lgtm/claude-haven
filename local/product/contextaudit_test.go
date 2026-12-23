package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func ctxHome(t *testing.T) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return home
}
func ctxMake(t *testing.T, home, name, content string) string {
	t.Helper()
	p := filepath.Join(home, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}
func ctxExpect(t *testing.T, home string, phrases ...string) string {
	t.Helper()
	out, err := contextInspect(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range phrases {
		if !strings.Contains(out, p) {
			t.Fatalf("missing %q in %s", p, out)
		}
	}
	for _, p := range []string{"PRIVATE", home, ".json", "SKILL.md", "CLAUDE.md", "https://"} {
		if strings.Contains(out, p) {
			t.Fatal("sensitive value in output")
		}
	}
	return out
}

func TestContextOfflineAndDuplicates(t *testing.T) {
	home := ctxHome(t)
	ctxMake(t, home, ".claude/CLAUDE.md", "PRIVATE\r\nabc\r\n")
	ctxMake(t, home, workspace+"/CLAUDE.md", "PRIVATE\nabc")
	ctxMake(t, home, ".claude/settings.json", "\xef\xbb\xbf"+`{"enabledPlugins":{"PRIVATE":true,"no":false},"hooks":{"PostToolUse":[{"command":"PRIVATE"}]}}`)
	ctxMake(t, home, workspace+"/.mcp.json", `{"mcpServers":{"PRIVATE":{"url":"https://PRIVATE"}}}`)
	ctxMake(t, home, ".claude/skills/PRIVATE/SKILL.md", "---\r\ndescription: 'PRIVATE'\r\n---\r\nbody")
	ctxMake(t, home, workspace+"/.claude/skills/PRIVATE2/SKILL.md", "---\ndescription: PRIVATE\n---")
	ctxMake(t, home, ".claude/skills/other/SKILL.md", "---\ndescription: >\n  desc\n---\n")
	out := ctxExpect(t, home, "1 份说明内容重复", "1 条简介重复", "Skills  3", "识别单行简介 2 条，共 14 字节", "Hook 事件组 1", "MCP 配置项 1", "标为启用的插件 1", "部分简介缺失")
	if strings.Contains(out, "待核实") {
		t.Fatal(out)
	}
}

func TestContextNoChatOrAccountScan(t *testing.T) {
	home := ctxHome(t)
	ctxMake(t, home, ".claude.json", `{"mcpServers":{"PRIVATE":{}}}`)
	ctxMake(t, home, ".claude/history.jsonl", "PRIVATE")
	ctxMake(t, home, ".claude/projects/session.jsonl", "PRIVATE")
	out := ctxExpect(t, home, "没有可分析")
	if strings.Contains(out, "MCP 配置项") {
		t.Fatal("read unrequested account configuration")
	}
}
func TestContextLimitsAndInvalidFiles(t *testing.T) {
	home := ctxHome(t)
	ctxMake(t, home, ".claude/settings.json", "[invalid PRIVATE")
	ctxMake(t, home, ".claude/CLAUDE.md", strings.Repeat("x", ctxMaxInput+1))
	ctxMake(t, home, workspace+"/CLAUDE.local.md", strings.Repeat("x", 17<<10))
	ctxMake(t, home, ".claude/skills/one/SKILL.md", "---\ndescription: "+strings.Repeat("a", 1025)+"\n---")
	out := ctxExpect(t, home, "待核实", "超过 16 KiB", "超过 1 KiB")
	if strings.Contains(out, "个人说明") {
		t.Fatal("oversize instruction read")
	}
}
func TestContextDoesNotFollowLinks(t *testing.T) {
	home := ctxHome(t)
	p := ctxMake(t, home, "target/CLAUDE.md", "PRIVATE")
	if err := os.Symlink(filepath.Dir(p), filepath.Join(home, workspace)); err != nil {
		t.Skip("symlinks unavailable")
	}
	if err := os.MkdirAll(filepath.Join(home, ".claude", "skills"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../target/CLAUDE.md", filepath.Join(home, ".claude", "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../target", filepath.Join(home, ".claude", "skills", "PRIVATE")); err != nil {
		t.Fatal(err)
	}
	ctxMake(t, home, "target/SKILL.md", "PRIVATE")
	ctxExpect(t, home, "没有可分析", "待核实")
	if _, err := contextInspect(filepath.Join(home, workspace)); err == nil {
		t.Fatal("accepted linked home")
	}
}
func TestContextHardLink(t *testing.T) {
	home := ctxHome(t)
	p := ctxMake(t, home, ".claude/CLAUDE.md", "PRIVATE")
	if err := os.Link(p, filepath.Join(home, "alias")); err != nil {
		t.Skip("hard links unavailable")
	}
	ctxExpect(t, home, "没有可分析", "待核实")
}
