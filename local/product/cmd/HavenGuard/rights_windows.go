//go:build windows

package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
	"havenlocal/internal/lockplan"
)

// Called only during target selection for a new policy. Never gate removal
// or an inspection on rights lookup, which may fail after account deletion.
// https://learn.microsoft.com/windows/win32/api/ntsecapi/nf-ntsecapi-lsaenumerateaccountrights
func checkAccountRights(account string) error {
	if !lockplan.ValidSID(account) {
		return errRights
	}
	lsa := windows.NewLazySystemDLL("advapi32.dll")
	open := lsa.NewProc("LsaOpenPolicy")
	read := lsa.NewProc("LsaEnumerateAccountRights")
	free := lsa.NewProc("LsaFreeMemory")
	closePolicy := lsa.NewProc("LsaClose")
	if open.Find() != nil || read.Find() != nil || free.Find() != nil || closePolicy.Find() != nil {
		return errRights
	}
	const policyLookupNames = 0x00000800
	var handle windows.Handle
	var attrs windows.OBJECT_ATTRIBUTES // LSA requires all fields zero.
	status, _, _ := open.Call(0, uintptr(unsafe.Pointer(&attrs)), policyLookupNames,
		uintptr(unsafe.Pointer(&handle)))
	if uint32(status) != 0 || handle == 0 || handle == windows.InvalidHandle {
		return errRights
	}
	defer closePolicy.Call(uintptr(handle))
	return checkAssignments(account, func(name string) error {
		sid, err := windows.StringToSid(name)
		if err != nil || sid == nil || !sid.IsValid() || sid.String() != name {
			return errRights
		}
		return readAssignment(handle, read, free, sid)
	})
}

func readAssignment(handle windows.Handle, read, free *windows.LazyProc, sid *windows.SID) error {
	var list *windows.NTUnicodeString
	var count uint32
	status, _, _ := read.Call(uintptr(handle), uintptr(unsafe.Pointer(sid)),
		uintptr(unsafe.Pointer(&list)), uintptr(unsafe.Pointer(&count)))
	if uint32(status) != 0 {
		if count != 0 || list != nil {
			return errRights
		}
		return directRightsResult(uint32(status), nil)
	}
	if list == nil {
		return errRights
	}
	defer free.Call(uintptr(unsafe.Pointer(list)))
	if count == 0 || count > 128 {
		return errRights
	}
	return checkRightNames(unsafe.Slice(list, count))
}

// LSA strings are length-delimited in bytes and need not be NUL terminated.
func checkRightNames(list []windows.NTUnicodeString) error {
	names := make([]string, 0, len(list))
	for _, item := range list {
		if item.Buffer == nil || item.Length == 0 || item.Length > 256 || item.Length%2 != 0 ||
			item.MaximumLength < item.Length || item.MaximumLength%2 != 0 {
			return errRights
		}
		units := unsafe.Slice(item.Buffer, item.Length/2)
		for _, ch := range units {
			if ch == 0 {
				return errRights
			}
		}
		names = append(names, windows.UTF16ToString(units))
	}
	return directRightsResult(0, names)
}
