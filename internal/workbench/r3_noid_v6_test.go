package workbench

// R3-7-NOID, sixth round: coordinator rulings 10 and 11 and the independent
// review of 090db07. Only fictitious identities and temporary directories are
// used; nothing signs in and no VM runs.

import (
	"errors"
	"strings"
	"testing"
)

// The stop notice of a session that ran while another identity held its
// login directory (the check did not start that login): the base 7d2526c
// message, plus the pinned-environment hint (ruling 10.1). The owner's card
// exists here, so the hint does not talk about a deleted account
// (coordinator ruling 13.2, noidV7PinHint).
func noidV6ExpectForeignStop(t *testing.T, tab *terminalSession) {
	t.Helper()
	closed, notice := r3TabNotice(tab)
	if !closed {
		t.Fatalf("the session that ran while another identity held its login directory was not stopped (notice %q)", notice)
	}
	if !strings.Contains(notice, "这个账号的登录已在其他终端更改。原会话已停止") {
		t.Errorf("the stop notice does not say %q: %q", "这个账号的登录已在其他终端更改。原会话已停止", notice)
	}
	noidV7PinHint(t, "stop notice", notice, false)
	if err := tab.enqueueInput(t.Context(), "r3 input\r"); err == nil {
		t.Error("the stopped session still accepts input")
	}
}

func noidV6ExpectOwnerUsable(t *testing.T, f *r3Fixture) {
	t.Helper()
	if status := f.ownerStatus(); status != "ready" {
		t.Errorf("owner status %q, want ready", status)
	}
	if sel, err := f.s.selectClaudeAccount(f.owner.ID, false, ""); err != nil || sel.ID != f.owner.ID || sel.Subject != f.owner.subject() {
		t.Errorf("the owner's next launch was refused: %+v %v", sel, err)
	}
}

// Coordinator ruling 10.3. The owner's session is running; a check that did
// not start the login reads a foreign identity (C). Before that check reads
// the directory again, the owner is confirmed again. The session that ran
// during the foreign login is stopped with the message, the owner stays
// confirmed, and the owner's next launch is allowed: stopping the session and
// withdrawing the owner's confirmation are separate decisions.
func TestNoidV6ForeignReadingStopsSessionOwnerReconfirmed(t *testing.T) {
	for _, kind := range r3Kinds {
		t.Run(kind+"/confirmed by a newer reading", func(t *testing.T) {
			f := newR3Fixture(t, kind, true)
			ctx := t.Context()
			siblingRecord, siblingTab := f.addSibling(r3ConnNew, "r3-terminal-9")
			state := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOther), connection: r3ConnOld}
			h, done := f.startHeld(ctx, &state, r3Intruder)
			// The owner logs in again; another conversation in the same
			// login directory sees it, and the product records that reading.
			f.probe.setTruth(r3Owner)
			newer := codeLoginObservation{current: r3Hint("3", r3Owner, ""), connection: r3ConnNew}
			f.s.observeCodeLoginWithConfirmation(ctx, siblingRecord.snapshot(), &newer, r3AcceptAll)
			if newer.stamp != "3" {
				t.Fatalf("precondition: the newer reading of the owner was not recorded (stamp %q)", newer.stamp)
			}
			f.finish(h, done)
			noidV6ExpectForeignStop(t, f.tab)
			noidV6ExpectOwnerUsable(t, f)
			r3ExpectLive(t, "the other conversation that read the owner", siblingTab, r3ConnNew, f.owner.ID)
		})
		t.Run(kind+"/owner logged in again from this session", func(t *testing.T) {
			f := newR3Fixture(t, kind, true)
			ctx := t.Context()
			state := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOther), connection: r3ConnOld}
			h, done := f.startHeld(ctx, &state, r3Intruder)
			// /login typed into this session's terminal, then the owner's
			// login lands in the directory.
			f.tab.mu.Lock()
			f.tab.noteLoginInputLocked("/login\r")
			f.tab.mu.Unlock()
			f.probe.setTruth(r3Owner)
			f.finish(h, done)
			noidV6ExpectForeignStop(t, f.tab)
			noidV6ExpectOwnerUsable(t, f)
		})
	}
}

// Coordinator ruling 11. Same session, same foreign reading, but nothing in
// Haven explains the return of the owner's login: no newer reading recorded
// it and no Haven terminal of this directory opened a login. The session is
// stopped, and the owner is held for a re-check instead of staying plain
// ready: once the session is sealed its monitor is gone, and a later return
// of the foreign login would otherwise leave the owner ready with nothing
// left to withdraw it (Duet's TestR3PropertyRealConflictWithdrawsOwner seeds
// 20261228 and 20261321 with the seal in place). The next independent
// reading of the owner restores it, and its launches work again.
func TestNoidV6UnexplainedOwnerReadingHoldsOwnerForRecheck(t *testing.T) {
	for _, kind := range r3Kinds {
		t.Run(kind, func(t *testing.T) {
			f := newR3Fixture(t, kind, true)
			ctx := t.Context()
			siblingRecord, siblingTab := f.addSibling(r3ConnNew, "r3-terminal-9")
			state := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOther), connection: r3ConnOld}
			h, done := f.startHeld(ctx, &state, r3Intruder)
			f.probe.setTruth(r3Owner)
			f.finish(h, done)
			noidV6ExpectForeignStop(t, f.tab)
			if status := f.ownerStatus(); status == "ready" {
				t.Error("the owner stays plain ready after its sealed session saw another identity, with nothing left to check it again")
			}
			if sel, err := f.s.selectClaudeAccount(f.owner.ID, false, ""); err == nil {
				t.Errorf("new work was assigned to the owner before a newer reading confirmed it: %+v", sel)
			}
			// A newer, independent reading of the owner's directory (another
			// conversation's check) confirms the owner again.
			newer := codeLoginObservation{current: r3Hint("3", r3Owner, ""), connection: r3ConnNew}
			f.s.observeCodeLoginWithConfirmation(ctx, siblingRecord.snapshot(), &newer, r3AcceptAll)
			noidV6ExpectOwnerUsable(t, f)
			r3ExpectLive(t, "the other conversation that read the owner", siblingTab, r3ConnNew, f.owner.ID)
		})
	}
}

// Coordinator ruling 10.5. The identity refusal names the deletion ("删除账号
// 不会解除此环境的固定…") only when the pinned owner's account card is really
// gone; while the card exists it gives the plain mismatch hint. Checked on the
// default-login check and on a saved conversation's resume.
func TestNoidV6IdentityRefusalNamesDeletionOnlyWithoutOwnerCard(t *testing.T) {
	deletion := []string{"删除账号不会解除", "重新登录原账号", "重新加入"}
	plain := func(t *testing.T, label string, err error) {
		t.Helper()
		if !errors.Is(err, errEnvironmentIdentity) {
			t.Fatalf("%s: not an identity refusal: %v", label, err)
		}
		msg := err.Error()
		if !strings.Contains(msg, "此环境已绑定其他 Claude 身份") || !strings.Contains(msg, "独立账号环境") {
			t.Errorf("%s: the refusal does not give the mismatch hint: %q", label, msg)
		}
		for _, part := range deletion {
			if strings.Contains(msg, part) {
				t.Errorf("%s: the owner's card exists, but the refusal talks about a deleted account (%q): %q", label, part, msg)
			}
		}
	}
	deleted := func(t *testing.T, label string, err error) {
		t.Helper()
		if !errors.Is(err, errEnvironmentIdentity) {
			t.Fatalf("%s: not an identity refusal: %v", label, err)
		}
		msg := err.Error()
		for _, part := range append([]string{"此环境已绑定其他 Claude 身份", "独立账号环境"}, deletion...) {
			if !strings.Contains(msg, part) {
				t.Errorf("%s: the owner's card was deleted, but the refusal does not say %q: %q", label, part, msg)
			}
		}
	}
	home := noidHome(t)
	s, account, probe := noidEnvironment(t, home, "b", noidOwnerB)
	foreign := claudeSelection{GuestID: "default", Subject: noidOwnerA.subject()}
	probe.set(noidOwnerA, false)
	_, _, err := s.inspectClaudeDefault(t.Context(), true)
	plain(t, "default login check, owner card present", err)
	plain(t, "resume, owner card present", s.checkResumeIdentity(foreign))
	if _, err := s.deleteClaudeAccount(t.Context(), account.ID); err != nil {
		t.Fatal(err)
	}
	_, _, err = s.inspectClaudeDefault(t.Context(), true)
	deleted(t, "default login check, owner card deleted", err)
	deleted(t, "resume, owner card deleted", s.checkResumeIdentity(foreign))
	deleted(t, "resume of the deleted owner's account binding", s.checkResumeIdentity(claudeSelection{ID: account.ID, GuestID: account.guestID(), Subject: account.subject()}))
}
