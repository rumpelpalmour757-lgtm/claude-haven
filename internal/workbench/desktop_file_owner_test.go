package workbench

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDesktopFileOwnersFIFOEvictionPreservesActiveInFlightRequests(t *testing.T) {
	s := testServer(t)
	s.ready = true

	// Fill past the 8192 capacity with historical completed IDs.
	for i := 0; i < 8190; i++ {
		id := fmt.Sprintf("00000000-0000-4000-8000-%012x", i+1)
		if !s.rememberDesktopFileOwner(id, "default") {
			t.Fatalf("failed to record historical owner %d", i)
		}
	}
	// Register an active in-flight request near the cap, then add 20 more requests.
	activeID := "11111111-1111-4111-8111-111111111111"
	if !s.rememberDesktopFileOwner(activeID, "default") {
		t.Fatal("failed to record active owner")
	}
	for i := 0; i < 20; i++ {
		id := fmt.Sprintf("22222222-2222-4222-8222-%012x", i+1)
		if !s.rememberDesktopFileOwner(id, "default") {
			t.Fatalf("failed to record post-cap owner %d", i)
		}
	}
	// The recently-registered in-flight request must NEVER have been wiped out.
	owner, err := s.desktopFileOwner(activeID, "default")
	if err != nil || owner != "default" {
		t.Fatalf("active in-flight request evicted across 8192 boundary: owner=%q err=%v", owner, err)
	}
	// The oldest entry must have been evicted to keep memory bounded.
	oldestID := "00000000-0000-4000-8000-000000000001"
	if _, err := s.desktopFileOwner(oldestID, "default"); err == nil {
		t.Fatal("expected oldest historical entry to be evicted")
	}
}

func TestCorruptedDownloadRecordRecovery(t *testing.T) {
	s := testServer(t)
	s.ready = true

	downloadsDir := filepath.Join(s.profile, "browser-downloads")
	if err := os.MkdirAll(downloadsDir, 0700); err != nil {
		t.Fatal(err)
	}
	validID := "33333333-3333-4333-8333-333333333333"
	corruptID := "44444444-4444-4444-8444-444444444444"
	userDir := t.TempDir()
	validFile := filepath.Join(userDir, "正常中文报告.txt")
	if err := os.WriteFile(validFile, []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := rememberDownload(s.profile, SavedDownload{ID: validID, Name: "正常中文报告.txt", Path: validFile}, false); err != nil {
		t.Fatal(err)
	}
	// Corrupt one download record with truncated JSON + NUL bytes.
	if err := os.WriteFile(savedDownloadPath(s.profile, corruptID), []byte("{\"id\":\""+corruptID+"\x00TRUNCATED"), 0600); err != nil {
		t.Fatal(err)
	}

	// 1. Listing saved downloads must skip corrupted record and return valid ones cleanly.
	rec := httptest.NewRecorder()
	serveSavedDownloads(rec, s.profile)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), validID) || strings.Contains(rec.Body.String(), corruptID) {
		t.Fatalf("serveSavedDownloads did not recover cleanly from corrupt record: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// 2. Re-saving the same download ID must overwrite and heal the corrupted record.
	healedFile := filepath.Join(userDir, "修复后文件.txt")
	if err := os.WriteFile(healedFile, []byte("healed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := rememberDownload(s.profile, SavedDownload{ID: corruptID, Name: "修复后文件.txt", Path: healedFile}, false); err != nil {
		t.Fatalf("rememberDownload failed to heal corrupted record: %v", err)
	}
	got, err := readSavedDownload(s.profile, corruptID)
	if err != nil || got.Path != healedFile || got.Name != "修复后文件.txt" {
		t.Fatalf("healed record mismatch: %+v err=%v", got, err)
	}

	// 3. When a record is corrupted again, desktop download reveal must fall back cleanly to staged Downloads file.
	if err := os.WriteFile(savedDownloadPath(s.profile, corruptID), []byte("{corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	stagedDir := filepath.Join(s.environmentDir(), "Downloads")
	if err := os.MkdirAll(stagedDir, 0700); err != nil {
		t.Fatal(err)
	}
	stagedFile := filepath.Join(stagedDir, "兜底文档.txt")
	if err := os.WriteFile(stagedFile, []byte("staged"), 0600); err != nil {
		t.Fatal(err)
	}
	wantStaged, _ := filepath.EvalSymlinks(stagedFile)
	target, err := s.resolveDesktopDownloadOpen(corruptID, guestPath(stagedFile), false, "")
	if err != nil || target != wantStaged {
		t.Fatalf("resolveDesktopDownloadOpen failed to recover on corrupt record: target=%q err=%v", target, err)
	}
}
