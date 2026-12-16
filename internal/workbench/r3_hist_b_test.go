//go:build !windows

package workbench

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/diagnostics"
)

// #3 gap: a job whose step panics must appear, sanitized, in the diagnostics
// bundle that the product exports. The panic seam is the one used by
// TestJobManagerContainsCallbackPanics (a run step that panics); the export
// is the product's GET /api/diagnostics/export handler, with the default
// store pointed at the profile exactly as serve() does.
func TestR3Hist_Gap3_PanickedJobAppearsInExportedDiagnostics(t *testing.T) {
	s := testServer(t)
	previous := diagnostics.Default()
	diagnostics.SetDefault(diagnostics.New(s.profile))
	t.Cleanup(func() { diagnostics.SetDefault(previous) })

	const private = "r3-private-panic-text FAKEVALUE123"
	var operation sync.Mutex
	if _, err := s.jobs.submit(&operation, "start", 0, nil, nil, func() error { panic(private) }); err != nil {
		t.Fatal(err)
	}
	s.jobs.workers.Wait()
	if job := s.jobs.snapshot(); job.Running || job.Error == "" {
		t.Fatalf("panicking job did not end as a failure: %+v", job)
	}

	w := request(s, "GET", "/api/diagnostics/export", "", "", true)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("export failed: %d %s", w.Code, w.Body.String())
	}
	archive, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var everything strings.Builder
	var failure *diagnostics.Event
	for _, file := range archive.File {
		r, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(r)
		r.Close()
		everything.Write(data)
		if !strings.HasPrefix(file.Name, "logs/") {
			continue
		}
		scanner := bufio.NewScanner(bytes.NewReader(data))
		for scanner.Scan() {
			var event diagnostics.Event
			if json.Unmarshal(scanner.Bytes(), &event) != nil {
				continue
			}
			if event.Source == "task" && event.Level == "error" && strings.HasPrefix(event.Message, "start:") && strings.Contains(event.Message, errJobPanic.Error()) {
				found := event
				failure = &found
			}
		}
	}
	if failure == nil {
		t.Fatalf("exported bundle has no record of the panicked job's failure")
	}
	t.Logf("bundle records the job failure: level=%s source=%s message=%q", failure.Level, failure.Source, failure.Message)
	bundle := everything.String()
	if strings.Contains(bundle, private) || strings.Contains(bundle, "FAKEVALUE123") {
		t.Fatal("bundle contains the private panic value")
	}
	if strings.Contains(bundle, "goroutine ") || strings.Contains(bundle, "panic(") || regexp.MustCompile(`\.go:[0-9]+`).MatchString(bundle) {
		t.Fatal("bundle contains a panic stack trace")
	}
}

// L-07: an upload to POST /api/clipboard/files must be imported into the
// guest target (clipboard session and Desktop) that was current when that
// request started. The handler reads the target only after the whole archive
// has been received, so a clipboard target switch during the upload
// redirects the files. The guest is replaced by a stand-in OpenSSH client
// that records the remote command and returns a fictitious guest path.
func TestR3Hist_L07_ClipboardImportTargetBoundToRequest(t *testing.T) {
	h := newFakeSSHHost(t)
	h.dir(t, "usr/bin")
	record := filepath.Join(t.TempDir(), "remote-command.log")
	script := "#!" + h.bash + "\n" +
		"printf '%s\\n' \"$@\" > '" + record + "'\n" +
		"/bin/cat > /dev/null\n" +
		"printf '%s\\n' '{\"paths\":[\"/run/r3-fictitious-clipboard/r3-note.txt\"]}'\n"
	if err := os.WriteFile(h.path("usr/bin/ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(h.path("usr/bin/ssh"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", t.TempDir())

	s := testServer(t)
	if err := os.MkdirAll(s.instanceDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.instanceDir(), "cage-running.json"), []byte(fmt.Sprintf(`{"pid":%d}`, os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}
	if !s.vmRunning() {
		t.Fatal("test fixture: environment not reported as running")
	}

	folder := filepath.Join(t.TempDir(), "r3-folder")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "r3-note.txt"), []byte("fictitious clipboard note\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var wire bytes.Buffer
	if err := writeClipboardArchive(&wire, []string{folder}); err != nil {
		t.Fatal(err)
	}
	archive := wire.Bytes()

	const startSession, laterSession = "r3-session-A", "r3-session-B"
	const laterDesktop = "bbbbbbbbbbbbbbbbbbbbbbbb"
	upload := func(switchDuringUpload bool) (string, string) {
		t.Helper()
		_ = os.Remove(record)
		s.mu.Lock()
		s.clipboardGuestSession, s.clipboardDesktop = startSession, ""
		s.mu.Unlock()
		body, writer := io.Pipe()
		req := httptest.NewRequest("POST", s.origin+"/api/clipboard/files", body)
		req.Header.Set("Origin", s.origin)
		req.Header.Set("Content-Type", "application/x-tar")
		req.AddCookie(&http.Cookie{Name: s.cookieName(), Value: s.currentSession()})
		rec := httptest.NewRecorder()
		done := make(chan struct{})
		go func() {
			defer close(done)
			s.handler().ServeHTTP(rec, req)
		}()
		// A pipe write returns only once the handler has read it: the
		// request has started and is receiving its archive.
		if _, err := writer.Write(archive[:512]); err != nil {
			t.Fatal(err)
		}
		if switchDuringUpload {
			// Another clipboard connection (a different Desktop) takes
			// over while the first upload is still in flight.
			s.mu.Lock()
			s.clipboardGuestSession, s.clipboardDesktop = laterSession, laterDesktop
			s.mu.Unlock()
		}
		if _, err := writer.Write(archive[512:]); err != nil {
			t.Fatal(err)
		}
		_ = writer.Close()
		select {
		case <-done:
		case <-time.After(60 * time.Second):
			t.Fatal("upload did not finish")
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("upload failed: %d %s", rec.Code, rec.Body.String())
		}
		data, err := os.ReadFile(record)
		if err != nil {
			t.Fatalf("stand-in guest was not reached: %v", err)
		}
		remote := string(data)
		importArgs := remote
		if i := strings.Index(remote, "--import"); i >= 0 {
			importArgs = strings.TrimSpace(remote[i:])
		}
		var uploaded struct {
			Files string `json:"files"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &uploaded)
		return importArgs, s.clipboardFileSelection(uploaded.Files).DesktopID
	}

	// Control: with no switch, the import goes to the starting target.
	importArgs, desktop := upload(false)
	t.Logf("control (no switch): guest import ran with %q; selection registered for desktop %q", importArgs, desktop)
	if !strings.Contains(importArgs, "--session "+startSession) || strings.Contains(importArgs, "--desktop") || desktop != "" {
		t.Fatalf("test fixture: control upload did not reach the starting target: %q %q", importArgs, desktop)
	}

	importArgs, desktop = upload(true)
	t.Logf("request started with session=%s desktop=<default>; guest import ran with %q; selection registered for desktop %q", startSession, importArgs, desktop)
	if !strings.Contains(importArgs, "--session "+startSession) || strings.Contains(importArgs, laterSession) || strings.Contains(importArgs, laterDesktop) || desktop != "" {
		t.Fatalf("import target followed a clipboard switch made during the upload instead of the request that started it: %q, desktop %q", importArgs, desktop)
	}
}

// L-08 (host side): cancelling a pending desktop file request must still be
// possible while Cage is locked, or the guest request is left waiting.
func TestR3Hist_L08_CancelDesktopUploadWhileLocked(t *testing.T) {
	s := testServer(t)
	body := `{"target":"desktop","id":"00000000-1111-4222-8333-444444444444"}`
	control := request(s, "POST", "/api/input/files/cancel", s.origin, body, true)
	t.Logf("unlocked control: %d %s", control.Code, strings.TrimSpace(control.Body.String()))
	if control.Code == http.StatusLocked {
		t.Fatal("test fixture: unlocked server already answers 423")
	}
	s.account.lock()
	w := request(s, "POST", "/api/input/files/cancel", s.origin, body, true)
	t.Logf("locked: %d %s", w.Code, strings.TrimSpace(w.Body.String()))
	if w.Code == http.StatusLocked {
		t.Fatalf("cancel of a desktop upload is refused with 423 while locked; the guest request is never released")
	}
}
