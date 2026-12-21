//go:build windows && (amd64 || arm64)

package userblock

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	engineSecurity = fwp.NewProc("FwpmEngineGetSecurityInfo0")
	layerSecurity  = fwp.NewProc("FwpmSubLayerGetSecurityInfoByKey0")
	filterSecurity = fwp.NewProc("FwpmFilterGetSecurityInfoByKey0")
)

func trustedOwner(s *windows.SID) bool {
	return s != nil && s.IsValid() && (s.IsWellKnown(windows.WinLocalSystemSid) || s.IsWellKnown(windows.WinBuiltinAdministratorsSid))
}

// An allow entry is a lead for an administrator. It is not proof of effective
// access through a real token. No DACL assessment grants modification rights.
func descriptorGrants(sd *windows.SECURITY_DESCRIPTOR) grants {
	var g grants
	if sd == nil || !sd.IsValid() {
		return grants{unknown: true}
	}
	owner, _, e := sd.Owner()
	if e != nil || owner == nil || !owner.IsValid() {
		g.unknown = true
	} else {
		g.owner = !trustedOwner(owner)
	}
	dacl, _, e := sd.DACL()
	if e != nil {
		// Distinguish a missing DACL from an API/format failure. Only the
		// former is evidence that this descriptor lacks access controls.
		g.unprotected = errors.Is(e, windows.ERROR_OBJECT_NOT_FOUND)
		g.unknown = g.unknown || !g.unprotected
		return g
	}
	if dacl == nil {
		g.unprotected = true
		return g
	}
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if windows.GetAce(dacl, i, &ace) != nil || ace == nil {
			g.unknown = true
			continue
		}
		if ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 || ace.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE {
			continue
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Header.AceSize < 16 {
			g.unknown = true
			continue
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if !sid.IsValid() || sid.Len()+8 > int(ace.Header.AceSize) {
			g.unknown = true
			continue
		}
		if !trustedOwner(sid) {
			g.rights |= uint32(ace.Mask) & writeRights
		}
	}
	return g
}

func reviewAccess(sd *windows.SECURITY_DESCRIPTOR) error {
	return descriptorGrants(sd).review()
}

func (m *engine) readAccess(index int) grants {
	var sd *windows.SECURITY_DESCRIPTOR
	const info = windows.OWNER_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION
	var r uintptr
	if index == 0 {
		// Engine function has no GUID parameter.
		if engineSecurity.Find() != nil {
			return grants{unknown: true}
		}
		r, _, _ = engineSecurity.Call(m.h, uintptr(info), 0, 0, 0, 0, uintptr(unsafe.Pointer(&sd)))
	} else {
		// A NULL key requests the container, not an object with a zero GUID.
		var fn *windows.LazyProc
		var key *guid
		switch index {
		case 1:
			fn = layerSecurity
		case 2:
			fn = filterSecurity
		case 3:
			fn, key = layerSecurity, &m.sub.Key
		default:
			if index < 4 || index-4 >= len(m.rules) {
				return grants{unknown: true}
			}
			fn, key = filterSecurity, &m.rules[index-4].Key
		}
		if fn.Find() != nil {
			return grants{unknown: true}
		}
		r, _, _ = fn.Call(m.h, uintptr(unsafe.Pointer(key)), uintptr(info), 0, 0, 0, 0, uintptr(unsafe.Pointer(&sd)))
	}
	if r != 0 || sd == nil {
		return grants{unknown: true}
	}
	defer func() { releaseMemory.Call(uintptr(unsafe.Pointer(&sd))) }()
	return descriptorGrants(sd)
}

// AccessReport checks DACL evidence separately from the user-match SD. It
// never changes the policy, containers, ownership or inheritance.
func AccessReport(sid string) ([]string, error) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return nil, errUnknownAccess
	}
	m, e := open(sid)
	if e != nil {
		return nil, e
	}
	defer m.close()
	if e = m.begin(true); e != nil {
		return nil, e
	}
	defer m.abort()
	if mask, e := m.inspect(); e != nil {
		return nil, e
	} else if mask != complete {
		return nil, errUnknownAccess
	}
	return summarizeAccess(m.readAccess)
}

func CheckObjectAccess(sid string) error {
	_, err := AccessReport(sid)
	return err
}
