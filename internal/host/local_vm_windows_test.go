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
// race to open it. Use temporary homes to avoid touching a user's VM.
func TestVMEventSurvivesLauncherAndRecoversAfterCrash(t *testing.T) {
	sid, err := privateSID()
	if err != nil {
		t.Fatal(err)
	}
	const env = "CAGE_TEST_VM_EVENT"
	if home := os.Getenv(env); home != "" {
		if err := ClaimLocalVM(home); err != nil {
			t.Fatal(err)
		}
		fmt.Println("ready")
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}
	homes := testVMHomes(t)
	home := homes[1]
	key, err := localVMEventName(sid.String(), home)
	if err != nil {
		t.Fatal(err)
	}
	if alias, err := localVMEventName(sid.String(), strings.ToUpper(home)); err != nil || alias != key {
		t.Fatalf("same account with different path case obtained a new key: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// Include the exact QEMU identity arguments, without actually launching
	// a VM or publishing any PID files. The executable retains its test name
	// so this child cannot interfere with concurrent tests of the launcher.
	file := filepath.Join(home, "vm", "qemu.pid")
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestVMEventSurvivesLauncherAndRecoversAfterCrash$",
		"--", "-name", "lima-vm", "-pidfile", file)
	cmd.Env = append(os.Environ(), env+"="+home)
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
	if err := checkVMProcess(uint32(cmd.Process.Pid), sid, true, home); !errors.Is(err, ErrLocalVMBusy) {
		t.Fatalf("missed an orphaned VM: %v", err)
	}
	if err := checkVMProcess(uint32(cmd.Process.Pid), sid, false, home); err != nil {
		t.Fatalf("unrelated process misidentified as an agent: %v", err)
	}
	// Hold two account desktops and the shared terminal simultaneously.
	for _, other := range []string{homes[0], homes[2]} {
		if err := checkVMProcess(uint32(cmd.Process.Pid), sid, true, other); err != nil {
			t.Fatalf("unrelated QEMU blocked its sibling: %v", err)
		}
		otherKey, err := localVMEventName(sid.String(), other)
		if err != nil {
			t.Fatal(err)
		}
		h, err := claimVMEvent(sid, otherKey)
		if err != nil {
			t.Fatalf("independent VM denied while another was running: %v", err)
		}
		defer windows.CloseHandle(h)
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
	for _, other := range []string{homes[0], homes[2]} {
		if err := ClaimLocalVM(other); !errors.Is(err, ErrLocalVMBusy) {
			t.Fatalf("crashing an account released an unrelated slot: %v", err)
		}
	}
}
