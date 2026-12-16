//go:build !windows && !darwin

package diagnostics

import (
	"os"
	"os/exec"
	"testing"
)

// r3HoldFromAnotherProcess marks path immutable with sudo chattr when
// R3_HOLD_SUDO=1, which only a privileged user can do on Linux. Otherwise
// the scenario does not exist here and the test is skipped.
func r3HoldFromAnotherProcess(t *testing.T, path string) (release func()) {
	t.Helper()
	if os.Getenv("R3_HOLD_SUDO") != "1" {
		t.Skip("an unprivileged user cannot keep a log from being renamed on Linux; set R3_HOLD_SUDO=1 to use sudo chattr +i")
	}
	if out, err := exec.Command("sudo", "-n", "chattr", "+i", path).CombinedOutput(); err != nil {
		t.Skipf("chattr +i is not available: %v %s", err, out)
	}
	done := false
	release = func() {
		if done {
			return
		}
		done = true
		if out, err := exec.Command("sudo", "-n", "chattr", "-i", path).CombinedOutput(); err != nil {
			t.Errorf("chattr -i: %v %s", err, out)
		}
	}
	t.Cleanup(release)
	return release
}

const r3HoldKind = "the file is marked immutable with sudo chattr +i"
const r3HoldBlocksAppend = true
