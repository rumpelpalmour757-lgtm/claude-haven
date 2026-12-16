package diagnostics

import (
	"bufio"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// r3HoldFromAnotherProcess opens path in a separate PowerShell process with
// FileShare ReadWrite and without FileShare Delete, the way a log viewer
// that follows a file can. Windows then refuses to rename or delete it
// until that process closes the handle. The returned function closes it.
func r3HoldFromAnotherProcess(t *testing.T, path string) (release func()) {
	t.Helper()
	script := `$f = [System.IO.File]::Open($env:R3_HOLD_PATH, 'Open', 'Read', 'ReadWrite'); [Console]::Out.WriteLine('held'); [Console]::Out.Flush(); [void][Console]::In.ReadLine(); $f.Close(); [Console]::Out.WriteLine('released')`
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(cmd.Environ(), "R3_HOLD_PATH="+path)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewScanner(stdout)
	ready := make(chan bool, 1)
	go func() { ready <- lines.Scan() && strings.TrimSpace(lines.Text()) == "held" }()
	select {
	case ok := <-ready:
		if !ok {
			_ = cmd.Process.Kill()
			t.Fatal("the holding process did not open the file")
		}
	case <-time.After(60 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("the holding process did not start")
	}
	done := false
	release = func() {
		if done {
			return
		}
		done = true
		_, _ = stdin.Write([]byte("\n"))
		_ = stdin.Close()
		finished := make(chan error, 1)
		go func() { finished <- cmd.Wait() }()
		select {
		case <-finished:
		case <-time.After(30 * time.Second):
			_ = cmd.Process.Kill()
			<-finished
		}
	}
	t.Cleanup(release)
	return release
}

const r3HoldKind = "another process holds the file open without FILE_SHARE_DELETE (PowerShell FileShare.ReadWrite)"

// Appending stays possible while the file is held this way.
const r3HoldBlocksAppend = false
