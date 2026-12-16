//go:build !windows

package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Two independent sign-ins may resolve to the same (manual-only) account.
// Neither a global draft nor the pool scheduler should capture the other tab.
func TestCodeLoginReturnsToEachInitiatingTerminal(t *testing.T) {
	s := testServer(t)
	home := t.TempDir()
	project, _ := filepath.EvalSymlinks(t.TempDir())
	s.ready = true
	s.preferences.Workspace = project
	if err := writePrivate(filepath.Join(s.profile, "environment.json"), map[string]string{"directory": project}); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 24)
	list := claudeAccountList{Accounts: []claudeAccount{{ID: id, Email: "existing@example.org", Source: "managed", Status: "ready", Enabled: false}}}
	if err := s.saveClaudeAccounts(list); err != nil {
		t.Fatal(err)
	}
	s.claudeAccounts.probe = func(_ context.Context, guest string) (claudeGuestSnapshot, error) {
		return claudeGuestSnapshot{LoggedIn: true, Email: "existing@example.org"}, nil
	}
	var discarded atomic.Int32
	s.claudeAccounts.discardProfile = func(context.Context, string) error {
		discarded.Add(1)
		return nil
	}
	mobileTestSSHRewrite(t, s, home, []string{"HOME=" + home, "PATH=/usr/bin:/bin"}, func(command string) string {
		if strings.Contains(command, "claude-account login") {
			return "read confirmation"
		}
		if strings.Contains(command, "exec bash -i") {
			return "exec cat"
		}
		return "echo '{}'"
	})
	t.Cleanup(func() { s.beginClose(); s.terminals.close(); s.activities.Wait() })
	var logins []*terminalSession
	for _, policy := range []string{"allow", "wait", "default"} {
		input := map[string]any{"kind": "claude", "workspace": project, "claude_account_id": "login"}
		if policy != "default" {
			input["auto_handoff"] = policy == "allow"
		}
		payload, _ := json.Marshal(input)
		w := request(s, "POST", "/api/terminals", s.origin, string(payload), true)
		if policy == "allow" {
			if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), errEnvironmentShared.Error()) || len(s.terminals.snapshot()) != 0 {
				t.Fatalf("automatic handoff opened a login: %d %s", w.Code, w.Body)
			}
			continue
		}
		var result struct{ ID, Kind, Workspace string }
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Kind != "claude-login" || result.Workspace != project {
			t.Fatalf("login admission %d %s", w.Code, w.Body)
		}
		logins = append(logins, s.terminals.get(result.ID))
	}
	if logins[0].loginGuestID == logins[1].loginGuestID || !validClaudeID(logins[0].loginGuestID) {
		t.Fatal("login drafts were shared")
	}
	for _, login := range logins {
		if err := login.enqueueInput(t.Context(), "confirmed\r"); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(10 * time.Second)
		var record *mobileRecord
		for time.Now().Before(deadline) {
			next := s.terminals.get(login.id)
			summary := next.summary()
			if next != login && summary["cli_session_id"] != "" {
				s.mobileCLI.mu.Lock()
				record, _ = s.mobileCLI.record(s.profile, summary["cli_session_id"].(string))
				s.mobileCLI.mu.Unlock()
				if record != nil {
					break
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
		if record == nil {
			t.Fatal("Code did not replace completed login", login.summary())
		}
		if record.SwitchPolicy != "wait" || record.Account.ID != id || record.Account.GuestID != id || record.Workspace != project {
			t.Fatalf("wrong startup binding or quota policy: %+v", record)
		}
	}
	if discarded.Load() != 0 {
		t.Fatal("completed logins discarded their directories")
	}
}

func TestAbandonedCodeLoginDiscardsItsUnusedProfile(t *testing.T) {
	s := testServer(t)
	home := t.TempDir()
	project, _ := filepath.EvalSymlinks(t.TempDir())
	s.ready = true
	s.preferences.Workspace = project
	if err := writePrivate(filepath.Join(s.profile, "environment.json"), map[string]string{"directory": project}); err != nil {
		t.Fatal(err)
	}
	s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) { return claudeGuestSnapshot{}, nil }
	discarded := make(chan string, 1)
	s.claudeAccounts.discardProfile = func(_ context.Context, id string) error {
		discarded <- id
		return nil
	}
	mobileTestSSHRewrite(t, s, home, []string{"HOME=" + home, "PATH=/usr/bin:/bin"}, func(command string) string {
		if strings.Contains(command, "claude-account login") {
			return "read confirmation"
		}
		return "echo '{}'"
	})
	t.Cleanup(func() { s.beginClose(); s.terminals.close(); s.activities.Wait() })
	existingID := strings.Repeat("a", 24)
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{
		{ID: existingID, Source: "managed", Email: "existing@example.org", Status: "logged-out"},
	}}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, account string
		dismiss       bool
	}{
		{"login exits", "login", false},
		{"close new tab", "login", true},
		{"close existing account login", existingID, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload, _ := json.Marshal(map[string]any{"kind": "claude", "workspace": project, "claude_account_id": tc.account})
			w := request(s, "POST", "/api/terminals", s.origin, string(payload), true)
			var result struct{ ID, Kind string }
			if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Kind != "claude-login" {
				t.Fatalf("login admission %d %s", w.Code, w.Body)
			}
			login := s.terminals.get(result.ID)
			if tc.dismiss {
				if w := request(s, "DELETE", "/api/terminals/"+result.ID, s.origin, "", true); w.Code != http.StatusOK {
					t.Fatalf("close login tab: %d %s", w.Code, w.Body)
				}
			} else if err := login.enqueueInput(t.Context(), "closed\r"); err != nil {
				t.Fatal(err)
			}
			s.activities.Wait()
			select {
			case id := <-discarded:
				if tc.account == existingID || id != login.loginGuestID {
					t.Fatalf("discarded %s for login in %s", id, login.loginGuestID)
				}
			default:
				if tc.account != existingID {
					t.Fatal("abandoned Code login kept its active directory")
				}
			}
		})
	}
}

func TestObservedLoginPreservesSiblingSession(t *testing.T) {
	s, id, project := metadataFixture(t)
	a := strings.Repeat("a", 24)
	accounts := claudeAccountList{Accounts: []claudeAccount{
		{ID: a, Email: "a@example.org", Source: "managed", Status: "ready", Enabled: true}}}
	if err := s.saveClaudeAccounts(accounts); err != nil {
		t.Fatal(err)
	}
	s.claudeAccounts.probe = func(_ context.Context, dir string) (claudeGuestSnapshot, error) {
		return claudeGuestSnapshot{LoggedIn: true, Email: "a@example.org"}, nil
	}
	first, err := s.mobileCLI.record(s.profile, id)
	if err != nil {
		t.Fatal(err)
	}
	first.Account = claudeSelection{}
	first.Connection = "22222222-2222-4222-8222-222222222222"
	first.Launcher = "claude"
	// Both unbound sessions observe the default directory. Only the initiating
	// session may claim the environment owner's first login there.
	other := *first
	other.ID = "00000000-0000-4000-8000-000000000001"
	other.Connection = "11111111-1111-4111-8111-111111111111"
	other.TerminalID = "other"
	for _, rec := range []*mobileRecord{first, &other} {
		if err := writePrivate(mobileRecordPath(s.profile, rec.ID), rec); err != nil {
			t.Fatal(err)
		}
		terminal := newTerminalSession(nil)
		terminal.id, terminal.sharedID, terminal.connectionID = rec.TerminalID, rec.ID, rec.Connection
		terminal.closed = true
		close(terminal.done)
		s.terminals.sessions[rec.TerminalID] = terminal
	}
	mobileTestSSHRewrite(t, s, project, []string{"HOME=" + project, "PATH=/usr/bin:/bin"}, func(string) string { return `echo '{"ok":true}'` })
	for _, rec := range []*mobileRecord{&other, first} {
		state := codeLoginObservation{current: codeLoginHint{Stamp: "1", Subject: accounts.Accounts[0].subject(), Owner: first.Connection}, connection: rec.Connection}
		if !s.observeCodeLogin(t.Context(), rec.snapshot(), &state) {
			t.Fatal("ignored changed identity")
		}
		got, err := s.mobileCLI.record(s.profile, rec.ID)
		if err != nil || got.Connection != rec.Connection || got.TerminalID != rec.TerminalID {
			t.Fatalf("login changed the connection: %+v %v", got, err)
		}
		tab := s.terminals.get(rec.TerminalID)
		if rec == first {
			if got.Account.ID != a || got.Account.GuestID != "default" || got.Account.Subject != state.current.Subject || tab.claudeAccountID != a {
				t.Fatal("login owner did not retain its actual directory", got.Account)
			}
		} else if got.Account != rec.Account || tab.claudeAccountID != "" || !strings.Contains(tab.summary()["login_notice"].(string), "已停止") {
			t.Fatal("sibling was rebound", got.Account)
		}
	}
}

func TestObservedLoginRejectsDifferentEnvironmentOwner(t *testing.T) {
	s, id, _ := metadataFixture(t)
	owner := claudeAccount{ID: strings.Repeat("a", 24), Email: "a@example.org", Source: "managed", Status: "ready"}
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{owner}}); err != nil {
		t.Fatal(err)
	}
	record, err := s.mobileCLI.record(s.profile, id)
	if err != nil {
		t.Fatal(err)
	}
	record.Launcher, record.Connection = "claude", "22222222-2222-4222-8222-222222222222"
	record.Account = claudeSelection{ID: owner.ID, GuestID: owner.ID, Subject: owner.subject()}
	if err := writePrivate(mobileRecordPath(s.profile, id), record); err != nil {
		t.Fatal(err)
	}
	tab := s.terminals.get(record.TerminalID)
	tab.closed, tab.connectionID, tab.claudeAccountID = false, record.Connection, owner.ID
	sibling := newTerminalSession(nil)
	sibling.kind, sibling.id, sibling.claudeAccountID = "claude", "other", owner.ID
	sibling.sharedID, sibling.connectionID = "00000000-0000-4000-8000-000000000001", "11111111-1111-4111-8111-111111111111"
	close(sibling.done)
	s.terminals.sessions[sibling.id] = sibling
	other := claudeGuestSnapshot{LoggedIn: true, Email: "b@example.org"}
	hint := codeLoginHint{Stamp: "2", Subject: other.subject(), Owner: record.Connection}
	state := codeLoginObservation{current: hint, connection: record.Connection}
	// A hint alone or a failed status probe is not a confirmed mismatch.
	s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) {
		return claudeGuestSnapshot{}, context.DeadlineExceeded
	}
	if !s.observeCodeLogin(t.Context(), record.snapshot(), &state) || tab.closed || tab.loginNotice != "" || state.stamp == hint.Stamp {
		t.Fatal("a transient probe failure closed the terminal or accepted the hint")
	}
	state.nextTry = time.Time{}
	var probed string
	s.claudeAccounts.probe = func(_ context.Context, guest string) (claudeGuestSnapshot, error) {
		probed = guest
		return other, nil
	}
	if !s.observeCodeLogin(t.Context(), record.snapshot(), &state) || probed != owner.ID || state.stamp == hint.Stamp {
		t.Fatal("cross-owner login was ignored or accepted")
	}
	if !tab.closed || !tab.dismissed || !strings.Contains(tab.loginNotice, "已停止") || !strings.Contains(tab.loginNotice, "独立账号环境") {
		t.Fatalf("wrong-owner terminal was not stopped with an isolation notice: %v", tab.summary())
	}
	if err := tab.enqueueInput(t.Context(), "hello"); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("wrong-owner terminal still accepted input: %v", err)
	}
	if sibling.closed || sibling.loginNotice != "" || sibling.enqueueInput(t.Context(), "hello") != nil {
		t.Fatal("a different terminal was stopped by the owner's probe")
	}
	got, err := s.mobileCLI.record(s.profile, id)
	if err != nil || got.Account != record.Account || tab.claudeAccountID != owner.ID {
		t.Fatalf("cross-owner login changed session binding: %+v %v", got, err)
	}
	list, err := s.loadClaudeAccounts()
	if err != nil || len(list.Accounts) != 1 || list.Accounts[0].ID != owner.ID || list.Accounts[0].subject() != owner.subject() {
		t.Fatalf("cross-owner login changed the environment owner: %+v %v", list, err)
	}
	// The foreign login replaced the owner's credentials: the owner must no
	// longer be reported ready or take part in allocation.
	if list.Accounts[0].Status != "changed" {
		t.Fatalf("owner still %q after a foreign login in its environment", list.Accounts[0].Status)
	}
}

func TestUnboundCodeLoginNeedsItsOwnRequestWhenSharingProfile(t *testing.T) {
	var manager terminalManager
	first, second := newTerminalSession(nil), newTerminalSession(nil)
	first.kind, second.kind = "claude", "claude"
	manager.sessions = map[string]*terminalSession{"first": first}
	if !manager.ownsLoginRequest(first, "default", true) {
		t.Fatal("a single unbound terminal should detect its initial login")
	}
	manager.sessions["second"] = second
	if manager.ownsLoginRequest(first, "default", true) {
		t.Fatal("ambiguous initial login claimed by a terminal")
	}
	second.loginRequested = time.Now()
	if manager.ownsLoginRequest(first, "default", true) || !manager.ownsLoginRequest(second, "default", true) {
		t.Fatal("new login attributed to the wrong terminal")
	}
}

func TestObservedLoginDoesNotActOnAReassignedTerminal(t *testing.T) {
	for _, source := range []string{"sibling", "owner", "foreign owner", "reconnected"} {
		t.Run(source, func(t *testing.T) {
			s, id, _ := metadataFixture(t)
			a := strings.Repeat("a", 24)
			if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{
				{ID: a, Email: "a@example.org", Source: "managed", Status: "ready"},
			}}); err != nil {
				t.Fatal(err)
			}
			record, err := s.mobileCLI.record(s.profile, id)
			if err != nil {
				t.Fatal(err)
			}
			record.Launcher, record.Connection = "claude", "22222222-2222-4222-8222-222222222222"
			// The terminal has selected the only account but has yet to verify it.
			record.Account = claudeSelection{ID: a, GuestID: a}
			if err := writePrivate(mobileRecordPath(s.profile, id), record); err != nil {
				t.Fatal(err)
			}
			tab := s.terminals.get(record.TerminalID)
			tab.closed, tab.connectionID, tab.claudeAccountID = false, record.Connection, a
			email := "a@example.org"
			if source == "foreign owner" || source == "reconnected" {
				email = "b@example.org"
			}
			// Discovery can assign the PTY to another session or reconnect
			// the original record while auth status is in flight.
			wantSession := "11111111-1111-4111-8111-111111111111"
			if source == "reconnected" {
				wantSession = id
			}
			s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) {
				if source == "reconnected" {
					next := *record
					next.Connection = "33333333-3333-4333-8333-333333333333"
					if err := writePrivate(mobileRecordPath(s.profile, id), &next); err != nil {
						t.Fatal(err)
					}
				} else {
					tab.mu.Lock()
					tab.sharedID = wantSession
					tab.mu.Unlock()
				}
				return claudeGuestSnapshot{LoggedIn: true, Email: email}, nil
			}
			hint := codeLoginHint{Stamp: "2", Subject: claudeIdentityHash(email, ""), Owner: "sibling"}
			if source != "sibling" {
				hint.Owner = record.Connection
			}
			state := codeLoginObservation{current: hint, connection: record.Connection}
			s.observeCodeLogin(t.Context(), record.snapshot(), &state)
			got, err := s.mobileCLI.record(s.profile, id)
			if err != nil {
				t.Fatal(err)
			}
			if source == "reconnected" && got.Connection != "33333333-3333-4333-8333-333333333333" {
				t.Fatal("stale probe replaced the new connection")
			}
			if got.Account != record.Account || tab.sharedID != wantSession || tab.loginNotice != "" || tab.claudeAccountID != a {
				t.Fatalf("stale login changed history or terminal: account=%+v terminal=%v", got.Account, tab.summary())
			}
			if err := tab.enqueueInput(t.Context(), "hello"); err != nil {
				t.Fatalf("the new session cannot accept input: %v", err)
			}
		})
	}
}

func TestObservedLoginTimeoutAndReassignmentDuringAcceptHint(t *testing.T) {
	for _, tc := range []struct {
		name         string
		timeout      bool
		networkError bool
		reassign     bool
		wantClose    bool
	}{
		{name: "lost confirmation is retried", networkError: true},
		{name: "timeout does not close terminal", timeout: true, wantClose: false},
		{name: "reassigned terminal not closed on hint refusal", reassign: true, wantClose: false},
		{name: "matching terminal closed on explicit hint refusal", wantClose: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, id, _ := metadataFixture(t)
			a := strings.Repeat("a", 24)
			if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{
				{ID: a, Email: "a@example.org", Source: "managed", Status: "ready", Enabled: true},
			}}); err != nil {
				t.Fatal(err)
			}
			s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) {
				return claudeGuestSnapshot{LoggedIn: true, Email: "a@example.org"}, nil
			}
			record, err := s.mobileCLI.record(s.profile, id)
			if err != nil {
				t.Fatal(err)
			}
			record.Launcher, record.Connection = "claude", "22222222-2222-4222-8222-222222222222"
			record.Account = claudeSelection{}
			if err := writePrivate(mobileRecordPath(s.profile, id), record); err != nil {
				t.Fatal(err)
			}
			tab := s.terminals.get(record.TerminalID)
			tab.closed, tab.connectionID, tab.claudeAccountID = false, record.Connection, ""
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			called := 0
			accept := func(context.Context, *mobileRecord, string) (bool, error) {
				called++
				if tc.timeout {
					cancel()
					return false, context.Canceled
				}
				if tc.networkError {
					if called == 1 {
						return false, errors.New("connection lost")
					}
					return true, nil
				}
				if tc.reassign {
					tab.mu.Lock()
					tab.connectionID = "33333333-3333-4333-8333-333333333333"
					tab.sharedID = "11111111-1111-4111-8111-111111111111"
					tab.mu.Unlock()
				}
				return false, nil
			}
			hint := codeLoginHint{Stamp: "9", Subject: claudeIdentityHash("a@example.org", ""), Owner: record.Connection}
			state := codeLoginObservation{current: hint, connection: record.Connection}
			s.observeCodeLoginWithConfirmation(ctx, record.snapshot(), &state, accept)
			if called != 1 {
				t.Fatal("confirmation callback was not invoked exactly once")
			}
			if tab.closed != tc.wantClose {
				t.Fatalf("closed=%v want %v (notice=%q)", tab.closed, tc.wantClose, tab.loginNotice)
			}
			if (tc.timeout || tc.networkError) && state.stamp == hint.Stamp {
				t.Fatal("timeout advanced login observation stamp")
			}
			if tc.networkError {
				state.nextTry = time.Time{}
				s.observeCodeLoginWithConfirmation(ctx, record.snapshot(), &state, accept)
				if called != 2 || state.stamp != hint.Stamp || tab.closed {
					t.Fatal("lost confirmation not retried or terminal closed")
				}
			}
			if !tc.wantClose && tab.loginNotice != "" {
				t.Fatalf("reassigned terminal received stale login notice: %q", tab.loginNotice)
			}
		})
	}
}

// Issue #7: an identity check that started before a reconnect or a newer
// verification must not overwrite what the newer check confirmed. A genuine
// foreign login, with no newer confirmation, must still stop the session and
// take the owner out of allocation.
func TestStaleLoginCheckDoesNotOverwriteNewerConfirmation(t *testing.T) {
	alice := claudeGuestSnapshot{LoggedIn: true, Email: "alice-test@example.org"}
	bob := claudeGuestSnapshot{LoggedIn: true, Email: "bob-test@example.org"}
	for _, tc := range []struct {
		name string
		// What happens while the old check waits for auth status.
		reconnect, confirm bool
		// The newer check reads this identity (nil: no newer check).
		newer                    *claudeGuestSnapshot
		wantStopped, wantChanged bool
	}{
		{name: "reconnect then newer check confirms owner", reconnect: true, confirm: true, newer: &alice},
		{name: "same terminal newer check confirms owner", confirm: true, newer: &alice},
		{name: "control: real foreign login, no newer check", wantStopped: true, wantChanged: true},
		{name: "control: newer check also sees foreign login", confirm: true, newer: &bob, wantStopped: true, wantChanged: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, id, _ := metadataFixture(t)
			owner := claudeAccount{ID: strings.Repeat("a", 24), Email: alice.Email, Source: "managed", Status: "ready"}
			if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{owner}}); err != nil {
				t.Fatal(err)
			}
			record, err := s.mobileCLI.record(s.profile, id)
			if err != nil {
				t.Fatal(err)
			}
			record.Launcher, record.Connection = "claude", "22222222-2222-4222-8222-222222222222"
			record.Account = claudeSelection{ID: owner.ID, GuestID: owner.ID, Subject: owner.subject()}
			if err := writePrivate(mobileRecordPath(s.profile, id), record); err != nil {
				t.Fatal(err)
			}
			tab := s.terminals.get(record.TerminalID)
			tab.closed, tab.connectionID, tab.claudeAccountID = false, record.Connection, owner.ID
			const newConnection = "33333333-3333-4333-8333-333333333333"
			calls := 0
			s.claudeAccounts.probe = func(ctx context.Context, guest string) (claudeGuestSnapshot, error) {
				calls++
				if calls > 1 {
					// The newer check, started after the old one.
					return *tc.newer, nil
				}
				if tc.reconnect {
					next := *record
					next.Connection = newConnection
					if err := writePrivate(mobileRecordPath(s.profile, id), &next); err != nil {
						t.Fatal(err)
					}
					tab.mu.Lock()
					tab.connectionID = newConnection
					tab.mu.Unlock()
				}
				if tc.confirm {
					// The newer check reaches its answer first.
					_, _ = s.verifiedCodeAccount(ctx, guest, owner.ID)
				}
				// The old check returns a foreign identity last.
				return bob, nil
			}
			hint := codeLoginHint{Stamp: "2", Subject: bob.subject(), Owner: record.Connection}
			state := codeLoginObservation{current: hint, connection: record.Connection}
			s.observeCodeLogin(t.Context(), record.snapshot(), &state)

			list, err := s.loadClaudeAccounts()
			if err != nil || len(list.Accounts) != 1 || list.Accounts[0].ID != owner.ID || list.Accounts[0].Email != alice.Email {
				t.Fatalf("account list changed: %+v %v", list, err)
			}
			if changed := list.Accounts[0].Status == "changed"; changed != tc.wantChanged {
				t.Fatalf("owner status %q, want changed=%v", list.Accounts[0].Status, tc.wantChanged)
			}
			got, err := s.mobileCLI.record(s.profile, id)
			if err != nil || got.Account != record.Account {
				t.Fatalf("session binding changed: %+v %v", got, err)
			}
			if tc.reconnect && got.Connection != newConnection {
				t.Fatal("stale check replaced the new connection")
			}
			if tab.claudeAccountID != owner.ID {
				t.Fatalf("terminal task ownership changed: %q", tab.claudeAccountID)
			}
			if tab.closed != tc.wantStopped {
				t.Fatalf("terminal closed=%v want %v (notice=%q)", tab.closed, tc.wantStopped, tab.loginNotice)
			}
			if tc.wantStopped {
				if !strings.Contains(tab.loginNotice, "已停止") {
					t.Fatalf("real conflict was not reported: %q", tab.loginNotice)
				}
				if err := tab.enqueueInput(t.Context(), "hello"); !errors.Is(err, os.ErrClosed) {
					t.Fatalf("wrong-owner terminal still accepted input: %v", err)
				}
				return
			}
			if tab.loginNotice != "" {
				t.Fatalf("stale conflict notice: %q", tab.loginNotice)
			}
			if err := tab.enqueueInput(t.Context(), "hello"); err != nil {
				t.Fatalf("confirmed session cannot accept input: %v", err)
			}
		})
	}
}

// Issue #7 control group: only a reading that positively verified the owner
// in its own environment makes a pending conflict stale. A failed usage
// refresh, a reading of another login directory, or a confirmation of some
// other account must not keep a foreign login running in this environment.
func TestStaleLoginCheckRequiresVerifiedOwnerReading(t *testing.T) {
	alice := claudeGuestSnapshot{LoggedIn: true, Email: "alice-test@example.org"}
	bob := claudeGuestSnapshot{LoggedIn: true, Email: "bob-test@example.org"}
	const otherGuest = "cccccccccccccccccccccccc"
	for _, tc := range []struct {
		name    string
		unbound bool
		// Runs while the old auth status check waits for its answer.
		during func(t *testing.T, ctx context.Context, s *Server, owner claudeAccount)
	}{
		{name: "usage refresh of the owner fails", during: func(t *testing.T, ctx context.Context, s *Server, owner claudeAccount) {
			s.claudeAccounts.usageProbe = func(context.Context, string, string) (claudeGuestSnapshot, error) {
				return claudeGuestSnapshot{}, errors.New("simulated usage failure")
			}
			if err := s.checkClaudeUsage(ctx, claudeUsageTarget{owner.ID, owner.guestID(), owner.subject()}, false); err != nil {
				t.Fatal(err)
			}
			list, _ := s.loadClaudeAccounts()
			if list.Accounts[0].UsageStatus != "error" {
				t.Fatalf("usage failure was not recorded: %+v", list.Accounts[0])
			}
		}},
		{name: "account refresh read another login directory", during: func(t *testing.T, ctx context.Context, s *Server, owner claudeAccount) {
			// A refresh scheduled from an older list snapshot reads a
			// directory that is not the owner's environment.
			call := s.claudeAccounts.claim(owner.ID)
			s.runClaudeRefresh(ctx, owner.ID, otherGuest, call, false)
			if call.err != nil {
				t.Fatal(call.err)
			}
		}},
		{name: "unbound session, another account confirmed", unbound: true, during: func(t *testing.T, ctx context.Context, s *Server, owner claudeAccount) {
			if _, err := s.verifiedCodeAccount(ctx, owner.guestID(), owner.ID); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, id, _ := metadataFixture(t)
			s.ready = true
			owner := claudeAccount{ID: strings.Repeat("a", 24), Email: alice.Email, Source: "managed", Status: "ready"}
			if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{owner}}); err != nil {
				t.Fatal(err)
			}
			record, err := s.mobileCLI.record(s.profile, id)
			if err != nil {
				t.Fatal(err)
			}
			record.Launcher, record.Connection = "claude", "22222222-2222-4222-8222-222222222222"
			if !tc.unbound {
				record.Account = claudeSelection{ID: owner.ID, GuestID: owner.ID, Subject: owner.subject()}
			}
			if err := writePrivate(mobileRecordPath(s.profile, id), record); err != nil {
				t.Fatal(err)
			}
			tab := s.terminals.get(record.TerminalID)
			tab.closed, tab.connectionID, tab.claudeAccountID = false, record.Connection, record.Account.ID
			sessionGuest := record.Account.GuestID
			if sessionGuest == "" {
				sessionGuest = "default"
			}
			calls := 0
			s.claudeAccounts.probe = func(ctx context.Context, guest string) (claudeGuestSnapshot, error) {
				if guest != sessionGuest {
					// Another environment's directory, or the owner's own
					// one for an unbound session: it holds alice-test.
					return alice, nil
				}
				calls++
				if calls > 1 {
					t.Fatal("unexpected second check of the session environment")
				}
				tc.during(t, ctx, s, owner)
				// The real foreign login answers the old check.
				return bob, nil
			}
			hint := codeLoginHint{Stamp: "2", Subject: bob.subject(), Owner: record.Connection}
			state := codeLoginObservation{current: hint, connection: record.Connection}
			s.observeCodeLogin(t.Context(), record.snapshot(), &state)

			list, err := s.loadClaudeAccounts()
			if err != nil || len(list.Accounts) != 1 || list.Accounts[0].ID != owner.ID || list.Accounts[0].Email != alice.Email {
				t.Fatalf("account list changed: %+v %v", list, err)
			}
			if !tc.unbound && list.Accounts[0].Status != "changed" {
				t.Fatalf("owner status %q after a real foreign login", list.Accounts[0].Status)
			}
			got, err := s.mobileCLI.record(s.profile, id)
			if err != nil || got.Account != record.Account {
				t.Fatalf("session binding changed: %+v %v", got, err)
			}
			if !tab.closed {
				t.Fatalf("wrong-owner session kept running (notice=%q)", tab.loginNotice)
			}
			if !strings.Contains(tab.loginNotice, "已停止") {
				t.Fatalf("real conflict was not reported: %q", tab.loginNotice)
			}
			if err := tab.enqueueInput(t.Context(), "hello"); !errors.Is(err, os.ErrClosed) {
				t.Fatalf("wrong-owner terminal still accepted input: %v", err)
			}
		})
	}
}

// The other side of the control group: a usage refresh or an account refresh
// that read the owner's own directory and returned its identity is a newer
// confirmation, so the old check's late conflict changes nothing.
func TestStaleLoginCheckHonoursOwnerReadings(t *testing.T) {
	alice := claudeGuestSnapshot{LoggedIn: true, Email: "alice-test@example.org"}
	bob := claudeGuestSnapshot{LoggedIn: true, Email: "bob-test@example.org"}
	for _, tc := range []struct {
		name   string
		during func(t *testing.T, ctx context.Context, s *Server, owner claudeAccount)
	}{
		{name: "usage refresh reads the owner", during: func(t *testing.T, ctx context.Context, s *Server, owner claudeAccount) {
			s.claudeAccounts.usageProbe = func(context.Context, string, string) (claudeGuestSnapshot, error) {
				r := alice
				r.UsageStatus = "unavailable"
				return r, nil
			}
			if err := s.checkClaudeUsage(ctx, claudeUsageTarget{owner.ID, owner.guestID(), owner.subject()}, false); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "account refresh reads the owner's directory", during: func(t *testing.T, ctx context.Context, s *Server, owner claudeAccount) {
			call := s.claudeAccounts.claim(owner.ID)
			s.runClaudeRefresh(ctx, owner.ID, owner.guestID(), call, false)
			if call.err != nil {
				t.Fatal(call.err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, id, _ := metadataFixture(t)
			s.ready = true
			owner := claudeAccount{ID: strings.Repeat("a", 24), Email: alice.Email, Source: "managed", Status: "ready"}
			if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{owner}}); err != nil {
				t.Fatal(err)
			}
			record, err := s.mobileCLI.record(s.profile, id)
			if err != nil {
				t.Fatal(err)
			}
			record.Launcher, record.Connection = "claude", "22222222-2222-4222-8222-222222222222"
			record.Account = claudeSelection{ID: owner.ID, GuestID: owner.ID, Subject: owner.subject()}
			if err := writePrivate(mobileRecordPath(s.profile, id), record); err != nil {
				t.Fatal(err)
			}
			tab := s.terminals.get(record.TerminalID)
			tab.closed, tab.connectionID, tab.claudeAccountID = false, record.Connection, owner.ID
			old := true
			s.claudeAccounts.probe = func(ctx context.Context, guest string) (claudeGuestSnapshot, error) {
				if !old {
					// The newer reading of the owner's directory.
					return alice, nil
				}
				old = false
				tc.during(t, ctx, s, owner)
				return bob, nil
			}
			hint := codeLoginHint{Stamp: "2", Subject: bob.subject(), Owner: record.Connection}
			state := codeLoginObservation{current: hint, connection: record.Connection}
			s.observeCodeLogin(t.Context(), record.snapshot(), &state)

			list, err := s.loadClaudeAccounts()
			if err != nil || len(list.Accounts) != 1 || list.Accounts[0].Status != "ready" {
				t.Fatalf("stale conflict overwrote the confirmation: %+v %v", list, err)
			}
			if tab.closed || tab.loginNotice != "" {
				t.Fatalf("confirmed session stopped: closed=%v notice=%q", tab.closed, tab.loginNotice)
			}
			if err := tab.enqueueInput(t.Context(), "hello"); err != nil {
				t.Fatalf("confirmed session cannot accept input: %v", err)
			}
		})
	}
}

// Issue #7 control group: confirmations are ordered by when their reading
// started, not by when they were recorded. A reading of the owner that
// started before the old auth status check, and only finished while that
// check waited, read the environment before the foreign login may have
// landed. It is not newer evidence, so the real conflict must still stop the
// session at once and take the owner out of allocation.
func TestStaleLoginCheckIgnoresReadingStartedBeforeCheck(t *testing.T) {
	alice := claudeGuestSnapshot{LoggedIn: true, Email: "alice-test@example.org"}
	bob := claudeGuestSnapshot{LoggedIn: true, Email: "bob-test@example.org"}
	for _, tc := range []struct {
		name string
		// usage: the earlier read is a usage refresh (usageProbe); otherwise
		// it reads through the shared CLI probe.
		usage bool
		// Starts the earlier read; it blocks inside its probe.
		start func(ctx context.Context, s *Server, owner claudeAccount) error
	}{
		{name: "usage refresh started before the check", usage: true, start: func(ctx context.Context, s *Server, owner claudeAccount) error {
			return s.checkClaudeUsage(ctx, claudeUsageTarget{owner.ID, owner.guestID(), owner.subject()}, false)
		}},
		{name: "account refresh started before the check", start: func(ctx context.Context, s *Server, owner claudeAccount) error {
			call := s.claudeAccounts.claim(owner.ID)
			s.runClaudeRefresh(ctx, owner.ID, owner.guestID(), call, false)
			return call.err
		}},
		{name: "identity verification started before the check", start: func(ctx context.Context, s *Server, owner claudeAccount) error {
			_, err := s.verifiedCodeAccount(ctx, owner.guestID(), owner.ID)
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, id, _ := metadataFixture(t)
			s.ready = true
			owner := claudeAccount{ID: strings.Repeat("a", 24), Email: alice.Email, Source: "managed", Status: "ready"}
			if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{owner}}); err != nil {
				t.Fatal(err)
			}
			record, err := s.mobileCLI.record(s.profile, id)
			if err != nil {
				t.Fatal(err)
			}
			record.Launcher, record.Connection = "claude", "22222222-2222-4222-8222-222222222222"
			record.Account = claudeSelection{ID: owner.ID, GuestID: owner.ID, Subject: owner.subject()}
			if err := writePrivate(mobileRecordPath(s.profile, id), record); err != nil {
				t.Fatal(err)
			}
			tab := s.terminals.get(record.TerminalID)
			tab.closed, tab.connectionID, tab.claudeAccountID = false, record.Connection, owner.ID

			started, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
			// The earlier read sees alice-test, then waits.
			earlier := func(ctx context.Context) (claudeGuestSnapshot, error) {
				close(started)
				select {
				case <-release:
				case <-ctx.Done():
					return claudeGuestSnapshot{}, ctx.Err()
				}
				r := alice
				r.UsageStatus = "unavailable"
				return r, nil
			}
			var calls atomic.Int32
			if tc.usage {
				s.claudeAccounts.usageProbe = func(ctx context.Context, _, _ string) (claudeGuestSnapshot, error) {
					return earlier(ctx)
				}
			}
			s.claudeAccounts.probe = func(ctx context.Context, guest string) (claudeGuestSnapshot, error) {
				n := calls.Add(1)
				if !tc.usage && n == 1 {
					return earlier(ctx)
				}
				if n > 2 || tc.usage && n > 1 {
					t.Error("unexpected extra check of the session environment")
					return bob, nil
				}
				// The old auth status check: while it waits, the earlier
				// read finishes and records alice-test as ready.
				close(release)
				if err := <-done; err != nil {
					t.Errorf("earlier read failed: %v", err)
				}
				// The real foreign login answers the check.
				return bob, nil
			}
			go func() { done <- tc.start(t.Context(), s, owner) }()
			<-started

			hint := codeLoginHint{Stamp: "2", Subject: bob.subject(), Owner: record.Connection}
			state := codeLoginObservation{current: hint, connection: record.Connection}
			s.observeCodeLogin(t.Context(), record.snapshot(), &state)

			list, err := s.loadClaudeAccounts()
			if err != nil || len(list.Accounts) != 1 || list.Accounts[0].ID != owner.ID || list.Accounts[0].Email != alice.Email {
				t.Fatalf("account list changed: %+v %v", list, err)
			}
			if list.Accounts[0].Status != "changed" {
				t.Fatalf("owner status %q after a real foreign login", list.Accounts[0].Status)
			}
			if !tab.closed {
				t.Fatalf("wrong-owner session kept running (notice=%q)", tab.loginNotice)
			}
			if !strings.Contains(tab.loginNotice, "已停止") {
				t.Fatalf("real conflict was not reported: %q", tab.loginNotice)
			}
			if err := tab.enqueueInput(t.Context(), "hello"); !errors.Is(err, os.ErrClosed) {
				t.Fatalf("wrong-owner terminal still accepted input: %v", err)
			}
		})
	}
}

// A conflict suppressed by a newer confirmation leaves the hint pending. The
// environment is read again on the next monitor tick, not a minute later, so
// a foreign login that is still there is stopped at once.
func TestSuppressedLoginConflictIsCheckedAgainAtOnce(t *testing.T) {
	alice := claudeGuestSnapshot{LoggedIn: true, Email: "alice-test@example.org"}
	bob := claudeGuestSnapshot{LoggedIn: true, Email: "bob-test@example.org"}
	s, id, _ := metadataFixture(t)
	s.ready = true
	owner := claudeAccount{ID: strings.Repeat("a", 24), Email: alice.Email, Source: "managed", Status: "ready"}
	if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{owner}}); err != nil {
		t.Fatal(err)
	}
	record, err := s.mobileCLI.record(s.profile, id)
	if err != nil {
		t.Fatal(err)
	}
	record.Launcher, record.Connection = "claude", "22222222-2222-4222-8222-222222222222"
	record.Account = claudeSelection{ID: owner.ID, GuestID: owner.ID, Subject: owner.subject()}
	if err := writePrivate(mobileRecordPath(s.profile, id), record); err != nil {
		t.Fatal(err)
	}
	tab := s.terminals.get(record.TerminalID)
	tab.closed, tab.connectionID, tab.claudeAccountID = false, record.Connection, owner.ID
	s.claudeAccounts.usageProbe = func(context.Context, string, string) (claudeGuestSnapshot, error) {
		r := alice
		r.UsageStatus = "unavailable"
		return r, nil
	}
	first := true
	s.claudeAccounts.probe = func(ctx context.Context, guest string) (claudeGuestSnapshot, error) {
		if first {
			first = false
			// A usage refresh started inside the window confirms the owner.
			if err := s.checkClaudeUsage(ctx, claudeUsageTarget{owner.ID, owner.guestID(), owner.subject()}, false); err != nil {
				t.Error(err)
			}
		}
		return bob, nil
	}
	hint := codeLoginHint{Stamp: "2", Subject: bob.subject(), Owner: record.Connection}
	state := codeLoginObservation{current: hint, connection: record.Connection}
	s.observeCodeLogin(t.Context(), record.snapshot(), &state)
	if tab.closed {
		t.Fatalf("confirmed session stopped by a stale conflict: %q", tab.loginNotice)
	}
	// The next tick: bob-test is still logged in and nothing confirms alice.
	s.observeCodeLogin(t.Context(), record.snapshot(), &state)
	list, err := s.loadClaudeAccounts()
	if err != nil || list.Accounts[0].Status != "changed" {
		t.Fatalf("owner not taken out of allocation: %+v %v", list, err)
	}
	if !tab.closed || !strings.Contains(tab.loginNotice, "已停止") {
		t.Fatalf("foreign login kept running after the suppressed check: closed=%v notice=%q", tab.closed, tab.loginNotice)
	}
}
