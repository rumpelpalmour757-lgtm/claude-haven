//go:build !windows

package clipboardfiles

import "os"

// Only Windows records where a file came from in an alternate data stream.
func markFromGuest(*os.File) error { return nil }
