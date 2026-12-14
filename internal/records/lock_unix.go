//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package records

import (
	"errors"
	"io/fs"
	"os"
	"runtime"
	"sync"
	"syscall"
)

func link(info fs.FileInfo) bool { return info.Mode()&fs.ModeSymlink != 0 }

// lock uses flock, which belongs to the open file description. Each access
// opens its own handle, so goroutines in one process exclude each other as
// well as separate processes. Closing the handle releases the lock.
// pinDir keeps the store's directory open until every Open of it is closed
// or collected (see releasePin). While it is open, the file system cannot
// give its inode number to a new directory made at the same path after this
// one is removed, so the identity check in openDir cannot be fooled by reuse.
func pinDir(path string, want fs.FileInfo) (*pin, error) {
	st, ok := want.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, ErrPath
	}
	key := pinKey{uint64(st.Dev), uint64(st.Ino)}
	pins.Lock()
	defer pins.Unlock()
	// Opens of one directory share one handle. A handle that is still held
	// keeps its inode, so an entry is always this same directory.
	if p := pins.m[key]; p != nil {
		p.refs++
		return p, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !os.SameFile(info, want) {
		f.Close()
		return nil, ErrPath
	}
	if pins.m == nil {
		pins.m = map[pinKey]*pin{}
	}
	p := &pin{key: key, file: f, refs: 1}
	pins.m[key] = p
	return p, nil
}

// pins finds the open handle of a directory by its device and inode, never
// by path. Each Open holds one reference; the handle is closed when the
// last one is released.
var pins struct {
	sync.Mutex
	m map[pinKey]*pin
}

type pinKey struct{ dev, ino uint64 }

type pin struct {
	key  pinKey
	file *os.File
	refs int
}

// releasePin gives back one Open's reference.
func releasePin(p *pin) {
	if p == nil {
		return
	}
	pins.Lock()
	defer pins.Unlock()
	if p.refs--; p.refs == 0 {
		delete(pins.m, p.key)
		p.file.Close()
	}
}

// linked reports a file that has more than one hard link.
func linked(info fs.FileInfo) bool {
	if info == nil {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Nlink > 1
}

func lock(file *os.File, exclusive bool) error {
	if exclusive {
		return flock(file, syscall.LOCK_EX)
	}
	return flock(file, syscall.LOCK_SH)
}

// tryLock takes an exclusive lock only if it is free now, else errBusy.
func tryLock(file *os.File) error {
	if err := flock(file, syscall.LOCK_EX|syscall.LOCK_NB); err != syscall.EWOULDBLOCK {
		return err
	}
	return errBusy
}

// unlock releases a lock before the handle is closed.
func unlock(file *os.File) error { return flock(file, syscall.LOCK_UN) }

// flock retries when a signal interrupts the call.
func flock(file *os.File, how int) error {
	defer runtime.KeepAlive(file)
	for {
		if e := syscall.Flock(int(file.Fd()), how); e != syscall.EINTR {
			return e
		}
	}
}

// syncDir makes a completed rename durable. A file system that cannot sync
// directories reports EINVAL or ENOTSUP; the rename is then as durable as
// that file system allows.
func syncDir(root *os.Root) error {
	d, err := root.Open(".")
	if err != nil {
		return err
	}
	err = d.Sync()
	if closeErr := d.Close(); err == nil {
		err = closeErr
	}
	if errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOTSUP) {
		return nil
	}
	return err
}

// lockStage: staging files are locked with flock like the control files.
const lockStage = true
