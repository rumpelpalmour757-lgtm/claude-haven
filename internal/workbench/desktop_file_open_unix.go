//go:build !windows

package workbench

import "strings"

func localRevealPath(path string) bool {
	return path != "/" && !strings.ContainsRune(path, 0)
}
