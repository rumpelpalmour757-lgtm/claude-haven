//go:build windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// Only use isolated test directories. Never open WFP, user profiles, the
// management registry key, or the real Program Files lock.
func takeFileLock(path string) (func(), bool, error) {
	return acquireLock(func() (func(), bool, error) { return openLock(path, true) })
}

func legacyLock(path string) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return windows.InvalidHandle, err
	}
	return windows.CreateFile(p, windows.DELETE|windows.GENERIC_WRITE, 0, nil, windows.CREATE_NEW,
		windows.FILE_ATTRIBUTE_TEMPORARY|windows.FILE_FLAG_DELETE_ON_CLOSE|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
}

func mustNotLock(t *testing.T, path string) {
	t.Helper()
	if release, _, err := takeFileLock(path); err == nil {
		release()
		t.Fatal("unexpected acquisition")
	}
}

func TestNewLockAndLegacyManagerExcludeEachOther(t *testing.T) {
	path := filepath.Join(t.TempDir(), adminLockName)
	func() {
		release, existing, err := takeFileLock(path)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		if existing {
			t.Fatal("unexpected pre-existing file")
		}
		mustNotLock(t, path)
		if old, err := legacyLock(path); err == nil {
			windows.CloseHandle(old)
			t.Fatal("legacy lock bypassed new manager")
		}
	}()
	// A fresh lock does not leave an obstacle for old clients.
	old, err := legacyLock(path)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(old)
	mustNotLock(t, path)
}

func TestCrashResidueCanBeExclusivelyReusedWithoutDeletingIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), adminLockName)
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		func() {
			release, existing, err := takeFileLock(path)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			if !existing {
				t.Fatal("replaced residue")
			}
			mustNotLock(t, path)
		}()
		after, err := os.Stat(path)
		if err != nil || !os.SameFile(before, after) || after.Size() != 0 {
			t.Fatal("existing lock changed")
		}
	}
}

func TestExistingFileOrDirectoryIsNotRemoved(t *testing.T) {
	path := filepath.Join(t.TempDir(), adminLockName)
	if err := os.WriteFile(path, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	mustNotLock(t, path)
	if b, err := os.ReadFile(path); err != nil || string(b) != "unrelated" {
		t.Fatal("foreign file changed")
	}
	dir := filepath.Join(t.TempDir(), adminLockName)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	mustNotLock(t, dir)
	if s, err := os.Stat(dir); err != nil || !s.IsDir() {
		t.Fatal("foreign directory changed")
	}
}

func TestExistingHardLinkIsNotUsed(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "other")
	link := filepath.Join(root, adminLockName)
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(file, link); err != nil {
		t.Skip("hard links unavailable")
	}
	mustNotLock(t, link)
	a, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.Stat(link); err != nil || !os.SameFile(a, b) {
		t.Fatal("hard link changed")
	}
}

func TestExistingReparsePointIsNotFollowed(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "other")
	link := filepath.Join(root, adminLockName)
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, link); err != nil {
		t.Skip("symbolic links unavailable")
	}
	mustNotLock(t, link)
	if _, err := os.Readlink(link); err != nil {
		t.Fatal("symlink changed")
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal("target changed")
	}
}

func TestStaleLockContendersCannotOverlap(t *testing.T) {
	path := filepath.Join(t.TempDir(), adminLockName)
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	const count = 8
	type attempt struct {
		close func()
		err   error
	}
	out := make(chan attempt, count)
	start := make(chan struct{})
	for range count {
		go func() {
			<-start
			closeLock, _, err := takeFileLock(path)
			out <- attempt{closeLock, err}
		}()
	}
	close(start)
	success := 0
	for range count {
		a := <-out
		if a.err == nil {
			success++
			defer a.close()
		} else if !errors.Is(a.err, errLockBusy) {
			t.Errorf("unexpected contention error: %v", a.err)
		}
	}
	if success != 1 {
		t.Fatal("exclusive holders", success)
	}
}

func TestOnlyReopenFileNotFoundAllowsRetry(t *testing.T) {
	for _, tt := range []struct {
		reopen   bool
		system   error
		expected error
	}{
		{true, windows.ERROR_FILE_NOT_FOUND, errLockGone},
		{false, windows.ERROR_FILE_NOT_FOUND, errLockUnsafe},
		{true, windows.ERROR_PATH_NOT_FOUND, errLockUnsafe},
		{true, windows.ERROR_ACCESS_DENIED, errLockUnsafe},
		{true, windows.ERROR_SHARING_VIOLATION, errLockBusy},
		{false, windows.ERROR_DELETE_PENDING, errLockBusy},
	} {
		if e := classifyOpenFailure("test", tt.reopen, tt.system); !errors.Is(e, tt.expected) {
			t.Fatal(e)
		}
	}
}

func TestWindowsLockHandoffPreservesForeignFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), adminLockName)
	tries := 0
	_, _, err := acquireLock(func() (func(), bool, error) {
		tries++
		if tries == 1 {
			if e := os.WriteFile(path, []byte("foreign"), 0600); e != nil {
				t.Fatal(e)
			}
			return nil, false, classifyOpenFailure(path, true, windows.ERROR_FILE_NOT_FOUND)
		}
		return openLock(path, false)
	})
	if tries != 2 || !errors.Is(err, errLockUnsafe) {
		t.Fatal(tries, err)
	}
	if data, e := os.ReadFile(path); e != nil || string(data) != "foreign" {
		t.Fatal("file overwritten")
	}
}
