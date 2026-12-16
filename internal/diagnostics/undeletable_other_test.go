//go:build !windows && !darwin

package diagnostics

import "testing"

// The owner of a private directory can delete any file in it here, and only
// a privileged process can mark a file immutable.
func holdUndeletable(t *testing.T, path string) {
	t.Helper()
	t.Skip("an unprivileged test cannot make a file undeletable on this platform")
}
