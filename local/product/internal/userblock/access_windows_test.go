//go:build windows && (amd64 || arm64)

package userblock

import (
	"golang.org/x/sys/windows"
	"testing"
)

// No live security objects are created, queried or modified here.
func TestObjectAccessDoesNotTrustGenericWritesOrUserOwner(t *testing.T) {
	cases := map[string]bool{
		"O:BAG:SYD:(A;;GA;;;BA)(A;;GA;;;SY)(A;;GR;;;BU)": true,
		"O:SYG:SYD:(A;;GA;;;SY)(A;;RC;;;WD)":             true,
		"O:SYG:SYD:(A;;SD;;;WD)":                         false,
		"O:SYG:SYD:(A;;WD;;;BU)":                         false,
		"O:SYG:SYD:(A;;WO;;;AU)":                         false,
		"O:SYG:SYD:(A;;GA;;;BU)":                         false,
		"O:SYG:SYD:(A;;GW;;;BU)":                         false,
		"O:BUG:SYD:(A;;GA;;;SY)":                         false,
		"O:SYG:SY":                                       false,
	}
	if reviewAccess(nil) == nil {
		t.Fatal("missing descriptor")
	}
	for s, ok := range cases {
		descriptor, e := windows.SecurityDescriptorFromString(s)
		if e != nil {
			t.Fatal(s, e)
		}
		if (reviewAccess(descriptor) == nil) != ok {
			t.Fatal(s)
		}
	}
}

func TestSpecificMappedWFPGrantsAndMixedACL(t *testing.T) {
	for text, expected := range map[string]uint32{
		"O:SYG:SYD:(A;;0x1;;;BU)":                               actrlAdd,
		"O:SYG:SYD:(A;;0x2;;;BU)":                               actrlAddLink,
		"O:SYG:SYD:(A;;0x8;;;AU)":                               actrlBeginWriteTxn,
		"O:SYG:SYD:(A;;0x400;;;WD)":                             actrlWrite,
		"O:SYG:SYD:(D;;0x400;;;BU)(A;;0x400;;;BU)(A;;0x1;;;AU)": actrlWrite | actrlAdd,
		"O:SYG:SYD:(A;;0x400;;;BA)(A;;0x10;;;BU)":               0,
		"O:SYG:SYD:(A;CIIO;0x400;;;BU)":                         0,
	} {
		sd, err := windows.SecurityDescriptorFromString(text)
		if err != nil {
			t.Fatal(text, err)
		}
		got := descriptorGrants(sd)
		if got.unknown || got.owner || got.unprotected || got.rights != expected {
			t.Fatal(text, got)
		}
	}
}

func TestMissingDACLDoesNotClearUnknownOwner(t *testing.T) {
	for _, tc := range []struct {
		descriptor string
		unknown    bool
		want       error
	}{
		{"G:SY", true, errUnknownAccess},
		{"O:SYG:SY", false, errReviewAccess},
	} {
		sd, err := windows.SecurityDescriptorFromString(tc.descriptor)
		if err != nil {
			t.Fatal(tc.descriptor, err)
		}
		g := descriptorGrants(sd)
		if !g.unprotected || g.unknown != tc.unknown || g.review() != tc.want {
			t.Errorf("%s: got %+v, review %v", tc.descriptor, g, g.review())
		}
	}
}
