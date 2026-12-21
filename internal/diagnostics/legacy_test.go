package diagnostics

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/durable"
)

func TestLegacyFailureKeepsSourceForRestart(t *testing.T) {
	for _, name := range []string{"control.log", "proxy/runtime.log", "proxy/validation.log", "state/setup.log"} {
		for _, newline := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/newline=%t", name, newline), func(t *testing.T) {
				profile := t.TempDir()
				source := filepath.Join(profile, name)
				if err := os.MkdirAll(filepath.Dir(source), 0700); err != nil {
					t.Fatal(err)
				}
				data := []byte("legacy setup finished")
				if newline {
					data = append(data, '\n')
				}
				writeRecord(t, source, data)
				store := New(profile)
				if err := store.Clean(); err != nil {
					t.Fatal(err)
				}
				target := filepath.Join(store.dir, "events.jsonl")
				if err := os.Mkdir(target, 0700); err != nil {
					t.Fatal(err)
				}
				if err := store.ImportLegacy(profile); err == nil {
					t.Error("import hid blocked log destination")
				}
				if got, err := os.ReadFile(source); err != nil || !bytes.Equal(got, data) {
					t.Fatalf("import discarded the only copy: %q, %v", got, err)
				}
				if err := os.Remove(target); err != nil {
					t.Fatal(err)
				}
				for range 2 {
					if err := New(profile).ImportLegacy(profile); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := os.Lstat(source); !os.IsNotExist(err) {
					t.Fatalf("import did not consume source: %v", err)
				}
				got := readEvents(t, store)
				if len(got) != 1 || got[0].Source != "legacy" || got[0].Level != "warn" || got[0].Message != "legacy setup finished" {
					t.Fatalf("restart stored %+v", got)
				}
			})
		}
	}
}

func TestLegacyRetryAfterLateSyncFailure(t *testing.T) {
	profile := t.TempDir()
	source := filepath.Join(profile, "control.log")
	var data strings.Builder
	for i := range 320 {
		fmt.Fprintf(&data, "line %d\n", i)
	}
	writeRecord(t, source, []byte(data.String()))
	store := New(profile)
	store.fileBytes = 8192
	store.maxBytes = 44 << 10
	if err := store.Record("info", "service", "already present"); err != nil {
		t.Fatal(err)
	}

	before := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(store.dir, "events.jsonl"), before, before); err != nil {
		t.Fatal(err)
	}
	// Fail after more than one segment was written, then reopen the store.
	// The complete migration fits, but reserving both a previous attempt
	// and a full retry would evict the unrelated service record.
	syncDir := durable.SyncDir
	t.Cleanup(func() { durable.SyncDir = syncDir })
	injected := errors.New("log directory sync failed")
	calls := 0
	durable.SyncDir = func(dir string) error {
		if filepath.Clean(dir) == store.dir {
			calls++
			if calls == 2 {
				return injected
			}
		}
		return syncDir(dir)
	}
	err := store.ImportLegacy(profile)
	durable.SyncDir = syncDir
	if !errors.Is(err, injected) {
		t.Fatalf("expected failed sync, got %v (%d syncs)", err, calls)
	}
	if b, err := os.ReadFile(source); err != nil || string(b) != data.String() {
		t.Fatalf("failed migration changed old log: %v", err)
	}
	store = New(profile)
	store.fileBytes = 8192
	store.maxBytes = 44 << 10
	if err := store.ImportLegacy(profile); err != nil {
		t.Fatal(err)
	}
	events, err := store.EventsSince(time.Time{}, "legacy")
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, event := range events {
		counts[event.Message]++
	}
	if len(events) != 320 {
		t.Fatalf("got %d migrated records, want 320", len(events))
	}
	for i := range 320 {
		if counts[fmt.Sprintf("line %d", i)] != 1 {
			t.Fatalf("lost or duplicated line %d", i)
		}
	}
	if old, err := store.EventsSince(time.Time{}, "service"); err != nil || len(old) != 1 || old[0].Message != "already present" {
		t.Fatalf("existing log changed: %+v, %v", old, err)
	}
}

func TestLegacySharedTimestampAndRetention(t *testing.T) {
	profile := t.TempDir()
	now := time.Now().UTC()
	stamp := now.Add(-7 * 24 * time.Hour)
	store := New(profile)
	store.now = func() time.Time { return now }
	for i, name := range []string{"control.log", "proxy/runtime.log", "proxy/validation.log", "state/setup.log"} {
		source := filepath.Join(profile, name)
		if err := os.MkdirAll(filepath.Dir(source), 0700); err != nil {
			t.Fatal(err)
		}
		writeRecord(t, source, []byte(fmt.Sprintf("source %d", i)))
		if err := os.Chtimes(source, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.ImportLegacy(profile); err != nil {
		t.Fatal(err)
	}
	if events := readEvents(t, store); len(events) != 4 {
		t.Fatalf("same timestamp merged sources: %+v", events)
	}
	if err := store.Record("info", "service", "started"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(8 * 24 * time.Hour)
	if err := store.Clean(); err != nil {
		t.Fatal(err)
	}
	if events := readEvents(t, store); len(events) != 1 || events[0].Source != "service" {
		t.Fatalf("incorrect migration retention: %+v", events)
	}
}
