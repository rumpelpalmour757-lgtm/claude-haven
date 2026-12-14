package workbench

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var controllerTCPTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

func controllerPeerOwner(server, client uint16, pid uint32) bool {
	if controllerTCPTable.Find() != nil {
		return false
	}
	const ownerPIDConnections = 4 // TCP_TABLE_OWNER_PID_CONNECTIONS
	size := uint32(16 << 10)
	// A busy machine can add connections between the size probe and retry.
	for attempts := 0; attempts < 4 && size <= 16<<20; attempts++ {
		buf := make([]byte, size)
		rc, _, _ := controllerTCPTable.Call(uintptr(unsafe.Pointer(&buf[0])),
			uintptr(unsafe.Pointer(&size)), 0, windows.AF_INET, ownerPIDConnections, 0)
		if rc == uintptr(windows.ERROR_INSUFFICIENT_BUFFER) && size > uint32(len(buf)) {
			continue
		}
		return rc == 0 && size <= uint32(len(buf)) &&
			controllerTCPTableMatches(buf[:size], server, client, pid)
	}
	return false
}
