package workbench

// R3-7-NOID: one identity rule for every Claude launch in a pinned
// environment, and an identity order that no older reading can undo.
//
// An environment pinned to its owner (account-owner.json) lets a launch
// start only when it carries the owner's identity for the guest launcher to
// compare (ACCOUNT_SUBJECT); a launch without an identity is resolved only by
// a fresh check that reads the owner itself. These tests use fictitious
// identities, temporary directories and a scripted login probe; nothing signs
// in anywhere and no VM runs.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	noidOwnerA   = observedAccount("noid-owner-a@example.invalid")
	noidOwnerB   = observedAccount("noid-owner-b@example.invalid")
	noidStranger = observedAccount("noid-stranger-c@example.invalid")
	errNoidProbe = errors.New("simulated probe failure")
)

// The environment's login directory as the scripted probe reports it.
type noidLogin struct {
	mu      sync.Mutex
	reading claudeGuestSnapshot
	fail    bool
	calls   int
}

func (l *noidLogin) set(reading claudeGuestSnapshot, fail bool) {
	l.mu.Lock()
	l.reading, l.fail = reading, fail
	l.mu.Unlock()
}

func (l *noidLogin) probe(context.Context, string) (claudeGuestSnapshot, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls++
	if l.fail {
		return claudeGuestSnapshot{}, errNoidProbe
	}
	return l.reading, nil
}

// An independent environment pinned to owner, whose account takes part in
// scheduling, as after the first login and "join".
func noidEnvironment(t *testing.T, home, id string, owner claudeGuestSnapshot) (*Server, claudeAccount, *noidLogin) {
	t.Helper()
	s := environmentFixture(t, home, id)
	account := enrollObserved(t, s, owner)
	if err := s.joinClaudeDefault(t.Context(), owner.subject()); err != nil {
		t.Fatal(err)
	}
	login := &noidLogin{reading: owner}
	s.claudeAccounts.probe = login.probe
	return s, account, login
}

func noidHome(t *testing.T) string {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return home
}

// The launch entries that choose an identity without a VM: a new task or
// terminal (selectTerminalClaudeAccount), the automatic choice
// (selectClaudeAccount "auto"), a conversation saved without an identity and
// one saved with another identity (both resumed through pinnedLaunch).
var noidEntries = []struct {
	name   string
	launch func(*Server) (claudeSelection, error)
}{
	{"new task or terminal", func(s *Server) (claudeSelection, error) {
		return s.selectTerminalClaudeAccount("claude", "", false, "")
	}},
	{"automatic choice", func(s *Server) (claudeSelection, error) { return s.selectClaudeAccount("auto", false, "") }},
	{"resume conversation saved without identity", func(s *Server) (claudeSelection, error) {
		return s.pinnedLaunch(claudeSelection{})
	}},
	{"resume conversation saved for another identity", func(s *Server) (claudeSelection, error) {
		return s.pinnedLaunch(claudeSelection{GuestID: "default", Subject: noidOwnerA.subject()})
	}},
}

// A launch that starts must carry exactly the pinned identity in the
// command the guest runs.
func noidExpectCarries(t *testing.T, label string, sel claudeSelection, owner claudeGuestSnapshot) {
	t.Helper()
	if sel.Subject != owner.subject() {
		t.Errorf("%s: launch identity %q, want the pinned owner", label, sel.Subject)
	}
	prefix, err := mobileLaunchArgs("claude", sel)
	if err != nil || !slices.Contains(prefix, "ACCOUNT_SUBJECT="+owner.subject()) {
		t.Errorf("%s: launch command %v (%v) does not carry the pinned identity", label, prefix, err)
	}
}

// After the owner's account is deleted, any other identity in the login
// directory, a signed-out login or a failed check refuses every launch
// entry, with a hint that says how to recover.
func TestNoidPinnedLaunchRefusesWithoutOwner(t *testing.T) {
	for _, login := range []struct {
		name    string
		reading claudeGuestSnapshot
		fail    bool
		want    error
	}{
		{"other environment's owner A", noidOwnerA, false, errEnvironmentOwnerLogin},
		{"stranger C", noidStranger, false, errEnvironmentOwnerLogin},
		{"signed out", claudeGuestSnapshot{}, false, errEnvironmentOwnerLogin},
		{"identity check fails", claudeGuestSnapshot{}, true, errEnvironmentOwnerCheck},
	} {
		for _, entry := range noidEntries {
			t.Run(login.name+"/"+entry.name, func(t *testing.T) {
				home := noidHome(t)
				s, account, probe := noidEnvironment(t, home, "b", noidOwnerB)
				if _, err := s.deleteClaudeAccount(t.Context(), account.ID); err != nil {
					t.Fatal(err)
				}
				probe.set(login.reading, login.fail)
				sel, err := entry.launch(s)
				want := login.want
				if entry.name == "resume conversation saved for another identity" {
					want = errEnvironmentOwnerLogin
				}
				if err == nil {
					t.Fatalf("launch started on %+v although the environment's owner is not logged in", sel)
				}
				if !errors.Is(err, want) {
					t.Errorf("refusal %q, want %q", err, want)
				}
				if sel != (claudeSelection{}) {
					t.Errorf("refused launch still returned a selection: %+v", sel)
				}
			})
		}
	}
}

// Controls: with the owner logged in, every entry starts and carries the
// owner, whether its account card is kept or was deleted.
func TestNoidPinnedLaunchCarriesOwner(t *testing.T) {
	for _, deleted := range []bool{false, true} {
		for _, entry := range noidEntries {
			if entry.name == "resume conversation saved for another identity" {
				continue
			}
			t.Run(fmt.Sprintf("deleted=%v/%s", deleted, entry.name), func(t *testing.T) {
				home := noidHome(t)
				s, account, _ := noidEnvironment(t, home, "b", noidOwnerB)
				if deleted {
					if _, err := s.deleteClaudeAccount(t.Context(), account.ID); err != nil {
						t.Fatal(err)
					}
				}
				sel, err := entry.launch(s)
				if err != nil {
					t.Fatalf("owner B is logged in, launch refused: %v", err)
				}
				noidExpectCarries(t, entry.name, sel, noidOwnerB)
				if deleted && sel.ID != "" || !deleted && entry.name != "resume conversation saved without identity" && sel.ID != account.ID {
					t.Errorf("launch bound to account %q (deleted=%v, owner card %q)", sel.ID, deleted, account.ID)
				}
			})
		}
	}
}

// First use of an environment that is not pinned yet keeps the plain
// official CLI: nothing is checked, nothing is refused.
func TestNoidUnpinnedFirstLaunchUnchanged(t *testing.T) {
	for _, kind := range []string{"main", "environment"} {
		t.Run(kind, func(t *testing.T) {
			home := noidHome(t)
			s := testServer(t)
			if kind == "environment" {
				s = environmentFixture(t, home, "c")
			}
			login := &noidLogin{}
			s.claudeAccounts.probe = login.probe
			if pin, err := s.environmentPin(); err != nil || pin != "" {
				t.Fatalf("precondition: profile pinned %q %v", pin, err)
			}
			sel, err := s.selectTerminalClaudeAccount("claude", "", false, "")
			if err != nil || sel != (claudeSelection{}) {
				t.Fatalf("first launch of an unpinned profile: %+v %v", sel, err)
			}
			if prefix, err := mobileLaunchArgs("claude", sel); err != nil || !slices.Equal(prefix, []string{"claude"}) {
				t.Fatalf("first launch command %v %v", prefix, err)
			}
			if login.calls != 0 {
				t.Errorf("unpinned launch probed the login %d times", login.calls)
			}
		})
	}
}

// Deleting the owner's card and then logging the owner in again restores
// every entry at once, without restarting anything; a login of another
// identity in between is refused.
func TestNoidDeleteThenLoginAgainRestoresLaunch(t *testing.T) {
	home := noidHome(t)
	s, account, probe := noidEnvironment(t, home, "b", noidOwnerB)
	if _, err := s.deleteClaudeAccount(t.Context(), account.ID); err != nil {
		t.Fatal(err)
	}
	probe.set(noidOwnerA, false)
	for _, entry := range noidEntries[:3] {
		if sel, err := entry.launch(s); err == nil {
			t.Fatalf("%s: started on %+v while A is logged in", entry.name, sel)
		}
	}
	probe.set(noidOwnerB, false)
	for _, entry := range noidEntries[:3] {
		sel, err := entry.launch(s)
		if err != nil {
			t.Fatalf("%s: owner B logged in again, still refused: %v", entry.name, err)
		}
		noidExpectCarries(t, entry.name, sel, noidOwnerB)
	}
}

func noidProfileDigest(t *testing.T, profile string) map[string]string {
	t.Helper()
	digest := map[string]string{}
	_ = filepath.WalkDir(profile, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			digest[path] = "unreadable"
			return nil
		}
		sum := sha256.Sum256(data)
		digest[path] = hex.EncodeToString(sum[:])
		return nil
	})
	return digest
}

// Two environments on one PC. Deleting A's account and logging B (the other
// environment's owner) into A's directory refuses A's launches and changes
// nothing in B: B's files, its account and what its launches carry.
func TestNoidOtherEnvironmentCannotChangeOwnership(t *testing.T) {
	home := noidHome(t)
	a, accountA, loginA := noidEnvironment(t, home, "a", noidOwnerA)
	b, accountB, _ := noidEnvironment(t, home, "b", noidOwnerB)
	before := noidProfileDigest(t, b.profile)
	if _, err := a.deleteClaudeAccount(t.Context(), accountA.ID); err != nil {
		t.Fatal(err)
	}
	loginA.set(noidOwnerB, false)
	for _, entry := range noidEntries {
		// A conversation already bound to A's own identity may start: it
		// carries A, and the guest launcher refuses B's login.
		if sel, err := entry.launch(a); err == nil && sel.Subject != noidOwnerA.subject() {
			t.Errorf("A %s: started on %+v with B's login", entry.name, sel)
		}
	}
	if after := noidProfileDigest(t, b.profile); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Errorf("environment B changed while A refused B's login")
	}
	sel, err := b.selectTerminalClaudeAccount("claude", "", false, "")
	if err != nil || sel.ID != accountB.ID {
		t.Fatalf("B's own launch: %+v %v", sel, err)
	}
	noidExpectCarries(t, "B", sel, noidOwnerB)
}

// A reading that started before a conflict withdrew the owner, and returns
// after it, must not mark the owner ready again: the conflict read the login
// more recently. A reading that starts later restores the owner.
func TestNoidOlderReadingCannotRestoreWithdrawnOwner(t *testing.T) {
	for _, kind := range r3Kinds {
		t.Run(kind, func(t *testing.T) {
			f := newR3Fixture(t, kind, true)
			ctx := t.Context()
			guest := f.owner.guestID()
			// An account refresh reads A, then waits.
			h := f.probe.holdNext(r3Owner)
			call := f.s.claudeAccounts.claim(f.owner.ID)
			refreshed := make(chan struct{})
			go func() {
				defer close(refreshed)
				f.s.runClaudeRefresh(ctx, f.owner.ID, guest, call, false)
			}()
			select {
			case <-h.entered:
			case <-time.After(10 * time.Second):
				t.Fatal("refresh never reached the probe")
			}
			// B logs in from this session; its check withdraws A.
			f.probe.setTruth(r3Intruder)
			state := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOld), connection: r3ConnOld}
			f.tick(ctx, &state)
			if status := f.ownerStatus(); status != "changed" {
				t.Fatalf("precondition: real conflict left A %q", status)
			}
			close(h.release)
			<-refreshed
			if status := f.ownerStatus(); status == "ready" {
				t.Errorf("an older reading of A restored A after the newer conflict")
			}
			if sel, err := f.s.selectClaudeAccount(f.owner.ID, false, ""); err == nil {
				t.Errorf("A can take new work while B is logged in: %+v", sel)
			}
			// A logs in again; a reading that starts now restores A.
			f.probe.setTruth(r3Owner)
			call = f.s.claudeAccounts.claim(f.owner.ID)
			f.s.runClaudeRefresh(ctx, f.owner.ID, guest, call, false)
			if status := f.ownerStatus(); status != "ready" {
				t.Errorf("a newer reading of A did not restore A: %q", status)
			}
			if _, err := f.s.selectClaudeAccount(f.owner.ID, false, ""); err != nil {
				t.Errorf("A cannot take new work after logging in again: %v", err)
			}
		})
	}
}

// The hint that shows the session's own verified identity is accepted
// without a probe. That acceptance is ordered like any confirmation: an
// older check of another conversation in the same environment, returning B
// afterwards, does not withdraw A or stop either session.
func TestNoidFastPathAcceptanceOrdersOtherSessions(t *testing.T) {
	for _, kind := range r3Kinds {
		t.Run(kind, func(t *testing.T) {
			f := newR3Fixture(t, kind, true)
			ctx := t.Context()
			old := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOld), connection: r3ConnOld}
			h, done := f.startHeld(ctx, &old, r3Intruder)
			f.probe.setTruth(r3Owner)
			// The conversation moves to a new terminal; its monitor sees A.
			next := f.switchTerminal(r3ConnNew)
			newer := codeLoginObservation{current: r3Hint("3", r3Owner, r3ConnNew), connection: r3ConnNew}
			calls := f.probe.callCount()
			f.tick(ctx, &newer)
			if newer.stamp != "3" || f.probe.callCount() != calls {
				t.Fatalf("precondition: A was not accepted from the hint (stamp %q, probes %d→%d)", newer.stamp, calls, f.probe.callCount())
			}
			f.finish(h, done)
			f.expectOwnerUsable("after the older check returned B")
			r3ExpectLive(t, "serving terminal", next, r3ConnNew, f.owner.ID)
		})
	}
}

// A conflict withdraws A; a later hint of A alone does not restore A
// without reading the directory, and the reading that follows does.
func TestNoidWithdrawnOwnerIsReadAgain(t *testing.T) {
	for _, kind := range r3Kinds {
		t.Run(kind, func(t *testing.T) {
			f := newR3Fixture(t, kind, true)
			ctx := t.Context()
			f.probe.setTruth(r3Intruder)
			state := codeLoginObservation{current: r3Hint("2", r3Intruder, r3ConnOld), connection: r3ConnOld}
			f.tick(ctx, &state)
			if f.ownerStatus() != "changed" {
				t.Fatalf("precondition: conflict did not withdraw A")
			}
			// The login is A again; the hint shows A.
			f.probe.setTruth(r3Owner)
			f.reconnect(r3ConnNew)
			calls := f.probe.callCount()
			next := codeLoginObservation{current: r3Hint("3", r3Owner, r3ConnNew), connection: r3ConnNew}
			f.tick(ctx, &next)
			if f.probe.callCount() == calls {
				t.Errorf("withdrawn owner accepted from the hint without reading the login")
			}
			if status := f.ownerStatus(); status != "ready" {
				t.Errorf("reading A after the conflict did not restore A: %q", status)
			}
		})
	}
}

// ---- property ---------------------------------------------------------------

// Random orders of logins (owner, the other environment's owner, a
// stranger, signed out), failing checks, deleting the owner's card, logging
// the owner in again and launches through every entry, in two environments
// that share one PC. After every launch:
//   - a launch that starts carries exactly the environment's pinned owner,
//     and is bound to no other account (one task, one confirmed account);
//   - with the card deleted, a launch without a stored identity starts only
//     while the login is the owner and the check succeeds;
//   - while the owner is logged in and the check works, a new task starts
//     (allowed work is not refused);
//   - nothing in the other environment changed.
//
// HAVEN_NOID_SEED (default 20261216), HAVEN_NOID_RUNS (default 200 per
// kind), HAVEN_NOID_STEPS (default 30), HAVEN_NOID_ONLY (one seed).
type noidWorld struct {
	t       *testing.T
	rng     *rand.Rand
	envs    [2]*noidWorldEnv
	trace   []string
	failure string
}

type noidWorldEnv struct {
	name    string
	s       *Server
	owner   claudeGuestSnapshot
	login   *noidLogin
	truth   claudeGuestSnapshot
	fail    bool
	deleted bool
	ownIDs  map[string]bool
}

func (w *noidWorld) logf(format string, args ...any) {
	w.trace = append(w.trace, fmt.Sprintf(format, args...))
}

func (w *noidWorld) violate(format string, args ...any) {
	if w.failure == "" {
		w.failure = fmt.Sprintf("step %d: ", len(w.trace)) + fmt.Sprintf(format, args...)
	}
}

func newNoidWorld(t *testing.T, kind string, seed int64) *noidWorld {
	home := noidHome(t)
	w := &noidWorld{t: t, rng: rand.New(rand.NewSource(seed))}
	for i, id := range []string{"a", "b"} {
		owner := []claudeGuestSnapshot{noidOwnerA, noidOwnerB}[i]
		var s *Server
		var account claudeAccount
		var login *noidLogin
		if kind == "main" && i == 0 {
			// The main profile: one managed account pinned at its first save.
			s = testServer(t)
			account = claudeAccount{ID: strings.Repeat("a", 24), Email: owner.Email, Organization: owner.Organization, Source: "managed", Status: "ready", Enabled: true}
			if err := s.saveClaudeAccounts(claudeAccountList{Accounts: []claudeAccount{account}}); err != nil {
				t.Fatal(err)
			}
			login = &noidLogin{reading: owner}
			s.claudeAccounts.probe = login.probe
		} else {
			s, account, login = noidEnvironment(t, home, id, owner)
		}
		if pin, err := s.environmentPin(); err != nil || pin != owner.subject() {
			t.Fatalf("precondition: %s pinned to %q %v", id, pin, err)
		}
		w.envs[i] = &noidWorldEnv{name: strings.ToUpper(id), s: s, owner: owner, login: login, truth: owner, ownIDs: map[string]bool{account.ID: true}}
	}
	return w
}

func (e *noidWorldEnv) apply() { e.login.set(e.truth, e.fail) }

func (w *noidWorld) step() {
	i := w.rng.Intn(2)
	e, other := w.envs[i], w.envs[1-i]
	before := noidProfileDigest(w.t, other.s.profile)
	switch r := w.rng.Intn(10); {
	case r < 3:
		e.truth = []claudeGuestSnapshot{e.owner, other.owner, noidStranger, {}}[w.rng.Intn(4)]
		e.apply()
		w.logf("%s login → %s", e.name, noidWho(e.truth))
	case r < 4:
		e.fail = !e.fail
		e.apply()
		w.logf("%s identity check fails=%v", e.name, e.fail)
	case r < 5:
		list := e.accounts(w)
		if len(list.Accounts) == 0 {
			w.logf("%s has no card to delete", e.name)
			break
		}
		_, err := e.s.deleteClaudeAccount(w.t.Context(), list.Accounts[0].ID)
		e.deleted = e.deleted || err == nil
		w.logf("%s delete card: %v", e.name, err)
	default:
		w.launch(e)
	}
	if after := noidProfileDigest(w.t, other.s.profile); fmt.Sprint(after) != fmt.Sprint(before) {
		w.violate("%s changed while %s ran a step", other.name, e.name)
	}
}

func (e *noidWorldEnv) accounts(w *noidWorld) claudeAccountList {
	e.s.claudeAccounts.mu.Lock()
	defer e.s.claudeAccounts.mu.Unlock()
	list, err := e.s.loadClaudeAccounts()
	if err != nil {
		w.violate("%s account list: %v", e.name, err)
	}
	return list
}

func noidWho(reading claudeGuestSnapshot) string { return noidWhoSubject(reading.subject()) }

func noidWhoSubject(subject string) string {
	switch subject {
	case noidOwnerA.subject():
		return "A"
	case noidOwnerB.subject():
		return "B"
	case noidStranger.subject():
		return "C"
	case "":
		return "signed out"
	}
	return "?"
}

func (w *noidWorld) launch(e *noidWorldEnv) {
	n := w.rng.Intn(len(noidEntries))
	entry := noidEntries[n]
	if entry.name == "resume conversation saved for another identity" {
		// "Another identity" is the other environment's owner.
		entry.launch = func(s *Server) (claudeSelection, error) {
			return s.pinnedLaunch(claudeSelection{GuestID: "default", Subject: w.envs[0].owner.subject()})
		}
		if e == w.envs[0] {
			entry.launch = func(s *Server) (claudeSelection, error) {
				return s.pinnedLaunch(claudeSelection{GuestID: "default", Subject: w.envs[1].owner.subject()})
			}
		}
	}
	sel, err := entry.launch(e.s)
	w.logf("%s launch via %s (login %s, fails=%v, card deleted=%v) → identity %s, account %q, error %v", e.name, entry.name, noidWho(e.truth), e.fail, e.deleted, noidWhoSubject(sel.Subject), sel.ID, err)
	list := e.accounts(w)
	cardKept := slices.ContainsFunc(list.Accounts, func(a claudeAccount) bool { return a.subject() == e.owner.subject() })
	if err == nil {
		if sel.Subject != e.owner.subject() {
			w.violate("%s %s started on identity %q, not the pinned owner", e.name, entry.name, sel.Subject)
		}
		if sel.ID != "" && !e.ownIDs[sel.ID] {
			w.violate("%s %s bound to account %s of nobody in this environment", e.name, entry.name, sel.ID)
		}
		if prefix, perr := mobileLaunchArgs("claude", sel); perr != nil || !slices.Contains(prefix, "ACCOUNT_SUBJECT="+e.owner.subject()) {
			w.violate("%s %s command %v does not carry the owner", e.name, entry.name, prefix)
		}
		noIdentity := entry.name == "resume conversation saved without identity" || !cardKept && entry.name != "resume conversation saved for another identity"
		if noIdentity && (e.truth.subject() != e.owner.subject() || e.fail) {
			w.violate("%s %s started without the owner logged in (login %s, check fails=%v)", e.name, entry.name, noidWho(e.truth), e.fail)
		}
		return
	}
	if entry.name == "new task or terminal" && e.truth.subject() == e.owner.subject() && !e.fail {
		w.violate("%s owner logged in and the check works, yet a new task was refused: %v", e.name, err)
	}
}

func TestNoidLaunchProperty(t *testing.T) {
	base := r3EnvInt("HAVEN_NOID_SEED", 20261216)
	runs := r3EnvInt("HAVEN_NOID_RUNS", 200)
	steps := int(r3EnvInt("HAVEN_NOID_STEPS", 30))
	var seeds []int64
	if only := os.Getenv("HAVEN_NOID_ONLY"); only != "" {
		n, err := strconv.ParseInt(only, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		seeds = []int64{n}
	} else {
		for i := int64(0); i < runs; i++ {
			seeds = append(seeds, base+i)
		}
	}
	for _, kind := range r3Kinds {
		t.Run(kind, func(t *testing.T) {
			failed := 0
			for _, seed := range seeds {
				var failure string
				var trace []string
				t.Run(strconv.FormatInt(seed, 10), func(t *testing.T) {
					w := newNoidWorld(t, kind, seed)
					for n := 0; n < steps && w.failure == ""; n++ {
						w.step()
					}
					failure, trace = w.failure, w.trace
				})
				if failure != "" {
					failed++
					if failed <= 3 {
						t.Errorf("seed %d: %s\n  replay: HAVEN_NOID_ONLY=%d\n  trace:\n    %s", seed, failure, seed, strings.Join(trace, "\n    "))
					}
				}
			}
			t.Logf("noid launch property / %s: %d of %d seeds failed (%d steps each)", kind, failed, len(seeds), steps)
		})
	}
}
