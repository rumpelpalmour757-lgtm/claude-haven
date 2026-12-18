//go:build darwin || windows

package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Opt-in live check of the operating system adapter, with synthetic data only.
func TestNativeScratch(t *testing.T) {
	if os.Getenv("HAVEN_TEST_NATIVE") != "1" {
		t.Skip("set HAVEN_TEST_NATIVE=1 under a disposable test user to run")
	}
	home, id, std, e := platformAccount()
	if e != nil {
		t.Fatal(e)
	}
	s := session{home, id, std}
	if e = s.validate(); e != nil {
		t.Fatal(e)
	}
	temp, e := os.MkdirTemp(home, "HavenLocal-Selftest-")
	if e != nil {
		t.Fatal("temporary directory failed")
	}
	defer os.Remove(temp)
	folder := filepath.Join(temp, "test")
	if e = privateDir(folder, true); e != nil {
		t.Fatal(e)
	}
	defer os.Remove(folder)
	if e = privateDir(folder, false); e != nil {
		t.Fatal(e)
	}
	if e = positive(folder); e != nil {
		t.Fatal("invalid control read/write")
	}
	t.Logf("current OS class: standard=%t; private scratch read/write verified", std)
}
