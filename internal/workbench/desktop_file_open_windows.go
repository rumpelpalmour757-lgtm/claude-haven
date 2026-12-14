//go:build windows

package workbench

import (
	"path/filepath"
	"strings"
)

// Only canonical local drive paths may be passed to the shell selector. UNC,
// device names, alternate streams and ambiguous Win32 spellings are excluded.
func localRevealPath(path string) bool {
	drive := filepath.VolumeName(path)
	if len(drive) != 2 || drive[1] != ':' {
		return false
	}
	if letter := drive[0] | 0x20; letter < 'a' || letter > 'z' {
		return false
	}
	tail := strings.TrimPrefix(path[2:], `\`)
	if !filepath.IsLocal(tail) {
		return false
	}
	for _, part := range strings.Split(tail, `\`) {
		if !browserDownloadName(part) || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return false
		}
		// Explorer can process shell metadata just by displaying an item.
		// Keep these exclusions in step with guard.WindowsDefaults.
		if strings.EqualFold(part, "desktop.ini") {
			return false
		}
		switch strings.ToLower(filepath.Ext(part)) {
		case ".lnk", ".url", ".library-ms", ".searchconnector-ms", ".scf":
			return false
		}
	}
	return true
}
