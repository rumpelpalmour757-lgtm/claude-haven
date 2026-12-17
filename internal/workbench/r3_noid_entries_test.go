//go:build !windows

package workbench

// R3-7-NOID through the product's own launch entries: a new mobile task, a
// mobile conversation resumed without an identity, a new Claude terminal and
// a saved conversation reopened in a terminal. The VM is a running-state
// record for this test process and the guest is the recording stand-in ssh
// from r3_no_identity_terminal_test.go, which runs nothing.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/diagnostics"
	"github.com/google/uuid"
)

// A stand-in ssh that records each call in a file of its own, so that
// concurrent calls (a launch and the conversation channel's startup reads)
// never interleave. It runs nothing.
func noidRecordingSSH(t *testing.T) string {
	t.Helper()
	h := newFakeSSHHost(t)
	h.dir(t, "usr/bin")
	dir := t.TempDir()
	script := "#!" + h.bash + "\n" +
		"f='" + dir + "'/\"$(date +%s%N)-$$\"\n" +
		"{ printf CALL; for a in \"$@\"; do printf ' %s' \"$(printf '%s' \"$a\" | base64 | tr -d '\\n')\"; done; printf '\\n'; } > \"$f.tmp\" && mv \"$f.tmp\" \"$f.call\"\n" +
		"exit 0\n"
	path := h.path("usr/bin/ssh")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// The recorded calls so far, in call order, as one log for r3RemoteCommands.
func noidCallLog(t *testing.T, dir string) string {
	t.Helper()
	calls, err := filepath.Glob(filepath.Join(dir, "*.call"))
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(calls)
	var all []byte
	for _, call := range calls {
		data, err := os.ReadFile(call)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, data...)
	}
	log := filepath.Join(t.TempDir(), "ssh-calls.log")
	if err := os.WriteFile(log, all, 0o600); err != nil {
		t.Fatal(err)
	}
	return log
}

func noidRunning(t *testing.T, s *Server) (log, workspace string) {
	t.Helper()
	log = noidRecordingSSH(t)
	// Background work a terminal started (the conversation channel's
	// startup reads) ends before the stand-in ssh is taken away.
	t.Cleanup(func() {
		done := make(chan struct{})
		go func() { s.activities.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			t.Error("fixture: terminal background work did not finish")
		}
	})
	workspace = s.environmentDir()
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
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
	return log, workspace
}

// A saved conversation; terminal marks one that was opened in a terminal.
func noidConversation(t *testing.T, s *Server, workspace string, launcher string, account claudeSelection, terminal bool) *mobileRecord {
	t.Helper()
	id := uuid.NewString()
	if _, err := s.mobileCLI.create(s.profile, workspace, id); err != nil {
		t.Fatal(err)
	}
	s.mobileCLI.mu.Lock()
	defer s.mobileCLI.mu.Unlock()
	record, err := s.mobileCLI.record(s.profile, id)
	if err != nil {
		t.Fatal(err)
	}
	record.Launcher, record.Account, record.Terminal = launcher, account, terminal
	record.changed()
	if err := writePrivate(mobileRecordPath(s.profile, id), record); err != nil {
		t.Fatal(err)
	}
	snapshot := *record
	return &snapshot
}

type noidOutcome struct {
	err         error
	command     []string // mobile: the launch prefix
	prefix      string   // terminal: the conversation channel's prefix
	termAccount string
	record      claudeSelection
}

func (o noidOutcome) carries(subject string) bool {
	if o.err != nil {
		return false
	}
	return slices.Contains(o.command, "ACCOUNT_SUBJECT="+subject) || strings.Contains(o.prefix, "ACCOUNT_SUBJECT="+subject)
}

func (o noidOutcome) plain() bool {
	return o.err == nil && (slices.Equal(o.command, []string{"claude"}) || o.prefix == `"prefix":["claude"]`)
}

var noidLaunchEntries = []struct {
	name string
	run  func(t *testing.T, s *Server, log, workspace string) noidOutcome
}{
	{"mobile new task", func(t *testing.T, s *Server, log, workspace string) noidOutcome {
		record := noidConversation(t, s, workspace, "", claudeSelection{}, false)
		sel, launcher, _, err := s.prepareMobileLaunch(record)
		if err != nil {
			return noidOutcome{err: err}
		}
		prefix, err := mobileLaunchArgs(launcher, sel)
		return noidOutcome{err: err, command: prefix, record: sel, termAccount: sel.ID}
	}},
	{"mobile conversation resumed without identity", func(t *testing.T, s *Server, log, workspace string) noidOutcome {
		record := noidConversation(t, s, workspace, "claude", claudeSelection{}, false)
		sel, launcher, _, err := s.prepareMobileLaunch(record)
		if err != nil {
			return noidOutcome{err: err}
		}
		prefix, err := mobileLaunchArgs(launcher, sel)
		return noidOutcome{err: err, command: prefix, record: sel, termAccount: sel.ID}
	}},
	{"new Claude terminal", func(t *testing.T, s *Server, log, workspace string) noidOutcome {
		return noidTerminal(t, s, log, terminalRequest{Kind: "claude"})
	}},
	{"saved conversation reopened in a terminal", func(t *testing.T, s *Server, log, workspace string) noidOutcome {
		record := noidConversation(t, s, workspace, "claude", claudeSelection{}, true)
		return noidTerminal(t, s, log, terminalRequest{Kind: "claude", sharedID: record.ID})
	}},
}

func noidTerminal(t *testing.T, s *Server, log string, input terminalRequest) noidOutcome {
	t.Helper()
	session, err := s.createTerminal(input)
	if err != nil {
		return noidOutcome{err: err}
	}
	t.Cleanup(func() { s.terminals.remove(session.id) })
	select {
	case <-session.done:
	case <-time.After(10 * time.Second):
		t.Fatal("fixture: the terminal's stand-in ssh did not finish")
	}
	prefix, _ := r3TerminalLaunch(r3RemoteCommands(t, noidCallLog(t, log)))
	out := noidOutcome{prefix: prefix}
	session.mu.Lock()
	out.termAccount = session.claudeAccountID
	shared := session.sharedID
	session.mu.Unlock()
	s.mobileCLI.mu.Lock()
	record, rerr := s.mobileCLI.record(s.profile, shared)
	s.mobileCLI.mu.Unlock()
	if rerr != nil {
		t.Fatalf("terminal conversation record: %v", rerr)
	}
	out.record = record.Account
	return out
}

// Owner B's card was deleted. Whatever else the login directory holds, or
// when the check cannot read it, no entry starts; with B logged in every
// entry starts, carries B, and the terminal, the conversation record and the
// launch name the same account.
func TestNoidLaunchEntriesFollowThePin(t *testing.T) {
	for _, login := range []struct {
		name    string
		reading claudeGuestSnapshot
		fail    bool
		allowed bool
	}{
		{"owner B", noidOwnerB, false, true},
		{"other environment's owner A", noidOwnerA, false, false},
		{"stranger C", noidStranger, false, false},
		{"signed out", claudeGuestSnapshot{}, false, false},
		{"identity check fails", claudeGuestSnapshot{}, true, false},
	} {
		for _, entry := range noidLaunchEntries {
			t.Run(login.name+"/"+entry.name, func(t *testing.T) {
				home := noidHome(t)
				s, account, probe := noidEnvironment(t, home, "b", noidOwnerB)
				if _, err := s.deleteClaudeAccount(t.Context(), account.ID); err != nil {
					t.Fatal(err)
				}
				log, workspace := noidRunning(t, s)
				probe.set(login.reading, login.fail)
				out := entry.run(t, s, log, workspace)
				t.Logf("error=%v command=%v prefix=%s", out.err, out.command, r3MaskSubjects(out.prefix))
				if !login.allowed {
					if out.err == nil {
						t.Fatalf("launch started (command %v, prefix %s) without the owner logged in", out.command, r3MaskSubjects(out.prefix))
					}
					return
				}
				if !out.carries(noidOwnerB.subject()) {
					t.Fatalf("owner B is logged in, launch refused or unchecked: %v %v %s", out.err, out.command, r3MaskSubjects(out.prefix))
				}
				if out.record.Subject != noidOwnerB.subject() || out.record.ID != out.termAccount {
					t.Errorf("launch, record and terminal disagree: record %+v, terminal account %q", out.record, out.termAccount)
				}
			})
		}
	}
}

// Logging the owner back in after a refused launch restores the entries of
// the same running workbench.
func TestNoidLaunchEntriesRecoverAfterOwnerLogin(t *testing.T) {
	for _, entry := range noidLaunchEntries {
		t.Run(entry.name, func(t *testing.T) {
			home := noidHome(t)
			s, account, probe := noidEnvironment(t, home, "b", noidOwnerB)
			if _, err := s.deleteClaudeAccount(t.Context(), account.ID); err != nil {
				t.Fatal(err)
			}
			log, workspace := noidRunning(t, s)
			probe.set(noidStranger, false)
			if out := entry.run(t, s, log, workspace); out.err == nil {
				t.Fatalf("started with the stranger logged in")
			}
			probe.set(noidOwnerB, false)
			if out := entry.run(t, s, log, workspace); !out.carries(noidOwnerB.subject()) {
				t.Fatalf("owner logged in again, launch still refused or unchecked: %v", out.err)
			}
		})
	}
}

// A profile that is not pinned yet keeps its first-use behaviour: signed
// out, every entry starts the plain official CLI. A failed default-login
// check on the mobile entry keeps that launch, like the unpinned terminal
// entry, and is recorded in the diagnostics log instead of being dropped
// (coordinator ruling 2).
func TestNoidLaunchEntriesUnpinnedProfile(t *testing.T) {
	for _, entry := range noidLaunchEntries {
		t.Run(entry.name, func(t *testing.T) {
			noidHome(t)
			s := testServer(t)
			probe := &noidLogin{}
			s.claudeAccounts.probe = probe.probe
			log, workspace := noidRunning(t, s)
			out := entry.run(t, s, log, workspace)
			if !out.plain() {
				t.Fatalf("first launch of an unpinned profile: %v %v %s", out.err, out.command, out.prefix)
			}
		})
	}
	t.Run("mobile new task/identity check fails", func(t *testing.T) {
		noidHome(t)
		s := testServer(t)
		store := diagnostics.New(t.TempDir())
		previous := diagnostics.Default()
		diagnostics.SetDefault(store)
		t.Cleanup(func() { diagnostics.SetDefault(previous) })
		probe := &noidLogin{fail: true}
		s.claudeAccounts.probe = probe.probe
		log, workspace := noidRunning(t, s)
		since := time.Now().Add(-time.Second)
		if out := noidLaunchEntries[0].run(t, s, log, workspace); !out.plain() {
			t.Fatalf("unpinned profile: a failed default-login check changed the launch: %v %v", out.err, out.command)
		}
		events, err := store.EventsSince(since, "accounts")
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(events, func(e diagnostics.Event) bool {
			return e.Level == "warn" && strings.Contains(e.Message, "default login check failed")
		}) {
			t.Errorf("the failed default-login check was not recorded: %+v", events)
		}
	})
}
