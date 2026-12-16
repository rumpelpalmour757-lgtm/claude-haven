//go:build !windows

package workbench

// Round 3, P0-1 R3-7-NOID (test only): the cases of
// r3_noid_allow_launch_test.go through the new-terminal entry, and a check
// that both entries reach the same outcome for every case (requirement 2).
//
// As in r3_no_identity_terminal_test.go, createTerminal runs against a
// running-state record for this test process and a stand-in OpenSSH client
// that records every command and runs none of them. Business code is not
// changed.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The new-terminal entry: createTerminal for a Claude terminal. The
// environment is marked running only for the launch itself, as in
// r3_no_identity_terminal_test.go, where the account is deleted while the
// environment is stopped (a running environment first asks the guest whether
// the account's Desktop is closed).
func r3NoidTerminalEntry(t *testing.T, s *Server) func(r3NoidLogin) r3NoidOutcome {
	t.Helper()
	log := r3RecordingSSH(t)
	r3StopServerFirst(t, s)
	workspace := s.environmentDir()
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(s.instanceDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	running := filepath.Join(s.instanceDir(), "cage-running.json")
	r3AcceptedWorkspace(t, s, workspace)
	seen := map[string]bool{}
	return func(login r3NoidLogin) r3NoidOutcome {
		if err := writePrivate(running, map[string]int{"pid": os.Getpid()}); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := os.Remove(running); err != nil {
				t.Fatal(err)
			}
		}()
		if !s.vmRunning() {
			t.Fatal("fixture: environment not seen as running")
		}
		s.claudeAccounts.probe = login.probe()
		session, err := s.createTerminal(terminalRequest{Kind: "claude"})
		accountID := ""
		if session != nil {
			select {
			case <-session.done:
			case <-time.After(10 * time.Second):
				t.Fatal("fixture: the terminal's stand-in ssh did not finish")
			}
			session.mu.Lock()
			accountID = session.claudeAccountID
			session.mu.Unlock()
			s.terminals.remove(session.id)
		}
		// Only this entry's calls: records not seen by an earlier entry.
		var fresh []string
		for _, call := range r3RecordedCalls(t, log) {
			if seen[call.name] {
				continue
			}
			seen[call.name] = true
			if call.remote != "" {
				fresh = append(fresh, call.remote)
			}
		}
		prefix, _ := r3TerminalLaunch(fresh)
		if r3FixtureRefusal(err) {
			t.Fatalf("fixture: terminal stopped for a reason unrelated to identity: %v", err)
		}
		o := r3NoidOutcome{refused: err != nil}
		if err != nil {
			o.prompt = err.Error()
		}
		if !o.refused && prefix == "" {
			t.Errorf("fixture: terminal started but no launch command was recorded")
		}
		o.checked = !o.refused && strings.Contains(prefix, "ACCOUNT_SUBJECT="+r3NoidOwner.subject())
		o.detail = "terminal account id set=" + map[bool]string{true: "yes", false: "no"}[accountID != ""] +
			", error: " + xErrText(err) + ", launch prefix: " + r3NoidMask(prefix)
		return o
	}
}

func TestR3NoIdentityAllowTerminal(t *testing.T) {
	for _, tc := range r3NoidCases() {
		t.Run(tc.name, func(t *testing.T) {
			r3NoidRun(t, tc, r3NoidTerminalEntry)
		})
	}
}

// Requirement 2: a new task and a new terminal follow the same identity rule.
// Each entry runs the case in its own environment; the outcome classes
// (refused, checked, unchecked) must match. Two entries that both start
// unchecked agree here and still fail the tests above.
func TestR3NoIdentityEntriesAgree(t *testing.T) {
	for _, tc := range r3NoidCases() {
		t.Run(tc.name, func(t *testing.T) {
			// The contract of each outcome is checked by the two tests above;
			// here only the classes are compared.
			var task, terminal r3NoidOutcome
			t.Run("new task", func(t *testing.T) { task = r3NoidLaunchCase(t, tc, r3NoidLaunchEntry, false) })
			t.Run("new terminal", func(t *testing.T) { terminal = r3NoidLaunchCase(t, tc, r3NoidTerminalEntry, false) })
			if tc.want == "first" {
				// No owner exists yet: there is no identity rule to agree on.
				t.Logf("first setup: new task %s, new terminal %s (not compared)", task.class(), terminal.class())
				return
			}
			if task.class() != terminal.class() {
				t.Errorf("entries differ: new task %s, new terminal %s", task.class(), terminal.class())
			} else {
				t.Logf("both entries: %s", task.class())
			}
		})
	}
}
