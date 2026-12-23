package userblock

import (
	"encoding/binary"
	"fmt"
	"sort"
)

// Read only the fixed layout used by our self-relative match descriptor.
// All external byte offsets are checked before use. A decoded SID is just a
// hint and must subsequently pass full native descriptor and plan comparison.
func matchSID(data []byte) string {
	if len(data) < 20 || len(data) > 512 || data[0] != 1 {
		return ""
	}
	le := binary.LittleEndian
	if le.Uint16(data[2:])&0x8004 != 0x8004 {
		return ""
	}
	off := le.Uint32(data[16:20])
	const entryBytes = 8 + 28 // ACCESS_ALLOWED_ACE header/mask and five-subauthority SID
	if off < 20 || off%4 != 0 || uint64(off)+8+entryBytes > uint64(len(data)) {
		return ""
	}
	acl := data[off:]
	size := int(le.Uint16(acl[2:]))
	if size < 8+entryBytes || size > len(acl) || le.Uint16(acl[4:]) != 1 {
		return ""
	}
	ace := acl[8:]
	if ace[0] != 0 || ace[1] != 0 || le.Uint16(ace[2:]) != entryBytes || le.Uint32(ace[4:]) != 1 {
		return ""
	}
	raw := ace[8 : 8+28]
	if string(raw[:12]) != "\x01\x05\x00\x00\x00\x00\x00\x05\x15\x00\x00\x00" {
		return ""
	}
	sid := fmt.Sprintf("S-1-5-21-%d-%d-%d-%d", le.Uint32(raw[12:]), le.Uint32(raw[16:]), le.Uint32(raw[20:]), le.Uint32(raw[24:]))
	if !validSID(sid) {
		return ""
	}
	return sid
}

// Only report candidates with at least one fully verified filter. A sublayer
// alone cannot identify an account. Never release a partial result on error.
func verifiedHints(candidates map[string]bool, inspect func(string) (uint8, error)) ([]string, error) {
	var found []string
	for sid := range candidates {
		if !validSID(sid) {
			return nil, errSID
		}
		mask, e := inspect(sid)
		if e != nil {
			return nil, e
		}
		if mask & ^complete != 0 {
			return nil, errConflict
		}
		if mask&^1 == 0 {
			return nil, fmt.Errorf("%w 未核实到任何匹配规则，保留登记与原 SID。", errConflict)
		}
		found = append(found, sid)
	}
	sort.Strings(found)
	return found, nil
}
