//go:build darwin || linux

package main

import (
	"errors"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

func cacheUnique(f *os.File) bool {
	var st unix.Stat_t
	return unix.Fstat(int(f.Fd()), &st) == nil && st.Nlink == 1 && st.Uid == uint32(os.Getuid())
}

func cacheOpenParent(home, rel string) (int, error) {
	if !filepath.IsLocal(rel) {
		return -1, errCacheUnsafe
	}
	const flags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	fd, e := unix.Open(home, flags, 0)
	if e != nil {
		return -1, e
	}
	for _, part := range strings.Split(filepath.Dir(rel), "/") {
		next, err := unix.Openat(fd, part, flags, 0)
		unix.Close(fd)
		if err != nil {
			return -1, err
		}
		fd = next
	}
	return fd, nil
}
func cacheMoveExclusive(home, from, to, digest string) error {
	old, e := cacheOpenParent(home, from)
	if e != nil {
		return e
	}
	defer unix.Close(old)
	dst, e := cacheOpenParent(home, to)
	if e != nil {
		return e
	}
	defer unix.Close(dst)
	leaf := filepath.Base(from)
	fd, e := unix.Openat(old, leaf, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if e != nil {
		return e
	}
	f := os.NewFile(uintptr(fd), leaf)
	defer f.Close()
	it, e := cacheFingerprint(f)
	if e != nil || it.digest != digest {
		return errCacheUnsafe
	}
	var v, p unix.Stat_t
	if unix.Fstat(fd, &v) != nil || unix.Fstatat(old, leaf, &p, unix.AT_SYMLINK_NOFOLLOW) != nil || v.Dev != p.Dev || v.Ino != p.Ino || p.Nlink != 1 {
		return errCacheUnsafe
	}
	return cacheRename(old, leaf, dst, filepath.Base(to))
}

// cacheLock serializes cross-process cache park/restore operations via flock on
// the quarantine shelf directory descriptor itself (zero extra files on disk;
// kernel automatically releases on process crash). Uses bounded waiting so a
// stalled peer surfaces errCacheLocked instead of blocking indefinitely.
func cacheLock(home string) (func(), error) {
	shelf := filepath.Join(home, cacheShelf)
	fd, err := unix.Open(shelf, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errCacheUnsafe
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		err = unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			break
		}
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EAGAIN) {
			_ = unix.Close(fd)
			return nil, errCacheLocked
		}
		if !time.Now().Before(deadline) {
			_ = unix.Close(fd)
			return nil, errCacheLocked
		}
		time.Sleep(10 * time.Millisecond)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			_ = unix.Flock(fd, unix.LOCK_UN)
			_ = unix.Close(fd)
		})
	}, nil
}
