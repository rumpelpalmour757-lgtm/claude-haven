//go:build windows

package main

import (
	"golang.org/x/sys/windows"
	"os"
)

func backupSingle(f *os.File) bool {
	var st windows.ByHandleFileInformation
	return windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &st) == nil && st.NumberOfLinks == 1 && st.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) == 0
}
