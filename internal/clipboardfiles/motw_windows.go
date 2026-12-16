//go:build windows

package clipboardfiles

import "os"

// Files copied out of the guest are untrusted downloads. Zone 3 (Internet)
// makes SmartScreen, Office Protected View and Windows' open warnings treat
// them like any other file from the web.
const zoneIdentifier = "[ZoneTransfer]\r\nZoneId=3\r\n"

func markFromGuest(path string) error {
	return os.WriteFile(path+":Zone.Identifier", []byte(zoneIdentifier), 0600)
}
