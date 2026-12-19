package workbench

// Round 3, review group #7: a login check that started before a reconnect or
// a terminal switch can return after a newer check has already confirmed the
// account. Its late result must not overwrite the account list, the session
// binding, the terminal, or which account new work can start on. A real
// conflict must still stop the wrong session.
//
// These tests use only fictitious identities and temporary directories. The
// official CLI is replaced by a scripted probe; nothing here signs in anywhere.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

const (
	r3ConnOld   = "22222222-2222-4222-8222-222222222222"
	r3ConnNew   = "33333333-3333-4333-8333-333333333333"
	r3OtherConv = "00000000-0000-4000-8000-0000000000aa"
	r3ConnOther = "44444444-4444-4444-8444-444444444444"
)

var r3Kinds = []string{"environment", "main"}

var (
	r3Owner    = observedAccount("owner-a@example.invalid")
	r3Intruder = observedAccount("intruder-b@example.invalid")
)

// A probe that can hold individual calls. Calls that are not held return the
// current state of the login directory, as a fresh `claude auth status` would.
type r3Probe struct {
	mu     sync.Mutex
	truth  claudeGuestSnapshot
	held   []*r3HeldProbe
	calls  int
	guests []string
}

type r3HeldProbe struct {
	reading  claudeGuestSnapshot
	entered  chan struct{}
	release  chan struct{}
	returned chan struct{}
}

func (p *r3Probe) setTruth(reading claudeGuestSnapshot) {
	p.mu.Lock()
	p.truth = reading
	p.mu.Unlock()
}

// The next probe call blocks until release and then returns reading.
func (p *r3Probe) holdNext(reading claudeGuestSnapshot) *r3HeldProbe {
	h := &r3HeldProbe{reading: reading, entered: make(chan struct{}), release: make(chan struct{}), returned: make(chan struct{})}
	p.mu.Lock()
	p.held = append(p.held, h)
	p.mu.Unlock()
	return h
}

func (p *r3Probe) call(ctx context.Context, guest string) (claudeGuestSnapshot, error) {
	p.mu.Lock()
	p.calls++
	p.guests = append(p.guests, guest)
	var h *r3HeldProbe
	if len(p.held) > 0 {
		h, p.held = p.held[0], p.held[1:]
	}
	truth := p.truth
	p.mu.Unlock()
	if h == nil {
		return truth, nil
	}
	close(h.entered)
	defer close(h.returned)
	select {
	case <-h.release:
		return h.reading, nil
	case <-ctx.Done():
		return claudeGuestSnapshot{}, ctx.Err()
	}
}

func (p *r3Probe) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

type r3Fixture struct {
	t       *testing.T
	s       *Server
	kind    string
	id      string
	project string
	owner   claudeAccount
	tab     *terminalSession
	probe   *r3Probe
	pin     []byte
}

// Every profile in this version holds exactly one pinned account.
// kind "environment": an independent account environment whose owner A uses
// the default login directory. kind "main": the main profile whose single
// account A uses its own managed login directory.
func newR3Fixture(t *testing.T, kind string, verified bool) *r3Fixture {
	t.Helper()
	f := &r3Fixture{t: t, kind: kind, probe: &r3Probe{truth: r3Owner}}
	switch kind {
	case "environment":
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		f.s = environmentFixture(t, home, "a")
		f.owner = enrollObserved(t, f.s, r3Owner)
	case "main":
		f.s = testServer(t)
		owner := claudeAccount{ID: strings.Repeat("a", 24), Email: r3Owner.Email, Organization: r3Owner.Organization, Source: "managed", Status: "ready", Enabled: true}
		if err := f.s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{owner}}); err != nil {
			t.Fatal(err)
		}
		f.owner = *f.accounts().find(owner.ID)
	default:
		t.Fatalf("unknown fixture %q", kind)
	}
	pin, err := os.ReadFile(filepath.Join(f.s.profile, "account-owner.json"))
	if err != nil || len(f.accounts().Accounts) != 1 || !f.accounts().OwnerPinned {
		t.Fatalf("precondition: profile is not pinned to one owner: %v", err)
	}
	f.pin = pin
	f.s.claudeAccounts.probe = f.probe.call
	f.project, _ = filepath.EvalSymlinks(t.TempDir())
	f.s.preferences.Workspace = f.project
	f.id = uuid.NewString()
	if _, err := f.s.mobileCLI.create(f.s.profile, f.project, f.id); err != nil {
		t.Fatal(err)
	}
	record := f.record()
	record.Terminal, record.TerminalID = true, "r3-terminal-1"
	record.Launcher, record.Connection = "claude", r3ConnOld
	// verified=false: the terminal selected A and has yet to confirm it, so a
	// newer check confirming A goes through the official status probe.
	// verified=true: the session is already bound to A; a newer view that
	// shows A confirms it without a probe.
	record.Account = claudeSelection{ID: f.owner.ID, GuestID: f.owner.guestID()}
	if verified {
		record.Account.Subject = f.owner.subject()
	}
	f.writeRecord(record)
	f.tab = f.addTerminal("r3-terminal-1", f.id, r3ConnOld, f.owner.ID)
	return f
}

func (f *r3Fixture) addTerminal(id, shared, connection, account string) *terminalSession {
	tab := newTerminalSession(nil)
	tab.id, tab.kind, tab.workspace = id, "claude", f.project
	tab.sharedID, tab.connectionID, tab.claudeAccountID = shared, connection, account
	tab.claudeAccountSource = "managed"
	// No PTY: closing only marks the session; done must not block close().
	close(tab.done)
	f.s.terminals.mu.Lock()
	if f.s.terminals.sessions == nil {
		f.s.terminals.sessions = map[string]*terminalSession{}
	}
	f.s.terminals.sessions[id] = tab
	f.s.terminals.mu.Unlock()
	return tab
}

func (f *r3Fixture) record() *mobileRecord {
	f.t.Helper()
	f.s.mobileCLI.mu.Lock()
	defer f.s.mobileCLI.mu.Unlock()
	record, err := f.s.mobileCLI.record(f.s.profile, f.id)
	if err != nil {
		f.t.Fatal(err)
	}
	snapshot := *record
	return &snapshot
}

func (f *r3Fixture) writeRecord(record *mobileRecord) {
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

func (f *r3Fixture) accounts() claudeAccountList {
	f.t.Helper()
	f.s.claudeAccounts.mu.Lock()
	defer f.s.claudeAccounts.mu.Unlock()
	list, err := f.s.loadClaudeAccounts()
	if err != nil {
		f.t.Fatal(err)
	}
	return list
}

func r3Hint(stamp string, reading claudeGuestSnapshot, owner string) codeLoginHint {
	return codeLoginHint{Stamp: stamp, Subject: reading.subject(), Owner: owner}
}

func r3AcceptAll(context.Context, *mobileRecord, string) (bool, error) { return true, nil }

// One monitor tick for the conversation as it is stored now.
func (f *r3Fixture) tick(ctx context.Context, state *codeLoginObservation) bool {
	return f.s.observeCodeLoginWithConfirmation(ctx, f.record().snapshot(), state, r3AcceptAll)
}

// Starts a check whose probe is held, and returns once the probe is in flight.
func (f *r3Fixture) startHeld(ctx context.Context, state *codeLoginObservation, reading claudeGuestSnapshot) (*r3HeldProbe, chan bool) {
	f.t.Helper()
	h := f.probe.holdNext(reading)
	snapshot := f.record().snapshot()
	done := make(chan bool, 1)
	go func() { done <- f.s.observeCodeLoginWithConfirmation(ctx, snapshot, state, r3AcceptAll) }()
	select {
	case <-h.entered:
	case <-time.After(10 * time.Second):
		f.t.Fatal("the old check never reached the status probe")
	}
	return h, done
}

func (f *r3Fixture) finish(h *r3HeldProbe, done chan bool) {
	f.t.Helper()
	close(h.release)
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		f.t.Fatal("the old check did not return")
	}
}

func (f *r3Fixture) reconnect(connection string) {
	record := f.record()
	record.Connection = connection
	f.writeRecord(record)
	f.tab.mu.Lock()
	f.tab.connectionID = connection
	f.tab.mu.Unlock()
}

// The conversation moves to a new terminal tab; the previous tab now serves
// another conversation, as after discovery or a manual switch.
func (f *r3Fixture) switchTerminal(connection string) *terminalSession {
	next := f.addTerminal("r3-terminal-2", f.id, connection, f.owner.ID)
	record := f.record()
	record.TerminalID, record.Connection = next.id, connection
	f.writeRecord(record)
	f.tab.mu.Lock()
	f.tab.sharedID, f.tab.connectionID = r3OtherConv, r3ConnOther
	f.tab.mu.Unlock()
	return next
}

type r3AccountView struct {
	ID, Status, Email, Organization, Source, ProfileID, DesktopInstanceID string
	Enabled, CodeUnlinked                                                 bool
}

type r3State struct {
	Accounts     []r3AccountView
	OwnerPinned  bool
	PendingLogin string
	Binding      claudeSelection
	Connection   string
	TerminalID   string
	Pin          string
}

func (f *r3Fixture) state() r3State {
	list := f.accounts()
	var st r3State
	for _, a := range list.Accounts {
		st.Accounts = append(st.Accounts, r3AccountView{a.ID, a.Status, a.Email, a.Organization, a.Source, a.ProfileID, a.DesktopInstanceID, a.Enabled, a.CodeUnlinked})
	}
	st.OwnerPinned, st.PendingLogin = list.OwnerPinned, list.PendingLogin
	record := f.record()
	st.Binding, st.Connection, st.TerminalID = record.Account, record.Connection, record.TerminalID
	pin, _ := os.ReadFile(filepath.Join(f.s.profile, "account-owner.json"))
	st.Pin = string(pin)
	return st
}

func r3Diff(before, after r3State) string {
	b, _ := json.MarshalIndent(before, "", " ")
	a, _ := json.MarshalIndent(after, "", " ")
	if bytes.Equal(a, b) {
		return ""
	}
	return "before late result:\n" + string(b) + "\nafter late result:\n" + string(a)
}

func (f *r3Fixture) ownerStatus() string {
	list := f.accounts()
	if a := list.find(f.owner.ID); a != nil {
		return a.Status
	}
	return "missing"
}

// The terminal serving the conversation keeps running and accepts input.
func r3ExpectLive(t *testing.T, label string, tab *terminalSession, connection, account string) {
	t.Helper()
	tab.mu.Lock()
	closed, notice, conn, acct := tab.closed, tab.loginNotice, tab.connectionID, tab.claudeAccountID
	tab.mu.Unlock()
	if closed || notice != "" {
		t.Errorf("%s: terminal was stopped by a superseded check (closed=%v notice=%q)", label, closed, notice)
	}
	if conn != connection || acct != account {
		t.Errorf("%s: terminal binding changed: connection=%q account=%q", label, conn, acct)
	}
	if err := tab.enqueueInput(t.Context(), "r3 input\r"); err != nil {
		t.Errorf("%s: terminal no longer accepts input: %v", label, err)
	}
}

// New work for A can still be started on A, and the running conversation is
// still attributed to A.
func (f *r3Fixture) expectOwnerUsable(label string) {
	t := f.t
	t.Helper()
	if status := f.ownerStatus(); status != "ready" {
		t.Errorf("%s: owner A shows %q in the account list after a newer check confirmed it", label, status)
	}
	if sel, err := f.s.selectClaudeAccount(f.owner.ID, false, ""); err != nil || sel.ID != f.owner.ID {
		t.Errorf("%s: a new task can no longer start on owner A: %+v %v", label, sel, err)
	}
	if got := f.record().Account; got.ID != f.owner.ID || got.Subject != "" && got.Subject != f.owner.subject() {
		t.Errorf("%s: conversation is no longer attributed to A: %+v", label, got)
	}
}

// Scenario from the round-3 task sheet: the old check starts first, the
// session reconnects or switches terminal, a newer check confirms A, and only
// then does the old check return a conflicting identity.
func TestR3LateLoginCheckDoesNotOverwriteNewerConfirmation(t *testing.T) {
	for _, kind := range r3Kinds {
		for _, move := range []string{"reconnect", "switch-terminal"} {
			for _, verified := range []bool{false, true} {
				name := kind + "/" + move + "/unverified-binding"
				if verified {
					name = kind + "/" + move + "/verified-binding"
				}
				t.Run(name, func(t *testing.T) {
					f := newR3Fixture(t, kind, verified)
					ctx := t.Context()
					old := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOld), connection: r3ConnOld}
					h, done := f.startHeld(ctx, &old, r3Intruder)

					// The login directory is back to A before the newer check.
					f.probe.setTruth(r3Owner)
					live := f.tab
					if move == "reconnect" {
						f.reconnect(r3ConnNew)
					} else {
						live = f.switchTerminal(r3ConnNew)
					}
					newer := codeLoginObservation{current: r3Hint("3", r3Owner, r3ConnNew), connection: r3ConnNew}
					f.tick(ctx, &newer)
					if newer.stamp != "3" {
						t.Fatalf("precondition: the newer check did not confirm A (stamp %q)", newer.stamp)
					}
					confirmed := f.state()
					if status := f.ownerStatus(); status != "ready" {
						t.Fatalf("precondition: owner is %q after the newer check confirmed A", status)
					}
					if _, err := f.s.selectClaudeAccount(f.owner.ID, false, ""); err != nil {
						t.Fatalf("precondition: owner A cannot take new work before the late result: %v", err)
					}

					f.finish(h, done)

					after := f.state()
					if diff := r3Diff(confirmed, after); diff != "" {
						t.Errorf("late result changed the account list, binding or owner pin:\n%s", diff)
					}
					f.expectOwnerUsable("after late conflict")
					r3ExpectLive(t, "serving terminal", live, r3ConnNew, f.owner.ID)
					if move == "switch-terminal" {
						r3ExpectLive(t, "previous terminal (now another conversation)", f.tab, r3ConnOther, f.owner.ID)
					}
				})
			}
		}
	}
}

// Same race, but the old check's probe finishes first and only its write-back
// lands after the newer check. The test holds conversationMu so the old
// check's follow-up (terminal close and status write) waits behind the newer
// check. If the old check does not reach that point in time, the case
// degenerates to the ordering above and the expectations stay the same.
func TestR3LateWriteBackAfterNewerConfirmation(t *testing.T) {
	for _, kind := range r3Kinds {
		t.Run(kind, func(t *testing.T) {
			f := newR3Fixture(t, kind, false)
			ctx := t.Context()
			old := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOld), connection: r3ConnOld}
			h, done := f.startHeld(ctx, &old, r3Intruder)
			f.probe.setTruth(r3Owner)
			f.reconnect(r3ConnNew)

			f.s.conversationMu.Lock()
			close(h.release)
			<-h.returned
			time.Sleep(200 * time.Millisecond) // let the old check reach its write-back
			newer := codeLoginObservation{current: r3Hint("3", r3Owner, r3ConnNew), connection: r3ConnNew}
			newerDone := make(chan struct{})
			go func() {
				defer close(newerDone)
				f.tick(ctx, &newer)
			}()
			// The newer check writes the account list before it needs conversationMu.
			deadline := time.Now().Add(10 * time.Second)
			for f.probe.callCount() < 2 && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			time.Sleep(200 * time.Millisecond)
			f.s.conversationMu.Unlock()
			for _, ch := range []<-chan struct{}{newerDone} {
				select {
				case <-ch:
				case <-time.After(30 * time.Second):
					t.Fatal("newer check did not finish")
				}
			}
			select {
			case <-done:
			case <-time.After(30 * time.Second):
				t.Fatal("old check did not finish")
			}
			// The newer check may have yielded to the old one's account
			// operation; its monitor retries on the next tick.
			for i := 0; i < 3 && newer.stamp != "3"; i++ {
				newer.nextTry = time.Time{}
				f.tick(ctx, &newer)
			}
			if newer.stamp != "3" {
				t.Fatalf("precondition: the newer check did not confirm A (stamp %q)", newer.stamp)
			}
			f.expectOwnerUsable("after late write-back")
			r3ExpectLive(t, "reconnected terminal", f.tab, r3ConnNew, f.owner.ID)
		})
	}
}

// Control group: the profile really is signed in to B. The wrong session
// must be stopped and must not accept input, and nothing may be rebound to B.
func TestR3RealConflictIsStillStopped(t *testing.T) {
	r3RealConflict(t, func(t *testing.T, f *r3Fixture) { r3ExpectStopped(t, f, f.tab) })
}

// Control group, second half: after a real conflict the owner must not stay
// available for new work as if nothing happened (the account list must not
// hide the conflict).
func TestR3RealConflictWithdrawsOwner(t *testing.T) {
	r3RealConflict(t, func(t *testing.T, f *r3Fixture) {
		if status := f.ownerStatus(); status == "ready" {
			t.Errorf("owner A still reported ready while the profile is signed in to B")
		}
		if sel, err := f.s.selectClaudeAccount(f.owner.ID, false, ""); err == nil {
			t.Errorf("new work can still be assigned to A while the profile is signed in to B: %+v", sel)
		}
	})
}

func r3RealConflict(t *testing.T, check func(*testing.T, *r3Fixture)) {
	for _, kind := range r3Kinds {
		t.Run(kind+"/no reconnect", func(t *testing.T) {
			f := newR3Fixture(t, kind, true)
			f.probe.setTruth(r3Intruder)
			state := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOld), connection: r3ConnOld}
			f.tick(t.Context(), &state)
			check(t, f)
		})
		t.Run(kind+"/reconnect then newer check also sees B", func(t *testing.T) {
			f := newR3Fixture(t, kind, true)
			ctx := t.Context()
			old := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOld), connection: r3ConnOld}
			h, done := f.startHeld(ctx, &old, r3Intruder)
			f.probe.setTruth(r3Intruder)
			f.reconnect(r3ConnNew)
			newer := codeLoginObservation{current: r3Hint("3", r3Intruder, r3ConnNew), connection: r3ConnNew}
			f.tick(ctx, &newer)
			f.finish(h, done)
			check(t, f)
		})
		t.Run(kind+"/login on old connection, reconnect before any check", func(t *testing.T) {
			// The login happened on the old connection; the first check
			// runs on the reconnected session and sees a login it does
			// not own.
			f := newR3Fixture(t, kind, true)
			f.probe.setTruth(r3Intruder)
			f.reconnect(r3ConnNew)
			next := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOld), connection: r3ConnNew}
			for i := 0; i < 2 && !f.tabClosed(f.tab); i++ {
				next.nextTry = time.Time{}
				f.tick(t.Context(), &next)
			}
			check(t, f)
		})
		t.Run(kind+"/reconnect, no newer check, next tick", func(t *testing.T) {
			f := newR3Fixture(t, kind, true)
			ctx := t.Context()
			old := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOld), connection: r3ConnOld}
			h, done := f.startHeld(ctx, &old, r3Intruder)
			f.probe.setTruth(r3Intruder)
			f.reconnect(r3ConnNew)
			f.finish(h, done)
			// The reconnected session's own monitor runs its next tick; the
			// CLI view still reports B's login.
			next := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnNew), connection: r3ConnNew}
			for i := 0; i < 2 && !f.tabClosed(f.tab); i++ {
				next.nextTry = time.Time{}
				f.tick(ctx, &next)
			}
			check(t, f)
		})
	}
}

func (f *r3Fixture) tabClosed(tab *terminalSession) bool {
	tab.mu.Lock()
	defer tab.mu.Unlock()
	return tab.closed
}

func r3ExpectStopped(t *testing.T, f *r3Fixture, tab *terminalSession) {
	t.Helper()
	tab.mu.Lock()
	closed, notice := tab.closed, tab.loginNotice
	tab.mu.Unlock()
	if !closed || notice == "" {
		t.Errorf("real conflict did not stop the session (closed=%v notice=%q)", closed, notice)
	}
	if err := tab.enqueueInput(t.Context(), "r3 input\r"); !errors.Is(err, os.ErrClosed) {
		t.Errorf("stopped session still accepts input: %v", err)
	}
	list := f.accounts()
	if len(list.Accounts) != 1 || list.Accounts[0].ID != f.owner.ID || list.bySubject(r3Intruder.subject()) != nil {
		t.Errorf("pinned profile gained or switched accounts: %+v", list.Accounts)
	}
	if got := f.record().Account; got.ID != f.owner.ID || got.Subject == r3Intruder.subject() {
		t.Errorf("conversation was rebound to the intruding identity: %+v", got)
	}
	if pin, _ := os.ReadFile(filepath.Join(f.s.profile, "account-owner.json")); !bytes.Equal(pin, f.pin) {
		t.Errorf("owner pin changed: %s", pin)
	}
}

// The reverse order matters too: an earlier successful probe must not
// reactivate an owner whose current connection was subsequently stopped.
func TestLoginConflictRequiresFreshOwnerCheck(t *testing.T) {
	for _, kind := range r3Kinds {
		for _, late := range []bool{false, true} {
			mode := "sequential"
			if late {
				mode = "late-owner"
			}
			t.Run(kind+"/"+mode, func(t *testing.T) {
				f := newR3Fixture(t, kind, false)
				f.s.ready = true
				f.s.claudeAccounts.usageProbe = func(context.Context, string, string) (claudeGuestSnapshot, error) {
					r := r3Owner
					r.UsageStatus = "unavailable"
					return r, nil
				}
				ctx := t.Context()
				var held *r3HeldProbe
				var done chan bool
				if late {
					old := &codeLoginObservation{current: r3Hint("owner", r3Owner, r3ConnOld), connection: r3ConnOld}
					held, done = f.startHeld(ctx, old, r3Owner)
				}
				f.probe.setTruth(r3Intruder)
				conflict := &codeLoginObservation{current: r3Hint("conflict", r3Intruder, r3ConnOld), connection: r3ConnOld}
				f.tick(ctx, conflict)
				if late {
					f.finish(held, done)
				}
				r3ExpectStopped(t, f, f.tab)
				if f.ownerStatus() != "changed" {
					t.Fatal("confirmed conflict left owner available")
				}
				if _, err := f.s.selectClaudeAccount(f.owner.ID, false, ""); err == nil {
					t.Fatal("new work was allowed after a conflict")
				}
				input := claudeAccountInput{Action: "refresh", ID: f.owner.ID}
				if err := f.s.refreshClaudeUsage(ctx, input); err == nil {
					t.Fatal("different identity passed recheck")
				}
				f.probe.setTruth(r3Owner)
				f.s.refreshClaudeAccount(ctx, f.owner.ID)
				if f.ownerStatus() != "changed" {
					t.Fatal("a passive refresh reversed the conflict")
				}
				cancelCtx, cancel := context.WithCancel(ctx)
				cancel()
				if err := f.s.refreshClaudeUsage(cancelCtx, input); err == nil || f.ownerStatus() != "changed" {
					t.Fatal("cancelled recheck restored work")
				}
				if err := f.s.refreshClaudeUsage(ctx, input); err != nil {
					t.Fatalf("explicit owner recheck: %v", err)
				}
				if f.ownerStatus() != "ready" {
					t.Fatal("verified owner cannot start new work")
				}
				if _, err := f.s.selectClaudeAccount(f.owner.ID, false, ""); err != nil {
					t.Fatal(err)
				}
				r3ExpectStopped(t, f, f.tab)
			})
		}
	}
}

func TestLoginProbeReturningAfterCancellationDoesNotCommit(t *testing.T) {
	f := newR3Fixture(t, "main", false)
	ctx, cancel := context.WithCancel(t.Context())
	old := &codeLoginObservation{current: r3Hint("old", r3Intruder, r3ConnOld), connection: r3ConnOld}
	held, done := f.startHeld(ctx, old, r3Intruder)
	before := f.state()
	cancel()
	f.finish(held, done)
	if diff := r3Diff(before, f.state()); diff != "" {
		t.Fatalf("cancelled probe wrote account data: %s", diff)
	}
	r3ExpectLive(t, "current terminal", f.tab, r3ConnOld, f.owner.ID)
}

func TestLoginConflictUnboundTerminalKeepsEnvironmentPin(t *testing.T) {
	f := newR3Fixture(t, "environment", false)
	r := f.record()
	r.Account = claudeSelection{}
	f.writeRecord(r)
	f.tab.mu.Lock()
	f.tab.claudeAccountID = ""
	f.tab.mu.Unlock()
	f.probe.setTruth(r3Intruder)
	f.tick(t.Context(), &codeLoginObservation{current: r3Hint("wrong", r3Intruder, r3ConnOld), connection: r3ConnOld})
	if !f.tabClosed(f.tab) || f.record().Account.ID != "" || f.accounts().Accounts[0].subject() != r3Owner.subject() {
		t.Fatal("unbound terminal survived a confirmed change or replaced the pin")
	}
	if err := f.tab.enqueueInput(t.Context(), "blocked"); !errors.Is(err, os.ErrClosed) {
		t.Fatal("unbound terminal still accepts input")
	}
}

func TestLoginConflictLateLoginCompletionCannotRestoreOwner(t *testing.T) {
	f := newR3Fixture(t, "main", true)
	held := f.probe.holdNext(r3Owner)
	complete := make(chan error, 1)
	go func() { _, err := f.s.verifiedCodeAccount(t.Context(), f.owner.guestID(), f.owner.ID); complete <- err }()
	select {
	case <-held.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("missing login probe")
	}
	f.probe.setTruth(r3Intruder)
	f.tick(t.Context(), &codeLoginObservation{current: r3Hint("wrong", r3Intruder, r3ConnOld), connection: r3ConnOld})
	close(held.release)
	if err := <-complete; err == nil {
		t.Fatal("late login completion accepted")
	}
	if f.ownerStatus() != "changed" {
		t.Fatal("old login completion reactivated owner")
	}
	r3ExpectStopped(t, f, f.tab)
}

func TestLoginConflictReauthenticationMustBeExplicitAndSingleUse(t *testing.T) {
	for _, broken := range []string{"success", "wrong_account", "cancelled", "superseded"} {
		t.Run(broken, func(t *testing.T) {
			f := newR3Fixture(t, "main", true)
			f.probe.setTruth(r3Intruder)
			f.tick(t.Context(), &codeLoginObservation{current: r3Hint("wrong", r3Intruder, r3ConnOld), connection: r3ConnOld})
			f.probe.setTruth(r3Owner)
			id := f.owner.ID
			if f.ownerStatus() != "changed" || f.s.confirmClaudeLogin(t.Context(), id) == nil {
				t.Fatal("login completed without user action")
			}
			if _, err := f.s.selectClaudeAccount(id, true, ""); err != nil {
				t.Fatal(err)
			}
			if err := f.s.refreshClaudeAccount(t.Context(), id); err != nil || f.ownerStatus() != "changed" {
				t.Fatal("passive check restored work", err)
			}
			if _, err := f.s.selectClaudeAccount(id, false, ""); err == nil {
				t.Fatal("allocated before confirmation")
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch broken {
			case "wrong_account":
				f.probe.setTruth(r3Intruder)
			case "cancelled":
				cancel()
			case "superseded":
				m := &f.s.claudeAccounts
				m.mu.Lock()
				m.nextLoginRevision(f.owner.guestID())
				m.mu.Unlock()
			}
			err := f.s.confirmClaudeLogin(ctx, id)
			if broken == "success" {
				if err != nil || f.ownerStatus() != "ready" {
					t.Fatal("fresh confirmation failed", err)
				}
			} else {
				if err == nil || f.ownerStatus() != "changed" {
					t.Fatal("invalid completion restored access", err)
				}
				f.probe.setTruth(r3Owner)
				if f.s.confirmClaudeLogin(t.Context(), id) == nil || f.ownerStatus() != "changed" {
					t.Fatal("failed login attempt could be reused")
				}
			}
			r3ExpectStopped(t, f, f.tab)
		})
	}
}
