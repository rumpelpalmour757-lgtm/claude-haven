package diagnostics

import (
	"os/exec"
	"testing"
)

// r3HoldFromAnotherProcess locks path with the chflags tool, as Finder's
// Locked checkbox does. An open handle does not stop a rename on macOS, so
// this is the only way an unprivileged user keeps a log from moving. A locked
// file also refuses appends, which a Windows hold does not.
func r3HoldFromAnotherProcess(t *testing.T, path string) (release func()) {
	t.Helper()
	if out, err := exec.Command("/usr/bin/chflags", "uchg", path).CombinedOutput(); err != nil {
		t.Fatalf("chflags uchg: %v %s", err, out)
	}
	done := false
	release = func() {
		if done {
			return
		}
		done = true
		if out, err := exec.Command("/usr/bin/chflags", "nouchg", path).CombinedOutput(); err != nil {
			t.Errorf("chflags nouchg: %v %s", err, out)
		}
	}
	t.Cleanup(release)
	return release
}

const r3HoldKind = "the file is locked with chflags uchg (Finder Locked)"
const r3HoldBlocksAppend = true
