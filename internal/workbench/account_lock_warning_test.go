package workbench

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func lockWarningAccount(t *testing.T, name string) *localAccount {
	t.Helper()
	a, err := loadLocalAccount(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = a.create(name, "lock-warning-password", ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.lock)
	return a
}

func readAccountView(t *testing.T, s *Server) map[string]any {
	t.Helper()
	w := request(s, "GET", "/api/account", "", "", true)
	if w.Code != http.StatusOK {
		t.Fatalf("account status: %d %s", w.Code, w.Body.String())
	}
	var view map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	return view
}

// A lock or logout whose saved state could not be written must stay visible
// on the lock screen: every later status read, including one from a reloaded
// page, reports it until the account is opened again.
func TestLockSaveFailureWarningIsReportedByEveryStatusRead(t *testing.T) {
	for _, action := range []string{"lock", "logout"} {
		t.Run(action, func(t *testing.T) {
			s := testServer(t)
			s.account = lockWarningAccount(t, "alice-test")
			saved := s.account.path
			s.account.path = t.TempDir() // Cannot replace an existing directory with a regular file.
			w := request(s, "POST", "/api/account/"+action, s.origin, "{}", true)
			if w.Code < 400 {
				t.Fatalf("save failure not reported: %d %s", w.Code, w.Body.String())
			}
			want := "未能保存锁定状态"
			if action == "logout" {
				want = "未能保存退出状态"
			}
			for range 2 {
				view := readAccountView(t, s)
				warning, _ := view["lock_save_warning"].(string)
				if view["unlocked"] != false || !strings.Contains(warning, want) {
					t.Fatalf("status read lost the save failure: %v", view)
				}
				if view["username"] != "" {
					t.Fatalf("locked status exposed the account name: %v", view)
				}
			}
			// Opening the account again ends the warning; a later lock that
			// is saved does not bring it back.
			s.account.path = saved
			if w = request(s, "POST", "/api/account/unlock", s.origin, `{"password":"lock-warning-password"}`, true); w.Code != http.StatusOK {
				t.Fatalf("unlock: %d %s", w.Code, w.Body.String())
			}
			if view := readAccountView(t, s); view["lock_save_warning"] != nil {
				t.Fatalf("warning survived unlock: %v", view)
			}
			if w = request(s, "POST", "/api/account/lock", s.origin, "{}", true); w.Code != http.StatusOK {
				t.Fatalf("lock: %d %s", w.Code, w.Body.String())
			}
			if view := readAccountView(t, s); view["lock_save_warning"] != nil || view["unlocked"] != false {
				t.Fatalf("saved lock reported a warning: %v", view)
			}
		})
	}
}

func viewJSON(t *testing.T, a *localAccount) map[string]any {
	t.Helper()
	b, err := json.Marshal(a.view())
	if err != nil {
		t.Fatal(err)
	}
	var view map[string]any
	if err = json.Unmarshal(b, &view); err != nil {
		t.Fatal(err)
	}
	return view
}

// The warning belongs to the account whose lock failed. Another account's
// status never carries it.
func TestLockSaveFailureWarningIsScopedToItsAccount(t *testing.T) {
	alice := lockWarningAccount(t, "alice-test")
	bob := lockWarningAccount(t, "bob-test")
	alice.path = t.TempDir()
	if err := alice.lockAccess(false); err == nil {
		t.Fatal("lock save failure not returned")
	}
	if v := viewJSON(t, alice); v["lock_save_warning"] == nil {
		t.Fatalf("failed lock left no warning: %v", v)
	}
	if err := bob.lockAccess(false); err != nil {
		t.Fatal(err)
	}
	if v := viewJSON(t, bob); v["lock_save_warning"] != nil || v["unlocked"] != false {
		t.Fatalf("bob-test status carries another account's warning: %v", v)
	}
}
