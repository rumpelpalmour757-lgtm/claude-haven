package host

import (
	"errors"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ClaimLocalVM is called only by the dedicated, long-lived Haven hostagent.
// The handle is intentionally retained until process exit, including startup
// failure, so another agent cannot start during shutdown. Windows closes it
// on a crash too. Global covers multiple logon sessions of this same SID.
func ClaimLocalVM(home string) error {
	sid, err := privateSID()
	if err != nil {
		return err
	}
	key, err := localVMEventName(sid.String(), home)
	if err != nil {
		return err
	}
	event, err := claimVMEvent(sid, key)
	if err != nil {
		return err
	}
	if err := checkPreviousVM(sid, home); err != nil {
		windows.CloseHandle(event)
		return err
	}
	return nil
}

func claimVMEvent(sid *windows.SID, name string) (windows.Handle, error) {
	key, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;" + sid.String() + ")(A;;GA;;;SY)")
	if err != nil {
		return 0, err
	}
	attrs := &windows.SecurityAttributes{SecurityDescriptor: sd}
	attrs.Length = uint32(unsafe.Sizeof(*attrs))
	event, err := windows.CreateEvent(attrs, 1, 0, key)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		// CreateEvent returned a second open handle even on this error.
		windows.CloseHandle(event)
		return 0, ErrLocalVMBusy
	}
	return event, err
}

func checkPreviousVM(sid *windows.SID, home string) error {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snapshot)
	var p windows.ProcessEntry32
	p.Size = uint32(unsafe.Sizeof(p))
	for err = windows.Process32First(snapshot, &p); err == nil; err = windows.Process32Next(snapshot, &p) {
		exe := windows.UTF16ToString(p.ExeFile[:])
		qemu := strings.EqualFold(exe, "qemu-system-x86_64.exe") || strings.EqualFold(exe, "qemu-system-aarch64.exe")
		if p.ProcessID == uint32(os.Getpid()) || !qemu && !strings.EqualFold(exe, "ncage.exe") {
			continue
		}
		if err := checkVMProcess(p.ProcessID, sid, qemu, home); err != nil {
			return err
		}
	}
	if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil
	}
	return err
}

func checkVMProcess(pid uint32, sid *windows.SID, qemu bool, home string) error {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		// Processes of other users and exited processes may not be opened.
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) || errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return nil
		}
		return err
	}
	defer windows.CloseHandle(h)
	// A short-lived CLI command can exit between the process snapshot
	// and a token or command-line query. An exited process owns no VM.
	err = checkLiveVM(h, pid, sid, qemu, home)
	if err != nil {
		var code uint32
		if windows.GetExitCodeProcess(h, &code) == nil && code != 259 {
			return nil
		}
	}
	return err
}

func checkLiveVM(h windows.Handle, pid uint32, sid *windows.SID, qemu bool, home string) error {
	var token windows.Token
	if err := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token); err != nil {
		return err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil || !windows.EqualSid(user.User.Sid, sid) {
		return err
	}
	command, ok := WindowsCommandLine(h)
	if !ok {
		return ErrLocalVMCheck
	}
	args, err := windows.DecomposeCommandLine(command)
	if err != nil {
		return err
	}
	if managedVMCommand(args, pid, qemu, home) {
		return ErrLocalVMBusy
	}
	return nil
}
