//go:build !windows

package workbench

// R3-7-NOID, third round, through the product's launch entries with the
// recording stand-in ssh of r3_noid_entries_test.go (it runs nothing):
// R3-ONEENV-MRESUME, R3-ONEENV-CCS on the mobile and terminal entries, and
// R3-ONEENV-DESK for the Desktop login watcher.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// R3-ONEENV-MRESUME: a phone conversation saved before the pin, bound to
// another identity, is refused like a terminal resume and with the same
// reason; the owner's own old phone conversation still resumes, with its
// account card kept or deleted.
func TestNoidV3MobileResumeFollowsThePin(t *testing.T) {
	t.Run("another identity", func(t *testing.T) {
		home := noidHome(t)
		s, _, _ := noidEnvironment(t, home, "b", noidOwnerB)
		_, workspace := noidRunning(t, s)
		record := noidConversation(t, s, workspace, "claude", claudeSelection{GuestID: "default", Subject: noidOwnerA.subject()}, false)
		resumeErr := s.checkEnvironmentResume(record)
		_, _, _, err := s.prepareMobileLaunch(record)
		if err == nil {
			t.Fatal("a phone conversation bound to another identity resumed")
		}
		if !errors.Is(err, errEnvironmentIdentity) || err.Error() != resumeErr.Error() {
			t.Errorf("phone resume refusal %q, want the terminal resume's reason %q", err, resumeErr)
		}
	})
	for _, deleted := range []bool{false, true} {
		name := "owner, card kept"
		if deleted {
			name = "owner, card deleted"
		}
		t.Run(name, func(t *testing.T) {
			home := noidHome(t)
			s, account, _ := noidEnvironment(t, home, "b", noidOwnerB)
			binding := claudeSelection{ID: account.ID, GuestID: account.guestID(), Subject: account.subject()}
			if deleted {
				if _, err := s.deleteClaudeAccount(t.Context(), account.ID); err != nil {
					t.Fatal(err)
				}
				binding = claudeSelection{GuestID: "default", Subject: account.subject()}
			}
			_, workspace := noidRunning(t, s)
			record := noidConversation(t, s, workspace, "claude", binding, false)
			sel, launcher, _, err := s.prepareMobileLaunch(record)
			if err != nil {
				t.Fatalf("the owner's own phone conversation was refused: %v", err)
			}
			prefix, _ := mobileLaunchArgs(launcher, sel)
			if !strings.Contains(strings.Join(prefix, " "), "ACCOUNT_SUBJECT="+noidOwnerB.subject()) {
				t.Errorf("the owner's phone conversation resumed without its identity: %v", prefix)
			}
		})
	}
}

// R3-ONEENV-CCS on the entries: in a pinned environment a new phone task, a
// new terminal and a reopened CCS conversation are refused with the reason;
// in an unpinned profile a new CCS terminal still starts CCS.
func TestNoidV3CCSEntriesFollowThePin(t *testing.T) {
	pinned := func(t *testing.T) (*Server, string, string) {
		home := noidHome(t)
		s, _, _ := noidEnvironment(t, home, "b", noidOwnerB)
		log, workspace := noidRunning(t, s)
		s.mu.Lock()
		s.preferences.ClaudeTerminalCommand = "ccs work"
		s.mu.Unlock()
		return s, log, workspace
	}
	expectRefused := func(t *testing.T, out noidOutcome) {
		t.Helper()
		if out.err == nil {
			t.Fatalf("CCS started in a pinned environment: %v %s", out.command, r3MaskSubjects(out.prefix))
		}
		if !strings.Contains(out.err.Error(), "CCS") || !strings.Contains(out.err.Error(), "独立账号环境") {
			t.Errorf("the refusal does not say why: %q", out.err)
		}
	}
	t.Run("pinned/mobile new task", func(t *testing.T) {
		s, log, workspace := pinned(t)
		expectRefused(t, noidLaunchEntries[0].run(t, s, log, workspace))
	})
	t.Run("pinned/mobile conversation resumed", func(t *testing.T) {
		s, _, workspace := pinned(t)
		record := noidConversation(t, s, workspace, "ccs work", claudeSelection{}, false)
		_, _, _, err := s.prepareMobileLaunch(record)
		expectRefused(t, noidOutcome{err: err})
	})
	t.Run("pinned/new terminal", func(t *testing.T) {
		s, log, _ := pinned(t)
		expectRefused(t, noidTerminal(t, s, log, terminalRequest{Kind: "claude"}))
	})
	t.Run("pinned/conversation reopened in a terminal", func(t *testing.T) {
		s, log, workspace := pinned(t)
		record := noidConversation(t, s, workspace, "ccs work", claudeSelection{}, true)
		expectRefused(t, noidTerminal(t, s, log, terminalRequest{Kind: "claude", sharedID: record.ID}))
	})
	t.Run("unpinned/new terminal", func(t *testing.T) {
		noidHome(t)
		s := testServer(t)
		log, _ := noidRunning(t, s)
		s.mu.Lock()
		s.preferences.ClaudeTerminalCommand = "ccs work"
		s.mu.Unlock()
		out := noidTerminal(t, s, log, terminalRequest{Kind: "claude"})
		if out.err != nil || out.prefix != `"prefix":["ccs","work"]` {
			t.Fatalf("CCS in an unpinned profile: %v %s", out.err, out.prefix)
		}
	})
}

// A stand-in guest for the Desktop login watcher: the watch reports one
// transition, inspection shows a Desktop signed in to another identity until
// the host stops it.
func noidV3DesktopGuest(t *testing.T, s *Server, foreign claudeGuestSnapshot) string {
	t.Helper()
	h := newFakeSSHHost(t)
	h.dir(t, "usr/bin")
	state := t.TempDir()
	signedIn, _ := json.Marshal(map[string]desktopObservation{"default": {Running: true, Identity: &foreign}})
	stopped, _ := json.Marshal(map[string]desktopObservation{"default": {Running: false}})
	script := "#!" + h.bash + "\n" +
		"while [ $# -gt 0 ] && [ \"$1\" != -- ]; do shift; done; shift; cmd=\"$*\"\n" +
		"case \"$cmd\" in\n" +
		"  *'Wake the controller on native identity transitions'*) if mkdir '" + state + "/once' 2>/dev/null; then echo changed; fi; exec sleep 30 ;;\n" +
		"  *'Read only public identity notifications'*) if [ -e '" + state + "/stopped' ]; then printf '%s' '" + string(stopped) + "'; else printf '%s' '" + string(signedIn) + "'; fi ;;\n" +
		"  *'systemctl stop desktop-session.service'*) touch '" + state + "/stopped' ;;\n" +
		"  *) echo '{}' ;;\n" +
		"esac\n"
	path := h.path("usr/bin/ssh")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(s.instanceDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.instanceDir(), "ssh.config"), []byte("# stand-in guest\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(filepath.Join(s.instanceDir(), "cage-running.json"), map[string]int{"pid": os.Getpid()}); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.ready = true
	s.mu.Unlock()
	t.Cleanup(func() { s.beginClose(); s.activities.Wait() })
	return state
}

// R3-ONEENV-DESK: when the login watcher stops a Desktop that signed in to
// another identity, the account panel says why.
func TestNoidV3DesktopWatcherStopIsShown(t *testing.T) {
	home := noidHome(t)
	s, _, _ := noidEnvironment(t, home, "b", noidOwnerB)
	state := noidV3DesktopGuest(t, s, noidOwnerA)
	s.watchDesktopLogins()
	deadline := time.Now().Add(15 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(state, "stopped")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the watcher did not stop the Desktop signed in to another identity")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// The stop and the notice happen in one watcher pass; wait for it to end.
	var notice string
	for time.Now().Before(deadline) {
		view, _, err := s.claudePanelView(t.Context())
		if err == nil && view.LoginNotice != "" {
			notice = view.LoginNotice
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(notice, "Desktop") || !strings.Contains(notice, errEnvironmentIdentity.Error()) {
		t.Errorf("the account panel does not say why the Desktop was stopped: %q", notice)
	}
}
