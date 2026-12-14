package workbench

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileInputBrowserGestureAuthorizationAndTarget(t *testing.T) {
	s := testServer(t)
	s.ready = true
	s.credentials.Token = "guest-token"
	calls := 0
	s.browserControl = browserClientForTest(t, s, browserTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["id"] != "chromium-tab" || body["kind"] != "drop" || body["x"] != 0.25 || r.URL.Path != "/upload-start" || r.Header.Get("Authorization") != "Bearer guest-token" {
			t.Fatal("gesture changed", body, r.URL)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"id":"` + testBrowserFileID + `"}`))}, nil
	}))
	body := `{"target":"browser","id":"chromium-tab","kind":"drop","x":0.25,"y":0.75}`
	path := "/api/input/files/start"
	for _, c := range []struct {
		origin string
		auth   bool
		code   int
	}{{s.origin, false, 401}, {"https://example.com", true, 403}, {s.origin, true, 200}} {
		if w := request(s, "POST", path, c.origin, body, c.auth); w.Code != c.code {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	s.account.lock()
	if w := request(s, "POST", path, s.origin, body, true); w.Code != 423 || calls != 1 {
		t.Fatal("locked gesture reached guest", w.Code, calls)
	}
}

func TestDesktopDownloadsRegisterOnlyCompletedFilesInSharedDownloadDirectory(t *testing.T) {
	s := testServer(t)
	name := "视频.mp4"
	item := map[string]any{"id": testBrowserFileID, "name": name, "state": "saved",
		"path": strings.TrimRight(guestPath(s.environmentDir()), "/") + "/Downloads/" + name}
	result := map[string]any{"downloads": []any{item}}
	s.rememberDesktopDownloads(result)
	saved, err := readSavedDownload(s.profile, testBrowserFileID)
	if err != nil || saved.Path != filepath.Join(s.environmentDir(), "Downloads", name) {
		t.Fatal(saved, err)
	}
	// A user-chosen host destination must survive later guest polling.
	saved.Path = filepath.Join(t.TempDir(), name)
	if err := rememberDownload(s.profile, saved, false); err != nil {
		t.Fatal(err)
	}
	item["path"] = strings.TrimRight(guestPath(s.environmentDir()), "/") + "/Downloads/" + name
	s.rememberDesktopDownloads(result)
	again, _ := readSavedDownload(s.profile, testBrowserFileID)
	if again.Path != saved.Path {
		t.Fatal("poll replaced user destination", again)
	}
	item["path"] = "/old-workspace/Downloads/" + name
	s.rememberDesktopDownloads(result)
	if item["path"] != saved.Path {
		t.Fatal("stale guest path replaced host receipt", item)
	}
	if err := os.Remove(savedDownloadPath(s.profile, testBrowserFileID)); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/etc/passwd", strings.TrimRight(guestPath(s.environmentDir()), "/") + "/Downloads/../secret"} {
		item["path"], item["state"] = path, "saved"
		s.rememberDesktopDownloads(result)
		if item["state"] != "failed" || item["path"] != nil {
			t.Fatal("untrusted path accepted", item)
		}
	}
	item["name"] = "../secret"
	s.rememberDesktopDownloads(result)
	if len(result["downloads"].([]any)) != 0 {
		t.Fatal("path-like name accepted")
	}
	item["name"], item["state"] = name, "downloading"
	result["downloads"] = []any{item}
	s.rememberDesktopDownloads(result)
	if _, err := readSavedDownload(s.profile, testBrowserFileID); err == nil {
		t.Fatal("partial file registered")
	}
	if _, exists := item["path"]; exists {
		t.Fatal("partial host path leaked")
	}
}

func TestDesktopFilePollKeepsChooserAlongsideStaleDownload(t *testing.T) {
	s := testServer(t)
	const chooser = "61c716bb-5e8f-4a32-b872-cfa099a695ef"
	const current = "769fca45-8026-44bc-8952-79a4501f6998"
	result := map[string]any{
		"uploads": []any{map[string]any{"id": chooser, "target": "desktop"}},
		"downloads": []any{
			map[string]any{"id": testBrowserFileID, "name": "old.mp4", "state": "saved", "path": "/previous/Downloads/old.mp4"},
			map[string]any{"id": current, "name": "new.mp4", "state": "saved", "path": guestPath(filepath.Join(s.environmentDir(), "Downloads", "new.mp4"))},
		},
	}
	s.rememberDesktopDownloads(result)
	pending := result["uploads"].([]any)
	items := result["downloads"].([]any)
	if len(pending) != 1 || pending[0].(map[string]any)["id"] != chooser || len(items) != 2 {
		t.Fatal("poll lost independent file requests", result)
	}
	if _, err := readSavedDownload(s.profile, testBrowserFileID); err == nil {
		t.Fatal("old guest location became a host receipt")
	}
	if _, err := readSavedDownload(s.profile, current); err != nil {
		t.Fatal("old download blocked a new download", err)
	}
}

func TestFileInputTerminalRequiresOriginalLiveSession(t *testing.T) {
	s := testServer(t)
	s.ready = true
	id := "1234567890abcdef"
	terminal := newTerminalSession(nil)
	terminal.id = id
	s.terminals.sessions = map[string]*terminalSession{id: terminal}
	body := `{"target":"terminal","id":"` + id + `","kind":"paste"}`
	if w := request(s, "POST", "/api/input/files/start", s.origin, body, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	terminal.closed = true
	if w := request(s, "POST", "/api/input/files/start", s.origin, body, true); w.Code != 409 {
		t.Fatal("closed terminal accepted files", w.Code)
	}
	for _, target := range []string{"terminal", "browser", "desktop", "host"} {
		if w := request(s, "POST", "/api/input/files/"+target+"/invalid?name=file.mp4", s.origin, "bytes", true); w.Code < 400 {
			t.Fatal("invalid upload accepted", target)
		}
	}
}

func TestDesktopDirectorySelectionRequiresAuthorizedProject(t *testing.T) {
	s := testServer(t)
	s.ready = true
	s.rememberDesktopFileOwner(testBrowserFileID, "default")
	workspace, _ := json.Marshal(t.TempDir())
	w := request(s, "POST", "/api/input/files/directory", s.origin,
		`{"target":"desktop","id":"`+testBrowserFileID+`","workspace":`+string(workspace)+`}`, true)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "请先通过打开项目") {
		t.Fatal("existing unshared directory accepted", w.Code, w.Body.String())
	}
	for _, body := range []string{
		`{"target":"desktop","id":"` + testBrowserFileID + `","workspace":"/unshared-project"}`,
		`{"target":"desktop","id":"` + testBrowserFileID + `"}`,
		`{"target":"browser","id":"` + testBrowserFileID + `","workspace":"/unshared-project"}`,
		`{"target":"terminal","id":"1234567890abcdef","workspace":"/unshared-project"}`,
	} {
		w := request(s, "POST", "/api/input/files/directory", s.origin, body, true)
		if w.Code < 400 || w.Code >= 500 {
			t.Fatal("unapproved directory reached guest", w.Code, w.Body.String())
		}
	}
}

func TestDesktopTransferRejectsUnknownForeignAndStaleOwners(t *testing.T) {
	accountID := strings.Repeat("b", 24)
	for _, mode := range []string{"unseen", "stale", "foreign"} {
		t.Run(mode, func(t *testing.T) {
			s := testServer(t)
			s.ready = true
			switch mode {
			case "stale":
				s.rememberDesktopFileOwner(testBrowserFileID, "default")
				makeNumberedFileDesktop(t, s, accountID)
			case "foreign":
				s.rememberDesktopFileOwner(testBrowserFileID, accountID)
			}
			for _, route := range []struct{ path, body string }{
				{"desktop/" + testBrowserFileID + "?name=demo.txt", "data"},
				{"desktop/open", `{"id":"` + testBrowserFileID + `","stage":"claim"}`},
				{"desktop/open", `{"id":"` + testBrowserFileID + `","stage":"complete"}`},
				{"finish", `{"target":"desktop","id":"` + testBrowserFileID + `"}`},
				{"cancel", `{"target":"desktop","id":"` + testBrowserFileID + `","desktop":"default"}`},
				{"directory", `{"target":"desktop","id":"` + testBrowserFileID + `","workspace":"/example"}`},
				{"download-retry", `{"target":"desktop","id":"` + testBrowserFileID + `"}`},
			} {
				w := request(s, "POST", "/api/input/files/"+route.path, s.origin, route.body, true)
				if w.Code != http.StatusConflict {
					t.Errorf("%s: status=%d body=%s", route.path, w.Code, w.Body.String())
				}
			}
		})
	}
}

func TestDesktopDownloadsDoNotRegisterForeignReceipt(t *testing.T) {
	s := testServer(t)
	result := map[string]any{"downloads": []any{map[string]any{"id": testBrowserFileID, "name": "note.txt", "state": "saved", "desktop": strings.Repeat("e", 24), "path": guestPath(filepath.Join(s.environmentDir(), "Downloads", "note.txt"))}}}
	if err := s.rememberDesktopDownloads(result); err != nil || len(result["downloads"].([]any)) != 0 {
		t.Fatal("accepted foreign receipt", err, result)
	}
	if _, err := readSavedDownload(s.profile, testBrowserFileID); err == nil {
		t.Fatal("persisted foreign receipt")
	}
}

func TestDesktopTransferOwnerIsLocalToOneController(t *testing.T) {
	first, second := testServer(t), testServer(t)
	first.rememberDesktopFileOwner(testBrowserFileID, "default")
	if _, err := second.desktopFileOwner(testBrowserFileID, ""); err == nil {
		t.Fatal("foreign transfer was routed to default")
	}
}
