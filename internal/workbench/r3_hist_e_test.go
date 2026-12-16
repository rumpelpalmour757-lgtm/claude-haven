package workbench

// Round-3 historical reproduction, group E: 0.2.5 audit issue 1. Logging out
// waited for the VM to stop before locking; a failed stop left the account
// unlocked while the interface showed it as signed out. The fixed behaviour
// asserted here: logout locks and revokes everything first, whatever the
// stop does afterwards. Accounts and devices are fictitious.

import (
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

func TestR3HistE_Audit025_LogoutLocksWhenStopCannotFinish(t *testing.T) {
	for _, c := range []string{"stop_fails", "storage_recovery_pending"} {
		t.Run(c, func(t *testing.T) {
			config := t.TempDir()
			t.Setenv("XDG_CONFIG_HOME", config)
			t.Setenv("HOME", t.TempDir())
			s := testServer(t)
			trusted := strings.Repeat("7e", 32)
			dir, err := trustedDevicesDir()
			if err != nil || !strings.HasPrefix(dir, config) {
				t.Fatalf("setup: trusted devices dir %v outside the fixture", err)
			}
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, trusted+".json"), []byte(`{"fixture":true}`), 0o600); err != nil {
				t.Fatal(err)
			}
			s.account.mu.Lock()
			if s.account.record == nil {
				s.account.mu.Unlock()
				t.Fatal("setup: no local account")
			}
			s.account.record.TrustedUnlock = &accountDevice{ID: trusted, Nonce: []byte("fixture-nonce"), SealedKey: []byte("fixture-sealed")}
			s.account.record.Devices = map[string]accountDevice{"fixture-phone": {ID: "fixture-phone", Nonce: []byte("n"), SealedKey: []byte("k")}}
			s.account.mu.Unlock()
			if !s.account.view().Unlocked {
				t.Fatal("setup: account not unlocked")
			}

			var release chan struct{}
			var once sync.Once
			finish := func() {
				if release != nil {
					once.Do(func() { close(release) })
				}
			}
			t.Cleanup(func() { finish(); s.jobs.close() })
			switch c {
			case "stop_fails":
				started := make(chan struct{})
				release = make(chan struct{})
				if _, err := s.submitJob("stop", func() error {
					close(started)
					<-release
					return errors.New("fixture: could not stop environment")
				}); err != nil {
					t.Fatal(err)
				}
				awaitJobSignal(t, started)
			case "storage_recovery_pending":
				s.mu.Lock()
				s.storageRecoveryError = "fixture storage error"
				s.mu.Unlock()
			}

			s.account.mu.Lock()
			leaseBefore := s.account.vaultLease != ""
			s.account.mu.Unlock()
			old := s.currentSession()
			epoch, _ := s.account.access()
			w := request(s, "POST", "/api/account/logout", s.origin, "{}", true)
			var reply Job
			_ = json.Unmarshal(w.Body.Bytes(), &reply)
			lockedDuringStop := !s.account.view().Unlocked
			finish()
			job := reply
			if c == "stop_fails" {
				job = awaitJobIdle(t, &s.jobs)
			}

			view := s.account.view()
			s.account.mu.Lock()
			record := *s.account.record
			lease := s.account.vaultLease
			s.account.mu.Unlock()
			var persisted accountRecord
			data, _ := os.ReadFile(s.account.path)
			_ = json.Unmarshal(data, &persisted)
			_, statErr := os.Stat(filepath.Join(dir, trusted+".json"))
			r := httptest.NewRequest("GET", s.origin+"/api/settings", nil)
			r.AddCookie(&http.Cookie{Name: s.cookieName(), Value: old})
			stale := httptest.NewRecorder()
			s.handler().ServeHTTP(stale, r)
			current := request(s, "GET", "/api/settings", "", "", true)

			t.Logf("%s: http=%d job-error=%q locked-while-stop-ran=%t unlocked-after=%t require-auth=%t trusted-unlock-cleared=%t devices-left=%d persisted-require-auth=%t persisted-devices=%d trusted-file-removed=%t vault-lease-before=%t vault-lease-cleared=%t access-epoch-cancelled=%t stale-cookie=%d current-cookie=%d",
				c, w.Code, job.Error, lockedDuringStop, view.Unlocked, view.RequireAuthentication, record.TrustedUnlock == nil, len(record.Devices),
				persisted.RequireAuthentication, len(persisted.Devices), errors.Is(statErr, os.ErrNotExist), leaseBefore, lease == "", epoch.Err() != nil, stale.Code, current.Code)

			if w.Code != http.StatusOK || job.Error == "" {
				t.Errorf("logout must answer 200 and report that the stop did not finish: %d %q", w.Code, job.Error)
			}
			if c == "stop_fails" && !lockedDuringStop {
				t.Errorf("REPRODUCED 0.2.5-1: the account stayed unlocked while the stop was running")
			}
			if view.Unlocked || !view.RequireAuthentication || epoch.Err() == nil {
				t.Errorf("REPRODUCED 0.2.5-1: the account is still unlocked after a stop that did not finish")
			}
			if record.TrustedUnlock != nil || len(record.Devices) != 0 || !persisted.RequireAuthentication || persisted.TrustedUnlock != nil || len(persisted.Devices) != 0 {
				t.Errorf("logout left a quick unlock or trusted device in place")
			}
			if !errors.Is(statErr, os.ErrNotExist) {
				t.Errorf("logout left the trusted device secret on disk")
			}
			if lease != "" {
				t.Errorf("logout left the browser vault lease")
			}
			if stale.Code != http.StatusUnauthorized || current.Code != http.StatusLocked {
				t.Errorf("old session %d (want 401), new session %d (want 423)", stale.Code, current.Code)
			}
		})
	}
}

// Context for F4 (not a fix of it): at this commit the controller admits one
// account and one Desktop per environment, so it refuses to start a second
// account Desktop beside the first in the same VM. The guest script would
// run both as the same user (see tests/r3-hist-e/test_r3_hist_e_desktop_user.py).
func TestR3HistE_F4_Context_OneAccountDesktopPerEnvironment(t *testing.T) {
	s := testServer(t)
	first, second := strings.Repeat("a", 23)+"1", strings.Repeat("b", 23)+"2"
	account := func(id, email string) claudeAccount {
		return claudeAccount{ID: id, Source: "managed", Status: "ready", Enabled: true, Email: email,
			Organization: "11111111-2222-4333-8444-555555555555", DesktopInstanceID: id}
	}
	one := claudeAccountList{Accounts: []claudeAccount{account(first, "a@example.invalid")}, DefaultDesktopRemoved: true}
	if err := s.saveClaudeAccounts(one); err != nil {
		t.Fatal(err)
	}
	two := one
	two.Accounts = append([]claudeAccount{}, one.Accounts...)
	two.Accounts = append(two.Accounts, account(second, "b@example.invalid"))
	saveTwo := s.saveClaudeAccounts(two)
	allowFirst := s.allowEnvironmentDesktop(first)
	allowSecond := s.allowEnvironmentDesktop(second)
	t.Logf("save second account desktop: %v; start first desktop allowed: %v; start second desktop: %v", saveTwo, allowFirst, allowSecond)
	if !errors.Is(saveTwo, errEnvironmentShared) || allowFirst != nil || !errors.Is(allowSecond, errEnvironmentShared) {
		t.Fatalf("one-Desktop-per-environment policy not in force: save=%v allow-first=%v allow-second=%v", saveTwo, allowFirst, allowSecond)
	}
}
