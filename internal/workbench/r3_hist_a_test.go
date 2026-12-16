package workbench

// Independent R3 checks of historical review items at the 5e531de baseline
// (test branch only, no product code changed). Each test asserts the
// behaviour the review asked for, so a failing test means the item is
// reproduced. Every account lives in t.TempDir(); HOME and XDG_CONFIG_HOME
// point into a temp dir as well, so nothing touches a real profile. All names,
// passwords and hosts are fictitious.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/desktop"
	"github.com/Lee-xeo/Claude-Cage/internal/hostbridge"
)

const (
	r3hPassword  = "r3-hist-password-甲"
	r3hPassword2 = "r3-hist-password-乙"
	r3hPassword3 = "r3-hist-password-丙"
	r3hWrong     = "r3-hist-wrong-password"
)

// r3hIsolateHome points the OS user config dir (trusted devices) into a
// temp dir and returns the trusted devices dir.
func r3hIsolateHome(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config-home"))
	t.Setenv("HOME", filepath.Join(root, "home"))
	devices, err := trustedDevicesDir()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(devices, root) {
		t.Fatalf("trusted devices dir escaped the test profile")
	}
	return devices
}

// r3hNewAccount creates a persisted, unlocked v2 account in its own temp
// profile and returns it with its first recovery key.
func r3hNewAccount(t *testing.T) (*localAccount, string) {
	t.Helper()
	a, err := loadLocalAccount(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	recovery, err := a.createAccount("测试账户乙", r3hPassword, "")
	if err != nil {
		t.Fatal(err)
	}
	if recovery == "" {
		t.Fatal("no recovery key issued at creation")
	}
	t.Cleanup(a.lock)
	return a, recovery
}

func r3hFileSHA(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func r3hRequireAuth(t *testing.T, path string) bool {
	t.Helper()
	var rec accountRecord
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &rec) != nil {
		t.Fatalf("account record unreadable: %v", err)
	}
	return rec.RequireAuthentication
}

func r3hKey(a *localAccount) []byte {
	a.mu.Lock()
	defer a.mu.Unlock()
	return bytes.Clone(a.key)
}

func r3hShort(sum string) string { return sum[:12] }

// ---------------------------------------------------------------------------
// L-01: while vaultBrowser holds the account mutex across a slow guest call,
// lock / logout / unlock must not queue behind it.

func TestR3Hist_L01_AccountOpsNotQueuedBehindSlowVaultBrowser(t *testing.T) {
	devices := r3hIsolateHome(t)
	const guestDelay = 3 * time.Second
	const limit = 300 * time.Millisecond
	ops := []struct {
		name string
		run  func(t *testing.T, s *Server) error
	}{
		{"lock-http", func(t *testing.T, s *Server) error {
			w := request(s, "POST", "/api/account/lock", s.origin, "{}", true)
			if w.Code != http.StatusOK {
				return fmt.Errorf("lock status %d: %s", w.Code, strings.TrimSpace(w.Body.String()))
			}
			return nil
		}},
		// The logout handler calls exactly this first (account.go, case "logout").
		{"logout-store", func(t *testing.T, s *Server) error {
			return s.account.lockAccessWithCleanup(true, devices)
		}},
		// Re-entering the password while unlocked (e.g. a second client).
		{"unlock-store", func(t *testing.T, s *Server) error {
			return s.account.unlock(r3hPassword)
		}},
	}
	for _, op := range ops {
		t.Run(op.name, func(t *testing.T) {
			s := testServer(t)
			a, _ := r3hNewAccount(t)
			s.account = a
			s.ready, s.credentials.Token = true, "r3-hist-guest"

			// Baseline without vault traffic (argon2 dominates unlock).
			baseline := time.Duration(0)
			if op.name == "unlock-store" {
				start := time.Now()
				if err := a.unlock(r3hPassword); err != nil {
					t.Fatalf("baseline unlock: %v", err)
				}
				baseline = time.Since(start)
			}

			entered := make(chan struct{}, 1)
			var releasedAt atomic.Int64
			var statusCalls atomic.Int32
			s.browserControl = browserClientForTest(t, s, browserTransport(func(r *http.Request) (*http.Response, error) {
				var in vaultBrowserInput
				_ = json.NewDecoder(r.Body).Decode(&in)
				reply := `{"ok":true}`
				if r.URL.Path == "/vault" && in.Action == "status" {
					statusCalls.Add(1)
					select {
					case entered <- struct{}{}:
					default:
					}
					select {
					case <-time.After(guestDelay):
					case <-r.Context().Done():
						return nil, r.Context().Err()
					}
					releasedAt.Store(time.Now().UnixNano())
					reply = `{"available":true,"origin":"https://mail.example.test","document":"doc","candidates":[],"entries":[]}`
				}
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(reply))}, nil
			}))

			vaultDone := make(chan int, 1)
			go func() {
				w := request(s, "POST", "/api/vault/browser", s.origin, `{"action":"status","tab":"tab"}`, true)
				vaultDone <- w.Code
			}()
			select {
			case <-entered:
			case code := <-vaultDone:
				t.Fatalf("setup: vault browser call never reached the guest stub (status %d)", code)
			case <-time.After(5 * time.Second):
				t.Fatal("setup: vault browser call did not reach the guest stub")
			}
			start := time.Now()
			err := op.run(t, s)
			done := time.Now()
			elapsed := done.Sub(start)
			vaultCode := <-vaultDone
			if err != nil {
				t.Fatalf("%s failed: %v", op.name, err)
			}
			if vaultCode != http.StatusOK || statusCalls.Load() != 1 {
				t.Fatalf("setup: vault status call %d, guest status calls %d", vaultCode, statusCalls.Load())
			}
			released := time.Unix(0, releasedAt.Load())
			t.Logf("%s took %v while a vault status call was held %v in the guest; baseline %v; finished %v after the guest stub returned",
				op.name, elapsed.Round(time.Millisecond), guestDelay, baseline.Round(time.Millisecond), done.Sub(released).Round(time.Millisecond))
			if elapsed > baseline+limit {
				t.Errorf("L-01 reproduced: %s waited %v behind vaultBrowser (withVault holds account.mu during the guest call); want < baseline+%v",
					op.name, elapsed.Round(time.Millisecond), limit)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// L-02: with a migration journal or a V1 record, lock / unlock / logout must
// leave account.json byte-identical.

func TestR3Hist_L02_LockUnlockLogoutKeepAccountFileDuringMigration(t *testing.T) {
	devices := r3hIsolateHome(t)

	// A v2 account loaded before an (interrupted) migration journal appeared,
	// the same setup as TestLegacyKeyringAndIncompleteMigrationPreserveFileDigestsReadOnly.
	journalAccount := func(t *testing.T, persistedLock bool) *localAccount {
		a, _ := r3hNewAccount(t)
		if persistedLock {
			if err := a.lockAccess(false); err != nil {
				t.Fatal(err)
			}
		}
		journal := filepath.Join(filepath.Dir(a.path), migrationJournalFile)
		if err := os.WriteFile(journal, []byte(`{"stage":"r3-hist-synthetic-interrupted"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if !a.migrationPending() {
			t.Fatal("setup: journal not detected")
		}
		return a
	}
	// A synthetic Version 1 record (legacy key, migration required).
	v1Account := func(t *testing.T, persistedLock bool) *localAccount {
		dir := t.TempDir()
		root := bytes.Repeat([]byte{0x3c}, 32)
		rec := accountRecord{Version: 1, Username: "synthetic-legacy-v1", RequireAuthentication: persistedLock}
		if err := sealAccountKey(&rec, r3hPassword, root); err != nil {
			t.Fatal(err)
		}
		if err := writePrivate(filepath.Join(dir, "account.json"), &rec); err != nil {
			t.Fatal(err)
		}
		a, err := loadLocalAccount(dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(a.lock)
		if !persistedLock {
			if err = a.unlock(r3hPassword); err != nil {
				t.Fatal(err)
			}
			if !a.view().LegacyKeyMigrationRequired {
				t.Fatal("setup: V1 record not flagged as needing migration")
			}
		}
		return a
	}
	cases := []struct {
		name          string
		make          func(*testing.T, bool) *localAccount
		persistedLock bool
		op            func(*localAccount) error
	}{
		{"journal/lock", journalAccount, false, func(a *localAccount) error { return a.lockAccess(false) }},
		{"journal/unlock", journalAccount, true, func(a *localAccount) error { return a.unlock(r3hPassword) }},
		{"journal/logout", journalAccount, false, func(a *localAccount) error { return a.lockAccessWithCleanup(true, devices) }},
		{"v1/lock", v1Account, false, func(a *localAccount) error { return a.lockAccess(false) }},
		{"v1/unlock", v1Account, true, func(a *localAccount) error { return a.unlock(r3hPassword) }},
		{"v1/logout", v1Account, false, func(a *localAccount) error { return a.lockAccessWithCleanup(true, devices) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := c.make(t, c.persistedLock)
			before := r3hFileSHA(t, a.path)
			authBefore := r3hRequireAuth(t, a.path)
			err := c.op(a)
			after := r3hFileSHA(t, a.path)
			authAfter := r3hRequireAuth(t, a.path)
			t.Logf("%s: err=%v; account.json sha256 %s -> %s; require_authentication on disk %v -> %v; unlocked now %v",
				c.name, err, r3hShort(before), r3hShort(after), authBefore, authAfter, a.view().Unlocked)
			if before != after {
				t.Errorf("L-02 reproduced: %s rewrote account.json while migration is incomplete", c.name)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// L-04: while the account is locked, a host-tools approval request must be
// refused, not fall back to the native OS dialog.

func TestR3Hist_L04_HostApprovalRefusedWhileLocked(t *testing.T) {
	r3hIsolateHome(t)
	s := testServer(t)
	a, _ := r3hNewAccount(t)
	s.account = a

	// Same wiring as startHostTools (host_tools.go); only the native dialog
	// is replaced by a recorder, so no real dialog can open.
	approvals := newHostApprovals()
	approvals.allowAnyDir = true
	approvals.remoteAsk = s.remoteApprovals.ask
	approvals.uiAsk = s.uiApprovals.ask
	var nativeCalls atomic.Int32
	var lastTitle atomic.Value
	approvals.ask = func(_ context.Context, title, _ string) (desktop.Scope, bool) {
		nativeCalls.Add(1)
		lastTitle.Store(title)
		return desktop.Once, true
	}

	if err := a.lockAccess(false); err != nil {
		t.Fatal(err)
	}
	if a.view().Unlocked {
		t.Fatal("setup: account still unlocked")
	}

	// Evidence: the Cage window cannot subscribe to UI approvals while locked.
	for _, path := range []string{"/api/client/approvals/events", "/api/host-tools/approvals/events"} {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		req := httptest.NewRequest("GET", s.origin+path, nil).WithContext(ctx)
		req.AddCookie(&http.Cookie{Name: s.cookieName(), Value: s.currentSession()})
		req.AddCookie(&http.Cookie{Name: s.cookieName() + "-desktop", Value: trustedViewProof(s.token)})
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, req)
		cancel()
		t.Logf("locked trusted-window GET %s -> %d", path, w.Code)
	}

	cases := []struct {
		name string
		run  func(context.Context) error
	}{
		{"command", func(ctx context.Context) error {
			return approvals.approve(ctx, hostbridge.CommandRequest{Command: "echo r3-hist", Dir: t.TempDir()})
		}},
		{"file", func(ctx context.Context) error {
			return approvals.approveFile(ctx, hostbridge.FileRequest{Tool: "read_local_file", Path: "/r3-hist/example.txt", Summary: "read /r3-hist/example.txt"})
		}},
		{"tool", func(ctx context.Context) error {
			return approvals.approveTool(ctx, hostbridge.ToolRequest{Plugin: "r3-hist-plugin", Tool: "do", Arguments: `{"x":1}`})
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before := nativeCalls.Load()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			err := c.run(ctx)
			asked := nativeCalls.Load() - before
			title, _ := lastTitle.Load().(string)
			t.Logf("locked account, %s approval: err=%v, native dialog asked %d time(s) (title %q)", c.name, err, asked, title)
			if asked != 0 {
				t.Errorf("L-04 reproduced: %s approval fell back to the native dialog while the account is locked", c.name)
			}
			if err == nil {
				t.Errorf("L-04 reproduced: %s approval was granted while the account is locked (want a locked refusal)", c.name)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// L-05: after a password change, the recovery key issued before the change
// must no longer reset the password.

func TestR3Hist_L05_PasswordChangeRetiresOldRecoveryKey(t *testing.T) {
	r3hIsolateHome(t)
	a, oldRecovery := r3hNewAccount(t)
	keyBefore := r3hKey(a)
	a.mu.Lock()
	recoveryBefore := bytes.Clone(a.record.Recovery.SealedKey)
	a.mu.Unlock()

	if err := a.changePassword(r3hPassword, r3hPassword2); err != nil {
		t.Fatal(err)
	}
	keyAfter := r3hKey(a)
	a.mu.Lock()
	recoveryAfter := bytes.Clone(a.record.Recovery.SealedKey)
	a.mu.Unlock()
	t.Logf("after password change: data key rotated=%v, recovery wrapping changed=%v",
		!bytes.Equal(keyBefore, keyAfter), !bytes.Equal(recoveryBefore, recoveryAfter))

	a.lock()
	next, err := a.resetPassword(oldRecovery, r3hPassword3)
	t.Logf("reset with the pre-change recovery key: err=%v, new key issued=%v", err, next != "")
	if err == nil {
		if uerr := a.unlock(r3hPassword3); uerr != nil {
			t.Fatalf("unlock after reset: %v", uerr)
		}
		t.Logf("after reset with the old recovery key the original data key is back in use: %v", bytes.Equal(r3hKey(a), keyBefore))
		t.Errorf("L-05 reproduced: the recovery key generated before the password change still resets the password and opens the same data key")
	}
}

// ---------------------------------------------------------------------------
// L3: scope and shape of the attempt limiter (localAccount.nextAttempt).

func TestR3Hist_L3_UnlockRateLimitScope(t *testing.T) {
	r3hIsolateHome(t)

	t.Run("cross-account", func(t *testing.T) {
		a, _ := r3hNewAccount(t)
		b, _ := r3hNewAccount(t)
		a.lock()
		b.lock()
		errA := a.unlock(r3hWrong)
		errB := b.unlock(r3hPassword)
		t.Logf("A wrong password: %v; B correct password immediately after: %v", errA, errB)
		if errA == nil || errB != nil {
			t.Errorf("a failure on account A throttled account B")
		}
	})

	// Recorded, not asserted: whether one failure throttles other paths or
	// another client of the same account.
	t.Run("same-account-record", func(t *testing.T) {
		{
			a, _ := r3hNewAccount(t)
			a.lock()
			_ = a.unlock(r3hWrong)
			err := a.unlock(r3hPassword)
			t.Logf("same account, other client: failed unlock then immediate correct unlock -> %v", err)
		}
		{
			a, rk := r3hNewAccount(t)
			a.lock()
			_ = a.unlock(r3hWrong)
			_, err := a.resetPassword(rk, r3hPassword2)
			t.Logf("same account: failed unlock then immediate recovery-reset with the correct key -> %v", err)
		}
		{
			a, _ := r3hNewAccount(t)
			_ = a.changePassword(r3hWrong, r3hPassword2)
			_, err := a.generateRecovery(r3hPassword)
			t.Logf("same account: failed change-password then immediate recovery-generate with the correct password -> %v", err)
			err = a.verifyVaultPassword(r3hPassword)
			t.Logf("same account: then immediate vault reveal re-auth with the correct password -> %v", err)
		}
		{
			a, _ := r3hNewAccount(t)
			cred, err := a.enrollDevice("biometric", r3hPassword)
			if err != nil {
				t.Fatal(err)
			}
			a.lock()
			_ = a.unlock(r3hWrong)
			err = a.unlockDevice("biometric", cred)
			t.Logf("same account: failed unlock then immediate device-unlock (biometric) -> %v", err)
		}
		{
			a, _ := r3hNewAccount(t)
			cred, err := a.enrollDevice("biometric", r3hPassword)
			if err != nil {
				t.Fatal(err)
			}
			a.lock()
			bad := cred
			bad.Secret = strings.Repeat("A", len(cred.Secret))
			for i := 0; i < 3; i++ {
				err = a.unlockDevice("biometric", bad)
			}
			uerr := a.unlock(r3hPassword)
			t.Logf("same account, no earlier password failure: 3 bad device credentials -> last %v; then immediate correct unlock -> %v", err, uerr)
		}
	})

	t.Run("escalation", func(t *testing.T) {
		a, _ := r3hNewAccount(t)
		a.lock()
		for i := 1; i <= 5; i++ {
			err := a.unlock(r3hWrong)
			immediate := a.unlock(r3hWrong)
			t.Logf("failure %d: %v; immediate retry: %v", i, err, immediate)
			if err == nil || err.Error() != "密码不正确" {
				t.Fatalf("setup: attempt %d after 1.1 s was not evaluated: %v", i, err)
			}
			time.Sleep(1100 * time.Millisecond)
		}
		err := a.unlock(r3hPassword)
		t.Logf("after 5 consecutive failures, the next attempt 1.1 s later -> %v", err)
		if err == nil {
			t.Errorf("L3 reproduced: the attempt limiter stays a fixed 1 s after repeated failures (no escalation)")
		}
	})
}

// ---------------------------------------------------------------------------
// L12: a locked GET /api/account must not list devices.

func r3hRedact(v any) any {
	switch x := v.(type) {
	case string:
		if x == "" {
			return ""
		}
		return fmt.Sprintf("<redacted %d chars>", len(x))
	case map[string]any:
		out := map[string]any{}
		for k, val := range x {
			out[k] = r3hRedact(val)
		}
		return out
	default:
		return v
	}
}

func TestR3Hist_L12_LockedAccountStatusHidesDevices(t *testing.T) {
	r3hIsolateHome(t)
	s := testServer(t)
	a, _ := r3hNewAccount(t)
	s.account = a
	for _, kind := range []string{"biometric", "automatic"} {
		if _, err := a.enrollDevice(kind, r3hPassword); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.lockAccess(false); err != nil {
		t.Fatal(err)
	}
	if a.view().Unlocked {
		t.Fatal("setup: still unlocked")
	}
	t.Logf("locked, no session cookie: GET /api/account -> %d", request(s, "GET", "/api/account", "", "", false).Code)
	views := []struct {
		name string
		get  func() *httptest.ResponseRecorder
	}{
		{"session-cookie", func() *httptest.ResponseRecorder { return request(s, "GET", "/api/account", "", "", true) }},
		{"trusted-window", func() *httptest.ResponseRecorder {
			return trustedDesktopRequest(t, s, "GET", "/api/account", "", nil)
		}},
	}
	for _, v := range views {
		t.Run(v.name, func(t *testing.T) {
			w := v.get()
			if w.Code != http.StatusOK {
				t.Fatalf("locked GET /api/account -> %d %s", w.Code, strings.TrimSpace(w.Body.String()))
			}
			var body map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body["unlocked"] != false {
				t.Fatalf("setup: response says unlocked=%v", body["unlocked"])
			}
			keys := make([]string, 0, len(body))
			for k := range body {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			var parts []string
			for _, k := range keys {
				parts = append(parts, fmt.Sprintf("%s=%v", k, r3hRedact(body[k])))
			}
			t.Logf("locked %s fields: %s", v.name, strings.Join(parts, "; "))
			if d, ok := body["devices"]; ok {
				kinds := []string{}
				if m, ok := d.(map[string]any); ok {
					for k := range m {
						kinds = append(kinds, k)
					}
				}
				sort.Strings(kinds)
				t.Errorf("L12 reproduced: locked status lists devices (kinds %v, each with its device ID)", kinds)
			}
		})
	}
}
