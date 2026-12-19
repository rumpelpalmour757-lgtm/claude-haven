package host

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Lee-xeo/Claude-Cage/internal/paths"
)

var (
	ErrLocalVMBusy  = errors.New("这个账号的虚拟机正在启动、运行或关闭。请返回原窗口，或等它停止后再试")
	ErrLocalVMCheck = errors.New("无法确认这个账号的虚拟机状态，已暂停启动。请检查原窗口后重试")
)

// All instances in a profile (including the base builder) share one Lima
// home. Different accounts and the main terminal may reuse instance names.
// Resolve storage junctions before deriving a key, without putting account
// names or the user's path in the Windows object namespace.
func localVMEventName(sid, home string) (string, error) {
	if !filepath.IsAbs(home) || strings.HasPrefix(paths.Host(home), "//") {
		return "", ErrLocalVMCheck
	}
	real, err := paths.Real(filepath.Clean(home))
	if err != nil || strings.HasPrefix(real, "//") {
		return "", ErrLocalVMCheck
	}
	if info, err := os.Stat(real); err != nil || !info.IsDir() {
		return "", ErrLocalVMCheck
	}
	return fmt.Sprintf("Global\\NativeCage.LocalVM.%s.%x", sid, sha256.Sum256([]byte(paths.Fold(real)))), nil
}

func sameVMHome(home, target string) bool {
	if paths.Equal(paths.Host(home), paths.Host(filepath.Clean(target))) {
		return true
	}
	// An older agent may have used the logical path of a moved profile.
	a, err := os.Stat(home)
	if err != nil {
		return false
	}
	b, err := os.Stat(target)
	return err == nil && os.SameFile(a, b)
}

// Older builds do not hold a per-profile lock. Match a live process's arguments, not
// the existence of an old PID file. QEMU can outlive both the hostagent and
// its PID file. Only a published hostagent counts, though: two new children
// may be contending for the lock before either of them has published ha.pid.
func managedVMCommand(args []string, pid uint32, qemu bool, targetHome string) bool {
	if len(args) < 4 {
		return false
	}
	var name, file string
	if qemu {
		for i := 1; i+1 < len(args); i++ {
			switch args[i] {
			case "-name":
				name = args[i+1]
			case "-pidfile":
				file = args[i+1]
			}
		}
		if !strings.EqualFold(filepath.Base(file), "qemu.pid") || name != "lima-"+filepath.Base(filepath.Dir(file)) {
			return false
		}
	} else {
		args = args[1:]
		for len(args) > 0 && args[0] == "--debug" {
			args = args[1:]
		}
		if len(args) < 4 || args[0] != "hostagent" || args[1] != "--pidfile" {
			return false
		}
		file = args[2]
		if !strings.EqualFold(filepath.Base(file), "ha.pid") || args[len(args)-1] != filepath.Base(filepath.Dir(file)) {
			return false
		}
	}
	if !filepath.IsAbs(file) || strings.HasPrefix(filepath.VolumeName(file), "\\\\") {
		return false
	}
	instance := filepath.Dir(file)
	home := filepath.Dir(instance)
	state := filepath.Dir(home)
	if !strings.EqualFold(filepath.Base(home), "lima") || !strings.EqualFold(filepath.Base(state), "state") {
		return false
	}
	if !sameVMHome(home, targetHome) {
		return false
	}
	// A managed storage move keeps the logical state path. Custom profiles
	// outside the main and account namespace must carry Cage's own record.
	profile := filepath.Dir(state)
	if !strings.EqualFold(filepath.Base(profile), ".nativecage") &&
		!(strings.EqualFold(filepath.Base(filepath.Dir(profile)), "a") &&
			strings.EqualFold(filepath.Base(filepath.Dir(filepath.Dir(profile))), ".nativecage")) {
		if _, err := os.Stat(filepath.Join(instance, "cage-running.json")); errors.Is(err, os.ErrNotExist) {
			return false
		}
	}
	if qemu {
		return true
	}
	// Ignore partial and invalid PID records. Do not follow a link or
	// read an arbitrary file named by a command's arguments.
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 32 {
		return false
	}
	b, err := os.ReadFile(file)
	return err == nil && strings.TrimSpace(string(b)) == strconv.FormatUint(uint64(pid), 10)
}
