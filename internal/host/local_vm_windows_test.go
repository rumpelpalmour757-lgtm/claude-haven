package host

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// The child mimics an agent whose UI has already quit. It never closes its
// event: terminating it must release the slot even if another launch lost a
// race to open it. Use a test-specific name to avoid touching a user's VM.
func TestVMEventSurvivesLauncherAndRecoversAfterCrash(t *testing.T) {
	sid, err := privateSID()
	if err != nil {
		t.Fatal(err)
	}
	const env = "CAGE_TEST_VM_EVENT"
	if key := os.Getenv(env); key != "" {
		if _, err := claimVMEvent(sid, key); err != nil {
			t.Fatal(err)
		}
		fmt.Println("ready")
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}
	key := fmt.Sprintf("Global\\NativeCage.LocalVM.Test.%d", os.Getpid())
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// Include the exact QEMU identity arguments, without actually launching
	// a VM or publishing any PID files. The executable retains its test name
	// so this child cannot interfere with concurrent tests of the launcher.
	file := filepath.Join(t.TempDir(), "中文 profile", ".nativecage", "a", "0123456789ab", "state", "lima", "vm", "qemu.pid")
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestVMEventSurvivesLauncherAndRecoversAfterCrash$",
		"--", "-name", "lima-vm", "-pidfile", file)
	cmd.Env = append(os.Environ(), env+"="+key)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || strings.TrimSpace(line) != "ready" {
		t.Fatalf("event owner failed to start: %q %v", line, err)
	}
	if err := checkVMProcess(uint32(cmd.Process.Pid), sid, true); !errors.Is(err, ErrLocalVMBusy) {
		t.Fatalf("missed an orphaned VM: %v", err)
	}
	if err := checkVMProcess(uint32(cmd.Process.Pid), sid, false); err != nil {
		t.Fatalf("unrelated process misidentified as an agent: %v", err)
	}
	for range 2 {
		if h, err := claimVMEvent(sid, key); h != 0 || !errors.Is(err, ErrLocalVMBusy) {
			t.Fatalf("second VM acquired slot: %v %v", h, err)
		}
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	h, err := claimVMEvent(sid, key)
	if err != nil {
		t.Fatalf("stale lock after crash: %v", err)
	}
	windows.CloseHandle(h)
}
