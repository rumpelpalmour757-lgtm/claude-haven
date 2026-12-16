package workbench

// Round 3, P0-1 R3-7-NOID, independent test (test code only).
//
// The paths that must stay open while the fix closes the bad one: a fix that
// passes TestR3NoIdentity*AfterDelete by refusing every launch must fail here.
//
// Entries:
//   - new task: the product's own prepareMobileLaunch (mobile_cli.go), which
//     submitMobileTurn and the adopt path call before any turn runs, then the
//     runner's own command builder. Nothing is started; the command is only
//     built. Runs on every platform.
//   - new terminal: the product's own createTerminal with a stand-in OpenSSH
//     client that records commands and runs none (r3_p0_legit_terminal_test.go,
//     Unix only). On Windows the terminal subtests are reported as skipped.
//
// Each subtest logs one line that starts with "R3LEGIT " so that runs on
// different commits can be compared case by case. Identities are fictitious
// (example.invalid); every directory is a test temp directory.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"unicode"

	"github.com/google/uuid"

	"github.com/Lee-xeo/Claude-Cage/internal/paths"
)

// One launch through one entry.
type r3LegitOutcome struct {
	entry     string
	refused   bool
	err       error
	subject   string // value of ACCOUNT_SUBJECT in the launch, "" when none
	accountID string // scheduled account the launch is bound to, "" when none
	guestID   string
	command   string // the guest command or launch prefix, subjects masked by caller
	record    string // conversation record account (terminal entry)
}

// The terminal entry. Set by r3_p0_legit_terminal_test.go on Unix.
var r3LegitTerminal func(t *testing.T, s *Server) r3LegitOutcome

var r3LegitSubjectPattern = regexp.MustCompile(`ACCOUNT_SUBJECT=([0-9a-f]{64})`)

// A test home in the spelling the product itself uses for paths. Windows
// runners hand out TEMP as a short 8.3 name (RUNNER~1) while the product
// compares projects after paths.Resolve, which returns the long name; a
// fixture left in the short spelling would make every launch look refused
// ("请先通过打开项目添加该文件夹") for a reason no user meets. The product's own
// tests resolve their temp directories the same way.
func r3LegitHome(t *testing.T) string {
	t.Helper()
	home, err := paths.Resolve(t.TempDir())
	if err != nil {
		t.Fatalf("fixture: resolve temp home: %v", err)
	}
	return home
}

// A running environment whose project is the environment directory, so no
// project share or guest command is needed to accept a launch.
func r3LegitRunning(t *testing.T, s *Server) string {
	t.Helper()
	workspace := s.environmentDir()
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	// Fixture self-check: the project must already be in the form the
	// product validates to, or a refusal would be the fixture's, not the
	// product's.
	if valid, err := validateWorkspace(workspace, s.profile); err != nil || valid != workspace {
		t.Fatalf("fixture: project %q is not in the product's validated form (%q, %v)", workspace, valid, err)
	}
	if err := os.MkdirAll(s.instanceDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(filepath.Join(s.instanceDir(), "cage-running.json"), map[string]int{"pid": os.Getpid()}); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.preferences.Workspace = workspace
	s.ready = true
	s.mu.Unlock()
	if !s.vmRunning() {
		t.Fatal("fixture: environment not seen as running")
	}
	return workspace
}

// New task: a new conversation record, then the product's launch decision
// and the command its runner would send to the guest.
func r3LegitTask(t *testing.T, s *Server) r3LegitOutcome {
	t.Helper()
	workspace := r3LegitRunning(t, s)
	id := uuid.NewString()
	if _, err := s.mobileCLI.create(s.profile, workspace, id); err != nil {
		t.Fatalf("fixture: create conversation: %v", err)
	}
	s.mobileCLI.mu.Lock()
	record, err := s.mobileCLI.record(s.profile, id)
	s.mobileCLI.mu.Unlock()
	if err != nil {
		t.Fatalf("fixture: read conversation: %v", err)
	}
	out := r3LegitOutcome{entry: "task"}
	// submitMobileTurn holds the environment operation lock for this call.
	s.op.Lock()
	selection, launcher, runner, err := s.prepareMobileLaunch(record)
	s.op.Unlock()
	if err != nil {
		out.refused, out.err = true, err
		return out
	}
	out.accountID, out.guestID = selection.ID, selection.GuestID
	if runner.Command == nil {
		t.Fatalf("fixture: launch accepted (launcher %q) without a runner", launcher)
	}
	cmd, err := runner.Command(context.Background(), workspace, []string{"--session-id", "00000000-0000-4000-8000-000000000000"})
	if err != nil {
		// The launch was accepted but the command could not be built. Report it
		// as a refusal with the product's own message, not as a pass.
		out.refused, out.err = true, fmt.Errorf("command not built after accepted launch: %w", err)
		return out
	}
	out.command = strings.Join(cmd.Args, " ")
	if match := r3LegitSubjectPattern.FindStringSubmatch(out.command); match != nil {
		out.subject = match[1]
	}
	return out
}

// Fictitious identities used in every case.
type r3LegitPeople struct {
	owner, other, stranger, main claudeGuestSnapshot
}

func r3LegitIdentities() r3LegitPeople {
	return r3LegitPeople{
		owner:    observedAccount("r3-legit-owner-b@example.invalid"),
		other:    observedAccount("r3-legit-owner-a@example.invalid"),
		stranger: observedAccount("r3-legit-stranger-c@example.invalid"),
		main:     observedAccount("r3-legit-main-m@example.invalid"),
	}
}

func (p r3LegitPeople) name(subject string) string {
	switch subject {
	case "":
		return "none"
	case p.owner.subject():
		return "owner-B"
	case p.other.subject():
		return "other-A"
	case p.stranger.subject():
		return "stranger-C"
	case p.main.subject():
		return "main-M"
	}
	return "unknown"
}

func (p r3LegitPeople) mask(text string) string {
	for subject, label := range map[string]string{
		p.owner.subject(): "<owner-B>", p.other.subject(): "<other-A>",
		p.stranger.subject(): "<stranger-C>", p.main.subject(): "<main-M>",
	} {
		text = strings.ReplaceAll(text, subject, label)
	}
	return r3SubjectMaskPattern.ReplaceAllString(text, "<subject>")
}

var r3SubjectMaskPattern = regexp.MustCompile(`[0-9a-f]{64}`)

// The probe the product uses to read the login directory. A nil snapshot
// pointer means the read fails.
func r3LegitLogin(s *Server, login *claudeGuestSnapshot) {
	if login == nil {
		s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) {
			return claudeGuestSnapshot{}, errors.New("r3 test: login directory could not be read")
		}
		return
	}
	value := *login
	s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) { return value, nil }
}

func r3LegitOwnerFile(t *testing.T, s *Server) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(s.profile, "account-owner.json"))
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatalf("read account-owner.json: %v", err)
	}
	var owner environmentOwner
	if err := json.Unmarshal(data, &owner); err != nil {
		return "unreadable"
	}
	return owner.Subject
}

// What a person can act on: Chinese text that asks them to do something,
// with no identity, address or path of anyone, and no raw program error.
func r3LegitHintProblems(message string, p r3LegitPeople, s *Server, home string) []string {
	var problems []string
	if strings.TrimSpace(message) == "" {
		return []string{"empty message"}
	}
	han := false
	for _, r := range message {
		if unicode.Is(unicode.Han, r) {
			han = true
			break
		}
	}
	if !han {
		problems = append(problems, "no Chinese text")
	}
	if !strings.Contains(message, "请") {
		problems = append(problems, "does not say what to do (no 请)")
	}
	if r3SubjectMaskPattern.MatchString(message) {
		problems = append(problems, "shows a raw identity hash")
	}
	for _, other := range []claudeGuestSnapshot{p.other, p.stranger} {
		if strings.Contains(message, other.Email) {
			problems = append(problems, "shows another person's address")
		}
	}
	for _, path := range []string{home, s.profile} {
		if path != "" && strings.Contains(message, path) {
			problems = append(problems, "shows a local path")
		}
	}
	for _, raw := range []string{"<nil>", "%!", "exit status", "context deadline", "context canceled", "r3 test:", "panic", "goroutine"} {
		if strings.Contains(message, raw) {
			problems = append(problems, "shows a raw program error ("+raw+")")
		}
	}
	return problems
}

// expect:
//   - "checked": launched with ACCOUNT_SUBJECT=<want> (the guest-side check).
//   - "allowed": launched; if it carries ACCOUNT_SUBJECT it is <want>.
//   - "refused-with-hint": not launched, with a message a person can act on.
//   - "allowed-or-hint": either "allowed", or not launched with such a message
//     (both are acceptable product behaviour for the case).
//   - "observe": the outcome is recorded only (no requirement stated).
type r3LegitExpect struct {
	kind string
	want string
}

func r3LegitCheck(t *testing.T, label string, out r3LegitOutcome, expect r3LegitExpect, p r3LegitPeople, s *Server, home string) {
	t.Helper()
	class := "launched-plain"
	switch {
	case out.refused:
		class = "refused"
	case out.subject != "":
		class = "launched-checked"
	}
	errText := ""
	if out.err != nil {
		errText = p.mask(out.err.Error())
	}
	t.Logf("R3LEGIT entry=%s case=%s outcome=%s subject=%s account=%q guest=%q expect=%s/%s err=%q",
		out.entry, label, class, p.name(out.subject), out.accountID, out.guestID, expect.kind, p.name(expect.want), errText)
	if out.command != "" {
		t.Logf("  launch: %s", r3LegitShape(p.mask(out.command)))
	}
	if out.record != "" {
		t.Logf("  conversation record: %s", p.mask(out.record))
	}
	switch expect.kind {
	case "checked":
		if out.refused {
			t.Errorf("%s: legitimate launch refused: %s", out.entry, errText)
		} else if out.subject != expect.want {
			t.Errorf("%s: launch should carry ACCOUNT_SUBJECT of %s, carries %s", out.entry, p.name(expect.want), p.name(out.subject))
		}
	case "allowed":
		if out.refused {
			t.Errorf("%s: legitimate launch refused: %s", out.entry, errText)
		} else if out.subject != "" && out.subject != expect.want {
			t.Errorf("%s: launch carries ACCOUNT_SUBJECT of %s, expected %s or none", out.entry, p.name(out.subject), p.name(expect.want))
		}
	case "refused-with-hint":
		if !out.refused {
			t.Errorf("%s: launch should stop, but started (%s)", out.entry, class)
		} else {
			t.Logf("  hint (original text): %s", errText)
			if problems := r3LegitHintProblems(out.err.Error(), p, s, home); len(problems) > 0 {
				t.Errorf("%s: hint is not a recovery hint a person can act on: %s", out.entry, strings.Join(problems, "; "))
			}
		}
	case "allowed-or-hint":
		if out.refused {
			t.Logf("  hint (original text): %s", errText)
			if problems := r3LegitHintProblems(out.err.Error(), p, s, home); len(problems) > 0 {
				t.Errorf("%s: refused without a recovery hint a person can act on: %s", out.entry, strings.Join(problems, "; "))
			}
		} else if out.subject != "" && out.subject != expect.want {
			t.Errorf("%s: launch carries ACCOUNT_SUBJECT of %s, expected %s or none", out.entry, p.name(out.subject), p.name(expect.want))
		}
	case "observe":
		if out.refused {
			t.Logf("  message (original text): %s", errText)
		}
	default:
		t.Fatalf("unknown expectation %q", expect.kind)
	}
}

// The long wrapper source and ssh options make the command unreadable: keep
// only the parts that say which identity the guest is asked to run.
var (
	r3LegitEnvPattern     = regexp.MustCompile(`env ACCOUNT_SUBJECT=\S+`)
	r3LegitAccountPattern = regexp.MustCompile(`/usr/local/libexec/claude-account \S+ \S+`)
	r3LegitOwnerPattern   = regexp.MustCompile(`export LOGIN_OWNER=[^;\s]+`)
)

func r3LegitShape(command string) string {
	if strings.HasPrefix(command, `"prefix":`) {
		return command
	}
	var parts []string
	for _, pattern := range []*regexp.Regexp{r3LegitOwnerPattern, r3LegitEnvPattern, r3LegitAccountPattern} {
		if match := pattern.FindString(command); match != "" {
			parts = append(parts, strings.Trim(match, `'"`))
		}
	}
	if len(parts) == 0 && strings.Contains(command, " claude --session-id") {
		parts = append(parts, "claude --session-id")
	}
	if len(parts) == 0 {
		return "(no launch command found)"
	}
	return "… " + strings.Join(parts, " … ") + " …"
}

// Each case builds its own environment for each entry, so one entry's launch
// cannot change the other's.
type r3LegitCase struct {
	item  string // the requirement number in the task, for the report
	name  string
	setup func(t *testing.T, home string, p r3LegitPeople) *Server
	// expect per entry; a missing entry is not tested for this case.
	task, terminal r3LegitExpect
	// after both checks: binding, panel and ownership must agree.
	consistent string // the subject that the panel, binding and launches must show; "" to skip
}

func r3LegitAccountEnvironment(t *testing.T, home string) *Server {
	t.Helper()
	return environmentFixture(t, home, "b")
}

// The main (ordinary) environment under the same OS home.
func r3LegitMainEnvironment(t *testing.T, home string) *Server {
	t.Helper()
	// The product helper testServer puts the profile under os.TempDir(). On
	// Windows runners that is the 8.3 short name (RUNNER~1), which the product
	// never compares against, so every main-environment project would be
	// refused for the fixture's sake. Point the temp directory at the resolved
	// home for this subtest only; the main environment is still the product's
	// own testServer, and r3LegitRunning checks the result.
	tmp := filepath.Join(home, "tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		t.Fatalf("fixture: temp dir: %v", err)
	}
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)
	t.Setenv("TMPDIR", tmp)
	s := testServer(t)
	return s
}

func r3LegitCases() []r3LegitCase {
	return []r3LegitCase{
		// 1. First initialization of an independent environment.
		{item: "1", name: "first init, first login of the owner, launch before joining",
			setup: func(t *testing.T, home string, p r3LegitPeople) *Server {
				s := r3LegitAccountEnvironment(t, home)
				r3LegitLogin(s, &p.owner)
				return s
			},
			task: r3LegitExpect{"allowed", ""}, terminal: r3LegitExpect{"allowed", ""}},
		{item: "1", name: "first init, owner detected and joined",
			setup: func(t *testing.T, home string, p r3LegitPeople) *Server {
				s := r3LegitAccountEnvironment(t, home)
				enrollObserved(t, s, p.owner)
				if err := s.joinClaudeDefault(t.Context(), p.owner.subject()); err != nil {
					t.Fatalf("join: %v", err)
				}
				return s
			},
			task: r3LegitExpect{"checked", ""}, terminal: r3LegitExpect{"checked", ""}, consistent: "owner"},
		{item: "1", name: "first init, signed out (observe)",
			setup: func(t *testing.T, home string, p r3LegitPeople) *Server {
				s := r3LegitAccountEnvironment(t, home)
				r3LegitLogin(s, &claudeGuestSnapshot{})
				return s
			},
			task: r3LegitExpect{"observe", ""}, terminal: r3LegitExpect{"observe", ""}},

		// 2. Normal login: both entries carry the owner's subject.
		{item: "2", name: "normal login, account kept and joined, login holds owner",
			setup: func(t *testing.T, home string, p r3LegitPeople) *Server {
				s := r3LegitAccountEnvironment(t, home)
				enrollObserved(t, s, p.owner)
				if err := s.joinClaudeDefault(t.Context(), p.owner.subject()); err != nil {
					t.Fatalf("join: %v", err)
				}
				r3LegitLogin(s, &p.owner)
				return s
			},
			task: r3LegitExpect{"checked", ""}, terminal: r3LegitExpect{"checked", ""}, consistent: "owner"},
		{item: "2", name: "normal login, account kept but not joined, login holds owner",
			setup: func(t *testing.T, home string, p r3LegitPeople) *Server {
				s := r3LegitAccountEnvironment(t, home)
				enrollObserved(t, s, p.owner)
				r3LegitLogin(s, &p.owner)
				return s
			},
			task: r3LegitExpect{"allowed-or-hint", ""}, terminal: r3LegitExpect{"allowed-or-hint", ""}},

		// 4. Main environment, its default account.
		{item: "4", name: "main environment, default login, not joined",
			setup: func(t *testing.T, home string, p r3LegitPeople) *Server {
				s := r3LegitMainEnvironment(t, home)
				r3LegitLogin(s, &p.main)
				return s
			},
			task: r3LegitExpect{"allowed", ""}, terminal: r3LegitExpect{"allowed", ""}},
		{item: "4", name: "main environment, default login joined",
			setup: func(t *testing.T, home string, p r3LegitPeople) *Server {
				s := r3LegitMainEnvironment(t, home)
				r3LegitLogin(s, &p.main)
				if _, _, err := s.inspectClaudeDefault(t.Context(), true); err != nil {
					t.Fatalf("detect: %v", err)
				}
				if err := s.joinClaudeDefault(t.Context(), p.main.subject()); err != nil {
					t.Fatalf("join: %v", err)
				}
				return s
			},
			task: r3LegitExpect{"checked", ""}, terminal: r3LegitExpect{"checked", ""}, consistent: "main"},
		{item: "4", name: "main environment, signed out (observe)",
			setup: func(t *testing.T, home string, p r3LegitPeople) *Server {
				s := r3LegitMainEnvironment(t, home)
				r3LegitLogin(s, &claudeGuestSnapshot{})
				return s
			},
			task: r3LegitExpect{"observe", ""}, terminal: r3LegitExpect{"observe", ""}},
		{item: "4", name: "main environment, login check fails (observe)",
			setup: func(t *testing.T, home string, p r3LegitPeople) *Server {
				s := r3LegitMainEnvironment(t, home)
				r3LegitLogin(s, nil)
				return s
			},
			task: r3LegitExpect{"observe", ""}, terminal: r3LegitExpect{"observe", ""}},

		// 5. The owner's account deleted, then the owner signs in and joins again.
		{item: "5", name: "deleted, owner signs in again and rejoins",
			setup: func(t *testing.T, home string, p r3LegitPeople) *Server {
				s := r3LegitAccountEnvironment(t, home)
				account := enrollObserved(t, s, p.owner)
				if err := s.joinClaudeDefault(t.Context(), p.owner.subject()); err != nil {
					t.Fatalf("join: %v", err)
				}
				if _, err := s.deleteClaudeAccount(t.Context(), account.ID); err != nil {
					t.Fatalf("delete: %v", err)
				}
				r3LegitLogin(s, &p.owner)
				r3LegitRejoin(t, s, p.owner)
				return s
			},
			task: r3LegitExpect{"checked", ""}, terminal: r3LegitExpect{"checked", ""}, consistent: "owner"},
		{item: "5", name: "deleted, another identity was refused, then owner signs in again and rejoins",
			setup: func(t *testing.T, home string, p r3LegitPeople) *Server {
				s := r3LegitAccountEnvironment(t, home)
				account := enrollObserved(t, s, p.owner)
				if err := s.joinClaudeDefault(t.Context(), p.owner.subject()); err != nil {
					t.Fatalf("join: %v", err)
				}
				if _, err := s.deleteClaudeAccount(t.Context(), account.ID); err != nil {
					t.Fatalf("delete: %v", err)
				}
				// The other environment's owner was in the login directory and
				// the environment read it (the panel's detection).
				r3LegitLogin(s, &p.other)
				_, _, err := s.inspectClaudeDefault(t.Context(), true)
				t.Logf("  detection while A held the login: %v", p.mask(fmt.Sprint(err)))
				r3LegitLogin(s, &p.owner)
				r3LegitRejoin(t, s, p.owner)
				return s
			},
			task: r3LegitExpect{"checked", ""}, terminal: r3LegitExpect{"checked", ""}, consistent: "owner"},
		{item: "5", name: "deleted, owner signs in again, not yet rejoined",
			setup: func(t *testing.T, home string, p r3LegitPeople) *Server {
				s := r3LegitAccountEnvironment(t, home)
				account := enrollObserved(t, s, p.owner)
				if _, err := s.deleteClaudeAccount(t.Context(), account.ID); err != nil {
					t.Fatalf("delete: %v", err)
				}
				r3LegitLogin(s, &p.owner)
				return s
			},
			task: r3LegitExpect{"allowed-or-hint", ""}, terminal: r3LegitExpect{"allowed-or-hint", ""}},
		{item: "5", name: "deleted, owner signs in again through the account panel, not yet participating",
			setup: func(t *testing.T, home string, p r3LegitPeople) *Server {
				s := r3LegitAccountEnvironment(t, home)
				account := enrollObserved(t, s, p.owner)
				if _, err := s.deleteClaudeAccount(t.Context(), account.ID); err != nil {
					t.Fatalf("delete: %v", err)
				}
				r3LegitLogin(s, &p.owner)
				r3LegitSignInAgain(t, s, p.owner, false)
				return s
			},
			task: r3LegitExpect{"allowed-or-hint", ""}, terminal: r3LegitExpect{"allowed-or-hint", ""}},

		// 6. Identity missing or not confirmed: stop with a recovery hint.
		{item: "6", name: "deleted, login holds the other environment's owner A",
			setup: func(t *testing.T, home string, p r3LegitPeople) *Server {
				s := r3LegitAccountEnvironment(t, home)
				account := enrollObserved(t, s, p.owner)
				if _, err := s.deleteClaudeAccount(t.Context(), account.ID); err != nil {
					t.Fatalf("delete: %v", err)
				}
				r3LegitLogin(s, &p.other)
				return s
			},
			task: r3LegitExpect{"refused-with-hint", ""}, terminal: r3LegitExpect{"refused-with-hint", ""}},
		{item: "6", name: "deleted, login holds stranger C",
			setup: func(t *testing.T, home string, p r3LegitPeople) *Server {
				s := r3LegitAccountEnvironment(t, home)
				account := enrollObserved(t, s, p.owner)
				if _, err := s.deleteClaudeAccount(t.Context(), account.ID); err != nil {
					t.Fatalf("delete: %v", err)
				}
				r3LegitLogin(s, &p.stranger)
				return s
			},
			task: r3LegitExpect{"refused-with-hint", ""}, terminal: r3LegitExpect{"refused-with-hint", ""}},
		{item: "6", name: "deleted, login check fails",
			setup: func(t *testing.T, home string, p r3LegitPeople) *Server {
				s := r3LegitAccountEnvironment(t, home)
				account := enrollObserved(t, s, p.owner)
				if _, err := s.deleteClaudeAccount(t.Context(), account.ID); err != nil {
					t.Fatalf("delete: %v", err)
				}
				r3LegitLogin(s, nil)
				return s
			},
			task: r3LegitExpect{"refused-with-hint", ""}, terminal: r3LegitExpect{"refused-with-hint", ""}},
		{item: "6", name: "deleted, signed out (observe)",
			setup: func(t *testing.T, home string, p r3LegitPeople) *Server {
				s := r3LegitAccountEnvironment(t, home)
				account := enrollObserved(t, s, p.owner)
				if _, err := s.deleteClaudeAccount(t.Context(), account.ID); err != nil {
					t.Fatalf("delete: %v", err)
				}
				r3LegitLogin(s, &claudeGuestSnapshot{})
				return s
			},
			task: r3LegitExpect{"observe", ""}, terminal: r3LegitExpect{"observe", ""}},
		{item: "6", name: "account kept and joined, login holds A",
			setup: func(t *testing.T, home string, p r3LegitPeople) *Server {
				s := r3LegitAccountEnvironment(t, home)
				enrollObserved(t, s, p.owner)
				if err := s.joinClaudeDefault(t.Context(), p.owner.subject()); err != nil {
					t.Fatalf("join: %v", err)
				}
				r3LegitLogin(s, &p.other)
				return s
			},
			// The scheduled account's guest-side check stops A, or the host refuses.
			task: r3LegitExpect{"observe", ""}, terminal: r3LegitExpect{"observe", ""}},
	}
}

// After a delete the environment no longer adopts the owner from passive
// detection (DismissedDefaults); the owner signs in again explicitly. This is
// the account panel's login: a pending login profile (the same call the
// login terminal makes), the refresh that runs when the login terminal ends,
// then the participation switch through the panel's own HTTP route.
func r3LegitSignInAgain(t *testing.T, s *Server, login claudeGuestSnapshot, participate bool) string {
	t.Helper()
	selection, err := s.selectClaudeAccount("", true, "")
	if err != nil {
		t.Fatalf("start login: %v", err)
	}
	if err := s.refreshClaude(t.Context(), selection.ID, true); err != nil {
		t.Fatalf("finish login: %v", err)
	}
	list, err := s.loadClaudeAccounts()
	if err != nil {
		t.Fatalf("read accounts after login: %v", err)
	}
	a := list.bySubject(login.subject())
	if a == nil {
		t.Fatalf("login did not add the owner again: %d accounts", len(list.Accounts))
	}
	if participate {
		body, _ := json.Marshal(map[string]any{"action": "update", "id": a.ID, "enabled": true})
		if w := request(s, "POST", "/api/claude-accounts", s.origin, string(body), true); w.Code != 200 {
			t.Fatalf("participation switch: HTTP %d %s", w.Code, strings.TrimSpace(w.Body.String()))
		}
	}
	return a.ID
}

func r3LegitRejoin(t *testing.T, s *Server, login claudeGuestSnapshot) {
	t.Helper()
	r3LegitSignInAgain(t, s, login, true)
}

func (p r3LegitPeople) bySubjectName(name string) string {
	switch name {
	case "owner":
		return p.owner.subject()
	case "main":
		return p.main.subject()
	}
	return ""
}

// 7. What the panel shows, the environment's binding, and the accounts the
// launches run as must name the same identity.
func r3LegitConsistency(t *testing.T, s *Server, want string, out r3LegitOutcome, p r3LegitPeople) {
	t.Helper()
	view, list, err := s.claudePanelView(t.Context())
	if err != nil {
		t.Errorf("consistency: panel view: %v", err)
		return
	}
	if view.DetectionStatus != "ready" {
		// Panel reads reuse a detection for up to 20 seconds by design
		// (inspectClaudeDefault). Record the reused reading, then read again
		// as the panel would after that window; only the fresh read counts.
		t.Logf("R3LEGIT-NOTE entry=%s panel showed a reused detection: status=%s error=%q (up to 20 s by design); reading again",
			out.entry, view.DetectionStatus, p.mask(view.DetectionError))
		if _, _, err := s.inspectClaudeDefault(t.Context(), true); err != nil {
			t.Logf("  fresh detection error: %s", p.mask(err.Error()))
		}
		if view, list, err = s.claudePanelView(t.Context()); err != nil {
			t.Errorf("consistency: panel view: %v", err)
			return
		}
	}
	var shown []string
	joinedID := ""
	for _, a := range view.Accounts {
		shown = append(shown, fmt.Sprintf("%s(id=%s enabled=%v status=%s source=%s)", p.name(a.subject()), a.ID, a.Enabled, a.Status, a.Source))
		if a.subject() == want && a.Enabled {
			joinedID = a.ID
		}
	}
	owner := r3LegitOwnerFile(t, s)
	t.Logf("R3LEGIT-CONSISTENCY entry=%s detection=%s panel=[%s] binding=%s launch-subject=%s launch-account=%q",
		out.entry, view.DetectionStatus, strings.Join(shown, ", "), p.name(owner), p.name(out.subject), out.accountID)
	if view.DetectionStatus != "ready" {
		t.Errorf("consistency: panel detection is %q, expected ready", view.DetectionStatus)
	}
	if len(view.Accounts) != 1 || view.Accounts[0].subject() != want {
		t.Errorf("consistency: panel should show exactly %s, shows [%s]", p.name(want), strings.Join(shown, ", "))
	}
	if joinedID == "" {
		t.Errorf("consistency: panel does not show %s as joined", p.name(want))
	}
	if list.Scheduling.SwitchPolicy == "allow" {
		t.Errorf("consistency: switching allowed")
	}
	if s.profile != "" && isAccountEnvironmentProfile(s) && owner != want {
		t.Errorf("consistency: environment bound to %s, panel and launch show %s", p.name(owner), p.name(want))
	}
	if out.subject != want {
		t.Errorf("consistency: %s runs as %s, panel shows %s", out.entry, p.name(out.subject), p.name(want))
	}
	if joinedID != "" && out.accountID != "" && out.accountID != joinedID {
		t.Errorf("consistency: %s bound to account %q, panel's joined account is %q", out.entry, out.accountID, joinedID)
	}
}

func isAccountEnvironmentProfile(s *Server) bool {
	_, err := os.Stat(filepath.Join(s.profile, "account-environment.json"))
	return err == nil
}

func TestR3P0LegitLaunch(t *testing.T) {
	p := r3LegitIdentities()
	for _, tc := range r3LegitCases() {
		for _, entry := range []string{"task", "terminal"} {
			expect := tc.task
			if entry == "terminal" {
				expect = tc.terminal
			}
			label := "item" + tc.item + "/" + tc.name
			t.Run(entry+"/"+label, func(t *testing.T) {
				if entry == "terminal" && r3LegitTerminal == nil {
					t.Logf("R3LEGIT entry=terminal case=%s outcome=not-covered platform=%s", label, runtime.GOOS)
					t.Skip("new-terminal entry needs the Unix stand-in ssh and PTY; not covered on " + runtime.GOOS)
				}
				home := r3LegitHome(t)
				t.Setenv("HOME", home)
				t.Setenv("USERPROFILE", home)
				s := tc.setup(t, home, p)
				var out r3LegitOutcome
				if entry == "task" {
					out = r3LegitTask(t, s)
				} else {
					out = r3LegitTerminal(t, s)
				}
				want := p.bySubjectName(tc.consistent)
				if expect.want == "" && (expect.kind == "checked" || expect.kind == "allowed" || expect.kind == "allowed-or-hint") {
					switch tc.item {
					case "4":
						expect.want = p.main.subject()
					default:
						expect.want = p.owner.subject()
					}
				}
				r3LegitCheck(t, label, out, expect, p, s, home)
				if want != "" && !out.refused {
					r3LegitConsistency(t, s, want, out, p)
				}
			})
		}
	}
}

// 3. One account used day to day: several new tasks and terminals in a row,
// with the panel refreshing in between, all run as the owner.
func TestR3P0LegitDailyUse(t *testing.T) {
	p := r3LegitIdentities()
	for _, entry := range []string{"task", "terminal"} {
		t.Run(entry, func(t *testing.T) {
			if entry == "terminal" && r3LegitTerminal == nil {
				t.Logf("R3LEGIT entry=terminal case=item3/daily use outcome=not-covered platform=%s", runtime.GOOS)
				t.Skip("new-terminal entry needs the Unix stand-in ssh and PTY; not covered on " + runtime.GOOS)
			}
			home := r3LegitHome(t)
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			s := r3LegitAccountEnvironment(t, home)
			enrollObserved(t, s, p.owner)
			if err := s.joinClaudeDefault(t.Context(), p.owner.subject()); err != nil {
				t.Fatalf("join: %v", err)
			}
			r3LegitLogin(s, &p.owner)
			accounts := map[string]bool{}
			var last r3LegitOutcome
			for round := 1; round <= 3; round++ {
				var out r3LegitOutcome
				if entry == "task" {
					out = r3LegitTask(t, s)
				} else {
					out = r3LegitTerminal(t, s)
				}
				label := fmt.Sprintf("item3/daily use round %d", round)
				r3LegitCheck(t, label, out, r3LegitExpect{"checked", p.owner.subject()}, p, s, home)
				if !out.refused {
					accounts[out.accountID] = true
				}
				last = out
				// The panel refreshes between uses (a cached read, then a forced one).
				if _, _, err := s.claudePanelView(t.Context()); err != nil {
					t.Errorf("round %d: panel: %v", round, err)
				}
				if _, _, err := s.inspectClaudeDefault(t.Context(), true); err != nil {
					t.Errorf("round %d: detection: %v", round, err)
				}
			}
			if len(accounts) != 1 {
				t.Errorf("daily use: launches bound to %d different accounts, expected 1", len(accounts))
			}
			if t.Failed() {
				return
			}
			r3LegitConsistency(t, s, p.owner.subject(), last, p)
		})
	}
}
