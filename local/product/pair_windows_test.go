//go:build windows && havenpair

package main

import (
	"os"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsPrivatePair(t *testing.T) {
	tag := os.Getenv("HAVEN_PAIR_TAG")
	testPrivatePair(t, "HvnA"+tag, "HvnB"+tag, os.Getenv("HAVEN_PAIR_EXPECT_SID"), windows.ERROR_ACCESS_DENIED)
}
