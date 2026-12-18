//go:build linux && havenfixture

// Console smoke test only; not shipped as a platform adapter.
package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func platformInit()                                  {}
func platformOpenUsers() error                       { return errors.New("fixture") }
func platformDesktop() error                         { return errors.New("fixture") }
func platformCodePath(string) (string, error)        { return "", errors.New("fixture") }
func platformAccount() (string, string, bool, error) { return os.Getenv("HOME"), "fixture", true, nil }

func TestTerminalFlow(t *testing.T) {
	if os.Getenv("HAVEN_FIXTURE") != "dialog" {
		t.Skip("pseudo-terminal smoke tests only")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, k := range []string{"APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "CLAUDE_CONFIG_DIR", "CLAUDE_CODE_CONFIG_DIR", "CLAUDE_USER_DATA_DIR"} {
		t.Setenv(k, "")
	}
	if e := os.Mkdir(filepath.Join(home, ".claude"), 0700); e != nil {
		t.Fatal(e)
	}
	for _, n := range []string{"stats-cache.json", "history.jsonl", "CLAUDE.md"} {
		if e := exclusive(filepath.Join(home, ".claude", n), "SYNTHETIC_SECRET"); e != nil {
			t.Fatal(e)
		}
	}
	// Sibling profile with a deliberately unreadable synthetic sample.
	owner := filepath.Join(filepath.Dir(home), "FixtureOwner")
	if e := os.MkdirAll(filepath.Join(owner, vault), 0700); e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(owner, vault, sample)
	if exclusive(file, sampleText) != nil || os.Chmod(file, 0000) != nil {
		t.Fatal("sample")
	}
	main()
	for _, n := range []string{"stats-cache.json", "history.jsonl", "CLAUDE.md"} {
		if !checkContents(filepath.Join(home, ".claude", n), "SYNTHETIC_SECRET") {
			t.Fatal("changed fixture")
		}
	}
	m, _ := filepath.Glob(filepath.Join(home, workspace, "Haven-Check-*.html"))
	if len(m) != 1 {
		t.Fatal("expected one report")
	}
}

func localControlAccount(string) bool { return false }
