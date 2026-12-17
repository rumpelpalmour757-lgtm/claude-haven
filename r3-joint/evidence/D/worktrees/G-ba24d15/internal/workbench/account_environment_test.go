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
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/cage"
)

// Both profiles live under the same OS home, as they do on one Windows PC.
// Only official-client identity observations are synthetic.
func environmentFixture(t *testing.T, home, id string) *Server {
	t.Helper()
	profile := filepath.Join(home, ".nativecage", "a", strings.Repeat(id, 12))
	if err := os.MkdirAll(profile, 0700); err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(filepath.Join(profile, "account-environment.json"), map[string]any{"version": 1, "id": filepath.Base(profile), "name": id}); err != nil {
		t.Fatal(err)
	}
	s := testServer(t)
	s.profile = profile
	s.configPath = filepath.Join(profile, "config.json")
	s.account.path = filepath.Join(profile, "account.json")
	s.token, s.session = randomToken(), randomToken()
	if err := writePrivate(s.configPath, cage.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	return s
}

func observedAccount(email string) claudeGuestSnapshot {
	return claudeGuestSnapshot{LoggedIn: true, Email: email, Organization: "test"}
}

func enrollObserved(t *testing.T, s *Server, login claudeGuestSnapshot) claudeAccount {
	t.Helper()
	s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) { return login, nil }
	if _, _, err := s.inspectClaudeDefault(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	list, err := s.loadClaudeAccounts()
	if err != nil || len(list.Accounts) != 1 || list.Accounts[0].subject() != login.subject() || list.Scheduling.SwitchPolicy != "wait" {
		t.Fatalf("expected one pinned account: %+v / %v", list, err)
	}
	return list.Accounts[0]
}

func TestAccountEnvironmentPair(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	a, b := environmentFixture(t, home, "a"), environmentFixture(t, home, "b")
	first, second := observedAccount("a@example.invalid"), observedAccount("b@example.invalid")
	aa, bb := enrollObserved(t, a, first), enrollObserved(t, b, second)
	if cage.EnvironmentDir(a.profile) == cage.EnvironmentDir(b.profile) ||
		cage.InstanceName(a.profile, cage.EnvironmentDir(a.profile)) == cage.InstanceName(b.profile, cage.EnvironmentDir(b.profile)) {
		t.Fatal("VM or transfer directory collision")
	}
	ordinary := filepath.Join(home, ".nativecage")
	for _, s := range []*Server{a, b} {
		if err := s.prepareEnvironment(); err != nil {
			t.Fatal(err)
		}
		if cage.StoragePathsOverlap(cage.EnvironmentDir(ordinary), cage.EnvironmentDir(s.profile)) {
			t.Fatal("legacy download share covers private files")
		}
		if _, err := validateWorkspace(cage.EnvironmentDir(s.profile), ordinary); err == nil {
			t.Fatal("legacy profile can mount account transfers")
		}
	}
	if desktopConfigPath(a.configPath) == desktopConfigPath(b.configPath) {
		t.Fatal("desktop controller collision")
	}
	for _, pair := range []struct {
		own, other    *Server
		acct, foreign claudeAccount
	}{{a, b, aa, bb}, {b, a, bb, aa}} {
		s := pair.own
		res := request(s, "GET", "/api/<wsl-user>-accounts", "", "", true)
		var panel claudePanel
		if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &panel) != nil || !panel.Isolated || len(panel.Accounts) != 1 || panel.Accounts[0].ID != pair.acct.ID || strings.Contains(res.Body.String(), pair.foreign.Email) {
			t.Fatal(res.Code, res.Body)
		}
		r := httptest.NewRequest("GET", s.origin+"/api/<wsl-user>-accounts", nil)
		r.AddCookie(&http.Cookie{Name: s.cookieName(), Value: pair.other.session})
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized {
			t.Fatal("foreign session admitted", w.Code)
		}
		if _, err := validateWorkspace(pair.other.profile, s.profile); err == nil {
			t.Fatal("allowed sibling profile to be mounted")
		}
		if _, err := validateWorkspace(cage.EnvironmentDir(pair.other.profile), s.profile); err == nil {
			t.Fatal("mounted foreign transfers")
		}
		if w := request(s, "POST", "/api/browser-profiles", s.origin, "{}", true); w.Code != http.StatusForbidden {
			t.Fatal("nested profile", w.Code)
		}
		if err := s.validateStoragePlacement(pair.other.profile); err == nil {
			t.Fatal("allowed disk relocation")
		}
		if w := request(s, "GET", "/api/clipboard", s.origin, "", true); w.Code != 403 {
			t.Fatal("clipboard sync was not denied", w.Code)
		}
		if w := request(s, "POST", "/api/<wsl-user>-accounts", s.origin, `{"action":"update","id":"`+pair.acct.ID+`","handoff_group":"shared"}`, true); w.Code < 400 {
			t.Fatal("enabled cross-account history transfer")
		}
		if err := s.switchClaudeAccount(t.Context(), "", claudeSwitchInput{}, true); !errors.Is(err, errEnvironmentShared) {
			t.Fatal("handoff", err)
		}
		if _, err := s.selectClaudeAccount("", true, ""); !errors.Is(err, errEnvironmentShared) {
			t.Fatal("second enrollment", err)
		}
		if _, err := s.selectClaudeAccount(pair.foreign.ID, false, ""); err == nil {
			t.Fatal("selected foreign account")
		}
		other := pair.foreign
		other.Number = pair.acct.Number + 1 // Distinct, so ordinary duplicate-number validation cannot mask an isolation failure.
		if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{pair.acct, other}}); !errors.Is(err, errEnvironmentShared) {
			t.Fatal("merged", err)
		}
		if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{pair.foreign}}); !errors.Is(err, errEnvironmentIdentity) {
			t.Fatal("replaced", err)
		}
		s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) {
			return observedAccount(pair.foreign.Email), nil
		}
		if _, _, err := s.inspectClaudeDefault(t.Context(), true); !errors.Is(err, errEnvironmentIdentity) {
			t.Fatal("unexpected identity", err)
		}
		reopened := &Server{profile: s.profile}
		list, err := reopened.loadClaudeAccounts()
		if err != nil || len(list.Accounts) != 1 || list.Accounts[0].ID != pair.acct.ID {
			t.Fatal("restart", list, err)
		}
	}
	// File handoff IDs are local to the controller. A stop/restart must not
	// convert a stale selection to a request on B.
	id := a.registerClipboardFiles([]string{"fake-a.txt"}, "test")
	if len(b.clipboardFileSelection(id).Paths) > 0 {
		t.Fatal("leaked attachment")
	}
	a.clearClipboardFiles()
	if len(a.clipboardFileSelection(id).Paths) > 0 {
		t.Fatal("stale attachment")
	}
	if err := a.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{}}); err != nil {
		t.Fatal(err)
	}
	if err := a.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{bb}}); !errors.Is(err, errEnvironmentIdentity) {
		t.Fatal("owner discarded on removal", err)
	}
	if list, err := b.loadClaudeAccounts(); err != nil || len(list.Accounts) != 1 || list.Accounts[0].ID != bb.ID {
		t.Fatal("A removal modified B")
	}
}

func TestAccountEnvironmentBrokenOrRestored(t *testing.T) {
	home := t.TempDir()
	a, b := environmentFixture(t, home, "a"), environmentFixture(t, home, "b")
	enrollObserved(t, a, observedAccount("alpha@example.invalid"))
	enrollObserved(t, b, observedAccount("beta@example.invalid"))
	read := func(s *Server, name string) []byte {
		t.Helper()
		d, e := os.ReadFile(filepath.Join(s.profile, name))
		if e != nil {
			t.Fatal(e)
		}
		return d
	}
	for _, name := range []string{"<wsl-user>-accounts.json", "account-owner.json", "account-environment.json"} {
		path := filepath.Join(a.profile, name)
		original := read(a, name)
		if err := os.WriteFile(path, read(b, name), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := a.loadClaudeAccounts(); err == nil {
			t.Fatalf("accepted misplaced %s", name)
		}
		if err := os.WriteFile(path, original, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(b.profile, filepath.Join(a.profile, "state")); err == nil {
		if err := environmentManifest(a.profile); !errors.Is(err, errEnvironmentDamaged) {
			t.Fatal("shared state link", err)
		}
		if err := os.Remove(filepath.Join(a.profile, "state")); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(filepath.Join(a.profile, "account-owner.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.loadClaudeAccounts(); !errors.Is(err, errEnvironmentDamaged) {
		t.Fatal("missing pin", err)
	}
	if err := os.Remove(filepath.Join(b.profile, "account-environment.json")); err != nil {
		t.Fatal(err)
	}
	if err := environmentManifest(b.profile); !errors.Is(err, errEnvironmentDamaged) {
		t.Fatal("missing marker", err)
	}
}

func TestAccountEnvironmentLegacyQuarantined(t *testing.T) {
	s := testServer(t)
	list, _ := s.loadClaudeAccounts()
	for _, name := range []string{"a", "b"} {
		if err := list.observeDefault(observedAccount(name+"@example.invalid"), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	// Seed an actual pre-policy registry. Never use the current save routine
	// to manufacture a forbidden legacy state.
	path := filepath.Join(s.profile, "<wsl-user>-accounts.json")
	if err := writePrivate(path, list); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if restored, err := s.loadClaudeAccounts(); !errors.Is(err, errEnvironmentShared) || len(restored.Accounts) != 0 {
		t.Fatal("exposed a shared registry", err)
	}
	if err := s.saveClaudeAccounts(list); !errors.Is(err, errEnvironmentShared) {
		t.Fatal("accepted second account", err)
	}
	checkQuarantinedProfile(t, s)
	after, err := os.ReadFile(path)
	if err != nil || string(before) != string(after) {
		t.Fatal("legacy account list was changed", err)
	}
	if _, err := os.Lstat(filepath.Join(s.profile, "account-owner.json")); !os.IsNotExist(err) {
		t.Fatal("arbitrarily chose an owner", err)
	}
}

// Exercise the normal enrollment path as well as default-account discovery.
// A new login on an existing card and an updated Desktop must honor the pin.
func TestAccountEnvironmentRejectsChangedLogin(t *testing.T) {
	s := environmentFixture(t, t.TempDir(), "a")
	login, err := s.selectClaudeAccount("", true, "")
	if err != nil {
		t.Fatal(err)
	}
	first := observedAccount("first@example.invalid")
	other := observedAccount("other@example.invalid")
	s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) { return first, nil }
	if err := s.confirmClaudeLogin(t.Context(), login.ID); err != nil {
		t.Fatal("initial login", err)
	}
	if _, err := s.selectClaudeAccount(login.ID, true, ""); err != nil {
		t.Fatal("reopen login", err)
	}
	s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) { return other, nil }
	if err := s.confirmClaudeLogin(t.Context(), login.ID); !errors.Is(err, errEnvironmentIdentity) {
		t.Fatal("accepted another identity at login", err)
	}
	var stopped string
	s.desktopAction = func(_ context.Context, id string, _ claudeAccount, action string) error {
		if action != "stop" {
			t.Fatal(action)
		}
		stopped = id
		return nil
	}
	observed := map[string]desktopObservation{login.ID: {Running: true, Identity: &other}}
	if err := s.reconcileDesktops(t.Context(), observed); !errors.Is(err, errEnvironmentIdentity) || stopped != login.ID || observed[login.ID].Running {
		t.Fatal("unexpected desktop was not stopped", stopped, err)
	}
	pending := map[string]*claudeGuestSnapshot{login.ID: &other}
	if err := s.restoreUpdatedDesktops(t.Context(), "", pending, []string{login.ID}, observed); !errors.Is(err, errEnvironmentIdentity) {
		t.Fatal("adopted foreign desktop after an update", err)
	}
	list, err := s.loadClaudeAccounts()
	if err != nil || len(list.Accounts) != 1 || list.Accounts[0].ID != login.ID || list.Accounts[0].subject() != first.subject() {
		t.Fatal("login changed the owner", err)
	}
}
