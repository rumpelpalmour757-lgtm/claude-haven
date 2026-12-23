//go:build !windows

package clipboardfiles

import "os"

// MarkFromGuest marks a new, still open copy of a guest file as downloaded.
func MarkFromGuest(file *os.File) error { return markFromGuest(file) }

// Only Windows records where a file came from in an alternate data stream.
func markFromGuest(*os.File) error { return nil }
