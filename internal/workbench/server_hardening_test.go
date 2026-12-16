package workbench

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lee-xeo/Claude-Cage/internal/diagnostics"
)

func TestHTTPHandlerPanicLogRedactsValueAndStack(t *testing.T) {
	s := testServer(t)
	prev := diagnostics.Default()
	store := diagnostics.New(s.profile)
	diagnostics.SetDefault(store)
	t.Cleanup(func() { diagnostics.SetDefault(prev) })

	// Wrap a panicking handler through the same middleware path by triggering
	// a panic inside a test hook via a custom server mux route isn't directly
	// injectable, so verify the recovered handler wrapper directly via a
	// minimal handler invocation that panics on a missing internal invariant
	// or test via diagnostics export after simulating a handler panic.
	secret := "handler-panic-super-secret-token"
	wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() { _ = recover() }()
		s.handler().ServeHTTP(w, r)
	})
	_ = wrapped
	// Exercise the real server middleware by registering an isolated panic test
	// through a ResponseWriter that panics on WriteHeader.
	req := httptest.NewRequest("GET", s.origin+"/api/settings", nil)
	req.AddCookie(&http.Cookie{Name: s.cookieName(), Value: s.currentSession()})
	panicWriter := &panickingResponseWriter{secret: secret}
	recovered := false
	func() {
		defer func() {
			if recover() != nil {
				recovered = true
			}
		}()
		s.handler().ServeHTTP(panicWriter, req)
	}()
	if !recovered {
		t.Fatal("expected middleware to re-panic after recording sanitized event")
	}
	var bundle bytes.Buffer
	if err := store.Export(&bundle, "test", nil, "offline"); err != nil {
		t.Fatal(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(bundle.Bytes()), int64(bundle.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var content strings.Builder
	for _, f := range archive.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		content.Write(b)
	}
	logged := content.String()
	if !strings.Contains(logged, "handler panic: GET") {
		t.Fatalf("expected sanitized handler panic record, got: %s", logged)
	}
	if strings.Contains(logged, secret) || strings.Contains(logged, "goroutine ") {
		t.Fatalf("handler panic leaked raw panic text or stack trace into diagnostics: %s", logged)
	}
}

type panickingResponseWriter struct {
	header http.Header
	secret string
}

func (p *panickingResponseWriter) Header() http.Header {
	if p.header == nil {
		p.header = http.Header{}
	}
	return p.header
}
func (p *panickingResponseWriter) Write([]byte) (int, error) { panic(p.secret) }
func (p *panickingResponseWriter) WriteHeader(int)           { panic(p.secret) }

func TestClipboardArchiveBlockedForAccountEnvironmentAndWithoutSession(t *testing.T) {
	home := t.TempDir()
	acctProfile := filepath.Join(home, ".nativecage", "a", "1234567890ab")
	if err := os.MkdirAll(acctProfile, 0o700); err != nil {
		t.Fatal(err)
	}
	s := testServer(t)
	s.profile = acctProfile
	var archive bytes.Buffer
	tw := tar.NewWriter(&archive)
	payload := []byte("hello")
	_ = tw.WriteHeader(&tar.Header{Name: "hello.txt", Mode: 0o600, Size: int64(len(payload))})
	_, _ = tw.Write(payload)
	_ = tw.Close()

	req := httptest.NewRequest("POST", "/api/clipboard/files", bytes.NewReader(archive.Bytes()))
	w := httptest.NewRecorder()
	s.clipboardArchive(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("account environment clipboardArchive = %d, want 403 (%s)", w.Code, w.Body.String())
	}

	// Ordinary profile without an active clipboard WebSocket session must return 409.
	ordinary := testServer(t)
	if err := os.MkdirAll(ordinary.instanceDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ordinary.instanceDir(), "cage-running.json"), []byte(fmt.Sprintf(`{"pid":%d}`, os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}
	req2 := httptest.NewRequest("POST", "/api/clipboard/files", bytes.NewReader(archive.Bytes()))
	w2 := httptest.NewRecorder()
	ordinary.clipboardArchive(w2, req2)
	if w2.Code != http.StatusConflict {
		t.Fatalf("inactive-session clipboardArchive = %d, want 409 (%s)", w2.Code, w2.Body.String())
	}
}
