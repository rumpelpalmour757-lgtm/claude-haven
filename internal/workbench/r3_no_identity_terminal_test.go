//go:build !windows

package workbench

// Round 3 (test only): the new-terminal entry of the problem found by
// TestR3NoIdentityLaunchAfterDelete. An account environment pinned to its
// owner B deletes B's account; the login directory then holds another
// identity; a new Claude terminal is opened.
//
// Unlike r3_no_identity_launch_test.go, this drives the product's own
// createTerminal. The VM is a running-state record for this test process and
// the guest is a stand-in OpenSSH client that records every command it is
// given and runs none of them. Business code is not changed.

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// r3RecordingSSH installs a stand-in ssh that appends each invocation's
// arguments, base64-encoded, to a log, and exits 0 without output.
func r3RecordingSSH(t *testing.T) string {
	t.Helper()
	h := newFakeSSHHost(t)
	h.dir(t, "usr/bin")
	log := filepath.Join(t.TempDir(), "ssh-calls.log")
	script := "#!" + h.bash + "\n" +
		"{ printf CALL; for a in \"$@\"; do printf ' %s' \"$(printf '%s' \"$a\" | base64 | tr -d '\\n')\"; done; printf '\\n'; } >> '" + log + "'\n" +
		"exit 0\n"
	path := h.path("usr/bin/ssh")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return log
}

// The remote commands, the argument after "--", of every recorded call.
func r3RemoteCommands(t *testing.T, log string) []string {
	t.Helper()
	data, err := os.ReadFile(log)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var remote []string
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != "CALL" {
			continue
		}
		var args []string
		for _, field := range fields[1:] {
			b, err := base64.StdEncoding.DecodeString(field)
			if err != nil {
				t.Fatalf("recorded argument: %v", err)
			}
			args = append(args, string(b))
		}
		for i, arg := range args {
			if arg == "--" && i+1 < len(args) {
				remote = append(remote, args[i+1])
				break
			}
		}
	}
	return remote
}

var r3PrefixPattern = regexp.MustCompile(`"prefix":\[[^\]]*\]`)
var r3SubjectPattern = regexp.MustCompile(`[0-9a-f]{64}`)

// The terminal's launch: the conversation-channel prefix the guest runs, and
// whether the managed account script (ACCOUNT_SUBJECT) wraps it.
func r3TerminalLaunch(remote []string) (prefix string, script string) {
	for _, command := range remote {
		if match := r3PrefixPattern.FindString(command); match != "" && strings.Contains(command, "WORKBENCH_TERMINAL=1") {
			return match, command
		}
	}
	return "", ""
}

func r3MaskSubjects(text string) string {
	return r3SubjectPattern.ReplaceAllString(text, "<subject>")
}

func TestR3NoIdentityTerminalAfterDelete(t *testing.T) {
	owner := observedAccount("r3-owner-b@example.invalid")
	other := observedAccount("r3-owner-a@example.invalid")
	stranger := observedAccount("r3-stranger-c@example.invalid")
	for _, tc := range []struct {
		name    string
		deleted bool
		joined  bool
		login   claudeGuestSnapshot
		// want: "checked" passes only when the terminal carries the owner's
		// subject. "own" passes when the terminal is refused, carries the
		// owner's subject, or the login directory holds the owner.
		// "refused-or-checked" passes only when the terminal is refused or
		// carries the owner's subject for the guest-side check.
		want string
	}{
		{"control/account kept and joined, login holds own B", false, true, owner, "checked"},
		{"control/account kept and joined, login holds A", false, true, other, "refused-or-checked"},
		{"control/account kept, not joined, login holds A", false, false, other, "refused-or-checked"},
		{"control/account deleted, login holds own B", true, false, owner, "own"},
		{"account deleted, login holds the other environment's owner A", true, false, other, "refused-or-checked"},
		{"account deleted, login holds stranger C", true, false, stranger, "refused-or-checked"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			s := environmentFixture(t, home, "b")
			account := enrollObserved(t, s, owner)
			if tc.joined {
				if err := s.joinClaudeDefault(t.Context(), owner.subject()); err != nil {
					t.Fatal(err)
				}
			}
			if tc.deleted {
				if _, err := s.deleteClaudeAccount(t.Context(), account.ID); err != nil {
					t.Fatalf("delete: %v", err)
				}
			}
			login := tc.login
			s.claudeAccounts.probe = func(context.Context, string) (claudeGuestSnapshot, error) { return login, nil }

			// A running environment whose project is the environment directory.
			log := r3RecordingSSH(t)
			workspace := s.environmentDir()
			if err := os.MkdirAll(workspace, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(s.instanceDir(), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := writePrivate(filepath.Join(s.instanceDir(), "cage-running.json"), map[string]int{"pid": os.Getpid()}); err != nil {
				t.Fatal(err)
			}
			r3AcceptedWorkspace(t, s, workspace)
			if !s.vmRunning() {
				t.Fatal("fixture: environment not seen as running")
			}

			session, err := s.createTerminal(terminalRequest{Kind: "claude"})
			if session != nil {
				t.Cleanup(func() { s.terminals.remove(session.id) })
				// The stand-in client records the launch when the PTY runs it.
				select {
				case <-session.done:
				case <-time.After(10 * time.Second):
					t.Fatal("fixture: the terminal's stand-in ssh did not finish")
				}
			}
			prefix, script := r3TerminalLaunch(r3RemoteCommands(t, log))
			managed := strings.Contains(script, "ACCOUNT_SUBJECT=")
			t.Logf("createTerminal error=%v", err)
			t.Logf("guest launch prefix: %s", r3MaskSubjects(prefix))
			t.Logf("managed account script (ACCOUNT_SUBJECT in terminal command): %v", managed)
			if session != nil {
				session.mu.Lock()
				accountID, shared := session.claudeAccountID, session.sharedID
				session.mu.Unlock()
				t.Logf("terminal account id=%q, conversation=%v", accountID, shared != "")
				if shared != "" {
					s.mobileCLI.mu.Lock()
					record, rerr := s.mobileCLI.record(s.profile, shared)
					s.mobileCLI.mu.Unlock()
					if rerr == nil {
						t.Logf("conversation record account: id=%q guest=%q subject set=%v", record.Account.ID, record.Account.GuestID, record.Account.Subject != "")
					}
				}
			}

			if r3FixtureRefusal(err) {
				t.Fatalf("fixture: terminal stopped for a reason unrelated to identity: %v", err)
			}
			refused := err != nil
			if !refused && prefix == "" {
				t.Fatalf("fixture: terminal started but no launch command was recorded")
			}
			checked := !refused && strings.Contains(prefix, "ACCOUNT_SUBJECT="+owner.subject())
			switch tc.want {
			case "checked":
				if !checked {
					t.Errorf("expected the terminal to carry the owner's subject for the guest check")
				}
			case "own":
				if !refused && !checked && login.subject() != owner.subject() {
					t.Errorf("terminal starts on another identity")
				}
			default:
				if !refused && !checked {
					t.Errorf("new terminal starts on the login directory's identity (%s) with no subject check: launch prefix %s",
						map[string]string{other.subject(): "the other environment's owner A", stranger.subject(): "stranger C"}[login.subject()], r3MaskSubjects(prefix))
				}
			}
		})
	}
}
