//go:build !windows

package workbench

import "os"

func markDownloadedFile(_ *os.File) error { return nil }
