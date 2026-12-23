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

// MarkFromGuest marks a new, still open copy of a guest file as downloaded.
func MarkFromGuest(file *os.File) error { return markFromGuest(file) }

// markFromGuest marks the new, still open copy before it is handed on.
func markFromGuest(file *os.File) error {
	return markWith(file, volumeFlags, writeZone)
}

// Only a volume that answers that it cannot store named streams (FAT, exFAT)
// lets a copy through unmarked. A failed query is not that answer: the mark
// is still written, and a copy whose mark cannot be written is discarded
// rather than handed out unmarked.
func markWith(file *os.File, query func(*os.File) (uint32, error), write func(string) error) error {
	flags, err := query(file)
	if err == nil && flags&windows.FILE_NAMED_STREAMS == 0 {
		return nil
	}
	if err := write(file.Name()); err != nil {
		return fmt.Errorf("无法为来自虚拟机的文件添加来源标记：%w", err)
	}
	return nil
}

func volumeFlags(file *os.File) (uint32, error) {
	var flags uint32
	err := windows.GetVolumeInformationByHandle(windows.Handle(file.Fd()), nil, 0, nil, nil, &flags, nil, 0)
	return flags, err
}

func writeZone(name string) error {
	zone, err := os.OpenFile(name+":Zone.Identifier", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = zone.WriteString(zoneIdentifier)
	if err == nil {
		err = zone.Sync()
	}
	if closeErr := zone.Close(); err == nil {
		err = closeErr
	}
	return err
}
