package cage

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The link opener hands a sign-in's return link to claude-desktop-open on
// standard input. A component update replaces the opener while Desktop keeps
// running, so the helper from an earlier version must change with it.
func TestComponentUpdateRefreshesDesktopSignInReturn(t *testing.T) {
	skipGuestScriptOnWindows(t)
	services := browserServices()
	start := strings.Index(services, "if [ -f /usr/local/libexec/claude-desktop-open ]; then\n")
	if start < 0 {
		t.Fatal("the component update leaves an earlier claude-desktop-open in place")
	}
	last := "/etc/sudoers.d/claude-desktop-open\nfi\n"
	end := strings.Index(services[start:], last)
	if end < 0 {
		t.Fatal("the component update leaves the browser's sudo rule in place")
	}
	refresh := services[start : start+end+len(last)]
	for _, installed := range []bool{true, false} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "sudo"), []byte("#!/bin/sh\nexec \"$@\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		helper, rule := filepath.Join(dir, "claude-desktop-open"), filepath.Join(dir, "rule")
		if installed {
			if err := os.WriteFile(helper, []byte("#!/bin/sh\nexit 2\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		script := strings.ReplaceAll(refresh, "/etc/sudoers.d/claude-desktop-open", rule)
		script = strings.ReplaceAll(script, "-f /usr/local/libexec/claude-desktop-open", "-f "+helper)
		script = strings.ReplaceAll(script, "tee /usr/local/libexec/claude-desktop-open", "tee "+helper)
		script = strings.ReplaceAll(script, "0755 /usr/local/libexec/claude-desktop-open", "0755 "+helper)
		cmd := exec.Command("bash", "-euo", "pipefail", "-c", script)
		cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("refresh: %v\n%s", err, out)
		}
		text, err := os.ReadFile(helper)
		if !installed {
			if !os.IsNotExist(err) {
				t.Fatal("installed the helper without Desktop")
			}
			continue
		}
		if err != nil || strings.TrimSpace(string(text)) != strings.TrimSpace(claudeDesktopOpen) {
			t.Fatalf("the earlier helper was kept: %v\n%s", err, text)
		}
		allowed, err := os.ReadFile(rule)
		if err != nil || string(allowed) != "cage-browser ALL=(cage) NOPASSWD: /usr/local/libexec/claude-desktop-open --stdin\n" {
			t.Fatalf("sudo rule: %v %q", err, allowed)
		}
	}
}
