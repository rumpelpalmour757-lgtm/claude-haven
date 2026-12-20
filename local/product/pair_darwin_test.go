//go:build darwin && havenpair

package main

import (
	"os"
	"syscall"
	"testing"
)

func TestDarwinPrivatePair(t *testing.T) {
	uid := os.Getuid()
	if uid < 30000 || uid >= 50000 || uid != os.Geteuid() || os.Getgid() != 20 || os.Getegid() != 20 {
		t.Fatal("expected a disposable staff account")
	}
	tag := os.Getenv("HAVEN_PAIR_TAG")
	testPrivatePair(t, "hvna"+tag, "hvnb"+tag, os.Getenv("HAVEN_PAIR_EXPECT_UID"), syscall.EACCES)
}
