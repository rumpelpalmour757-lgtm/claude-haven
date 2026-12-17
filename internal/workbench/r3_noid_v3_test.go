package workbench

// R3-7-NOID, third round: regressions found in review of 839e5d8 and the
// one-account-per-environment entries (R3-ONEENV-CCS, -LOCKOUT, -DESK,
// -MSG) that are reachable without a guest. Only fictitious identities and
// temporary directories are used; nothing signs in and no VM runs.

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Every refusal in a pinned environment says why, and how the pin is
// released: deleting the account does not release it, other accounts use an
// environment of their own (「独立账号环境」).
func noidV3SaysHowPinIsReleased(t *testing.T, label, msg string) {
	t.Helper()
	if !strings.Contains(msg, "独立账号环境") || !strings.Contains(msg, "删除账号不会解除") {
		t.Errorf("%s: the refusal does not say how the environment's pin is released: %q", label, msg)
	}
}

// A check that did not start the login (another terminal's login) read a
// foreign identity, and returns only after the session it read for has
// moved on: the conversation reconnected and the owner logged in again.
// That outdated reading must not withdraw the owner (cross-module seeds
// 20261809, 20261941, 20262334, 20262590; clean on 7d2526c, stale-result on
// 839e5d8).
func TestNoidV3OutdatedForeignReadingKeepsOwner(t *testing.T) {
	for _, kind := range r3Kinds {
		t.Run(kind+"/reconnect", func(t *testing.T) {
			f := newR3Fixture(t, kind, true)
			ctx := t.Context()
			state := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOther), connection: r3ConnOld}
			h, done := f.startHeld(ctx, &state, r3Intruder)
			f.probe.setTruth(r3Owner)
			f.reconnect(r3ConnNew)
			f.finish(h, done)
			if status := f.ownerStatus(); status != "ready" {
				t.Errorf("an outdated reading of another terminal's login withdrew the owner: status %q", status)
			}
		})
		t.Run(kind+"/conversation moved to another terminal", func(t *testing.T) {
			f := newR3Fixture(t, kind, true)
			ctx := t.Context()
			state := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOther), connection: r3ConnOld}
			h, done := f.startHeld(ctx, &state, r3Intruder)
			f.probe.setTruth(r3Owner)
			next := f.switchTerminal(r3ConnNew)
			f.finish(h, done)
			if status := f.ownerStatus(); status != "ready" {
				t.Errorf("an outdated reading of another terminal's login withdrew the owner: status %q", status)
			}
			r3ExpectLive(t, "conversation's new terminal", next, r3ConnNew, f.owner.ID)
		})
	}
}

// Control: the same reading for the session as it is now still stops it and
// withdraws the owner (the foreign login is really there).
func TestNoidV3CurrentForeignReadingWithdrawsOwner(t *testing.T) {
	for _, kind := range r3Kinds {
		t.Run(kind, func(t *testing.T) {
			f := newR3Fixture(t, kind, true)
			f.probe.setTruth(r3Intruder)
			state := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOther), connection: r3ConnOld}
			f.tick(t.Context(), &state)
			if !f.tabClosed(f.tab) {
				t.Error("the session running on another identity's login was not stopped")
			}
			if status := f.ownerStatus(); status == "ready" {
				t.Error("the owner is still reported ready while its login directory holds another identity")
			}
		})
	}
}

// A session bound to the owner but running in another login directory than
// the owner's own: a foreign login there stops the session, but says nothing
// about the owner's own directory, so it does not withdraw the owner (the
// asymmetry 4f1c7be fixed for confirmations, here for conflicts).
func TestNoidV3ForeignReadingOfAnotherDirectoryKeepsOwner(t *testing.T) {
	f := newR3Fixture(t, "main", true)
	if f.owner.guestID() == "default" {
		t.Fatal("fixture: the main owner must use its own login directory")
	}
	record := f.record()
	record.Account.GuestID = "default"
	f.writeRecord(record)
	f.probe.setTruth(r3Intruder)
	state := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOther), connection: r3ConnOld}
	f.tick(t.Context(), &state)
	if !f.tabClosed(f.tab) {
		t.Error("the session running on another identity's login was not stopped")
	}
	if status := f.ownerStatus(); status != "ready" {
		t.Errorf("a foreign login in another directory withdrew the owner: status %q", status)
	}
}

// The four seeds of Duet's cross-module property test that the branch made
// fail (clean on 7d2526c).
func TestNoidV3CrossModuleRegressionSeeds(t *testing.T) {
	for _, seed := range []int64{20261809, 20261941, 20262334, 20262590} {
		t.Run(strconv.FormatInt(seed, 10), func(t *testing.T) {
			w := newXWorld(t, seed)
			w.run(40)
			for _, f := range w.findings {
				if f.Class != xNote {
					t.Errorf("seed %d step %d env %s [%s] %s\n%s", seed, f.Step, f.Env, f.Class, f.Detail, strings.Join(w.trace, "\n"))
				}
			}
		})
	}
}

// R3-ONEENV-CCS: in a pinned environment CCS (its own provider profiles,
// which nothing compares with the pin) does not start; it says why. A
// profile that is not pinned keeps CCS.
func TestNoidV3CCSFollowsThePin(t *testing.T) {
	t.Run("pinned", func(t *testing.T) {
		home := noidHome(t)
		s, _, _ := noidEnvironment(t, home, "b", noidOwnerB)
		sel, err := s.selectTerminalClaudeAccount("ccs work", "", false, "")
		if err == nil {
			t.Fatalf("a CCS launch in a pinned environment was admitted without any identity: %+v", sel)
		}
		if !strings.Contains(err.Error(), "CCS") {
			t.Errorf("the refusal does not name CCS: %q", err)
		}
		// The owner's card exists: the pin hint without the deletion text
		// (coordinator ruling 13.2).
		noidV7PinHint(t, "CCS", err.Error(), false)
	})
	t.Run("unpinned", func(t *testing.T) {
		noidHome(t)
		s := testServer(t)
		sel, err := s.selectTerminalClaudeAccount("ccs work", "", false, "")
		if err != nil || sel != (claudeSelection{}) {
			t.Fatalf("CCS in an unpinned profile: %+v %v", sel, err)
		}
	})
}

// Host `cage` CLI: the default choice is held to the pin after the owner
// was deleted (passes since b68abef), and only help/version and auth (the way
// back to the owner's login) skip the pinned-identity rule; maintenance
// commands that run the CLI do not.
func TestNoidV3HostCLIFollowsThePin(t *testing.T) {
	home := noidHome(t)
	s, account, probe := noidEnvironment(t, home, "b", noidOwnerB)
	if _, err := s.deleteClaudeAccount(t.Context(), account.ID); err != nil {
		t.Fatal(err)
	}
	probe.set(noidOwnerA, false)
	if sel, err := s.cliDefaultAccount(t.Context(), ""); err == nil {
		t.Errorf("host CLI default choice with another identity logged in: %+v", sel)
	} else {
		noidV3SaysHowPinIsReleased(t, "host CLI", err.Error())
	}
	probe.set(noidOwnerB, false)
	if sel, err := s.cliDefaultAccount(t.Context(), ""); err != nil || sel.Subject != noidOwnerB.subject() {
		t.Errorf("host CLI default choice with the owner logged in: %+v %v", sel, err)
	}
	for _, args := range [][]string{{"doctor"}, {"install"}, {"update"}, {"upgrade"}, {"-p", "hi"}} {
		if cliIdentityFree(args) {
			t.Errorf("%q runs the CLI but skips the pinned-identity rule", args)
		}
	}
	for _, args := range [][]string{{"--version"}, {"--help"}, {"auth", "login"}, {"auth", "status"}} {
		if !cliIdentityFree(args) {
			t.Errorf("%q must stay available as the way back to the owner's login", args)
		}
	}
}

// R3-ONEENV-MSG: refusals state the real reason.
func TestNoidV3RefusalsStateTheReason(t *testing.T) {
	t.Run("new task while another identity holds the login", func(t *testing.T) {
		home := noidHome(t)
		s, _, probe := noidEnvironment(t, home, "b", noidOwnerB)
		probe.set(noidOwnerA, false)
		_, _, _ = s.inspectClaudeDefault(t.Context(), true)
		sel, err := s.selectClaudeAccount("auto", false, "")
		if err == nil {
			t.Fatalf("new task started with another identity logged in: %+v", sel)
		}
		if errors.Is(err, errNoClaudeAllocation) || !errors.Is(err, errEnvironmentOwnerLogin) {
			t.Errorf("the refusal does not say that another identity holds this environment's login: %q", err)
		}
		// The owner's card exists: the pin hint without the deletion text
		// (coordinator ruling 13.2).
		noidV7PinHint(t, "new task", err.Error(), false)
	})
	t.Run("account browser for an account of another environment", func(t *testing.T) {
		home := noidHome(t)
		s, _, _ := noidEnvironment(t, home, "b", noidOwnerB)
		s.claudeAccounts.mu.Lock()
		list, err := s.loadClaudeAccounts()
		s.claudeAccounts.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		_, err = s.configureAccountBrowser(t.Context(), &list, strings.Repeat("e", 24), "", "")
		if !errors.Is(err, errEnvironmentShared) {
			t.Errorf("the refusal does not say that an environment holds one account: %v", err)
		}
	})
	t.Run("recovery hints", func(t *testing.T) {
		// Coordinator ruling 13.2: the refusals name the deletion when the
		// owner's card is gone, as here.
		e := newNoidV3Env(t)
		e.set("default", noidOwnerA)
		_, err := e.s.pinnedLaunch(claudeSelection{})
		if !errors.Is(err, errEnvironmentOwnerLogin) {
			t.Fatalf("not an owner-login refusal: %v", err)
		}
		noidV3SaysHowPinIsReleased(t, "owner login", err.Error())
		e.s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) {
			return claudeGuestSnapshot{}, errors.New("r3 stand-in: the guest did not answer")
		}
		_, err = e.s.pinnedLaunch(claudeSelection{})
		if !errors.Is(err, errEnvironmentOwnerCheck) {
			t.Fatalf("not an owner-check refusal: %v", err)
		}
		noidV3SaysHowPinIsReleased(t, "owner check", err.Error())
	})
}

// A pinned environment whose owner was deleted, with a scripted probe per
// login directory and a record of discarded directories.
type noidV3Env struct {
	s         *Server
	owner     claudeAccount
	mu        sync.Mutex
	readings  map[string]claudeGuestSnapshot
	discarded []string
}

func newNoidV3Env(t *testing.T) *noidV3Env {
	t.Helper()
	home := noidHome(t)
	s, account, _ := noidEnvironment(t, home, "b", noidOwnerB)
	if _, err := s.deleteClaudeAccount(t.Context(), account.ID); err != nil {
		t.Fatal(err)
	}
	e := &noidV3Env{s: s, owner: account, readings: map[string]claudeGuestSnapshot{"default": noidOwnerB}}
	s.claudeAccounts.probe = func(_ context.Context, guest string) (claudeGuestSnapshot, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.readings[guest], nil
	}
	s.claudeAccounts.discardProfile = func(_ context.Context, id string) error {
		e.mu.Lock()
		e.discarded = append(e.discarded, id)
		e.mu.Unlock()
		return nil
	}
	return e
}

func (e *noidV3Env) set(guest string, reading claudeGuestSnapshot) {
	e.mu.Lock()
	e.readings[guest] = reading
	e.mu.Unlock()
}

func (e *noidV3Env) wasDiscarded(id string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Contains(e.discarded, id)
}

func (e *noidV3Env) list(t *testing.T) claudeAccountList {
	t.Helper()
	e.s.claudeAccounts.mu.Lock()
	defer e.s.claudeAccounts.mu.Unlock()
	list, err := e.s.loadClaudeAccounts()
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// The account panel's "add account" reserves the environment's only slot.
func (e *noidV3Env) panelLogin(t *testing.T) string {
	t.Helper()
	sel, err := e.s.selectClaudeAccount("", true, "")
	if err != nil || sel.ID == "" {
		t.Fatalf("panel login admission after the owner was deleted: %+v %v", sel, err)
	}
	return sel.ID
}

func (e *noidV3Env) notice() string {
	m := &e.s.claudeAccounts
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.loginNotice
}

// R3-ONEENV-LOCKOUT: a panel login that signed in to another identity is
// refused with that reason, its directory is discarded and its slot is
// released; the owner then logs back in from the panel, and re-adding the
// owner restores launches.
func TestNoidV3RefusedPanelLoginReleasesTheSlot(t *testing.T) {
	e := newNoidV3Env(t)
	pending := e.panelLogin(t)
	e.set(pending, noidOwnerA)
	err := e.s.confirmClaudeLogin(t.Context(), pending)
	if !errors.Is(err, errEnvironmentIdentity) {
		t.Errorf("a panel login of another identity was not refused by the pin: %v", err)
	}
	notice := e.notice()
	if !strings.Contains(notice, "其他 Claude 身份") || !strings.Contains(notice, "丢弃") {
		t.Errorf("the panel does not say why the login was refused: %q", notice)
	}
	noidV3SaysHowPinIsReleased(t, "panel notice", notice)
	list := e.list(t)
	if list.PendingLogin != "" || len(list.Accounts) != 0 {
		t.Errorf("the refused login still holds the environment's slot: pending %q accounts %d", list.PendingLogin, len(list.Accounts))
	}
	if !e.wasDiscarded(pending) {
		t.Errorf("the refused identity's login directory %s was not discarded", pending)
	}
	// The owner logs back in from the panel.
	again := e.panelLogin(t)
	e.set(again, noidOwnerB)
	if err := e.s.confirmClaudeLogin(t.Context(), again); err != nil {
		t.Fatalf("owner panel login after the refusal: %v", err)
	}
	list = e.list(t)
	if len(list.Accounts) != 1 || list.Accounts[0].subject() != noidOwnerB.subject() || list.PendingLogin != "" {
		t.Fatalf("owner was not re-added: %+v", list)
	}
	sel, err := e.s.selectTerminalClaudeAccount("claude", list.Accounts[0].ID, false, "")
	if err != nil || sel.Subject != noidOwnerB.subject() {
		t.Errorf("re-adding the owner did not restore launches: %+v %v", sel, err)
	}
}

// R3-ONEENV-LOCKOUT: the panel's cancel releases a pending login that never
// became an account.
func TestNoidV3CancelReleasesPendingLogin(t *testing.T) {
	e := newNoidV3Env(t)
	pending := e.panelLogin(t)
	if _, err := e.s.cancelClaudeDraft(pending); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if list := e.list(t); list.PendingLogin != "" {
		t.Errorf("cancel left the pending login %q reserved", list.PendingLogin)
	}
	if !e.wasDiscarded(pending) {
		t.Errorf("the cancelled login directory %s was not discarded", pending)
	}
	// The slot is free: the owner logs in from the panel again.
	again := e.panelLogin(t)
	e.set(again, noidOwnerB)
	if err := e.s.confirmClaudeLogin(t.Context(), again); err != nil {
		t.Fatalf("owner panel login after cancel: %v", err)
	}
	if list := e.list(t); len(list.Accounts) != 1 || list.Accounts[0].subject() != noidOwnerB.subject() {
		t.Errorf("owner was not re-added after cancel: %+v", list)
	}
}

// R3-ONEENV-LOCKOUT: the owner can log back in from a Code terminal while
// an earlier panel login is still unfinished; another identity cannot, and
// a profile that is not pinned keeps the one-slot rule.
func TestNoidV3OwnerCodeLoginWithUnfinishedPanelLogin(t *testing.T) {
	t.Run("owner", func(t *testing.T) {
		e := newNoidV3Env(t)
		pending := e.panelLogin(t)
		code := strings.Repeat("c", 24)
		e.set(code, noidOwnerB)
		sel, err := e.s.verifiedCodeAccount(t.Context(), code, "")
		if err != nil || sel.Subject != noidOwnerB.subject() {
			t.Fatalf("the owner's Code login was refused while a panel login is unfinished: %+v %v", sel, err)
		}
		list := e.list(t)
		if len(list.Accounts) != 1 || list.Accounts[0].subject() != noidOwnerB.subject() || list.PendingLogin != "" {
			t.Errorf("owner not re-added, or the unfinished login still holds the slot: %+v", list)
		}
		if !waitFor(func() bool { return e.wasDiscarded(pending) }) {
			t.Errorf("the superseded panel login directory %s was not discarded", pending)
		}
	})
	t.Run("another identity", func(t *testing.T) {
		e := newNoidV3Env(t)
		pending := e.panelLogin(t)
		code := strings.Repeat("c", 24)
		e.set(code, noidOwnerA)
		if sel, err := e.s.verifiedCodeAccount(t.Context(), code, ""); err == nil {
			t.Fatalf("a Code login of another identity was admitted: %+v", sel)
		}
		if list := e.list(t); list.PendingLogin != pending || len(list.Accounts) != 0 {
			t.Errorf("a refused Code login changed the environment: %+v", list)
		}
	})
	t.Run("unpinned profile", func(t *testing.T) {
		noidHome(t)
		s := testServer(t)
		s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) { return noidOwnerA, nil }
		if sel, err := s.selectClaudeAccount("", true, ""); err != nil || sel.ID == "" {
			t.Fatalf("fixture: panel login admission: %+v %v", sel, err)
		}
		if sel, err := s.verifiedCodeAccount(t.Context(), strings.Repeat("c", 24), ""); !errors.Is(err, errEnvironmentShared) {
			t.Fatalf("unpinned profile: a Code login took a reserved slot: %+v %v", sel, err)
		}
	})
}

// R3-ONEENV-DESK: an unbound default Desktop in a pinned environment checks
// the default login before it starts. The owner (or a signed-out login)
// starts it; another identity or a failed check does not. An unpinned
// profile is not checked.
func TestNoidV3UnboundDefaultDesktopChecksThePin(t *testing.T) {
	for _, tc := range []struct {
		name    string
		reading claudeGuestSnapshot
		fail    bool
		allowed bool
	}{
		{"owner", noidOwnerB, false, true},
		{"signed out", claudeGuestSnapshot{}, false, true},
		{"other environment's owner A", noidOwnerA, false, false},
		{"stranger C", noidStranger, false, false},
		{"check fails", claudeGuestSnapshot{}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := noidHome(t)
			s, account, probe := noidEnvironment(t, home, "b", noidOwnerB)
			if account.DesktopInstanceID != "" {
				t.Fatalf("fixture: the default Desktop must be unbound: %q", account.DesktopInstanceID)
			}
			probe.set(tc.reading, tc.fail)
			scope, err := s.defaultDesktopScope(t.Context())
			if tc.allowed {
				if err != nil || strings.Contains(scope, "40-account.conf") && !strings.Contains(scope, "rm -f") {
					t.Fatalf("default Desktop refused: %q %v", scope, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("default Desktop started on another identity's login: %q", scope)
			}
			if !tc.fail && !errors.Is(err, errEnvironmentOwnerLogin) {
				t.Errorf("the refusal does not say why: %v", err)
			}
		})
	}
	t.Run("unpinned", func(t *testing.T) {
		noidHome(t)
		s := testServer(t)
		probe := &noidLogin{fail: true}
		s.claudeAccounts.probe = probe.probe
		if _, err := s.defaultDesktopScope(t.Context()); err != nil {
			t.Fatalf("unpinned default Desktop refused: %v", err)
		}
	})
}

// The superseded login is ended in the background; wait up to ten seconds.
func waitFor(cond func() bool) bool {
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return cond()
}
