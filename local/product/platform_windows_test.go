//go:build windows

package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsWorkspaceACLPrivate(t *testing.T) {
	dir := t.TempDir()
	if err := platformSecureDir(dir); err != nil {
		t.Fatalf("secure empty dir: %v", err)
	}
	if err := platformCheckDir(dir); err != nil {
		t.Fatalf("check secured dir: %v", err)
	}
	child := filepath.Join(dir, "child.txt")
	if err := os.WriteFile(child, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := platformCheckDir(dir); err != nil {
		t.Fatalf("secured dir with child should still be private: %v", err)
	}
	if err := platformSecureDir(dir); err == nil {
		t.Fatal("re-initializing a non-empty directory must be refused")
	}
}

func TestWindowsPlatformPlainMissing(t *testing.T) {
	if err := platformPlain(filepath.Join(t.TempDir(), "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing path error = %v", err)
	}
}

func TestWindowsLocalControlAccount(t *testing.T) {
	_, id, _, err := platformAccount()
	if err != nil || id == "" {
		t.Fatalf("current account: %v", err)
	}
	if !localControlAccount(id) {
		t.Fatalf("current local account %s rejected", id)
	}
	if localControlAccount("S-1-5-21-1-2-3-4294967295") {
		t.Fatal("invalid SID accepted")
	}
	if localControlAccount("S-1-12-1-1-2-3-4") {
		t.Fatal("non-local SID accepted by local SAM check")
	}
}
