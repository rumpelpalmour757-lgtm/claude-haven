package workbench

// R3-7-NOID, seventh round: coordinator ruling 13 and the independent review
// of a760d4c. Only fictitious identities and temporary directories are used;
// nothing signs in and no VM runs.

import (
	"errors"
	"strings"
	"testing"
)

// The recovery hint of a refusal or stop notice in a pinned environment
// (coordinator rulings 5, 10.5 and 13.2). Both forms say how the owner gets
// back in (log in again in this environment) and where other accounts go
// (「独立账号环境」). Only when the pinned owner's account card is gone does
// it also say that deleting the account did not release the pin and that the
// owner can be re-added.
func noidV7PinHint(t *testing.T, label, msg string, removed bool) {
	t.Helper()
	for _, part := range []string{"重新登录原账号", "独立账号环境"} {
		if !strings.Contains(msg, part) {
			t.Errorf("%s: the message does not say %q: %q", label, part, msg)
		}
	}
	for _, part := range []string{"删除账号不会解除", "重新加入"} {
		if removed && !strings.Contains(msg, part) {
			t.Errorf("%s: the owner's card was deleted, but the message does not say %q: %q", label, part, msg)
		}
		if !removed && strings.Contains(msg, part) {
			t.Errorf("%s: the owner's card exists, but the message talks about a deleted account (%q): %q", label, part, msg)
		}
	}
}

// A pinned environment (owner B), optionally with B's account card deleted.
func noidV7Environment(t *testing.T, removed bool) (*Server, *noidLogin) {
	t.Helper()
	home := noidHome(t)
	s, account, probe := noidEnvironment(t, home, "b", noidOwnerB)
	if removed {
		if _, err := s.deleteClaudeAccount(t.Context(), account.ID); err != nil {
			t.Fatal(err)
		}
	}
	return s, probe
}

// Coordinator ruling 13.2: every refusal of a pinned environment names the
// deletion only when the owner's card is really gone, and stays the same
// refusal to errors.Is.
func TestNoidV7RefusalPinHintFollowsOwnerCard(t *testing.T) {
	for _, removed := range []bool{false, true} {
		name := "owner card present"
		if removed {
			name = "owner card deleted"
		}
		t.Run(name+"/CCS", func(t *testing.T) {
			s, _ := noidV7Environment(t, removed)
			_, err := s.selectTerminalClaudeAccount("ccs work", "", false, "")
			if !errors.Is(err, errEnvironmentCCS) {
				t.Fatalf("CCS in a pinned environment: %v", err)
			}
			noidV7PinHint(t, "CCS", err.Error(), removed)
		})
		t.Run(name+"/another identity logged in", func(t *testing.T) {
			s, probe := noidV7Environment(t, removed)
			probe.set(noidOwnerA, false)
			_, err := s.pinnedLaunch(claudeSelection{})
			if !errors.Is(err, errEnvironmentOwnerLogin) {
				t.Fatalf("launch with another identity logged in: %v", err)
			}
			noidV7PinHint(t, "owner login", err.Error(), removed)
		})
		t.Run(name+"/login check fails", func(t *testing.T) {
			s, probe := noidV7Environment(t, removed)
			probe.set(claudeGuestSnapshot{}, true)
			_, err := s.pinnedLaunch(claudeSelection{})
			if !errors.Is(err, errEnvironmentOwnerCheck) {
				t.Fatalf("launch with a failed login check: %v", err)
			}
			noidV7PinHint(t, "owner check", err.Error(), removed)
		})
		t.Run(name+"/unbound default Desktop, another identity", func(t *testing.T) {
			s, probe := noidV7Environment(t, removed)
			probe.set(noidOwnerA, false)
			_, err := s.defaultDesktopScope(t.Context())
			if !errors.Is(err, errEnvironmentOwnerLogin) {
				t.Fatalf("default Desktop with another identity logged in: %v", err)
			}
			noidV7PinHint(t, "default Desktop", err.Error(), removed)
		})
		t.Run(name+"/unbound default Desktop, check fails", func(t *testing.T) {
			s, probe := noidV7Environment(t, removed)
			probe.set(claudeGuestSnapshot{}, true)
			_, err := s.defaultDesktopScope(t.Context())
			if err == nil {
				t.Fatal("the default Desktop started although its login could not be checked")
			}
			noidV7PinHint(t, "default Desktop check", err.Error(), removed)
		})
	}
	t.Run("owner card present/new task", func(t *testing.T) {
		s, probe := noidV7Environment(t, false)
		probe.set(noidOwnerA, false)
		_, _, _ = s.inspectClaudeDefault(t.Context(), true)
		_, err := s.selectClaudeAccount("auto", false, "")
		if !errors.Is(err, errEnvironmentOwnerLogin) {
			t.Fatalf("new task with another identity logged in: %v", err)
		}
		noidV7PinHint(t, "new task", err.Error(), false)
	})
}

// Coordinator ruling 13.2 for the stop notices of a running session (the
// owner's card exists while its session runs): the pin hint without the
// deletion text, on the path where the session's own login changed
// (stopEnvironmentLoginConflict) and where another check read a foreign
// identity (stopForeignLogin).
func TestNoidV7StopNoticePinHintFollowsOwnerCard(t *testing.T) {
	for _, kind := range r3Kinds {
		t.Run(kind+"/own login changed", func(t *testing.T) {
			f := newR3Fixture(t, kind, true)
			f.probe.setTruth(r3Intruder)
			state := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOld), connection: r3ConnOld}
			f.tick(t.Context(), &state)
			closed, notice := r3TabNotice(f.tab)
			if !closed {
				t.Fatal("precondition: the foreign login was not stopped")
			}
			noidV7PinHint(t, "stop notice", notice, false)
		})
		t.Run(kind+"/foreign reading by another check", func(t *testing.T) {
			f := newR3Fixture(t, kind, true)
			state := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOther), connection: r3ConnOld}
			h, done := f.startHeld(t.Context(), &state, r3Intruder)
			f.probe.setTruth(r3Intruder)
			f.finish(h, done)
			closed, notice := r3TabNotice(f.tab)
			if !closed {
				t.Fatal("precondition: the session was not stopped")
			}
			if !strings.Contains(notice, "这个账号的登录已在其他终端更改。原会话已停止") {
				t.Errorf("the stop notice lost the base message: %q", notice)
			}
			noidV7PinHint(t, "stop notice", notice, false)
		})
	}
}

// Coordinator ruling 13.3 (independent review of a760d4c, minor 3). An owner
// held for a re-check (its sealed session read a foreign identity, then an
// owner reading that nothing in Haven explains) is refused with what to do:
// check the account again in the panel (「检查状态」), not the generic
// 「所选 Claude 账号需要重新登录」. It is still errClaudeNeedsLogin to
// errors.Is, so the host CLI and login flows treat it as before. One panel
// check restores the owner's launches. An owner withdrawn by a current
// foreign reading keeps the re-login refusal.
func TestNoidV7HeldOwnerRefusalSaysRecheck(t *testing.T) {
	for _, kind := range r3Kinds {
		t.Run(kind+"/held", func(t *testing.T) {
			f := newR3Fixture(t, kind, true)
			ctx := t.Context()
			state := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOther), connection: r3ConnOld}
			h, done := f.startHeld(ctx, &state, r3Intruder)
			f.probe.setTruth(r3Owner)
			f.finish(h, done)
			if f.ownerStatus() == "ready" {
				t.Fatal("precondition: the owner was not held for a re-check")
			}
			_, err := f.s.selectClaudeAccount(f.owner.ID, false, "")
			if !errors.Is(err, errClaudeNeedsLogin) {
				t.Fatalf("the held owner's launch: %v", err)
			}
			if msg := err.Error(); msg == errClaudeNeedsLogin.Error() || !strings.Contains(msg, "检查状态") {
				t.Errorf("the refusal does not say that the account needs a check and how: %q", msg)
			}
			if err := f.s.refreshClaudeAccount(ctx, f.owner.ID); err != nil {
				t.Fatalf("panel check: %v", err)
			}
			if sel, err := f.s.selectClaudeAccount(f.owner.ID, false, ""); err != nil || sel.ID != f.owner.ID || sel.Subject != f.owner.subject() {
				t.Errorf("one panel check did not restore the owner's launch: %+v %v", sel, err)
			}
		})
		t.Run(kind+"/withdrawn", func(t *testing.T) {
			f := newR3Fixture(t, kind, true)
			f.probe.setTruth(r3Intruder)
			state := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOther), connection: r3ConnOld}
			f.tick(t.Context(), &state)
			if f.ownerStatus() == "ready" {
				t.Fatal("precondition: the owner was not withdrawn")
			}
			_, err := f.s.selectClaudeAccount(f.owner.ID, false, "")
			if err == nil || err.Error() != errClaudeNeedsLogin.Error() {
				t.Errorf("an owner whose directory holds another identity must still be told to log in again: %v", err)
			}
		})
	}
}
