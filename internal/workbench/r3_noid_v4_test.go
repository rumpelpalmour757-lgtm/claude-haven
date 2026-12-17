package workbench

// R3-7-NOID, fourth round: findings of the independent review of 5f56e70.
// Only fictitious identities and temporary directories are used; nothing
// signs in and no VM runs.

import (
	"errors"
	"strconv"
	"strings"
	"testing"
)

// A check that did not start the login (another program's login) read a
// foreign identity for the session that is still current. Before it returns,
// the owner logs in to its own directory again from this same session
// (/login in its terminal, as in Duet's seed 20262075: "从 x-B-terminal-2 打开
// 登录"); no product reading has seen that yet. The outdated reading may stop
// the session (7d2526c does the same), but it must not withdraw the owner:
// 7d2526c never withdrew an account on this path, and the owner's login is
// its own again. Without the login from this session the history is the same
// as Duet's property seed 20261321, where the owner is held for a re-check
// (coordinator ruling 11, TestNoidV6UnexplainedOwnerReadingHoldsOwnerForRecheck).
func TestNoidV4SameSessionOwnerReloginKeepsOwner(t *testing.T) {
	for _, kind := range r3Kinds {
		t.Run(kind, func(t *testing.T) {
			f := newR3Fixture(t, kind, true)
			ctx := t.Context()
			state := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOther), connection: r3ConnOld}
			h, done := f.startHeld(ctx, &state, r3Intruder)
			f.tab.mu.Lock()
			f.tab.noteLoginInputLocked("/login\r")
			f.tab.mu.Unlock()
			f.probe.setTruth(r3Owner)
			f.finish(h, done)
			if status := f.ownerStatus(); status != "ready" {
				t.Errorf("an outdated foreign reading withdrew the owner after it logged in again: status %q", status)
			}
			if sel, err := f.s.selectClaudeAccount(f.owner.ID, false, ""); err != nil || sel.ID != f.owner.ID {
				t.Errorf("switching back to the environment's own account failed: %+v %v", sel, err)
			}
		})
	}
}

// Control: the same held check, but the foreign login is still there when it
// returns. The session is stopped and the owner is withdrawn.
func TestNoidV4SameSessionForeignLoginStillWithdraws(t *testing.T) {
	for _, kind := range r3Kinds {
		t.Run(kind, func(t *testing.T) {
			f := newR3Fixture(t, kind, true)
			ctx := t.Context()
			state := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOther), connection: r3ConnOld}
			h, done := f.startHeld(ctx, &state, r3Intruder)
			f.probe.setTruth(r3Intruder)
			f.finish(h, done)
			if !f.tabClosed(f.tab) {
				t.Error("the session running on another identity's login was not stopped")
			}
			if status := f.ownerStatus(); status == "ready" {
				t.Error("the owner is still reported ready while its login directory holds another identity")
			}
			if sel, err := f.s.selectClaudeAccount(f.owner.ID, false, ""); err == nil {
				t.Errorf("new work can still be assigned to the owner while another identity is logged in: %+v", sel)
			}
		})
	}
}

// Duet's cross-module seeds where the branch added a withdrawal that
// 7d2526c does not make ("账号列表变为 changed"). The session stop that
// 7d2526c also reports is not checked here (coordinator ruling 1).
func TestNoidV4CrossModuleWithdrawSeeds(t *testing.T) {
	for _, seed := range []int64{20262075, 20262377, 20262578, 20262669, 20262784} {
		t.Run(strconv.FormatInt(seed, 10), func(t *testing.T) {
			w := newXWorld(t, seed)
			w.run(40)
			for _, f := range w.findings {
				if f.Class == xCross || f.Class == xStatusWrong || strings.Contains(f.Detail, "账号列表变为") || strings.Contains(f.Detail, "绑定从") {
					t.Errorf("seed %d step %d env %s [%s] %s\n%s", seed, f.Step, f.Env, f.Class, f.Detail, strings.Join(w.trace, "\n"))
				}
			}
			if seed == 20262075 {
				found := false
				for _, line := range w.trace {
					if strings.HasPrefix(line, "39 ") && strings.Contains(line, "再切回本环境账号（成功）") {
						found = true
					}
				}
				if !found {
					t.Errorf("seed 20262075 step 39: switching back to B's own account did not succeed\n%s", strings.Join(w.trace, "\n"))
				}
			}
		})
	}
}

// Coordinator ruling 5: every refusal in a pinned environment says that
// deleting the account does not release the pin, how the owner recovers
// (log in again or re-add it), and that other accounts use their own
// environment in 「独立账号环境」. That includes the identity refusal and the
// unbound default Desktop's failed check. Since coordinator ruling 13.2 the
// deletion text is given only when the owner's card is gone, so each refusal
// here is produced after the owner's card was deleted; with the card present
// see TestNoidV7RefusalPinHintFollowsOwnerCard.
func TestNoidV4PinHintInEveryRefusal(t *testing.T) {
	expect := func(t *testing.T, label, msg string) {
		t.Helper()
		for _, part := range []string{"删除账号不会解除", "重新登录原账号", "重新加入", "独立账号环境"} {
			if !strings.Contains(msg, part) {
				t.Errorf("%s: the refusal does not say %q: %q", label, part, msg)
			}
		}
	}
	t.Run("identity refusal after the owner's card was deleted", func(t *testing.T) {
		// Coordinator ruling 10.5: only then does errEnvironmentIdentity
		// carry the deletion hint (TestNoidV6IdentityRefusalNamesDeletionOnlyWithoutOwnerCard).
		home := noidHome(t)
		s, account, probe := noidEnvironment(t, home, "b", noidOwnerB)
		if _, err := s.deleteClaudeAccount(t.Context(), account.ID); err != nil {
			t.Fatal(err)
		}
		probe.set(noidOwnerA, false)
		_, _, err := s.inspectClaudeDefault(t.Context(), true)
		if !errors.Is(err, errEnvironmentIdentity) {
			t.Fatalf("not an identity refusal: %v", err)
		}
		expect(t, "errEnvironmentIdentity", err.Error())
	})
	t.Run("errEnvironmentOwnerLogin and errEnvironmentOwnerCheck after the owner's card was deleted", func(t *testing.T) {
		home := noidHome(t)
		s, account, probe := noidEnvironment(t, home, "b", noidOwnerB)
		if _, err := s.deleteClaudeAccount(t.Context(), account.ID); err != nil {
			t.Fatal(err)
		}
		probe.set(noidOwnerA, false)
		_, err := s.pinnedLaunch(claudeSelection{})
		if !errors.Is(err, errEnvironmentOwnerLogin) {
			t.Fatalf("not an owner-login refusal: %v", err)
		}
		expect(t, "errEnvironmentOwnerLogin", err.Error())
		probe.set(claudeGuestSnapshot{}, true)
		_, err = s.pinnedLaunch(claudeSelection{})
		if !errors.Is(err, errEnvironmentOwnerCheck) {
			t.Fatalf("not an owner-check refusal: %v", err)
		}
		expect(t, "errEnvironmentOwnerCheck", err.Error())
	})
	expect(t, "refused panel login", environmentLoginRefused{}.Error())
	t.Run("unbound default Desktop, check fails", func(t *testing.T) {
		home := noidHome(t)
		s, account, probe := noidEnvironment(t, home, "b", noidOwnerB)
		if _, err := s.deleteClaudeAccount(t.Context(), account.ID); err != nil {
			t.Fatal(err)
		}
		probe.set(claudeGuestSnapshot{}, true)
		_, err := s.defaultDesktopScope(t.Context())
		if err == nil {
			t.Fatal("the default Desktop started although its login could not be checked")
		}
		expect(t, "default Desktop check", err.Error())
	})
}

// R3-ONEENV-LOCKOUT while the environment is busy with another operation:
// the refused panel login still says why it was refused, and the next check
// (the panel's poll) releases the slot and discards the login, so the owner
// can log in again.
func TestNoidV4RefusedPanelLoginWhileBusy(t *testing.T) {
	e := newNoidV3Env(t)
	pending := e.panelLogin(t)
	e.set(pending, noidOwnerA)
	e.s.op.Lock()
	err := e.s.confirmClaudeLogin(t.Context(), pending)
	e.s.op.Unlock()
	if !errors.Is(err, errEnvironmentIdentity) {
		t.Fatalf("a panel login of another identity was not refused by the pin: %v", err)
	}
	notice := e.notice()
	if !strings.Contains(notice, "其他 Claude 身份") || !strings.Contains(notice, "撤销") {
		t.Errorf("busy environment: the panel does not say why the login was refused or what to do: %q", notice)
	}
	noidV3SaysHowPinIsReleased(t, "busy panel notice", notice)
	// The next check, once the environment is free, releases the slot.
	err = e.s.confirmClaudeLogin(t.Context(), pending)
	if !errors.Is(err, errEnvironmentIdentity) {
		t.Fatalf("second check: %v", err)
	}
	if list := e.list(t); list.PendingLogin != "" || len(list.Accounts) != 0 {
		t.Errorf("the refused login still holds the slot after the next check: %+v", list)
	}
	if !e.wasDiscarded(pending) {
		t.Errorf("the refused identity's login directory %s was not discarded", pending)
	}
	again := e.panelLogin(t)
	e.set(again, noidOwnerB)
	if err := e.s.confirmClaudeLogin(t.Context(), again); err != nil {
		t.Fatalf("owner panel login after the refusal: %v", err)
	}
}
