package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestR3ParkDefersBatchUntilReviewed(t *testing.T) {
	home := ctxHome(t)
	old := r3MakeSyntheticBatches(t, home, 1)[0]
	path := ctxMake(t, home, ".claude/stats-cache.json", "reviewed")
	items, err := cacheInspect(home)
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := cacheLock(home)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	assertOnlyOriginal := func() {
		entries, err := os.ReadDir(filepath.Join(home, cacheShelf))
		if err != nil || len(entries) != 1 || entries[0].Name() != old {
			t.Errorf("unexpected shelf after review: %v, %v", entries, err)
		}
	}
	done := make(chan error, 1)
	go func() { _, e := parkReviewedIfIdle(home, items, r3Idle); done <- e }()
	select {
	case err := <-done:
		t.Fatalf("completed before unlock: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	assertOnlyOriginal()
	if err := os.WriteFile(path, []byte("changed after review"), 0600); err != nil {
		t.Fatal(err)
	}
	unlock()
	select {
	case err := <-done:
		if !errors.Is(err, errCacheChanged) || strings.Contains(err.Error(), "本次还原") {
			t.Fatalf("wrong operation or error: %v", err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("park did not return")
	}
	assertOnlyOriginal()
	if !checkContents(path, "changed after review") {
		t.Fatal("client edit was lost")
	}
}

func TestR3CacheChooserWaitsForWriterButUnlocksBeforePrompt(t *testing.T) {
	home := ctxHome(t)
	ids := r3MakeSyntheticBatches(t, home, 2)
	unlock, err := cacheLock(home)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		close(started)
		_, err := cacheChoose(home, nil)
		done <- err
	}()
	<-started
	select {
	case err := <-done:
		t.Fatalf("saw unfinished batch while writer held lock: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	unlock()
	if err := <-done; !errors.Is(err, errCacheMultiple) {
		t.Fatal(err)
	}
	id, err := cacheChooseTo(home, func(string) string {
		// Another process must be able to work during a user prompt.
		acquired := make(chan error, 1)
		go func() {
			release, e := cacheLock(home)
			if e == nil {
				release()
			}
			acquired <- e
		}()
		if e := <-acquired; e != nil {
			t.Fatal(e)
		}
		return "1"
	}, io.Discard)
	if err != nil || id != ids[0] {
		t.Fatalf("selected %q: %v", id, err)
	}
}

func TestR3ParkOnlyCleansOwnFailedBatch(t *testing.T) {
	for _, reason := range []string{"late-busy", "first-move", "second-move"} {
		t.Run(reason, func(t *testing.T) {
			home := ctxHome(t)
			old := r3MakeSyntheticBatches(t, home, 1)[0]
			first := ctxMake(t, home, ".claude/cache/changelog.md", "one")
			second := ctxMake(t, home, ".claude/stats-cache.json", "two")
			items, err := cacheInspect(home)
			if err != nil || len(items) != 2 {
				t.Fatalf("inspect %v, %v", items, err)
			}
			count := 0
			_, err = parkReviewedIfIdle(home, items, func() bool {
				count++
				if count == 1 {
					return true
				}
				if reason == "late-busy" {
					return false
				}
				path := first
				if reason == "second-move" {
					path = second
				}
				if err := os.WriteFile(path, []byte("new"), 0600); err != nil {
					t.Fatal(err)
				}
				return true
			})
			if count != 2 || err == nil || errors.Is(err, errCacheBusy) != (reason == "late-busy") {
				t.Fatalf("idle checks=%d, err=%v", count, err)
			}
			wantOne, wantTwo := "one", "two"
			if reason == "first-move" {
				wantOne = "new"
			}
			if reason == "second-move" {
				wantTwo = "new"
			}
			if !checkContents(first, wantOne) || !checkContents(second, wantTwo) {
				t.Fatal("conflicting file changed or rollback lost earlier item")
			}
			entries, err := os.ReadDir(filepath.Join(home, cacheShelf))
			if err != nil || len(entries) != 1 || entries[0].Name() != old {
				t.Fatalf("wrong batch cleanup: %v %v", entries, err)
			}
		})
	}
}
