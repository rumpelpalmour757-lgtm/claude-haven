//go:build !windows

package workbench

// Round 3, P0-1 R3-7-NOID, independent test: the new-terminal entry for
// r3_p0_legit_launch_test.go. It drives the product's own createTerminal. The
// guest is a stand-in OpenSSH client that records every command it is given
// and runs none of them. Business code is not changed.

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func init() { r3LegitTerminal = r3LegitTerminalLaunch }

// Records each invocation's arguments, base64-encoded, and exits 0.
func r3LegitRecordingSSH(t *testing.T) string {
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

func r3LegitRemoteCommands(t *testing.T, log string) []string {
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

var r3LegitPrefixPattern = regexp.MustCompile(`"prefix":\[[^\]]*\]`)

func r3LegitTerminalLaunch(t *testing.T, s *Server) r3LegitOutcome {
	t.Helper()
	log := r3LegitRecordingSSH(t)
	r3LegitRunning(t, s)
	out := r3LegitOutcome{entry: "terminal"}
	session, err := s.createTerminal(terminalRequest{Kind: "claude"})
	if session != nil {
		t.Cleanup(func() { s.terminals.remove(session.id) })
		select {
		case <-session.done:
		case <-time.After(10 * time.Second):
			t.Fatal("fixture: the terminal's stand-in ssh did not finish")
		}
	}
	if err != nil {
		out.refused, out.err = true, err
		return out
	}
	if session == nil {
		t.Fatal("fixture: createTerminal returned neither a terminal nor an error")
	}
	for _, command := range r3LegitRemoteCommands(t, log) {
		if match := r3LegitPrefixPattern.FindString(command); match != "" && strings.Contains(command, "WORKBENCH_TERMINAL=1") {
			out.command = match
			break
		}
	}
	if out.command == "" {
		t.Fatal("fixture: terminal started but no launch command was recorded")
	}
	if match := r3LegitSubjectPattern.FindStringSubmatch(out.command); match != nil {
		out.subject = match[1]
	}
	session.mu.Lock()
	out.accountID, out.guestID = session.claudeAccountID, session.physicalProfile
	shared := session.sharedID
	session.mu.Unlock()
	if shared != "" {
		s.mobileCLI.mu.Lock()
		record, rerr := s.mobileCLI.record(s.profile, shared)
		s.mobileCLI.mu.Unlock()
		if rerr == nil {
			out.record = fmt.Sprintf("id=%q guest=%q subject=%s", record.Account.ID, record.Account.GuestID, record.Account.Subject)
			if record.Account.Subject != out.subject && out.subject != "" {
				t.Errorf("terminal conversation record bound to a different identity than the launch")
			}
			if record.Account.ID != out.accountID {
				t.Errorf("terminal conversation record account %q differs from terminal account %q", record.Account.ID, out.accountID)
			}
		} else {
			out.record = "unreadable: " + rerr.Error()
		}
	}
	return out
}
