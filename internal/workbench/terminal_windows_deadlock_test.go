//go:build windows

package workbench

import (
	"errors"
	"os/exec"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Previously, startWindowsTerminal registered defer p.Close() after defer
// outputWrite.Close(). On any open/CreateProcess failure, LIFO defer order ran
// p.Close() (blocking on io.Copy from synchronous pipe p.output) while
// outputWrite was still open, permanently deadlocking Server.op/account.mu.
func TestStartWindowsTerminalErrorDoesNotDeadlock(t *testing.T) {
	want := errors.New("simulated conpty open failure")
	done := make(chan error, 1)
	go func() {
		cmd := exec.Command("cmd.exe", "/c", "echo", "hi")
		_, err := startWindowsTerminal(cmd, 80, 24, func(windows.Coord, windows.Handle, windows.Handle) (windows.Handle, conptyHost, error) {
			return 0, conptyHost{}, want
		})
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, want) {
			t.Fatalf("got err %v, want %v", err, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("startWindowsTerminal deadlocked on error cleanup path")
	}
}
