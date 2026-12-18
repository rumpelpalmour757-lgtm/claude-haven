package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNoSideEffectOnCancel(t *testing.T) {
	home := cacheFixture(t)
	input := func(string) string { return "no" }
	cacheUI(home, false, input)
	backupUI(home, "12", input)
	for _, n := range []string{backupFolder, cacheShelf} {
		if _, e := os.Lstat(filepath.Join(home, n)); !os.IsNotExist(e) {
			t.Fatal("unexpected write")
		}
	}
}
func TestContentChangedAfterPreview(t *testing.T) {
	home := cacheFixture(t)
	leaf := filepath.Join(home, ".claude", "stats-cache.json")
	cacheUI(home, false, func(string) string {
		raw, e := os.ReadFile(leaf)
		if e != nil {
			t.Fatal(e)
		}
		raw[0] = 'X'
		if e = os.WriteFile(leaf, raw, 0600); e != nil {
			t.Fatal(e)
		}
		return "CONFIRM"
	})
	if _, e := os.Lstat(filepath.Join(home, cacheShelf)); !os.IsNotExist(e) {
		t.Fatal("accepted changed file")
	}
}
func TestFinderMetadataDoesNotBreakUndo(t *testing.T) {
	home := cacheFixture(t)
	if _, e := cachePark(home); e != nil {
		t.Fatal(e)
	}
	batch, _, _ := cacheLatest(home)
	p := filepath.Join(home, cacheShelf, batch, ".DS_Store")
	if exclusive(p, "meta") != nil {
		t.Fatal("setup")
	}
	if _, e := cacheUndo(home); e != nil || !checkContents(p, "meta") {
		t.Fatal("Finder metadata", e)
	}
}
func TestSkipLinkedConfigRoot(t *testing.T) {
	h := t.TempDir()
	if !kitSafeConfig(h) {
		t.Fatal("invalid fixture")
	}
	if os.Symlink(t.TempDir(), filepath.Join(h, "Library")) != nil {
		t.Fatal("setup")
	}
	if kitSafeConfig(h) {
		t.Fatal("linked parent")
	}
}
func TestOfflineKitWithFakeHome(t *testing.T) {
	home := t.TempDir()
	python := kitPython(home)
	if python == "" {
		t.Skip("Python 3.10+ needed for this test")
	}
	if privateDir(filepath.Join(home, workspace), true) != nil || os.Mkdir(filepath.Join(home, ".claude"), 0700) != nil {
		t.Fatal("setup")
	}
	if exclusive(filepath.Join(home, ".claude.json"), "{\"mcpServers\":{\"never-show-name\":{}}}") != nil {
		t.Fatal("setup")
	}
	out, e := runKit(home, python, false)
	if e != nil || strings.Contains(out, "never-show-name") || strings.Count(out, "未实测") != 5 || strings.Count(out, "  [") != 16 {
		t.Fatal("invalid projection", e)
	}
	temps, _ := filepath.Glob(filepath.Join(home, ".Haven-Check-*"))
	if len(temps) != 0 {
		t.Fatal("scripts left behind")
	}
}
