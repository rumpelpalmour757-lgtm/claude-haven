//go:build windows

package main

import (
	"testing"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// No policy handle is opened during these tests.
func TestLengthDelimitedLSAStrings(t *testing.T) {
	units := utf16.Encode([]rune("SeDebugPrivilege"))
	n := uint16(2 * len(units))
	item := windows.NTUnicodeString{Length: n, MaximumLength: n, Buffer: &units[0]}
	if err := checkRightNames([]windows.NTUnicodeString{item}); err != errPowerfulRight {
		t.Fatal(err)
	}
	for _, bad := range []windows.NTUnicodeString{
		{Length: 2, MaximumLength: 2},
		{Length: n - 1, MaximumLength: n, Buffer: item.Buffer},
		{Length: n, MaximumLength: n - 2, Buffer: item.Buffer},
		{Length: 258, MaximumLength: 258, Buffer: item.Buffer},
	} {
		if err := checkRightNames([]windows.NTUnicodeString{bad}); err != errRights {
			t.Fatal("malformed record accepted")
		}
	}
	units[3] = 0
	if err := checkRightNames([]windows.NTUnicodeString{item}); err != errRights {
		t.Fatal("embedded NUL accepted")
	}
	if uint32(windows.STATUS_OBJECT_NAME_NOT_FOUND) != noPolicyAccount {
		t.Fatal("NTSTATUS mismatch")
	}
}
