// Linux test harness only. Not used in the native macOS or Windows binaries.
package main

import (
	"errors"
	"io/fs"
	"os"
)

func platformPlain(p string) error {
	a, e := os.Lstat(p)
	if e != nil {
		return e
	}
	if a.Mode()&os.ModeSymlink != 0 {
		return fs.ErrInvalid
	}
	return nil
}
func platformSecureDir(p string) error { return os.Chmod(p, 0700) }
func platformCheckDir(p string) error {
	a, e := os.Lstat(p)
	if e != nil || a.Mode().Perm() != 0700 {
		return errors.New("test-only bad permission")
	}
	return nil
}

func platformOpenFolder(string) error { return nil }

func platformBatchDirChecker(_ int) (func(string) error, error) {
	return func(d string) error { return privateDir(d, false) }, nil
}
