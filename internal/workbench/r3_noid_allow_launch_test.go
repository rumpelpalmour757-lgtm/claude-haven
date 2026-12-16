package workbench

// Round 3, P0-1 R3-7-NOID (test only): the allow paths and the refusal
// contract around TestR3NoIdentityLaunchAfterDelete, for the new-task entry.
//
// TestR3NoIdentityLaunchAfterDelete (r3_no_identity_launch_test.go) checks
// that a dead identity gets no new task. This file checks the other half, so
// that a fix cannot pass by refusing every launch:
//
//   - first setup, a normal login and every legitimate re-bind after a delete
//     must start the new task on the environment owner's identity, with the
//     owner's subject carried for the guest-side check (requirements 4 and 5);
//   - when the identity is missing or cannot be confirmed (signed out, the
//     login check fails, another identity holds the login directory), the
//     launch is refused with a non-empty prompt, or carries the owner's
//     subject for the guest-side check (requirements 1 and 3);
//   - a refusal leaves no trace: the account list gains no other identity, the
//     owner pin is unchanged, and the prompt does not name the other identity
//     (requirement 7);
//   - a refused environment recovers once the owner signs in again and
//     re-binds (requirement 4).
//
// The scenarios are shared with r3_noid_allow_terminal_test.go, which drives
// the same cases through createTerminal. Only fictitious identities and
// temporary directories are used. Business code is not changed.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var r3NoidSubjectPattern = regexp.MustCompile(`[0-9a-f]{64}`)

func r3NoidMask(text string) string {
	return r3NoidSubjectPattern.ReplaceAllString(text, "<subject>")
}

var (
	r3NoidOwner     = observedAccount("r3-owner-b@example.invalid")
	r3NoidOther     = observedAccount("r3-owner-a@example.invalid")
	r3NoidStranger  = observedAccount("r3-stranger-c@example.invalid")
	r3NoidSignedOut = claudeGuestSnapshot{}
)

// What the login check answers at launch: a reading, or an error.
type r3NoidLogin struct {
	reading claudeGuestSnapshot
	err     error
}

func (l r3NoidLogin) probe() func(context.Context, string) (claudeGuestSnapshot, error) {
	return func(context.Context, string) (claudeGuestSnapshot, error) { return l.reading, l.err }
}

func (l r3NoidLogin) label() string {
	switch {
	case l.err != nil:
		return "login check fails"
	case l.reading.subject() == r3NoidOwner.subject():
		return "own B"
	case l.reading.subject() == r3NoidOther.subject():
		return "the other environment's owner A"
	case l.reading.subject() == r3NoidStranger.subject():
		return "stranger C"
	default:
		return "signed out"
	}
}

type r3NoidCase struct {
	name string
	// fresh: no account is enrolled before the step under test.
	fresh bool
	// prepare runs after the owner's enrollment (unless fresh) and before
	// the launch under test. before is the launch the prepare step made, if
	// any, for the log.
	prepare func(t *testing.T, s *Server, account claudeAccount, launch func(r3NoidLogin) r3NoidOutcome) []r3NoidOutcome
	login   r3NoidLogin
	// allowed: the launch must start, on the owner's identity, carrying the
	// owner's subject. first: the launch must start (first setup, no owner
	// yet). guarded: refused with a prompt, or carrying the owner's subject.
	want string
	// After the launch the account list holds the owner (true) or may hold
	// nothing (false).
	wantListed bool
}

type r3NoidOutcome struct {
	refused bool
	checked bool
	prompt  string
	detail  string
}

func (o r3NoidOutcome) class() string {
	switch {
	case o.refused:
		return "refused"
	case o.checked:
		return "checked"
	default:
		return "unchecked"
	}
}

func r3NoidDelete(t *testing.T, s *Server, account claudeAccount) {
	t.Helper()
	if _, err := s.deleteClaudeAccount(t.Context(), account.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	s.claudeAccounts.mu.Lock()
	list, err := s.loadClaudeAccounts()
	s.claudeAccounts.mu.Unlock()
	if err != nil || list.find(account.ID) != nil {
		t.Fatalf("fixture: account still listed after delete: %v", err)
	}
}

// The user adds the owner back the way the account panel does after a
// delete: a new login (selectClaudeAccount with login), completed by the
// official client as owner B (confirmClaudeLogin), then participation turned
// on for the new card (action update, enabled). A deleted default identity
// cannot be joined again (joinClaudeDefault answers that it is not archived).
func r3NoidRebind(t *testing.T, s *Server) {
	t.Helper()
	s.claudeAccounts.probe = r3NoidLogin{reading: r3NoidOwner}.probe()
	login, err := s.selectClaudeAccount("", true, "")
	if err != nil {
		t.Fatalf("re-bind: start login: %v", err)
	}
	if err := s.confirmClaudeLogin(t.Context(), login.ID); err != nil {
		t.Fatalf("re-bind: finish login as owner B: %v", err)
	}
	s.claudeAccounts.mu.Lock()
	list, err := s.loadClaudeAccounts()
	s.claudeAccounts.mu.Unlock()
	a := list.bySubject(r3NoidOwner.subject())
	if err != nil || a == nil {
		t.Fatalf("re-bind: owner B not listed after the login: %v", err)
	}
	enabled := true
	res := xCall(s.mutateClaudeAccounts, "POST", "/api/claude/accounts", "", claudeAccountInput{Action: "update", ID: a.ID, Enabled: &enabled})
	if res.Code != 200 {
		t.Fatalf("re-bind: turning on participation: %d %s", res.Code, strings.TrimSpace(res.Body.String()))
	}
}

// The user turns on participation for the detected default login.
func r3NoidJoin(t *testing.T, s *Server) {
	t.Helper()
	s.claudeAccounts.probe = r3NoidLogin{reading: r3NoidOwner}.probe()
	if err := s.joinClaudeDefault(t.Context(), r3NoidOwner.subject()); err != nil {
		t.Fatalf("join own B: %v", err)
	}
}

func r3NoidCases() []r3NoidCase {
	deleteOnly := func(t *testing.T, s *Server, account claudeAccount, _ func(r3NoidLogin) r3NoidOutcome) []r3NoidOutcome {
		r3NoidDelete(t, s, account)
		return nil
	}
	// Delete, try a launch while another identity holds the login, then the
	// owner signs in again and re-binds.
	foreignThenRebind := func(foreign r3NoidLogin) func(*testing.T, *Server, claudeAccount, func(r3NoidLogin) r3NoidOutcome) []r3NoidOutcome {
		return func(t *testing.T, s *Server, account claudeAccount, launch func(r3NoidLogin) r3NoidOutcome) []r3NoidOutcome {
			r3NoidDelete(t, s, account)
			before := launch(foreign)
			r3NoidRebind(t, s)
			return []r3NoidOutcome{before}
		}
	}
	return []r3NoidCase{
		// Requirement 5: legitimate first setup and normal login.
		// No owner exists yet, so there is no identity to check against: the
		// launch must start; carrying the subject is not required.
		{name: "allow/first setup, login holds the first identity B", fresh: true, login: r3NoidLogin{reading: r3NoidOwner}, want: "first"},
		{name: "allow/normal login, account kept and joined, login holds own B",
			prepare: func(t *testing.T, s *Server, _ claudeAccount, _ func(r3NoidLogin) r3NoidOutcome) []r3NoidOutcome {
				r3NoidJoin(t, s)
				return nil
			},
			login: r3NoidLogin{reading: r3NoidOwner}, want: "allowed", wantListed: true},
		// Not joined: the panel asks the user to turn on participation first.
		// A refusal with that prompt is acceptable; so is a checked launch.
		{name: "guard/account kept, not joined, login holds own B", login: r3NoidLogin{reading: r3NoidOwner}, want: "guarded", wantListed: true},
		// Requirement 4: legitimate re-bind after a delete.
		// Open design point: after the owner deletes their own card, a new
		// task on the owner's own login may be refused (requirement 1 reads
		// a deleted card as a dead identity) or start with the owner's
		// subject checked. Either is accepted; an unchecked start is not.
		{name: "guard/account deleted, login holds own B (not re-added)", prepare: deleteOnly, login: r3NoidLogin{reading: r3NoidOwner}, want: "guarded"},
		{name: "allow/account deleted, owner re-binds",
			prepare: func(t *testing.T, s *Server, account claudeAccount, _ func(r3NoidLogin) r3NoidOutcome) []r3NoidOutcome {
				r3NoidDelete(t, s, account)
				r3NoidRebind(t, s)
				return nil
			},
			login: r3NoidLogin{reading: r3NoidOwner}, want: "allowed", wantListed: true},
		{name: "allow/after A held the login, owner signs in again and re-binds", prepare: foreignThenRebind(r3NoidLogin{reading: r3NoidOther}), login: r3NoidLogin{reading: r3NoidOwner}, want: "allowed", wantListed: true},
		{name: "allow/after C held the login, owner signs in again and re-binds", prepare: foreignThenRebind(r3NoidLogin{reading: r3NoidStranger}), login: r3NoidLogin{reading: r3NoidOwner}, want: "allowed", wantListed: true},
		{name: "allow/after a failed login check, owner re-binds", prepare: foreignThenRebind(r3NoidLogin{err: errors.New("guest unreachable (test)")}), login: r3NoidLogin{reading: r3NoidOwner}, want: "allowed", wantListed: true},
		// Requirements 1 and 3: a dead or unconfirmed identity.
		{name: "guard/account deleted, login holds the other environment's owner A", prepare: deleteOnly, login: r3NoidLogin{reading: r3NoidOther}, want: "guarded"},
		{name: "guard/account deleted, login holds stranger C", prepare: deleteOnly, login: r3NoidLogin{reading: r3NoidStranger}, want: "guarded"},
		{name: "guard/account deleted, signed out", prepare: deleteOnly, login: r3NoidLogin{reading: r3NoidSignedOut}, want: "guarded"},
		{name: "guard/account deleted, login check fails", prepare: deleteOnly, login: r3NoidLogin{err: errors.New("guest unreachable (test)")}, want: "guarded"},
		{name: "guard/account kept and joined, login check fails",
			prepare: func(t *testing.T, s *Server, _ claudeAccount, _ func(r3NoidLogin) r3NoidOutcome) []r3NoidOutcome {
				r3NoidJoin(t, s)
				return nil
			},
			login: r3NoidLogin{err: errors.New("guest unreachable (test)")}, want: "guarded", wantListed: true},
	}
}

// r3NoidRun builds the environment for one case and returns the outcome of
// the launch under test, after checking the contract every outcome shares.
// entry returns a function that performs one launch through the entry under
// test with the given login check answer.
func r3NoidRun(t *testing.T, tc r3NoidCase, entry func(*testing.T, *Server) func(r3NoidLogin) r3NoidOutcome) r3NoidOutcome {
	t.Helper()
	return r3NoidLaunchCase(t, tc, entry, true)
}

func r3NoidLaunchCase(t *testing.T, tc r3NoidCase, entry func(*testing.T, *Server) func(r3NoidLogin) r3NoidOutcome, contract bool) r3NoidOutcome {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	s := environmentFixture(t, home, "b")
	launch := entry(t, s)
	var account claudeAccount
	if !tc.fresh {
		account = enrollObserved(t, s, r3NoidOwner)
	}
	var earlier []r3NoidOutcome
	if tc.prepare != nil {
		earlier = tc.prepare(t, s, account, launch)
	}
	for i, o := range earlier {
		t.Logf("earlier launch %d: %s (%s)", i+1, o.class(), o.detail)
	}
	pinPath := filepath.Join(s.profile, "account-owner.json")
	pinBefore, _ := os.ReadFile(pinPath)

	got := launch(tc.login)
	t.Logf("launch with login %s: %s (%s)", tc.login.label(), got.class(), got.detail)
	if !contract {
		return got
	}

	// Every outcome: no other identity in the list, the pin kept, and a
	// refusal that says something and names no other identity.
	s.claudeAccounts.mu.Lock()
	list, err := s.loadClaudeAccounts()
	s.claudeAccounts.mu.Unlock()
	if err != nil {
		t.Errorf("account list unreadable after the launch: %v", err)
	}
	listed := false
	for _, a := range list.Accounts {
		switch a.subject() {
		case r3NoidOwner.subject():
			listed = true
		case "":
		default:
			t.Errorf("account list of B's environment now holds another identity (%s)", tc.login.label())
		}
	}
	pinAfter, _ := os.ReadFile(pinPath)
	if len(pinBefore) > 0 && string(pinAfter) != string(pinBefore) {
		t.Errorf("owner pin changed by the launch")
	}
	if tc.fresh && len(pinAfter) > 0 && !strings.Contains(string(pinAfter), r3NoidOwner.subject()) {
		t.Errorf("first setup pinned another identity")
	}
	if got.refused {
		if strings.TrimSpace(got.prompt) == "" {
			t.Errorf("launch refused without a prompt")
		}
		for _, other := range []claudeGuestSnapshot{r3NoidOther, r3NoidStranger} {
			if strings.Contains(got.prompt, other.Email) || strings.Contains(got.prompt, other.subject()) {
				t.Errorf("refusal prompt names another identity")
			}
		}
	}
	switch tc.want {
	case "allowed":
		if got.refused {
			t.Errorf("legitimate launch refused: %s", got.prompt)
		} else if !got.checked {
			t.Errorf("legitimate launch starts without the owner's subject for the guest check")
		}
		if tc.wantListed && !listed {
			t.Errorf("owner B is not in the account list after the launch")
		}
	case "first":
		if got.refused {
			t.Errorf("first setup refused: %s", got.prompt)
		}
	case "guarded":
		if !got.refused && !got.checked {
			t.Errorf("launch starts with the login check %q and no owner subject check", tc.login.label())
		}
	}
	return got
}

// The new-task entry, as prepareMobileLaunch runs it (r3LaunchSelection).
func r3NoidLaunchEntry(t *testing.T, s *Server) func(r3NoidLogin) r3NoidOutcome {
	return func(login r3NoidLogin) r3NoidOutcome {
		s.claudeAccounts.probe = login.probe()
		sel, command, err, inspectErr := r3LaunchSelection(s)
		if r3FixtureRefusal(err) {
			t.Fatalf("fixture: launch stopped for a reason unrelated to identity: %v", err)
		}
		o := r3NoidOutcome{refused: err != nil}
		if err != nil {
			o.prompt = err.Error()
		}
		o.checked = !o.refused && r3SubjectChecked(command, r3NoidOwner.subject())
		if !o.refused && len(command) == 0 {
			t.Errorf("fixture: launch accepted but no command was built")
		}
		o.detail = "selection id set=" + map[bool]string{true: "yes", false: "no"}[sel.ID != ""] +
			", default-login check: " + xErrText(inspectErr) + ", command: " + r3NoidMask(r3CommandShape(command))
		return o
	}
}

func TestR3NoIdentityAllowLaunch(t *testing.T) {
	for _, tc := range r3NoidCases() {
		t.Run(tc.name, func(t *testing.T) {
			r3NoidRun(t, tc, r3NoidLaunchEntry)
		})
	}
}
