package workbench

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestHostToolsRelayIgnoresHTTPProxyAndNeverLeaksAuth(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		python, err = exec.LookPath("python")
	}
	if err != nil {
		t.Skip("python interpreter unavailable")
	}
	var proxyHits atomic.Int32
	trapProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		http.Error(w, "proxy should never be contacted", http.StatusTeapot)
	}))
	defer trapProxy.Close()

	var authSeen atomic.Value
	mcpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authSeen.Store(r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}`))
	}))
	defer mcpServer.Close()

	dir := t.TempDir()
	relay := filepath.Join(dir, "relay.py")
	endpoint := filepath.Join(dir, "endpoint.json")
	cfg, _ := json.Marshal(map[string]any{
		"url":     mcpServer.URL + "/",
		"headers": map[string]string{"Authorization": "Bearer loopback-only-secret"},
	})
	if err := os.WriteFile(relay, []byte(hostToolsRelayScript), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(endpoint, cfg, 0o600); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(python, relay, endpoint)
	cmd.Env = append(os.Environ(),
		"HTTP_PROXY="+trapProxy.URL,
		"http_proxy="+trapProxy.URL,
		"ALL_PROXY="+trapProxy.URL,
		"all_proxy="+trapProxy.URL,
		"NO_PROXY=",
		"no_proxy=",
	)
	cmd.Stdin = strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}` + "\n")
	done := make(chan struct{})
	var out []byte
	var runErr error
	go func() {
		out, runErr = cmd.CombinedOutput()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("host_tools_relay timed out under HTTP_PROXY")
	}
	if runErr != nil {
		t.Fatalf("relay failed: %v (%s)", runErr, out)
	}
	if proxyHits.Load() != 0 {
		t.Fatalf("relay contacted HTTP_PROXY %d times, leaking loopback auth headers", proxyHits.Load())
	}
	if got, _ := authSeen.Load().(string); got != "Bearer loopback-only-secret" {
		t.Fatalf("direct loopback server saw auth=%q", got)
	}
	if !strings.Contains(string(out), `"protocolVersion":"2025-06-18"`) {
		t.Fatalf("unexpected relay output: %s", out)
	}
}
