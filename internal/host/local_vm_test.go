package host

import (
	"os"
	"path/filepath"
	"testing"
)

func TestManagedVMCommand(t *testing.T) {
	root := filepath.Join(t.TempDir(), "中文 path", ".nativecage")
	for _, profile := range []string{root, filepath.Join(root, "a", "ab0123456789")} {
		dir := filepath.Join(profile, "state", "lima", "base-building")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		qemu := []string{"qemu-system-x86_64.exe", "-name", "lima-base-building", "-pidfile", filepath.Join(dir, "qemu.pid")}
		if !managedVMCommand(qemu, 73, true) {
			t.Fatal("missed a live QEMU with no PID file")
		}
		qemu[2] = "lima-other"
		if managedVMCommand(qemu, 73, true) {
			t.Fatal("accepted an unrelated instance")
		}
		file := filepath.Join(dir, "ha.pid")
		agent := []string{"ncage.exe", "--debug", "hostagent", "--pidfile", file, "--socket", "ha.sock", "base-building"}
		if managedVMCommand(agent, 73, false) {
			t.Fatal("competing agent with no published instance should not block the winner")
		}
		if err := os.WriteFile(file, []byte("73\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if !managedVMCommand(agent, 73, false) || managedVMCommand(agent, 74, false) {
			t.Fatal("live and stale agent PID records were not distinguished")
		}
		agent[2] = "info"
		if managedVMCommand(agent, 73, false) {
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
	if managedVMCommand(args, 73, true) {
		t.Fatal("unrelated Lima VM blocked launch")
	}
	if err := os.WriteFile(filepath.Join(dir, "cage-running.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if !managedVMCommand(args, 73, true) {
		t.Fatal("missed custom Haven profile")
	}
}
