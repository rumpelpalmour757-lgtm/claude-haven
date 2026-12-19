package main

import "testing"

func TestUserEnumComplete(t *testing.T) {
	for _, tc := range []struct {
		n, total, limit uint32
		want            bool
	}{
		{0, 0, 65536, false},
		{1, 1, 65536, true},
		{1, 2, 65536, false},
		{2, 2, 2, true},
		{3, 3, 2, false},
	} {
		if got := userEnumComplete(tc.n, tc.total, tc.limit); got != tc.want {
			t.Fatalf("userEnumComplete(%d,%d,%d)=%v want %v", tc.n, tc.total, tc.limit, got, tc.want)
		}
	}
	if lgIncludeIndirect != 0x1 {
		t.Fatal("LG_INCLUDE_INDIRECT must be 0x1")
	}
}
