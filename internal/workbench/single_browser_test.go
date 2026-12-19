package workbench

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSingleBrowserOwnership(t *testing.T) {
	base := filepath.Join(t.TempDir(), ".nativecage")
	child := filepath.Join(base, "a", "1")
	if browserOwnerFor("windows", base, true) != browserOwnerMain ||
		browserOwnerFor("windows", child, true) != browserOwnerLauncher ||
		browserOwnerFor("windows", base, false) != "" ||
		browserOwnerFor("linux", child, true) != "" || browserOwnerFor("darwin", base, true) != "" {
		t.Fatal("unexpected browser owner")
	}
	for _, owner := range []string{browserOwnerMain, browserOwnerLauncher} {
		s := testServer(t)
		s.browserOwner = owner
		response := request(s, "GET", "/api/status", "", "", true)
		var view struct {
			Single bool   `json:"single_browser"`
			Owner  string `json:"browser_owner"`
		}
		if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &view) != nil || !view.Single || view.Owner != owner {
			t.Fatalf("missing owner in status: %d %s", response.Code, response.Body.String())
		}
	}
}

func TestSingleBrowserRefusesAlternateProfilesWithoutDeletingData(t *testing.T) {
	for _, owner := range []string{browserOwnerMain, browserOwnerLauncher} {
		s := testServer(t)
		s.browserOwner = owner
		id := strings.Repeat("a", 24)
		a := claudeAccount{ID: id, Source: "managed", Label: "工作", Number: 3, BrowserProfile: true, DesktopInstanceID: id}
		if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{a}, DefaultDesktopRemoved: true}); err != nil {
			t.Fatal(err)
		}
		legacy := filepath.Join(s.profile, "browser-profiles.json")
		if err := os.WriteFile(legacy, []byte("legacy"), 0600); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{
			"/api/claude-account-browsers", "/api/browser-profiles", "/api/browser-profiles/" + id + "/clone", "/api/browser-profiles/" + id + "/open",
			"/api/desktop-instances/" + id + "/browser", "/api/desktop-instances/" + id + "/browser-ip", "/api/desktop-instances/" + id + "/browser-claude",
		} {
			response := request(s, "POST", path, s.origin, `{"account_id":"`+id+`"}`, true)
			if response.Code != http.StatusForbidden {
				t.Fatalf("%s: %d, %s", path, response.Code, response.Body.String())
			}
		}
		if response := request(s, "DELETE", "/api/browser-profiles/"+id, s.origin, "", true); response.Code != http.StatusForbidden {
			t.Fatal("legacy profile may be deleted")
		}
		if err := s.changeAccountDesktop(t.Context(), id, a, "browser"); !errors.Is(err, errSingleBrowser) {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(legacy); err != nil || string(got) != "legacy" {
			t.Fatal("legacy profiles modified")
		}
		list, err := s.loadClaudeAccounts()
		if err != nil || list.find(id) == nil || !list.find(id).BrowserProfile {
			t.Fatal("old account metadata lost", err)
		}
		command, err := s.routeAccountCommand(t.Context(), id, "true")
		if err != nil || strings.Contains(command, "ACCOUNT_BROWSER") || !strings.Contains(command, "LOGIN_OWNER="+id) {
			t.Fatal("legacy browser still used to log in", err)
		}
	}
}

func TestSingleBrowserDelegationKeepsEditorAndAuthorization(t *testing.T) {
	s := testServer(t)
	s.browserOwner = browserOwnerLauncher
	for _, path := range []string{"new", "navigate", "internal-page", "settings", "extensions", "history", "cookies", "preferences", "extensions/upload"} {
		w := request(s, "POST", "/api/browser/"+path, s.origin, `{"url":"https://example.org/"}`, true)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	for _, path := range []string{"tabs", "ime", "editor", "editor-restart", "resume-authorization"} {
		if !s.browserActionAllowed(path, nil) {
			t.Fatalf("blocked %s", path)
		}
	}
	s.ready = true
	s.browserControl = browserClientForTest(t, s, browserTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/new" {
			t.Fatal(r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"id":"tab"}`))}, nil
	}))
	for _, raw := range []string{`{"url":"https://claude.ai/oauth/authorize?state=fixture"}`, `{"incognito":true,"url":"https://login.tailscale.com/a/test"}`} {
		response := request(s, "POST", "/api/browser/new", s.origin, raw, true)
		if response.Code != 200 {
			t.Fatal(response.Code, response.Body.String())
		}
	}
	if s.browserActionAllowed("new", &browserInput{Incognito: true, URL: "https://login.tailscale.com.example.org/a/test"}) {
		t.Fatal("untrusted sign-in allowed")
	}
	const snapshot = `{"profiles":[{"name":"old-profile"}],"active":"old-tab","tabs":[{"id":"old-tab","kind":"web"},{"id":"editor","kind":"editor"},{"id":"temporary","login":true}]}`
	result, err := s.browserStateForHost([]byte(snapshot))
	if err != nil || strings.Contains(string(result), "old-") || !strings.Contains(string(result), "temporary") || !strings.Contains(string(result), "editor") {
		t.Fatal(string(result), err)
	}
	s.browserOwner = browserOwnerMain
	if !s.browserActionAllowed("new", &browserInput{URL: "https://example.org/"}) {
		t.Fatal("blocked ordinary main browser")
	}
	result, err = s.browserStateForHost([]byte(snapshot))
	if err != nil || !strings.Contains(string(result), "old-tab") || strings.Contains(string(result), "old-profile") {
		t.Fatal(string(result), err)
	}
}

func TestSingleBrowserLoginReuseDisabled(t *testing.T) {
	s := testServer(t)
	s.browserOwner = browserOwnerMain
	s.preferences.ReuseClaudeLogin = true
	w := request(s, "GET", "/api/settings", s.origin, "", true)
	var input Settings
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &input) != nil || input.ReuseClaudeLogin {
		t.Fatal("legacy login reuse is visible")
	}
	input.ReuseClaudeLogin = true
	body, _ := json.Marshal(input)
	r := httptest.NewRequest("POST", s.origin+"/api/settings", strings.NewReader(string(body)))
	r.Header.Set("Content-Type", "application/json")
	result := httptest.NewRecorder()
	v, ok := s.proposed(result, r)
	if !ok || v.Preferences.ReuseClaudeLogin {
		t.Fatal("login reuse was not rejected", result.Body.String())
	}
}

func TestSingleBrowserLinkRequiresLocalView(t *testing.T) {
	s := testServer(t)
	s.browserOwner = browserOwnerLauncher
	r := httptest.NewRequest("GET", s.origin+"/api/browser/events", nil)
	if s.allowsBrowserLinks(r) {
		t.Fatal("untrusted browser got link events")
	}
	r.AddCookie(&http.Cookie{Name: s.cookieName() + "-desktop", Value: trustedViewProof(s.token)})
	if !s.allowsBrowserLinks(r) {
		t.Fatal("trusted view blocked")
	}
	r.Header.Set(connectionHeader, "remote")
	if s.allowsBrowserLinks(r) {
		t.Fatal("remote view got link events")
	}
	const frame = "event: browser-link\ndata: {\"url\":\"https://example.org/\"}\n\n"
	const next = "event: desktop-update\ndata: {}\n\n"
	for _, allowed := range []bool{true, false} {
		stream := httptest.NewRecorder()
		err := s.writeBrowserEventsForView(t.Context(), stream, strings.NewReader(frame+next), allowed)
		want := next
		if allowed {
			want = frame + next
		}
		if err != nil || stream.Body.String() != want {
			t.Fatalf("allowed=%t stream=%q err=%v", allowed, stream.Body.String(), err)
		}
	}
}
