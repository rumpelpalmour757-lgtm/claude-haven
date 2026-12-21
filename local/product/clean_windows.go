package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// WTS_PROCESS_INFOW gives name and token SID in the same OS snapshot.
// No PID-to-token race, extra privileges, command lines or remote handles.
type cacheWTSProcess struct {
	session, pid uint32
	name         *uint16
	sid          *windows.SID
}

var cacheWTSList = windows.NewLazySystemDLL("wtsapi32.dll").NewProc("WTSEnumerateProcessesW")

func cacheClaudeIdle() bool {
	who, e := windows.GetCurrentProcessToken().GetTokenUser()
	if e != nil || who.User.Sid == nil || !who.User.Sid.IsValid() || cacheWTSList.Find() != nil {
		return false
	}
	var list *cacheWTSProcess
	var n uint32
	ok, _, _ := cacheWTSList.Call(0, 0, 1, uintptr(unsafe.Pointer(&list)), uintptr(unsafe.Pointer(&n)))
	if ok == 0 || list == nil {
		return false
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(list)))
	if n == 0 || n > 1<<20 {
		return false
	}
	var activity cacheActivity
	self := windows.GetCurrentProcessId()
	for _, p := range unsafe.Slice(list, n) {
		owner := cacheUnknown
		if p.sid != nil && p.sid.IsValid() {
			owner = cacheOther
			if p.sid.Equals(who.User.Sid) {
				owner = cacheCurrent
			}
		}
		if activity.busy(owner, p.pid == self, func() string { return windows.UTF16PtrToString(p.name) }) {
			return false
		}
	}
	return activity.sawSelf
}

func cacheUnique(f *os.File) bool {
	var i windows.ByHandleFileInformation
	return windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &i) == nil && i.NumberOfLinks == 1 && i.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) == 0
}
func cacheMoveExclusive(home, from, to, digest string) error {
	var dirs []windows.Handle
	defer func() {
		for _, h := range dirs {
			windows.CloseHandle(h)
		}
	}()
	// Lock each ancestor against rename while validating reparse tags. The
	// final rename uses the same file handle on which the digest was verified.
	hold := func(path string) error {
		p, e := windows.UTF16PtrFromString(path)
		if e != nil {
			return e
		}
		h, e := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES|windows.FILE_TRAVERSE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
		if e != nil {
			return e
		}
		dirs = append(dirs, h)
		var v windows.ByHandleFileInformation
		if windows.GetFileInformationByHandle(h, &v) != nil || v.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) != windows.FILE_ATTRIBUTE_DIRECTORY {
			return errCacheUnsafe
		}
		return nil
	}
	if hold(home) != nil {
		return errCacheUnsafe
	}
	for _, rel := range []string{from, to} {
		if !filepath.IsLocal(rel) {
			return errCacheUnsafe
		}
		d := home
		for _, part := range strings.Split(filepath.Dir(rel), string(filepath.Separator)) {
			d = filepath.Join(d, part)
			if hold(d) != nil {
				return errCacheUnsafe
			}
		}
	}
	p, e := windows.UTF16PtrFromString(filepath.Join(home, from))
	if e != nil {
		return e
	}
	h, e := windows.CreateFile(p, windows.GENERIC_READ|windows.DELETE, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return e
	}
	f := os.NewFile(uintptr(h), "cache")
	defer f.Close()
	v, e := cacheFingerprint(f)
	if e != nil || v.digest != digest {
		return errCacheUnsafe
	}
	name, e := windows.UTF16FromString(filepath.Base(to))
	var rename struct {
		Replace     uint32
		Destination windows.Handle
		Length      uint32
		Name        [128]uint16
	}
	if e != nil || len(name) > len(rename.Name) {
		return errCacheUnsafe
	}
	rename.Destination = dirs[len(dirs)-1]
	rename.Length = uint32(2 * (len(name) - 1))
	copy(rename.Name[:], name)
	return windows.NtSetInformationFile(h, &windows.IO_STATUS_BLOCK{}, (*byte)(unsafe.Pointer(&rename)), uint32(unsafe.Sizeof(rename)), windows.FileRenameInformation)
}

// cacheLock serializes cross-process cache park/restore operations using a
// per-user kernel named mutex (automatically abandoned/released on crash, zero
// extra files inside the quarantine shelf). Handles ERROR_ALREADY_EXISTS cleanly
// without leaking mutex handles and pins the goroutine to its OS thread while
// owning the mutex so ReleaseMutex always executes on the acquiring thread.
func cacheLock(home string) (func(), error) {
	sum := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(home))))
	name, err := windows.UTF16PtrFromString(`Local\HavenLocal-Cache-` + hex.EncodeToString(sum[:12]))
	if err != nil {
		return nil, errCacheUnsafe
	}
	m, err := windows.CreateMutex(nil, false, name)
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		if m != 0 {
			_ = windows.CloseHandle(m)
		}
		return nil, errCacheLocked
	}
	if m == 0 {
		return nil, errCacheLocked
	}
	runtime.LockOSThread()
	ev, waitErr := windows.WaitForSingleObject(m, 5000)
	if waitErr != nil || (ev != windows.WAIT_OBJECT_0 && ev != uint32(windows.WAIT_ABANDONED)) {
		_ = windows.CloseHandle(m)
		runtime.UnlockOSThread()
		return nil, errCacheLocked
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			_ = windows.ReleaseMutex(m)
			_ = windows.CloseHandle(m)
			runtime.UnlockOSThread()
		})
	}, nil
}
