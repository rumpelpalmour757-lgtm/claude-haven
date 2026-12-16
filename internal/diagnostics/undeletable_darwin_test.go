package diagnostics

import (
	"syscall"
	"testing"
)

// holdUndeletable sets the user immutable flag, which Finder's Locked
// checkbox also sets, so macOS refuses to delete path until the test ends.
func holdUndeletable(t *testing.T, path string) {
	t.Helper()
	const userImmutable = 0x2 // UF_IMMUTABLE
	if err := syscall.Chflags(path, userImmutable); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Chflags(path, 0) })
}
