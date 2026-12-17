package workbench

// R3-7-NOID, fifth round: coordinator ruling 9 and the independent review of
// a114635. Only fictitious identities and temporary directories are used;
// nothing signs in and no VM runs.

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/diagnostics"
	"github.com/google/uuid"
)

// A second conversation bound to the fixture's owner, in the same login
// directory, with its own terminal tab.
func (f *r3Fixture) addSibling(connection, terminalID string) (*mobileRecord, *terminalSession) {
	f.t.Helper()
	id := uuid.NewString()
	if _, err := f.s.mobileCLI.create(f.s.profile, f.project, id); err != nil {
		f.t.Fatal(err)
	}
	f.s.mobileCLI.mu.Lock()
	record, err := f.s.mobileCLI.record(f.s.profile, id)
	f.s.mobileCLI.mu.Unlock()
	if err != nil {
		f.t.Fatal(err)
	}
	snapshot := *record
	snapshot.Terminal, snapshot.TerminalID = true, terminalID
	snapshot.Launcher, snapshot.Connection = "claude", connection
	snapshot.Account = claudeSelection{ID: f.owner.ID, GuestID: f.owner.guestID(), Subject: f.owner.subject()}
	f.writeRecord(&snapshot)
	return &snapshot, f.addTerminal(terminalID, id, connection, f.owner.ID)
}

func r3TabNotice(tab *terminalSession) (bool, string) {
	tab.mu.Lock()
	defer tab.mu.Unlock()
	return tab.closed, tab.loginNotice
}

// Coordinator ruling 9. A check that did not start the login read a foreign
// identity; before it acts it reads the owner's directory again, and that
// re-read returns the owner. While the re-read was in flight, a newer check
// (another conversation in the same login directory, which started after
// the re-read) found the foreign login and withdrew the owner. The re-read
// is older than that withdrawal and must not count as a confirmation: the
// session is sealed, as 7d2526c did on this path, and the owner stays
// withdrawn.
func TestNoidV5NewerWithdrawalDuringReReadSealsSession(t *testing.T) {
	for _, kind := range r3Kinds {
		t.Run(kind, func(t *testing.T) {
			f := newR3Fixture(t, kind, true)
			ctx := t.Context()
			siblingRecord, siblingTab := f.addSibling(r3ConnNew, "r3-terminal-9")
			// The old check: another program's login (owner r3ConnOther).
			state := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOther), connection: r3ConnOld}
			h, done := f.startHeld(ctx, &state, r3Intruder)
			reRead := f.probe.holdNext(r3Owner)
			close(h.release)
			select {
			case <-reRead.entered:
			case <-done:
				t.Fatal("the outdated foreign reading acted without reading the owner's directory again")
			case <-time.After(10 * time.Second):
				t.Fatal("the re-read never reached the status probe")
			}
			// The newer check owns its login and reads the foreign identity.
			f.probe.setTruth(r3Intruder)
			newer := codeLoginObservation{current: r3Hint("3", r3Intruder, r3ConnNew), connection: r3ConnNew}
			f.s.observeCodeLoginWithConfirmation(ctx, siblingRecord.snapshot(), &newer, r3AcceptAll)
			if closed, _ := r3TabNotice(siblingTab); !closed {
				t.Fatal("precondition: the newer check did not stop its own session")
			}
			if status := f.ownerStatus(); status == "ready" {
				t.Fatal("precondition: the newer check did not withdraw the owner")
			}
			close(reRead.release)
			select {
			case <-done:
			case <-time.After(30 * time.Second):
				t.Fatal("the old check did not return")
			}
			closed, notice := r3TabNotice(f.tab)
			if !closed || notice == "" {
				t.Errorf("an owner reading older than the newer withdrawal kept the session running (closed=%v notice=%q)", closed, notice)
			}
			if status := f.ownerStatus(); status == "ready" {
				t.Errorf("an owner reading older than the newer withdrawal marked the owner ready again")
			}
			if sel, err := f.s.selectClaudeAccount(f.owner.ID, false, ""); err == nil {
				t.Errorf("new work can be assigned to the owner after the newer check withdrew it: %+v", sel)
			}
		})
	}
}

// Control for ruling 9: the re-read returns the owner and no newer check
// withdrew it in between. The session keeps running on the owner's login
// (ruling 9 accepts this), the owner stays ready, and the superseded foreign
// reading is recorded in the diagnostics log rather than dropped without a
// trace (independent review of a114635).
func TestNoidV5OwnerReReadKeepsSessionAndIsRecorded(t *testing.T) {
	for _, kind := range r3Kinds {
		t.Run(kind, func(t *testing.T) {
			store := diagnostics.New(t.TempDir())
			previous := diagnostics.Default()
			diagnostics.SetDefault(store)
			t.Cleanup(func() { diagnostics.SetDefault(previous) })
			f := newR3Fixture(t, kind, true)
			ctx := t.Context()
			since := time.Now().Add(-time.Second)
			state := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOther), connection: r3ConnOld}
			h, done := f.startHeld(ctx, &state, r3Intruder)
			f.probe.setTruth(r3Owner)
			f.finish(h, done)
			if closed, notice := r3TabNotice(f.tab); closed {
				t.Errorf("the owner's session was stopped although the fresh reading is the owner: %q", notice)
			}
			if status := f.ownerStatus(); status != "ready" {
				t.Errorf("owner status %q after a fresh owner reading", status)
			}
			events, err := store.EventsSince(since, "accounts")
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(events, func(e diagnostics.Event) bool {
				return e.Level == "warn" && strings.Contains(e.Message, "foreign login reading superseded")
			}) {
				t.Errorf("the outdated foreign reading left no record: %+v", events)
			}
		})
	}
}

// Independent review of a114635, minor 1: the stop notice of a login the
// session started itself (owner path) is a pinned-environment refusal too
// and carries the recovery hint of ruling 5.
func TestNoidV5OwnerPathStopNoticeHasPinHint(t *testing.T) {
	for _, kind := range r3Kinds {
		t.Run(kind, func(t *testing.T) {
			f := newR3Fixture(t, kind, true)
			f.probe.setTruth(r3Intruder)
			state := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOld), connection: r3ConnOld}
			f.tick(t.Context(), &state)
			closed, notice := r3TabNotice(f.tab)
			if !closed {
				t.Fatal("precondition: the foreign login was not stopped")
			}
			for _, part := range []string{"删除账号不会解除", "重新登录原账号", "重新加入", "独立账号环境"} {
				if !strings.Contains(notice, part) {
					t.Errorf("the stop notice does not say %q: %q", part, notice)
				}
			}
		})
	}
}

// Independent review of a114635, minor 2: errEnvironmentIdentity is shared by
// every identity refusal, including ones where the owner's account was never
// deleted. The deletion part of the hint must read as a condition, not as a
// statement that the account was deleted, while keeping every part of the
// ruling 5 hint.
func TestNoidV5IdentityRefusalHintIsConditional(t *testing.T) {
	msg := errEnvironmentIdentity.Error()
	for _, part := range []string{"此环境已绑定其他 Claude 身份", "如果原账号已从列表删除", "删除账号不会解除", "重新登录原账号", "重新加入", "独立账号环境"} {
		if !strings.Contains(msg, part) {
			t.Errorf("errEnvironmentIdentity does not say %q: %q", part, msg)
		}
	}
	if strings.Index(msg, "独立账号环境") > strings.Index(msg, "如果原账号已从列表删除") {
		t.Errorf("the route for other accounts should come before the conditional deletion hint: %q", msg)
	}
}
