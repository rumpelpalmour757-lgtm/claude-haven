package userblock

import (
	"encoding/binary"
	"testing"
)

// Simulate our one-allow-ACE match, without calling any native API.
func testMatch() []byte {
	var data [64]byte
	data[0], data[2], data[3], data[16] = 1, 4, 128, 20
	data[20], data[22], data[24] = 2, 44, 1
	data[30], data[32] = 36, 1
	data[36], data[37], data[43], data[44] = 1, 5, 5, 21
	for i, n := range []uint32{417928, 0, 4294967295, 1001} {
		binary.LittleEndian.PutUint32(data[48+4*i:], n)
	}
	return data[:]
}
func TestRecoveryDecodesBoundedDescriptor(t *testing.T) {
	good := testMatch()
	if got := matchSID(good); got != "S-1-5-21-417928-0-4294967295-1001" {
		t.Fatal(got)
	}
	for n := 0; n < len(good); n++ {
		if matchSID(good[:n]) != "" {
			t.Fatal("truncated input", n)
		}
	}
	for _, i := range []int{0, 2, 3, 16, 19, 22, 23, 24, 28, 29, 30, 32, 36, 37, 38, 43, 44, 45} {
		bad := testMatch()
		bad[i] ^= 0xff
		if matchSID(bad) != "" {
			t.Fatal("malformed descriptor", i)
		}
	}
	bad := testMatch()
	binary.LittleEndian.PutUint32(bad[60:], 500)
	if matchSID(bad) != "" {
		t.Fatal("accepted privileged SID")
	}
}

func TestHintsRequireAtLeastOneOwnedFilter(t *testing.T) {
	const a = "S-1-5-21-1-2-3-1001"
	const b = "S-1-5-21-1-2-3-1002"
	const c = "S-1-5-21-1-2-3-1003"
	group := map[string]bool{a: true, c: true}
	found, e := verifiedHints(group, func(sid string) (uint8, error) {
		return map[string]uint8{a: complete, b: 1, c: 3}[sid], nil
	})
	if e != nil || len(found) != 2 || found[0] != a || found[1] != c {
		t.Fatal(found, e)
	}
	group[b] = true
	for _, mode := range []string{"foreign", "unknown-bit", "orphan", "vanished"} {
		found, e = verifiedHints(group, func(sid string) (uint8, error) {
			if sid != b {
				return complete, nil
			}
			if mode == "foreign" {
				return 0, errConflict
			}
			if mode == "orphan" {
				return 1, nil
			}
			if mode == "vanished" {
				return 0, nil
			}
			return 128, nil
		})
		if e == nil || len(found) != 0 {
			t.Fatal(mode, found, e)
		}
	}
	found, e = verifiedHints(map[string]bool{"invalid": true}, nil)
	if e == nil || len(found) != 0 {
		t.Fatal("malformed SID")
	}
}
