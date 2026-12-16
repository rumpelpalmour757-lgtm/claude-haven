//go:build !windows

package clipboardfiles

// Only Windows records where a file came from in an alternate data stream.
func markFromGuest(string) error { return nil }
