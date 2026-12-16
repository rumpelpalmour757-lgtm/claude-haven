//go:build windows

package vm

import (
	"context"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// replaceLimaFile atomically replaces dst with src, retrying briefly when
// Windows rejects the rename because an external reader (such as antivirus
// scanning or a concurrent inspector) temporarily holds dst open.
func replaceLimaFile(ctx context.Context, src, dst string) error {
	backoff := 5 * time.Millisecond
	var lastErr error
	for attempt := 0; attempt < 20; attempt++ {
		err := os.Rename(src, dst)
		if err == nil {
			return nil
		}
		if !isTransientWindowsReplaceError(err) {
			return err
		}
		lastErr = err
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		if backoff < 50*time.Millisecond {
			backoff *= 2
		}
	}
	return lastErr
}

func isTransientWindowsReplaceError(err error) bool {
	return errors.Is(err, windows.ERROR_ACCESS_DENIED) ||
		errors.Is(err, windows.ERROR_SHARING_VIOLATION) ||
		errors.Is(err, os.ErrPermission)
}
