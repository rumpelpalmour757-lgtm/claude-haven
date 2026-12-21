package workbench

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStandardDesktopFileFirstDownloadBeforePoll(t *testing.T) {
	s := standardFileServer(t)
	if !s.rememberDesktopFileOwner(fileRequestA, fileDesktopA) || !s.rememberDesktopFileOwner(fileRequestB, fileDesktopB) {
		t.Fatal("could not register desktop requests")
	}
	staged := filepath.Join(s.environmentDir(), "Downloads", "新文件.txt")
	if err := os.MkdirAll(filepath.Dir(staged), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staged, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(staged)
	if err != nil {
		t.Fatal(err)
	}
	claim := func(id, path string) (desktopFileOpen, error) {
		return s.desktopRevealClaim(id, map[string]any{
			"id": id, "action": "open", "path": guestPath(path), "download_id": testBrowserFileID,
		})
	}
	// A bad path cannot reserve a download ID before a valid claim arrives.
	if got, err := claim(fileRequestB, s.configPath); err == nil || got.Path != "" {
		t.Fatalf("out-of-root target accepted: %+v %v", got, err)
	}
	if _, known := s.desktopFileOwners[testBrowserFileID]; known {
		t.Fatal("failed claim registered an owner")
	}
	for i := 0; i < 2; i++ {
		got, err := claim(fileRequestA, staged)
		if err != nil || got.Action != "reveal" || got.Path != want {
			t.Fatalf("unpolled claim %d: %+v %v", i, got, err)
		}
	}
	if got, err := claim(fileRequestB, staged); !errors.Is(err, errDesktopFileExpired) || got.Path != "" {
		t.Fatalf("another desktop reused download: %+v %v", got, err)
	}
	if owner, err := s.desktopFileOwner(testBrowserFileID, ""); err != nil || owner != fileDesktopA {
		t.Fatalf("lost publishing desktop: %q %v", owner, err)
	}
	if _, err := readSavedDownload(s.profile, testBrowserFileID); !os.IsNotExist(err) {
		t.Fatalf("claim unexpectedly created a saved download: %v", err)
	}
	const folderID = "33333333-3333-4333-8333-333333333333"
	got, err := s.desktopRevealClaim(fileRequestB, map[string]any{
		"id": fileRequestB, "action": "reveal", "path": guestPath(filepath.Dir(staged)),
		"download_id": folderID, "directory": true,
	})
	if err != nil || got.Path != filepath.Dir(want) || got.Action != "reveal" {
		t.Fatalf("unpolled folder: %+v %v", got, err)
	}
}

func TestStandardDesktopFileFreshDownloadRejectsStaleOrWrongTarget(t *testing.T) {
	s := standardFileServer(t)
	root := filepath.Join(s.environmentDir(), "Downloads")
	nested := filepath.Join(root, "other")
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(root, "result.txt")
	sameName := filepath.Join(nested, "result.txt")
	for _, path := range []string{staged, sameName} {
		if err := os.WriteFile(path, []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	checkRejected := func(id, path string, directory bool) {
		t.Helper()
		got, err := s.desktopRevealClaim(id, map[string]any{
			"id": id, "action": "reveal", "path": guestPath(path),
			"download_id": testBrowserFileID, "directory": directory,
		})
		if err == nil || got.Path != "" {
			t.Fatalf("unexpected claim %q: %+v %v", path, got, err)
		}
		if _, known := s.desktopFileOwners[testBrowserFileID]; known {
			t.Fatalf("invalid claim %q registered a download", path)
		}
	}
	checkRejected(fileRequestA, staged, false) // unknown open request
	s.rememberDesktopFileOwner(fileRequestA, fileDesktopA)
	checkRejected(fileRequestA, filepath.Join(root, "missing.txt"), false)
	checkRejected(fileRequestA, root, false)
	checkRejected(fileRequestA, staged, true)
	checkRejected(fileRequestA, sameName, false)
	link := filepath.Join(root, "replaced.txt")
	if err := os.Symlink(staged, link); err == nil {
		checkRejected(fileRequestA, link, false)
	}
	// An unreadable receipt is not a first-time download.
	receipt := savedDownloadPath(s.profile, testBrowserFileID)
	if err := os.MkdirAll(filepath.Dir(receipt), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(receipt, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	checkRejected(fileRequestA, staged, false)
	// A previous owner's receipt stays authoritative even when its copy is gone.
	if err := rememberDownload(s.profile, SavedDownload{
		ID: testBrowserFileID, Desktop: fileDesktopB, Name: "result.txt", Path: filepath.Join(t.TempDir(), "result.txt"),
	}, false); err != nil {
		t.Fatal(err)
	}
	checkRejected(fileRequestA, staged, false)
}

func TestDesktopFilePinAfterEviction(t *testing.T) {
	s := testServer(t)
	if !s.rememberDesktopFileOwner(fileRequestA, "default") {
		t.Fatal("could not register request")
	}
	if _, err := s.desktopFileOwner(fileRequestA, ""); err != nil {
		t.Fatal(err)
	}
	// Simulate another poll reclaiming the slot between lookup and pin.
	s.mu.Lock()
	s.evictDesktopFileOwnersLocked(time.Now())
	s.mu.Unlock()
	if _, known := s.desktopFileOwners[fileRequestA]; known {
		t.Fatal("request was not evicted")
	}
	unpin := s.pinDesktopFile(fileRequestA)
	unpin()
	if _, ok := s.desktopFileMeta[fileRequestA]; ok {
		t.Fatal("late pin left metadata for an evicted request")
	}
}
