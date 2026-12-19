package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func checkQuarantinedProfile(t *testing.T, s *Server) {
	t.Helper()
	if s.hasDefaultDesktop() {
		t.Fatal("quarantined desktop attached")
	}
	if err := s.attach(); !errors.Is(err, errEnvironmentShared) {
		t.Fatal("attach was not blocked before guest access", err)
	}
	if err := s.startEnvironment(false); !errors.Is(err, errEnvironmentShared) {
		t.Fatal("boot was not blocked", err)
	}
	for _, url := range []string{"/api/desktop-instances", "/api/claude-accounts"} {
		w := request(s, "GET", url, "", "", true)
		var body struct {
			Single    bool  `json:"single_desktop"`
			Conflict  bool  `json:"legacy_conflict"`
			Accounts  []any `json:"accounts"`
			Instances []any `json:"instances"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &body) != nil || !body.Single || !body.Conflict || len(body.Accounts)+len(body.Instances) != 0 || strings.Contains(w.Body.String(), "@") {
			t.Fatalf("unsafe catalog %s: %d %s", url, w.Code, w.Body)
		}
	}
	for _, tc := range [][2]string{{"POST", "/api/start"}, {"POST", "/api/desktop-instances"}, {"GET", "/api/browser/files/saved"}, {"GET", "/api/browser/files/downloads/1234/content"}, {"GET", "/api/claude-desktop/vnc-credentials"}, {"GET", "/api/claude-desktop/vnc"}, {"POST", "/api/claude-desktop/resize"}, {"POST", "/api/claude-account-browsers"}} {
		w := request(s, tc[0], tc[1], s.origin, "{}", true)
		if w.Code < 400 || w.Code >= 500 || strings.Contains(w.Body.String(), "@") {
			t.Errorf("%s: %d %s", tc[1], w.Code, w.Body)
		}
	}
}

// The sidebar reads the instance catalog directly. No separate selection API
// should be able to read state or start a desktop, even for a signed-in user.
func TestDesktopSidebarDirectRoutes(t *testing.T) {
	s := testServer(t)
	enrollObserved(t, s, observedAccount("sidebar@example.invalid"))
	if w := request(s, "GET", "/api/desktop-instances", s.origin, "", true); w.Code != http.StatusOK {
		t.Fatalf("desktop catalog unavailable: %d", w.Code)
	}
	if w := request(s, "GET", "/api/desktop-picker", s.origin, "", true); w.Code != http.StatusNotFound {
		t.Fatalf("unexpected selection catalog: %d", w.Code)
	}
	w := request(s, "POST", "/api/desktop-picker/default", s.origin, "{}", true)
	if w.Code != http.StatusNotFound && w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("unexpected selection action: %d", w.Code)
	}
}

func TestEnvironmentSingleMainAndIndependent(t *testing.T) {
	home := t.TempDir()
	for _, s := range []*Server{testServer(t), environmentFixture(t, home, "a")} {
		if err := s.allowEnvironmentDesktop("default"); err != nil {
			t.Fatal(err)
		}
		a := enrollObserved(t, s, observedAccount("first@example.invalid"))
		path := filepath.Join(s.profile, "claude-accounts.json")
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, body := range []string{"{}", `{"account_id":"` + a.ID + `"}`} {
			w := request(s, "POST", "/api/desktop-instances", s.origin, body, true)
			if w.Code != http.StatusConflict {
				t.Fatal("second desktop admitted", w.Code, w.Body)
			}
		}
		if _, err := s.selectClaudeAccount("", true, ""); !errors.Is(err, errEnvironmentShared) {
			t.Fatal("second CLI login", err)
		}
		if err := s.changeAccountDesktop(t.Context(), a.ID, a, "start"); !errors.Is(err, errEnvironmentShared) {
			t.Fatal("started unbound desktop", err)
		}
		if err := s.changeAccountDesktop(t.Context(), a.ID, a, "browser"); !errors.Is(err, errEnvironmentShared) {
			t.Fatal("started unbound browser", err)
		}
		after, err := os.ReadFile(path)
		if err != nil || string(before) != string(after) {
			t.Fatal("registry changed after rejection")
		}
		var cat struct {
			Single    bool           `json:"single_desktop"`
			Instances []desktopEntry `json:"instances"`
		}
		w := request(s, "GET", "/api/desktop-instances", "", "", true)
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &cat) != nil || !cat.Single || len(cat.Instances) != 1 || cat.Instances[0].ID != "default" {
			t.Fatal(w.Code, w.Body)
		}
	}
}
func TestEnvironmentQuarantineImplicitDefault(t *testing.T) {
	for _, list := range []claudeAccountList{
		{Accounts: []claudeAccount{}, PendingDesktop: strings.Repeat("a", 24)},
		{Accounts: []claudeAccount{{ID: strings.Repeat("c", 24), Email: "a@example.invalid", DesktopInstanceID: strings.Repeat("b", 24)}}},
		{Accounts: []claudeAccount{}, DismissedDefaults: []string{strings.Repeat("c", 64), strings.Repeat("b", 64)}},
	} {
		s := testServer(t)
		if err := writePrivate(filepath.Join(s.profile, "claude-accounts.json"), list); err != nil {
			t.Fatal(err)
		}
		checkQuarantinedProfile(t, s)
	}
}
func TestEnvironmentLegacyMainSingleIdentity(t *testing.T) {
	s := testServer(t)
	a := claudeAccount{ID: strings.Repeat("a", 24), Email: "one@example.invalid", Source: "managed", Organization: "test"}
	reg := claudeAccountList{Accounts: []claudeAccount{a}}
	path := filepath.Join(s.profile, "claude-accounts.json")
	if err := writePrivate(path, reg); err != nil {
		t.Fatal(err)
	}
	list, err := s.loadClaudeAccounts()
	if err != nil || len(list.Accounts) != 1 || list.Accounts[0].ID != a.ID {
		t.Fatal(err)
	}
	if err := s.saveClaudeAccounts(list); err != nil {
		t.Fatal(err)
	}
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{}}); err != nil {
		t.Fatal(err)
	}
	other := a
	other.Email = "second@example.invalid"
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{other}}); !errors.Is(err, errEnvironmentIdentity) {
		t.Fatal("pin lost after removal", err)
	}
	if err := s.saveClaudeAccounts(reg); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(s.profile, "account-owner.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.loadClaudeAccounts(); !errors.Is(err, errEnvironmentDamaged) {
		t.Fatal("rebound despite missing pin", err)
	}
}
func TestEnvironmentSingleConcurrentEnrollment(t *testing.T) {
	s := testServer(t)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, suffix := range []string{"a", "b"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.claudeAccounts.mu.Lock()
			defer s.claudeAccounts.mu.Unlock()
			results <- s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{{ID: strings.Repeat(suffix, 24), Email: suffix + "@example.invalid"}}})
		}()
	}
	wg.Wait()
	close(results)
	var wins, denied int
	for err := range results {
		if err == nil {
			wins++
		} else if errors.Is(err, errEnvironmentIdentity) {
			denied++
		}
	}
	if wins != 1 || denied != 1 {
		t.Fatalf("wins %d, denied %d", wins, denied)
	}
}
func TestEnvironmentForeignLiveDesktop(t *testing.T) {
	s := testServer(t)
	id := strings.Repeat("d", 24)
	stopped := 0
	s.desktopAction = func(_ context.Context, requested string, _ claudeAccount, action string) error {
		if requested != id || action != "stop" {
			t.Fatalf("unexpected action %s on %s", action, requested)
		}
		stopped++
		return nil
	}
	if err := s.reconcileDesktops(t.Context(), map[string]desktopObservation{id: {Running: true}}); !errors.Is(err, errEnvironmentShared) || stopped != 1 {
		t.Fatal(err, stopped)
	}
	if err := s.allowEnvironmentDesktop("default"); err != nil {
		t.Fatal(err)
	}
}
func TestEnvironmentNativeRequestsNeverQueued(t *testing.T) {
	s := testServer(t)
	for _, action := range []string{
		"openAccountEnvironment", "listAccountEnvironments", "accountEnvironments",
		"accountQueueReply", "accountQueueStatus", "cancelAccountQueue", "shareAccountProject", "tileAccountWindows", "setAccountKeepRunning", "openMainBrowser", "mainBrowserReply",
	} {
		body := `{"request":{"action":"` + action + `"},"connection_id":"test"}`
		r := httptest.NewRequest("POST", s.origin+"/api/agent/native", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: s.cookieName() + "-desktop", Value: trustedViewProof(s.token)})
		w := httptest.NewRecorder()
		s.agentNative(w, r)
		if w.Code != http.StatusForbidden || len(s.agentNativeQueue.items) != 0 {
			t.Fatal(action, w.Code)
		}
	}
}

func TestEnvironmentForbidsExplicitAutoHandoff(t *testing.T) {
	s := &Server{profile: t.TempDir()}
	yes := true
	if _, err := s.createTerminal(terminalRequest{Kind: "claude", AutoHandoff: &yes}); !errors.Is(err, errEnvironmentShared) {
		t.Fatal("automatic handoff accepted", err)
	}
	if _, _, err := s.prepareTerminalConversation("", claudeSelection{}, "", &yes, "", ""); !errors.Is(err, errEnvironmentShared) {
		t.Fatal("shared conversation bypassed handoff policy", err)
	}
	if entries, err := os.ReadDir(s.profile); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}

func TestEnvironmentResumeCannotImportAnotherProfile(t *testing.T) {
	s := testServer(t)
	a := enrollObserved(t, s, observedAccount("first@example.invalid"))
	record := &mobileRecord{}
	bound := claudeSelection{ID: a.ID, GuestID: a.guestID(), Subject: a.subject()}
	record.Account = bound
	if err := s.checkEnvironmentResume(record); err != nil {
		t.Fatal(err)
	}
	for _, sel := range []claudeSelection{
		{ID: a.ID, GuestID: a.guestID(), Subject: observedAccount("other@example.invalid").subject()},
		{ID: a.ID, GuestID: strings.Repeat("a", 24), Subject: a.subject()},
		{ID: strings.Repeat("b", 24), GuestID: "default", Subject: a.subject()},
		{Subject: observedAccount("other@example.invalid").subject()},
	} {
		record.Account = sel
		if err := s.checkEnvironmentResume(record); !errors.Is(err, errEnvironmentIdentity) {
			t.Fatal("stale identity", err)
		}
	}
	record.Account = bound
	record.ResumeTranscript = "stale transcript"
	if err := s.checkEnvironmentResume(record); !errors.Is(err, errEnvironmentShared) {
		t.Fatal("stale transfer", err)
	}
}
