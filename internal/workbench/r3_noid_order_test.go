package workbench

// R3-7-NOID review follow-up: every acceptance of the owner's identity takes
// part in the identity order, including the one made by "join detected
// login" (joinClaudeDefault -> inspectClaudeDefault), which reads the
// environment's default login directory. In an independent environment that
// directory is the owner's own one, so a successful join reading of the owner
// that started after an older login check is newer evidence: the older
// check's late conflict must not withdraw the owner or stop its session.
// Readings of another directory, or cached panel readings, are not.
//
// Simulations only: fictitious identities, temporary directories and a
// scripted login probe. Nothing signs in and no VM runs.

import (
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// The owner of an independent environment logs in again while an older check
// that read an intruder is still in flight; "join detected login" reads the
// owner. The old check returns the intruder afterwards: the owner stays ready,
// new work can start on it, and its session keeps running.
func TestNoidJoinReadingOrdersOlderCheck(t *testing.T) {
	for _, verified := range []bool{true, false} {
		t.Run("verified="+strconv.FormatBool(verified), func(t *testing.T) {
			f := newR3Fixture(t, "environment", verified)
			ctx := t.Context()
			if f.owner.guestID() != "default" {
				t.Fatalf("precondition: environment owner uses %q, not the default directory", f.owner.guestID())
			}
			old := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOld), connection: r3ConnOld}
			h, done := f.startHeld(ctx, &old, r3Intruder)
			// The owner logs in again and the user joins the detected login.
			f.probe.setTruth(r3Owner)
			if err := f.s.joinClaudeDefault(ctx, r3Owner.subject()); err != nil {
				t.Fatalf("join of the owner's own login failed: %v", err)
			}
			f.finish(h, done)
			f.expectOwnerUsable("after the older check returned the intruder")
			r3ExpectLive(t, "owner session", f.tab, r3ConnOld, f.owner.ID)
		})
	}
}

// Controls: a reading that is not a newer reading of the owner's own
// directory leaves the older check's real conflict in force.
func TestNoidJoinReadingControls(t *testing.T) {
	for _, tc := range []struct {
		name   string
		kind   string
		during func(t *testing.T, f *r3Fixture)
	}{
		{
			// The panel reuses the reading taken before the check started.
			name: "cached panel reading of the owner", kind: "environment",
			during: func(t *testing.T, f *r3Fixture) {
				calls := f.probe.callCount()
				if _, _, err := f.s.inspectClaudeDefault(t.Context(), false); err != nil {
					t.Fatal(err)
				}
				if f.probe.callCount() != calls {
					t.Fatal("precondition: the panel reading was not served from the cache")
				}
			},
		},
		{
			// Joining an intruder is refused; it confirms nobody.
			name: "join of the intruder", kind: "environment",
			during: func(t *testing.T, f *r3Fixture) {
				f.probe.setTruth(r3Intruder)
				if err := f.s.joinClaudeDefault(t.Context(), r3Intruder.subject()); err == nil {
					t.Fatal("precondition: an intruder was joined into a pinned environment")
				}
			},
		},
		{
			// In the main profile the owner has its own managed directory;
			// the default directory showing the owner says nothing about it.
			name: "join reads the default directory, owner lives elsewhere", kind: "main",
			during: func(t *testing.T, f *r3Fixture) {
				if f.owner.guestID() == "default" {
					t.Fatal("precondition: main owner uses the default directory")
				}
				f.probe.setTruth(r3Owner)
				_ = f.s.joinClaudeDefault(t.Context(), r3Owner.subject())
				f.probe.setTruth(r3Intruder)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newR3Fixture(t, tc.kind, true)
			ctx := t.Context()
			old := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOld), connection: r3ConnOld}
			h, done := f.startHeld(ctx, &old, r3Intruder)
			tc.during(t, f)
			f.finish(h, done)
			if status := f.ownerStatus(); status != "changed" {
				t.Errorf("real conflict did not withdraw the owner: %q", status)
			}
			if !f.tabClosed(f.tab) {
				t.Errorf("session kept running on the intruder's login")
			}
			if sel, err := f.s.selectClaudeAccount(f.owner.ID, false, ""); err == nil {
				t.Errorf("the owner can take new work while the intruder is logged in: %+v", sel)
			}
		})
	}
}

// A hint is read from the session's login directory. When a session is bound
// to the owner but runs in another directory than the owner's own one, its
// hint showing the owner is not a reading of the owner's directory: it must
// not make another session's older conflict on the owner's directory stale.
func TestNoidFastPathOfAnotherDirectoryDoesNotConfirm(t *testing.T) {
	f := newR3Fixture(t, "main", true)
	ctx := t.Context()
	if f.owner.guestID() == "default" {
		t.Fatal("precondition: main owner uses the default directory")
	}
	old := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOld), connection: r3ConnOld}
	h, done := f.startHeld(ctx, &old, r3Intruder)

	// A second conversation bound to the owner, running in the default
	// directory, reports the owner.
	other := uuid.NewString()
	if _, err := f.s.mobileCLI.create(f.s.profile, f.project, other); err != nil {
		t.Fatal(err)
	}
	f.s.mobileCLI.mu.Lock()
	record, err := f.s.mobileCLI.record(f.s.profile, other)
	f.s.mobileCLI.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	const otherConn = "44444444-4444-4444-8444-444444444444"
	record.Terminal, record.TerminalID = true, "r3-terminal-other-dir"
	record.Launcher, record.Connection = "claude", otherConn
	record.Account = claudeSelection{ID: f.owner.ID, GuestID: "default", Subject: f.owner.subject()}
	f.writeRecordFor(record)
	f.addTerminal("r3-terminal-other-dir", other, otherConn, f.owner.ID)
	state := codeLoginObservation{current: r3Hint("3", r3Owner, otherConn), connection: otherConn}
	f.s.observeCodeLoginWithConfirmation(ctx, record.snapshot(), &state, r3AcceptAll)

	f.finish(h, done)
	if status := f.ownerStatus(); status != "changed" {
		t.Errorf("a hint from another directory made the owner's real conflict stale: %q", status)
	}
	if !f.tabClosed(f.tab) {
		t.Errorf("owner session kept running on the intruder's login")
	}
}

func (f *r3Fixture) writeRecordFor(record *mobileRecord) {
	f.t.Helper()
	f.s.mobileCLI.mu.Lock()
	defer f.s.mobileCLI.mu.Unlock()
	record.changed()
	if err := writePrivate(mobileRecordPath(f.s.profile, record.ID), record); err != nil {
		f.t.Fatal(err)
	}
	if f.s.mobileCLI.catalog != nil {
		f.s.mobileCLI.catalog[record.ID] = record.summary()
	}
}

// Replays of the cross-module property seeds (Duet's
// r3_cross_module_property_test.go) in which a successful join of the owner's
// own login started after an older check and the older check then withdrew
// the owner: 20262495 and 20262580 (environment A), 20262556
// (environment B). No class other than notes may be found.
func TestNoidCrossModuleJoinSeeds(t *testing.T) {
	for _, seed := range []int64{20262495, 20262556, 20262580} {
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
