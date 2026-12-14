//go:build !(linux || darwin || freebsd || netbsd || openbsd || dragonfly || windows)

package records

import (
	"errors"
	"io/fs"
	"os"
)

func link(info fs.FileInfo) bool { return info.Mode()&fs.ModeSymlink != 0 }

func linked(fs.FileInfo) bool { return false }

// pinDir does nothing here: no change can run without a lock.
func pinDir(string, fs.FileInfo) (*pin, error) { return nil, nil }

type pin struct{}

func releasePin(*pin) {}

// lock is unsupported here. These systems have no flock, and fcntl locks are
// held per process, so goroutines of one process would not exclude each
// other. Every operation that needs a lock fails with errors.ErrUnsupported
// instead of running unlocked.
func lock(*os.File, bool) error { return errors.ErrUnsupported }

// unlock is never reached, because lock always fails.
func unlock(*os.File) error { return errors.ErrUnsupported }

// syncDir is never reached here, because every change needs the lock.
func syncDir(*os.Root) error { return nil }

// lockStage is off here, because every change already fails without a lock.
const lockStage = false

// tryLock is never reached, because staging files are not locked here.
func tryLock(*os.File) error { return errors.ErrUnsupported }
