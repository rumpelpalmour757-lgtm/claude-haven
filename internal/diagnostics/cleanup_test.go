package diagnostics

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// expiredLog writes a rotated log whose only record, and modification time,
// lie age in the past.
func expiredLog(t *testing.T, s *Store, name string, age time.Duration, size int) string {
	t.Helper()
	at := s.now().Add(-age)
	record := fmt.Sprintf("{\"time\":%q,\"level\":\"info\",\"source\":\"test\",\"message\":%q,\"pid\":1}\n", at.Format(time.RFC3339Nano), name)
	if pad := size - len(record); pad > 0 {
		record = fmt.Sprintf("{\"time\":%q,\"level\":\"info\",\"source\":\"test\",\"message\":%q,\"pid\":1}\n", at.Format(time.RFC3339Nano), name+string(bytes.Repeat([]byte("x"), pad)))
	}
	path := filepath.Join(s.dir, name)
	writeRecord(t, path, []byte(record))
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
	return path
}

// An old log that cannot be deleted, because another program holds it open
// on Windows or it was locked in Finder on macOS, must not stop diagnostics.
// Every record, the settings summary and the export failed with it, and so
// did the controller, which cleans the logs before it starts.
func TestUndeletableExpiredLogDoesNotStopDiagnostics(t *testing.T) {
	s := New(t.TempDir())
	now := time.Now().UTC()
	s.now = func() time.Time { return now }
	if err := s.Record("info", "test", "seed"); err != nil {
		t.Fatal(err)
	}
	held := expiredLog(t, s, "events-1-1.jsonl", 20*24*time.Hour, 0)
	removable := expiredLog(t, s, "events-2-1.jsonl", 16*24*time.Hour, 0)
	holdUndeletable(t, held)

	if err := s.Record("error", "test", "after a failed cleanup"); err != nil {
		t.Fatalf("an undeletable old log stopped recording: %v", err)
	}
	if _, err := os.Stat(removable); !os.IsNotExist(err) {
		t.Fatalf("an expired log was kept because an older one could not be removed: %v", err)
	}
	events, err := s.EventsSince(now.Add(-time.Minute), "test")
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[1].Message != "after a failed cleanup" {
		t.Fatalf("recent events = %+v", events)
	}
	if _, err := s.Info(); err != nil {
		t.Fatalf("the diagnostics summary failed: %v", err)
	}
	var bundle bytes.Buffer
	if err := s.Export(&bundle, "test", nil, "offline"); err != nil {
		t.Fatalf("the diagnostic export failed: %v", err)
	}
	archive, err := zip.NewReader(bytes.NewReader(bundle.Bytes()), int64(bundle.Len()))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range archive.File {
		if f.Name == "logs/events-1-1.jsonl" {
			t.Fatal("the export included a log past its retention period")
		}
	}
	// The hourly sweep still reports the log it could not remove.
	if err := s.Clean(); err == nil {
		t.Fatal("cleanup hid a log it could not remove")
	}
	if _, err := os.Stat(held); err != nil {
		t.Fatal(err)
	}
}

// Skipping a file that cannot be removed must not let the logs outgrow
// their budget: when the rest cannot make room, nothing more is written.
func TestUndeletableLogStillBoundsTheStore(t *testing.T) {
	s := New(t.TempDir())
	s.maxBytes = 600
	s.fileBytes = 300
	now := time.Now().UTC()
	s.now = func() time.Time { return now }
	if err := s.Record("info", "test", "seed"); err != nil {
		t.Fatal(err)
	}
	held := expiredLog(t, s, "events-1-1.jsonl", 20*24*time.Hour, 590)
	holdUndeletable(t, held)
	if err := s.Record("error", "test", "over budget"); err == nil {
		t.Fatal("recorded past the log budget")
	}
	events, err := s.EventsSince(now.Add(-time.Minute), "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Message == "over budget" {
			t.Fatal("recorded past the log budget")
		}
	}
	info, err := s.Info()
	if err != nil {
		t.Fatalf("the diagnostics summary failed while held logs fill the budget: %v", err)
	}
	if info.Bytes > s.maxBytes {
		t.Fatalf("logs grew past their budget to %d bytes", info.Bytes)
	}
}
