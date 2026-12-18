//go:build windows && (amd64 || arm64)

package userblock

// Native layouts from the Windows SDK (fwpmu.h, fwpmtypes.h, fwptypes.h).
// WFP returns a DWORD directly; do not treat GetLastError as the result.
// Filter objects and sublayer are persistent. No engine service, callout,
// third-party provider, dynamic redirect or system firewall default is changed.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	namePrefix             = "Haven Local / Offline / "
	descriptionPrefix      = "Haven per-user policy v1 / "
	persisted              = 0x1
	txnReadOnly            = 0x1
	actionBlock            = 0x1001
	kindUint64             = 4
	kindSecurityDescriptor = 14
	matchEqual             = 0
	matchFilterAccess      = 1
	authWinNT              = 10
)

type guid = windows.GUID
type displayData struct{ Name, Description *uint16 }
type byteBlob struct {
	Size uint32
	Data *byte
}
type sublayer struct {
	Key      guid
	Display  displayData
	Flags    uint32
	Provider *guid
	Data     byteBlob
	Weight   uint16
}
type conditionValue struct {
	Kind uint32
	SD   *byteBlob
}
type condition struct {
	Field guid
	Match uint32
	Value conditionValue
}
type weight struct {
	Kind uint32
	U64  *uint64
}
type action struct {
	Kind uint32
	Key  guid
}
type filter struct {
	Key        guid
	Display    displayData
	Flags      uint32
	Provider   *guid
	Data       byteBlob
	Layer      guid
	Sublayer   guid
	Weight     weight
	Count      uint32
	Conditions *condition
	Action     action
	Context    [2]uint64
	Reserved   *guid
	ID         uint64
	Effective  weight
}

// Assert both size and important offsets at compile time on both Windows ABIs.
var (
	_ [200]byte = [unsafe.Sizeof(filter{})]byte{}
	_ [72]byte  = [unsafe.Sizeof(sublayer{})]byte{}
	_ [40]byte  = [unsafe.Sizeof(condition{})]byte{}
	_ [24]byte  = [unsafe.Offsetof(condition{}.Value)]byte{}
	_ [64]byte  = [unsafe.Offsetof(filter{}.Layer)]byte{}
	_ [120]byte = [unsafe.Offsetof(filter{}.Conditions)]byte{}
	_ [128]byte = [unsafe.Offsetof(filter{}.Action)]byte{}
	_ [152]byte = [unsafe.Offsetof(filter{}.Context)]byte{}
	_ [184]byte = [unsafe.Offsetof(filter{}.Effective)]byte{}
)

var (
	// FWPM_CONDITION_ALE_USER_ID
	localUser = guid{Data1: 0xaf043a0a, Data2: 0xb34d, Data3: 0x4f86, Data4: [8]byte{0x97, 0x9c, 0xc9, 0x03, 0x71, 0xaf, 0x6e, 0x66}}
	// FWPM_LAYER_ALE_AUTH_CONNECT_V4/V6, ALE_AUTH_RECV_ACCEPT_V4/V6.
	layers = [...]guid{
		{Data1: 0xc38d57d1, Data2: 0x05a7, Data3: 0x4c33, Data4: [8]byte{0x90, 0x4f, 0x7f, 0xbc, 0xee, 0xe6, 0x0e, 0x82}},
		{Data1: 0x4a72393b, Data2: 0x319f, Data3: 0x44bc, Data4: [8]byte{0x84, 0xc3, 0xba, 0x54, 0xdc, 0xb3, 0xb6, 0xb4}},
		{Data1: 0xe1cd9fe7, Data2: 0xf4b5, Data3: 0x4273, Data4: [8]byte{0x96, 0xc0, 0x59, 0x2e, 0x48, 0x7b, 0x86, 0x50}},
		{Data1: 0xa3b42c97, Data2: 0x9f04, Data3: 0x4672, Data4: [8]byte{0xb8, 0x7e, 0xce, 0xe9, 0xc4, 0x83, 0x25, 0x7f}},
	}
	fwp           = windows.NewLazySystemDLL("fwpuclnt.dll")
	engineOpen    = fwp.NewProc("FwpmEngineOpen0")
	engineClose   = fwp.NewProc("FwpmEngineClose0")
	txBegin       = fwp.NewProc("FwpmTransactionBegin0")
	txCommit      = fwp.NewProc("FwpmTransactionCommit0")
	txAbort       = fwp.NewProc("FwpmTransactionAbort0")
	layerGet      = fwp.NewProc("FwpmSubLayerGetByKey0")
	layerAdd      = fwp.NewProc("FwpmSubLayerAdd0")
	layerRemove   = fwp.NewProc("FwpmSubLayerDeleteByKey0")
	filterGet     = fwp.NewProc("FwpmFilterGetByKey0")
	filterAdd     = fwp.NewProc("FwpmFilterAdd0")
	filterRemove  = fwp.NewProc("FwpmFilterDeleteByKey0")
	releaseMemory = fwp.NewProc("FwpmFreeMemory0")
)

func userDescriptor(sid string) (*byteBlob, error) {
	if !validSID(sid) {
		return nil, errSID
	}
	parsed, e := windows.StringToSid(sid)
	if e != nil || !parsed.IsValid() || parsed.String() != sid {
		return nil, errSID
	}
	// This ACE only tells the WFP matcher whose sockets are in scope.
	// It is not a network permit. Access to the policy objects uses the
	// default BFE security descriptor, not this descriptor.
	d, e := windows.SecurityDescriptorFromString("O:SYG:SYD:(A;;0x00000001;;;" + sid + ")")
	if e != nil || !d.IsValid() {
		return nil, errSID
	}
	ctl, _, e := d.Control()
	if e != nil || ctl&windows.SE_SELF_RELATIVE == 0 || ctl&windows.SE_DACL_PRESENT == 0 {
		return nil, errSID
	}
	acl, _, e := d.DACL()
	if e != nil || acl == nil || acl.AceCount != 1 {
		return nil, errSID
	}
	var a *windows.ACCESS_ALLOWED_ACE
	if windows.GetAce(acl, 0, &a) != nil || a == nil || a.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE ||
		a.Header.AceFlags != 0 || a.Mask != matchFilterAccess || int(a.Header.AceSize) != 8+parsed.Len() {
		return nil, errSID
	}
	only := (*windows.SID)(unsafe.Pointer(&a.SidStart))
	if !only.IsValid() || !only.Equals(parsed) {
		return nil, errSID
	}
	return &byteBlob{d.Length(), (*byte)(unsafe.Pointer(d))}, nil
}

func metadata(sid string, i int) (guid, displayData, byteBlob) {
	marker := identifier(sid, i)
	var key guid
	key.Data1 = binary.BigEndian.Uint32(marker[:4])
	key.Data2 = binary.BigEndian.Uint16(marker[4:6])
	key.Data3 = (binary.BigEndian.Uint16(marker[6:8]) & 0x0fff) | 0x8000
	copy(key.Data4[:], marker[8:16])
	key.Data4[0] = key.Data4[0]&0x3f | 0x80
	label := [count]string{"Account policy", "Outbound IPv4", "Outbound IPv6", "Inbound IPv4", "Inbound IPv6"}[i]
	name, _ := windows.UTF16PtrFromString(namePrefix + label)
	descr, _ := windows.UTF16PtrFromString(fmt.Sprintf(descriptionPrefix+"%x", marker[:8]))
	return key, displayData{name, descr}, byteBlob{uint32(len(marker)), &marker[0]}
}

type engine struct {
	h     uintptr
	sub   sublayer
	rules [count - 1]filter
}

func plan(sid string) (*engine, error) {
	sd, err := userDescriptor(sid)
	if err != nil {
		return nil, err
	}
	m := new(engine)
	m.sub.Key, m.sub.Display, m.sub.Data = metadata(sid, 0)
	m.sub.Flags = persisted
	m.sub.Weight = 0x7000
	cond := &condition{localUser, matchEqual, conditionValue{kindSecurityDescriptor, sd}}
	amount := ^uint64(0)
	for i, layer := range layers {
		f := &m.rules[i]
		f.Key, f.Display, f.Data = metadata(sid, i+1)
		f.Flags = persisted
		f.Layer = layer
		f.Sublayer = m.sub.Key
		f.Weight = weight{kindUint64, &amount}
		f.Count = 1
		f.Conditions = cond
		f.Action.Kind = actionBlock
	}
	return m, nil
}

func sameData(a, b byteBlob) bool {
	if a.Size != b.Size || a.Size == 0 || a.Data == nil || b.Data == nil {
		return false
	}
	return bytes.Equal(unsafe.Slice(a.Data, a.Size), unsafe.Slice(b.Data, b.Size))
}
func sameDisplay(a, b displayData) bool {
	return a.Name != nil && a.Description != nil && b.Name != nil && b.Description != nil &&
		windows.UTF16PtrToString(a.Name) == windows.UTF16PtrToString(b.Name) &&
		windows.UTF16PtrToString(a.Description) == windows.UTF16PtrToString(b.Description)
}
func ownsLayer(a, b *sublayer) bool { return len(layerDifferences(a, b)) == 0 }
func ownsFilter(a, b *filter) bool  { return len(filterDifferences(a, b)) == 0 }

func result(op string, r uintptr) error {
	if uint32(r) == 0 {
		return nil
	}
	return fmt.Errorf("WFP %s失败（0x%08X）。", op, uint32(r))
}

func open(sid string) (*engine, error) {
	m, e := plan(sid)
	if e != nil {
		return nil, e
	}
	if err := m.connect(); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *engine) connect() error {
	for _, p := range []*windows.LazyProc{engineOpen, engineClose, txBegin, txCommit, txAbort, layerGet, layerAdd, layerRemove, filterGet, filterAdd, filterRemove, releaseMemory} {
		if p.Find() != nil {
			return errors.New("找不到 Windows 筛选平台所需接口。")
		}
	}
	r, _, _ := engineOpen.Call(0, authWinNT, 0, 0, uintptr(unsafe.Pointer(&m.h)))
	if e := result("打开引擎", r); e != nil {
		return e
	}
	if m.h == 0 {
		return errors.New("无法打开 Windows 筛选平台。")
	}
	return nil
}
func (m *engine) close() { engineClose.Call(m.h) }
func (m *engine) begin(readOnly bool) error {
	var flag uintptr
	if readOnly {
		flag = txnReadOnly
	}
	r, _, _ := txBegin.Call(m.h, flag)
	return result("启动事务", r)
}
func (m *engine) commit() error {
	r, _, _ := txCommit.Call(m.h)
	return result("提交事务", r)
}
func (m *engine) abort() { txAbort.Call(m.h) }

func (m *engine) inspect() (uint8, error) {
	var mask uint8
	var conflicts []error
	var sub *sublayer
	rc, _, _ := layerGet.Call(m.h, uintptr(unsafe.Pointer(&m.sub.Key)), uintptr(unsafe.Pointer(&sub)))
	if uint32(rc) == 0 {
		fields := layerDifferences(sub, &m.sub)
		if sub != nil {
			releaseMemory.Call(uintptr(unsafe.Pointer(&sub)))
		}
		if len(fields) != 0 {
			conflicts = append(conflicts, objectConflict(0, m.sub.Key, fields))
		} else {
			mask = 1
		}
	} else if uint32(rc) != uint32(windows.FWP_E_SUBLAYER_NOT_FOUND) {
		return 0, result("查询专用子层", rc)
	}
	for i := range m.rules {
		expected := &m.rules[i]
		var f *filter
		rc, _, _ = filterGet.Call(m.h, uintptr(unsafe.Pointer(&expected.Key)), uintptr(unsafe.Pointer(&f)))
		if uint32(rc) == uint32(windows.FWP_E_FILTER_NOT_FOUND) {
			continue
		}
		if e := result("查询账户规则", rc); e != nil {
			return 0, errors.Join(append(conflicts, e)...)
		}
		fields := filterDifferences(f, expected)
		if f != nil {
			releaseMemory.Call(uintptr(unsafe.Pointer(&f)))
		}
		if len(fields) != 0 {
			conflicts = append(conflicts, objectConflict(i+1, expected.Key, fields))
		} else {
			mask |= 1 << (i + 1)
		}
	}
	// An admin may need all mismatches, but a single conflict invalidates
	// the entire transaction. No partial ownership result is ever released.
	if len(conflicts) != 0 {
		return 0, errors.Join(conflicts...)
	}
	return mask, nil
}

func (m *engine) change(i int, block bool) error {
	var r uintptr
	switch {
	case i == 0 && block:
		r, _, _ = layerAdd.Call(m.h, uintptr(unsafe.Pointer(&m.sub)), 0)
	case i == 0:
		r, _, _ = layerRemove.Call(m.h, uintptr(unsafe.Pointer(&m.sub.Key)))
	case block:
		r, _, _ = filterAdd.Call(m.h, uintptr(unsafe.Pointer(&m.rules[i-1])), 0, 0)
	default:
		r, _, _ = filterRemove.Call(m.h, uintptr(unsafe.Pointer(&m.rules[i-1].Key)))
	}
	runtime.KeepAlive(m)
	if err := result("更新账户规则", r); err != nil {
		key := m.sub.Key
		if i > 0 {
			key = m.rules[i-1].Key
		}
		return fmt.Errorf("%w %s · 本机键 %s，保留登记并核对对象引用。", err, objectNames[i], key.String())
	}
	return nil
}

// Set requires an elevated local administrator, a *different* verified standard
// work user, and the caller's explicit authorization. Only the caller knows
// which local profile was designated for work. Recheck membership there.
func Set(sid string, blocked bool) error {
	if !validSID(sid) {
		return errSID
	}
	token := windows.GetCurrentProcessToken()
	if !token.IsElevated() {
		return errors.New("请使用已提升权限的管理工具。")
	}
	target, e := windows.StringToSid(sid)
	if e != nil || !target.IsValid() || target.String() != sid {
		return errSID
	}
	current, e := token.GetTokenUser()
	if e != nil || current == nil || current.User.Sid == nil || (blocked && current.User.Sid.Equals(target)) {
		return errSID
	}
	// Refuse domain, service, group and orphaned SIDs during installation.
	// Removing an already-owned policy does not require the account to persist.
	if blocked {
		machine, e := windows.ComputerName()
		if e != nil || machine == "" {
			return errSID
		}
		account, domain, kind, e := target.LookupAccount("")
		if e != nil || kind != windows.SidTypeUser || account == "" || !strings.EqualFold(domain, machine) {
			return errSID
		}
	}
	m, e := open(sid)
	if e != nil {
		return e
	}
	defer m.close()
	return apply(m, blocked)
}

// Status checks actual committed native WFP objects, not local preferences.
// False with an error is indeterminate and must never be displayed as online.
func Status(sid string) (bool, error) {
	m, e := open(sid)
	if e != nil {
		return false, e
	}
	defer m.close()
	return observe(m)
}

// Owned can find exact partial sets even when the recovery receipt is lost.
// inspect() rejects any conflicting object before any removal is attempted.
func Owned(sid string) (bool, error) {
	m, e := open(sid)
	if e != nil {
		return false, e
	}
	defer m.close()
	mask, e := execute(m, true, false)
	return mask != 0 && e == nil, e
}
func Inconsistent(e error) bool { return errors.Is(e, errPartial) || errors.Is(e, errConflict) }
