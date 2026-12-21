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

func TestDesktopFileOwnersProtectLivePolledInFlightAndEvictEndedFirst(t *testing.T) {
	s := standardFileServer(t)
	entries := []desktopEntry{{ID: fileDesktopA}, {ID: fileDesktopB}}
	counter := 0
	poll := func(count int) bool {
		t.Helper()
		r, err := s.pollFileDesktops(entries, func(id string) (map[string]any, error) {
			if id == fileDesktopA {
				return map[string]any{"uploads": []any{map[string]any{"id": fileRequestA}}}, nil
			}
			downloads := make([]any, 0, count)
			for i := 0; i < count; i++ {
				counter++
				downloads = append(downloads, map[string]any{"id": fmt.Sprintf("22222222-2222-4222-8222-%012x", counter)})
			}
			return map[string]any{"downloads": downloads}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return len(r["uploads"].([]any)) == 1
	}
	if !poll(0) {
		t.Fatal("missing initial upload")
	}
	// Mark a newer historical request as ended so it must be evicted before unended entries.
	endedID := "55555555-5555-4555-8555-000000000001"
	if !s.rememberDesktopFileOwner(endedID, fileDesktopB) {
		t.Fatal("failed to register ended entry")
	}
	s.markDesktopFileEnded(endedID)
	// Pin an older in-flight request that is not re-advertised during the flood.
	pinnedID := "66666666-6666-4666-8666-000000000001"
	if !s.rememberDesktopFileOwner(pinnedID, fileDesktopA) {
		t.Fatal("failed to register pinned entry")
	}
	unpin := s.pinDesktopFile(pinnedID)
	defer unpin()

	for i := 0; i < 255; i++ {
		if !poll(32) {
			t.Fatalf("live upload dropped early at counter=%d", counter)
		}
	}
	if !poll(32) {
		t.Fatal("live upload dropped across 8192 boundary despite being advertised in same poll")
	}
	if len(s.desktopFileOwners) > desktopFileOwnerLimit {
		t.Fatalf("owner map exceeded limit: %d", len(s.desktopFileOwners))
	}
	if owner, err := s.desktopFileOwner(fileRequestA, fileDesktopA); err != nil || owner != fileDesktopA {
		t.Fatalf("live upload owner lost: owner=%q err=%v", owner, err)
	}
	if owner, err := s.desktopFileOwner(pinnedID, fileDesktopA); err != nil || owner != fileDesktopA {
		t.Fatalf("in-flight pinned request evicted: owner=%q err=%v", owner, err)
	}
	if _, err := s.desktopFileOwner(endedID, fileDesktopB); err == nil {
		t.Fatal("expected ended record to be evicted first")
	}
	// Conflict invalidation across brokers must remain intact.
	if s.rememberDesktopFileOwner(fileRequestA, fileDesktopB) {
		t.Fatal("accepted conflicting desktop owner")
	}
	if _, err := s.desktopFileOwner(fileRequestA, fileDesktopA); err == nil {
		t.Fatal("conflicting request remained valid")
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
