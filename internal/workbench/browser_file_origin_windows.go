package workbench

import (
	"os"

	"golang.org/x/sys/windows"
)

// Attach the Internet zone to the new Save As copy before it is published.
// Never modify an existing path supplied by the guest. A volume such as
// exFAT cannot store named streams; reveal-only still applies there.
func markDownloadedFile(temp *os.File) error {
	var flags uint32
	if err := windows.GetVolumeInformationByHandle(windows.Handle(temp.Fd()), nil, 0, nil, nil, &flags, nil, 0); err != nil {
		if err == windows.ERROR_INVALID_FUNCTION || err == windows.ERROR_NOT_SUPPORTED || err == windows.ERROR_INVALID_PARAMETER {
			return nil
		}
		return err
	}
	if flags&windows.FILE_NAMED_STREAMS == 0 {
		return nil
	}
	zone, err := os.OpenFile(temp.Name()+":Zone.Identifier", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = zone.WriteString("[ZoneTransfer]\r\nZoneId=3\r\n")
	if err == nil {
		err = zone.Sync()
	}
	if closeErr := zone.Close(); err == nil {
		err = closeErr
	}
	return err
}
