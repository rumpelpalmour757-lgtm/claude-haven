package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func backupFixture(t *testing.T) (string, []byte) {
	t.Helper()
	base := t.TempDir()
	h, e := filepath.EvalSymlinks(base)
	if e != nil {
		t.Fatal(e)
	}
	for k, v := range map[string]string{
		"CLAUDE.md":                 "private sample instructions",
		"projects/演示/session.jsonl": strings.Repeat("test\n", backupBlock/4),
		"skills/work/SKILL.md":      "sample", "hooks/a.sh": "",
		"settings.json":         `{"env":{"API_KEY":"sentinel"}}`,
		"settings.local.json":   `{"theme":"light"}`,
		"settings-not-in-scope": "skip",
		".credentials.json":     "skip", "skills/work/.env.local": "skip",
		"skills/work/.credentials.json": "skip", "skills/work/auth.json": "skip",
		"skills/work/.git/config": "skip",
	} {
		p := filepath.Join(h, ".claude", filepath.FromSlash(k))
		if e = os.MkdirAll(filepath.Dir(p), 0700); e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(p, []byte(v), 0600); e != nil {
			t.Fatal(e)
		}
	}
	return h, []byte("a strong test password")
}
func TestBackupRoundTrip(t *testing.T) {
	home, pass := backupFixture(t)
	out, e := vaultPreview(home)
	if e != nil || !strings.Contains(out, "5 个文件") || strings.Contains(out, home) {
		t.Fatal(out, e)
	}
	root := filepath.Join(home, backupFolder)
	if _, e = os.Stat(root); !os.IsNotExist(e) {
		t.Fatal("preview wrote directory")
	}
	name, e := vaultSave(home, pass)
	if e != nil {
		t.Fatal(e)
	}
	list, e := vaultList(home)
	if e != nil || len(list) != 1 || list[0] != name {
		t.Fatal(list, e)
	}
	snapshot, e := os.ReadFile(filepath.Join(root, name))
	if e != nil {
		t.Fatal(e)
	}
	if bytes.Contains(snapshot, []byte("private sample")) || bytes.Contains(snapshot, []byte("session.jsonl")) {
		t.Fatal("plaintext leaked")
	}
	if e = vaultVerify(home, name, pass); e != nil {
		t.Fatal(e)
	}
	if _, e = vaultRestore(home, name, []byte("another password")); !errors.Is(e, backupAuth) {
		t.Fatal("wrong password", e)
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 1 {
		t.Fatal("bad password wrote output")
	}
	original := filepath.Join(home, ".claude", "CLAUDE.md")
	if e = os.WriteFile(original, []byte("newer source"), 0600); e != nil {
		t.Fatal(e)
	}
	restored, e := vaultRestore(home, name, pass)
	if e != nil {
		t.Fatal(e)
	}
	if filepath.Dir(restored) != root {
		t.Fatal("wrong root")
	}
	if b, _ := os.ReadFile(original); string(b) != "newer source" {
		t.Fatal("source overwritten")
	}
	if b, _ := os.ReadFile(filepath.Join(restored, "CLAUDE.md")); string(b) != "private sample instructions" {
		t.Fatal("incorrect restore")
	}
	for _, n := range []string{"settings.json", ".credentials.json", "skills/work/.env.local", "skills/work/.credentials.json", "skills/work/auth.json", "skills/work/.git/config"} {
		if _, e = os.Stat(filepath.Join(restored, n)); !os.IsNotExist(e) {
			t.Fatal("included excluded item")
		}
	}
	for _, altered := range [][]byte{snapshot[:len(snapshot)-1], append(bytes.Clone(snapshot), 0), bytes.Clone(snapshot)} {
		if len(altered) == len(snapshot) {
			altered[len(altered)/2] ^= 1
		}
		if e = os.WriteFile(filepath.Join(root, name), altered, 0600); e != nil {
			t.Fatal(e)
		}
		if e = vaultVerify(home, name, pass); e == nil {
			t.Fatal("invalid accepted")
		}
	}
}
func TestBackupPaths(t *testing.T) {
	for _, p := range []string{"", "/etc", "../x", "skills/../x", "skills/./x", "hooks/a:b", "hooks/CON.txt", "hooks/a\\b", "hooks/aux", "history.jsonl/a", "settings.json/x", "tokens", "hooks/x. ", "hooks/foo/.env", "skills/work/.claude.json", "skills/work/pass.key", "skills/work/.credentials.json"} {
		if backupAllowed(p) {
			t.Fatal("forbidden path accepted", p)
		}
	}
	for _, p := range []string{"skills/a/SKILL.md", "projects/-Users-abc/xx.jsonl", "CLAUDE.md", "settings.json", "settings.local.json", "history.jsonl", "hooks/空.txt"} {
		if !backupAllowed(p) {
			t.Fatal("valid path rejected", p)
		}
	}
}
func TestBackupHardLink(t *testing.T) {
	h, _ := backupFixture(t)
	if e := os.Link(filepath.Join(h, ".claude", ".credentials.json"), filepath.Join(h, ".claude", "skills", "other")); e != nil {
		t.Skip("hard links unavailable")
	}
	if _, e := vaultPreview(h); e == nil {
		t.Fatal("hard link accepted")
	}
}
func TestBackupSymlink(t *testing.T) {
	h, _ := backupFixture(t)
	if e := os.Symlink(h, filepath.Join(h, ".claude", "skills", "other")); e != nil {
		t.Skip("symbolic links unavailable")
	}
	if _, e := vaultPreview(h); e == nil {
		t.Fatal("symlink accepted")
	}
}
func TestBackupEmptyAndInvalidInput(t *testing.T) {
	h := t.TempDir()
	if _, e := vaultPreview(h); !errors.Is(e, backupEmpty) {
		t.Fatal(e)
	}
	if e := vaultVerify(h, "../x.haven", []byte("unused")); e == nil {
		t.Fatal("unsafe file selection")
	}
	home, _ := backupFixture(t)
	if _, e := vaultSave(home, []byte("tiny")); e == nil {
		t.Fatal("short password accepted")
	}
	items, e := os.ReadDir(filepath.Join(home, backupFolder))
	if e != nil || len(items) != 0 {
		t.Fatal("partial files left")
	}
}
func TestBackupSettingsPolicy(t *testing.T) {
	for _, raw := range []string{
		`{"env":{"ANTHROPIC_AUTH_TOKEN":"not-secret"}}`,
		`{"env":{"KEY":"sample"},"env":{"MODE":"light"}}`,
		`{"url":"https://alice:secret@example.invalid"}`,
		`{"key":"fake"}`, `{"auth":"stub"}`, `{}{}`, `{"commands":[`,
	} {
		f, e := os.CreateTemp(t.TempDir(), "flat")
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.WriteString(raw); e != nil {
			t.Fatal(e)
		}
		if _, e = f.Seek(0, 0); e != nil {
			t.Fatal(e)
		}
		ok := backupConfigOK(f, int64(len(raw)))
		f.Close()
		if ok {
			t.Fatal("unsafe or malformed config accepted")
		}
	}
}

func TestBackupDestinationSymlink(t *testing.T) {
	h, pass := backupFixture(t)
	dir := t.TempDir()
	if e := os.Symlink(dir, filepath.Join(h, backupFolder)); e != nil {
		t.Skip("symlinks unavailable")
	}
	if _, e := vaultSave(h, pass); e == nil {
		t.Fatal("redirected destination accepted")
	}
	items, e := os.ReadDir(dir)
	if e != nil || len(items) != 0 {
		t.Fatal("wrote through destination link")
	}
}
