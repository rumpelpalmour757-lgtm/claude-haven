package host

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManagedVMCommand(t *testing.T) {
	homes := testVMHomes(t)
	for _, home := range homes {
		dir := filepath.Join(home, "base-building")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		qemu := []string{"qemu-system-x86_64.exe", "-name", "lima-base-building", "-pidfile", filepath.Join(dir, "qemu.pid")}
		if !managedVMCommand(qemu, 73, true, home) {
			t.Fatal("missed a live QEMU with no PID file")
		}
		qemu[2] = "lima-other"
		if managedVMCommand(qemu, 73, true, home) {
			t.Fatal("accepted an unrelated instance")
		}
		qemu[2] = "lima-base-building"
		file := filepath.Join(dir, "ha.pid")
		agent := []string{"ncage.exe", "--debug", "hostagent", "--pidfile", file, "--socket", "ha.sock", "base-building"}
		if managedVMCommand(agent, 73, false, home) {
			t.Fatal("competing agent with no published instance should not block the winner")
		}
		if err := os.WriteFile(file, []byte("73\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if !managedVMCommand(agent, 73, false, home) || managedVMCommand(agent, 74, false, home) {
			t.Fatal("live and stale agent PID records were not distinguished")
		}
		for _, other := range homes {
			if other != home && (managedVMCommand(qemu, 73, true, other) || managedVMCommand(agent, 73, false, other)) {
				t.Fatal("a running VM blocked a different account or the main terminal")
			}
		}
		agent[2] = "info"
		if managedVMCommand(agent, 73, false, home) {
			t.Fatal("an ordinary CLI command blocked launch")
		}
	}
}

func TestManagedVMCommandRequiresHavenInstance(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state", "lima", "vm")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	args := []string{"qemu-system-aarch64.exe", "-name", "lima-vm", "-pidfile", filepath.Join(dir, "qemu.pid")}
	home := filepath.Dir(dir)
	if managedVMCommand(args, 73, true, home) {
		t.Fatal("unrelated Lima VM blocked launch")
	}
	if err := os.WriteFile(filepath.Join(dir, "cage-running.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if !managedVMCommand(args, 73, true, home) {
		t.Fatal("missed custom Haven profile")
	}
}

func testVMHomes(t *testing.T) []string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "中文 profile", ".nativecage")
	var homes []string
	for _, profile := range []string{root, filepath.Join(root, "a", "0123456789ab"), filepath.Join(root, "a", "fedcba987654")} {
		home := filepath.Join(profile, "state", "lima")
		if err := os.MkdirAll(home, 0700); err != nil {
			t.Fatal(err)
		}
		homes = append(homes, home)
	}
	return homes
}

func TestLocalVMEventScopes(t *testing.T) {
	const sid = "S-1-5-21-1000"
	keys := map[string]bool{}
	for _, home := range testVMHomes(t) {
		key, err := localVMEventName(sid, home)
		if err != nil || keys[key] || !strings.HasPrefix(key, "Global\\NativeCage.LocalVM."+sid+".") || strings.Contains(key, "profile") {
			t.Fatalf("invalid or shared VM key: %q %v", key, err)
		}
		keys[key] = true
		alias, err := localVMEventName(sid, filepath.ToSlash(home)+"/.")
		if err != nil || alias != key {
			t.Fatalf("same profile got a second key: %q %v", alias, err)
		}
	}
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"", "state/lima", file, filepath.Join(t.TempDir(), "missing")} {
		if _, err := localVMEventName(sid, invalid); !errors.Is(err, ErrLocalVMCheck) {
			t.Fatalf("not a valid profile directory: %q %v", invalid, err)
		}
	}
}

func TestLocalVMEventRecognizesMovedStorage(t *testing.T) {
	logical := filepath.Join(t.TempDir(), ".nativecage", "state")
	if err := os.MkdirAll(filepath.Dir(logical), 0700); err != nil {
		t.Fatal(err)
	}
	physical := testVMHomes(t)[0]
	if err := os.Symlink(filepath.Dir(physical), logical); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}
	home := filepath.Join(logical, "lima")
	key, err := localVMEventName("sid", home)
	if err != nil {
		t.Fatal(err)
	}
	if actual, err := localVMEventName("sid", physical); err != nil || actual != key {
		t.Fatalf("two aliases of a single VM obtained different keys: %v", err)
	}
	qemu := []string{"qemu-system-x86_64.exe", "-name", "lima-vm", "-pidfile", filepath.Join(home, "vm", "qemu.pid")}
	if !managedVMCommand(qemu, 73, true, physical) {
		t.Fatal("missed orphan QEMU under the previous logical path")
	}
}
