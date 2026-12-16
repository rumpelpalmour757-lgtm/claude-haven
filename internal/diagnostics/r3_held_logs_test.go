package diagnostics

// Independent R3 checks of the startup-stability fix (8bf07d9): what the
// log store does while another program keeps one of its files from being
// renamed or deleted, and whether it recovers once the file is released.
// Each test logs one "R3RESULT" line with its measurements, then checks the
// requirements: keep recording, lose no new event, recover after release,
// stay within the size budget, and keep the settings summary and export
// working. A failed check is a finding, not a broken test.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

type r3File struct {
	Name     string   `json:"name"`
	Bytes    int64    `json:"bytes"`
	Messages []string `json:"messages,omitempty"`
}

func r3Files(t *testing.T, s *Store) (files []r3File, total int64) {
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
			continue
		}
		file := r3File{Name: entry.Name(), Bytes: info.Size()}
		if strings.HasPrefix(file.Name, "events-") {
			file.Name = "events-<rotated>.jsonl"
		}
		if f, err := os.Open(filepath.Join(s.dir, entry.Name())); err == nil {
			scanner := bufio.NewScanner(f)
			scanner.Buffer(make([]byte, 0, 64<<10), MaxMessage*8)
			for scanner.Scan() {
				var event Event
				if json.Unmarshal(scanner.Bytes(), &event) == nil && event.Source == "r3" {
					file.Messages = append(file.Messages, event.Message)
				}
			}
			f.Close()
		}
		files = append(files, file)
		total += info.Size()
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	return files, total
}

// r3Clean removes the store's directory from an error so results carry no
// runner paths.
func r3Clean(s *Store, err error) string {
	if err == nil {
		return ""
	}
	text := strings.ReplaceAll(err.Error(), s.dir, "<logs>")
	text = strings.ReplaceAll(text, filepath.ToSlash(s.dir), "<logs>")
	if len(text) > 300 {
		text = text[:300] + "..."
	}
	return text
}

func r3Report(t *testing.T, result map[string]any) {
	t.Helper()
	result["test"] = t.Name()
	result["hold"] = r3HoldKind
	b, _ := json.Marshal(result)
	t.Logf("R3RESULT %s", b)
}

func r3Messages(t *testing.T, s *Store, since time.Time) map[string]bool {
	t.Helper()
	events, err := s.EventsSince(since, "r3")
	if err != nil {
		t.Errorf("reading the stored events failed: %v", r3Clean(s, err))
	}
	seen := map[string]bool{}
	for _, event := range events {
		seen[event.Message] = true
	}
	return seen
}

// The reviewer's case: the active log is from yesterday, so the first record
// today renames it first (store.go, os.Rename in appendEvents). While the
// file is held, that rename fails.
func TestR3CrossDayActiveLogHeld(t *testing.T) {
	s := New(t.TempDir())
	today := time.Now().UTC().Truncate(24 * time.Hour).Add(time.Hour)
	yesterday := today.Add(-3 * time.Hour)
	cur := yesterday
	s.now = func() time.Time { return cur }
	if err := s.Record("info", "r3", "before-midnight"); err != nil {
		t.Fatal(err)
	}
	active := filepath.Join(s.dir, "events.jsonl")
	if err := os.Chtimes(active, yesterday, yesterday); err != nil {
		t.Fatal(err)
	}
	release := r3HoldFromAnotherProcess(t, active)

	cur = today
	const held = 5
	var failures []string
	for i := 0; i < held; i++ {
		if err := s.Record("info", "r3", fmt.Sprintf("while-held-%d", i)); err != nil {
			failures = append(failures, r3Clean(s, err))
		}
		cur = cur.Add(time.Second)
	}
	info, infoErr := s.Info()
	var bundle bytes.Buffer
	exportErr := s.Export(&bundle, "test", nil, "offline")
	filesWhileHeld, _ := r3Files(t, s)

	release()
	afterErr := s.Record("info", "r3", "after-release")
	secondErr := s.Record("info", "r3", "after-release-2")
	seen := r3Messages(t, s, yesterday.Add(-time.Hour))
	var lost []string
	for i := 0; i < held; i++ {
		if name := fmt.Sprintf("while-held-%d", i); !seen[name] {
			lost = append(lost, name)
		}
	}
	files, total := r3Files(t, s)
	rotated := false
	for _, f := range files {
		if f.Name == "events-<rotated>.jsonl" {
			for _, m := range f.Messages {
				rotated = rotated || m == "before-midnight"
			}
		}
	}
	r3Report(t, map[string]any{
		"records_while_held": held, "failed_while_held": len(failures), "first_failure": strings.Join(failures[:min(1, len(failures))], ""),
		"info_error": r3Clean(s, infoErr), "info_bytes": info.Bytes, "export_error": r3Clean(s, exportErr),
		"after_release_error": r3Clean(s, afterErr), "second_after_release_error": r3Clean(s, secondErr),
		"after_release_recorded": seen["after-release"], "lost": lost, "rotated_after_release": rotated,
		"files_while_held": filesWhileHeld, "files_after": files, "bytes_after": total, "max_bytes": s.maxBytes,
	})
	if len(failures) > 0 {
		t.Errorf("%d of %d records written while yesterday's active log was held failed; first: %s", len(failures), held, failures[0])
	}
	if len(lost) > 0 {
		t.Errorf("events recorded while the log was held are missing after release: %v", lost)
	}
	if infoErr != nil {
		t.Errorf("the diagnostics summary failed while the log was held: %s", r3Clean(s, infoErr))
	}
	if exportErr != nil {
		t.Errorf("the diagnostics export failed while the log was held: %s", r3Clean(s, exportErr))
	}
	if afterErr != nil || secondErr != nil || !seen["after-release"] || !seen["after-release-2"] {
		t.Errorf("recording did not recover after release: %s / %s", r3Clean(s, afterErr), r3Clean(s, secondErr))
	}
	if !rotated {
		t.Errorf("yesterday's records were not rotated out of events.jsonl after release")
	}
	if total > s.maxBytes {
		t.Errorf("logs grew to %d bytes, past the %d budget", total, s.maxBytes)
	}
}

// The same rename runs when the active log reaches its size limit on the same
// day.
func TestR3FullActiveLogHeld(t *testing.T) {
	s := New(t.TempDir())
	s.fileBytes = 1200
	s.maxBytes = 20000
	now := time.Now().UTC()
	s.now = func() time.Time { return now }
	active := filepath.Join(s.dir, "events.jsonl")
	n := 0
	for {
		if err := s.Record("info", "r3", fmt.Sprintf("fill-%02d", n)); err != nil {
			t.Fatal(err)
		}
		n++
		st, err := os.Stat(active)
		if err != nil {
			t.Fatal(err)
		}
		if st.Size() > s.fileBytes-150 {
			break
		}
	}
	release := r3HoldFromAnotherProcess(t, active)
	const held = 5
	var failures []string
	for i := 0; i < held; i++ {
		if err := s.Record("info", "r3", fmt.Sprintf("while-held-%d", i)); err != nil {
			failures = append(failures, r3Clean(s, err))
		}
	}
	info, infoErr := s.Info()
	release()
	afterErr := s.Record("info", "r3", "after-release")
	seen := r3Messages(t, s, now.Add(-time.Minute))
	var lost []string
	for i := 0; i < held; i++ {
		if name := fmt.Sprintf("while-held-%d", i); !seen[name] {
			lost = append(lost, name)
		}
	}
	files, total := r3Files(t, s)
	r3Report(t, map[string]any{
		"records_while_held": held, "failed_while_held": len(failures), "first_failure": strings.Join(failures[:min(1, len(failures))], ""),
		"hold_blocks_append": r3HoldBlocksAppend, "info_error": r3Clean(s, infoErr), "info_bytes": info.Bytes,
		"after_release_error": r3Clean(s, afterErr), "lost": lost, "files_after": files, "bytes_after": total,
	})
	if len(failures) > 0 {
		t.Errorf("%d of %d records failed while the full active log was held; first: %s", len(failures), held, failures[0])
	}
	if len(lost) > 0 {
		t.Errorf("events recorded while the log was held are missing after release: %v", lost)
	}
	if infoErr != nil {
		t.Errorf("the diagnostics summary failed while the log was held: %s", r3Clean(s, infoErr))
	}
	if afterErr != nil || !seen["after-release"] {
		t.Errorf("recording did not recover after release: %s", r3Clean(s, afterErr))
	}
}

// A held log of today that needs no rotation. On Windows appends still work;
// a locked or immutable file refuses them.
func TestR3SameDayActiveLogHeld(t *testing.T) {
	s := New(t.TempDir())
	now := time.Now().UTC()
	s.now = func() time.Time { return now }
	if err := s.Record("info", "r3", "seed"); err != nil {
		t.Fatal(err)
	}
	release := r3HoldFromAnotherProcess(t, filepath.Join(s.dir, "events.jsonl"))
	heldErr := s.Record("info", "r3", "while-held")
	release()
	afterErr := s.Record("info", "r3", "after-release")
	seen := r3Messages(t, s, now.Add(-time.Minute))
	r3Report(t, map[string]any{"hold_blocks_append": r3HoldBlocksAppend, "while_held_error": r3Clean(s, heldErr),
		"while_held_recorded": seen["while-held"], "after_release_error": r3Clean(s, afterErr), "after_release_recorded": seen["after-release"]})
	if heldErr != nil || !seen["while-held"] {
		t.Errorf("a record of today failed while the active log was held: %s", r3Clean(s, heldErr))
	}
	if afterErr != nil || !seen["after-release"] {
		t.Errorf("recording did not recover after release: %s", r3Clean(s, afterErr))
	}
}

// Held expired logs count toward the budget. The store must keep recording
// while the rest fits, never let the directory pass its budget, keep the
// summary readable, and remove the files once they are released. Info is
// checked on every step: a failure there is reported, never skipped.
func TestR3HeldExpiredLogsStayWithinBudget(t *testing.T) {
	s := New(t.TempDir())
	s.maxBytes = 3000
	s.fileBytes = 600
	now := time.Now().UTC()
	s.now = func() time.Time { return now }
	if err := s.Record("info", "r3", "seed"); err != nil {
		t.Fatal(err)
	}
	var heldPaths []string
	for i := 0; i < 3; i++ {
		path := expiredLog(t, s, fmt.Sprintf("events-%d-1.jsonl", i+1), time.Duration(20+i)*24*time.Hour, 700)
		heldPaths = append(heldPaths, path)
	}
	var releases []func()
	for _, path := range heldPaths {
		releases = append(releases, r3HoldFromAnotherProcess(t, path))
	}
	const records = 60
	var failures, infoErrors []string
	var peak, infoPeak int64
	for i := 0; i < records; i++ {
		if err := s.Record("info", "r3", fmt.Sprintf("held-phase-%02d-%s", i, strings.Repeat("y", 60))); err != nil {
			failures = append(failures, r3Clean(s, err))
		}
		_, total := r3Files(t, s)
		peak = max(peak, total)
		info, err := s.Info()
		if err != nil {
			infoErrors = append(infoErrors, r3Clean(s, err))
		} else {
			infoPeak = max(infoPeak, info.Bytes)
		}
		now = now.Add(time.Second)
	}
	cleanWhileHeld := s.Clean()
	for _, release := range releases {
		release()
	}
	cleanAfter := s.Clean()
	var remaining []string
	for _, path := range heldPaths {
		if _, err := os.Stat(path); err == nil {
			remaining = append(remaining, filepath.Base(path))
		}
	}
	afterErr := s.Record("info", "r3", "after-release")
	info, infoAfterErr := s.Info()
	files, total := r3Files(t, s)
	r3Report(t, map[string]any{"max_bytes": s.maxBytes, "held_bytes": 3 * 700, "records": records,
		"failed_records": len(failures), "first_failure": strings.Join(failures[:min(1, len(failures))], ""),
		"peak_bytes": peak, "info_failures": len(infoErrors), "first_info_failure": strings.Join(infoErrors[:min(1, len(infoErrors))], ""),
		"info_peak_bytes": infoPeak, "clean_while_held_error": r3Clean(s, cleanWhileHeld), "clean_after_release_error": r3Clean(s, cleanAfter),
		"expired_left_after_release": remaining, "after_release_error": r3Clean(s, afterErr), "info_after_error": r3Clean(s, infoAfterErr),
		"info_after_bytes": info.Bytes, "bytes_after": total, "files_after": len(files)})
	if peak > s.maxBytes {
		t.Errorf("logs grew to %d bytes while held files took %d of the %d budget", peak, 3*700, s.maxBytes)
	}
	if len(failures) > 0 {
		t.Errorf("%d of %d records failed although the rest of the logs fit: %s", len(failures), records, failures[0])
	}
	if len(infoErrors) > 0 {
		t.Errorf("the diagnostics summary failed %d times while held files fit the budget: %s", len(infoErrors), infoErrors[0])
	}
	if cleanWhileHeld == nil {
		t.Errorf("cleanup reported success while expired logs could not be removed")
	}
	if cleanAfter != nil || len(remaining) > 0 {
		t.Errorf("expired logs were not removed after release: %s %v", r3Clean(s, cleanAfter), remaining)
	}
	if afterErr != nil || infoAfterErr != nil || total > s.maxBytes {
		t.Errorf("after release: record %s, summary %s, %d bytes", r3Clean(s, afterErr), r3Clean(s, infoAfterErr), total)
	}
}

// When held expired logs alone fill the budget, nothing more may be written.
// The test states what the summary does then instead of skipping the check.
func TestR3HeldExpiredLogsOverBudget(t *testing.T) {
	s := New(t.TempDir())
	s.maxBytes = 3000
	s.fileBytes = 600
	now := time.Now().UTC()
	s.now = func() time.Time { return now }
	if err := s.Record("info", "r3", "seed"); err != nil {
		t.Fatal(err)
	}
	var heldPaths []string
	for i := 0; i < 2; i++ {
		heldPaths = append(heldPaths, expiredLog(t, s, fmt.Sprintf("events-%d-1.jsonl", i+1), 20*24*time.Hour, 1550))
	}
	var releases []func()
	for _, path := range heldPaths {
		releases = append(releases, r3HoldFromAnotherProcess(t, path))
	}
	_, before := r3Files(t, s)
	heldErr := s.Record("info", "r3", "over-budget")
	_, during := r3Files(t, s)
	info, infoErr := s.Info()
	for _, release := range releases {
		release()
	}
	afterErr := s.Record("info", "r3", "after-release")
	infoAfter, infoAfterErr := s.Info()
	seen := r3Messages(t, s, now.Add(-time.Minute))
	_, total := r3Files(t, s)
	r3Report(t, map[string]any{"max_bytes": s.maxBytes, "bytes_before": before, "bytes_during": during,
		"over_budget_error": r3Clean(s, heldErr), "over_budget_written": seen["over-budget"],
		"info_error": r3Clean(s, infoErr), "info_bytes": info.Bytes,
		"after_release_error": r3Clean(s, afterErr), "info_after_error": r3Clean(s, infoAfterErr), "info_after_bytes": infoAfter.Bytes, "bytes_after": total})
	if heldErr == nil || seen["over-budget"] || during > before {
		t.Errorf("the store wrote past its budget: %d -> %d bytes", before, during)
	}
	if infoErr == nil && info.Bytes == 0 {
		t.Errorf("the summary reported success with no size while the logs were over budget")
	}
	if infoErr != nil {
		t.Logf("while held logs fill the budget the summary fails (the settings page then shows its storage error): %s", r3Clean(s, infoErr))
	}
	if afterErr != nil || !seen["after-release"] || infoAfterErr != nil || total > s.maxBytes {
		t.Errorf("did not recover after release: record %s, summary %s, %d bytes", r3Clean(s, afterErr), r3Clean(s, infoAfterErr), total)
	}
}
