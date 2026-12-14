package workbench

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestDesktopFilePathsStayInProjectGrants(t *testing.T) {
	project := t.TempDir()
	file := filepath.Join(project, "中文 Word #+%.docx")
	if err := os.WriteFile(file, []byte("document"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{file, project} {
		got, err := resolveProjectFilePath(guestPath(path), []string{project})
		want, _ := filepath.EvalSymlinks(path)
		if err != nil || got != want {
			t.Fatalf("project file did not map: %q %v", got, err)
		}
	}
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{outside, project + "-sibling/secret.txt", guestPath(project) + "/../secret", "file:///etc/passwd", "relative", guestPath(file) + "\x00", guestPath(project) + "/missing"} {
		if got, err := resolveProjectFilePath(path, []string{project}); err == nil {
			t.Fatalf("ungranted path accepted: %q -> %q", path, got)
		}
	}
	link := filepath.Join(project, "outside-link")
	if err := os.Symlink(filepath.Dir(outside), link); err != nil {
		t.Skip("symlink unavailable: " + err.Error())
	}
	if _, err := resolveProjectFilePath(guestPath(filepath.Join(link, "secret.txt")), []string{project}); err == nil {
		t.Fatal("host-side symlink escaped project")
	}
}

func TestDesktopFileGuestClaimCanOnlyReveal(t *testing.T) {
	s := testServer(t)
	project, err := filepath.EvalSymlinks(settledTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	s.preferences.Workspace = project
	file := filepath.Join(project, "测试文档.exe")
	if err := os.WriteFile(file, []byte("inert test data"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"open", "reveal"} {
		for _, path := range []string{file, project} {
			claim, err := s.desktopRevealClaim(testBrowserFileID, map[string]any{
				"id": testBrowserFileID, "action": op, "path": guestPath(path),
			})
			if err != nil || claim.Action != "reveal" || claim.Path != path || claim.ID != testBrowserFileID {
				t.Fatalf("%s %s returned %+v, %v", op, path, claim, err)
			}
		}
	}
	for key, value := range map[string]any{
		"action": "unknown", "id": "wrong", "directory": "true",
		"path": guestPath(t.TempDir()), "download_id": 7, "error": "test error",
	} {
		result := map[string]any{"id": testBrowserFileID, "action": "open", "path": guestPath(file)}
		result[key] = value
		if claim, err := s.desktopRevealClaim(testBrowserFileID, result); err == nil || claim.Path != "" || claim.Action != "" {
			t.Fatalf("invalid %s accepted: %+v", key, claim)
		}
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := checkRevealTarget(file); err == nil {
		t.Error("missing target accepted")
	}
	if err := os.Symlink(project, file); err == nil && checkRevealTarget(file) == nil {
		t.Error("replaced target accepted")
	}
}

func TestDesktopFileOpenAdmissionRejectsUntrustedRequests(t *testing.T) {
	s := testServer(t)
	s.ready = true
	path := "/api/input/files/desktop/open"
	body := `{"id":"` + testBrowserFileID + `","stage":"claim"}`
	for _, tc := range []struct {
		origin string
		auth   bool
		body   string
		code   int
	}{
		{s.origin, false, body, 401},
		{"https://untrusted.example", true, body, 403},
		{s.origin, true, `{"id":"../host-path","stage":"claim"}`, 400},
		{s.origin, true, `{"id":"` + testBrowserFileID + `","stage":"open","path":"/etc/passwd"}`, 400},
	} {
		w := request(s, "POST", path, tc.origin, tc.body, tc.auth)
		if w.Code != tc.code {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	s.account.lock()
	if w := request(s, "POST", path, s.origin, body, true); w.Code != 423 {
		t.Fatal("locked file operation accepted", w.Code)
	}
}

func TestDesktopFileErrorsReachNativeCaller(t *testing.T) {
	origin := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != origin || r.Header.Get(connectionHeader) != "connection-one" {
			t.Error("missing file operation origin or connection binding")
		}
		http.Error(w, "只能打开 Cage 项目目录中的文件和文件夹", 400)
	}))
	defer server.Close()
	origin = server.URL
	client := &controllerClient{origin: server.URL, client: server.Client()}
	client.client.Transport = connectionTransport{base: http.DefaultTransport, id: "connection-one"}
	err := desktopOpenCall(client, map[string]string{"id": testBrowserFileID, "stage": "claim"}, nil)
	if err == nil || err.Error() != "只能打开 Cage 项目目录中的文件和文件夹" {
		t.Fatal("native caller lost useful error", err)
	}
}

func TestDesktopFileNativeReveal(t *testing.T) {
	if os.Getenv("CAGE_TEST_NATIVE_REVEAL") != "1" {
		t.Skip("explicit desktop integration test")
	}
	project := t.TempDir()
	file := filepath.Join(project, "Cage 生成的 Word 测试.docx")
	if fixture := os.Getenv("CAGE_TEST_NATIVE_REVEAL_PATH"); fixture != "" {
		file, project = fixture, filepath.Dir(fixture)
	} else {
		if err := os.WriteFile(file, []byte("reveal fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	resolved, err := resolveProjectFilePath(guestPath(file), []string{project})
	if err != nil {
		t.Fatal(err)
	}
	if err = revealHostLocation(resolved); err != nil {
		t.Fatal(err)
	}

}

func TestDesktopFileOpenResolvesDownloadsAndForcesReveal(t *testing.T) {
	s := testServer(t)
	s.ready = true

	if err := os.MkdirAll(filepath.Join(s.environmentDir(), "Downloads"), 0700); err != nil {
		t.Fatal(err)
	}
	envDir := s.environmentDir()
	downloadsDir := filepath.Join(envDir, "Downloads")
	staged := filepath.Join(downloadsDir, "汇报 PPT #1.pptx")
	if err := os.WriteFile(staged, []byte("pptx-staged"), 0600); err != nil {
		t.Fatal(err)
	}
	wantStaged, err := filepath.EvalSymlinks(staged)
	if err != nil {
		t.Fatal(err)
	}
	wantDownloadsDir, err := filepath.EvalSymlinks(downloadsDir)
	if err != nil {
		t.Fatal(err)
	}

	claimDownload := func(downloadID, guest string, directory bool) (string, string, error) {
		result := map[string]any{"id": testBrowserFileID, "path": guest, "action": "open", "directory": directory}
		if downloadID != "" {
			result["download_id"] = downloadID
		}
		claim, err := s.desktopRevealClaim(testBrowserFileID, result)
		return claim.Path, claim.Action, err
	}
	// Older guests omit download_id. Folders and files must both use selection.
	target, action, err := claimDownload("", guestPath(staged), false)
	if err != nil || target != wantStaged || action != "reveal" {
		t.Fatalf("download file must force reveal: target=%q action=%q err=%v", target, action, err)
	}
	target, action, err = claimDownload("", guestPath(downloadsDir), true)
	if err != nil || target != wantDownloadsDir || action != "reveal" {
		t.Fatalf("downloads dir must force reveal: target=%q action=%q err=%v", target, action, err)
	}

	// Traversal and symlinks out of Downloads must be rejected.
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, matched, err := resolveDownloadDirFilePath(guestPath(downloadsDir)+"/../secret.txt", envDir); matched || err != nil {
		t.Fatalf("traversal unexpectedly matched Downloads: matched=%v err=%v", matched, err)
	}
	escapeLink := filepath.Join(downloadsDir, "escape.txt")
	if err := os.Symlink(outside, escapeLink); err == nil {
		if got, matched, err := resolveDownloadDirFilePath(guestPath(escapeLink), envDir); !matched || err == nil {
			t.Fatalf("symlink escaped Downloads: got=%q matched=%v err=%v", got, matched, err)
		}
	}

	// A fresh export has no local receipt until a downloads poll or Save As.
	target, action, err = claimDownload(testBrowserFileID, guestPath(staged), false)
	if err != nil || action != "reveal" || target != wantStaged {
		t.Fatalf("unpolled download: %q %q %v", target, action, err)
	}

	// A SavedDownload receipt (e.g. saved via host Save As into user's Downloads folder,
	// outside both projects and environmentDir) resolves directly to the user's saved file.
	userDownloads, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	savedFile := filepath.Join(userDownloads, "季度汇报.pptx")
	if err := os.WriteFile(savedFile, []byte("pptx-saved"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := rememberDownload(s.profile, SavedDownload{ID: testBrowserFileID, Name: "季度汇报.pptx", Path: savedFile}, false); err != nil {
		t.Fatal(err)
	}
	target, action, err = claimDownload(testBrowserFileID, guestPath(staged), false)
	if err != nil || target != savedFile || action != "reveal" {
		t.Fatalf("saved download did not resolve to user Save As target: target=%q action=%q err=%v", target, action, err)
	}
	// Even directory reveal highlights the saved file while it exists.
	target, action, err = claimDownload(testBrowserFileID, guestPath(downloadsDir), true)
	if err != nil || target != savedFile || action != "reveal" {
		t.Fatalf("directory reveal did not highlight saved download: target=%q action=%q err=%v", target, action, err)
	}

	// If the Save As copy is removed: directory=true selects its parent folder; directory=false falls back to staged copy.
	if err := os.Remove(savedFile); err != nil {
		t.Fatal(err)
	}
	target, action, err = claimDownload(testBrowserFileID, guestPath(downloadsDir), true)
	if err != nil || target != userDownloads || action != "reveal" {
		t.Fatalf("missing saved file with directory=true did not select parent folder: target=%q action=%q err=%v", target, action, err)
	}
	target, action, err = claimDownload(testBrowserFileID, guestPath(staged), false)
	if err != nil || target != wantStaged || action != "reveal" {
		t.Fatalf("missing saved file did not fall back to staged copy: target=%q action=%q err=%v", target, action, err)
	}

	// Invalid download ID is rejected.
	if _, _, err := claimDownload("../bad", guestPath(staged), false); err == nil {
		t.Fatal("invalid download_id accepted")
	}
}
