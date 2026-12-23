package workbench

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestBrowserDownloadSaveAsMarksInternetZone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "export.txt")
	if err := saveDownloadedStream(path, strings.NewReader("ok"), 2); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var flags uint32
	if err := windows.GetVolumeInformationByHandle(windows.Handle(file.Fd()), nil, 0, nil, nil, &flags, nil, 0); err != nil {
		t.Fatal(err)
	}
	if flags&windows.FILE_NAMED_STREAMS == 0 {
		t.Skip("volume does not support alternate data streams")
	}
	data, err := os.ReadFile(path + ":Zone.Identifier")
	if err != nil || string(data) != "[ZoneTransfer]\r\nZoneId=3\r\n" {
		t.Fatalf("Internet zone not preserved on final file: %q, %v", data, err)
	}
}
