package main

import (
	"errors"
	"golang.org/x/sys/unix"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func cacheRename(old int, leaf string, dst int, target string) error {
	return unix.Renameat2(old, leaf, dst, target, unix.RENAME_NOREPLACE)
}
func cacheClaudeIdle() bool { return true }

func cacheFixture(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	if e := os.MkdirAll(filepath.Join(home, ".claude", "cache"), 0700); e != nil {
		t.Fatal(e)
	}
	for _, n := range []string{"stats-cache.json", "cache/changelog.md", "cache/private.jsonl", "cache/.credentials.json", "cache/index", "history.jsonl", "CLAUDE.md", "usage.jsonl", "settings.json"} {
		if e := os.WriteFile(filepath.Join(home, ".claude", n), []byte("keep-private-"+n), 0600); e != nil {
			t.Fatal(e)
		}
	}
	return home
}
func TestCacheRoundtrip(t *testing.T) {
	home := cacheFixture(t)
	summary, e := cachePreview(home)
	if e != nil || strings.Contains(summary, "keep-private") || strings.Contains(summary, home) {
		t.Fatal(summary, e)
	}
	if _, e = os.Lstat(filepath.Join(home, cacheShelf)); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("preview wrote data")
	}
	if _, e = cachePark(home); e != nil {
		t.Fatal(e)
	}
	if _, e = cachePreview(home); !errors.Is(e, errCacheEmpty) {
		t.Fatal(e)
	}
	for _, name := range []string{"cache/private.jsonl", "cache/.credentials.json", "cache/index", "history.jsonl", "CLAUDE.md", "usage.jsonl", "settings.json"} {
		if !checkContents(filepath.Join(home, ".claude", name), "keep-private-"+name) {
			t.Fatal("unexpected change", name)
		}
	}
	if _, e = cacheUndoPreview(home); e != nil {
		t.Fatal(e)
	}
	if _, e = cacheUndo(home); e != nil {
		t.Fatal(e)
	}
	for _, name := range cacheLabels {
		if !checkContents(filepath.Join(home, ".claude", name), "keep-private-"+name) {
			t.Fatal("not reverted")
		}
	}
	if _, e = cacheUndo(home); !errors.Is(e, errCacheNone) {
		t.Fatal(e)
	}
}
func TestCacheConflicts(t *testing.T) {
	home := cacheFixture(t)
	if _, e := cachePark(home); e != nil {
		t.Fatal(e)
	}
	if e := exclusive(filepath.Join(home, ".claude", "stats-cache.json"), "regenerated"); e != nil {
		t.Fatal(e)
	}
	if _, e := cacheUndo(home); !errors.Is(e, errCacheConflict) {
		t.Fatal(e)
	}
	if !checkContents(filepath.Join(home, ".claude", "stats-cache.json"), "regenerated") {
		t.Fatal("overwrite")
	}
	if _, e := os.Lstat(filepath.Join(home, ".claude", "cache", "changelog.md")); !errors.Is(e, fs.ErrNotExist) {
		t.Fatal("partial move")
	}
	if _, e := cachePark(home); e != nil {
		t.Fatal(e)
	}
	if _, e := cacheUndo(home); !errors.Is(e, errCacheMultiple) {
		t.Fatal("ambiguous default undo", e)
	}
	entries, e := os.ReadDir(filepath.Join(home, cacheShelf))
	if e != nil || len(entries) != 2 {
		t.Fatal("missing test batches", e)
	}
	for _, entry := range entries {
		id, items, e := cacheReadBatch(home, entry.Name())
		if e != nil {
			t.Fatal(e)
		}
		if len(items) == 1 {
			if _, e := cacheTransfer(home, id, items, true); e != nil {
				t.Fatal(e)
			}
			break
		}
	}
	if !checkContents(filepath.Join(home, ".claude", "stats-cache.json"), "regenerated") {
		t.Fatal("selected batch not restored")
	}
	if _, e := cacheUndo(home); !errors.Is(e, errCacheConflict) {
		t.Fatal("second batch overwrote restored file", e)
	}
}
func TestCacheRejectsTamperedFiles(t *testing.T) {
	home := cacheFixture(t)
	if _, e := cachePark(home); e != nil {
		t.Fatal(e)
	}
	id, items, e := cacheLatest(home)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(home, cacheShelf, id, items[0].parked()), []byte("tampered"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = cacheUndo(home); e == nil {
		t.Fatal("tampered batch restored")
	}
}
func TestCacheRefusesLinks(t *testing.T) {
	for _, caseName := range []string{"file", "folder", "root", "shelf", "hard"} {
		t.Run(caseName, func(t *testing.T) {
			home := cacheFixture(t)
			leaf := filepath.Join(home, ".claude", "stats-cache.json")
			switch caseName {
			case "hard":
				if e := os.Link(leaf, filepath.Join(home, "other")); e != nil {
					t.Fatal(e)
				}
			case "shelf":
				if e := os.Symlink(t.TempDir(), filepath.Join(home, cacheShelf)); e != nil {
					t.Fatal(e)
				}
			default:
				if caseName == "folder" {
					leaf = filepath.Join(home, ".claude", "cache")
				}
				if caseName == "root" {
					leaf = filepath.Join(home, ".claude")
				}
				if e := os.Rename(leaf, leaf+".hidden"); e != nil {
					t.Fatal(e)
				}
				if e := os.Symlink(leaf+".hidden", leaf); e != nil {
					t.Fatal(e)
				}
			}
			if _, e := cachePark(home); e == nil {
				t.Fatal("link accepted")
			}
		})
	}
}
func TestCacheRollbackRace(t *testing.T) {
	home := cacheFixture(t)
	items, e := cacheInspect(home)
	if e != nil {
		t.Fatal(e)
	}
	id := "20261216-123456.000000000-12345678901234567890"
	dir := filepath.Join(home, cacheShelf, id)
	if e = os.MkdirAll(dir, 0700); e != nil {
		t.Fatal(e)
	}
	dest := filepath.Join(dir, items[1].parked())
	if e = exclusive(dest, "collision"); e != nil {
		t.Fatal(e)
	}
	if _, e = cacheTransfer(home, id, items, false); e == nil {
		t.Fatal("overwritten")
	}
	if !checkContents(dest, "collision") {
		t.Fatal("collision changed")
	}
	for _, it := range items {
		if !checkContents(filepath.Join(home, it.original()), "keep-private-"+it.label) {
			t.Fatal("rollback failed")
		}
	}
}

func TestCacheRejectsExtraContentAndLargeFiles(t *testing.T) {
	home := cacheFixture(t)
	if _, e := cachePark(home); e != nil {
		t.Fatal(e)
	}
	id, items, e := cacheLatest(home)
	if e != nil {
		t.Fatal(e)
	}
	dir := filepath.Join(home, cacheShelf, id)
	if e = os.Rename(filepath.Join(dir, items[0].parked()), filepath.Join(dir, "private.jsonl")); e != nil {
		t.Fatal(e)
	}
	if _, e = cacheUndo(home); !errors.Is(e, errCacheUnsafe) {
		t.Fatal("unrelated batch entry accepted")
	}
	home = cacheFixture(t)
	if e = os.Truncate(filepath.Join(home, ".claude", "stats-cache.json"), cacheLimit+1); e != nil {
		t.Fatal(e)
	}
	if _, e = cachePark(home); !errors.Is(e, errCacheUnsafe) {
		t.Fatal("oversize accepted")
	}
}
