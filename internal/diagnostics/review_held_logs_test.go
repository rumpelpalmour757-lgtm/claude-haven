package diagnostics

// Regression tests for the independent review of the R3 log fixes. The first
// two scenarios come from the reviewer's in-package probe; they stand in for
// another program's hold through the store's file seams (simulation).

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// allMessages reads every record of every log file, in file order.
func allMessages(t *testing.T, s *Store) map[string][]string {
	t.Helper()
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]string{}
	for _, entry := range entries {
		if !owned(entry.Name()) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(s.dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		var messages []string
		for _, line := range bytes.Split(bytes.TrimSpace(b), []byte("\n")) {
			var event Event
			if json.Unmarshal(line, &event) == nil {
				messages = append(messages, event.Message)
			} else if len(line) > 0 {
				messages = append(messages, "<unreadable>")
			}
		}
		files[entry.Name()] = messages
	}
	return files
}

func countMessage(files map[string][]string, message string) int {
	n := 0
	for _, messages := range files {
		for _, m := range messages {
			if m == message {
				n++
			}
		}
	}
	return n
}

// A record must never go to an active log that cleanup removed while the
// write had it open: the record and every earlier one in that log were lost
// while Record returned nil.
func TestWriteNeverRemovesTheActiveLogItAppendsTo(t *testing.T) {
	s := New(t.TempDir())
	s.maxBytes = 1000
	s.fileBytes = 600
	now := time.Now().UTC()
	s.now = func() time.Time { return now }
	for i := 0; i < 4; i++ {
		if err := s.Record("info", "test", "seed"); err != nil {
			t.Fatal(err)
		}
	}
	held := expiredLog(t, s, "events-1-1.jsonl", 20*24*time.Hour, 540)
	defer simulateHold(t, held, holdShared)()
	err := s.Record("info", "test", "must-not-vanish")
	files := allMessages(t, s)
	if got := countMessage(files, "seed"); got != 4 {
		t.Fatalf("Record returned %v and %d of 4 earlier records are left: %v", err, got, files)
	}
	if err == nil && countMessage(files, "must-not-vanish") != 1 {
		t.Fatalf("Record returned nil but the record is in no log: %v", files)
	}
	if err != nil && !errors.Is(err, errOverBudget) {
		t.Fatalf("Record returned %v, want a full-store error", err)
	}
}

// R3-LOG-3 with a held log that is still within its retention: removing it
// fails, so removing the active log as well cannot make room. The active log
// was removed and the write still refused.
func TestHeldRecentLogOverBudgetKeepsTheActiveLog(t *testing.T) {
	s := New(t.TempDir())
	s.maxBytes = 1000
	s.fileBytes = 600
	now := time.Now().UTC()
	s.now = func() time.Time { return now }
	if err := s.Record("info", "test", "seed"); err != nil {
		t.Fatal(err)
	}
	held := expiredLog(t, s, "events-5-1.jsonl", 24*time.Hour, 950)
	release := simulateHold(t, held, holdShared)
	err := s.Record("info", "test", "over")
	if !errors.Is(err, errOverBudget) {
		t.Fatalf("a write past the budget returned %v", err)
	}
	if got := activeMessages(t, s); strings.Join(got, ",") != "seed" {
		t.Fatalf("the active log was removed or changed although that could not make room: %v", got)
	}
	release()
	if err := s.Record("info", "test", "after-release"); err != nil {
		t.Fatalf("recording did not recover after release: %v", err)
	}
	if got := activeMessages(t, s); strings.Join(got, ",") != "seed,after-release" {
		t.Fatalf("active log after release = %v", got)
	}
}

// When held logs leave the summary no way to stay within the budget but to
// remove the active log (TestUndeletableLogStillBoundsTheStore), it must say
// so instead of doing it silently.
func TestSummarySaysWhenItRemovedTheActiveLog(t *testing.T) {
	s := New(t.TempDir())
	s.maxBytes = 600
	s.fileBytes = 300
	now := time.Now().UTC()
	s.now = func() time.Time { return now }
	if err := s.Record("info", "test", "seed"); err != nil {
		t.Fatal(err)
	}
	held := expiredLog(t, s, "events-1-1.jsonl", 20*24*time.Hour, 590)
	defer simulateHold(t, held, holdShared)()
	if err := s.Record("error", "test", "over budget"); !errors.Is(err, errOverBudget) {
		t.Fatalf("a write past the budget returned %v", err)
	}
	if got := activeMessages(t, s); strings.Join(got, ",") != "seed" {
		t.Fatalf("the write changed the active log: %v", got)
	}
	fields := infoFields(t, s)
	if fields["bytes"].(float64) > float64(s.maxBytes) {
		t.Fatalf("logs grew past their budget: %v", fields)
	}
	if _, err := os.Stat(filepath.Join(s.dir, "events.jsonl")); os.IsNotExist(err) {
		if fields["log_degraded"] != true || !strings.Contains(fmt.Sprint(fields["log_problem"]), "已删除当前诊断日志") {
			t.Fatalf("the summary removed the active log without saying so: %v", fields)
		}
	}
}

// A rotation that fails while the held file still has room keeps records in
// the active log, as Windows allows. The summary claimed a fallback file.
func TestFailedRotationIntoTheActiveLogDoesNotClaimAFallback(t *testing.T) {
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
	defer simulateHold(t, active, holdShared)()
	now = today
	if err := s.Record("info", "test", "while-held"); err != nil {
		t.Fatal(err)
	}
	if got := activeMessages(t, s); strings.Join(got, ",") != "before-midnight,while-held" {
		t.Fatalf("active log = %v", got)
	}
	for name := range allMessages(t, s) {
		if fallbackLog(name) {
			t.Fatalf("unexpected fallback log %s", name)
		}
	}
	fields := infoFields(t, s)
	problem := fmt.Sprint(fields["log_problem"])
	if fields["log_degraded"] != true || !strings.Contains(problem, errHeldByAnother.Error()) {
		t.Fatalf("the summary does not report the failed rotation: %v", fields)
	}
	if strings.Contains(problem, "备用文件") {
		t.Fatalf("the summary names a fallback file that does not exist: %q", problem)
	}
}

// An active log whose rotation failed yesterday was appended today, so its
// modification time is today's. After a restart the process no longer knows
// about the failure; the first record must still start a new day's file.
func TestActiveLogBornYesterdayRotatesAfterRestart(t *testing.T) {
	s := New(t.TempDir())
	today := time.Now().UTC().Truncate(24 * time.Hour).Add(2 * time.Hour)
	now := today.Add(-4 * time.Hour)
	s.now = func() time.Time { return now }
	if err := s.Record("info", "test", "yesterday"); err != nil {
		t.Fatal(err)
	}
	now = today
	// Appended today after a failed rotation, by a process that exited.
	active := filepath.Join(s.dir, "events.jsonl")
	f, err := os.OpenFile(active, os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		t.Fatal(err)
	}
	line, _ := json.Marshal(Event{Time: today.Add(-time.Hour).Format(time.RFC3339Nano), Level: "info", Source: "test", Message: "appended-today", PID: 1})
	if _, err := f.Write(append(line, '\n')); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if err := os.Chtimes(active, today.Add(-time.Hour), today.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	delete(logProblems, s.dir) // a restarted process
	if err := s.Record("info", "test", "today"); err != nil {
		t.Fatal(err)
	}
	if got := activeMessages(t, s); strings.Join(got, ",") != "today" {
		t.Fatalf("yesterday's log was not rotated: active log = %v", got)
	}
}

// A controller that crashed mid-write leaves a partial last line. The next
// record was appended to it and became unreadable as well.
func TestRecordAfterAPartialLastLineStaysReadable(t *testing.T) {
	s := New(t.TempDir())
	now := time.Now().UTC()
	s.now = func() time.Time { return now }
	if err := s.Record("info", "test", "before-crash"); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(s.dir, "events.jsonl"), os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"time":"` + now.Format(time.RFC3339Nano) + `","level":"info","source":"test","message":"cut of`); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if err := s.Record("info", "test", "after-crash"); err != nil {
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
	if strings.Join(got, ",") != "before-crash,after-crash" {
		t.Fatalf("events after a partial line = %v", got)
	}
}

// A full disk (Linux /dev/full stands in for the active log) must fail the
// write visibly, leave no partial record and recover once there is room.
func TestFullDiskIsReportedAndRecovers(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /dev/full")
	}
	if _, err := os.Stat("/dev/full"); err != nil {
		t.Skip(err)
	}
	s := New(t.TempDir())
	now := time.Now().UTC()
	s.now = func() time.Time { return now }
	if err := s.Record("info", "test", "before"); err != nil {
		t.Fatal(err)
	}
	prev := openLog
	openLog = func(path string, flags int) (*os.File, error) {
		if flags&(os.O_WRONLY|os.O_RDWR) != 0 {
			return os.OpenFile("/dev/full", os.O_WRONLY, 0)
		}
		return prev(path, flags)
	}
	err := s.Record("info", "test", "disk-full")
	openLog = prev
	if err == nil {
		t.Fatal("a write to a full disk reported success")
	}
	fields := infoFields(t, s)
	if fields["log_degraded"] != true || !strings.Contains(fmt.Sprint(fields["log_problem"]), "no space") {
		t.Fatalf("the summary does not report the full disk: %v", fields)
	}
	if err := s.Record("info", "test", "after"); err != nil {
		t.Fatal(err)
	}
	if got := activeMessages(t, s); strings.Join(got, ",") != "before,after" {
		t.Fatalf("active log = %v", got)
	}
	if fields := infoFields(t, s); fields["log_degraded"] != false {
		t.Fatalf("the summary still reports a problem after recovery: %v", fields)
	}
}

// Log is how the controller records; when the store cannot record, the
// failure was dropped and no one could see why logs were missing.
func TestLogReportsRecordsItCannotStore(t *testing.T) {
	s := New(t.TempDir())
	if err := os.MkdirAll(filepath.Join(s.dir, "events.jsonl"), 0700); err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	prevErr, prevDefault := os.Stderr, Default()
	os.Stderr = w
	SetDefault(s)
	Log("info", "controller", "service starting")
	Log("info", "controller", "service stopped")
	os.Stderr = prevErr
	SetDefault(prevDefault)
	w.Close()
	var out bytes.Buffer
	if _, err := out.ReadFrom(r); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if !strings.Contains(got, "service starting") || !strings.Contains(got, "not regular") {
		t.Fatalf("the failed record was not reported: %q", got)
	}
	if strings.Count(got, "not regular") != 1 {
		t.Fatalf("the same failure was reported for every record: %q", got)
	}
}
