package host

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ProcessCommandLineInformation (Windows 8.1+) returns the target process's
// command line as an NTUnicodeString using only PROCESS_QUERY_LIMITED_INFORMATION.
const processCommandLineInformation int32 = 60

// WindowsCommandLine reads the command line of an already-open process so
// a caller can check both ownership and arguments on the same process.
func WindowsCommandLine(handle windows.Handle) (string, bool) {
	size := uint32(4096)
	for range 6 {
		buf := make([]byte, size)
		var retLen uint32
		err := windows.NtQueryInformationProcess(handle, processCommandLineInformation, unsafe.Pointer(&buf[0]), size, &retLen)
		if err == windows.STATUS_INFO_LENGTH_MISMATCH || err == windows.STATUS_BUFFER_TOO_SMALL || err == windows.STATUS_BUFFER_OVERFLOW {
			if retLen > size {
				size = retLen
			} else {
				size *= 2
			}
			if size > 1<<20 {
				return "", false
			}
			continue
		}
		if err != nil {
			return "", false
		}
		if uint32(len(buf)) < uint32(unsafe.Sizeof(windows.NTUnicodeString{})) {
			return "", false
		}
		u := (*windows.NTUnicodeString)(unsafe.Pointer(&buf[0]))
		if u.Length == 0 || u.Buffer == nil {
			return "", false
		}
		cmd := u.String()
		runtime.KeepAlive(buf)
		return cmd, cmd != ""
	}
	return "", false
}
