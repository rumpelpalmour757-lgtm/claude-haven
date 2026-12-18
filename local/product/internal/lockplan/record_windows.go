package lockplan

import (
	"errors"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// A machine-level recovery pointer, never taken as proof of filtering.
const registryPath = "SOFTWARE\\HavenLocalGuard"
const pointerName = "WorkUserV1"

var regFlushKey = windows.NewLazySystemDLL("advapi32.dll").NewProc("RegFlushKey")

func readPointer(k registry.Key) (string, error) {
	var raw [2 * (maxReceiptSID + 1)]byte
	n, t, e := k.GetValue(pointerName, raw[:])
	if errors.Is(e, registry.ErrNotExist) {
		return "", nil
	}
	if e != nil || t != registry.SZ || n < 0 || n > len(raw) {
		return "", ErrReceipt
	}
	return decodePointer(raw[:n])
}

func Recorded() (string, error) {
	k, e := registry.OpenKey(registry.LOCAL_MACHINE, registryPath, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if errors.Is(e, registry.ErrNotExist) {
		return "", nil
	}
	if e != nil {
		return "", ErrReceipt
	}
	defer k.Close()
	return readPointer(k)
}

// Only a successful mutation of this single recovery pointer warrants a
// synchronous hive flush. No status query or network probe calls RegFlushKey.
func changePointer(k registry.Key, old, next string) error {
	if regFlushKey.Find() != nil {
		return ErrReceipt
	}
	return persistPointer(old, next, func() (string, error) { return readPointer(k) }, func() error {
		if next == "" {
			return k.DeleteValue(pointerName)
		}
		return k.SetStringValue(pointerName, next)
	}, func() error {
		r, _, _ := regFlushKey.Call(uintptr(k))
		if r != 0 {
			return ErrReceipt
		}
		return nil
	})
}

// Record is create-only. Removal must specify the expected SID via Forget.
func Record(sid string) error {
	if !ValidSID(sid) {
		return ErrTarget
	}
	k, _, e := registry.CreateKey(registry.LOCAL_MACHINE, registryPath, registry.SET_VALUE|registry.QUERY_VALUE|registry.WOW64_64KEY)
	if e != nil {
		return ErrReceipt
	}
	defer k.Close()
	return changePointer(k, "", sid)
}

// Forget never creates a missing key. All reads, deletion and the flush use
// the same open key under the manager's lock. Other admins are not sandboxed.
func Forget(expected string) error {
	if !ValidSID(expected) {
		return ErrReceipt
	}
	k, e := registry.OpenKey(registry.LOCAL_MACHINE, registryPath, registry.SET_VALUE|registry.QUERY_VALUE|registry.WOW64_64KEY)
	if e != nil {
		return ErrReceipt
	}
	defer k.Close()
	return changePointer(k, expected, "")
}
