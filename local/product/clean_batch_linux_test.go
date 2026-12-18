package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These names are from the old on-disk format. The second operation happened
// after a clock rollback. Lexicographic order must never pick the first one.
func cacheRollbackFixture(t *testing.T) (home, first, second string) {
	t.Helper()
	home = t.TempDir()
	first = "20010102-120000.000000000-11111111111111111111"
	second = "20010101-120000.000000000-22222222222222222222"
	if e := os.MkdirAll(filepath.Join(home, ".claude", "cache"), 0700); e != nil {
		t.Fatal(e)
	}
	for i, id := range []string{first, second} {
		if e := os.MkdirAll(filepath.Join(home, cacheShelf, id), 0700); e != nil {
			t.Fatal(e)
		}
		if e := exclusive(filepath.Join(home, ".claude", "stats-cache.json"), []string{"first", "second"}[i]); e != nil {
			t.Fatal(e)
		}
		items, e := cacheInspect(home)
		if e != nil || len(items) != 1 {
			t.Fatal(e)
		}
		if _, e = cacheTransfer(home, id, items, false); e != nil {
			t.Fatal(e)
		}
	}
	return
}

func TestCacheClockRollbackRequiresExplicitSelection(t *testing.T) {
	home, first, second := cacheRollbackFixture(t)
	src := filepath.Join(home, ".claude", "stats-cache.json")
	if _, e := cacheUndoPreview(home); !errors.Is(e, errCacheMultiple) {
		t.Fatal(e)
	}
	if _, e := cacheUndo(home); !errors.Is(e, errCacheMultiple) {
		t.Fatal(e)
	}
	for _, choice := range []string{"", "0", "3", "-1", "CONFIRM", first, "../" + second} {
		cacheUI(home, true, func(string) string { return choice })
		if _, e := os.Lstat(src); !errors.Is(e, os.ErrNotExist) {
			t.Fatal("cancelled selection restored a file", e)
		}
	}
	for _, tc := range []struct{ choice, id string }{{"1", second}, {"2", first}} {
		got, e := cacheChoose(home, func(string) string { return tc.choice })
		if e != nil || got != tc.id {
			t.Fatal("explicit selection ignored", e)
		}
	}
	steps := 0
	cacheUI(home, true, func(prompt string) string {
		steps++
		if steps == 1 && strings.Contains(prompt, "编号") {
			return "1"
		}
		return "CONFIRM"
	})
	if steps != 2 || !checkContents(src, "second") {
		t.Fatal("wrong batch restored")
	}
	if _, e := cacheUndo(home); !errors.Is(e, errCacheConflict) {
		t.Fatal("existing target not protected", e)
	}
}

func TestCacheSelectionPinnedDuringConfirmation(t *testing.T) {
	home, first, second := cacheRollbackFixture(t)
	src := filepath.Join(home, ".claude", "stats-cache.json")
	steps := 0
	cacheUI(home, true, func(string) string {
		steps++
		if steps == 1 {
			return "1"
		}
		// The selected batch disappeared. Never substitute another one.
		if e := os.Rename(filepath.Join(home, cacheShelf, second), filepath.Join(home, cacheShelf, "gone")); e != nil {
			t.Fatal(e)
		}
		return "CONFIRM"
	})
	if _, e := os.Lstat(src); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("substituted another batch", e)
	}
	id, _, e := cacheLatest(home)
	if e != nil || id != first || steps != 2 {
		t.Fatal("unselected batch changed", e)
	}
	for _, bad := range []string{"", first + "/.", "../" + first, first + "\x00"} {
		if _, _, e = cacheReadBatch(home, bad); !errors.Is(e, errCacheUnsafe) {
			t.Fatal("bad batch ID accepted", e)
		}
	}
}

func TestCacheTargetAppearsAfterSelection(t *testing.T) {
	home, _, _ := cacheRollbackFixture(t)
	src := filepath.Join(home, ".claude", "stats-cache.json")
	steps := 0
	cacheUI(home, true, func(string) string {
		steps++
		if steps == 1 {
			return "1"
		}
		if e := exclusive(src, "regenerated"); e != nil {
			t.Fatal(e)
		}
		return "CONFIRM"
	})
	if steps != 2 || !checkContents(src, "regenerated") {
		t.Fatal("new target was replaced")
	}
	if _, e := cacheUndo(home); !errors.Is(e, errCacheMultiple) {
		t.Fatal("batch was changed", e)
	}
}
