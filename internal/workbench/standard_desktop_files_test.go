package workbench

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	fileDesktopA = "aaaaaaaaaaaaaaaaaaaaaaaa"
	fileDesktopB = "bbbbbbbbbbbbbbbbbbbbbbbb"
	fileRequestA = "11111111-1111-4111-8111-111111111111"
	fileRequestB = "22222222-2222-4222-8222-222222222222"
)

func standardFileServer(t *testing.T) *Server {
	t.Helper()
	s := testServer(t)
	if err := s.enableStandardDesktops(); err != nil {
		t.Fatal(err)
	}
	list := claudeAccountList{Accounts: []claudeAccount{
		{ID: fileDesktopA, DesktopInstanceID: fileDesktopA, Source: "managed", Email: "a@example.invalid", Organization: "first"},
		{ID: fileDesktopB, DesktopInstanceID: fileDesktopB, Source: "managed", Email: "b@example.invalid", Organization: "second"},
	}}
	if err := s.saveClaudeAccounts(list); err != nil {
		t.Fatal(err)
	}
	s.ready = true
	return s
}

func TestStandardDesktopFileOwnershipAcrossSwitch(t *testing.T) {
	s := standardFileServer(t)
	var polled []string
	result, err := s.pollRegisteredDesktopFiles(func(desktop string) (map[string]any, error) {
		polled = append(polled, desktop)
		switch desktop {
		case "default":
			return map[string]any{"available": false}, nil
		case fileDesktopA:
			return map[string]any{"uploads": []any{
				map[string]any{"id": fileRequestA},
				map[string]any{"id": testBrowserFileID, "desktop": fileDesktopB},
			}}, nil
		case fileDesktopB:
			return map[string]any{"uploads": []any{map[string]any{"id": fileRequestB}}}, nil
		default:
			t.Fatalf("unregistered broker %s", desktop)
			return nil, nil
		}
	})
	if err != nil || !slices.Contains(polled, fileDesktopA) || !slices.Contains(polled, fileDesktopB) ||
		result["available"] != true || len(result["uploads"].([]any)) != 2 {
		t.Fatalf("desktop poll %v: %#v %v", polled, result, err)
	}
	// A native chooser started on A returns after B became visible. The
	// unchanged request ID, not window focus, selects the broker.
	if owner, err := s.desktopFileOwner(fileRequestA, ""); err != nil || owner != fileDesktopA {
		t.Fatal(owner, err)
	}
	if owner, err := s.desktopFileOwner(fileRequestB, fileDesktopB); err != nil || owner != fileDesktopB {
		t.Fatal(owner, err)
	}
	if _, err := s.desktopFileOwner(testBrowserFileID, ""); err == nil {
		t.Fatal("poll trusted a sibling desktop tag")
	}
	for _, action := range []string{"finish", "cancel", "directory", "download-retry"} {
		body := `{"target":"desktop","id":"` + fileRequestA + `","desktop":"` + fileDesktopB + `"}`
		w := request(s, "POST", "/api/input/files/"+action, s.origin, body, true)
		if w.Code != http.StatusConflict {
			t.Errorf("%s crossed desktops: %d %s", action, w.Code, w.Body)
		}
	}
	for _, desktop := range []string{"", strings.Repeat("c", 24)} {
		body := `{"target":"desktop","kind":"drop","desktop":"` + desktop + `"}`
		if w := request(s, "POST", "/api/input/files/start", s.origin, body, true); w.Code != http.StatusConflict {
			t.Errorf("started with ambiguous or unknown desktop %q: %d %s", desktop, w.Code, w.Body)
		}
	}
}

func TestStandardDesktopFileCollisionInvalidatesBoth(t *testing.T) {
	s := standardFileServer(t)
	result, err := s.pollRegisteredDesktopFiles(func(desktop string) (map[string]any, error) {
		if desktop == "default" {
			return map[string]any{"available": false}, nil
		}
		return map[string]any{"uploads": []any{map[string]any{"id": fileRequestA}}}, nil
	})
	if err != nil || len(result["uploads"].([]any)) != 0 {
		t.Fatal("ambiguous request shown", result, err)
	}
	for _, id := range []string{"", fileDesktopA, fileDesktopB} {
		if _, err := s.desktopFileOwner(fileRequestA, id); err == nil || s.rememberDesktopFileOwner(fileRequestA, id) {
			t.Fatal("ambiguous request was rebound", id)
		}
	}
	w := request(s, "POST", "/api/input/files/desktop/"+fileRequestA+"?name=demo.txt", s.origin, "synthetic data", true)
	if w.Code != http.StatusConflict {
		t.Fatalf("native chooser accepted ambiguous ID: %d %s", w.Code, w.Body)
	}
}

func TestStandardDesktopDownloadReceiptBoundToProducer(t *testing.T) {
	s := standardFileServer(t)
	name := "result.txt"
	path := guestPath(filepath.Join(s.environmentDir(), "Downloads", name))
	download := func(owner string) map[string]any {
		return map[string]any{"id": fileRequestA, "desktop": owner, "name": name, "state": "saved", "path": path}
	}
	s.rememberDesktopFileOwner(fileRequestA, fileDesktopA)
	result := map[string]any{"downloads": []any{download(""), download(fileDesktopB), download(fileDesktopA)}}
	if err := s.rememberDesktopDownloads(result); err != nil || len(result["downloads"].([]any)) != 1 {
		t.Fatal("unexpected downloads", result, err)
	}
	saved, err := readSavedDownload(s.profile, fileRequestA)
	if err != nil || saved.Desktop != fileDesktopA {
		t.Fatal("lost receipt owner", saved, err)
	}
	saved.Desktop = fileDesktopB
	if err := rememberDownload(s.profile, saved, false); !errors.Is(err, errDesktopFileExpired) {
		t.Fatal("save-as changed receipt owner", err)
	}
	s.rememberDesktopFileOwner(fileRequestB, fileDesktopB)
	claim := map[string]any{"id": fileRequestB, "action": "reveal", "path": "/downloads/result.txt", "download_id": fileRequestA}
	if _, err := s.desktopRevealClaim(fileRequestB, claim); !errors.Is(err, errDesktopFileExpired) {
		t.Fatal("sibling desktop borrowed saved download", err)
	}
}

func TestStandardDesktopClipboardTransition(t *testing.T) {
	s := testServer(t)
	s.ready = true
	ctx, _, release, ok := s.acquireClipboardSlot(context.Background(), "")
	if !ok {
		t.Fatal("missing pre-opt-in slot")
	}
	defer release()
	id := s.registerClipboardFiles([]string{"/tmp/fixture"}, "cage")
	if reply := trustedDesktopRequest(t, s, "POST", "/api/standard-desktops", `{"confirm":true}`, nil); reply.Code != http.StatusOK {
		t.Fatalf("opt-in failed: %d %s", reply.Code, reply.Body)
	}
	if ctx.Err() == nil || len(s.clipboardFileSelection(id).Paths) != 0 {
		t.Fatal("stale clipboard survived opt-in")
	}
	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/clipboard"}, {"GET", "/api/clipboard/files/" + id}, {"POST", "/api/clipboard/files"},
	} {
		w := request(s, tc.method, tc.path, s.origin, "", true)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s %s: %d %s", tc.method, tc.path, w.Code, w.Body)
		}
	}
	w := httptest.NewRecorder()
	s.sharedDesktopClipboard(w, httptest.NewRequest("GET", "/", nil), fileDesktopB)
	if w.Code != http.StatusForbidden {
		t.Fatalf("numbered desktop bypassed clipboard block: %d", w.Code)
	}
}

func TestStandardDesktopRetiredAndDamagedFileRoutes(t *testing.T) {
	s := standardFileServer(t)
	s.rememberDesktopFileOwner(fileRequestA, fileDesktopA)
	if err := rememberDownload(s.profile, SavedDownload{ID: fileRequestA, Desktop: fileDesktopA, Name: "receipt.txt", Path: filepath.Join(t.TempDir(), "receipt.txt")}, true); err != nil {
		t.Fatal(err)
	}
	list, err := s.loadClaudeAccounts()
	if err != nil {
		t.Fatal(err)
	}
	list.Accounts = list.Accounts[1:]
	if err := s.saveClaudeAccounts(list); err != nil {
		t.Fatal(err)
	}
	if _, err := s.desktopFileOwner(fileRequestA, ""); err == nil {
		t.Fatal("retired desktop accepted an old chooser")
	}
	if w := request(s, "GET", "/api/browser/files/saved", s.origin, "", true); w.Code != http.StatusOK || strings.Contains(w.Body.String(), "receipt.txt") {
		t.Fatal("retired desktop receipt visible", w.Code, w.Body)
	}
	if w := request(s, "GET", "/api/browser/files/downloads/"+fileRequestA, s.origin, "", true); w.Code != http.StatusConflict {
		t.Fatal("retired desktop receipt readable", w.Code, w.Body)
	}
	if err := os.WriteFile(filepath.Join(s.profile, standardFile), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pollRegisteredDesktopFiles(func(string) (map[string]any, error) {
		t.Fatal("corrupt standard manifest reached guest")
		return nil, nil
	}); err == nil {
		t.Fatal("corrupt standard manifest was ignored")
	}
	if w := request(s, "GET", "/api/clipboard", s.origin, "", true); w.Code != http.StatusForbidden {
		t.Fatal("corrupt standard manifest reopened clipboard", w.Code)
	}
}
