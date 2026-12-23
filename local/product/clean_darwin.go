package main

import (
	"os"

	"golang.org/x/sys/unix"
)

func cacheRename(old int, leaf string, dst int, target string) error {
	return unix.RenameatxNp(old, leaf, dst, target, unix.RENAME_EXCL)
}

func cacheClaudeIdle() bool {
	// Request only this effective UID. Process names are kernel comm fields,
	// never command lines. Missing self means the listing is not usable.
	uid := os.Geteuid()
	if uid <= 0 || uid != os.Getuid() {
		return false
	}
	procs, e := unix.SysctlKinfoProcSlice("kern.proc.uid", uid)
	if e != nil {
		return false
	}
	var activity cacheActivity
	self := os.Getpid()
	for i := range procs {
		p := &procs[i]
		if p.Eproc.Ucred.Uid != uint32(uid) {
			return false
		}
		if activity.busy(cacheCurrent, int(p.Proc.P_pid) == self, func() string { return unix.ByteSliceToString(p.Proc.P_comm[:]) }) {
			return false
		}
	}
	return activity.sawSelf
}
