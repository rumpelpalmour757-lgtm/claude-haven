//go:build windows || darwin || (linux && havenfixture)

package main

import (
	"os"
	"runtime"
)

// Never use a typed role as the source of truth. The current process must be
// running interactively under the prepared account, without elevation.
func identifyProbe(role string) (session, bool) {
	home, id, std, e := platformAccount()
	if e != nil || id == "" || !envOK(home, os.Getenv) {
		return session{}, false
	}
	s := session{home, id, std}
	if runtime.GOOS == "windows" && !localControlAccount(id) {
		return session{}, false
	}
	if !s.probeRole(role) {
		return session{}, false
	}
	return s, true
}
