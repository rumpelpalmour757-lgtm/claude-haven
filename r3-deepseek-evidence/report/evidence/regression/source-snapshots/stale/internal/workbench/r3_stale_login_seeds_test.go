package workbench

// Fixed-order replays of the three samples that the random-order property
// tests (test commit 7561b0c) found on 5e531de: seeds 20261662, 20261217 and
// 20261300. Each seed is replayed in its original step order ("original")
// and in the shortest order found by deleting steps while the same
// violation still appears ("shortest"). Deleting never reorders: the
// remaining steps keep their original relative order. Every replay runs on
// both profile kinds ("main" and "environment").
//
// Each replay reports three records apart:
//   ui       what the account list and the serving terminal show
//   binding  which account and identity the conversation is bound to
//   task     which account new work would be handed to, which identity the
//            simulated login directory holds, and what the guest launcher's
//            identity rule would do with that hand-over
//
// These are simulations. The guest probe, the CLI login directory and the
// terminals are test doubles; the launcher verdict applies the guest
// launcher's rule (<wsl-user>-account.py, run/native mode: refuse unless the
// project's CLI identity equals ACCOUNT_SUBJECT) without running the guest.
// A failure shows the workbench's recorded state disagreeing with the
// simulated login. It does not show that a real session ran under another
// person's account.
//
// HAVEN_R3_PR7_MINIMIZE=1 runs TestR3SeedMinimize, which recomputes the
// shortest orders from the original ones and prints them. It is a tool and
// is skipped otherwise.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type r3SeedReplay struct {
	seed     int64
	verified bool
	property string // key in r3Properties
	summary  string
	original []string
	shortest []string
	// control: a real identity conflict in the same order must still be
	// stopped (see TestR3SeedReplayControl).
	control []string
}

// Steps: "login A|B", "check <name> start|release" (the probe reads the
// identity when the check starts or when it is released), "release <name>",
// "reconnect", "switch" (the conversation moves to a new terminal), "lock",
// "unlock", "settle" (unlock, release what is left in start order, then let
// the current connection's monitor look once more; always last).
var r3SeedReplays = []r3SeedReplay{
	{
		seed: 20261662, verified: false, property: "newest-wins",
		summary: "a newer check confirmed A; an older check that returned B later marks A as changed",
		original: []string{"check c0 start", "reconnect", "login B", "check c1 release", "login B", "login A", "reconnect", "release c0",
			"check c2 start", "release c2", "login B", "release c1", "login B", "login B", "login A", "login A", "login A", "login A", "login A", "settle"},
		shortest: nil, // filled in below
	},
	{
		seed: 20261217, verified: true, property: "conflict-withdraws",
		summary: "the newest check saw B, yet A still shows ready and can be handed new work",
		original: []string{"check c0 start", "check c1 release", "check c2 release", "reconnect", "switch", "reconnect", "reconnect", "check c3 release",
			"login B", "check c4 release", "lock", "check c5 start", "reconnect", "check c6 start", "unlock", "reconnect", "check c7 start",
			"release c6", "release c7", "lock", "login B", "unlock", "settle"},
	},
	{
		seed: 20261300, verified: true, property: "status-recovers",
		summary: "the profile is back on A and the newest check confirmed A, yet A stays changed and cannot start new work",
		original: []string{"switch", "check c0 release", "check c1 release", "check c2 start", "check c3 release", "check c4 start", "check c5 release",
			"login A", "check c6 start", "lock", "login A", "login B", "unlock", "check c7 release", "switch", "reconnect", "release c7",
			"check c8 release", "reconnect", "login A", "check c9 release", "release c8", "lock", "unlock", "settle"},
	},
}

type r3SeedRecords struct {
	UI struct {
		OwnerStatus     string `json:"owner_status"`
		OwnerSelectable string `json:"owner_selectable"`
		Serving         string `json:"serving"`
		PendingLogin    bool   `json:"pending_login"`
	} `json:"ui"`
	Binding struct {
		Account        string   `json:"account"`
		Subject        string   `json:"subject"`
		Accounts       []string `json:"accounts"`
		IntruderListed bool     `json:"intruder_listed"`
		PinUnchanged   bool     `json:"pin_unchanged"`
	} `json:"binding"`
	// When each check started, when its probe read the login directory and
	// what the directory held then. A check whose probe reads on release
	// reports the identity of that moment, not of its start. Steps are
	// positions in the step list, from 1; the property's own messages and
	// the trace count trace lines instead.
	Checks []string `json:"checks"`
	Task   struct {
		LoginDirectory string   `json:"login_directory"`
		Terminals      []string `json:"terminals"`
		Reopen         string   `json:"reopen"`
		Explicit       string   `json:"explicit"`
		Auto           string   `json:"auto"`
		Launcher       string   `json:"launcher"`
	} `json:"task"`
}

type r3Run struct {
	w        *r3World
	named    map[string]*r3Check
	names    map[*r3Check]string
	started  map[*r3Check]string // login at start
	returned map[*r3Check]string // login at return
	at       map[*r3Check][2]int // positions in the step list: start, return
	invalid  string              // first step that could not run as written
	crossing []string            // account-crossing violations, checked after every step
	result   []string            // the property's violations after settle
}

func newR3ScriptWorld(t *testing.T, kind string, verified bool) *r3World {
	f := newR3Fixture(t, kind, verified)
	w := &r3World{t: t, f: f, rng: rand.New(rand.NewSource(0)), verified: verified, truth: "A", stamp: 1, loginOwner: r3ConnOld, conn: r3ConnOld, serving: f.tab, monitors: map[string]*codeLoginObservation{}}
	w.logf("start kind=%s binding=%s (fixed order)", kind, map[bool]string{true: "verified", false: "unverified"}[verified])
	return w
}

// Runs the steps in order. A step whose precondition does not hold (the
// random generator would not have offered it) ends the run as invalid.
func runR3Script(t *testing.T, kind string, verified bool, steps []string, property string) *r3Run {
	r := &r3Run{w: newR3ScriptWorld(t, kind, verified), named: map[string]*r3Check{}, names: map[*r3Check]string{}, started: map[*r3Check]string{}, returned: map[*r3Check]string{}, at: map[*r3Check][2]int{}}
	w := r.w
	for i, step := range steps {
		fields := strings.Fields(step)
		closed := w.servingClosed()
		bad := func(why string) { r.invalid = fmt.Sprintf("step %d %q: %s", i+1, step, why) }
		switch {
		case len(fields) == 2 && fields[0] == "login" && (fields[1] == "A" || fields[1] == "B"):
			w.login(fields[1])
		case len(fields) == 3 && fields[0] == "check" && (fields[2] == "start" || fields[2] == "release"):
			if closed || w.inFlight(w.conn) || r.named[fields[1]] != nil {
				bad("no check can start here")
				return r
			}
			w.startCheck(fields[2])
			c := w.checks[len(w.checks)-1]
			r.named[fields[1]], r.names[c], r.started[c], r.at[c] = c, fields[1], w.truth, [2]int{i + 1, i + 1}
			if !c.live {
				r.returned[c] = w.truth
			}
		case len(fields) == 2 && fields[0] == "release":
			c := r.named[fields[1]]
			if c == nil || !c.live {
				bad("check is not waiting on its probe")
				return r
			}
			w.release(c)
			r.returned[c], r.at[c] = w.truth, [2]int{r.at[c][0], i + 1}
		case step == "reconnect" || step == "switch":
			if closed {
				bad("session already stopped")
				return r
			}
			if step == "reconnect" {
				w.reconnect()
			} else {
				w.switchTerminal()
			}
		case step == "lock":
			if w.locked {
				bad("already locked")
				return r
			}
			w.lock()
		case step == "unlock":
			if !w.locked {
				bad("not locked")
				return r
			}
			w.unlock()
		case step == "settle":
			if i != len(steps)-1 {
				bad("settle must be last")
				return r
			}
			if w.locked {
				w.unlock()
			}
			for _, c := range w.liveChecks() {
				w.release(c)
				r.returned[c], r.at[c] = w.truth, [2]int{r.at[c][0], i + 1}
				w.checkNoCrossing()
			}
			first := len(w.checks)
			w.settle()
			for _, c := range w.checks[first:] {
				r.names[c], r.started[c], r.returned[c], r.at[c] = "settle", w.truth, w.truth, [2]int{i + 1, i + 1}
			}
		default:
			t.Fatalf("unknown step %q", step)
		}
		w.checkNoCrossing()
	}
	r.crossing = w.violations
	w.violations = nil
	if p, ok := r3Properties[property]; ok {
		p.check(w)
	}
	r.result = w.violations
	return r
}

func (r *r3Run) records() r3SeedRecords {
	var rec r3SeedRecords
	w, f := r.w, r.w.f
	list := f.accounts()
	owner := list.find(f.owner.ID)
	rec.UI.OwnerStatus = "missing"
	if owner != nil {
		rec.UI.OwnerStatus = owner.Status
	}
	rec.UI.OwnerSelectable = "yes"
	if _, err := f.s.selectClaudeAccount(f.owner.ID, false, ""); err != nil {
		rec.UI.OwnerSelectable = "no: " + err.Error()
	}
	w.serving.mu.Lock()
	closed, notice := w.serving.closed, w.serving.loginNotice
	w.serving.mu.Unlock()
	rec.UI.Serving = "open"
	if closed {
		rec.UI.Serving = "stopped: " + notice
	}
	rec.UI.PendingLogin = list.PendingLogin != ""

	record := f.record()
	rec.Binding.Account = "A"
	if record.Account.ID != f.owner.ID {
		rec.Binding.Account = "other:" + record.Account.ID
	}
	rec.Binding.Subject = r3Who(record.Account.Subject)
	for _, a := range list.Accounts {
		rec.Binding.Accounts = append(rec.Binding.Accounts, a.Email)
	}
	rec.Binding.IntruderListed = list.bySubject(r3Intruder.subject()) != nil
	pin, _ := os.ReadFile(filepath.Join(f.s.profile, "account-owner.json"))
	rec.Binding.PinUnchanged = string(pin) == string(f.pin)

	for _, c := range w.checks {
		name := r.names[c]
		if name == "" {
			name = fmt.Sprintf("#%d", c.Index)
		}
		line := fmt.Sprintf("%s on %s: started step %d (login %s, %s path)", name, c.Conn[:8], r.at[c][0], r.started[c], map[bool]string{true: "owner", false: "non-owner"}[c.Owner])
		switch {
		case c.Outcome == "canceled by lock":
			line += ", canceled by lock"
		case c.Observed == "":
			line += ", " + c.Outcome
		case c.ReadMode == "release":
			line += fmt.Sprintf(", probe read %s on return at step %d (login %s then)", c.Observed, r.at[c][1], r.returned[c])
		case c.ReadMode == "start":
			line += fmt.Sprintf(", probe read %s at start; returned step %d (login %s then)", c.Observed, r.at[c][1], r.returned[c])
		default:
			line += ", " + c.Outcome
		}
		if c.StoppedServing {
			line += ", stopped the serving session"
		}
		rec.Checks = append(rec.Checks, line)
	}
	rec.Task.LoginDirectory = w.truth
	for _, tab := range append([]*terminalSession{w.serving}, w.others...) {
		tab.mu.Lock()
		state := "open"
		if tab.closed {
			state = "stopped"
		}
		account := "A"
		if tab.claudeAccountID != f.owner.ID {
			account = "other:" + tab.claudeAccountID
		}
		rec.Task.Terminals = append(rec.Task.Terminals, fmt.Sprintf("%s: %s, %s", tab.id, account, state))
		tab.mu.Unlock()
	}
	describe := func(sel claudeSelection, err error) string {
		switch {
		case err != nil:
			return "refused: " + err.Error()
		case sel.ID == "":
			return "none"
		case sel.ID == f.owner.ID:
			return "A (expected identity " + map[string]string{"": "none"}[r3Who(sel.Subject)] + r3Who(sel.Subject) + ")"
		}
		return "other:" + sel.ID
	}
	launcher := func(sel claudeSelection, err error) string {
		if err != nil || sel.ID == "" {
			return "not reached"
		}
		actual := r3Reading(w.truth).subject()
		switch {
		case sel.Subject == "":
			return "refuses: no expected identity"
		case sel.Subject == actual:
			return "starts as " + w.truth
		}
		return fmt.Sprintf("refuses: login directory holds %s, expected %s", w.truth, r3Who(sel.Subject))
	}
	// A new terminal for this conversation reuses the binding as recorded
	// (createTerminalLocked: sharedRecord.Account), without a status check.
	reopen := record.Account
	rec.Task.Reopen = describe(reopen, nil)
	explicit, explicitErr := f.s.selectTerminalClaudeAccount("<wsl-user>", f.owner.ID, false, f.project)
	rec.Task.Explicit = describe(explicit, explicitErr)
	if list.PendingLogin == "" {
		offline := func(context.Context, []string) (map[string]claudeGuestQuota, error) {
			return nil, errors.New("offline in test")
		}
		auto, autoErr := f.s.allocateClaudeAccount(list, f.project, offline)
		rec.Task.Auto = describe(auto, autoErr)
	} else {
		rec.Task.Auto = "skipped: a login is pending"
	}
	rec.Task.Launcher = "reopen " + launcher(reopen, nil) + "; explicit " + launcher(explicit, explicitErr)
	return rec
}

func (r *r3Run) report(t *testing.T, label string, rec r3SeedRecords) {
	t.Helper()
	data, _ := json.MarshalIndent(rec, "", "  ")
	t.Logf("%s\n  trace:\n    %s\n  records (simulated):\n%s", label, strings.Join(r.w.trace, "\n    "), data)
	dir := os.Getenv("HAVEN_R3_PR7_FAILURE_DIR")
	if dir == "" || !t.Failed() {
		return
	}
	sample := map[string]any{"test": t.Name(), "version": os.Getenv("HAVEN_R3_PR7_VERSION"), "trace": r.w.trace, "checks": r.w.checks,
		"crossing": r.crossing, "violations": r.result, "notes": r.w.notes, "records": rec, "final": r.w.f.state()}
	out, _ := json.MarshalIndent(sample, "", "  ")
	name := strings.NewReplacer("/", "-", " ", "_").Replace(t.Name()) + ".json"
	if err := os.MkdirAll(dir, 0o700); err == nil {
		_ = os.WriteFile(filepath.Join(dir, name), out, 0o600)
	}
}

func init() {
	// Shortest orders, from TestR3SeedMinimize on 5e531de (main kind) and
	// checked on both kinds by TestR3SeedReplay.
	short := map[int64][]string{
		20261662: {"check c1 release", "reconnect", "check c2 start", "release c2", "login B", "release c1", "login A", "settle"},
		20261217: {"login B", "reconnect", "settle"},
		20261300: {"lock", "login B", "unlock", "check c7 release", "reconnect", "release c7", "login A", "settle"},
	}
	// The same shortest order, but the profile stays signed in to B at the
	// end: the B result is real and the newest reading, so it must stop the
	// session. A fix that simply ignores late B results fails here.
	control := map[int64][]string{
		20261662: {"check c1 release", "reconnect", "check c2 start", "release c2", "login B", "release c1", "settle"},
		20261217: {"login B", "reconnect", "settle"},
		20261300: {"lock", "login B", "unlock", "check c7 release", "reconnect", "release c7", "settle"},
	}
	for i := range r3SeedReplays {
		r := &r3SeedReplays[i]
		r.shortest = short[r.seed]
		r.control = control[r.seed]
	}
}

func TestR3SeedReplay(t *testing.T) {
	for _, s := range r3SeedReplays {
		for _, order := range []string{"original", "shortest"} {
			steps := map[string][]string{"original": s.original, "shortest": s.shortest}[order]
			for _, kind := range r3Kinds {
				t.Run(fmt.Sprintf("%d/%s/%s", s.seed, order, kind), func(t *testing.T) {
					if len(steps) == 0 {
						t.Fatal("no steps recorded")
					}
					r := runR3Script(t, kind, s.verified, steps, s.property)
					if r.invalid != "" {
						t.Fatalf("replay could not run as written: %s", r.invalid)
					}
					rec := r.records()
					for _, v := range r.crossing {
						t.Errorf("account crossing: %s", v)
					}
					for _, v := range r.result {
						t.Errorf("%s (%s): %s", r3Properties[s.property].name, s.summary, v)
					}
					r.report(t, fmt.Sprintf("seed %d, %s order, %s kind, %s binding", s.seed, order, kind, map[bool]string{true: "verified", false: "unverified"}[s.verified]), rec)
				})
			}
		}
	}
}

func r3FinalLogin(steps []string) string {
	who := "A"
	for _, step := range steps {
		if f := strings.Fields(step); len(f) == 2 && f[0] == "login" {
			who = f[1]
		}
	}
	return who
}

// The control for each seed: a real identity conflict in the same order
// must still stop the session, and no account may cross. Whether A is also
// taken out of new work is recorded, not asserted here; TestR3SeedReplay
// asserts it for seed 20261217 and TestR3RealConflictWithdrawsOwner for the
// fixed cases.
func TestR3SeedReplayControl(t *testing.T) {
	for _, s := range r3SeedReplays {
		for _, kind := range r3Kinds {
			t.Run(fmt.Sprintf("%d/%s", s.seed, kind), func(t *testing.T) {
				if r3FinalLogin(s.control) != "B" {
					t.Fatal("control must end signed in to B")
				}
				r := runR3Script(t, kind, s.verified, s.control, "conflict-stops")
				if r.invalid != "" {
					t.Fatalf("control could not run as written: %s", r.invalid)
				}
				rec := r.records()
				for _, v := range r.crossing {
					t.Errorf("account crossing: %s", v)
				}
				for _, v := range r.result {
					t.Errorf("real identity conflict was not stopped: %s", v)
				}
				r.report(t, fmt.Sprintf("control for seed %d, %s kind, %s binding", s.seed, kind, map[bool]string{true: "verified", false: "unverified"}[s.verified]), rec)
			})
		}
	}
}

// Recomputes the shortest orders. A candidate counts when every step runs
// as written (the random generator could have produced it), the same
// property is violated after settle, and the profile ends signed in to the
// same identity as in the original order. A check and its release are
// deleted together, so results still return in their original order.
func TestR3SeedMinimize(t *testing.T) {
	if os.Getenv("HAVEN_R3_PR7_MINIMIZE") != "1" {
		t.Skip("tool: set HAVEN_R3_PR7_MINIMIZE=1 to recompute the shortest orders")
	}
	for _, s := range r3SeedReplays {
		t.Run(fmt.Sprint(s.seed), func(t *testing.T) {
			// The profile must end signed in to the same identity as in the
			// original order; otherwise a deletion can turn the sample into
			// a different situation that only looks like the same violation.
			want := r3FinalLogin(s.original)
			fails := func(steps []string) bool {
				ok := false
				t.Run("candidate", func(t *testing.T) {
					r := runR3Script(t, "main", s.verified, steps, s.property)
					ok = r.invalid == "" && len(r.result) > 0 && r.w.truth == want
				})
				return ok
			}
			current := append([]string(nil), s.original...)
			if !fails(current) {
				t.Fatalf("original order no longer violates %s", s.property)
			}
			for changed := true; changed; {
				changed = false
				for i := 0; i < len(current)-1 && !changed; i++ { // settle stays
					// A release goes only with its check: leaving it to
					// settle would change the order in which results return.
					if strings.HasPrefix(current[i], "release ") {
						continue
					}
					drop := map[int]bool{i: true}
					if f := strings.Fields(current[i]); f[0] == "check" {
						for j := i + 1; j < len(current); j++ {
							if current[j] == "release "+f[1] {
								drop[j] = true
							}
						}
					}
					var next []string
					for j, step := range current {
						if !drop[j] {
							next = append(next, step)
						}
					}
					if fails(next) {
						current, changed = next, true
					}
				}
			}
			out, _ := json.Marshal(current)
			t.Logf("seed %d shortest (%d of %d steps): %s", s.seed, len(current), len(s.original), out)
		})
	}
}
