package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// All files are synthetic. Pick the last batch lexicographically so the test
// catches truncated lists and accidental restore of the first batch.
func TestCacheRestoreScale(t *testing.T) {
	for _, count := range []int{1, 100, 1000} {
		t.Run(strconv.Itoa(count), func(t *testing.T) {
			home := t.TempDir()
			if err := os.Mkdir(filepath.Join(home, ".claude"), 0700); err != nil {
				t.Fatal(err)
			}
			var lastID, want string
			for i := 1; i <= count; i++ {
				lastID = fmt.Sprintf("20261220-120000.000000000-%020x", i)
				want = fmt.Sprintf("synthetic %d", i)
				dir := filepath.Join(home, cacheShelf, lastID)
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				name := fmt.Sprintf("stats-cache.json-%x", sha256.Sum256([]byte(want)))
				if err := exclusive(filepath.Join(dir, name), want); err != nil {
					t.Fatal(err)
				}
			}
			start := time.Now()
			id, err := cacheChoose(home, nil)
			if count == 1 && (err != nil || id != lastID) || count > 1 && (!errors.Is(err, errCacheMultiple) || id != "") {
				t.Fatalf("automatic selection %q, %v", id, err)
			}
			auto := time.Since(start)
			start = time.Now()
			prompts := 0
			cacheUI(home, true, func(prompt string) string {
				prompts++
				if count > 1 && prompts == 1 {
					return strconv.Itoa(count)
				}
				return "CONFIRM"
			})
			restore := time.Since(start)
			if !checkContents(filepath.Join(home, ".claude", "stats-cache.json"), want) {
				t.Fatal("did not recover the selected batch")
			}
			if count == 1 && prompts != 1 || count > 1 && prompts != 2 {
				t.Fatalf("unexpected prompt count %d", prompts)
			}
			t.Logf("batches=%d automatic=%v restore=%v", count, auto, restore)
		})
	}
}

type cacheBrokenOutput struct{}

func (cacheBrokenOutput) Write([]byte) (int, error) {
	return 0, errors.New("synthetic terminal error")
}

func TestCacheIncompleteListCancelsSelection(t *testing.T) {
	home, _, _ := cacheRollbackFixture(t)
	selected, err := cacheChooseTo(home, func(string) string {
		t.Fatal("asked for a choice without displaying all batches")
		return "1"
	}, cacheBrokenOutput{})
	if selected != "" || err == nil {
		t.Fatalf("selected=%q error=%v", selected, err)
	}
}

func TestCacheSelectionStillChecksLaterPermissions(t *testing.T) {
	home, _, _ := cacheRollbackFixture(t)
	dir := filepath.Join(home, cacheShelf, "20261220-120000.000000000-99999999999999999999")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	selected, err := cacheChoose(home, func(string) string {
		t.Fatal("offered a choice despite a later unsafe directory")
		return "1"
	})
	if selected != "" || !errors.Is(err, errCacheUnsafe) {
		t.Fatalf("selected=%q error=%v", selected, err)
	}
}
