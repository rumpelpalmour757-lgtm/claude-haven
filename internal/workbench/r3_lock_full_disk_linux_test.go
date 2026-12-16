//go:build linux

package workbench

// Full-disk part of the R3 #9/#13 checks. See r3_lock_save_failure_test.go.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// r3FullDisk returns a fresh directory on the small tmpfs named by
// R3_FULL_FS_DIR, and functions that fill and free it.
func r3FullDisk(t *testing.T) (dir string, fill func(), free func()) {
	t.Helper()
	root := os.Getenv("R3_FULL_FS_DIR")
	if root == "" {
		t.Skip("R3_FULL_FS_DIR not set: run tests/r3-pr9-pr13/run-go-full-disk.sh (Linux, private mount namespace)")
	}
	var fs syscall.Statfs_t
	if err := syscall.Statfs(root, &fs); err != nil {
		t.Fatal(err)
	}
	if total := uint64(fs.Blocks) * uint64(fs.Bsize); total > 64<<20 {
		t.Fatalf("R3_FULL_FS_DIR is %d bytes; refuse to fill anything larger than 64 MiB", total)
	}
	dir, err := os.MkdirTemp(root, "r3-")
	if err != nil {
		t.Fatal(err)
	}
	filler := filepath.Join(root, "r3-filler-"+filepath.Base(dir))
	fill = func() {
		f, err := os.OpenFile(filler, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		chunk := make([]byte, 4096)
		for {
			if _, err = f.Write(chunk); err != nil {
				if !errors.Is(err, syscall.ENOSPC) {
					t.Fatal(err)
				}
				break
			}
		}
		// Small files can still be created in leftover space; use it up.
		for i := 0; ; i++ {
			g, err := os.CreateTemp(root, "r3-pad-")
			if err != nil {
				break
			}
			_, werr := g.Write([]byte("x"))
			g.Close()
			if werr != nil || i > 4096 {
				break
			}
		}
	}
	free = func() {
		_ = os.Remove(filler)
		pads, _ := filepath.Glob(filepath.Join(root, "r3-pad-*"))
		for _, p := range pads {
			_ = os.Remove(p)
		}
	}
	t.Cleanup(func() { free(); _ = os.RemoveAll(dir) })
	return dir, fill, free
}

// --- Full disk: what a restart does after a failed save ---------------------

// R3-L3: a full disk during a manual lock. This process is locked, but the
// record on disk still allows Remember me, so a restart opens the workspace
// without the password. The warning in the reply is therefore needed on the
// lock screen. After space is freed, a new lock is durable.
func TestR3FullDiskManualLockIsNotDurable(t *testing.T) {
	profile, fill, free := r3FullDisk(t)
	s, devices := r3PersistedServer(t, profile)
	var ex []r3Exchange
	before := r3Call(t, s, "GET", "/api/account", "", &ex)
	fill()
	lock := r3Call(t, s, "POST", "/api/account/lock", "{}", &ex)
	after := r3Call(t, s, "GET", "/api/account", "", &ex)
	r3WriteFixture(t, r3Fixture{Scenario: "lock-save-failure", Note: "manual lock while the profile disk is full", Exchanges: ex})
	t.Logf("lock reply: %d %q", lock.Status, strings.TrimSpace(lock.Body))
	t.Logf("status after: %d %s", after.Status, strings.TrimSpace(after.Body))
	if before.Status != 200 || !strings.Contains(before.Body, `"unlocked":true`) {
		t.Fatalf("fixture not unlocked before the lock: %d %s", before.Status, before.Body)
	}
	if lock.Status < 400 {
		t.Fatalf("full disk lock reported success: %d %s", lock.Status, lock.Body)
	}
	if after.Status != 200 || !strings.Contains(after.Body, `"unlocked":false`) {
		t.Fatalf("this process did not stay locked: %d %s", after.Status, after.Body)
	}
	restarted := r3Restart(t, profile)
	if restarted.record.RequireAuthentication {
		t.Fatal("the lock reached the disk despite ENOSPC; the scenario did not reproduce")
	}
	if err := restarted.trustedLogin("resume", "", devices); err != nil || !restarted.view().Unlocked {
		t.Fatalf("expected Remember me to reopen the account after restart (evidence that the lock was lost), got %v", err)
	}
	restarted.lock()
	t.Log("evidence: after a restart, Remember me reopened the workspace without the password")
	free()
	if err := s.account.unlock(r3Password); err != nil {
		t.Fatal(err)
	}
	if again := r3Call(t, s, "POST", "/api/account/lock", "{}", nil); again.Status != 200 {
		t.Fatalf("lock after freeing space: %d %s", again.Status, again.Body)
	}
	if err := r3Restart(t, profile).trustedLogin("resume", "", devices); err == nil {
		t.Fatal("a saved lock was bypassed by Remember me after restart")
	}
}

// R3-L4: the same for logout. The process is locked, but the old Remember me
// record and its secret file survive, so a restart opens the workspace.
func TestR3FullDiskLogoutIsNotDurable(t *testing.T) {
	profile, fill, _ := r3FullDisk(t)
	s, devices := r3PersistedServer(t, profile)
	var ex []r3Exchange
	r3Call(t, s, "GET", "/api/account", "", &ex)
	fill()
	logout := r3Call(t, s, "POST", "/api/account/logout", "{}", &ex)
	after := r3Call(t, s, "GET", "/api/account", "", &ex)
	r3WriteFixture(t, r3Fixture{Scenario: "logout-save-failure", Note: "logout while the profile disk is full", Exchanges: ex})
	t.Logf("logout reply: %d %q", logout.Status, strings.TrimSpace(logout.Body))
	t.Logf("status after: %d %s", after.Status, strings.TrimSpace(after.Body))
	if logout.Status < 400 || !strings.Contains(logout.Body, "未能保存退出状态") {
		t.Fatalf("full disk logout not reported: %d %s", logout.Status, logout.Body)
	}
	if after.Status != 200 || !strings.Contains(after.Body, `"unlocked":false`) {
		t.Fatalf("this process did not stay locked: %d %s", after.Status, after.Body)
	}
	restarted := r3Restart(t, profile)
	if err := restarted.trustedLogin("resume", "", devices); err != nil || !restarted.view().Unlocked {
		t.Fatalf("expected the old Remember me to reopen the account after restart, got %v", err)
	}
	restarted.lock()
	t.Log("evidence: after a restart, the old Remember me reopened the workspace without the password")
}

// R3-L5/L6: control group, saves succeed. These exchanges feed the UI
// render tests so the success path is checked with the same harness.
func TestR3FullDiskControlSavesSucceed(t *testing.T) {
	for _, action := range []string{"lock", "logout"} {
		t.Run(action, func(t *testing.T) {
			profile, _, _ := r3FullDisk(t)
			s, devices := r3PersistedServer(t, profile)
			var ex []r3Exchange
			r3Call(t, s, "GET", "/api/account", "", &ex)
			reply := r3Call(t, s, "POST", "/api/account/"+action, "{}", &ex)
			after := r3Call(t, s, "GET", "/api/account", "", &ex)
			r3WriteFixture(t, r3Fixture{Scenario: action + "-success", Note: action + " with free disk space", Exchanges: ex})
			if reply.Status != 200 || after.Status != 200 || !strings.Contains(after.Body, `"unlocked":false`) {
				t.Fatalf("%s: %d %s / %d %s", action, reply.Status, reply.Body, after.Status, after.Body)
			}
			if err := r3Restart(t, profile).trustedLogin("resume", "", devices); err == nil {
				t.Fatalf("%s was saved but Remember me still reopened the account after restart", action)
			}
		})
	}
}
