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
	"testing"
)

func standardRequest(s *Server, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, s.origin+path, strings.NewReader(body))
	r.Header.Set("Origin", s.origin)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set(connectionHeader, "local")
	r.AddCookie(&http.Cookie{Name: s.cookieName(), Value: s.currentSession()})
	r.AddCookie(&http.Cookie{Name: s.cookieName() + "-desktop", Value: trustedViewProof(s.token)})
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, r)
	return w
}

func TestStandardEnrollmentBoundary(t *testing.T) {
	const path = "/api/standard-desktops"
	const confirm = `{"confirm":true}`
	s := testServer(t)
	if w := request(s, "POST", path, s.origin, confirm, true); w.Code != 403 {
		t.Fatal("browser enrolled", w.Code, w.Body)
	}
	if w := standardRequest(s, "POST", path, "{}"); w.Code != 400 {
		t.Fatal(w.Code, w.Body)
	}
	if w := standardRequest(s, "GET", "/api/status", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"standard_available":true`) {
		t.Fatal("missing local opt-in", w.Code, w.Body)
	}
	if w := standardRequest(s, "POST", path, confirm); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if w := standardRequest(s, "POST", path, confirm); w.Code != 409 {
		t.Fatal("duplicate enrollment", w.Code, w.Body)
	}
	for _, path := range []string{"/api/status", "/api/claude-accounts", "/api/desktop-instances"} {
		w := standardRequest(s, "GET", path, "")
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"single_desktop":false`) {
			t.Fatal(path, w.Code, w.Body)
		}
	}
	existing := testServer(t)
	enrollObserved(t, existing, observedAccount("owner@example.invalid"))
	for _, locked := range []*Server{existing, environmentFixture(t, t.TempDir(), "b")} {
		if err := locked.enableStandardDesktops(); !errors.Is(err, errStandardConflict) || locked.standardDesktops() {
			t.Fatal("overwrote pinned profile", err)
		}
	}
}

func TestStandardTwoDesktopRoundTrip(t *testing.T) {
	s := testServer(t)
	if err := s.enableStandardDesktops(); err != nil {
		t.Fatal(err)
	}
	var ids []string
	observations := map[string]desktopObservation{}
	p1 := desktopPreferences{"zh-CN", "Asia/Macau", "1.5"}
	p2 := desktopPreferences{"en-US", "UTC", "1"}
	for i, p := range []desktopPreferences{p1, p2} {
		w := standardRequest(s, "POST", "/api/desktop-instances", "{}")
		var entry desktopEntry
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &entry) != nil || !validClaudeID(entry.ID) {
			t.Fatal(w.Code, w.Body)
		}
		id := entry.ID
		ids = append(ids, id)
		path := "/api/desktop-instances/" + id + "/preferences"
		body, _ := json.Marshal(p)
		if w := standardRequest(s, "PUT", path, string(body)); w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
		identity := observedAccount([]string{"a@example.invalid", "b@example.invalid"}[i])
		observations[id] = desktopObservation{Running: true, Identity: &identity}
		if err := s.reconcileDesktops(t.Context(), observations); err != nil {
			t.Fatal(err)
		}
	}
	if ids[0] == ids[1] {
		t.Fatal("pending slot reused after enrollment")
	}
	s2 := testServer(t)
	s2.profile = s.profile
	list, err := s2.loadClaudeAccounts()
	if err != nil || !list.Standard || len(list.Accounts) != 2 || list.desktopCount() != 3 || list.Scheduling.SwitchPolicy != "wait" {
		t.Fatal("unexpected registry", list, err)
	}
	if _, err := s2.soleEnvironmentDesktop(); !errors.Is(err, errEnvironmentShared) {
		t.Fatal("ambiguous default", err)
	}
	for _, i := range []int{0, 1, 0} {
		id := ids[i]
		a := list.desktopOwner(id)
		if a == nil || a.subject() != observations[id].Identity.subject() {
			t.Fatal("wrong identity")
		}
		if err := s2.allowEnvironmentDesktop(id); err != nil {
			t.Fatal(err)
		}
		p, err := s2.desktopLaunchPreferences(id, *a)
		if err != nil || p != []desktopPreferences{p1, p2}[i] || !strings.Contains(p.envPrefix(), "CAGE_ACCOUNT_SCALE="+p.Scale+" ") {
			t.Fatal("wrong launch settings", p, err)
		}
		w := standardRequest(s, "GET", "/api/desktop-instances/"+id+"/preferences", "")
		var got desktopPreferences
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got != p {
			t.Fatal(w.Code, w.Body)
		}
	}
	if _, err := s2.desktopLaunchPreferences(ids[0], *list.desktopOwner(ids[1])); err == nil {
		t.Fatal("stale pane accepted")
	}
	if err := s2.checkDesktopIdentity(&list, ids[0], *observations[ids[1]].Identity); !errors.Is(err, errStandardIdentity) {
		t.Fatal("cross-account login", err)
	}
	if err := s2.checkDesktopIdentity(&list, "default", *observations[ids[0]].Identity); !errors.Is(err, errStandardIdentity) {
		t.Fatal("redirected default", err)
	}
	if err := s2.allowEnvironmentDesktop(strings.Repeat("e", 24)); err == nil {
		t.Fatal("unknown desktop admitted")
	}
	a, b := list.desktopOwner(ids[0]), list.desktopOwner(ids[1])
	a.DesktopInstanceID, b.DesktopInstanceID = b.DesktopInstanceID, a.DesktopInstanceID
	if err := s2.saveClaudeAccounts(list); !errors.Is(err, errStandardIdentity) {
		t.Fatal("swapped pins", err)
	}
	if err := os.Remove(filepath.Join(s.profile, standardFile)); err != nil {
		t.Fatal(err)
	}
	if err := s.checkDesktopEnvironment(); err == nil {
		t.Fatal("missing manifest unlocked previously bound profile")
	}
}

func TestStandardDesktopPreferenceBoundary(t *testing.T) {
	s := testServer(t)
	id := strings.Repeat("a", 24)
	path := "/api/desktop-instances/" + id + "/preferences"
	if w := standardRequest(s, "PUT", path, `{"language":"en-US"}`); w.Code != 404 {
		t.Fatal("single mode", w.Code)
	}
	if err := s.enableStandardDesktops(); err != nil {
		t.Fatal(err)
	}
	if w := standardRequest(s, "GET", path, ""); w.Code != 404 {
		t.Fatal("unknown desktop", w.Code)
	}
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{}, PendingDesktop: id}); err != nil {
		t.Fatal(err)
	}
	if w := request(s, "PUT", path, s.origin, "{}", true); w.Code != 403 {
		t.Fatal("non-native write", w.Code)
	}
	for _, body := range []string{`{"scale":"8"}`, `{"language":"xx"}`, `{"timezone":"../invalid"}`} {
		if w := standardRequest(s, "PUT", path, body); w.Code != 400 {
			t.Fatal(body, w.Code, w.Body)
		}
	}
	if w := standardRequest(s, "PUT", path, `{"scale":"1"}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	l, err := s.loadClaudeAccounts()
	if err != nil || !l.deleteDesktop(id) {
		t.Fatal(err)
	}
	if err = s.saveClaudeAccounts(l); err != nil {
		t.Fatal(err)
	}
	l, err = s.loadClaudeAccounts()
	if err != nil || len(l.DesktopPreferences) != 0 {
		t.Fatal("stale preferences", err)
	}
	v, ok := accountDesktopCredentials([]byte("123456781 1"))
	if !ok || v["display_scale"] != 1.0 {
		t.Fatal(v, ok)
	}
}

func TestStandardRejectsAutomaticCodeAndPendingBrowserDeletion(t *testing.T) {
	s := testServer(t)
	if err := s.enableStandardDesktops(); err != nil {
		t.Fatal(err)
	}
	l, err := s.loadClaudeAccounts()
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.configureAccountBrowser(t.Context(), &l, "", "draft", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.saveClaudeAccounts(l); err != nil {
		t.Fatal(err)
	}
	if !l.pendingBrowserDesktop(id) || l.deleteDesktop(id) || !l.hasDesktop(id) {
		t.Fatal("draft lost before cancellation")
	}
	for _, requested := range []string{"", "auto"} {
		if _, err := s.selectClaudeAccount(requested, false, ""); err == nil {
			t.Fatal("automatic CLI selection", requested)
		}
	}
}

func TestStandardInterruptedEnrollment(t *testing.T) {
	for _, changed := range []bool{false, true} {
		s := testServer(t)
		if err := s.enableStandardDesktops(); err != nil {
			t.Fatal(err)
		}
		id := strings.Repeat("a", 24)
		old := claudeAccountList{Accounts: []claudeAccount{}, PendingDesktop: id}
		if err := s.saveClaudeAccounts(old); err != nil {
			t.Fatal(err)
		}
		l, err := s.loadClaudeAccounts()
		if err != nil {
			t.Fatal(err)
		}
		login := observedAccount("resume@example.invalid")
		l.bindDesktop(id, login)
		if err = l.prepareCLIAccounts(); err != nil {
			t.Fatal(err)
		}
		// Simulate a power loss just after committing the pins and before writing the registry.
		if err = s.checkEnvironmentAccounts(&l, true); err != nil {
			t.Fatal(err)
		}
		if changed {
			if err = writePrivate(filepath.Join(s.profile, "claude-accounts.json"), map[string]any{"unexpected": true}); err != nil {
				t.Fatal(err)
			}
		}
		loaded, err := s.loadClaudeAccounts()
		if changed {
			if !errors.Is(err, errEnvironmentDamaged) {
				t.Fatal("overwrote unrelated data", err)
			}
			continue
		}
		if err != nil || loaded.desktopOwner(id) == nil || loaded.desktopOwner(id).subject() != login.subject() || loaded.PendingDesktop != "" {
			t.Fatal("recovery failed", err)
		}
		m, err := s.readStandardManifest()
		if err != nil || m.Recovery != nil {
			t.Fatal("journal not cleared", err)
		}
	}
}

func TestStandardBrowserRequiresOwnCodeLogin(t *testing.T) {
	s := testServer(t)
	if err := s.enableStandardDesktops(); err != nil {
		t.Fatal(err)
	}
	oid, other := strings.Repeat("1", 24), strings.Repeat("2", 24)
	identity := observedAccount("same@example.invalid")
	owner := claudeAccount{ID: oid, Source: "managed", BrowserProfile: true, CodeUnlinked: true, Email: identity.Email, Organization: identity.Organization, DesktopInstanceID: oid}
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{owner}, PendingLogin: other}); err != nil {
		t.Fatal(err)
	}
	s.claudeAccounts.probe = func(_ context.Context, id string) (claudeGuestSnapshot, error) {
		if id != other {
			t.Fatal("wrong probe", id)
		}
		return identity, nil
	}
	var discarded string
	s.claudeAccounts.discardProfile = func(_ context.Context, id string) error { discarded = id; return nil }
	if err := s.refreshClaude(t.Context(), other, true); err != nil {
		t.Fatal(err)
	}
	l, err := s.loadClaudeAccounts()
	if err != nil || l.PendingLogin != "" || l.find(oid) == nil || l.find(oid).guestID() != oid || !l.find(oid).CodeUnlinked || discarded != other {
		t.Fatalf("wrong profile reused: %v, %v, %v", l, discarded, err)
	}
}
