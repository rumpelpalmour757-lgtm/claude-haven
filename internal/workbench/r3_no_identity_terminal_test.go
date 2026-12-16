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
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// r3RecordingSSH installs a stand-in ssh that records each invocation's
// arguments, base64-encoded, and exits 0 without output. It returns the
// directory of the records.
//
// Each invocation writes its own record to a new temporary file and renames
// it to "*.call" when complete, so a reader sees only whole records. The
// terminal's ssh and the server's own background ssh calls (the conversation
// channel's "view" checks) run at the same time; one shared log appended in
// several writes let their lines interleave (seen on macOS runners as
// "recorded argument: illegal base64 data" and as a missing launch record).
func r3RecordingSSH(t *testing.T) string {
	t.Helper()
	h := newFakeSSHHost(t)
	h.dir(t, "usr/bin")
	dir := filepath.Join(t.TempDir(), "ssh-calls")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	script := "#!" + h.bash + "\n" +
		"tmp=$(mktemp '" + dir + "/.record.XXXXXX') || exit 1\n" +
		"{ printf CALL; for a in \"$@\"; do printf ' %s' \"$(printf '%s' \"$a\" | base64 | tr -d '\\n')\"; done; printf '\\n'; } > \"$tmp\" || exit 1\n" +
		"mv \"$tmp\" \"$tmp.call\" || exit 1\n" +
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

// r3SSHCall is one complete recorded invocation: its record name and the
// remote command, the argument after "--" ("" when there is none).
type r3SSHCall struct {
	name   string
	remote string
}

// The complete recorded invocations, oldest first (by the record's time,
// then its name).
func r3RecordedCalls(t *testing.T, dir string) []r3SSHCall {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	type record struct {
		name string
		mod  time.Time
	}
	var records []record
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".call") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		records = append(records, record{entry.Name(), info.ModTime()})
	}
	sort.Slice(records, func(i, j int) bool {
		if !records[i].mod.Equal(records[j].mod) {
			return records[i].mod.Before(records[j].mod)
		}
		return records[i].name < records[j].name
	})
	var calls []r3SSHCall
	for _, r := range records {
		data, err := os.ReadFile(filepath.Join(dir, r.name))
		if err != nil {
			t.Fatal(err)
		}
		fields := strings.Fields(string(data))
		if len(fields) == 0 || fields[0] != "CALL" {
			t.Fatalf("recorded call %s: not a complete record", r.name)
		}
		var args []string
		for _, field := range fields[1:] {
			b, err := base64.StdEncoding.DecodeString(field)
			if err != nil {
				t.Fatalf("recorded argument: %v", err)
			}
			args = append(args, string(b))
		}
		call := r3SSHCall{name: r.name}
		for i, arg := range args {
			if arg == "--" && i+1 < len(args) {
				call.remote = args[i+1]
				break
			}
		}
		calls = append(calls, call)
	}
	return calls
}

// The remote commands, the argument after "--", of every recorded call.
func r3RemoteCommands(t *testing.T, dir string) []string {
	t.Helper()
	var remote []string
	for _, call := range r3RecordedCalls(t, dir) {
		if call.remote != "" {
			remote = append(remote, call.remote)
		}
	}
	return remote
}

// The stand-in ssh's records stay whole and complete when several calls run
// at once, as the terminal's own ssh and the server's background ssh calls do.
// A check of the test's own recorder (7.3 in the baseline README): the old
// shared log lost records to interleaved writes on macOS runners.
func TestR3RecordingSSHConcurrentCalls(t *testing.T) {
	dir := r3RecordingSSH(t)
	ssh := filepath.Join(sshSearchDirs[0], "ssh")
	const writers, calls = 4, 40
	want := map[string]bool{}
	var commands [][]string
	for w := 0; w < writers; w++ {
		for i := 0; i < calls; i++ {
			remote := fmt.Sprintf("view conversation-%d-%d", w, i)
			if w%2 == 0 {
				remote = fmt.Sprintf("env WORKBENCH_TERMINAL=1 call-%d-%d %s", w, i, strings.Repeat("x", 3000))
			}
			want[remote] = true
			commands = append(commands, []string{"-T", "guest.invalid", "--", remote})
		}
	}
	errs := make(chan error, len(commands))
	var wg sync.WaitGroup
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < calls; i++ {
				if out, err := exec.Command(ssh, commands[w*calls+i]...).CombinedOutput(); err != nil {
					errs <- fmt.Errorf("stand-in ssh: %v: %s", err, out)
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, call := range r3RecordedCalls(t, dir) {
		got[call.remote]++
	}
	if len(got) != len(want) {
		t.Errorf("recorded %d distinct calls, want %d", len(got), len(want))
	}
	for remote := range want {
		if got[remote] != 1 {
			t.Errorf("call %.40q recorded %d times, want once", remote, got[remote])
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".call") {
			t.Errorf("incomplete record left behind: %s", entry.Name())
		}
	}
}

// r3StopServerFirst stops the server's own goroutines (the conversation
// channel's checks run ssh through the stand-in host) before the stand-in
// host's cleanup restores the ssh search globals those goroutines read.
// Register it after r3RecordingSSH: cleanups run last-registered first.
func r3StopServerFirst(t *testing.T, s *Server) {
	t.Helper()
	t.Cleanup(func() { s.beginClose(); s.terminals.close(); s.activities.Wait() })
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
			r3StopServerFirst(t, s)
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
