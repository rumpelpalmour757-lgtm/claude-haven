package workbench

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Lee-xeo/Claude-Cage/internal/paths"
)

func TestDesktopFileRequestsReportTransportFailureAsUnavailable(t *testing.T) {
	if _, err := exec.LookPath(sshExecutable()); err != nil {
		t.Skip("SSH unavailable")
	}
	s := testServer(t)
	s.ready = true
	// This isolated profile has no SSH config. The shipped SSH entry fails
	// locally, without connecting to any running VM or host service.
	w := request(s, "GET", "/api/input/files/desktop/requests", "", "", true)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("transport failure became bad user input: %d %s", w.Code, w.Body.String())
	}
}

func TestDesktopFilePollDistinguishesUnopenedAndBrokenDesktop(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash unavailable")
	}
	fixture := `systemctl() {
  printf '%s\n' "$DESKTOP_STATE"
  [ "$DESKTOP_STATE" = active ]
}
`
	for _, state := range []string{"inactive", "activating", "active", "failed", ""} {
		t.Run(state, func(t *testing.T) {
			// The final command stands for contacting the broker. It must only
			// run for an active service; a failed service cannot become empty success.
			script := "DESKTOP_STATE='" + state + "'\n" + fixture + desktopFilesPoll + "printf broker-contacted"
			cmd := exec.Command(bash, "--noprofile", "--norc", "-s")
			cmd.Stdin = strings.NewReader(script)
			out, err := cmd.CombinedOutput()
			switch state {
			case "inactive", "activating":
				var result map[string]any
				if err != nil || json.Unmarshal(out, &result) != nil || result["available"] != false {
					t.Fatalf("unopened desktop became error: %s %v", out, err)
				}
			case "active":
				if err != nil || string(out) != "broker-contacted" {
					t.Fatalf("live broker not polled: %s %v", out, err)
				}
			default:
				if err == nil || strings.Contains(string(out), "broker-contacted") {
					t.Fatalf("broken service hidden: %s %v", out, err)
				}
			}
		})
	}
}

func TestDesktopFilesPollOnlyEnvironmentBroker(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX poll script runs in Linux guest")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash unavailable")
	}
	accountID := strings.Repeat("a", 24)
	const defaultUploadID = "11111111-1111-4111-8111-111111111111"
	const accountUploadID = "22222222-2222-4222-8222-222222222222"
	const accountOpenID = "33333333-3333-4333-8333-333333333333"
	fixture := `systemctl() {
  case "$2" in
    desktop-session.service) printf '%s\n' "$DEFAULT_STATE"; [ "$DEFAULT_STATE" = active ] ;;
    desktop-` + accountID + `.service) printf '%s\n' "$ACCOUNT_STATE"; [ "$ACCOUNT_STATE" = active ] ;;
    *) printf 'inactive\n'; return 3 ;;
  esac
}
curl() {
  sock=""
  while [ "$#" -gt 0 ]; do
    if [ "$1" = "--unix-socket" ]; then sock="$2"; shift 2; continue; fi
    shift
  done
  case "$sock" in
    */desktop-session/files.sock)
      printf '{"available":true,"uploads":[{"id":"` + defaultUploadID + `","target":"desktop"}],"downloads":[],"opens":[]}' ;;
    */desktop-` + accountID + `/files.sock)
      printf '{"available":true,"uploads":[{"id":"` + accountUploadID + `","target":"desktop","directory":true}],"downloads":[],"opens":[{"id":"` + accountOpenID + `"}]}' ;;
    *)
      return 7 ;;
  esac
}
`
	for _, tc := range []struct {
		owner, main, numbered, wantID string
		wantError                     bool
	}{
		{accountID, "inactive", "active", accountUploadID, false},
		{accountID, "active", "active", accountUploadID, false},
		{"default", "active", "active", defaultUploadID, false},
		{"default", "inactive", "active", "", false},
		{accountID, "active", "inactive", "", false},
		{accountID, "failed", "active", accountUploadID, false},
		{"default", "failed", "active", "", true},
		{"default", "failed", "inactive", "", true},
		{accountID, "active", "failed", "", true},
	} {
		script, err := desktopFilePollScript("", tc.owner)
		if err != nil || strings.Contains(script, "/run/desktop-*/") {
			t.Fatalf("poll script: %v %s", err, script)
		}
		cmd := exec.Command(bash, "--noprofile", "--norc", "-s")
		cmd.Stdin = strings.NewReader("DEFAULT_STATE=" + tc.main + "\nACCOUNT_STATE=" + tc.numbered + "\n" + fixture + script)
		out, err := cmd.CombinedOutput()
		if (err != nil) != tc.wantError {
			t.Fatalf("poll %+v: %v %s", tc, err, out)
		}
		if tc.wantError {
			continue
		}
		var raw map[string]any
		if err := json.Unmarshal(out, &raw); err != nil {
			t.Fatalf("poll %+v: %v %s", tc, err, out)
		}
		s := testServer(t)
		if tc.owner != "default" {
			makeNumberedFileDesktop(t, s, tc.owner)
		}
		result, err := s.desktopFilePollResult(tc.owner, raw)
		if err != nil || result["available"] != (tc.wantID != "") {
			t.Fatalf("poll %+v: %v %#v", tc, err, result)
		}
		if tc.wantID == "" {
			if len(result["uploads"].([]any)) != 0 || len(result["opens"].([]any)) != 0 {
				t.Fatalf("contacted wrong broker: %s", out)
			}
			continue
		}
		uploads := result["uploads"].([]any)
		if len(uploads) != 1 || uploads[0].(map[string]any)["id"] != tc.wantID || uploads[0].(map[string]any)["desktop"] != tc.owner {
			t.Fatalf("wrong broker: %+v %v", tc, uploads)
		}
		if id, err := s.desktopFileOwner(tc.wantID, ""); err != nil || id != tc.owner {
			t.Fatalf("missing transfer owner: %v %v", id, err)
		}
		id, err := s.desktopFileOwner(accountOpenID, "")
		if tc.owner == accountID && (id != accountID || err != nil) || tc.owner == "default" && err == nil {
			t.Fatalf("unexpected open owner: %+v %s %v", tc, id, err)
		}
	}
}

func makeNumberedFileDesktop(t *testing.T, s *Server, accountID string) {
	t.Helper()
	list := claudeAccountList{DefaultDesktopRemoved: true, Accounts: []claudeAccount{{ID: accountID, DesktopInstanceID: accountID, Source: "managed", Email: "owner@example.invalid"}}}
	if err := s.saveClaudeAccounts(list); err != nil {
		t.Fatal(err)
	}
}

func TestDesktopFilePollOmitsUntrustedRevealLabels(t *testing.T) {
	s := testServer(t)
	for _, name := range []any{"report.pdf", "name\u202Efdp", "ok\nallow", 42, nil} {
		raw := map[string]any{"opens": []any{map[string]any{"id": testBrowserFileID, "name": name, "path": "/unused"}}}
		result, err := s.desktopFilePollResult("default", raw)
		if err != nil || len(result["opens"].([]any)) != 1 {
			t.Fatalf("missing reveal request: %v %v", result, err)
		}
		item := result["opens"].([]any)[0].(map[string]any)
		if len(item) != 3 || item["id"] != testBrowserFileID || item["desktop"] != "default" || item["target"] != "desktop" {
			t.Fatalf("unexpected reveal metadata: %v", item)
		}
	}
}

func TestDesktopFilePollAndSocketValidation(t *testing.T) {
	accountID := strings.Repeat("a", 24)
	const defaultUploadID = "11111111-1111-4111-8111-111111111111"
	const accountUploadID = "22222222-2222-4222-8222-222222222222"
	const accountOpenID = "33333333-3333-4333-8333-333333333333"
	s := testServer(t)
	raw := map[string]any{
		"uploads":   []any{map[string]any{"id": defaultUploadID}, map[string]any{"id": defaultUploadID}, map[string]any{"id": accountUploadID, "desktop": accountID}},
		"downloads": []any{map[string]any{"id": accountOpenID, "desktop": accountID}},
		"opens":     []any{map[string]any{"id": accountOpenID, "desktop": accountID}},
	}
	for _, tc := range []struct {
		id   string
		body map[string]any
	}{
		{accountID, raw}, {"default", map[string]any{"sources": map[string]any{"default": raw, accountID: raw}}},
	} {
		if _, err := s.desktopFilePollResult(tc.id, tc.body); err == nil {
			t.Fatal("accepted foreign/mixed brokers")
		}
	}
	result, err := s.desktopFilePollResult("default", raw)
	if err != nil || result["available"] != true || len(result["uploads"].([]any)) != 1 || len(result["downloads"].([]any)) != 0 || len(result["opens"].([]any)) != 0 {
		t.Fatalf("wrong broker projection: %v %v", result, err)
	}
	for _, id := range []string{accountUploadID, accountOpenID} {
		if _, err := s.desktopFileOwner(id, ""); err == nil {
			t.Fatal("foreign request resolved")
		}
	}
	if owner, err := s.desktopFileOwner(defaultUploadID, "default"); err != nil || owner != "default" {
		t.Fatal("default transfer not bound")
	}
	if s.rememberDesktopFileOwner(defaultUploadID, accountID) {
		t.Fatal("transfer rebound to other desktop")
	}
	if _, err := s.desktopFileOwner(defaultUploadID, accountID); err == nil {
		t.Fatal("request overrode known owner")
	}
	if _, err := desktopFilePollScript("", "../escape"); err == nil {
		t.Fatal("non-desktop service selected")
	}
	// Verify desktopFileSocket validation.
	if sock, err := desktopFileSocket(""); err != nil || sock != "/run/desktop-session/files.sock" {
		t.Fatalf("default socket: %q %v", sock, err)
	}
	if sock, err := desktopFileSocket(accountID); err != nil || sock != "/run/desktop-"+accountID+"/files.sock" {
		t.Fatalf("account socket: %q %v", sock, err)
	}
	if _, err := desktopFileSocket("../escape"); err == nil {
		t.Fatal("invalid desktop id accepted")
	}
}

func TestOpenDownloadedFileAcceptsCaseInsensitiveParentOnNoCaseFS(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Downloads")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "report.txt")
	if err := os.WriteFile(file, []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	// Resolve any /var -> /private/var symlink on macOS first so only case differs.
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	f, err := openDownloadedFile(filepath.Join(realDir, "report.txt"))
	if err != nil {
		t.Fatalf("openDownloadedFile failed on real path: %v", err)
	}
	f.Close()

	// On case-insensitive filesystems (macOS/Windows), differing case in parent path must still succeed.
	if paths.NoCase() {
		altDir := filepath.Join(filepath.Dir(realDir), strings.ToLower(filepath.Base(realDir)))
		f, err := openDownloadedFile(filepath.Join(altDir, "report.txt"))
		if err != nil {
			t.Fatalf("openDownloadedFile rejected case-different parent on NoCase FS: %v", err)
		}
		f.Close()
	}
}

func TestDesktopFileBatchNeverDiscoversOtherServices(t *testing.T) {
	script, err := desktopBatchScript("worker", []desktopEntry{{ID: "default"}, {ID: fileDesktopA}})
	if err != nil || strings.Contains(script, "desktop-*") || strings.Contains(script, fileDesktopB) || !strings.HasSuffix(script, " -- desktop-session.service desktop-"+fileDesktopA+".service") {
		t.Fatalf("unexpected desktop discovery: %v %s", err, script)
	}
	for _, id := range []string{"", "../other", "default;true", "*", "session"} {
		if _, err := desktopBatchScript("worker", []desktopEntry{{ID: id}}); err == nil {
			t.Fatalf("accepted %q", id)
		}
	}
}
