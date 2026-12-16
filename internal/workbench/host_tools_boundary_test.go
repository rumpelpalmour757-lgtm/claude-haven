package workbench

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Lee-xeo/Claude-Cage/internal/paths"
)

func TestHostProtectedDirsCoversParentSiblingAndExternalStorage(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".nativecage")
	accountA := filepath.Join(root, "a", "aaaaaaaaaaaa")
	accountB := filepath.Join(root, "a", "bbbbbbbbbbbb")
	extStorage := filepath.Join(t.TempDir(), "custom-storage")
	for _, dir := range []string{accountA, accountB, extStorage} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// Mark accountA as an independent account environment.
	if err := os.WriteFile(filepath.Join(accountA, "account-environment.json"), []byte(`{"id":"aaaaaaaaaaaa","version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// Point root profile storage at extStorage.
	storageMeta, _ := json.Marshal(map[string]any{"directory": extStorage, "id": "0123456789abcdef0123456789abcdef"})
	if err := os.WriteFile(filepath.Join(root, "environment-storage.json"), storageMeta, 0o600); err != nil {
		t.Fatal(err)
	}

	s := &Server{profile: accountA}
	protected := s.hostProtectedDirs()
	covered := func(target string) bool {
		resolved, err := paths.Resolve(target)
		if err != nil {
			resolved = target
		}
		targetHost := paths.Host(resolved)
		for _, dir := range protected {
			d, err := paths.Resolve(dir)
			if err != nil {
				d = dir
			}
			if _, ok := paths.In(targetHost, paths.Host(d)); ok {
				return true
			}
		}
		return false
	}

	for _, target := range []string{
		filepath.Join(accountA, "control.json"),
		filepath.Join(root, "control.json"),
		filepath.Join(root, "plugins", "evil", "server.py"),
		filepath.Join(accountB, "vault.bin"),
		filepath.Join(extStorage, "lima", "base", "diffdisk"),
	} {
		if !covered(target) {
			t.Errorf("hostProtectedDirs missed %s (dirs=%v)", target, protected)
		}
	}
}

func TestWindowsJunctionBlockedInAccountEnvironmentAndExtensionImport(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows NTFS junction test")
	}
	home := t.TempDir()
	root := filepath.Join(home, ".nativecage")
	profile := filepath.Join(root, "a", "112233445566")
	sibling := filepath.Join(root, "a", "ffeeddccbbaa", "state")
	for _, dir := range []string{profile, sibling} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(profile, "account-environment.json"), []byte(`{"id":"112233445566","version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := environmentManifest(profile); err != nil {
		t.Fatalf("clean account environment failed: %v", err)
	}
	// Replace state with an NTFS junction to sibling state.
	stateJunction := filepath.Join(profile, "state")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", stateJunction, sibling).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J failed: %v (%s)", err, out)
	}
	if err := environmentManifest(profile); err == nil {
		t.Fatal("environmentManifest accepted NTFS directory junction for state")
	}

	// Extension directory with an internal NTFS junction must be rejected.
	extDir := filepath.Join(t.TempDir(), "ext")
	outside := t.TempDir()
	if err := os.MkdirAll(extDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extDir, "manifest.json"), []byte(`{"manifest_version":3,"name":"Test","version":"1.0"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("host-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	extJunction := filepath.Join(extDir, "leak")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", extJunction, outside).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J failed: %v (%s)", err, out)
	}
	if _, err := packageLocalExtension(localBrowserExtension{Compatible: true, directory: extDir}); err == nil {
		t.Fatal("packageLocalExtension accepted internal NTFS directory junction")
	}
	if browserDirectory(extJunction) {
		t.Fatal("browserDirectory accepted NTFS directory junction")
	}
}
