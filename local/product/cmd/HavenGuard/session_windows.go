//go:build windows

package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// Ask the console owner, independently of the process environment or the
// username in the elevated token. This path is NEVER needed to remove rules.
func sessionField(session, class uint32) (string, error) {
	query := windows.NewLazySystemDLL("wtsapi32.dll").NewProc("WTSQuerySessionInformationW")
	if query.Find() != nil {
		return "", errSession
	}
	var ptr *uint16
	var size uint32
	ok, _, _ := query.Call(0, uintptr(session), uintptr(class),
		uintptr(unsafe.Pointer(&ptr)), uintptr(unsafe.Pointer(&size)))
	if ok == 0 || ptr == nil {
		return "", errSession
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(ptr)))
	if size < 4 || size > 2048 || size%2 != 0 {
		return "", errSession
	}
	data := unsafe.Slice(ptr, size/2)
	if data[len(data)-1] != 0 {
		return "", errSession
	}
	for _, ch := range data[:len(data)-1] {
		if ch == 0 {
			return "", errSession
		}
	}
	return windows.UTF16ToString(data), nil
}

func confirmConsole(admin string) error {
	const wtsUserName, wtsDomainName = 5, 7
	var session uint32
	if windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session) != nil ||
		!activeDesktop(session, windows.WTSGetActiveConsoleSessionId()) {
		return errSession
	}
	computer, err := windows.ComputerName()
	if err != nil {
		return errSession
	}
	domain, err := sessionField(session, wtsDomainName)
	if err != nil {
		return errSession
	}
	user, err := sessionField(session, wtsUserName)
	if err != nil {
		return errSession
	}
	// Resolve against the local SAM specifically. No unqualified name lookup.
	name, err := windows.UTF16PtrFromString(user)
	if err != nil || user == "" {
		return errSession
	}
	var buf *byte
	err = windows.NetUserGetInfo(nil, name, 23, &buf)
	if buf != nil {
		defer windows.NetApiBufferFree(buf)
	}
	if err != nil || buf == nil {
		return errSession
	}
	info := (*guardInfo23)(unsafe.Pointer(buf))
	if info.sid == nil || !info.sid.IsValid() || info.name == nil ||
		info.flags&(guardUserNormal|guardUserDisabled) != guardUserNormal ||
		!sameConsoleIdentity(computer, domain, user, windows.UTF16PtrToString(info.name), admin, info.sid.String()) ||
		!activeDesktop(session, windows.WTSGetActiveConsoleSessionId()) {
		return errSession
	}
	return nil
}
