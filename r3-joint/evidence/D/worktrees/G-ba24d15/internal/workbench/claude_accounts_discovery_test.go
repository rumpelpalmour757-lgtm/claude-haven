package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// Record both files after legitimate enrollment. Rejected requests must not
// alter the editable registry or the independent owner pin.
func discoveryFilesUnchanged(t *testing.T, s *Server, subject string) func() {
	t.Helper()
	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(s.profile, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	registry, pin := read("<wsl-user>-accounts.json"), read("account-owner.json")
	var owner environmentOwner
	if json.Unmarshal([]byte(pin), &owner) != nil || owner.Subject != subject || owner.ID != filepath.Base(s.profile) {
		t.Fatal("incorrect initial owner pin")
	}
	return func() {
		t.Helper()
		if read("<wsl-user>-accounts.json") != registry || read("account-owner.json") != pin {
			t.Fatal("a rejected operation modified the account registry or its owner")
		}
	}
}

func TestClaudeDefaultDiscoveryJoinAndLiveIdentity(t *testing.T) {
	s := testServer(t)
	s.ready = true
	at := time.Now().Unix()
	a := claudeGuestSnapshot{LoggedIn: true, Email: "a@example.org", Organization: "personal", Quota: &claudeQuota{ObservedAt: at, FiveHour: &claudeWindow{UsedPercentage: 37, ResetsAt: at + 300}}}
	b := claudeGuestSnapshot{LoggedIn: true, Email: "b@example.org", Organization: "work"}
	current := a
	var unavailable bool
	var probes int
	s.claudeAccounts.probe = func(_ context.Context, id string) (claudeGuestSnapshot, error) {
		if id != "default" {
			t.Errorf("unexpected probe %q", id)
		}
		probes++
		if unavailable {
			return claudeGuestSnapshot{}, errors.New("SSH unavailable")
		}
		return current, nil
	}
	panel := func() claudePanel {
		t.Helper()
		w := request(s, "GET", "/api/<wsl-user>-accounts", "", "", true)
		var v claudePanel
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil {
			t.Fatal(w.Code, w.Body)
		}
		return v
	}
	join := func(person claudeGuestSnapshot, status int) {
		t.Helper()
		w := request(s, "POST", "/api/<wsl-user>-accounts", s.origin, `{"action":"join","identity":"`+person.subject()+`"}`, true)
		if w.Code != status {
			t.Fatalf("join got %d, want %d (%s)", w.Code, status, w.Body)
		}
	}
	if v := panel(); v.DetectionStatus != "ready" || len(v.Accounts) != 1 || v.Accounts[0].Email != a.Email || v.Accounts[0].Enabled {
		t.Fatal(v)
	}
	_ = panel()
	if probes != 1 {
		t.Fatal("panel did not cache initial probe", probes)
	}
	if _, err := os.Stat(filepath.Join(s.profile, "<wsl-user>-accounts.json")); err != nil {
		t.Fatal("discovered identity was not archived")
	}
	current = b
	join(a, 409)
	current = a
	join(a, 200)
	choice, err := s.selectClaudeAccount("", false, "/p")
	if err != nil || choice.Subject != a.subject() || choice.GuestID != "default" || !validClaudeID(choice.ID) {
		t.Fatal(choice, err)
	}
	unchanged := discoveryFilesUnchanged(t, s, a.subject())
	current = b
	if _, err = s.selectClaudeAccount("", false, "/p"); err == nil {
		t.Fatal("selected a default identity that was no longer present")
	}
	if v := panel(); !v.SingleDesktop || v.LegacyConflict || v.Detected != nil || v.DetectionStatus != "unavailable" || v.DetectionError != errEnvironmentIdentity.Error() || len(v.Accounts) != 1 || v.Accounts[0].ID != choice.ID || v.Accounts[0].Email != a.Email || v.Accounts[0].Quota == nil || v.Accounts[0].Quota.FiveHour == nil || v.Accounts[0].Quota.FiveHour.UsedPercentage != 37 {
		t.Fatal(v)
	}
	join(b, http.StatusConflict)
	unchanged()
	current = a
	joined, err := s.selectClaudeAccount("", false, "/p")
	if err != nil || joined != choice {
		t.Fatalf("restoring the original login changed its selection: %+v %+v %v", choice, joined, err)
	}
	unavailable = true
	if _, err = s.selectClaudeAccount("", false, "/p"); err == nil {
		t.Fatal("stale default identity passed a failed live check")
	}
	if v := panel(); v.DetectionStatus != "unavailable" || v.DetectionError == "" || v.Detected != nil {
		t.Fatal(v)
	}
	if _, err = s.selectClaudeAccount(choice.ID, true, ""); err == nil {
		t.Fatal("login tool could mutate default credentials")
	}
}

func TestClaudeDefaultManagedDuplicateAndFallback(t *testing.T) {
	s := testServer(t)
	read := claudeGuestSnapshot{LoggedIn: true, Email: "managed@example.org", Organization: "team"}
	s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) { return read, nil }
	list := claudeAccountList{Accounts: []claudeAccount{
		{ID: strings.Repeat("a", 24), Source: "managed", Email: read.Email, Organization: read.Organization, Enabled: true, Status: "ready"},
	}}
	if err := s.saveClaudeAccounts(list); err != nil {
		t.Fatal(err)
	}
	unchanged := discoveryFilesUnchanged(t, s, read.subject())
	mixed, err := s.loadClaudeAccounts()
	if err != nil {
		t.Fatal(err)
	}
	mixed.Accounts = append(mixed.Accounts, claudeAccount{ID: strings.Repeat("b", 24), Source: "default", Email: "old@example.org", Organization: "team", Enabled: true, Status: "ready"})
	if err := s.saveClaudeAccounts(mixed); !errors.Is(err, errEnvironmentShared) {
		t.Fatal("second account admitted", err)
	}
	unchanged()
	s.ready = true
	v, _, err := s.claudePanelView(context.Background())
	if err != nil || v.Detected != nil || len(v.Accounts) != 1 || v.Accounts[0].ID != list.Accounts[0].ID || v.Accounts[0].Source != "managed" || v.Accounts[0].Status != "ready" {
		t.Fatal(v, err)
	}
	if err = s.joinClaudeDefault(context.Background(), read.subject()); err != nil {
		t.Fatal(err)
	}
	noReadings := func(context.Context, []string) (map[string]claudeGuestQuota, error) { return nil, nil }
	selection, err := s.allocateClaudeAccount(list, "", noReadings)
	if err != nil || selection.ID != list.Accounts[0].ID || selection.GuestID != selection.ID || selection.Subject != read.subject() {
		t.Fatal(selection, err)
	}
	got, err := s.loadClaudeAccounts()
	if err != nil || len(got.Accounts) != 1 || got.Accounts[0].ID != selection.ID || got.Accounts[0].subject() != read.subject() {
		t.Fatal("second copy of the same subscribed identity")
	}
}

func TestClaudeOneStepLoginSurvivesLockAndRestart(t *testing.T) {
	s := testServer(t)
	var current claudeGuestSnapshot
	s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) { return current, nil }
	// The first request only reserves a private directory for the official CLI.
	login, err := s.selectClaudeAccount("", true, "")
	if err != nil || !validClaudeID(login.ID) || login.GuestID != login.ID {
		t.Fatal(login, err)
	}
	retry, err := s.selectClaudeAccount("", true, "")
	if err != nil || login != retry {
		t.Fatal("retry created another profile", login, retry, err)
	}
	list, _ := s.loadClaudeAccounts()
	if len(list.Accounts) != 0 || list.PendingLogin != login.ID {
		t.Fatal("pending attempt exposed an account")
	}
	if legacy, err := s.selectClaudeAccount("", false, ""); err != nil || legacy.ID != "" {
		t.Fatal("pending login blocked existing workflow", legacy, err)
	}
	s.account.lock()
	current = claudeGuestSnapshot{LoggedIn: true, Email: "real@example.org", Organization: "work", Plan: "pro"}
	if err = s.confirmClaudeLogin(context.Background(), login.ID); err == nil {
		t.Fatal("registered while locked")
	}
	s.account.setKey(make([]byte, 32))
	restarted := &Server{profile: s.profile, account: s.account, ready: true}
	restarted.claudeAccounts.probe = func(_ context.Context, id string) (claudeGuestSnapshot, error) {
		if id == "default" {
			return claudeGuestSnapshot{}, nil
		}
		if id != login.ID {
			t.Fatal("opened wrong profile", id)
		}
		return current, nil
	}
	v, _, err := restarted.claudePanelView(context.Background())
	if err != nil || len(v.Accounts) != 1 || v.Accounts[0].ID != login.ID || v.Accounts[0].Label != current.Email || v.Accounts[0].Enabled || v.Accounts[0].Status != "ready" || v.Accounts[0].Source != "managed" {
		t.Fatalf("successful login was not recovered: %+v %v", v, err)
	}
	list, _ = restarted.loadClaudeAccounts()
	if list.PendingLogin != "" {
		t.Fatal("finished enrollment retained pending marker")
	}
	if err = restarted.confirmClaudeLogin(context.Background(), login.ID); err != nil {
		t.Fatal(err)
	}
	list, _ = restarted.loadClaudeAccounts()
	if len(list.Accounts) != 1 {
		t.Fatal("repeated completion registered twice")
	}
}

func TestClaudeUnsuccessfulLoginAndDuplicateStayOutsidePool(t *testing.T) {
	s := testServer(t)
	var current claudeGuestSnapshot
	s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) { return current, nil }
	login, err := s.selectClaudeAccount("", true, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.confirmClaudeLogin(context.Background(), login.ID); err != nil {
		t.Fatal(err)
	}
	list, _ := s.loadClaudeAccounts()
	if len(list.Accounts) != 0 || list.PendingLogin != "" {
		t.Fatalf("cancelled login became a profile: %+v", list)
	}
	current = claudeGuestSnapshot{LoggedIn: true, Email: "same@example.org"}
	s.claudeAccounts.recoverLogin = func(context.Context, string, string, string) (claudeGuestSnapshot, error) { return current, nil }
	original := strings.Repeat("1", 24)
	list.Accounts = append(list.Accounts, claudeAccount{ID: original, Source: "managed", Email: current.Email, Enabled: false, Status: "ready"})
	if err = s.saveClaudeAccounts(list); err != nil {
		t.Fatal(err)
	}
	unchanged := discoveryFilesUnchanged(t, s, current.subject())
	if _, err = s.selectClaudeAccount("", true, ""); !errors.Is(err, errEnvironmentShared) {
		t.Fatal("second login accepted", err)
	}
	unchanged()
	login, err = s.selectClaudeAccount(original, true, "")
	if err != nil || login.ID != original || login.GuestID != original {
		t.Fatal(login, err)
	}
	if err = s.confirmClaudeLogin(context.Background(), login.ID); err != nil {
		t.Fatal(err)
	}
	list, _ = s.loadClaudeAccounts()
	if list.PendingLogin != "" || len(list.Accounts) != 1 || list.Accounts[0].Enabled || list.Accounts[0].ID != original {
		t.Fatal("duplicate login altered membership", list)
	}
}

func TestClaudeAbandonedLoginDiscardsItsUnusedProfile(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	var current claudeGuestSnapshot
	s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) { return current, nil }
	var discarded []string
	s.claudeAccounts.discardProfile = func(_ context.Context, id string) error {
		discarded = append(discarded, id)
		return nil
	}
	login, err := s.selectClaudeAccount("", true, "")
	if err != nil {
		t.Fatal(err)
	}
	// Another attempt may already be signing in with the same directory.
	s.terminals.sessions = map[string]*terminalSession{"login": {claudeAccountID: login.ID, kind: "<wsl-user>-login"}}
	if err = s.confirmClaudeLogin(ctx, login.ID); err != nil {
		t.Fatal(err)
	}
	if len(discarded) != 0 {
		t.Fatal("discarded a profile while its login was open", discarded)
	}
	delete(s.terminals.sessions, "login")
	if err = s.confirmClaudeLogin(ctx, login.ID); err != nil {
		t.Fatal(err)
	}
	if len(discarded) != 1 || discarded[0] != login.GuestID {
		t.Fatal("abandoned login kept its profile", discarded)
	}
	discarded = nil
	login, err = s.selectClaudeAccount("", true, "")
	if err != nil {
		t.Fatal(err)
	}
	current = claudeGuestSnapshot{LoggedIn: true, Email: "real@example.org", Organization: "work"}
	if err = s.confirmClaudeLogin(ctx, login.ID); err != nil {
		t.Fatal(err)
	}
	list, _ := s.loadClaudeAccounts()
	if len(discarded) != 0 || list.find(login.ID) == nil {
		t.Fatal("completed login lost its profile", discarded, list)
	}
}

func TestClaudeReauthenticationRetainsOriginalManagedProfile(t *testing.T) {
	for _, status := range []string{"signed_out", "changed", "ready"} {
		t.Run(status, func(t *testing.T) {
			s := testServer(t)
			ctx := context.Background()
			id, guest := strings.Repeat("a", 24), strings.Repeat("b", 24)
			reading := claudeGuestSnapshot{LoggedIn: true, Email: "same@example.org", Organization: "work", Plan: "pro"}
			list := claudeAccountList{Accounts: []claudeAccount{{ID: id, ProfileID: guest, Source: "managed", Label: "工作账号", Email: reading.Email, Organization: reading.Organization, Status: status}}}
			if err := s.saveClaudeAccounts(list); err != nil {
				t.Fatal(err)
			}
			unchanged := discoveryFilesUnchanged(t, s, reading.subject())
			if _, err := s.selectClaudeAccount("", true, ""); !errors.Is(err, errEnvironmentShared) {
				t.Fatal("second login accepted", err)
			}
			group := list
			group.Accounts = append([]claudeAccount(nil), list.Accounts...)
			group.Accounts[0].HandoffGroup = "papers"
			if err := s.saveClaudeAccounts(group); !errors.Is(err, errEnvironmentShared) {
				t.Fatal("cross-account handoff enabled", err)
			}
			unchanged()
			login, err := s.selectClaudeAccount(id, true, "")
			if err != nil || login.GuestID != guest || login.ID != id {
				t.Fatal(login, err)
			}
			s.claudeAccounts.probe = func(_ context.Context, profile string) (claudeGuestSnapshot, error) {
				if profile != guest {
					t.Fatalf("wrong guest directory: %s", profile)
				}
				return reading, nil
			}
			s.claudeAccounts.recoverLogin = func(context.Context, string, string, string) (claudeGuestSnapshot, error) {
				t.Fatal("reauthentication must not import a different login directory")
				return claudeGuestSnapshot{}, nil
			}
			if err := s.refreshClaudeAccount(ctx, login.ID); err != nil {
				t.Fatal(err)
			}
			if err := s.confirmClaudeLogin(ctx, login.ID); err != nil {
				t.Fatal(err)
			}
			got, err := s.loadClaudeAccounts()
			if err != nil || len(got.Accounts) != 1 || got.PendingLogin != "" || !got.OwnerPinned || got.Accounts[0].subject() != reading.subject() {
				t.Fatal(got, err)
			}
			a := got.Accounts[0]
			if a.ID != id || a.guestID() != guest || a.Status != "ready" || a.Enabled || a.Label != "工作账号" || a.HandoffGroup != "" {
				t.Fatalf("recovery changed account settings or conversation directory: %+v", a)
			}
			// A controller restart and a future allocation must still use the
			// original profile, so existing conversation bindings remain valid.
			restarted := &Server{profile: s.profile, account: s.account}
			restarted.claudeAccounts.probe = s.claudeAccounts.probe
			if err := restarted.refreshClaudeAccount(ctx, id); err != nil {
				t.Fatal(err)
			}
			got, _ = restarted.loadClaudeAccounts()
			got.Accounts[0].Enabled = true
			if err := restarted.saveClaudeAccounts(got); err != nil {
				t.Fatal(err)
			}
			choice, err := restarted.allocateClaudeAccount(got, "", func(context.Context, []string) (map[string]claudeGuestQuota, error) { return nil, nil })
			if err != nil || choice.ID != id || choice.GuestID != guest || choice.Subject != reading.subject() {
				t.Fatal(choice, err)
			}
		})
	}
}

func TestClaudeReauthenticationFailureKeepsOriginalBinding(t *testing.T) {
	for _, scenario := range []string{"unsupported", "wrong_identity", "locked", "cancelled"} {
		t.Run(scenario, func(t *testing.T) {
			s := testServer(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			id := strings.Repeat("a", 24)
			reading := claudeGuestSnapshot{LoggedIn: true, Email: "same@example.org", Organization: "work"}
			list := claudeAccountList{Accounts: []claudeAccount{{ID: id, Source: "managed", Email: reading.Email, Organization: reading.Organization, Status: "signed_out", Enabled: true}}}
			if err := s.saveClaudeAccounts(list); err != nil {
				t.Fatal(err)
			}
			unchanged := discoveryFilesUnchanged(t, s, reading.subject())
			login, err := s.selectClaudeAccount(id, true, "")
			if err != nil || login.ID != id || login.GuestID != id {
				t.Fatal(login, err)
			}
			unsupported := errors.New("keychain-backed login")
			s.claudeAccounts.probe = func(_ context.Context, guest string) (claudeGuestSnapshot, error) {
				if guest != id {
					t.Fatal("wrong guest directory", guest)
				}
				switch scenario {
				case "wrong_identity":
					return claudeGuestSnapshot{LoggedIn: true, Email: "other@example.org", Organization: "work"}, nil
				case "locked":
					s.account.lock()
					return reading, nil
				case "cancelled":
					cancel()
					return reading, nil
				default:
					return claudeGuestSnapshot{}, unsupported
				}
			}
			err = s.confirmClaudeLogin(ctx, login.ID)
			switch scenario {
			case "wrong_identity":
				if !errors.Is(err, errEnvironmentIdentity) {
					t.Fatal(err)
				}
			case "locked":
				if !errors.Is(err, errClaudeAccessLost) {
					t.Fatal(err)
				}
			case "cancelled":
				if err == nil || !strings.Contains(err.Error(), "取消") {
					t.Fatal(err)
				}
			default:
				if !errors.Is(err, unsupported) || s.claudeAccounts.loginNotice == "" {
					t.Fatal("missing failed-login notice", err)
				}
			}
			unchanged()
			got, err := s.loadClaudeAccounts()
			if err != nil || len(got.Accounts) != 1 || got.Accounts[0].Status != "signed_out" || got.Accounts[0].guestID() != id {
				t.Fatal(got, err)
			}
			if got.PendingLogin != "" || got.Accounts[0].subject() != reading.subject() || !got.OwnerPinned {
				t.Fatal("failed login changed the owner")
			}
		})
	}
}

func TestClaudeDuplicateLoginRecoveryKeepsTerminalExclusion(t *testing.T) {
	for _, scenario := range []string{"running", "login", "operation_busy", "completed", "other_account", "mobile_running", "mobile_completed", "mobile_other_account"} {
		t.Run(scenario, func(t *testing.T) {
			s := testServer(t)
			id := strings.Repeat("a", 24)
			reading := claudeGuestSnapshot{LoggedIn: true, Email: "same@example.org", Organization: "work"}
			list := claudeAccountList{Accounts: []claudeAccount{{ID: id, Source: "managed", Email: reading.Email, Organization: reading.Organization, Status: "signed_out"}}}
			if err := s.saveClaudeAccounts(list); err != nil {
				t.Fatal(err)
			}
			unchanged := discoveryFilesUnchanged(t, s, reading.subject())
			if _, err := s.selectClaudeAccount("", true, ""); !errors.Is(err, errEnvironmentShared) {
				t.Fatal("second login accepted", err)
			}
			// Exercise the login-recovery exclusion separately without persisting a mixed registry.
			source := strings.Repeat("f", 24)
			var restored bool
			s.claudeAccounts.recoverLogin = func(_ context.Context, target, from, subject string) (claudeGuestSnapshot, error) {
				if target != id || from != source || subject != reading.subject() {
					t.Fatal("wrong login recovery target")
				}
				restored = true
				return reading, nil
			}
			session := &terminalSession{kind: "<wsl-user>", claudeAccountID: id, done: make(chan struct{})}
			switch scenario {
			case "login":
				session.kind = "<wsl-user>-login"
			case "completed":
				close(session.done)
			case "other_account":
				session.claudeAccountID = strings.Repeat("b", 24)
			case "operation_busy":
				close(session.done)
				s.op.Lock()
				defer s.op.Unlock()
			case "mobile_running", "mobile_completed", "mobile_other_account":
				close(session.done)
				run := &mobileRun{record: &mobileRecord{Account: claudeSelection{ID: id}}, cancel: func() {}, done: session.done}
				if scenario == "mobile_completed" {
					run.cancel = nil
				} else if scenario == "mobile_other_account" {
					run.record.Account.ID = strings.Repeat("b", 24)
				}
				s.mobileCLI.active = map[string]*mobileRun{"mobile": run}
			}
			s.terminals.sessions = map[string]*terminalSession{"original": session}
			recovered, err := s.recoverClaudeLogin(context.Background(), id, id, source, reading.subject())
			allowed := scenario == "completed" || scenario == "other_account" || scenario == "mobile_completed" || scenario == "mobile_other_account"
			if restored != allowed || (err == nil) != allowed || (recovered.subject() == reading.subject()) != allowed {
				t.Fatalf("unexpected recovery, restored=%v err=%v", restored, err)
			}
			unchanged()
			if allowed {
				s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) { return recovered, nil }
				if err := s.confirmClaudeLogin(context.Background(), id); err != nil {
					t.Fatal(err)
				}
			}
			got, err := s.loadClaudeAccounts()
			if err != nil || len(got.Accounts) != 1 || (got.Accounts[0].Status == "ready") != allowed || got.Accounts[0].guestID() != id || got.Accounts[0].subject() != reading.subject() {
				t.Fatalf("original terminal exclusion changed: restored=%v, %+v, %v", restored, got, err)
			}
		})
	}
}

func TestClaudeDefaultConcurrentDiscoverySingleProbe(t *testing.T) {
	s := testServer(t)
	s.ready = true
	var calls atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) {
		if calls.Add(1) == 1 {
			close(entered)
		}
		<-release
		return claudeGuestSnapshot{}, nil
	}
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, _, err := s.claudePanelView(context.Background())
			if err != nil || v.DetectionStatus != "signed_out" {
				t.Error(v, err)
			}
		}()
	}
	<-entered
	close(release)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatal("concurrent panel refresh duplicated a guest probe")
	}
	s.guestUpdateRequired = true
	v, _, err := s.claudePanelView(context.Background())
	if err != nil || v.DetectionStatus != "update_required" || v.DetectionError == "" {
		t.Fatal(v, err)
	}
	if w := request(s, "POST", "/api/<wsl-user>-accounts", s.origin, `{"action":"create","label":"phantom"}`, true); w.Code == http.StatusOK {
		t.Fatal("registration without real login accepted")
	}
}

func TestClaudeIndependentLoginRequiresSeparateProfile(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	a := claudeGuestSnapshot{LoggedIn: true, Email: "a@example.org", Organization: "home"}
	b := claudeGuestSnapshot{LoggedIn: true, Email: "b@example.org", Organization: "work"}
	current := a
	s.claudeAccounts.probe = func(_ context.Context, id string) (claudeGuestSnapshot, error) {
		if id != "default" {
			t.Fatal("wrong directory", id)
		}
		return current, nil
	}
	if err := s.joinClaudeDefault(ctx, a.subject()); err != nil {
		t.Fatal(err)
	}
	list, err := s.loadClaudeAccounts()
	if err != nil || len(list.Accounts) != 1 {
		t.Fatal(list, err)
	}
	stable := list.Accounts[0].ID
	list.Accounts[0].Label, list.Accounts[0].Enabled = "个人空间", false
	if err := s.saveClaudeAccounts(list); err != nil {
		t.Fatal(err)
	}
	unchanged := discoveryFilesUnchanged(t, s, a.subject())
	current = b
	if err := s.joinClaudeDefault(ctx, b.subject()); !errors.Is(err, errEnvironmentIdentity) {
		t.Fatal("second identity admitted", err)
	}
	if _, err := s.selectClaudeAccount("", true, ""); !errors.Is(err, errEnvironmentShared) {
		t.Fatal("second login admitted", err)
	}
	unchanged()

	// A separate owner has a separate profile, independent login, and allocation.
	other := environmentFixture(t, t.TempDir(), "b")
	next, err := other.selectClaudeAccount("", true, "")
	if err != nil || !validClaudeID(next.ID) {
		t.Fatal(next, err)
	}
	other.claudeAccounts.probe = func(_ context.Context, id string) (claudeGuestSnapshot, error) {
		if id != next.GuestID {
			t.Fatal("wrong account directory", id)
		}
		return b, nil
	}
	for range 2 {
		if err := other.confirmClaudeLogin(ctx, next.ID); err != nil {
			t.Fatal(err)
		}
	}
	independent, err := other.loadClaudeAccounts()
	if err != nil || len(independent.Accounts) != 1 || independent.Accounts[0].subject() != b.subject() || independent.Accounts[0].ID != next.ID || independent.PendingLogin != "" || !independent.OwnerPinned {
		t.Fatal(independent, err)
	}
	independent.Accounts[0].Enabled = true
	if err := other.saveClaudeAccounts(independent); err != nil {
		t.Fatal(err)
	}
	read := func(_ context.Context, ids []string) (map[string]claudeGuestQuota, error) {
		if len(ids) != 1 || ids[0] != next.GuestID {
			t.Errorf("wrong quota directories: %v", ids)
		}
		return nil, nil
	}
	second, err := other.allocateClaudeAccount(independent, "", read)
	if err != nil || second.ID != next.ID || second.GuestID != next.GuestID || second.Subject != b.subject() {
		t.Fatal(second, err)
	}
	again, err := other.selectClaudeAccount(next.ID, true, "")
	if err != nil || again != next {
		t.Fatal(again, err)
	}
	unchanged()
	current = a
	kept, err := s.loadClaudeAccounts()
	if err != nil || len(kept.Accounts) != 1 || kept.Accounts[0].ID != stable || kept.Accounts[0].Label != "个人空间" || kept.Accounts[0].Enabled || kept.Accounts[0].Source != "default" || kept.Accounts[0].subject() != a.subject() {
		t.Fatal(kept, err)
	}
	kept.Accounts[0].Enabled = true
	if err := s.saveClaudeAccounts(kept); err != nil {
		t.Fatal(err)
	}
	first, err := s.allocateClaudeAccount(kept, "", read)
	if err != nil || first.ID != stable || first.GuestID != "default" || first.Subject != a.subject() {
		t.Fatal(first, err)
	}
}

func TestExistingAccountLoginReportsCurrentAttempt(t *testing.T) {
	s := testServer(t)
	account := claudeAccount{ID: strings.Repeat("a", 24), Source: "managed", Email: "a@example.org", Status: "signed_out", CodeUnlinked: true}
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{account}}); err != nil {
		t.Fatal(err)
	}
	s.claudeAccounts.loginNotice = "本次登录未完成，没有添加账号"
	if _, err := s.selectClaudeAccount(account.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	if notice := s.claudeAccounts.loginNotice; notice != "" {
		t.Fatalf("new login inherited the earlier result: %s", notice)
	}
	probeErr := &accountProbeError{message: "读取账号状态超时，请确认环境已启动并检查 Claude Code", cause: context.DeadlineExceeded}
	s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) { return claudeGuestSnapshot{}, probeErr }
	if err := s.confirmClaudeLogin(context.Background(), account.ID); !errors.Is(err, probeErr) || s.claudeAccounts.loginNotice != probeErr.Error() {
		t.Fatalf("panel did not report the confirmation error: %q, %v", s.claudeAccounts.loginNotice, err)
	}
	s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) { return claudeGuestSnapshot{}, nil }
	if err := s.confirmClaudeLogin(context.Background(), account.ID); err != nil || s.claudeAccounts.loginNotice != "本次登录未完成。" {
		t.Fatalf("unconfirmed identity left an obsolete result: %q, %v", s.claudeAccounts.loginNotice, err)
	}
}

func TestOlderClaudeLoginErrorPreservesNewLoginNotice(t *testing.T) {
	s := testServer(t)
	a, b := strings.Repeat("a", 24), strings.Repeat("b", 24)
	owner := claudeAccount{ID: a, Source: "managed", Email: "owner@example.org", Status: "signed_out"}
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{owner}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.selectClaudeAccount(a, true, ""); err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) {
		close(started)
		<-release
		return claudeGuestSnapshot{}, context.DeadlineExceeded
	}
	done := make(chan error, 1)
	go func() { done <- s.confirmClaudeLogin(t.Context(), a) }()
	<-started
	// The next attempt belongs to a new profile ID of the same owner.
	// Neither generation may be stored alongside the other.
	owner.ID = b
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{owner}}); err != nil {
		close(release)
		<-done
		t.Fatal(err)
	}
	unchanged := discoveryFilesUnchanged(t, s, owner.subject())
	_, err := s.selectClaudeAccount(b, true, "")
	close(release)
	if oldErr := <-done; oldErr == nil || err != nil || s.claudeAccounts.loginNotice != "" {
		t.Fatalf("previous login replaced current result: %q (%v, %v)", s.claudeAccounts.loginNotice, err, oldErr)
	}
	unchanged()
}

func TestClaudeLoginConfirmationFollowsDraftArchivedByPanelPoll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := testServer(t)
		reading := claudeGuestSnapshot{LoggedIn: true, Email: "desktop@example.org"}
		draft, err := s.selectClaudeAccount("", true, "")
		if err != nil {
			t.Fatal(err)
		}
		started, release := make(chan struct{}), make(chan struct{})
		var probes int
		s.claudeAccounts.probe = func(_ context.Context, guest string) (claudeGuestSnapshot, error) {
			if guest != draft.GuestID {
				t.Errorf("probed a different login directory: %s", guest)
			}
			probes++
			if probes == 1 {
				close(started)
				<-release
			}
			return reading, nil
		}
		poll, confirmation := make(chan error, 1), make(chan error, 1)
		go func() { poll <- s.refreshClaudeAccount(t.Context(), draft.ID) }()
		<-started
		go func() { confirmation <- s.confirmClaudeLogin(t.Context(), draft.ID) }()
		synctest.Wait()
		close(release)
		if err := <-poll; err != nil {
			t.Fatal(err)
		}
		if err := <-confirmation; err != nil || probes != 2 {
			t.Fatalf("final check after draft was archived: probes=%d, err=%v", probes, err)
		}
		list, err := s.loadClaudeAccounts()
		if err != nil || len(list.Accounts) != 1 || list.Accounts[0].ID != draft.ID || list.Accounts[0].guestID() != draft.GuestID || list.Accounts[0].subject() != reading.subject() || list.Accounts[0].Status != "ready" || !list.OwnerPinned || list.PendingLogin != "" {
			t.Fatal(list, err)
		}
	})
}
