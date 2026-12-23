//go:build darwin || linux

package main

import (
	"os"
	"syscall"
)

func backupSingle(f *os.File) bool {
	st, e := f.Stat()
	if e != nil {
		return false
	}
	s, ok := st.Sys().(*syscall.Stat_t)
	return ok && s.Nlink == 1 && s.Uid == uint32(os.Getuid()) && st.Mode().IsRegular()
}
