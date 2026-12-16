//go:build windows

package cage

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestCopyStorageExcludingRejectsWindowsJunction(t *testing.T) {
	src := t.TempDir()
	dst := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "outside.txt"), []byte("do-not-copy"), 0o600); err != nil {
		t.Fatal(err)
	}
	junction := filepath.Join(src, "escape")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", junction, outside).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J failed: %v (%s)", err, out)
	}
	err := copyStorageExcluding(context.Background(), src, dst, nil, nil)
	if err == nil {
		t.Fatal("copyStorageExcluding accepted Windows NTFS directory junction")
	}
	if _, statErr := os.Stat(filepath.Join(dst, "escape", "outside.txt")); !os.IsNotExist(statErr) {
		t.Fatalf("external file behind NTFS junction was copied into target: %v", statErr)
	}
}
