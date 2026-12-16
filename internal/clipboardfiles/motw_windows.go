//go:build windows

package clipboardfiles

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// Files copied out of the guest are untrusted downloads. Zone 3 (Internet)
// makes SmartScreen, Office Protected View and Windows' open warnings treat
// them like any other file from the web.
const zoneIdentifier = "[ZoneTransfer]\r\nZoneId=3\r\n"

// markFromGuest marks the new, still open copy before it is handed on. Only a
// volume that cannot store named streams (FAT, exFAT) is let through unmarked;
// any other failure discards the copy instead of handing out an unmarked file.
func markFromGuest(file *os.File) error {
	var flags uint32
	if err := windows.GetVolumeInformationByHandle(windows.Handle(file.Fd()), nil, 0, nil, nil, &flags, nil, 0); err != nil {
		if err == windows.ERROR_INVALID_FUNCTION || err == windows.ERROR_NOT_SUPPORTED || err == windows.ERROR_INVALID_PARAMETER {
			return nil
		}
		return fmt.Errorf("无法为来自虚拟机的文件添加来源标记：%w", err)
	}
	if flags&windows.FILE_NAMED_STREAMS == 0 {
		return nil
	}
	zone, err := os.OpenFile(file.Name()+":Zone.Identifier", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err == nil {
		_, err = zone.WriteString(zoneIdentifier)
		if err == nil {
			err = zone.Sync()
		}
		if closeErr := zone.Close(); err == nil {
			err = closeErr
		}
	}
	if err != nil {
		return fmt.Errorf("无法为来自虚拟机的文件添加来源标记：%w", err)
	}
	return nil
}
