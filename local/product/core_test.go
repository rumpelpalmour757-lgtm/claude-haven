package main

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
)

func TestAccountNameGuards(t *testing.T) {
	for _, v := range []string{"", "  ", ".license/dir", "..", ".", "/root", "./fake", "a\\b", "..\\x", "C:Users", "名字\n", "Public", "SHARED", "Default", "All Users", "abc. ", "test.", "a\u202eb", "foo|bar", "a:b", "abc*"} {
		if validName(v) {
			t.Errorf("unsafe path element accepted: %q", v)
		}
	}
	for _, v := range []string{"Alex", "李立", "Mary Ann", "lee-01"} {
		if !validName(v) {
			t.Errorf("normal user rejected: %q", v)
		}
	}
}
func TestOnlyRealDeniedCanPass(t *testing.T) {
	for _, e := range []error{fs.ErrNotExist, fs.ErrInvalid, fs.ErrClosed, errors.New("permission denied"), nil} {
		if denied("test", func(string) (*os.File, error) { return nil, e }) == nil {
			t.Errorf("passed %v", e)
		}
	}
	if denied("test", func(string) (*os.File, error) {
		return nil, &fs.PathError{Op: "open", Path: "private", Err: fs.ErrPermission}
	}) != nil {
		t.Fatal("must accept access denied")
	}
}
func TestAllGatesRequired(t *testing.T) {
	for i := 0; i < 16; i++ {
		v := verdict{i&1 > 0, i&2 > 0, i&4 > 0, i&8 > 0, false}
		if v.ok() != (i == 15) {
			t.Fatal(i)
		}
	}
}
func TestChildOptionsLocal(t *testing.T) {
	env := []string{"PATH=x", "Disable_Telemetry=0", "DISABLE_ERROR_REPORTING=0", "NORMAL=1", "DISABLE_TELEMETRY=0"}
	orig := strings.Join(env, ";")
	out := strings.Join(privateCLI(env), ";")
	if out != "PATH=x;NORMAL=1;DISABLE_TELEMETRY=1;DISABLE_ERROR_REPORTING=1" || orig != strings.Join(env, ";") {
		t.Fatal("unexpected environment or changed parent")
	}
}
func TestReportContainsConclusionsOnly(t *testing.T) {
	s := reportText(verdict{true, true, true, true, false})
	for _, word := range []string{"/Users/", "Haven-Sample.txt", "USERPROFILE", "OwnerSecret", "127.0.0.1", "C:\\", "工作区路径"} {
		if strings.Contains(s, word) {
			t.Fatal("found private data")
		}
	}
	if !strings.Contains(s, "不验证账户断网") {
		t.Fatal("missing disclaimer")
	}
}

func TestConfirmLabel(t *testing.T) {
	n := "Test 账户"
	label := ownerLabel(n)
	name, e := ownerFromLabel(label)
	if name != n || e != nil {
		t.Fatal("mismatch")
	}
	for _, x := range []string{n, "", label + "0", "Different" + label, ownerLabel(".."), ownerLabel("a#b")} {
		if _, e := ownerFromLabel(x); e == nil {
			t.Fatal("invalid label")
		}
	}
}
func TestConfigRedirect(t *testing.T) {
	get := func(k string) string { return "" }
	if !envOK("work", get) {
		t.Fatal("unexpected denial")
	}
	for _, key := range []string{"USERPROFILE", "HOME", "CLAUDE_CONFIG_DIR", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME"} {
		if envOK("work", func(k string) string {
			if k == key {
				return "other"
			}
			return ""
		}) {
			t.Fatal("allowed custom profile", key)
		}
	}
}
func TestUnknownParentReported(t *testing.T) {
	v := verdict{true, true, true, true, true}
	if !strings.Contains(reportText(v), "无法确认测试目录是否存在") {
		t.Fatal("hidden uncertainty")
	}
}
