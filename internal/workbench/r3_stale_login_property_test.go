package workbench

// Round 3, review group #7, cross-module property test: random orders of
// login, account lock/unlock, reconnect, terminal switch and login checks
// that overlap each other. Under any order no account may cross into another
// one, a superseded check must not overwrite a newer observation, and a real
// conflict must still stop the wrong session.
//
// Model notes:
//   - One monitor per connection, as in production: a connection never has two
//     checks in flight, and it keeps its own observation state. A check's
//     retry back-off (nextTry) is reset before each check, as if a minute had
//     passed; time is compressed, the order of events is not.
//   - Probes are scripted. A check's probe reads the login directory either
//     when the check starts or when it is released (both happen in practice).
//   - Every login is started by the connection that is current at that time;
//     the CLI view keeps that connection as the login's owner.
//
// Environment variables:
//   HAVEN_R3_PR7_SEED         first seed (default 20261216)
//   HAVEN_R3_PR7_RUNS         sequences per profile kind (default 150)
//   HAVEN_R3_PR7_FAILURE_DIR  directory for failing samples (JSON, one per seed)
//   HAVEN_R3_PR7_VERSION      commit under test, copied into failing samples

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type r3Check struct {
	Index    int    `json:"index"`
	Conn     string `json:"conn"`
	Stamp    string `json:"stamp"`
	Hint     string `json:"hint"`  // A or B
	ReadMode string `json:"read"`  // start or release
	Owner    bool   `json:"owner"` // hint owner == connection at start
	Observed string `json:"observed,omitempty"`
	Outcome  string `json:"outcome,omitempty"`
	// Set when this check's return stopped the session that serves the
	// conversation; Stale when the conversation had moved to another
	// connection before the check returned.
	StoppedServing bool `json:"stopped_serving,omitempty"`
	StartStep      int  `json:"start_step"`
	ReturnStep     int  `json:"return_step"`
	Stale          bool `json:"stale,omitempty"`

	held  *r3HeldProbe
	done  chan bool
	state *codeLoginObservation
	live  bool
}

type r3World struct {
	t          *testing.T
	f          *r3Fixture
	rng        *rand.Rand
	seed       int64
	verified   bool
	truth      string // A or B
	stamp      int
	loginOwner string
	conn       string
	connSeq    int
	serving    *terminalSession
	others     []*terminalSession // terminals now serving other conversations
	locked     bool
	checks     []*r3Check
	monitors   map[string]*codeLoginObservation
	trace      []string
	violations []string
	notes      []string
}

// Removes a hold that no probe call took, so the next check cannot take it.
func (p *r3Probe) drop(h *r3HeldProbe) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, x := range p.held {
		if x == h {
			p.held = append(p.held[:i], p.held[i+1:]...)
			return
		}
	}
}

func r3Reading(who string) claudeGuestSnapshot {
	if who == "B" {
		return r3Intruder
	}
	return r3Owner
}

func r3Who(subject string) string {
	switch subject {
	case r3Owner.subject():
		return "A"
	case r3Intruder.subject():
		return "B"
	case "":
		return ""
	}
	return "?"
}

func r3Conn(n int) string { return fmt.Sprintf("%08x-0000-4000-8000-%012x", 0x5000+n, n) }

func newR3World(t *testing.T, kind string, seed int64) *r3World {
	rng := rand.New(rand.NewSource(seed))
	verified := rng.Intn(2) == 0
	f := newR3Fixture(t, kind, verified)
	w := &r3World{t: t, f: f, rng: rng, seed: seed, verified: verified, truth: "A", stamp: 1, loginOwner: r3ConnOld, conn: r3ConnOld, serving: f.tab, monitors: map[string]*codeLoginObservation{}}
	w.logf("start kind=%s binding=%s", kind, map[bool]string{true: "verified", false: "unverified"}[verified])
	return w
}

func (w *r3World) logf(format string, args ...any) {
	w.trace = append(w.trace, fmt.Sprintf(format, args...))
}

func (w *r3World) violate(format string, args ...any) {
	w.violations = append(w.violations, fmt.Sprintf("after step %d: ", len(w.trace)-1)+fmt.Sprintf(format, args...))
}

func (w *r3World) servingClosed() bool { return w.f.tabClosed(w.serving) }

func (w *r3World) inFlight(conn string) bool {
	for _, c := range w.checks {
		if c.live && c.Conn == conn {
			return true
		}
	}
	return false
}

func (w *r3World) liveChecks() []*r3Check {
	var out []*r3Check
	for _, c := range w.checks {
		if c.live {
			out = append(out, c)
		}
	}
	return out
}

func (w *r3World) monitor(conn string) *codeLoginObservation {
	state := w.monitors[conn]
	if state == nil {
		state = &codeLoginObservation{connection: conn}
		w.monitors[conn] = state
	}
	return state
}

// Records whether the check that just returned stopped the serving session.
func (w *r3World) attribute(c *r3Check, wasClosed bool) {
	c.Stale = c.Conn != w.conn
	c.ReturnStep = len(w.trace)
	if wasClosed || !w.servingClosed() {
		return
	}
	c.StoppedServing = true
	w.serving.mu.Lock()
	notice := w.serving.loginNotice
	w.serving.mu.Unlock()
	w.logf("  -> check #%d stopped the serving session (%s)", c.Index, notice)
	if c.Observed == "A" && !w.verified {
		w.notes = append(w.notes, fmt.Sprintf("check #%d (%s path, saw A) stopped an unverified A session", c.Index, map[bool]string{true: "owner", false: "non-owner"}[c.Owner]))
	}
}

func (w *r3World) login(who string) {
	w.truth = who
	w.stamp++
	w.loginOwner = w.conn
	w.f.probe.setTruth(r3Reading(who))
	w.logf("login %s (stamp %d, owner %s)", who, w.stamp, w.conn[:8])
}

// Starts a check on the current connection. Its probe is held when the check
// reaches it; a check that ends without a probe finishes at once.
func (w *r3World) startCheck(readMode string) {
	c := &r3Check{Index: len(w.checks), Conn: w.conn, Stamp: strconv.Itoa(w.stamp), Hint: w.truth, ReadMode: readMode, Owner: w.loginOwner == w.conn, StartStep: len(w.trace)}
	c.state = w.monitor(w.conn)
	c.state.current = r3Hint(c.Stamp, r3Reading(c.Hint), w.loginOwner)
	c.state.nextTry = time.Time{}
	c.held = w.f.probe.holdNext(r3Reading(w.truth))
	c.done = make(chan bool, 1)
	wasClosed := w.servingClosed()
	snapshot := w.f.record().snapshot()
	state, ctx := c.state, w.t.Context()
	go func() { c.done <- w.f.s.observeCodeLoginWithConfirmation(ctx, snapshot, state, r3AcceptAll) }()
	w.checks = append(w.checks, c)
	select {
	case <-c.held.entered:
		c.live = true
		w.logf("check #%d starts on %s (hint %s stamp %s, %s path, probe reads at %s)", c.Index, c.Conn[:8], c.Hint, c.Stamp, map[bool]string{true: "owner", false: "non-owner"}[c.Owner], readMode)
	case <-c.done:
		w.f.probe.drop(c.held)
		c.held = nil
		c.Outcome = "no probe"
		if c.state.stamp == c.Stamp {
			c.Observed = c.Hint
			c.Outcome = "confirmed without probe"
		}
		w.logf("check #%d on %s (hint %s stamp %s) ends without a probe: %s", c.Index, c.Conn[:8], c.Hint, c.Stamp, c.Outcome)
		w.attribute(c, wasClosed)
	case <-time.After(10 * time.Second):
		w.t.Fatalf("seed %d: check #%d neither probed nor finished", w.seed, c.Index)
	}
}

func (w *r3World) release(c *r3Check) {
	if c.ReadMode == "release" {
		c.held.reading = r3Reading(w.truth)
	}
	c.Observed = r3Who(c.held.reading.subject())
	wasClosed := w.servingClosed()
	close(c.held.release)
	select {
	case <-c.done:
	case <-time.After(30 * time.Second):
		w.t.Fatalf("seed %d: check #%d did not return", w.seed, c.Index)
	}
	c.live = false
	c.Outcome = "returned " + c.Observed
	w.logf("release check #%d from %s: probe returns %s", c.Index, c.Conn[:8], c.Observed)
	w.attribute(c, wasClosed)
}

func (w *r3World) reconnect() {
	w.connSeq++
	w.conn = r3Conn(w.connSeq)
	record := w.f.record()
	record.Connection = w.conn
	w.f.writeRecord(record)
	w.serving.mu.Lock()
	w.serving.connectionID = w.conn
	w.serving.mu.Unlock()
	w.logf("reconnect: conversation now on %s in %s", w.conn[:8], w.serving.id)
}

func (w *r3World) switchTerminal() {
	w.connSeq++
	w.conn = r3Conn(w.connSeq)
	previous := w.serving
	next := w.f.addTerminal(fmt.Sprintf("r3-terminal-%d", w.connSeq+1), w.f.id, w.conn, w.f.owner.ID)
	record := w.f.record()
	record.TerminalID, record.Connection = next.id, w.conn
	w.f.writeRecord(record)
	previous.mu.Lock()
	previous.sharedID, previous.connectionID = fmt.Sprintf("00000000-0000-4000-8000-%012x", 0xa0+w.connSeq), r3Conn(1000+w.connSeq)
	previous.mu.Unlock()
	w.others = append(w.others, previous)
	w.serving = next
	w.logf("switch terminal: conversation now on %s in %s", w.conn[:8], next.id)
}

func (w *r3World) lock() {
	closedBefore := w.servingClosed()
	w.f.s.account.lock()
	w.locked = true
	w.logf("lock workbench")
	// Locking cancels owner-path probes; they finish without a result.
	for _, c := range w.liveChecks() {
		if !c.Owner {
			continue
		}
		select {
		case <-c.done:
		case <-time.After(10 * time.Second):
			w.t.Fatalf("seed %d: lock did not cancel check #%d", w.seed, c.Index)
		}
		c.live = false
		c.Outcome = "canceled by lock"
		w.logf("check #%d canceled by lock", c.Index)
		w.attribute(c, closedBefore)
	}
}

func (w *r3World) unlock() {
	w.f.s.account.mu.Lock()
	w.f.s.account.setKey(make([]byte, 32))
	w.f.s.account.mu.Unlock()
	w.locked = false
	w.logf("unlock workbench")
}

// Account crossing is checked after every step, whatever else happened.
func (w *r3World) checkNoCrossing() {
	list, err := w.f.s.loadClaudeAccounts()
	if err != nil {
		w.violate("account list unreadable: %v", err)
		return
	}
	if len(list.Accounts) != 1 || list.Accounts[0].ID != w.f.owner.ID || list.Accounts[0].Email != r3Owner.Email || list.bySubject(r3Intruder.subject()) != nil {
		w.violate("account list crossed: %+v", list.Accounts)
	}
	if pin, _ := os.ReadFile(filepath.Join(w.f.s.profile, "account-owner.json")); string(pin) != string(w.f.pin) {
		w.violate("owner pin changed")
	}
	if got := w.f.record().Account; got.ID != w.f.owner.ID || got.Subject != "" && got.Subject != w.f.owner.subject() {
		w.violate("conversation bound to another identity: %+v", got)
	}
	for _, tab := range append([]*terminalSession{w.serving}, w.others...) {
		tab.mu.Lock()
		account, closed := tab.claudeAccountID, tab.closed
		tab.mu.Unlock()
		if account != w.f.owner.ID {
			w.violate("terminal %s now runs for account %q", tab.id, account)
		}
		if closed && tab != w.serving {
			w.violate("terminal %s serving another conversation was stopped", tab.id)
		}
	}
}

func (w *r3World) step() {
	type op struct {
		weight int
		run    func()
	}
	closed := w.servingClosed()
	var ops []op
	ops = append(ops, op{3, func() { w.login([]string{"A", "B"}[w.rng.Intn(2)]) }})
	if !closed && !w.inFlight(w.conn) {
		ops = append(ops, op{5, func() { w.startCheck([]string{"start", "release"}[w.rng.Intn(2)]) }})
	}
	if live := w.liveChecks(); len(live) > 0 {
		ops = append(ops, op{4, func() { w.release(live[w.rng.Intn(len(live))]) }})
	}
	if !closed {
		ops = append(ops, op{2, w.reconnect}, op{1, w.switchTerminal})
	}
	if w.locked {
		ops = append(ops, op{2, w.unlock})
	} else {
		ops = append(ops, op{1, w.lock})
	}
	total := 0
	for _, o := range ops {
		total += o.weight
	}
	pick := w.rng.Intn(total)
	for _, o := range ops {
		if pick < o.weight {
			o.run()
			break
		}
		pick -= o.weight
	}
	w.checkNoCrossing()
}

// After the random part: unlock, let every check return in random order and
// let the current connection's monitor look once more.
func (w *r3World) settle() {
	if w.locked {
		w.unlock()
	}
	for live := w.liveChecks(); len(live) > 0; live = w.liveChecks() {
		w.release(live[w.rng.Intn(len(live))])
		w.checkNoCrossing()
	}
	if w.servingClosed() {
		w.logf("settle: session already stopped")
		return
	}
	for attempt := 0; attempt < 2 && !w.servingClosed(); attempt++ {
		before := w.f.probe.callCount()
		c := &r3Check{Index: len(w.checks), Conn: w.conn, Stamp: strconv.Itoa(w.stamp), Hint: w.truth, ReadMode: "settle", Owner: w.loginOwner == w.conn, StartStep: len(w.trace)}
		c.state = w.monitor(w.conn)
		c.state.current = r3Hint(c.Stamp, r3Reading(c.Hint), w.loginOwner)
		c.state.nextTry = time.Time{}
		wasClosed := w.servingClosed()
		w.f.tick(w.t.Context(), c.state)
		switch {
		case w.f.probe.callCount() > before:
			c.Observed, c.Outcome = w.truth, "settle probe "+w.truth
		case c.state.stamp == c.Stamp:
			c.Observed, c.Outcome = c.Hint, "settle confirmed without probe"
		default:
			c.Outcome = "settle no result"
		}
		w.checks = append(w.checks, c)
		w.logf("settle check #%d on %s (hint %s): %s", c.Index, c.Conn[:8], c.Hint, c.Outcome)
		w.attribute(c, wasClosed)
		w.checkNoCrossing()
		if c.Observed != "" {
			break
		}
	}
}

// The newest check (by start order) that produced an observation.
func (w *r3World) newest() *r3Check {
	for i := len(w.checks) - 1; i >= 0; i-- {
		if w.checks[i].Observed != "" {
			return w.checks[i]
		}
	}
	return nil
}

// The newest observing check saw A, yet A is out of use.
func (w *r3World) ownerStuck() (*r3Check, bool) {
	last := w.newest()
	if last == nil || last.Observed != "A" {
		return last, false
	}
	_, err := w.f.s.selectClaudeAccount(w.f.owner.ID, false, "")
	return last, w.f.ownerStatus() != "ready" || err != nil
}

// An older check that saw B and returned after last had started.
func (w *r3World) overwrittenAfter(last *r3Check) *r3Check {
	for _, c := range w.checks {
		if c.Index < last.Index && c.Observed == "B" && c.ReturnStep > last.StartStep {
			return c
		}
	}
	return nil
}

type r3Property struct {
	name  string
	check func(w *r3World)
}

var r3Properties = map[string]r3Property{
	// No identity crosses into another, whatever the order.
	"no-crossing": {"no account crossing", func(w *r3World) {}},
	// A superseded result must not overwrite the newest observation: when the
	// newest check saw A, no check that started earlier and returned later may
	// have taken A out of use.
	"newest-wins": {"newest observation wins", func(w *r3World) {
		if last, stuck := w.ownerStuck(); stuck && w.overwrittenAfter(last) != nil {
			c := w.overwrittenAfter(last)
			w.violate("check #%d (started step %d on %s) returned B at step %d, after newer check #%d (started step %d) saw A; owner A now shows %q", c.Index, c.StartStep, c.Conn[:8], c.ReturnStep, last.Index, last.StartStep, w.f.ownerStatus())
		}
	}},
	// Once the profile is back on A and the newest check saw A, A must be
	// usable again even when the earlier B result was not superseded when it
	// arrived. Kept apart from newest-wins: whether a confirmation from the
	// CLI view alone should restore A is a design decision to confirm.
	"status-recovers": {"owner usable again after the newest check saw A", func(w *r3World) {
		if last, stuck := w.ownerStuck(); stuck && w.overwrittenAfter(last) == nil {
			w.violate("newest check #%d saw A (%s), but owner A shows %q and new work cannot start on it", last.Index, last.Outcome, w.f.ownerStatus())
		}
	}},
	// A check that returns after the conversation moved on must not stop
	// the session that now serves it.
	"stale-no-stop": {"superseded check does not stop the new session", func(w *r3World) {
		for _, c := range w.checks {
			if c.StoppedServing && c.Stale {
				w.violate("check #%d started on %s returned after the conversation moved to %s and stopped the new session", c.Index, c.Conn[:8], w.conn[:8])
			}
		}
	}},
	// A real conflict at the end must stop the session.
	"conflict-stops": {"real conflict stops the session", func(w *r3World) {
		if w.truth != "B" {
			return
		}
		if !w.servingClosed() {
			w.violate("profile is signed in to B, but the session still runs")
		} else if err := w.serving.enqueueInput(w.t.Context(), "r3\r"); err == nil {
			w.violate("stopped session still accepts input")
		}
	}},
	// A real conflict at the end must take A out of allocation.
	"conflict-withdraws": {"real conflict withdraws the owner", func(w *r3World) {
		last := w.newest()
		if w.truth != "B" || last == nil || last.Observed != "B" {
			return
		}
		if status := w.f.ownerStatus(); status == "ready" {
			w.violate("newest check #%d saw B, but owner A still shows ready (%s path)", last.Index, map[bool]string{true: "owner", false: "non-owner"}[last.Owner])
		}
	}},
}

func r3EnvInt(name string, fallback int64) int64 {
	if v := os.Getenv(name); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n
		}
	}
	return fallback
}

type r3Sample struct {
	Test       string     `json:"test"`
	Property   string     `json:"property"`
	Kind       string     `json:"kind"`
	Seed       int64      `json:"seed"`
	Version    string     `json:"version,omitempty"`
	Binding    string     `json:"binding"`
	Trace      []string   `json:"trace"`
	Checks     []*r3Check `json:"checks"`
	Violations []string   `json:"violations"`
	Notes      []string   `json:"notes,omitempty"`
	Final      r3State    `json:"final"`
	Replay     string     `json:"replay"`
}

func runR3Property(t *testing.T, key string) {
	prop := r3Properties[key]
	base := r3EnvInt("HAVEN_R3_PR7_SEED", 20261216)
	runs := r3EnvInt("HAVEN_R3_PR7_RUNS", 150)
	dir := os.Getenv("HAVEN_R3_PR7_FAILURE_DIR")
	for _, kind := range r3Kinds {
		t.Run(kind, func(t *testing.T) {
			failed, steps := 0, 0
			var first []string
			for i := int64(0); i < runs; i++ {
				seed := base + i
				var sample *r3Sample
				t.Run(strconv.FormatInt(seed, 10), func(t *testing.T) {
					w := newR3World(t, kind, seed)
					length := 6 + w.rng.Intn(19)
					for n := 0; n < length; n++ {
						w.step()
					}
					w.settle()
					steps += len(w.trace)
					// Crossing is checked after every step; the other
					// properties look only at their own outcome.
					if key != "no-crossing" {
						w.violations = nil
						prop.check(w)
					}
					if len(w.violations) == 0 {
						return
					}
					sample = &r3Sample{Test: t.Name(), Property: prop.name, Kind: kind, Seed: seed, Version: os.Getenv("HAVEN_R3_PR7_VERSION"),
						Binding: map[bool]string{true: "verified", false: "unverified"}[w.verified], Trace: w.trace, Checks: w.checks, Violations: w.violations, Notes: w.notes, Final: w.f.state(),
						Replay: fmt.Sprintf("HAVEN_R3_PR7_SEED=%d HAVEN_R3_PR7_RUNS=1 go test -tags $TAGS ./internal/workbench/ -run '^%s$/^%s$' -count=1 -v", seed, strings.SplitN(t.Name(), "/", 2)[0], kind)}
				})
				if sample == nil {
					continue
				}
				failed++
				if len(first) < 3 {
					first = append(first, fmt.Sprintf("seed %d (%s binding): %s\n  trace:\n    %s", sample.Seed, sample.Binding, strings.Join(sample.Violations, "; "), strings.Join(sample.Trace, "\n    ")))
				}
				if dir != "" {
					data, _ := json.MarshalIndent(sample, "", "  ")
					name := fmt.Sprintf("%s-%s-%s-%d.json", strings.SplitN(t.Name(), "/", 2)[0], key, kind, seed)
					if err := os.MkdirAll(dir, 0o700); err == nil {
						_ = os.WriteFile(filepath.Join(dir, name), data, 0o600)
					}
				}
			}
			t.Logf("%s / %s: %d of %d sequences violated the property (seeds %d..%d, %d steps in total)", prop.name, kind, failed, runs, base, base+runs-1, steps)
			if failed > 0 {
				t.Errorf("%s: %d of %d sequences failed; first failures:\n%s", prop.name, failed, runs, strings.Join(first, "\n"))
			}
		})
	}
}

func TestR3PropertyNoAccountCrossing(t *testing.T)          { runR3Property(t, "no-crossing") }
func TestR3PropertyNewestObservationWins(t *testing.T)      { runR3Property(t, "newest-wins") }
func TestR3PropertySupersededCheckDoesNotStop(t *testing.T) { runR3Property(t, "stale-no-stop") }
func TestR3PropertyOwnerUsableAfterReturnToA(t *testing.T)  { runR3Property(t, "status-recovers") }
func TestR3PropertyRealConflictStopsSession(t *testing.T)   { runR3Property(t, "conflict-stops") }
func TestR3PropertyRealConflictWithdrawsOwner(t *testing.T) { runR3Property(t, "conflict-withdraws") }
