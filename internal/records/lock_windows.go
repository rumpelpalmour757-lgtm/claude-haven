package records

import (
	"errors"
	"io/fs"
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

func link(info fs.FileInfo) bool {
	if info.Mode()&fs.ModeSymlink != 0 {
		return true
	}
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return !ok || data.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

// pinDir does nothing on Windows. NTFS file IDs carry a sequence number, so
// a new directory does not take over the ID of a removed one, and an open
// handle could stop the user from removing the directory.
func pinDir(string, fs.FileInfo) (*pin, error) { return nil, nil }

type pin struct{}

func releasePin(*pin) {}

// linked reports false: the handle's attributes carry no link count here.
func linked(fs.FileInfo) bool { return false }

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	lockEx   = kernel32.NewProc("LockFileEx")
	unlockEx = kernel32.NewProc("UnlockFileEx")
)

// lock takes a shared or exclusive lock on the first byte. Closing the handle
// releases it.
func lock(file *os.File, exclusive bool) error {
	var at syscall.Overlapped
	const lockfileExclusiveLock = 2
	var flags uintptr
	if exclusive {
		flags = lockfileExclusiveLock
	}
	ret, _, err := lockEx.Call(file.Fd(), flags, 0, 1, 0, uintptr(unsafe.Pointer(&at)))
	runtime.KeepAlive(file)
	runtime.KeepAlive(&at)
	if ret == 0 {
		return err
	}
	return nil
}

// unlock releases the first byte at once. Windows may release a lock some
// time after its handle closes, so the gate is unlocked explicitly.
func unlock(file *os.File) error {
	var at syscall.Overlapped
	ret, _, err := unlockEx.Call(file.Fd(), 0, 1, 0, uintptr(unsafe.Pointer(&at)))
	runtime.KeepAlive(file)
	runtime.KeepAlive(&at)
	if ret == 0 {
		return err
	}
	return nil
}

// syncDir does nothing on Windows: a directory handle cannot be flushed
// there, and NTFS journals the rename itself.
func syncDir(*os.Root) error { return nil }

// lockStage is off here. A locked byte would block the writer's own writes,
// a second handle would block the rename, and open control files cannot be
// removed, so the case the lock guards against cannot happen.
const lockStage = false

// tryLock is never reached, because staging files are not locked here.
func tryLock(*os.File) error { return errors.ErrUnsupported }
