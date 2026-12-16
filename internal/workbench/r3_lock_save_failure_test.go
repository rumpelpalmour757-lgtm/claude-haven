package workbench

// Independent R3 checks for draft PRs #9 and #13 (test branch only).
//
// They drive the real /api/account handlers with a real persisted account and
// a save that fails. Two ways to make the save fail:
//
//   - path trick (any OS): the account path is swapped for a directory, the
//     same trick the existing #9 test uses. The device binding changes with
//     the path, so these runs only check the controller process itself.
//   - full disk (Linux): R3_FULL_FS_DIR names an empty, small tmpfs. The test
//     fills it after the account exists, so the record on disk stays readable
//     and the binding stays the same. Run through
//     tests/r3-pr9-pr13/run-go-full-disk.sh, which mounts the tmpfs in a
//     private mount namespace. Without the variable these tests are skipped.
//
// When R3_FIXTURE_OUT names a directory, the full-disk tests also write the
// exact HTTP exchanges the browser would see, for the UI render tests in
// tests/r3-pr9-pr13. All data is fictitious.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const r3Password = "r3-test-password-甲"

type r3Exchange struct {
	Method      string `json:"method"`
	Path        string `json:"path"`
	Status      int    `json:"status"`
	ContentType string `json:"content_type"`
	Body        string `json:"body"`
}

type r3Fixture struct {
	Scenario  string       `json:"scenario"`
	Note      string       `json:"note"`
	Exchanges []r3Exchange `json:"exchanges"`
}

func r3Call(t *testing.T, s *Server, method, path, body string, record *[]r3Exchange) r3Exchange {
	t.Helper()
	origin := ""
	if method != "GET" {
		origin = s.origin
	}
	w := request(s, method, path, origin, body, true)
	got := r3Exchange{Method: method, Path: strings.TrimPrefix(path, "/api"), Status: w.Code, ContentType: w.Header().Get("Content-Type"), Body: w.Body.String()}
	if record != nil {
		*record = append(*record, got)
	}
	return got
}

func r3WriteFixture(t *testing.T, f r3Fixture) {
	t.Helper()
	dir := os.Getenv("R3_FIXTURE_OUT")
	if dir == "" {
		return
	}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, f.Scenario+".json"), append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

// r3PersistedServer swaps testServer's in-memory account for a real persisted
// one in profile, unlocked, with Remember me enabled.
func r3PersistedServer(t *testing.T, profile string) (*Server, string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(profile, "config-home"))
	t.Setenv("HOME", filepath.Join(profile, "home"))
	devices, err := trustedDevicesDir()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(devices, profile) {
		t.Fatalf("trusted devices dir %q escaped the test profile", devices)
	}
	a, err := loadLocalAccount(profile)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.create("测试账户甲", r3Password, ""); err != nil {
		t.Fatal(err)
	}
	if err = a.trustedLogin("enable", r3Password, devices); err != nil {
		t.Fatal(err)
	}
	s := testServer(t)
	s.account = a
	t.Cleanup(a.lock)
	if !a.view().Unlocked || !a.view().TrustedLogin {
		t.Fatal("fixture account is not unlocked with Remember me")
	}
	return s, devices
}

// r3Restart is a new controller process reading the same profile.
func r3Restart(t *testing.T, profile string) *localAccount {
	t.Helper()
	a, err := loadLocalAccount(profile)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// --- Path trick: the controller process itself ------------------------------

// R3-L1: a manual lock whose save fails must leave this process locked
// (PR #9) and must say the lock was not saved.
func TestR3ManualLockSaveFailureLocksProcess(t *testing.T) {
	s := testServer(t)
	s.account = newTestAccount(t)
	epoch, _ := s.account.access()
	s.account.path = t.TempDir()
	got := r3Call(t, s, "POST", "/api/account/lock", "{}", nil)
	if got.Status < 400 {
		t.Fatalf("failed save reported success: %d %s", got.Status, got.Body)
	}
	if s.account.view().Unlocked || epoch.Err() == nil {
		t.Fatalf("process still unlocked after the failed save (status %d, body %q)", got.Status, strings.TrimSpace(got.Body))
	}
	if !strings.Contains(got.Body, "未能保存锁定状态") {
		t.Fatalf("reply does not say the lock was not saved: %q", strings.TrimSpace(got.Body))
	}
	if w := request(s, "GET", "/api/settings", "", "", true); w.Code != http.StatusLocked {
		t.Fatalf("settings still readable after the failed lock: %d", w.Code)
	}
}

// R3-L2: logout whose save fails must leave this process locked and say so.
func TestR3LogoutSaveFailureLocksProcess(t *testing.T) {
	s := testServer(t)
	s.account = newTestAccount(t)
	epoch, _ := s.account.access()
	s.account.path = t.TempDir()
	got := r3Call(t, s, "POST", "/api/account/logout", "{}", nil)
	if got.Status < 400 || !strings.Contains(got.Body, "未能保存退出状态") {
		t.Fatalf("failed save not reported: %d %q", got.Status, strings.TrimSpace(got.Body))
	}
	if s.account.view().Unlocked || epoch.Err() == nil {
		t.Fatal("process still unlocked after the failed logout save")
	}
}
