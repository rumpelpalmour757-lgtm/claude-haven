package diagnostics

// Regression tests for logs that another program holds. They stand in for the
// real hold through the store's file seams, so they run on every platform;
// r3_held_logs_test.go (copied from test/r3-startup-logs 1340e08) repeats the
// main cases with a real second process (Windows), chflags (macOS) or
// chattr (Linux, privileged).

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type holdKind int

const (
	// holdShared is a Windows handle without FILE_SHARE_DELETE: the file
	// cannot be renamed or deleted, but it can still be opened and appended.
	holdShared holdKind = iota
	// holdLocked is a macOS uchg or Linux immutable file: nothing but
	// reading works, and the store's open also fails because it cannot
	// restrict the file's permissions.
	holdLocked
)

func (k holdKind) String() string {
	if k == holdShared {
		return "shared"
	}
	return "locked"
}

var errHeldByAnother = errors.New("the process cannot access the file because it is being used by another process")

type fakeHolds struct {
	mu    sync.Mutex
	paths map[string]holdKind
}

func (h *fakeHolds) held(path string) (holdKind, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	kind, ok := h.paths[filepath.Clean(path)]
	return kind, ok
}

// simulateHold makes the store's rename, remove and open of path fail the
// way they do while another program holds it. release ends the hold.
func simulateHold(t *testing.T, path string, kind holdKind) (release func()) {
	t.Helper()
	holds := installFakeHolds(t)
	holds.mu.Lock()
	holds.paths[filepath.Clean(path)] = kind
	holds.mu.Unlock()
	return func() {
		holds.mu.Lock()
		delete(holds.paths, filepath.Clean(path))
		holds.mu.Unlock()
	}
}

var activeFakeHolds *fakeHolds

func installFakeHolds(t *testing.T) *fakeHolds {
	t.Helper()
	if activeFakeHolds != nil {
		return activeFakeHolds
	}
	holds := &fakeHolds{paths: map[string]holdKind{}}
	activeFakeHolds = holds
	prevRename, prevRemove, prevOpen := renameLog, removeLog, openLog
	renameLog = func(oldpath, newpath string) error {
		if _, ok := holds.held(oldpath); ok {
			return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: errHeldByAnother}
		}
		return prevRename(oldpath, newpath)
	}
	removeLog = func(path string) error {
		if _, ok := holds.held(path); ok {
			return &os.PathError{Op: "remove", Path: path, Err: errHeldByAnother}
		}
		return prevRemove(path)
	}
	openLog = func(path string, flags int) (*os.File, error) {
		if kind, ok := holds.held(path); ok && kind == holdLocked {
			return nil, &os.PathError{Op: "chmod", Path: path, Err: os.ErrPermission}
		}
		return prevOpen(path, flags)
	}
	t.Cleanup(func() {
		renameLog, removeLog, openLog = prevRename, prevRemove, prevOpen
		activeFakeHolds = nil
	})
	return holds
}

// infoFields reads Info as the settings page receives it.
func infoFields(t *testing.T, s *Store) map[string]any {
	t.Helper()
	info, err := s.Info()
	if err != nil {
		t.Fatalf("the diagnostics summary failed: %v", err)
	}
	b, err := json.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(b, &fields); err != nil {
		t.Fatal(err)
	}
	return fields
}

func storeBytes(t *testing.T, s *Store) (total int64, largest int64) {
	t.Helper()
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if !owned(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		total += info.Size()
		largest = max(largest, info.Size())
	}
	return total, largest
}

func activeMessages(t *testing.T, s *Store) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(s.dir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var messages []string
	for _, line := range bytes.Split(bytes.TrimSpace(b), []byte("\n")) {
		var event Event
		if json.Unmarshal(line, &event) == nil {
			messages = append(messages, event.Message)
		}
	}
	return messages
}

// R3-LOG-1: yesterday's active log cannot be rotated while it is held. Every
// record written meanwhile was lost and the summary showed nothing wrong.
func TestHeldActiveLogFromYesterdayKeepsRecording(t *testing.T) {
	for _, kind := range []holdKind{holdShared, holdLocked} {
		t.Run(kind.String(), func(t *testing.T) {
			s := New(t.TempDir())
			today := time.Now().UTC().Truncate(24 * time.Hour).Add(time.Hour)
			yesterday := today.Add(-3 * time.Hour)
			now := yesterday
			s.now = func() time.Time { return now }
			if err := s.Record("info", "test", "before-midnight"); err != nil {
				t.Fatal(err)
			}
			active := filepath.Join(s.dir, "events.jsonl")
			if err := os.Chtimes(active, yesterday, yesterday); err != nil {
				t.Fatal(err)
			}
			release := simulateHold(t, active, kind)
			now = today
			for i := 0; i < 5; i++ {
				if err := s.Record("info", "test", fmt.Sprintf("while-held-%d", i)); err != nil {
					t.Fatalf("record %d while the log was held: %v", i, err)
				}
				now = now.Add(time.Second)
			}
			fields := infoFields(t, s)
			if fields["log_degraded"] != true || fields["log_problem"] == nil || fields["log_problem"] == "" {
				t.Fatalf("the summary does not report that the active log could not be rotated: %v", fields)
			}
			var bundle bytes.Buffer
			if err := s.Export(&bundle, "test", nil, "offline"); err != nil {
				t.Fatalf("the export failed while the log was held: %v", err)
			}

			release()
			if err := s.Record("info", "test", "after-release"); err != nil {
				t.Fatalf("recording did not recover after release: %v", err)
			}
			events, err := s.EventsSince(yesterday.Add(-time.Hour), "test")
			if err != nil {
				t.Fatal(err)
			}
			seen := map[string]bool{}
			for _, event := range events {
				seen[event.Message] = true
			}
			for _, want := range []string{"before-midnight", "while-held-0", "while-held-4", "after-release"} {
				if !seen[want] {
					t.Errorf("record %q is missing: %+v", want, events)
				}
			}
			if got := activeMessages(t, s); len(got) != 1 || got[0] != "after-release" {
				t.Errorf("after release the active log holds %v, want only the new record", got)
			}
			if fields := infoFields(t, s); fields["log_degraded"] != false {
				t.Errorf("the summary still reports a problem after recovery: %v", fields)
			}
			if total, _ := storeBytes(t, s); total > s.maxBytes {
				t.Errorf("logs grew to %d bytes, past the %d budget", total, s.maxBytes)
			}
		})
	}
}

// R3-LOG-1: a full active log that cannot be rotated must not stop recording,
// must not grow past its file size, and the store must stay within its
// budget however long the hold lasts.
func TestHeldFullActiveLogStaysWithinItsBudget(t *testing.T) {
	for _, kind := range []holdKind{holdShared, holdLocked} {
		t.Run(kind.String(), func(t *testing.T) {
			s := New(t.TempDir())
			s.fileBytes = 1200
			s.maxBytes = 6000
			now := time.Now().UTC()
			s.now = func() time.Time { return now }
			active := filepath.Join(s.dir, "events.jsonl")
			for i := 0; ; i++ {
				if err := s.Record("info", "test", fmt.Sprintf("fill-%02d", i)); err != nil {
					t.Fatal(err)
				}
				st, err := os.Stat(active)
				if err != nil {
					t.Fatal(err)
				}
				if st.Size() > s.fileBytes-150 {
					break
				}
			}
			release := simulateHold(t, active, kind)
			const records = 120
			for i := 0; i < records; i++ {
				if err := s.Record("info", "test", fmt.Sprintf("while-held-%03d-%s", i, strings.Repeat("y", 40))); err != nil {
					t.Fatalf("record %d while the full log was held: %v", i, err)
				}
				total, largest := storeBytes(t, s)
				if total > s.maxBytes || largest > s.fileBytes {
					t.Fatalf("after record %d the logs take %d bytes (budget %d), largest file %d (limit %d)", i, total, s.maxBytes, largest, s.fileBytes)
				}
				now = now.Add(time.Second)
			}
			if _, err := os.Stat(active); err != nil {
				t.Fatalf("the held active log was removed: %v", err)
			}
			events, err := s.EventsSince(now.Add(-time.Hour), "test")
			if err != nil {
				t.Fatal(err)
			}
			if len(events) == 0 || !strings.HasPrefix(events[len(events)-1].Message, fmt.Sprintf("while-held-%03d", records-1)) {
				t.Fatalf("the newest record is missing: %d events", len(events))
			}
			if fields := infoFields(t, s); fields["log_degraded"] != true {
				t.Errorf("the summary does not report the held log: %v", fields)
			}
			release()
			if err := s.Record("info", "test", "after-release"); err != nil {
				t.Fatalf("recording did not recover after release: %v", err)
			}
			if got := activeMessages(t, s); len(got) != 1 || got[0] != "after-release" {
				t.Errorf("after release the active log holds %d records, want only the new one", len(got))
			}
			if fields := infoFields(t, s); fields["log_degraded"] != false {
				t.Errorf("the summary still reports a problem after recovery: %v", fields)
			}
		})
	}
}

// R3-LOG-1: on macOS and Linux a locked active log of today refuses appends.
func TestLockedActiveLogOfTodayKeepsRecording(t *testing.T) {
	s := New(t.TempDir())
	now := time.Now().UTC()
	s.now = func() time.Time { return now }
	if err := s.Record("info", "test", "seed"); err != nil {
		t.Fatal(err)
	}
	release := simulateHold(t, filepath.Join(s.dir, "events.jsonl"), holdLocked)
	now = now.Add(time.Second)
	if err := s.Record("info", "test", "while-held"); err != nil {
		t.Fatalf("a record failed while the active log was locked: %v", err)
	}
	release()
	now = now.Add(time.Second)
	if err := s.Record("info", "test", "after-release"); err != nil {
		t.Fatal(err)
	}
	events, err := s.EventsSince(now.Add(-time.Minute), "test")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, event := range events {
		got = append(got, event.Message)
	}
	if strings.Join(got, ",") != "seed,while-held,after-release" {
		t.Fatalf("events = %v", got)
	}
}

// R3-LOG-3: when held expired logs alone exceed the budget, removing the
// active log cannot make room. It was removed anyway (3197 -> 3100 bytes) and
// the store still could not write. Keep it, refuse the write and say why.
func TestHeldLogsOverBudgetKeepTheActiveLog(t *testing.T) {
	s := New(t.TempDir())
	s.maxBytes = 3000
	s.fileBytes = 600
	now := time.Now().UTC()
	s.now = func() time.Time { return now }
	if err := s.Record("info", "test", "seed"); err != nil {
		t.Fatal(err)
	}
	var releases []func()
	for i := 0; i < 2; i++ {
		path := expiredLog(t, s, fmt.Sprintf("events-%d-1.jsonl", i+1), 20*24*time.Hour, 1550)
		releases = append(releases, simulateHold(t, path, holdShared))
	}
	before, _ := storeBytes(t, s)
	err := s.Record("info", "test", "over-budget")
	if err == nil || !errors.Is(err, errOverBudget) {
		t.Fatalf("a write past the budget returned %v", err)
	}
	if got := activeMessages(t, s); len(got) != 1 || got[0] != "seed" {
		t.Fatalf("the active log was removed or changed to make room it could not make: %v", got)
	}
	if during, _ := storeBytes(t, s); during != before {
		t.Fatalf("the logs changed from %d to %d bytes", before, during)
	}
	fields := infoFields(t, s)
	if fields["log_degraded"] != true || !strings.Contains(fmt.Sprint(fields["log_problem"]), errOverBudget.Error()) {
		t.Fatalf("the summary does not report the full store: %v", fields)
	}
	if fields["bytes"] != float64(before) {
		t.Fatalf("the summary reports %v bytes, want %d", fields["bytes"], before)
	}
	for _, release := range releases {
		release()
	}
	if err := s.Record("info", "test", "after-release"); err != nil {
		t.Fatalf("recording did not recover after release: %v", err)
	}
	if got := activeMessages(t, s); strings.Join(got, ",") != "seed,after-release" {
		t.Fatalf("active log after release = %v", got)
	}
	if fields := infoFields(t, s); fields["log_degraded"] != false {
		t.Fatalf("the summary still reports a problem after recovery: %v", fields)
	}
}

// R3-LOG-4: one log the export cannot open (macOS or Linux locked file:
// "chmod ...: operation not permitted") failed the whole bundle.
func TestExportSkipsALogItCannotOpen(t *testing.T) {
	s := New(t.TempDir())
	now := time.Now().UTC()
	s.now = func() time.Time { return now }
	if err := s.Record("info", "test", "readable"); err != nil {
		t.Fatal(err)
	}
	recent := expiredLog(t, s, "events-5-1.jsonl", time.Hour, 0)
	simulateHold(t, recent, holdLocked)
	var bundle bytes.Buffer
	if err := s.Export(&bundle, "test", nil, "offline"); err != nil {
		t.Fatalf("one unreadable log failed the whole export: %v", err)
	}
	archive, err := zip.NewReader(bytes.NewReader(bundle.Bytes()), int64(bundle.Len()))
	if err != nil {
		t.Fatal(err)
	}
	entries := map[string]string{}
	for _, f := range archive.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		entries[f.Name] = string(b)
	}
	if !strings.Contains(entries["logs/events.jsonl"], "readable") {
		t.Fatalf("the readable log is missing from the export: %v", entries)
	}
	if _, ok := entries["logs/events-5-1.jsonl"]; ok {
		t.Fatal("the export has an entry for a log it could not open")
	}
	var manifest map[string]any
	if err := json.Unmarshal([]byte(entries["manifest.json"]), &manifest); err != nil {
		t.Fatal(err)
	}
	skipped, _ := json.Marshal(manifest["logs_not_included"])
	if !strings.Contains(string(skipped), "events-5-1.jsonl") {
		t.Fatalf("the manifest does not name the log that was left out: %s", entries["manifest.json"])
	}
	if strings.Contains(entries["manifest.json"], s.dir) {
		t.Fatalf("the manifest reveals the local log path: %s", entries["manifest.json"])
	}
}
