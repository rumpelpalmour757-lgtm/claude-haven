//go:build !windows

package workbench

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// sharedGuest opens the control connection on a local stand-in for the
// guest, as guestSessionCommand would on the real one, and counts how many
// connections are opened from then on.
func sharedGuest(t *testing.T, s *Server) (home string, starts *atomic.Int32) {
	t.Helper()
	for _, name := range []string{"python3", "bash"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skip(name + " is unavailable")
		}
	}
	home, _ = filepath.EvalSymlinks(t.TempDir())
	starts = new(atomic.Int32)
	command := func(ctx context.Context) *exec.Cmd {
		starts.Add(1)
		cmd := exec.CommandContext(ctx, "python3", "-I", "-u", "-c", guestSessionServer)
		cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", "LANG=C.UTF-8"}
		return cmd
	}
	t.Cleanup(s.link().session.close)
	if _, sent, err := s.link().session.run(t.Context(), t.Context(), command, "true"); err != nil || !sent {
		t.Fatalf("opening control connection: sent=%v err=%v", sent, err)
	}
	return home, starts
}

func TestGuestSharedInputPassesInputAndReportsFailure(t *testing.T) {
	s := testServer(t)
	_, starts := sharedGuest(t, s)
	ctx := t.Context()
	output, _, err := s.guestSharedInput(ctx, "tr a-z A-Z", []byte("standard input"), 64<<10)
	if err != nil || string(output) != "STANDARD INPUT" {
		t.Fatalf("output = %q, err = %v", output, err)
	}
	if _, stderr, err := s.guestSharedInput(ctx, "echo refused >&2; exit 3", nil, 64<<10); err == nil || !strings.Contains(err.Error(), "exit status 3") || strings.TrimSpace(stderr) != "refused" {
		t.Fatalf("stderr = %q, err = %v", stderr, err)
	}
	// The guest stops a script that writes more than it was allowed.
	if _, _, err := s.guestSharedInput(ctx, "head -c 5000 /dev/zero", nil, 1024); err == nil {
		t.Fatal("an answer over its limit was accepted")
	}
	if starts.Load() != 1 {
		t.Fatalf("%d control connections were opened", starts.Load())
	}
}

// Both run once a minute while the environment is up; neither may open an
// SSH session, with the user's shell startup, each time.
func TestMinuteTasksUseSharedControlSession(t *testing.T) {
	s := testServer(t)
	_, starts := sharedGuest(t, s)
	ctx := t.Context()
	for round := 0; round < 3; round++ {
		if _, err := readTokenUsage(ctx, s.link(), 0, false); err != nil {
			t.Fatalf("usage round %d: %v", round, err)
		}
		if err := writeHostToolsConfig(ctx, s.link(), "token", "add"); err != nil {
			t.Fatalf("tools round %d: %v", round, err)
		}
	}
	if starts.Load() != 1 {
		t.Fatalf("%d control connections were opened", starts.Load())
	}
}

// Without the shared connection the script travels as one SSH argument,
// quoted once more; Windows limits a command line to 32767 characters.
func TestMinuteTasksFitAWindowsCommandLineWithoutTheSharedSession(t *testing.T) {
	s := testServer(t)
	for name, script := range map[string]string{"usage": "exec " + tokenUsageCommand(), "tools": "exec python3 - computer add"} {
		cmd := s.link().inputCommand(t.Context(), script)
		if length := len(strings.Join(cmd.Args, " ")); length > 30000 {
			t.Errorf("%s: %d characters", name, length)
		}
	}
}

func TestDesktopFilePollLargeDownloadListKeepsPendingChooser(t *testing.T) {
	s := standardFileServer(t)
	_, starts := sharedGuest(t, s)
	list, err := s.registeredFileDesktops()
	if err != nil {
		t.Fatal(err)
	}
	entries := list.desktopInstances(nil)
	script, err := desktopBatchScript("worker", entries)
	if err != nil {
		t.Fatal(err)
	}
	// Return services out of order and include a foreign broker. Poll only
	// explicitly registered services from one snapshot, and bound each body.
	fixture := `id() { printf 'worker\n'; }
systemctl() {
  [ ! -e "$HOME/mark" ] && [ "$#" = 5 ] || return 1
  : > "$HOME/mark"
  printf 'Id=desktop-` + fileDesktopB + `.service\nActiveState=active\n\n'
  printf 'Id=desktop-session.service\nActiveState=inactive\n\n'
  printf 'Id=desktop-cccccccccccccccccccccccc.service\nActiveState=active\n\n'
  printf 'ActiveState=active\nId=desktop-` + fileDesktopA + `.service\n'
}
curl() {
  case "$*" in
    *"/run/desktop-` + fileDesktopA + `/files.sock"*)
      printf '{"uploads":[{"id":"` + fileRequestA + `"}],"downloads":['
      for ((i=1; i<=1501; i++)); do
        if ((i>1)); then printf ','; fi
        printf '{"name":"示例.txt","id":"99999999-9999-4999-8999-%012d"}' "$i"
      done
      printf ']}' ;;
    *"/run/desktop-` + fileDesktopB + `/files.sock"*)
      printf '{"uploads":[\n{"id":"` + fileRequestB + `"}]}' ;;
    *) return 1 ;;
  esac
}
export -f systemctl curl
`
	replies, err := s.readDesktopBatch(t.Context(), fixture+script, entries)
	if err != nil {
		t.Fatal(err)
	}
	files, err := s.pollRegisteredDesktopFiles(func(id string) (map[string]any, error) { return replies[id], nil })
	if err != nil {
		t.Fatal(err)
	}
	if len(files["downloads"].([]any)) != 1501 || len(files["uploads"].([]any)) != 2 || starts.Load() != 1 {
		t.Fatalf("lost files or opened extra connection: downloads=%d uploads=%d connections=%d", len(files["downloads"].([]any)), len(files["uploads"].([]any)), starts.Load())
	}
	for id, owner := range map[string]string{fileRequestA: fileDesktopA, fileRequestB: fileDesktopB} {
		if actual, err := s.desktopFileOwner(id, ""); err != nil || actual != owner {
			t.Fatalf("lost chooser ownership: %s %v", actual, err)
		}
	}
}

func TestDesktopFileBatchRejectsMalformedTransport(t *testing.T) {
	s := testServer(t)
	_, _ = sharedGuest(t, s)
	entries := []desktopEntry{{ID: "default"}, {ID: fileDesktopA}}
	for _, script := range []string{
		`printf '2\n{}'`,
		`printf '2\n{}2\n{}2\n{}'`,
		`printf '14\n{"sources":{}}2\n{}'`,
		`printf '2\n{}2\n{}'; exit 1`,
		`printf '262145\n'; head -c 262145 /dev/zero; printf '2\n{}'`,
	} {
		if replies, err := s.readDesktopBatch(t.Context(), script, entries); err == nil || replies != nil {
			t.Fatalf("accepted an incomplete or mixed response: %#v", replies)
		}
	}
}
