package main

import (
	"os"

	"golang.org/x/sys/windows"
)

const ctxOpenFlags = os.O_RDONLY

func ctxSingleFile(f *os.File, _ os.FileInfo) bool {
	var data windows.ByHandleFileInformation
	return windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &data) == nil &&
		data.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 && data.NumberOfLinks == 1
}
