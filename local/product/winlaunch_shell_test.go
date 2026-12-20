package main

import "testing"

func TestShellExecuteSucceeded(t *testing.T) {
	for _, tc := range []struct {
		r    uintptr
		want bool
	}{{0, false}, {2, false}, {5, false}, {31, false}, {32, false}, {33, true}, {42, true}, {1 << 20, true}} {
		if got := shellExecuteSucceeded(tc.r); got != tc.want {
			t.Fatalf("shellExecuteSucceeded(%d)=%v want %v", tc.r, got, tc.want)
		}
	}
}
