package workbench

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/cage"
)

func snapshotDirDigests(t *testing.T, root string) map[string]string {
	t.Helper()
	digests := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		slashRel := filepath.ToSlash(rel)
		if slashRel == "logs" || strings.HasPrefix(slashRel, "logs/") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(raw)
		digests[slashRel] = hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		t.Fatalf("snapshotDirDigests(%s): %v", root, err)
	}
	return digests
}

func assertDigestsUnchanged(t *testing.T, before, after map[string]string) {
	t.Helper()
	if len(before) != len(after) {
		var bk, ak []string
		for k := range before {
			bk = append(bk, k)
		}
		for k := range after {
			ak = append(ak, k)
		}
		sort.Strings(bk)
		sort.Strings(ak)
		t.Fatalf("file set changed: before=%v after=%v", bk, ak)
	}
	for k, want := range before {
		if got, ok := after[k]; !ok || got != want {
			t.Fatalf("file digest mutated for %s: before=%s after=%s", k, want, got)
		}
	}
}

func attachPersistedAccount(t *testing.T, s *Server, username, password string) {
	t.Helper()
	if s.account != nil {
		s.account.lock()
	}
	if err := os.Remove(filepath.Join(s.profile, "account.json")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	acct, err := loadLocalAccount(s.profile)
	if err != nil {
		t.Fatal(err)
	}
	if err := acct.create(username, password, ""); err != nil {
		t.Fatal(err)
	}
	s.account = acct
	t.Cleanup(acct.lock)
}

func trustedDesktopRequest(t *testing.T, s *Server, method, path, body string, extraHeaders map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var reader *strings.Reader
	if body != "" {
		reader = strings.NewReader(body)
	} else {
		reader = strings.NewReader("")
	}
	req := httptest.NewRequest(method, s.origin+path, reader)
	if method != http.MethodGet {
		req.Header.Set("Origin", s.origin)
		req.Header.Set("Content-Type", "application/json")
	}
	req.AddCookie(&http.Cookie{Name: s.cookieName(), Value: s.currentSession()})
	req.AddCookie(&http.Cookie{Name: s.cookieName() + "-desktop", Value: trustedViewProof(s.token)})
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, req)
	return w
}

func TestAccountEnvironmentABOnlyPrivateIsolationAndExplicitShare(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	a := environmentFixture(t, home, "a")
	b := environmentFixture(t, home, "b")
	attachPersistedAccount(t, a, "A_ONLY_USER", "A_ONLY_pass_12345")
	attachPersistedAccount(t, b, "B_ONLY_USER", "B_ONLY_pass_67890")

	credA, err := a.account.enrollDevice("biometric", "A_ONLY_pass_12345")
	if err != nil {
		t.Fatal(err)
	}
	credB, err := b.account.enrollDevice("biometric", "B_ONLY_pass_67890")
	if err != nil {
		t.Fatal(err)
	}

	acctA := enrollObserved(t, a, observedAccount("a_only@example.invalid"))
	acctB := enrollObserved(t, b, observedAccount("b_only@example.invalid"))

	if err := a.prepareEnvironment(); err != nil {
		t.Fatal(err)
	}
	if err := b.prepareEnvironment(); err != nil {
		t.Fatal(err)
	}

	// Seed A_ONLY and B_ONLY favorites, vault entries, and saved download records.
	if w := request(a, "POST", "/api/favorites", a.origin, `{"action":"save","title":"A_ONLY_FAV","url":"https://a-only.example.invalid/history"}`, true); w.Code != http.StatusOK {
		t.Fatalf("seed A favorite: %d %s", w.Code, w.Body.String())
	}
	if w := request(b, "POST", "/api/favorites", b.origin, `{"action":"save","title":"B_ONLY_FAV","url":"https://b-only.example.invalid/history"}`, true); w.Code != http.StatusOK {
		t.Fatalf("seed B favorite: %d %s", w.Code, w.Body.String())
	}
	if err := a.account.withVault(t.Context(), true, func(db *vaultData) error {
		db.Blocked = []string{"https://a-only-vault.example.invalid"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := b.account.withVault(t.Context(), true, func(db *vaultData) error {
		db.Blocked = []string{"https://b-only-vault.example.invalid"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	dlA := SavedDownload{
		ID:   "aaaaaaaa-1111-4111-8111-111111111111",
		Name: "A_ONLY_file.pdf",
		Path: filepath.Join(cage.EnvironmentDir(a.profile), "Downloads", "A_ONLY_file.pdf"),
	}
	dlB := SavedDownload{
		ID:   "bbbbbbbb-2222-4222-8222-222222222222",
		Name: "B_ONLY_file.pdf",
		Path: filepath.Join(cage.EnvironmentDir(b.profile), "Downloads", "B_ONLY_file.pdf"),
	}
	if err := rememberDownload(a.profile, dlA, true); err != nil {
		t.Fatal(err)
	}
	if err := rememberDownload(b.profile, dlB, true); err != nil {
		t.Fatal(err)
	}

	// Explicitly authorized shared project folder is tracked separately and allowed in both.
	sharedProject := filepath.Join(home, "explicit-shared-repo")
	if err := os.MkdirAll(sharedProject, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sharedProject, "SHARED_SPEC.md"), []byte("EXPLICIT_SHARED_PROJECT"), 0600); err != nil {
		t.Fatal(err)
	}
	resolvedA, err := validateWorkspace(sharedProject, a.profile)
	if err != nil {
		t.Fatalf("A rejected explicit shared folder: %v", err)
	}
	resolvedB, err := validateWorkspace(sharedProject, b.profile)
	if err != nil {
		t.Fatalf("B rejected explicit shared folder: %v", err)
	}
	if resolvedA != resolvedB {
		t.Fatalf("explicit shared folder mismatch: %q vs %q", resolvedA, resolvedB)
	}

	// Close & reopen A from disk while B stays open, then close & reopen B while A stays open.
	if err := a.account.lockAccess(false); err != nil {
		t.Fatal(err)
	}
	reloadedA, err := loadLocalAccount(a.profile)
	if err != nil {
		t.Fatal(err)
	}
	a.account = reloadedA
	t.Cleanup(reloadedA.lock)
	if err := a.account.unlockDevice("biometric", credB); err == nil {
		t.Fatal("B's biometric credential unlocked A")
	}
	if err := a.account.unlockDevice("biometric", credA); err != nil {
		t.Fatalf("A's own biometric credential failed after reopen: %v", err)
	}

	if err := b.account.lockAccess(false); err != nil {
		t.Fatal(err)
	}
	reloadedB, err := loadLocalAccount(b.profile)
	if err != nil {
		t.Fatal(err)
	}
	b.account = reloadedB
	t.Cleanup(reloadedB.lock)
	if err := b.account.unlockDevice("biometric", credA); err == nil {
		t.Fatal("A's biometric credential unlocked B")
	}
	if err := b.account.unlock("B_ONLY_pass_67890"); err != nil {
		t.Fatalf("B password unlock failed after reopen: %v", err)
	}

	// Verify private surfaces never leak A_ONLY into B or B_ONLY into A.
	for _, tc := range []struct {
		name      string
		own       *Server
		ownMark   string
		otherMark string
		ownEmail  string
		otherMail string
		ownVault  string
		otherVlt  string
	}{
		{"A", a, "A_ONLY", "B_ONLY", acctA.Email, acctB.Email, "https://a-only-vault.example.invalid", "https://b-only-vault.example.invalid"},
		{"B", b, "B_ONLY", "A_ONLY", acctB.Email, acctA.Email, "https://b-only-vault.example.invalid", "https://a-only-vault.example.invalid"},
	} {
		for _, ep := range []string{"/api/account", "/api/favorites", "/api/browser/files/saved", "/api/<wsl-user>-accounts"} {
			w := request(tc.own, "GET", ep, "", "", true)
			if w.Code != http.StatusOK {
				t.Fatalf("%s GET %s status=%d body=%s", tc.name, ep, w.Code, w.Body.String())
			}
			body := w.Body.String()
			if strings.Contains(body, tc.otherMark) || strings.Contains(body, tc.otherMail) {
				t.Fatalf("%s %s leaked foreign marker: %s", tc.name, ep, body)
			}
			if ep != "/api/<wsl-user>-accounts" && !strings.Contains(body, tc.ownMark) {
				t.Fatalf("%s %s lost own marker %s: %s", tc.name, ep, tc.ownMark, body)
			}
			if ep == "/api/<wsl-user>-accounts" && !strings.Contains(body, tc.ownEmail) {
				t.Fatalf("%s %s lost own <wsl-user> account %s: %s", tc.name, ep, tc.ownEmail, body)
			}
		}
		if err := tc.own.account.withVault(t.Context(), false, func(db *vaultData) error {
			if len(db.Blocked) != 1 || db.Blocked[0] != tc.ownVault || db.Blocked[0] == tc.otherVlt {
				t.Fatalf("%s vault cross-contaminated: %+v", tc.name, db.Blocked)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAccountLockAndRevokeIsolateClaimedVsPendingNativeQueueAcrossAB(t *testing.T) {
	for _, trigger := range []string{"lock", "device-revoke", "silent-epoch-reset"} {
		t.Run(trigger, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)

			a := environmentFixture(t, home, "a")
			b := environmentFixture(t, home, "b")
			attachPersistedAccount(t, a, "A_ONLY_QUEUE", "initial-test-password")
			attachPersistedAccount(t, b, "B_ONLY_QUEUE", "b-only-test-password")

			if _, err := a.account.enrollDevice("biometric", "initial-test-password"); err != nil {
				t.Fatal(err)
			}

			registerWindow := func(s *Server) string {
				t.Helper()
				reg := request(s, "POST", "/api/agent/native/window", s.origin, `{"ticket":"`+s.issueTicket()+`"}`, true)
				if reg.Code != http.StatusOK {
					t.Fatalf("register window: %d %s", reg.Code, reg.Body.String())
				}
				var out struct {
					Proof string `json:"window_proof"`
				}
				if err := json.Unmarshal(reg.Body.Bytes(), &out); err != nil || out.Proof == "" {
					t.Fatalf("parse window_proof: %v", err)
				}
				return out.Proof
			}
			proofAOld := registerWindow(a)
			proofB := registerWindow(b)

			submit := func(s *Server, marker string) agentNativeItem {
				t.Helper()
				payload := `{"connection_id":"local","request":{"action":"clipboardWrite","text":"` + marker + `"}}`
				w := trustedDesktopRequest(t, s, http.MethodPost, "/api/agent/native", payload, nil)
				if w.Code != http.StatusAccepted {
					t.Fatalf("submit %s: %d %s", marker, w.Code, w.Body.String())
				}
				var item agentNativeItem
				if err := json.Unmarshal(w.Body.Bytes(), &item); err != nil || item.ID == "" {
					t.Fatalf("decode submitted item: %v", err)
				}
				return item
			}

			// Submit two requests on A: claim the first (already handed off to OS/window -> running),
			// leave the second unexecuted in the queue (pending). Submit one request on B.
			itemAClaimed := submit(a, "A_ONLY_CLAIMED_BEFORE")
			claimW := trustedDesktopRequest(t, a, http.MethodGet, "/api/agent/native?consumer=window&connection=local", "", map[string]string{
				"X-Cage-Agent-Window": proofAOld,
			})
			var claimedGot agentNativeItem
			if claimW.Code != http.StatusOK || json.Unmarshal(claimW.Body.Bytes(), &claimedGot) != nil || claimedGot.ID != itemAClaimed.ID || claimedGot.Status != "running" {
				t.Fatalf("expected A first item claimed as running: %d %s", claimW.Code, claimW.Body.String())
			}
			itemAPending := submit(a, "A_ONLY_PENDING_BEFORE")
			itemBPending := submit(b, "B_ONLY_ACTIVE_WORK")

			// Trigger state transition on A.
			switch trigger {
			case "lock":
				w := request(a, "POST", "/api/account/lock", a.origin, "{}", true)
				if w.Code != http.StatusOK {
					t.Fatalf("lock A: %d %s", w.Code, w.Body.String())
				}
				if w := request(a, "POST", "/api/account/unlock", a.origin, `{"password":"initial-test-password"}`, true); w.Code != http.StatusOK {
					t.Fatalf("re-unlock A: %d %s", w.Code, w.Body.String())
				}
			case "device-revoke":
				w := request(a, "POST", "/api/account/device-revoke", a.origin, `{"kind":"biometric"}`, true)
				if w.Code != http.StatusOK {
					t.Fatalf("revoke A device: %d %s", w.Code, w.Body.String())
				}
			case "silent-epoch-reset":
				// Models an out-of-band lock + re-unlock where cancelPendingAgentNative was not called directly,
				// testing pure nativeAccessScope epoch isolation between running and pending items.
				a.account.lock()
				if err := a.account.unlock("initial-test-password"); err != nil {
					t.Fatal(err)
				}
			}

			// Workspace B MUST continue claiming and completing its work with zero disruption.
			claimB := trustedDesktopRequest(t, b, http.MethodGet, "/api/agent/native?consumer=window&connection=local", "", map[string]string{
				"X-Cage-Agent-Window": proofB,
			})
			var gotB agentNativeItem
			if claimB.Code != http.StatusOK || json.Unmarshal(claimB.Body.Bytes(), &gotB) != nil || gotB.ID != itemBPending.ID {
				t.Fatalf("B queue disrupted by A (%s): %d %s", trigger, claimB.Code, claimB.Body.String())
			}
			compB := trustedDesktopRequest(t, b, http.MethodPost, "/api/agent/native/"+itemBPending.ID+"/complete", `{"result":{"marker":"B_ONLY_DONE"}}`, map[string]string{
				"X-Cage-Agent-Window": proofB,
			})
			if compB.Code != http.StatusOK {
				t.Fatalf("B completion failed: %d %s", compB.Code, compB.Body.String())
			}
			readB := trustedDesktopRequest(t, b, http.MethodGet, "/api/agent/native/"+itemBPending.ID, "", nil)
			if readB.Code != http.StatusOK || !strings.Contains(readB.Body.String(), "B_ONLY_DONE") || strings.Contains(readB.Body.String(), "A_ONLY") {
				t.Fatalf("B result missing or polluted: %d %s", readB.Code, readB.Body.String())
			}

			// A new window on A must NOT receive the unexecuted pending item from the old epoch.
			proofANew := registerWindow(a)
			claimANew := trustedDesktopRequest(t, a, http.MethodGet, "/api/agent/native?consumer=window&connection=local", "", map[string]string{
				"X-Cage-Agent-Window": proofANew,
			})
			if claimANew.Code != http.StatusOK || strings.TrimSpace(claimANew.Body.String()) != "{}" {
				t.Fatalf("new window on A received stale pending work (%s): %d %s", trigger, claimANew.Code, claimANew.Body.String())
			}

			// Late completion from the old OS/window action (already running before lock/revoke)
			// must not expose A_ONLY_STALE_RESULT to the new window or to B.
			lateComplete := trustedDesktopRequest(t, a, http.MethodPost, "/api/agent/native/"+itemAClaimed.ID+"/complete", `{"result":{"leaked":"A_ONLY_STALE_RESULT"}}`, map[string]string{
				"X-Cage-Agent-Window": proofAOld,
			})
			if lateComplete.Code != http.StatusOK {
				t.Fatalf("late receipt acknowledgement status=%d body=%s", lateComplete.Code, lateComplete.Body.String())
			}
			for _, oldID := range []string{itemAClaimed.ID, itemAPending.ID} {
				readNew := trustedDesktopRequest(t, a, http.MethodGet, "/api/agent/native/"+oldID, "", nil)
				if readNew.Code != http.StatusGone || strings.Contains(readNew.Body.String(), "A_ONLY_STALE_RESULT") {
					t.Fatalf("old item %s visible in new epoch (%s): %d %s", oldID, trigger, readNew.Code, readNew.Body.String())
				}
			}
		})
	}
}

func TestObservedLoginAndRotationDelayedLostRefusedNoFalseCloseOrReplay(t *testing.T) {
	// Repeat 3 times per RUNBOOK timing/stability check requirement.
	for attempt := 1; attempt <= 3; attempt++ {
		s, id, _ := metadataFixture(t)
		acctID := strings.Repeat("a", 24)
		if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{
			{ID: acctID, Email: "a_only@example.invalid", Source: "managed", Status: "ready", Enabled: true},
		}}); err != nil {
			t.Fatal(err)
		}
		s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) {
			return claudeGuestSnapshot{LoggedIn: true, Email: "a_only@example.invalid"}, nil
		}

		resetRecord := func() (*mobileRecord, *terminalSession) {
			rec, err := s.mobileCLI.record(s.profile, id)
			if err != nil {
				t.Fatal(err)
			}
			rec.Launcher = "<wsl-user>"
			rec.Connection = "22222222-2222-4222-8222-222222222222"
			rec.Account = claudeSelection{}
			if err := writePrivate(mobileRecordPath(s.profile, id), rec); err != nil {
				t.Fatal(err)
			}
			tab := s.terminals.get(rec.TerminalID)
			tab.mu.Lock()
			tab.closed = false
			tab.connectionID = rec.Connection
			tab.sharedID = id
			tab.claudeAccountID = ""
			tab.loginNotice = ""
			tab.mu.Unlock()
			return rec, tab
		}

		// Case 1: Delayed confirmation arriving after window/terminal was rebound to a new connection
		// must NOT close the rebound terminal or overwrite its connection.
		rec1, tab1 := resetRecord()
		hint1 := codeLoginHint{Stamp: "11", Subject: claudeIdentityHash("a_only@example.invalid", ""), Owner: rec1.Connection}
		state1 := codeLoginObservation{current: hint1, connection: rec1.Connection}
		var delayedCalls atomic.Int32
		s.observeCodeLoginWithConfirmation(t.Context(), rec1.snapshot(), &state1, func(context.Context, *mobileRecord, string) (bool, error) {
			delayedCalls.Add(1)
			time.Sleep(15 * time.Millisecond)
			tab1.mu.Lock()
			tab1.connectionID = "33333333-3333-4333-8333-333333333333"
			tab1.sharedID = "99999999-9999-4999-8999-999999999999"
			tab1.mu.Unlock()
			return false, nil
		})
		if delayedCalls.Load() != 1 || tab1.closed {
			t.Fatalf("attempt %d: delayed response after rebind closed terminal or replayed (calls=%d closed=%v)", attempt, delayedCalls.Load(), tab1.closed)
		}

		// Case 2: Lost reply (transport drop) leaves terminal open and succeeds cleanly on single retry.
		rec2, tab2 := resetRecord()
		hint2 := codeLoginHint{Stamp: "12", Subject: claudeIdentityHash("a_only@example.invalid", ""), Owner: rec2.Connection}
		state2 := codeLoginObservation{current: hint2, connection: rec2.Connection}
		var lostCalls atomic.Int32
		acceptLostThenOK := func(context.Context, *mobileRecord, string) (bool, error) {
			if lostCalls.Add(1) == 1 {
				return false, errors.New("simulated lost reply")
			}
			return true, nil
		}
		s.observeCodeLoginWithConfirmation(t.Context(), rec2.snapshot(), &state2, acceptLostThenOK)
		if tab2.closed || state2.stamp == hint2.Stamp {
			t.Fatalf("attempt %d: lost reply closed terminal or prematurely committed stamp", attempt)
		}
		state2.nextTry = time.Time{}
		s.observeCodeLoginWithConfirmation(t.Context(), rec2.snapshot(), &state2, acceptLostThenOK)
		if lostCalls.Load() != 2 || tab2.closed || state2.stamp != hint2.Stamp {
			t.Fatalf("attempt %d: retry after lost reply failed (calls=%d closed=%v stamp=%q)", attempt, lostCalls.Load(), tab2.closed, state2.stamp)
		}

		// Case 3: Explicit refusal on still-bound terminal closes ONLY that matching terminal,
		// without replaying the callback.
		rec3, tab3 := resetRecord()
		hint3 := codeLoginHint{Stamp: "13", Subject: claudeIdentityHash("a_only@example.invalid", ""), Owner: rec3.Connection}
		state3 := codeLoginObservation{current: hint3, connection: rec3.Connection}
		var refuseCalls atomic.Int32
		s.observeCodeLoginWithConfirmation(t.Context(), rec3.snapshot(), &state3, func(context.Context, *mobileRecord, string) (bool, error) {
			refuseCalls.Add(1)
			return false, nil
		})
		if refuseCalls.Load() != 1 || !tab3.closed {
			t.Fatalf("attempt %d: explicit refusal on matching terminal got calls=%d closed=%v", attempt, refuseCalls.Load(), tab3.closed)
		}
	}
}

func TestLegacyKeyringAndIncompleteMigrationPreserveFileDigestsReadOnly(t *testing.T) {
	// Part A: Synthetic Version 1 legacy workspace read-only protection & digest preservation.
	legacyDir := t.TempDir()
	rootKey := bytes.Repeat([]byte{0x5a}, 32)
	defer clear(rootKey)
	v1Record := accountRecord{Version: 1, Username: "synthetic-legacy-v1"}
	if err := sealAccountKey(&v1Record, "legacy-pass-1234", rootKey); err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(filepath.Join(legacyDir, "account.json"), &v1Record); err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(filepath.Join(legacyDir, "favorites.json"), map[string]any{"items": []any{}, "folders": []any{}}); err != nil {
		t.Fatal(err)
	}
	beforeV1 := snapshotDirDigests(t, legacyDir)

	legacyAcct, err := loadLocalAccount(legacyDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := legacyAcct.unlock("legacy-pass-1234"); err != nil {
		t.Fatal(err)
	}
	if !legacyAcct.view().LegacyKeyMigrationRequired || legacyAcct.view().LegacyKeyWarning == "" {
		t.Fatalf("expected LegacyKeyMigrationRequired warning on v1 account: %+v", legacyAcct.view())
	}
	if key, err := legacyAcct.desktopKey(); err == nil || len(key) != 0 {
		t.Fatal("v1 account exported raw root key as desktopKey")
	}
	legacySrv := testServer(t)
	legacySrv.profile = legacyDir
	legacySrv.account = legacyAcct
	if w := request(legacySrv, "POST", "/api/account/migrate-legacy-key", legacySrv.origin, "{}", true); w.Code != http.StatusNotFound {
		t.Fatalf("migrate-legacy-key endpoint unexpectedly exposed: %d", w.Code)
	}
	if _, err := os.Lstat(filepath.Join(legacyDir, migrationJournalFile)); !os.IsNotExist(err) {
		t.Fatalf("unexpected migration journal created: %v", err)
	}
	legacyAcct.lock()
	afterV1 := snapshotDirDigests(t, legacyDir)
	assertDigestsUnchanged(t, beforeV1, afterV1)

	// Part B: Synthetic interrupted migration journal blocks all mutations and preserves every file digest.
	partialDir := t.TempDir()
	v2Master := bytes.Repeat([]byte{0x6b}, 32)
	defer clear(v2Master)
	v2Record := accountRecord{Version: 2, Username: "synthetic-partial-migration"}
	if err := sealAccountKey(&v2Record, "partial-pass-1234", v2Master); err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(filepath.Join(partialDir, "account.json"), &v2Record); err != nil {
		t.Fatal(err)
	}
	activeAcct, err := loadLocalAccount(partialDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := activeAcct.unlock("partial-pass-1234"); err != nil {
		t.Fatal(err)
	}
	defer activeAcct.lock()

	journalPath := filepath.Join(partialDir, migrationJournalFile)
	if err := os.WriteFile(journalPath, []byte(`{"stage":"interrupted-synthetic-test"}`), 0600); err != nil {
		t.Fatal(err)
	}
	beforePartial := snapshotDirDigests(t, partialDir)

	if _, err := loadLocalAccount(partialDir); !errors.Is(err, errLegacyKeyMigrationPending) {
		t.Fatalf("loadLocalAccount accepted interrupted migration dir: %v", err)
	}
	if err := activeAcct.changePassword("partial-pass-1234", "new-password-5678"); !errors.Is(err, errLegacyKeyMigrationPending) {
		t.Fatalf("changePassword bypassed migration journal: %v", err)
	}
	if _, err := activeAcct.enrollDevice("automatic", "partial-pass-1234"); !errors.Is(err, errLegacyKeyMigrationPending) {
		t.Fatalf("enrollDevice bypassed migration journal: %v", err)
	}
	if err := activeAcct.revokeDevice("automatic"); !errors.Is(err, errLegacyKeyMigrationPending) {
		t.Fatalf("revokeDevice bypassed migration journal: %v", err)
	}
	if err := activeAcct.trustedLogin("enable", "partial-pass-1234", t.TempDir()); !errors.Is(err, errLegacyKeyMigrationPending) {
		t.Fatalf("trustedLogin bypassed migration journal: %v", err)
	}
	if key, err := activeAcct.desktopKey(); len(key) != 0 || !errors.Is(err, errLegacyKeyMigrationPending) {
		t.Fatalf("desktopKey exported during pending migration: %v", err)
	}

	afterPartial := snapshotDirDigests(t, partialDir)
	assertDigestsUnchanged(t, beforePartial, afterPartial)
}
