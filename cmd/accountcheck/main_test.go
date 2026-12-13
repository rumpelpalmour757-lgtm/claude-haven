package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCrossCheckRequiresExplicitRefusal(t *testing.T) {
	// A timeout, a missing cookie, or a server error cannot prove isolation.
	for _, status := range []int{http.StatusOK, http.StatusUnauthorized, http.StatusInternalServerError} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c, err := r.Cookie("destination")
			if err != nil || c.Value != "foreign" || r.URL.Path != "/api/account" {
				t.Error("wrong test credential or endpoint")
			}
			w.WriteHeader(status)
		}))
		p := profile{client: s.Client(), origin: s.URL, cookie: http.Cookie{Name: "destination", Value: "own"}}
		got := p.refuses(context.Background(), "foreign")
		s.Close()
		if got != (status == http.StatusUnauthorized) || p.cookie.Value != "own" {
			t.Fatalf("status %d returned %v", status, got)
		}
		if p.refuses(context.Background(), "foreign") {
			t.Fatal("connection failure counted as success")
		}
	}
}

func TestControllerDoesNotInheritUserProfiles(t *testing.T) {
	home := t.TempDir()
	for _, k := range []string{"NATIVECAGE_CONFIG", "USERPROFILE", "HOME", "LIMA_HOME", "AGENT_VM_STATE_DIR", "CAGE_DESKTOP_OWNER_PID", "HTTP_PROXY", "OPENAI_API_KEY", "ANTHROPIC_API_KEY"} {
		t.Setenv(k, "sentinel-must-not-be-copied")
	}
	p, err := newProfile(home, "Test-A")
	if err != nil {
		t.Fatal(err)
	}
	other, err := newProfile(home, "Test-B")
	if err != nil || other.dir == p.dir || p.password == other.password {
		t.Fatal("test profiles overlap")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := p.command(t.Context(), exe, "serve")
	env := strings.Join(cmd.Environ(), "\n")
	if cmd.Dir != home || strings.Contains(env, "sentinel-must-not-be-copied") || !strings.Contains(env, "NATIVECAGE_CONFIG="+filepath.Join(p.dir, "config.json")) {
		t.Fatal("temporary controller borrowed parent state")
	}
}

func TestMissingRuntimeStopsAtPreflight(t *testing.T) {
	root := t.TempDir()
	if got := missingComponent(root); got != "NativeCage.exe" {
		t.Fatal(got)
	}
	if err := os.WriteFile(filepath.Join(root, "NativeCage.exe"), []byte("placeholder"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := missingComponent(root); got != "resources/ncage.exe" {
		t.Fatal(got)
	}
}
